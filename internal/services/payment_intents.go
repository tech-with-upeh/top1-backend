package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

const (
	// PaymentIntentMinAmountMinor and PaymentIntentMaxAmountMinor bound NGN
	// wallet top-up intents in minor units (100 = 1.00 major; max = 10m major).
	PaymentIntentMinAmountMinor int64 = 100
	PaymentIntentMaxAmountMinor int64 = 1_000_000_000

	maxPaymentIntentIdempotencyKeyLen = 128
	paymentIntentCheckoutTimeout      = 25 * time.Second
	paymentIntentFinalizeTimeout      = 5 * time.Second
	paymentIntentMaxErrorLen          = 1000
	defaultPaymentIntentListLimit     = 20
	maxPaymentIntentListLimit         = 100
)

var (
	ErrPaymentIntentInvalidUserID          = errors.New("invalid payment intent user id")
	ErrPaymentIntentInvalidID              = errors.New("invalid payment intent id")
	ErrPaymentIntentNotFound               = errors.New("payment intent not found")
	ErrPaymentIntentInvalidAmount          = errors.New("payment intent amount is out of range")
	ErrPaymentIntentUnsupportedCurrency    = errors.New("payment intent currency is not supported")
	ErrPaymentIntentInvalidIdempotency     = errors.New("payment intent idempotency key is invalid")
	ErrPaymentIntentIdempotencyConflict    = errors.New("payment intent idempotency key was already used with different payment parameters")
	ErrPaymentIntentNotPayable             = errors.New("payment intent is not payable")
	ErrPaymentIntentCheckoutInProgress     = errors.New("payment intent checkout initialization is already in progress")
	ErrPaymentIntentCheckoutNotConfigured  = errors.New("payment intent checkout is not configured")
	ErrPaymentIntentCheckoutProviderFailed = errors.New("payment intent checkout provider is unavailable")
)

// PaymentIntentCheckoutProvider is implemented by *flutterwave.Client and
// test fakes.
type PaymentIntentCheckoutProvider interface {
	Enabled() bool
	InitializeCheckout(
		ctx context.Context,
		input flutterwave.InitializeCheckoutInput,
	) (*flutterwave.CheckoutSession, error)
}

type PaymentIntentService struct {
	payments    *repo.FlutterwaveRepository
	authRepo    *repo.AuthRepository
	provider    PaymentIntentCheckoutProvider
	redirectURL string
}

func NewPaymentIntentService(
	payments *repo.FlutterwaveRepository,
	authRepo *repo.AuthRepository,
	provider PaymentIntentCheckoutProvider,
	redirectURL string,
) *PaymentIntentService {
	return &PaymentIntentService{
		payments:    payments,
		authRepo:    authRepo,
		provider:    provider,
		redirectURL: strings.TrimSpace(redirectURL),
	}
}

// CreatePaymentIntent creates a server-authoritative wallet top-up intent in the user's single nationality-based base fiat currency.
// An optional per-user idempotency key replays the same intent for identical
// parameters and rejects reuse with different parameters. No provider call is
// made here; InitializePaymentCheckout creates the hosted Flutterwave link.
func (s *PaymentIntentService) CreatePaymentIntent(
	ctx context.Context,
	userID string,
	amountMinor int64,
	rawCurrency string,
	idempotencyKey string,
) (*models.PaymentIntent, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, false, ErrPaymentIntentInvalidUserID
	}

	user, err := s.authRepo.GetUserByID(ctx, parsedUserID.String())
	if err != nil {
		return nil, false, fmt.Errorf("load payment intent user: %w", err)
	}
	baseCurrency := models.BaseCurrencyForNationality(user.Nationality)
	currency := strings.ToUpper(strings.TrimSpace(rawCurrency))
	if currency == "" {
		currency = baseCurrency
	}
	if !models.IsSupportedFiatCurrency(currency) || currency != baseCurrency {
		return nil, false, ErrPaymentIntentUnsupportedCurrency
	}
	if amountMinor < PaymentIntentMinAmountMinor ||
		amountMinor > PaymentIntentMaxAmountMinor {
		return nil, false, ErrPaymentIntentInvalidAmount
	}

	key := strings.TrimSpace(idempotencyKey)
	if err := validatePaymentIntentIdempotencyKey(key); err != nil {
		return nil, false, err
	}

	if key != "" {
		existing, err := s.payments.GetPaymentIntentByUserAndIdempotencyKey(
			ctx,
			parsedUserID,
			key,
		)
		if err == nil {
			return replayPaymentIntent(existing, amountMinor, currency)
		}
		if !errors.Is(err, repo.ErrPaymentIntentNotFound) {
			return nil, false, err
		}
	}

	id := uuid.New()
	intent := &models.PaymentIntent{
		ID:          id,
		UserID:      parsedUserID,
		Provider:    models.PaymentProviderFlutterwave,
		TxRef:       "top1-topup-" + id.String(),
		Currency:    currency,
		AmountMinor: amountMinor,
	}
	if key != "" {
		intent.ClientIdempotencyKey = &key
	}

	created, err := s.payments.CreatePaymentIntent(ctx, intent)
	if err != nil {
		if key != "" && errors.Is(err, repo.ErrPaymentIntentDuplicateIdempotencyKey) {
			existing, getErr := s.payments.GetPaymentIntentByUserAndIdempotencyKey(
				ctx,
				parsedUserID,
				key,
			)
			if getErr != nil {
				return nil, false, getErr
			}
			return replayPaymentIntent(existing, amountMinor, currency)
		}
		return nil, false, err
	}

	return created, true, nil
}

func replayPaymentIntent(
	existing *models.PaymentIntent,
	amountMinor int64,
	currency string,
) (*models.PaymentIntent, bool, error) {
	if existing.Currency != currency || existing.AmountMinor != amountMinor {
		return nil, false, ErrPaymentIntentIdempotencyConflict
	}
	return existing, false, nil
}

func validatePaymentIntentIdempotencyKey(key string) error {
	if key == "" {
		return nil
	}
	if len(key) > maxPaymentIntentIdempotencyKeyLen {
		return ErrPaymentIntentInvalidIdempotency
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x21 || key[i] > 0x7E {
			return ErrPaymentIntentInvalidIdempotency
		}
	}
	return nil
}

// InitializePaymentCheckout idempotently creates and stores a Flutterwave
// Standard Checkout link for one of the authenticated user's payable intents.
// Concurrent initialization returns a conflict; once recorded, the same link
// is returned without another provider call.
func (s *PaymentIntentService) InitializePaymentCheckout(
	ctx context.Context,
	userID string,
	intentID string,
) (*models.PaymentIntent, error) {
	ctx, cancel := context.WithTimeout(ctx, paymentIntentCheckoutTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrPaymentIntentInvalidUserID
	}
	parsedIntentID, err := uuid.Parse(strings.TrimSpace(intentID))
	if err != nil {
		return nil, ErrPaymentIntentInvalidID
	}

	intent, err := s.ownedPaymentIntent(ctx, parsedUserID, parsedIntentID)
	if err != nil {
		return nil, err
	}
	if intent.Status != models.PaymentIntentStatusPending &&
		intent.Status != models.PaymentIntentStatusProcessing {
		return nil, ErrPaymentIntentNotPayable
	}
	if intent.CheckoutURL != nil && strings.TrimSpace(*intent.CheckoutURL) != "" {
		return intent, nil
	}

	if s.provider == nil || !s.provider.Enabled() {
		return nil, ErrPaymentIntentCheckoutNotConfigured
	}
	if !isHTTPURL(s.redirectURL) {
		return nil, ErrPaymentIntentCheckoutNotConfigured
	}

	claimed, ok, err := s.payments.ClaimPaymentIntentCheckoutInitialization(
		ctx,
		intent.ID,
	)
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrPaymentIntentCheckoutInProgress):
			return nil, ErrPaymentIntentCheckoutInProgress
		case errors.Is(err, repo.ErrPaymentIntentStateConflict):
			return nil, ErrPaymentIntentNotPayable
		case errors.Is(err, repo.ErrPaymentIntentNotFound):
			return nil, ErrPaymentIntentNotFound
		default:
			return nil, err
		}
	}
	if !ok {
		if claimed.CheckoutURL != nil && strings.TrimSpace(*claimed.CheckoutURL) != "" {
			return claimed, nil
		}
		return nil, ErrPaymentIntentCheckoutInProgress
	}

	user, err := s.authRepo.GetUserByID(ctx, parsedUserID.String())
	if err != nil {
		s.failCheckoutInitialization(claimed.ID, "load user: "+truncatePaymentIntentError(err.Error()))
		return nil, fmt.Errorf("load user for payment checkout: %w", err)
	}

	phoneNumber := ""
	if user.PhoneNumber != nil {
		phoneNumber = strings.TrimSpace(*user.PhoneNumber)
	}
	customerName := strings.TrimSpace(user.FirstName + " " + user.LastName)

	session, err := s.provider.InitializeCheckout(ctx, flutterwave.InitializeCheckoutInput{
		TxRef:          claimed.TxRef,
		AmountMinor:    claimed.AmountMinor,
		Currency:       claimed.Currency,
		RedirectURL:    s.redirectURL,
		CustomerEmail:  user.Email,
		CustomerName:   customerName,
		CustomerPhone:  phoneNumber,
		Title:          "Top1 wallet top-up",
		Description:    "Fund your Top1 wallet",
		PaymentOptions: flutterwave.DefaultCheckoutPaymentOptions,
		Meta: map[string]any{
			"payment_intent_id": claimed.ID.String(),
			"user_id":           parsedUserID.String(),
		},
	})
	if err != nil {
		safeError := truncatePaymentIntentError(err.Error())
		s.failCheckoutInitialization(claimed.ID, safeError)
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, ErrPaymentIntentCheckoutNotConfigured
		}
		return nil, fmt.Errorf("%w: %s", ErrPaymentIntentCheckoutProviderFailed, safeError)
	}
	if session == nil || strings.TrimSpace(session.Link) == "" {
		s.failCheckoutInitialization(claimed.ID, "provider returned an empty checkout link")
		return nil, fmt.Errorf("%w: empty checkout response", ErrPaymentIntentCheckoutProviderFailed)
	}
	link := strings.TrimSpace(session.Link)
	if len(link) > 2048 || !isHTTPSURL(link) {
		s.failCheckoutInitialization(claimed.ID, "provider returned an invalid checkout link")
		return nil, fmt.Errorf("%w: invalid checkout link", ErrPaymentIntentCheckoutProviderFailed)
	}

	updated, err := s.payments.MarkPaymentIntentCheckoutInitialized(
		ctx,
		claimed.ID,
		link,
	)
	if err != nil {
		if errors.Is(err, repo.ErrPaymentIntentStateConflict) {
			current, getErr := s.payments.GetPaymentIntentByID(ctx, claimed.ID)
			if getErr == nil {
				if current.Status != models.PaymentIntentStatusPending &&
					current.Status != models.PaymentIntentStatusProcessing {
					return nil, ErrPaymentIntentNotPayable
				}
				if current.CheckoutURL != nil && strings.TrimSpace(*current.CheckoutURL) != "" {
					return current, nil
				}
			}
		}
		s.failCheckoutInitialization(claimed.ID, "persist checkout link: "+truncatePaymentIntentError(err.Error()))
		return nil, fmt.Errorf("persist payment checkout link: %w", err)
	}

	slog.Info("payment_intent.checkout_initialized",
		"intent_id", updated.ID.String(),
		"user_id", parsedUserID.String(),
	)
	return updated, nil
}

// ListPaymentIntents returns wallet top-up intents owned by the authenticated
// user, newest first.
func (s *PaymentIntentService) ListPaymentIntents(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.PaymentIntentListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrPaymentIntentInvalidUserID
	}
	if limit <= 0 {
		limit = defaultPaymentIntentListLimit
	}
	if limit > maxPaymentIntentListLimit {
		limit = maxPaymentIntentListLimit
	}
	if offset < 0 {
		offset = 0
	}
	intents, err := s.payments.ListPaymentIntentsByUser(ctx, parsedUserID, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.PaymentIntentListResponse{
		PaymentIntents: intents,
		Limit:          limit,
		Offset:         offset,
	}, nil
}

// GetPaymentIntent returns one intent owned by the authenticated user.
func (s *PaymentIntentService) GetPaymentIntent(
	ctx context.Context,
	userID string,
	intentID string,
) (*models.PaymentIntent, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrPaymentIntentInvalidUserID
	}
	parsedIntentID, err := uuid.Parse(strings.TrimSpace(intentID))
	if err != nil {
		return nil, ErrPaymentIntentInvalidID
	}
	return s.ownedPaymentIntent(ctx, parsedUserID, parsedIntentID)
}

func (s *PaymentIntentService) ownedPaymentIntent(
	ctx context.Context,
	userID uuid.UUID,
	intentID uuid.UUID,
) (*models.PaymentIntent, error) {
	intent, err := s.payments.GetPaymentIntentByID(ctx, intentID)
	if err != nil {
		if errors.Is(err, repo.ErrPaymentIntentNotFound) {
			return nil, ErrPaymentIntentNotFound
		}
		return nil, err
	}
	if intent.UserID != userID {
		return nil, ErrPaymentIntentNotFound
	}
	return intent, nil
}

func (s *PaymentIntentService) failCheckoutInitialization(
	id uuid.UUID,
	errorText string,
) {
	failCtx, cancel := context.WithTimeout(context.Background(), paymentIntentFinalizeTimeout)
	defer cancel()

	if _, err := s.payments.MarkPaymentIntentCheckoutInitializationFailed(
		failCtx,
		id,
		truncatePaymentIntentError(errorText),
	); err != nil {
		slog.Error("payment_intent.mark_checkout_failed_error",
			"intent_id", id.String(),
			"error", err,
		)
	}
}

func truncatePaymentIntentError(text string) string {
	text = strings.ToValidUTF8(text, "")
	if len(text) > paymentIntentMaxErrorLen {
		text = text[:paymentIntentMaxErrorLen]
	}
	return text
}

func isHTTPURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "https" || parsed.Scheme == "http"
}

func isHTTPSURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && parsed.Scheme == "https" && parsed.Host != ""
}
