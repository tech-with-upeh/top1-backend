package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

const (
	flutterwaveWebhookTimeout  = 10 * time.Second
	flutterwaveProcessTimeout  = 90 * time.Second
	flutterwaveFinalizeTimeout = 5 * time.Second
	flutterwaveMaxErrorLen     = 1000
)

var (
	// ErrFlutterwavePaymentPending means Flutterwave has not reached a final
	// status yet; the webhook task should be retried.
	ErrFlutterwavePaymentPending = errors.New("flutterwave payment is still pending")
	// ErrFlutterwavePaymentMismatch means the verified transaction does not
	// match the recorded intent.
	ErrFlutterwavePaymentMismatch = errors.New("verified flutterwave payment does not match the recorded intent")
	// ErrFlutterwaveTransferPending means the verified transfer is not final yet.
	ErrFlutterwaveTransferPending = errors.New("flutterwave transfer is still pending")
	// ErrFlutterwaveTransferMismatch means the verified transfer does not match
	// the archived webhook or the recorded payout.
	ErrFlutterwaveTransferMismatch = errors.New("verified flutterwave transfer does not match the recorded payout")
)

// FlutterwaveProvider is implemented by *flutterwave.Client and fakes in tests.
type FlutterwaveProvider interface {
	WebhookConfigured() bool
	VerifyWebhookHash(headerValue string) bool
	VerifyTransaction(
		ctx context.Context,
		transactionID int64,
	) (*flutterwave.TransactionVerification, error)
	VerifyTransfer(
		ctx context.Context,
		transferID int64,
	) (*flutterwave.TransferResult, error)
}

// PayoutTransferReconciler applies a verified transfer status to a payout.
type PayoutTransferReconciler interface {
	ApplyTransferWebhook(
		ctx context.Context,
		result *flutterwave.TransferResult,
	) (*models.Payout, bool, error)
}

// ConversionTransferReconciler applies a verified transfer status to a wallet
// conversion (crypto deposit auto-conversion).
type ConversionTransferReconciler interface {
	ApplyTransferWebhook(
		ctx context.Context,
		result *flutterwave.TransferResult,
	) (*models.WalletConversion, bool, error)
}

// FlutterwaveWebhookEnqueuer is implemented by *tasks.Client and test fakes.
type FlutterwaveWebhookEnqueuer interface {
	EnqueueFlutterwaveWebhook(
		ctx context.Context,
		eventID string,
		attempt int32,
	) error
}

type FlutterwaveWebhookService struct {
	payments      *repo.FlutterwaveRepository
	ledgerRepo    *repo.LedgerRepository
	ledgerService *LedgerService
	provider      FlutterwaveProvider
	enqueuer      FlutterwaveWebhookEnqueuer
	payouts       PayoutTransferReconciler
	conversions   ConversionTransferReconciler
	now           func() time.Time
}

func NewFlutterwaveWebhookService(
	payments *repo.FlutterwaveRepository,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	provider FlutterwaveProvider,
	enqueuer FlutterwaveWebhookEnqueuer,
) *FlutterwaveWebhookService {
	return &FlutterwaveWebhookService{
		payments:      payments,
		ledgerRepo:    ledgerRepo,
		ledgerService: ledgerService,
		provider:      provider,
		enqueuer:      enqueuer,
		now:           time.Now,
	}
}

// SetPayoutReconciler wires payout reconciliation for transfer.completed
// webhooks.
func (s *FlutterwaveWebhookService) SetPayoutReconciler(reconciler PayoutTransferReconciler) {
	s.payouts = reconciler
}

// SetConversionReconciler wires crypto-deposit wallet conversion
// reconciliation for transfer.completed webhooks.
func (s *FlutterwaveWebhookService) SetConversionReconciler(reconciler ConversionTransferReconciler) {
	s.conversions = reconciler
}

type flutterwaveWebhookEnvelope struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}

type flutterwaveChargeData struct {
	ID     json.Number `json:"id"`
	TxRef  string      `json:"tx_ref"`
	Status string      `json:"status"`
}

type flutterwaveTransferData struct {
	ID        json.Number `json:"id"`
	Reference string      `json:"reference"`
	TxRef     string      `json:"tx_ref"`
	Status    string      `json:"status"`
}

type parsedFlutterwaveWebhook struct {
	eventType     string
	transactionID int64
	txRef         string
	supported     bool
}

func parseFlutterwaveWebhook(raw []byte) (*parsedFlutterwaveWebhook, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, ErrInvalidWebhookPayload
	}

	var envelope flutterwaveWebhookEnvelope
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return nil, ErrInvalidWebhookPayload
	}

	eventType := strings.TrimSpace(envelope.Event)
	if eventType == "" {
		return nil, ErrInvalidWebhookPayload
	}

	parsed := &parsedFlutterwaveWebhook{
		eventType: eventType,
		supported: eventType == models.FlutterwaveEventChargeCompleted ||
			eventType == models.FlutterwaveEventTransferCompleted,
	}
	if !parsed.supported {
		// Unsupported authenticated events are archived as ignored regardless
		// of their data shape so future Flutterwave event types do not bounce.
		return parsed, nil
	}

	data := bytes.TrimSpace(envelope.Data)
	if len(data) == 0 {
		return nil, ErrInvalidWebhookPayload
	}
	var dataObject map[string]json.RawMessage
	if err := json.Unmarshal(data, &dataObject); err != nil || dataObject == nil {
		return nil, ErrInvalidWebhookPayload
	}

	switch eventType {
	case models.FlutterwaveEventChargeCompleted:
		var charge flutterwaveChargeData
		if err := json.Unmarshal(data, &charge); err != nil {
			return nil, ErrInvalidWebhookPayload
		}
		idRaw := strings.TrimSpace(string(charge.ID))
		id, err := strconv.ParseInt(idRaw, 10, 64)
		if err != nil || id <= 0 {
			return nil, ErrInvalidWebhookPayload
		}
		txRef := strings.TrimSpace(charge.TxRef)
		if txRef == "" || len(txRef) > 128 {
			return nil, ErrInvalidWebhookPayload
		}
		parsed.transactionID = id
		parsed.txRef = txRef
	case models.FlutterwaveEventTransferCompleted:
		var transfer flutterwaveTransferData
		if err := json.Unmarshal(data, &transfer); err != nil {
			return nil, ErrInvalidWebhookPayload
		}
		idRaw := strings.TrimSpace(string(transfer.ID))
		id, err := strconv.ParseInt(idRaw, 10, 64)
		if err != nil || id <= 0 {
			return nil, ErrInvalidWebhookPayload
		}
		reference := strings.TrimSpace(transfer.Reference)
		if reference == "" {
			reference = strings.TrimSpace(transfer.TxRef)
		}
		if reference == "" || len(reference) > 128 {
			return nil, ErrInvalidWebhookPayload
		}
		parsed.transactionID = id
		parsed.txRef = reference
	}
	return parsed, nil
}

// HandleWebhook authenticates, archives and queues one Flutterwave delivery.
// It returns the recorded outcome (queued, duplicate, unsupported_event) for
// logging. Malformed payloads and bad hashes are rejected before DB writes.
func (s *FlutterwaveWebhookService) HandleWebhook(
	ctx context.Context,
	raw []byte,
	hashHeader string,
) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, flutterwaveWebhookTimeout)
	defer cancel()

	if s.provider == nil || !s.provider.WebhookConfigured() {
		return "", ErrWebhookNotConfigured
	}

	if !s.provider.VerifyWebhookHash(hashHeader) {
		return "", ErrInvalidWebhookSignature
	}

	parsed, err := parseFlutterwaveWebhook(raw)
	if err != nil {
		return "", ErrInvalidWebhookPayload
	}

	digest := sha256.Sum256(raw)
	payloadHash := hex.EncodeToString(digest[:])

	status := models.FlutterwaveWebhookStatusReceived
	var outcome *string
	var processedAt *time.Time
	if !parsed.supported {
		status = models.FlutterwaveWebhookStatusIgnored
		ignored := models.FlutterwaveOutcomeUnsupportedEvent
		outcome = &ignored
		now := s.now()
		processedAt = &now
	}

	var txRef *string
	if parsed.txRef != "" {
		value := parsed.txRef
		txRef = &value
	}
	var providerTxID *string
	if parsed.transactionID > 0 {
		value := strconv.FormatInt(parsed.transactionID, 10)
		providerTxID = &value
	}

	event, created, err := s.payments.RecordWebhookEvent(
		ctx,
		repo.CreateWebhookEventParams{
			PayloadHash:           payloadHash,
			EventType:             parsed.eventType,
			ProviderTxRef:         txRef,
			ProviderTransactionID: providerTxID,
			Payload:               append([]byte(nil), raw...),
			Status:                status,
			Outcome:               outcome,
			ProcessedAt:           processedAt,
		},
	)
	if err != nil {
		return "", err
	}

	if !parsed.supported {
		if !created {
			return "duplicate", nil
		}
		return models.FlutterwaveOutcomeUnsupportedEvent, nil
	}

	// Re-deliveries of the exact payload normally just acknowledge. If the
	// previous handoff to the task queue failed (status still received), or a
	// failed event was redelivered, enqueue again. The task ID is deterministic
	// per event and attempt, so a still-pending task dedupes in asynq.
	if created || event.Status == models.FlutterwaveWebhookStatusReceived ||
		event.Status == models.FlutterwaveWebhookStatusFailed {
		if err := s.enqueuer.EnqueueFlutterwaveWebhook(
			ctx,
			event.ID.String(),
			event.Attempts,
		); err != nil {
			return "", fmt.Errorf("enqueue flutterwave webhook: %w", err)
		}
	}

	if !created {
		return "duplicate", nil
	}

	slog.Info("flutterwave_webhook.queued",
		"event_id", event.ID.String(),
		"event_type", event.EventType,
		"provider_transaction_id", strconv.FormatInt(parsed.transactionID, 10),
	)
	return models.FlutterwaveOutcomeQueued, nil
}

type flutterwaveEventResult struct {
	status  string
	outcome string
}

// ProcessWebhook claims and processes one archived delivery. Duplicate tasks
// for an already-final event are successful no-ops.
func (s *FlutterwaveWebhookService) ProcessWebhook(
	ctx context.Context,
	eventID string,
) error {
	parsedID, err := uuid.Parse(strings.TrimSpace(eventID))
	if err != nil {
		return fmt.Errorf("invalid flutterwave webhook event id: %w", err)
	}

	processCtx, cancel := context.WithTimeout(ctx, flutterwaveProcessTimeout)
	defer cancel()

	event, err := s.payments.ClaimWebhookEvent(processCtx, parsedID)
	if err != nil {
		if errors.Is(err, repo.ErrFlutterwaveWebhookNotClaimable) {
			return nil
		}
		return err
	}

	result, processErr := s.processClaimedEvent(processCtx, event)
	if processErr != nil {
		failCtx, failCancel := context.WithTimeout(
			context.Background(),
			flutterwaveFinalizeTimeout,
		)
		defer failCancel()

		if err := s.payments.FailWebhookEvent(
			failCtx,
			event.ID,
			nil,
			flutterwaveErrorText(processErr),
		); err != nil {
			slog.Error("flutterwave_webhook.fail_record_failed",
				"event_id", event.ID.String(),
				"error", err,
			)
		}
		return processErr
	}

	completeCtx, completeCancel := context.WithTimeout(
		context.Background(),
		flutterwaveFinalizeTimeout,
	)
	defer completeCancel()

	if err := s.payments.CompleteWebhookEvent(
		completeCtx,
		event.ID,
		result.status,
		result.outcome,
	); err != nil {
		// Mark the event failed so a retry can claim it again. Any ledger
		// posting already performed is idempotent by intent.
		failCtx, failCancel := context.WithTimeout(
			context.Background(),
			flutterwaveFinalizeTimeout,
		)
		defer failCancel()
		_ = s.payments.FailWebhookEvent(
			failCtx,
			event.ID,
			&result.outcome,
			flutterwaveErrorText(err),
		)
		return fmt.Errorf("complete flutterwave webhook event: %w", err)
	}

	slog.Info("flutterwave_webhook.processed",
		"event_id", event.ID.String(),
		"event_type", event.EventType,
		"status", result.status,
		"outcome", result.outcome,
		"attempts", event.Attempts,
	)
	return nil
}

func (s *FlutterwaveWebhookService) processClaimedEvent(
	ctx context.Context,
	event *models.FlutterwaveWebhookEvent,
) (flutterwaveEventResult, error) {
	parsed, err := parseFlutterwaveWebhook(event.Payload)
	if err != nil {
		return flutterwaveEventResult{}, err
	}
	if !parsed.supported {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusIgnored,
			outcome: models.FlutterwaveOutcomeUnsupportedEvent,
		}, nil
	}

	if s.provider == nil {
		return flutterwaveEventResult{}, flutterwave.ErrNotConfigured
	}
	if parsed.eventType == models.FlutterwaveEventTransferCompleted {
		return s.processTransferWebhook(ctx, event, parsed)
	}

	verification, err := s.provider.VerifyTransaction(ctx, parsed.transactionID)
	if err != nil {
		return flutterwaveEventResult{}, err
	}
	if verification == nil {
		return flutterwaveEventResult{}, fmt.Errorf("%w: empty verification", flutterwave.ErrInvalidResponse)
	}

	if verification.ID != parsed.transactionID {
		return flutterwaveEventResult{}, fmt.Errorf(
			"%w: verified transaction id %d does not match webhook transaction id %d",
			ErrFlutterwavePaymentMismatch,
			verification.ID,
			parsed.transactionID,
		)
	}

	verifiedTxRef := strings.TrimSpace(verification.TxRef)
	if verifiedTxRef == "" || verifiedTxRef != parsed.txRef {
		return flutterwaveEventResult{}, fmt.Errorf(
			"%w: verified tx_ref does not match webhook tx_ref",
			ErrFlutterwavePaymentMismatch,
		)
	}

	status := strings.ToLower(strings.TrimSpace(verification.Status))
	switch status {
	case "successful", "failed", "cancelled", "canceled":
	default:
		return flutterwaveEventResult{}, fmt.Errorf(
			"%w: %s",
			ErrFlutterwavePaymentPending,
			status,
		)
	}

	providerTxID := strconv.FormatInt(verification.ID, 10)

	intent, err := s.payments.GetPaymentIntentByTxRef(ctx, verifiedTxRef)
	if err != nil {
		if !errors.Is(err, repo.ErrPaymentIntentNotFound) {
			return flutterwaveEventResult{}, err
		}

		account, accountErr := s.payments.GetVirtualAccountByTxRef(ctx, verifiedTxRef)
		if accountErr != nil {
			if errors.Is(accountErr, repo.ErrVirtualAccountNotFound) {
				slog.Warn("flutterwave_webhook.unknown_tx_ref",
					"event_id", event.ID.String(),
					"provider_transaction_id", providerTxID,
				)
				return flutterwaveEventResult{
					status:  models.FlutterwaveWebhookStatusIgnored,
					outcome: models.FlutterwaveOutcomeUnknownTxRef,
				}, nil
			}
			return flutterwaveEventResult{}, accountErr
		}

		return s.processVirtualAccountFunding(
			ctx,
			event,
			account,
			verification,
			status,
			providerTxID,
		)
	}

	if err := validateVerifiedIntent(intent, verification); err != nil {
		return flutterwaveEventResult{}, err
	}

	if status != "successful" {
		return s.handleFailedPayment(ctx, intent, status, providerTxID)
	}

	if intent.Status == models.PaymentIntentStatusSucceeded {
		if intent.ProviderTransactionID == nil ||
			*intent.ProviderTransactionID != providerTxID {
			return flutterwaveEventResult{}, fmt.Errorf(
				"%w: intent already succeeded with another provider transaction",
				ErrFlutterwavePaymentMismatch,
			)
		}
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomeAlreadySucceeded,
		}, nil
	}

	if intent.Status != models.PaymentIntentStatusPending &&
		intent.Status != models.PaymentIntentStatusProcessing {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusIgnored,
			outcome: models.FlutterwaveOutcomeIntentNotPayable,
		}, nil
	}

	if intent.ProviderTransactionID != nil &&
		*intent.ProviderTransactionID != providerTxID {
		return flutterwaveEventResult{}, fmt.Errorf(
			"%w: intent is tied to another provider transaction",
			ErrFlutterwavePaymentMismatch,
		)
	}

	currency := strings.ToUpper(strings.TrimSpace(intent.Currency))
	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, intent.UserID); err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("ensure user wallets: %w", err)
	}
	pendingAccountID, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(
		ctx,
		intent.UserID,
		currency,
	)
	if err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("get pending wallet account: %w", err)
	}

	clearingAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, currency),
		models.LedgerAccountTypeProviderClearing,
		currency,
		nil,
		nil,
	)
	if err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("ensure provider clearing account: %w", err)
	}

	metadata := map[string]any{
		"provider":                models.PaymentProviderFlutterwave,
		"source":                  "wallet_topup",
		"intent_id":               intent.ID.String(),
		"tx_ref":                  intent.TxRef,
		"provider_transaction_id": providerTxID,
		"provider_reference":      verification.FlwRef,
		"provider_status":         status,
		"payment_type":            verification.PaymentType,
		"payment_method":          verification.PaymentType,
		"webhook_event_id":        event.ID.String(),
	}
	// The intent is the unit that may be credited once. Using the intent ID in
	// the ledger idempotency key prevents double credit even if two provider
	// attempts with the same tx_ref are somehow verified as successful.
	creditTransaction, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "flutterwave:charge:intent:" + intent.ID.String(),
		Description:    "Flutterwave charge " + intent.TxRef,
		Currency:       currency,
		Metadata:       metadata,
		Entries: []PostingEntry{
			{
				AccountID:   clearingAccount.ID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: intent.AmountMinor,
			},
			{
				AccountID:   pendingAccountID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: intent.AmountMinor,
			},
		},
	})
	if err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("post flutterwave charge to ledger: %w", err)
	}

	settlementMetadata := map[string]any{
		"provider":                     models.PaymentProviderFlutterwave,
		"source":                       "wallet_topup_settlement",
		"intent_id":                    intent.ID.String(),
		"tx_ref":                       intent.TxRef,
		"provider_transaction_id":      providerTxID,
		"provider_reference":           verification.FlwRef,
		"payment_type":                 verification.PaymentType,
		"payment_method":               verification.PaymentType,
		"credit_ledger_transaction_id": creditTransaction.ID.String(),
		"webhook_event_id":             event.ID.String(),
	}
	if _, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "flutterwave:settle:intent:" + intent.ID.String(),
		Description:    "Settle Flutterwave charge " + intent.TxRef,
		Currency:       currency,
		Metadata:       settlementMetadata,
		Entries: []PostingEntry{
			{
				AccountID:   pendingAccountID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: intent.AmountMinor,
			},
			{
				AccountID:   availableAccountID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: intent.AmountMinor,
			},
		},
	}); err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("settle flutterwave charge to available wallet: %w", err)
	}

	if _, err := s.payments.MarkPaymentIntentSucceeded(
		ctx,
		intent.ID,
		providerTxID,
		status,
	); err != nil {
		if errors.Is(err, repo.ErrPaymentIntentStateConflict) {
			existing, getErr := s.payments.GetPaymentIntentByID(ctx, intent.ID)
			if getErr == nil &&
				existing.Status == models.PaymentIntentStatusSucceeded &&
				existing.ProviderTransactionID != nil &&
				*existing.ProviderTransactionID == providerTxID {
				return flutterwaveEventResult{
					status:  models.FlutterwaveWebhookStatusProcessed,
					outcome: models.FlutterwaveOutcomeAlreadySucceeded,
				}, nil
			}
		}
		return flutterwaveEventResult{}, fmt.Errorf("mark payment intent succeeded: %w", err)
	}

	return flutterwaveEventResult{
		status:  models.FlutterwaveWebhookStatusProcessed,
		outcome: models.FlutterwaveOutcomeCredited,
	}, nil
}

func (s *FlutterwaveWebhookService) handleFailedPayment(
	ctx context.Context,
	intent *models.PaymentIntent,
	providerStatus string,
	providerTxID string,
) (flutterwaveEventResult, error) {
	if intent.Status == models.PaymentIntentStatusSucceeded {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomePaymentFailedStale,
		}, nil
	}

	updated, err := s.payments.MarkPaymentIntentFailed(
		ctx,
		intent.ID,
		providerTxID,
		providerStatus,
		"provider reported payment "+providerStatus,
	)
	if err != nil {
		return flutterwaveEventResult{}, fmt.Errorf("mark payment intent failed: %w", err)
	}
	if !updated {
		existing, getErr := s.payments.GetPaymentIntentByID(ctx, intent.ID)
		if getErr == nil && existing.Status == models.PaymentIntentStatusSucceeded {
			return flutterwaveEventResult{
				status:  models.FlutterwaveWebhookStatusProcessed,
				outcome: models.FlutterwaveOutcomePaymentFailedStale,
			}, nil
		}
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomePaymentFailedStale,
		}, nil
	}

	return flutterwaveEventResult{
		status:  models.FlutterwaveWebhookStatusProcessed,
		outcome: models.FlutterwaveOutcomePaymentFailed,
	}, nil
}

func (s *FlutterwaveWebhookService) processTransferWebhook(
	ctx context.Context,
	event *models.FlutterwaveWebhookEvent,
	parsed *parsedFlutterwaveWebhook,
) (flutterwaveEventResult, error) {
	if s.payouts == nil && s.conversions == nil {
		return flutterwaveEventResult{}, fmt.Errorf("%w: transfer reconciler is not configured", flutterwave.ErrNotConfigured)
	}

	result, err := s.provider.VerifyTransfer(ctx, parsed.transactionID)
	if err != nil {
		return flutterwaveEventResult{}, err
	}
	if result == nil {
		return flutterwaveEventResult{}, fmt.Errorf("%w: empty transfer verification", flutterwave.ErrInvalidResponse)
	}
	if result.ID != parsed.transactionID {
		return flutterwaveEventResult{}, fmt.Errorf(
			"%w: verified transfer id %d does not match webhook transfer id %d",
			ErrFlutterwaveTransferMismatch,
			result.ID,
			parsed.transactionID,
		)
	}
	if strings.TrimSpace(result.Reference) != parsed.txRef {
		return flutterwaveEventResult{}, fmt.Errorf(
			"%w: verified transfer reference does not match webhook reference",
			ErrFlutterwaveTransferMismatch,
		)
	}

	status := strings.ToLower(strings.TrimSpace(result.Status))
	switch status {
	case "successful", "completed", "failed", "cancelled", "canceled", "reversed":
	default:
		return flutterwaveEventResult{}, fmt.Errorf("%w: %s", ErrFlutterwaveTransferPending, status)
	}

	if s.payouts != nil {
		payout, changed, err := s.payouts.ApplyTransferWebhook(ctx, result)
		if err == nil {
			return payoutWebhookOutcome(payout, changed), nil
		}
		if !errors.Is(err, ErrPayoutNotFound) {
			if errors.Is(err, ErrPayoutInvalidProviderReply) {
				return flutterwaveEventResult{}, fmt.Errorf("%w: %v", ErrFlutterwaveTransferMismatch, err)
			}
			return flutterwaveEventResult{}, err
		}
	}

	if s.conversions != nil {
		conversion, changed, err := s.conversions.ApplyTransferWebhook(ctx, result)
		if err == nil {
			return conversionWebhookOutcome(conversion, changed), nil
		}
		if errors.Is(err, ErrStablecoinConversionNotFound) {
			slog.Warn("flutterwave_webhook.unknown_transfer",
				"event_id", event.ID.String(),
				"provider_transfer_id", parsed.transactionID,
			)
			return flutterwaveEventResult{
				status:  models.FlutterwaveWebhookStatusIgnored,
				outcome: models.FlutterwaveOutcomeUnknownTransfer,
			}, nil
		}
		if errors.Is(err, ErrStablecoinInvalidProviderReply) {
			return flutterwaveEventResult{}, fmt.Errorf("%w: %v", ErrFlutterwaveTransferMismatch, err)
		}
		return flutterwaveEventResult{}, err
	}

	slog.Warn("flutterwave_webhook.unknown_transfer",
		"event_id", event.ID.String(),
		"provider_transfer_id", parsed.transactionID,
	)
	return flutterwaveEventResult{
		status:  models.FlutterwaveWebhookStatusIgnored,
		outcome: models.FlutterwaveOutcomeUnknownTransfer,
	}, nil
}

func payoutWebhookOutcome(payout *models.Payout, changed bool) flutterwaveEventResult {
	if payout == nil {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusIgnored,
			outcome: models.FlutterwaveOutcomeUnknownTransfer,
		}
	}
	if !changed {
		if payout.Status == models.PayoutStatusPaid ||
			payout.Status == models.PayoutStatusFailed ||
			payout.Status == models.PayoutStatusCancelled {
			return flutterwaveEventResult{
				status:  models.FlutterwaveWebhookStatusProcessed,
				outcome: models.FlutterwaveOutcomePayoutAlreadyFinal,
			}
		}
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomePayoutProcessing,
		}
	}
	switch payout.Status {
	case models.PayoutStatusPaid:
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomePayoutPaid,
		}
	case models.PayoutStatusFailed, models.PayoutStatusCancelled:
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomePayoutFailed,
		}
	default:
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomePayoutProcessing,
		}
	}
}

func conversionWebhookOutcome(
	conversion *models.WalletConversion,
	changed bool,
) flutterwaveEventResult {
	if conversion == nil {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusIgnored,
			outcome: models.FlutterwaveOutcomeUnknownTransfer,
		}
	}
	if !changed {
		if conversion.Status == models.WalletConversionStatusCompleted ||
			conversion.Status == models.WalletConversionStatusFailed {
			return flutterwaveEventResult{
				status:  models.FlutterwaveWebhookStatusProcessed,
				outcome: models.FlutterwaveOutcomeConversionAlreadyFinal,
			}
		}
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomeConversionProcessing,
		}
	}
	if conversion.Status == models.WalletConversionStatusCompleted {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomeConversionCompleted,
		}
	}
	if conversion.Status == models.WalletConversionStatusFailed {
		return flutterwaveEventResult{
			status:  models.FlutterwaveWebhookStatusProcessed,
			outcome: models.FlutterwaveOutcomeConversionFailed,
		}
	}
	return flutterwaveEventResult{
		status:  models.FlutterwaveWebhookStatusProcessed,
		outcome: models.FlutterwaveOutcomeConversionProcessing,
	}
}

func validateVerifiedIntent(
	intent *models.PaymentIntent,
	verification *flutterwave.TransactionVerification,
) error {
	intentCurrency := strings.ToUpper(strings.TrimSpace(intent.Currency))
	verifiedCurrency := strings.ToUpper(strings.TrimSpace(verification.Currency))
	if intentCurrency != verifiedCurrency {
		return fmt.Errorf(
			"%w: currency %s does not match intent currency %s",
			ErrFlutterwavePaymentMismatch,
			verifiedCurrency,
			intentCurrency,
		)
	}
	if intent.AmountMinor != verification.AmountMinor {
		return fmt.Errorf(
			"%w: amount %d does not match intent amount %d",
			ErrFlutterwavePaymentMismatch,
			verification.AmountMinor,
			intent.AmountMinor,
		)
	}
	if intent.Provider != "" && intent.Provider != models.PaymentProviderFlutterwave {
		return fmt.Errorf(
			"%w: unsupported intent provider",
			ErrFlutterwavePaymentMismatch,
		)
	}
	return nil
}

func flutterwaveErrorText(err error) string {
	if err == nil {
		return ""
	}
	text := strings.ToValidUTF8(err.Error(), "")
	if len(text) > flutterwaveMaxErrorLen {
		text = text[:flutterwaveMaxErrorLen]
	}
	return text
}
