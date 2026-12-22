package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

const (
	PayoutMinAmountMinor int64 = 100
	PayoutMaxAmountMinor int64 = 1_000_000_000

	defaultPayoutListLimit = 20
	maxPayoutListLimit     = 100
	payoutOperationTimeout = 25 * time.Second
	payoutFinalizeTimeout  = 5 * time.Second
	payoutMaxErrorLen      = 1000
)

var (
	ErrPayoutsDisabled                  = errors.New("payouts are disabled")
	ErrPayoutsNotConfigured             = errors.New("payouts are not configured")
	ErrPayoutInvalidUserID              = errors.New("invalid payout user id")
	ErrPayoutInvalidID                  = errors.New("invalid payout id")
	ErrPayoutNotFound                   = errors.New("payout not found")
	ErrPayoutInvalidAmount              = errors.New("payout amount is out of range")
	ErrPayoutInvalidCurrency            = errors.New("payout currency is not supported")
	ErrPayoutCorridorNotAllowed         = errors.New("payout corridor is not allowed")
	ErrPayoutStablecoinDisabled         = errors.New("stablecoin payouts are disabled")
	ErrPayoutInvalidBankCode            = errors.New("payout bank code is invalid")
	ErrPayoutInvalidAccountNumber       = errors.New("payout account number is invalid")
	ErrPayoutInvalidAccountName         = errors.New("payout account name is invalid")
	ErrPayoutInvalidMeta                = errors.New("payout beneficiary meta is invalid")
	ErrPayoutInvalidIdempotency         = errors.New("payout idempotency key is invalid")
	ErrPayoutIdempotencyConflict        = errors.New("payout idempotency key was already used with different parameters")
	ErrPayoutInsufficientFunds          = errors.New("insufficient available wallet balance")
	ErrPayoutProviderFailed             = errors.New("payout provider is unavailable")
	ErrPayoutInvalidProviderReply       = errors.New("payout provider returned an invalid response")
	ErrPayoutStateConflict              = errors.New("payout state does not allow this operation")
	ErrPayoutInvalidDestinationCurrency = errors.New("payout destination currency is not supported")
	ErrPayoutInvalidDestinationType     = errors.New("payout destination type is not supported")
	ErrPayoutInvalidDestinationAmount   = errors.New("payout destination amount is invalid")
)

// PayoutCorridorError describes why a payout corridor was rejected and which
// corridor is required for the source wallet currency and destination type.
type PayoutCorridorError struct {
	Required string
	Reason   string
	Allowed  []string
}

func (e *PayoutCorridorError) Error() string {
	if e == nil {
		return ErrPayoutCorridorNotAllowed.Error()
	}
	if e.Required != "" {
		return "payout corridor " + e.Required + " is not enabled: " + e.Reason
	}
	return "payout corridor is not allowed: " + e.Reason
}

func (e *PayoutCorridorError) Unwrap() error {
	return ErrPayoutCorridorNotAllowed
}

func (s *PayoutService) allowedCorridors() []string {
	allowed := make([]string, 0, len(s.corridors))
	for corridor := range s.corridors {
		allowed = append(allowed, corridor)
	}
	sort.Strings(allowed)
	return allowed
}

func (s *PayoutService) corridorError(required string, reason string) error {
	return &PayoutCorridorError{
		Required: required,
		Reason:   reason,
		Allowed:  s.allowedCorridors(),
	}
}

func inferredPayoutCorridor(currency string, destinationType string) string {
	if destinationType == models.PayoutDestinationTypeCrypto {
		return currency + "_STABLECOIN"
	}
	return currency + "_BANK"
}

type PayoutProvider interface {
	Enabled() bool
	InitiateTransfer(
		ctx context.Context,
		input flutterwave.InitiateTransferInput,
	) (*flutterwave.TransferResult, error)
	VerifyTransfer(ctx context.Context, transferID int64) (*flutterwave.TransferResult, error)
}

type PayoutService struct {
	payouts           *repo.PayoutRepository
	ledgerRepo        *repo.LedgerRepository
	ledgerService     *LedgerService
	provider          PayoutProvider
	encryptionKey     string
	payoutsEnabled    bool
	stablecoinEnabled bool
	corridors         map[string]struct{}
	referenceSuffix   string
	merchantID        string
}

func NewPayoutService(
	payouts *repo.PayoutRepository,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	provider PayoutProvider,
	encryptionKey string,
	payoutsEnabled bool,
	corridors []string,
	stablecoinEnabled bool,
	referenceSuffix string,
) *PayoutService {
	allowed := make(map[string]struct{}, len(corridors))
	for _, corridor := range corridors {
		normalized := strings.ToUpper(strings.TrimSpace(corridor))
		if normalized != "" {
			allowed[normalized] = struct{}{}
		}
	}
	return &PayoutService{
		payouts:           payouts,
		ledgerRepo:        ledgerRepo,
		ledgerService:     ledgerService,
		provider:          provider,
		encryptionKey:     strings.TrimSpace(encryptionKey),
		payoutsEnabled:    payoutsEnabled,
		stablecoinEnabled: stablecoinEnabled,
		corridors:         allowed,
		referenceSuffix:   strings.TrimSpace(referenceSuffix),
	}
}

// SetStablecoinMerchantID configures the Flutterwave merchant ID used for
// fiat <-> stablecoin conversion transfers. It is optional so existing
// fiat-only deployments and tests continue to work.
func (s *PayoutService) SetStablecoinMerchantID(merchantID string) {
	s.merchantID = strings.TrimSpace(merchantID)
}

// PayoutQuoteProvider is the optional quote interface implemented by
// *flutterwave.Client and quote-capable test fakes.
type PayoutQuoteProvider interface {
	GetTransferFee(
		ctx context.Context,
		amountMinor int64,
		currency string,
		debitCurrency string,
		transferType string,
	) (*flutterwave.TransferFeeResult, error)
	GetTransferRate(
		ctx context.Context,
		destinationAmountMinor int64,
		destinationCurrency string,
		sourceCurrency string,
	) (*flutterwave.TransferRateResult, error)
}

// PayoutRequest is the extended payout creation request. AmountMinor is the
// source wallet debit for same-currency bank payouts; for cross-currency fiat
// and USDT/USDC payouts DestinationAmountMinor is required and the source debit
// is calculated from the provider quote.
type PayoutRequest struct {
	UserID                 string
	AmountMinor            int64
	Currency               string
	DestinationCurrency    string
	DestinationType        string
	DestinationAmountMinor int64
	Corridor               string
	AccountBank            string
	AccountNumber          string
	AccountName            string
	Meta                   map[string]string
	IdempotencyKey         string
}

// CreatePayout creates a payout without extra beneficiary meta.
func (s *PayoutService) CreatePayout(
	ctx context.Context,
	userID string,
	amountMinor int64,
	rawCurrency string,
	rawCorridor string,
	bankCode string,
	accountNumber string,
	accountName string,
	idempotencyKey string,
) (*models.Payout, bool, error) {
	return s.CreatePayoutWithMeta(
		ctx,
		userID,
		amountMinor,
		rawCurrency,
		rawCorridor,
		bankCode,
		accountNumber,
		accountName,
		nil,
		idempotencyKey,
	)
}

// CreatePayoutWithMeta reserves funds from the user's available wallet into the
// payout_pending liability, initiates a Flutterwave transfer, and applies the
// initial provider status. Provider fees are recorded separately as
// provider_fee_expense and never netted from the payout amount. Meta carries
// corridor-specific beneficiary details (for example USD routing/SWIFT data)
// and is encrypted at rest.
func (s *PayoutService) CreatePayoutWithMeta(
	ctx context.Context,
	userID string,
	amountMinor int64,
	rawCurrency string,
	rawCorridor string,
	bankCode string,
	accountNumber string,
	accountName string,
	meta map[string]string,
	idempotencyKey string,
) (*models.Payout, bool, error) {
	return s.CreatePayoutAdvanced(ctx, PayoutRequest{
		UserID:         userID,
		AmountMinor:    amountMinor,
		Currency:       rawCurrency,
		Corridor:       rawCorridor,
		AccountBank:    bankCode,
		AccountNumber:  accountNumber,
		AccountName:    accountName,
		Meta:           meta,
		IdempotencyKey: idempotencyKey,
	})
}

// QuotePayout returns an explicit quote for a fiat bank or stablecoin payout.
func (s *PayoutService) QuotePayout(
	ctx context.Context,
	userID string,
	rawCurrency string,
	rawDestinationCurrency string,
	rawDestinationType string,
	destinationAmountMinor int64,
) (*models.PayoutQuote, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrPayoutInvalidUserID
	}
	if !s.payoutsEnabled {
		return nil, ErrPayoutsDisabled
	}
	wallets, err := s.ledgerRepo.EnsureUserWallets(ctx, parsedUserID)
	if err != nil || len(wallets) == 0 {
		return nil, fmt.Errorf("load payout user wallet: %w", err)
	}
	sourceCurrency := strings.ToUpper(strings.TrimSpace(rawCurrency))
	if sourceCurrency == "" {
		sourceCurrency = wallets[0].Currency
	}
	if sourceCurrency != wallets[0].Currency {
		return nil, ErrPayoutInvalidCurrency
	}
	destinationCurrency := strings.ToUpper(strings.TrimSpace(rawDestinationCurrency))
	if destinationCurrency == "" {
		destinationCurrency = sourceCurrency
	}
	destinationType, err := s.resolvePayoutDestinationType(destinationCurrency, rawDestinationType)
	if err != nil {
		return nil, err
	}
	if destinationAmountMinor <= 0 {
		return nil, ErrPayoutInvalidAmount
	}
	if err := validatePayoutAmountRange(destinationAmountMinor, destinationCurrency); err != nil {
		return nil, err
	}
	return s.buildPayoutQuote(ctx, sourceCurrency, destinationCurrency, destinationType, destinationAmountMinor)
}

func (s *PayoutService) resolvePayoutDestinationType(
	destinationCurrency string,
	rawType string,
) (string, error) {
	if !models.IsSupportedCurrency(destinationCurrency) {
		return "", ErrPayoutInvalidDestinationCurrency
	}
	if models.IsSupportedStablecoin(destinationCurrency) {
		destinationType := strings.ToLower(strings.TrimSpace(rawType))
		if destinationType == "" {
			destinationType = models.PayoutDestinationTypeCrypto
		}
		if destinationType != models.PayoutDestinationTypeCrypto {
			return "", ErrPayoutInvalidDestinationType
		}
		return destinationType, nil
	}
	if !models.IsSupportedFiatCurrency(destinationCurrency) {
		return "", ErrPayoutInvalidDestinationCurrency
	}
	destinationType := strings.ToLower(strings.TrimSpace(rawType))
	if destinationType == "" {
		destinationType = models.PayoutDestinationTypeBank
	}
	if destinationType != models.PayoutDestinationTypeBank {
		return "", ErrPayoutInvalidDestinationType
	}
	return destinationType, nil
}

func (s *PayoutService) buildPayoutQuote(
	ctx context.Context,
	sourceCurrency string,
	destinationCurrency string,
	destinationType string,
	destinationAmountMinor int64,
) (*models.PayoutQuote, error) {
	if destinationType == models.PayoutDestinationTypeCrypto && !s.stablecoinEnabled {
		return nil, ErrPayoutStablecoinDisabled
	}
	if destinationType == models.PayoutDestinationTypeBank &&
		destinationCurrency == sourceCurrency {
		quote := &models.PayoutQuote{
			SourceCurrency:         sourceCurrency,
			SourceAmountMinor:      destinationAmountMinor,
			DestinationCurrency:    destinationCurrency,
			DestinationType:        destinationType,
			DestinationAmountMinor: destinationAmountMinor,
			RecipientAmountMinor:   destinationAmountMinor,
			ProviderFeeCurrency:    destinationCurrency,
			Rate:                   "1",
		}
		if s.provider != nil && s.provider.Enabled() {
			if quoteProvider, ok := s.provider.(PayoutQuoteProvider); ok {
				fee, err := quoteProvider.GetTransferFee(
					ctx,
					destinationAmountMinor,
					destinationCurrency,
					"",
					"account",
				)
				if err != nil {
					return nil, quoteProviderError(err)
				}
				quote.ProviderFeeMinor, quote.ProviderFeeCurrency = normalizedFeeQuote(fee, destinationCurrency)
			}
		}
		return quote, nil
	}
	quoteProvider, ok := s.provider.(PayoutQuoteProvider)
	if !ok || s.provider == nil || !s.provider.Enabled() {
		return nil, ErrPayoutsNotConfigured
	}
	if destinationType == models.PayoutDestinationTypeCrypto && s.merchantID == "" {
		return nil, ErrPayoutsNotConfigured
	}

	if destinationType == models.PayoutDestinationTypeBank {
		rate, err := quoteProvider.GetTransferRate(
			ctx,
			destinationAmountMinor,
			destinationCurrency,
			sourceCurrency,
		)
		if err != nil {
			return nil, quoteProviderError(err)
		}
		if rate == nil || rate.SourceAmountMinor <= 0 ||
			!strings.EqualFold(rate.SourceCurrency, sourceCurrency) ||
			!strings.EqualFold(rate.DestinationCurrency, destinationCurrency) {
			return nil, ErrPayoutInvalidProviderReply
		}
		if err := validatePayoutAmountRange(rate.SourceAmountMinor, sourceCurrency); err != nil {
			return nil, err
		}
		fee, err := quoteProvider.GetTransferFee(
			ctx,
			destinationAmountMinor,
			destinationCurrency,
			sourceCurrency,
			"account",
		)
		if err != nil {
			return nil, quoteProviderError(err)
		}
		feeMinor, feeCurrency := normalizedFeeQuote(fee, destinationCurrency)
		return &models.PayoutQuote{
			SourceCurrency:         sourceCurrency,
			SourceAmountMinor:      rate.SourceAmountMinor,
			DestinationCurrency:    destinationCurrency,
			DestinationType:        destinationType,
			DestinationAmountMinor: destinationAmountMinor,
			RecipientAmountMinor:   destinationAmountMinor,
			ProviderFeeMinor:       feeMinor,
			ProviderFeeCurrency:    feeCurrency,
			Rate:                   rate.Rate,
		}, nil
	}

	// Crypto (USDT/USDC) payout: first convert fiat to stablecoin, then send
	// the stablecoin transfer. The payout fee is deducted by Flutterwave from
	// the stablecoin transfer amount; the conversion fee is explicit too.
	payoutFee, err := quoteProvider.GetTransferFee(
		ctx,
		destinationAmountMinor,
		destinationCurrency,
		"",
		"crypto",
	)
	if err != nil {
		return nil, quoteProviderError(err)
	}
	payoutFeeMinor, payoutFeeCurrency := normalizedFeeQuote(payoutFee, destinationCurrency)
	if payoutFeeCurrency != destinationCurrency {
		return nil, ErrPayoutInvalidProviderReply
	}

	conversionAmount := destinationAmountMinor
	conversionFeeMinor := int64(0)
	for i := 0; i < 4; i++ {
		conversionFee, err := quoteProvider.GetTransferFee(
			ctx,
			conversionAmount,
			destinationCurrency,
			sourceCurrency,
			"wallet",
		)
		if err != nil {
			return nil, quoteProviderError(err)
		}
		feeMinor, feeCurrency := normalizedFeeQuote(conversionFee, destinationCurrency)
		if feeCurrency != destinationCurrency {
			if feeCurrency == sourceCurrency {
				feeMinor = 0
			} else {
				return nil, ErrPayoutInvalidProviderReply
			}
		}
		conversionFeeMinor = feeMinor
		needed := destinationAmountMinor + feeMinor
		if needed <= conversionAmount {
			break
		}
		conversionAmount = needed
	}
	// Re-query the conversion fee at the final gross stablecoin amount so the
	// stored quote reflects the fee that will actually be charged.
	if finalFee, err := quoteProvider.GetTransferFee(
		ctx,
		conversionAmount,
		destinationCurrency,
		sourceCurrency,
		"wallet",
	); err == nil {
		feeMinor, feeCurrency := normalizedFeeQuote(finalFee, destinationCurrency)
		if feeCurrency == destinationCurrency {
			conversionFeeMinor = feeMinor
			if destinationAmountMinor+conversionFeeMinor > conversionAmount {
				conversionAmount = destinationAmountMinor + conversionFeeMinor
			}
		}
	}
	rate, err := quoteProvider.GetTransferRate(
		ctx,
		conversionAmount,
		destinationCurrency,
		sourceCurrency,
	)
	if err != nil {
		return nil, quoteProviderError(err)
	}
	if rate == nil || rate.SourceAmountMinor <= 0 ||
		!strings.EqualFold(rate.SourceCurrency, sourceCurrency) ||
		!strings.EqualFold(rate.DestinationCurrency, destinationCurrency) {
		return nil, ErrPayoutInvalidProviderReply
	}
	if err := validatePayoutAmountRange(rate.SourceAmountMinor, sourceCurrency); err != nil {
		return nil, err
	}
	recipientAmount := destinationAmountMinor - payoutFeeMinor
	if recipientAmount < 0 {
		recipientAmount = 0
	}
	return &models.PayoutQuote{
		SourceCurrency:         sourceCurrency,
		SourceAmountMinor:      rate.SourceAmountMinor,
		DestinationCurrency:    destinationCurrency,
		DestinationType:        destinationType,
		DestinationAmountMinor: destinationAmountMinor,
		RecipientAmountMinor:   recipientAmount,
		ProviderFeeMinor:       payoutFeeMinor,
		ProviderFeeCurrency:    payoutFeeCurrency,
		ConversionAmountMinor:  conversionAmount,
		ConversionFeeMinor:     conversionFeeMinor,
		ConversionFeeCurrency:  destinationCurrency,
		Rate:                   rate.Rate,
	}, nil
}

func normalizedFeeQuote(
	fee *flutterwave.TransferFeeResult,
	fallbackCurrency string,
) (int64, string) {
	if fee == nil {
		return 0, fallbackCurrency
	}
	currency := strings.ToUpper(strings.TrimSpace(fee.Currency))
	if currency == "" {
		currency = fallbackCurrency
	}
	return fee.FeeMinor, currency
}

func quoteProviderError(err error) error {
	if errors.Is(err, flutterwave.ErrNotConfigured) {
		return ErrPayoutsNotConfigured
	}
	if errors.Is(err, flutterwave.ErrInvalidResponse) {
		return ErrPayoutInvalidProviderReply
	}
	return fmt.Errorf("%w: %s", ErrPayoutProviderFailed, sanitizePayoutError(err.Error(), ""))
}

func validatePayoutAmountRange(amountMinor int64, currency string) error {
	if amountMinor <= 0 {
		return ErrPayoutInvalidAmount
	}
	decimals := models.CurrencyDecimals(currency)
	minAmount := int64(100)
	maxAmount := int64(1_000_000_000)
	if decimals == 6 {
		minAmount = 1_000_000
		maxAmount = 1_000_000_000_000
	}
	if amountMinor < minAmount || amountMinor > maxAmount {
		return ErrPayoutInvalidAmount
	}
	return nil
}

// CreatePayoutAdvanced creates a fiat bank payout (same or cross-currency) or
// a stablecoin payout to an external USDT/USDC wallet. Stablecoin payouts are
// durable two-leg Flutterwave flows: fiat -> stablecoin conversion followed by
// stablecoin payout. Fees are recorded explicitly on the payout.
func (s *PayoutService) CreatePayoutAdvanced(
	ctx context.Context,
	request PayoutRequest,
) (*models.Payout, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(request.UserID))
	if err != nil {
		return nil, false, ErrPayoutInvalidUserID
	}
	if !s.payoutsEnabled {
		return nil, false, ErrPayoutsDisabled
	}

	wallets, err := s.ledgerRepo.EnsureUserWallets(ctx, parsedUserID)
	if err != nil || len(wallets) == 0 {
		return nil, false, fmt.Errorf("load payout user wallet: %w", err)
	}
	baseCurrency := wallets[0].Currency
	currency := strings.ToUpper(strings.TrimSpace(request.Currency))
	if currency == "" {
		currency = baseCurrency
	}
	if !models.IsSupportedFiatCurrency(currency) || currency != baseCurrency {
		return nil, false, ErrPayoutInvalidCurrency
	}

	destinationCurrency := strings.ToUpper(strings.TrimSpace(request.DestinationCurrency))
	if destinationCurrency == "" {
		destinationCurrency = currency
	}
	destinationType, err := s.resolvePayoutDestinationType(destinationCurrency, request.DestinationType)
	if err != nil {
		return nil, false, err
	}
	requiredCorridor := inferredPayoutCorridor(currency, destinationType)
	corridor := strings.ToUpper(strings.TrimSpace(request.Corridor))
	if corridor == "" {
		corridor = requiredCorridor
	}
	if len(corridor) > 64 {
		return nil, false, s.corridorError(requiredCorridor, "corridor name is too long")
	}
	if strings.Contains(corridor, "STABLECOIN") && !s.stablecoinEnabled {
		return nil, false, ErrPayoutStablecoinDisabled
	}
	if _, ok := s.corridors[corridor]; !ok {
		return nil, false, s.corridorError(requiredCorridor, "corridor is not enabled for this deployment")
	}
	if underscore := strings.IndexByte(corridor, '_'); underscore > 0 {
		prefix := corridor[:underscore]
		if len(prefix) == 3 && prefix != currency {
			return nil, false, s.corridorError(requiredCorridor, "corridor prefix must match the wallet base currency")
		}
	}
	if destinationType == models.PayoutDestinationTypeCrypto {
		if !s.stablecoinEnabled {
			return nil, false, ErrPayoutStablecoinDisabled
		}
		if !strings.Contains(corridor, "STABLECOIN") {
			return nil, false, s.corridorError(currency+"_STABLECOIN", "stablecoin payouts require a STABLECOIN corridor")
		}
		if s.merchantID == "" {
			return nil, false, ErrPayoutsNotConfigured
		}
	} else if strings.Contains(corridor, "STABLECOIN") {
		return nil, false, s.corridorError(currency+"_BANK", "bank payouts require a BANK corridor")
	}

	amountMinor := request.AmountMinor
	destinationAmountMinor := request.DestinationAmountMinor
	conversionAmountMinor := int64(0)
	if destinationType == models.PayoutDestinationTypeBank && destinationCurrency == currency {
		if destinationAmountMinor == 0 {
			destinationAmountMinor = amountMinor
		}
		if amountMinor < PayoutMinAmountMinor || amountMinor > PayoutMaxAmountMinor {
			return nil, false, ErrPayoutInvalidAmount
		}
		if err := validatePayoutAmountRange(destinationAmountMinor, destinationCurrency); err != nil {
			return nil, false, err
		}
		if destinationAmountMinor != amountMinor {
			return nil, false, ErrPayoutInvalidDestinationAmount
		}
	} else {
		if destinationAmountMinor <= 0 {
			if amountMinor > 0 {
				return nil, false, ErrPayoutInvalidDestinationAmount
			}
			return nil, false, ErrPayoutInvalidAmount
		}
		if err := validatePayoutAmountRange(destinationAmountMinor, destinationCurrency); err != nil {
			return nil, false, err
		}
		quote, err := s.buildPayoutQuote(ctx, currency, destinationCurrency, destinationType, destinationAmountMinor)
		if err != nil {
			return nil, false, err
		}
		amountMinor = quote.SourceAmountMinor
		conversionAmountMinor = quote.ConversionAmountMinor
	}

	bankCode := strings.TrimSpace(request.AccountBank)
	accountNumber := strings.TrimSpace(request.AccountNumber)
	accountName := strings.TrimSpace(request.AccountName)
	if len(accountName) > 128 {
		return nil, false, ErrPayoutInvalidAccountName
	}
	normalizedMeta, err := normalizePayoutMeta(request.Meta)
	if err != nil {
		return nil, false, err
	}
	if destinationType == models.PayoutDestinationTypeCrypto {
		bankCode = models.NormalizeStablecoinNetwork(bankCode)
		if !models.IsSupportedStablecoinNetwork(bankCode) {
			return nil, false, ErrPayoutInvalidBankCode
		}
		if !isValidStablecoinPayoutAddress(bankCode, accountNumber) {
			return nil, false, ErrPayoutInvalidAccountNumber
		}
	} else if destinationCurrency == models.CurrencyUSD {
		if bankCode == "" {
			if accountName == "" {
				return nil, false, ErrPayoutInvalidAccountName
			}
			if !isValidInternationalPayoutAccountNumber(accountNumber) {
				return nil, false, ErrPayoutInvalidAccountNumber
			}
			if err := validateInternationalUSDPayoutMeta(normalizedMeta); err != nil {
				return nil, false, err
			}
		} else {
			if len(bankCode) > 64 {
				return nil, false, ErrPayoutInvalidBankCode
			}
			if !isValidPayoutAccountNumber(accountNumber) {
				return nil, false, ErrPayoutInvalidAccountNumber
			}
		}
	} else {
		if bankCode == "" || len(bankCode) > 64 {
			return nil, false, ErrPayoutInvalidBankCode
		}
		if !isValidPayoutAccountNumber(accountNumber) {
			return nil, false, ErrPayoutInvalidAccountNumber
		}
	}

	key := strings.TrimSpace(request.IdempotencyKey)
	if err := validatePaymentIntentIdempotencyKey(key); err != nil {
		return nil, false, ErrPayoutInvalidIdempotency
	}
	if s.provider == nil || !s.provider.Enabled() {
		return nil, false, ErrPayoutsNotConfigured
	}
	encryptionKey, err := parsePaymentsEncryptionKey(s.encryptionKey)
	if err != nil {
		return nil, false, ErrPayoutsNotConfigured
	}
	detailsEncrypted, detailsJSON, err := encryptPayoutDetails(normalizedMeta, encryptionKey)
	if err != nil {
		return nil, false, fmt.Errorf("encrypt payout details: %w", err)
	}
	last4 := accountNumber[len(accountNumber)-4:]

	var (
		payout  *models.Payout
		created bool
	)
	if key != "" {
		existing, err := s.payouts.GetPayoutByUserAndIdempotencyKey(ctx, parsedUserID, key)
		if err == nil {
			payout, created, err = s.replayOrResumePayout(
				existing,
				parsedUserID,
				amountMinor,
				currency,
				destinationCurrency,
				destinationType,
				destinationAmountMinor,
				corridor,
				bankCode,
				accountName,
				last4,
				encryptionKey,
				accountNumber,
				detailsJSON,
			)
			if err != nil || payout.Status != models.PayoutStatusPending {
				return payout, created, err
			}
		} else if !errors.Is(err, repo.ErrPayoutNotFound) {
			return nil, false, err
		}
	}

	if payout == nil {
		id := uuid.New()
		encryptedAccount, err := encryptPaymentIdentity(accountNumber, encryptionKey)
		if err != nil {
			return nil, false, fmt.Errorf("encrypt payout account number: %w", err)
		}
		var keyPtr *string
		if key != "" {
			keyPtr = &key
		}
		var accountNamePtr *string
		if accountName != "" {
			accountNamePtr = &accountName
		}
		createdPayout, err := s.payouts.CreatePayout(ctx, &models.Payout{
			ID:                     id,
			UserID:                 parsedUserID,
			Provider:               models.PaymentProviderFlutterwave,
			ProviderReference:      "top1-payout-" + id.String() + s.referenceSuffix,
			ClientIdempotencyKey:   keyPtr,
			Currency:               currency,
			AmountMinor:            amountMinor,
			DestinationCurrency:    destinationCurrency,
			DestinationType:        destinationType,
			DestinationAmountMinor: destinationAmountMinor,
			ConversionAmountMinor:  conversionAmountMinor,
			Corridor:               corridor,
			AccountBank:            bankCode,
			AccountNumberEncrypted: encryptedAccount,
			AccountNumberLast4:     last4,
			AccountName:            accountNamePtr,
			PayoutDetailsEncrypted: detailsEncrypted,
		})
		if err != nil {
			if errors.Is(err, repo.ErrPayoutDuplicateIdempotency) && key != "" {
				existing, getErr := s.payouts.GetPayoutByUserAndIdempotencyKey(ctx, parsedUserID, key)
				if getErr != nil {
					return nil, false, getErr
				}
				payout, created, err = s.replayOrResumePayout(
					existing,
					parsedUserID,
					amountMinor,
					currency,
					destinationCurrency,
					destinationType,
					destinationAmountMinor,
					corridor,
					bankCode,
					accountName,
					last4,
					encryptionKey,
					accountNumber,
					detailsJSON,
				)
				if err != nil || payout.Status != models.PayoutStatusPending {
					return payout, created, err
				}
			} else {
				return nil, false, err
			}
		} else {
			payout = createdPayout
			created = true
		}
	}

	storedAccount, err := decryptPaymentIdentity(payout.AccountNumberEncrypted, encryptionKey)
	if err != nil || storedAccount != accountNumber {
		return nil, false, ErrPayoutIdempotencyConflict
	}

	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, parsedUserID); err != nil {
		return nil, false, fmt.Errorf("ensure payout user wallets: %w", err)
	}
	_, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(ctx, parsedUserID, payout.Currency)
	if err != nil {
		return nil, false, fmt.Errorf("get payout available wallet: %w", err)
	}
	pendingAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.PayoutPendingAccountKey(models.PaymentProviderFlutterwave, payout.Currency),
		models.LedgerAccountTypePayoutPending,
		payout.Currency,
		nil,
		nil,
	)
	if err != nil {
		return nil, false, fmt.Errorf("ensure payout pending account: %w", err)
	}
	paymentMethod := "bank_transfer"
	if payout.DestinationType == models.PayoutDestinationTypeCrypto {
		paymentMethod = "crypto_transfer"
	}
	reserveTx, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "payout:reserve:" + payout.ID.String(),
		Description:    "Reserve payout " + payout.ProviderReference,
		Currency:       payout.Currency,
		Metadata: map[string]any{
			"source":                   "payout_reserve",
			"provider":                 models.PaymentProviderFlutterwave,
			"provider_reference":       payout.ProviderReference,
			"payment_method":           paymentMethod,
			"payout_id":                payout.ID.String(),
			"user_id":                  parsedUserID.String(),
			"corridor":                 payout.Corridor,
			"destination_currency":     payout.DestinationCurrency,
			"destination_type":         payout.DestinationType,
			"destination_amount_minor": payout.DestinationAmountMinor,
		},
		Entries: []PostingEntry{
			{
				AccountID:   availableAccountID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: payout.AmountMinor,
			},
			{
				AccountID:   pendingAccount.ID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: payout.AmountMinor,
			},
		},
	})
	if err != nil {
		if errors.Is(err, ErrLedgerInsufficientFunds) {
			s.markPayoutFailed(ctx, payout, "insufficient_funds", "insufficient available wallet balance")
			return nil, false, ErrPayoutInsufficientFunds
		}
		return nil, false, fmt.Errorf("post payout reservation: %w", err)
	}

	claimed, err := s.payouts.ClaimPayoutProcessing(ctx, payout.ID, reserveTx.ID)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.payouts.GetPayoutByID(ctx, payout.ID)
			if getErr != nil {
				return nil, false, getErr
			}
			return current, false, nil
		}
		return nil, false, err
	}

	claimedMeta, err := decryptPayoutDetailsMap(claimed.PayoutDetailsEncrypted, encryptionKey)
	if err != nil {
		safeError := truncatePayoutError(err.Error())
		s.markPayoutFailedAndRelease(ctx, claimed, "error", safeError)
		return nil, false, fmt.Errorf("decrypt payout details: %w", err)
	}

	if claimed.DestinationType == models.PayoutDestinationTypeCrypto {
		return s.initiateCryptoPayoutConversion(ctx, claimed, accountNumber, 0)
	}

	input := flutterwave.InitiateTransferInput{
		Reference:     claimed.ProviderReference,
		AmountMinor:   claimed.DestinationAmountMinor,
		Currency:      claimed.DestinationCurrency,
		AccountBank:   claimed.AccountBank,
		AccountNumber: accountNumber,
		AccountName:   accountName,
		Narration:     "Top1 payout " + claimed.ProviderReference,
		Meta:          claimedMeta,
	}
	if claimed.DestinationCurrency != claimed.Currency {
		input.DebitCurrency = claimed.Currency
	}
	result, err := s.provider.InitiateTransfer(ctx, input)
	if err != nil {
		safeError := sanitizePayoutError(err.Error(), accountNumber)
		if isDefinitePayoutProviderRejection(err) {
			s.markPayoutFailedAndRelease(ctx, claimed, "error", safeError)
		} else {
			s.markPayoutAmbiguous(ctx, claimed, "ambiguous_error", "provider outcome ambiguous: "+safeError)
		}
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, false, ErrPayoutsNotConfigured
		}
		return nil, false, fmt.Errorf("%w: %s", ErrPayoutProviderFailed, safeError)
	}
	if err := validateFinalPayoutTransferResult(claimed, result); err != nil {
		s.markPayoutAmbiguous(ctx, claimed, "invalid_response", "provider transfer details do not match payout")
		return nil, false, ErrPayoutInvalidProviderReply
	}

	updated, err := s.payouts.MarkPayoutProviderProcessing(
		ctx,
		claimed.ID,
		strconv.FormatInt(result.ID, 10),
		result.Status,
	)
	if err != nil {
		safeError := sanitizePayoutError(err.Error(), accountNumber)
		s.markPayoutAmbiguous(ctx, claimed, "error", "persist provider transfer: "+safeError)
		return nil, false, fmt.Errorf("persist payout provider transfer: %w", err)
	}

	final, err := s.applyTransferResult(ctx, updated, result)
	if err != nil {
		return nil, false, err
	}
	slog.Info("payout.created",
		"payout_id", final.ID.String(),
		"user_id", parsedUserID.String(),
		"amount_minor", final.AmountMinor,
		"currency", final.Currency,
		"destination_currency", final.DestinationCurrency,
		"destination_type", final.DestinationType,
		"status", final.Status,
	)
	return final, created, nil
}

func validateFinalPayoutTransferResult(
	payout *models.Payout,
	result *flutterwave.TransferResult,
) error {
	if payout == nil || result == nil || result.ID <= 0 ||
		result.Reference != payout.ProviderReference {
		return ErrPayoutInvalidProviderReply
	}
	if !strings.EqualFold(result.Currency, payout.DestinationCurrency) {
		return ErrPayoutInvalidProviderReply
	}
	expectedDebit := ""
	if payout.DestinationType == models.PayoutDestinationTypeBank &&
		payout.DestinationCurrency != payout.Currency {
		expectedDebit = payout.Currency
	}
	if expectedDebit != "" && result.DebitCurrency != "" &&
		!strings.EqualFold(result.DebitCurrency, expectedDebit) {
		return ErrPayoutInvalidProviderReply
	}
	if payout.DestinationType == models.PayoutDestinationTypeCrypto &&
		result.DebitCurrency != "" &&
		!strings.EqualFold(result.DebitCurrency, payout.DestinationCurrency) {
		return ErrPayoutInvalidProviderReply
	}
	if result.AmountMinor > 0 && result.AmountMinor != payout.DestinationAmountMinor {
		return ErrPayoutInvalidProviderReply
	}
	if result.FeeMinor < 0 {
		return ErrPayoutInvalidProviderReply
	}
	return nil
}

func validatePayoutConversionTransferResult(
	payout *models.Payout,
	result *flutterwave.TransferResult,
) error {
	if payout == nil || result == nil || result.ID <= 0 {
		return ErrPayoutInvalidProviderReply
	}
	expectedReference := payoutConversionReference(payout)
	if result.Reference != expectedReference {
		return ErrPayoutInvalidProviderReply
	}
	if !strings.EqualFold(result.Currency, payout.DestinationCurrency) {
		return ErrPayoutInvalidProviderReply
	}
	if result.DebitCurrency != "" && !strings.EqualFold(result.DebitCurrency, payout.Currency) {
		return ErrPayoutInvalidProviderReply
	}
	if result.AmountMinor > 0 && payout.ConversionAmountMinor > 0 &&
		result.AmountMinor != payout.ConversionAmountMinor {
		return ErrPayoutInvalidProviderReply
	}
	if result.FeeMinor < 0 {
		return ErrPayoutInvalidProviderReply
	}
	return nil
}

func payoutConversionReference(payout *models.Payout) string {
	// Keep Flutterwave test-mode suffixes at the end of both references:
	// final payout:    top1-payout-<id><suffix>
	// conversion leg:  top1-payout-<id>-conv<suffix>
	base := "top1-payout-" + payout.ID.String()
	suffix := ""
	if strings.HasPrefix(payout.ProviderReference, base) {
		suffix = strings.TrimPrefix(payout.ProviderReference, base)
	}
	return base + "-conv" + suffix
}

func (s *PayoutService) initiateCryptoPayoutConversion(
	ctx context.Context,
	payout *models.Payout,
	accountNumber string,
	_ int64,
) (*models.Payout, bool, error) {
	if s.merchantID == "" {
		s.markPayoutFailedAndRelease(ctx, payout, "error", "stablecoin merchant id is not configured")
		return nil, false, ErrPayoutsNotConfigured
	}
	if payout.ConversionAmountMinor <= 0 {
		s.markPayoutFailedAndRelease(ctx, payout, "error", "conversion amount is missing")
		return nil, false, ErrPayoutInvalidDestinationAmount
	}
	input := flutterwave.InitiateTransferInput{
		Reference:     payoutConversionReference(payout),
		AmountMinor:   payout.ConversionAmountMinor,
		Currency:      payout.DestinationCurrency,
		DebitCurrency: payout.Currency,
		AccountBank:   "flutterwave",
		AccountNumber: s.merchantID,
		Narration:     "Top1 payout conversion " + payout.ID.String(),
	}
	result, err := s.provider.InitiateTransfer(ctx, input)
	if err != nil {
		safeError := sanitizePayoutError(err.Error(), "")
		if isDefinitePayoutProviderRejection(err) {
			s.markPayoutFailedAndRelease(ctx, payout, "error", safeError)
		} else {
			s.markPayoutAmbiguous(ctx, payout, "ambiguous_error", "provider outcome ambiguous: "+safeError)
		}
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, false, ErrPayoutsNotConfigured
		}
		return nil, false, fmt.Errorf("%w: %s", ErrPayoutProviderFailed, safeError)
	}
	if err := validatePayoutConversionTransferResult(payout, result); err != nil {
		s.markPayoutAmbiguous(ctx, payout, "invalid_response", "provider conversion response does not match payout")
		return nil, false, ErrPayoutInvalidProviderReply
	}
	updated, err := s.payouts.MarkPayoutConversionProcessing(
		ctx,
		payout.ID,
		strconv.FormatInt(result.ID, 10),
		result.Status,
	)
	if err != nil {
		safeError := sanitizePayoutError(err.Error(), accountNumber)
		s.markPayoutAmbiguous(ctx, payout, "error", "persist provider conversion: "+safeError)
		return nil, false, fmt.Errorf("persist payout provider conversion: %w", err)
	}
	applied, err := s.applyPayoutConversionResult(ctx, updated, result)
	if err != nil {
		return nil, false, err
	}
	return applied, true, nil
}

func (s *PayoutService) applyPayoutConversionResult(
	ctx context.Context,
	payout *models.Payout,
	result *flutterwave.TransferResult,
) (*models.Payout, error) {
	switch strings.ToLower(strings.TrimSpace(result.Status)) {
	case "successful", "completed":
		conversionAmount := payout.ConversionAmountMinor
		if result.AmountMinor > 0 {
			conversionAmount = result.AmountMinor
		}
		feeCurrency := strings.ToUpper(strings.TrimSpace(result.FeeCurrency))
		if feeCurrency == "" {
			feeCurrency = payout.DestinationCurrency
		}
		updated, err := s.payouts.RecordPayoutConversionFee(
			ctx,
			payout.ID,
			conversionAmount,
			result.FeeMinor,
			feeCurrency,
		)
		if err != nil {
			return nil, err
		}
		return s.initiateFinalCryptoPayout(ctx, updated)
	case "failed", "cancelled", "canceled", "reversed":
		return s.markPayoutFailedAndRelease(
			ctx,
			payout,
			strings.ToLower(strings.TrimSpace(result.Status)),
			"provider conversion "+strings.ToLower(strings.TrimSpace(result.Status)),
		)
	default:
		return payout, nil
	}
}

func (s *PayoutService) initiateFinalCryptoPayout(
	ctx context.Context,
	payout *models.Payout,
) (*models.Payout, error) {
	encryptionKey, err := parsePaymentsEncryptionKey(s.encryptionKey)
	if err != nil {
		return nil, ErrPayoutsNotConfigured
	}
	address, err := decryptPaymentIdentity(payout.AccountNumberEncrypted, encryptionKey)
	if err != nil {
		s.markPayoutAmbiguous(ctx, payout, "error", "decrypt payout wallet address failed")
		return nil, fmt.Errorf("decrypt crypto payout address: %w", err)
	}
	result, err := s.provider.InitiateTransfer(ctx, flutterwave.InitiateTransferInput{
		Reference:     payout.ProviderReference,
		AmountMinor:   payout.DestinationAmountMinor,
		Currency:      payout.DestinationCurrency,
		AccountBank:   payout.AccountBank,
		AccountNumber: address,
		Narration:     "Top1 payout " + payout.ProviderReference,
	})
	if err != nil {
		safeError := sanitizePayoutError(err.Error(), address)
		if isDefinitePayoutProviderRejection(err) {
			s.markPayoutFailedAndRelease(ctx, payout, "error", safeError)
		} else {
			s.markPayoutAmbiguous(ctx, payout, "ambiguous_error", "provider outcome ambiguous: "+safeError)
		}
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, ErrPayoutsNotConfigured
		}
		return nil, fmt.Errorf("%w: %s", ErrPayoutProviderFailed, safeError)
	}
	if err := validateFinalPayoutTransferResult(payout, result); err != nil {
		s.markPayoutAmbiguous(ctx, payout, "invalid_response", "provider transfer details do not match payout")
		return nil, ErrPayoutInvalidProviderReply
	}
	updated, err := s.payouts.MarkPayoutProviderProcessing(
		ctx,
		payout.ID,
		strconv.FormatInt(result.ID, 10),
		result.Status,
	)
	if err != nil {
		s.markPayoutAmbiguous(ctx, payout, "error", "persist provider transfer: "+truncatePayoutError(err.Error()))
		return nil, fmt.Errorf("persist payout provider transfer: %w", err)
	}
	return s.applyTransferResult(ctx, updated, result)
}

func (s *PayoutService) replayOrResumePayout(
	existing *models.Payout,
	userID uuid.UUID,
	amountMinor int64,
	currency string,
	destinationCurrency string,
	destinationType string,
	destinationAmountMinor int64,
	corridor string,
	bankCode string,
	accountName string,
	last4 string,
	encryptionKey []byte,
	accountNumber string,
	detailsJSON string,
) (*models.Payout, bool, error) {
	if existing.Currency != currency ||
		existing.DestinationCurrency != destinationCurrency ||
		existing.DestinationType != destinationType ||
		existing.DestinationAmountMinor != destinationAmountMinor ||
		existing.Corridor != corridor ||
		existing.AccountBank != bankCode ||
		existing.AccountNumberLast4 != last4 {
		return nil, false, ErrPayoutIdempotencyConflict
	}
	sameCurrencyBank := destinationType == models.PayoutDestinationTypeBank &&
		destinationCurrency == currency
	if sameCurrencyBank && existing.AmountMinor != amountMinor {
		return nil, false, ErrPayoutIdempotencyConflict
	}
	if existing.AccountName == nil {
		if accountName != "" {
			return nil, false, ErrPayoutIdempotencyConflict
		}
	} else if *existing.AccountName != accountName {
		return nil, false, ErrPayoutIdempotencyConflict
	}
	stored, err := decryptPaymentIdentity(existing.AccountNumberEncrypted, encryptionKey)
	if err != nil || stored != accountNumber {
		return nil, false, ErrPayoutIdempotencyConflict
	}
	storedDetails, err := decryptPayoutDetails(existing.PayoutDetailsEncrypted, encryptionKey)
	if err != nil || storedDetails != detailsJSON {
		return nil, false, ErrPayoutIdempotencyConflict
	}
	if existing.Status != models.PayoutStatusPending {
		return existing, false, nil
	}
	return existing, false, nil
}

func (s *PayoutService) GetPayout(
	ctx context.Context,
	userID string,
	payoutID string,
) (*models.Payout, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrPayoutInvalidUserID
	}
	parsedPayoutID, err := uuid.Parse(strings.TrimSpace(payoutID))
	if err != nil {
		return nil, ErrPayoutInvalidID
	}
	payout, err := s.payouts.GetPayoutByID(ctx, parsedPayoutID)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutNotFound) {
			return nil, ErrPayoutNotFound
		}
		return nil, err
	}
	if payout.UserID != parsedUserID {
		return nil, ErrPayoutNotFound
	}
	return payout, nil
}

func (s *PayoutService) ListPayouts(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.PayoutListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrPayoutInvalidUserID
	}
	limit, offset = normalizePayoutPagination(limit, offset)
	payouts, err := s.payouts.ListPayoutsByUser(ctx, parsedUserID, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.PayoutListResponse{Payouts: payouts, Limit: limit, Offset: offset}, nil
}

func (s *PayoutService) RefreshPayout(
	ctx context.Context,
	userID string,
	payoutID string,
) (*models.Payout, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrPayoutInvalidUserID
	}
	parsedPayoutID, err := uuid.Parse(strings.TrimSpace(payoutID))
	if err != nil {
		return nil, ErrPayoutInvalidID
	}
	payout, err := s.payouts.GetPayoutByID(ctx, parsedPayoutID)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutNotFound) {
			return nil, ErrPayoutNotFound
		}
		return nil, err
	}
	if payout.UserID != parsedUserID {
		return nil, ErrPayoutNotFound
	}
	return s.refreshPayout(ctx, payout)
}

func (s *PayoutService) AdminListPayouts(
	ctx context.Context,
	status string,
	limit int,
	offset int,
) (*models.PayoutListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()
	status = strings.ToLower(strings.TrimSpace(status))
	if status != "" && !isPayoutStatus(status) {
		return nil, ErrPayoutStateConflict
	}
	limit, offset = normalizePayoutPagination(limit, offset)
	payouts, err := s.payouts.ListPayoutsAdmin(ctx, status, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.PayoutListResponse{Payouts: payouts, Limit: limit, Offset: offset}, nil
}

func (s *PayoutService) AdminRefreshPayout(
	ctx context.Context,
	payoutID string,
) (*models.Payout, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()
	parsedPayoutID, err := uuid.Parse(strings.TrimSpace(payoutID))
	if err != nil {
		return nil, ErrPayoutInvalidID
	}
	payout, err := s.payouts.GetPayoutByID(ctx, parsedPayoutID)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutNotFound) {
			return nil, ErrPayoutNotFound
		}
		return nil, err
	}
	return s.refreshPayout(ctx, payout)
}

func (s *PayoutService) refreshPayout(
	ctx context.Context,
	payout *models.Payout,
) (*models.Payout, error) {
	switch payout.Status {
	case models.PayoutStatusPaid:
		return payout, nil
	case models.PayoutStatusFailed, models.PayoutStatusCancelled:
		if payout.ReserveLedgerTxID != nil && payout.ReleaseLedgerTxID == nil {
			return s.releasePayoutReservation(ctx, payout)
		}
		return payout, nil
	case models.PayoutStatusPending:
		return payout, nil
	case models.PayoutStatusProcessing:
	default:
		return nil, ErrPayoutStateConflict
	}

	if s.provider == nil || !s.provider.Enabled() {
		return nil, ErrPayoutsNotConfigured
	}
	if payout.ProviderTransferID != nil && strings.TrimSpace(*payout.ProviderTransferID) != "" {
		transferID, err := strconv.ParseInt(strings.TrimSpace(*payout.ProviderTransferID), 10, 64)
		if err != nil || transferID <= 0 {
			return nil, ErrPayoutStateConflict
		}
		result, err := s.provider.VerifyTransfer(ctx, transferID)
		if err != nil {
			if errors.Is(err, flutterwave.ErrNotConfigured) {
				return nil, ErrPayoutsNotConfigured
			}
			return nil, fmt.Errorf("%w: %s", ErrPayoutProviderFailed, truncatePayoutError(err.Error()))
		}
		if result == nil || result.ID != transferID {
			return nil, ErrPayoutInvalidProviderReply
		}
		if err := validateFinalPayoutTransferResult(payout, result); err != nil {
			return nil, err
		}
		return s.applyTransferResult(ctx, payout, result)
	}
	if payout.ConversionTransferID != nil && strings.TrimSpace(*payout.ConversionTransferID) != "" {
		transferID, err := strconv.ParseInt(strings.TrimSpace(*payout.ConversionTransferID), 10, 64)
		if err != nil || transferID <= 0 {
			return nil, ErrPayoutStateConflict
		}
		result, err := s.provider.VerifyTransfer(ctx, transferID)
		if err != nil {
			if errors.Is(err, flutterwave.ErrNotConfigured) {
				return nil, ErrPayoutsNotConfigured
			}
			return nil, fmt.Errorf("%w: %s", ErrPayoutProviderFailed, truncatePayoutError(err.Error()))
		}
		if result == nil || result.ID != transferID {
			return nil, ErrPayoutInvalidProviderReply
		}
		if err := validatePayoutConversionTransferResult(payout, result); err != nil {
			return nil, err
		}
		return s.applyPayoutConversionResult(ctx, payout, result)
	}
	return nil, ErrPayoutStateConflict
}

func (s *PayoutService) applyTransferResult(
	ctx context.Context,
	payout *models.Payout,
	result *flutterwave.TransferResult,
) (*models.Payout, error) {
	normalizedStatus := strings.ToLower(strings.TrimSpace(result.Status))
	switch normalizedStatus {
	case "successful", "completed":
		return s.completePayout(ctx, payout, result)
	case "failed", "cancelled", "canceled", "reversed":
		return s.markPayoutFailedAndRelease(
			ctx,
			payout,
			normalizedStatus,
			"provider transfer "+normalizedStatus,
		)
	default:
		return payout, nil
	}
}

func (s *PayoutService) completePayout(
	ctx context.Context,
	payout *models.Payout,
	result *flutterwave.TransferResult,
) (*models.Payout, error) {
	if payout.ReserveLedgerTxID == nil {
		return nil, ErrPayoutStateConflict
	}
	pendingAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.PayoutPendingAccountKey(models.PaymentProviderFlutterwave, payout.Currency),
		models.LedgerAccountTypePayoutPending,
		payout.Currency,
		nil,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("ensure payout pending account: %w", err)
	}
	clearingAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, payout.Currency),
		models.LedgerAccountTypeProviderClearing,
		payout.Currency,
		nil,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("ensure provider clearing account: %w", err)
	}
	providerStatus := strings.ToLower(strings.TrimSpace(result.Status))
	feeMinor := result.FeeMinor
	feeCurrency := strings.ToUpper(strings.TrimSpace(result.FeeCurrency))
	if feeCurrency == "" {
		feeCurrency = payout.DestinationCurrency
	}
	entries := []PostingEntry{
		{
			AccountID:   pendingAccount.ID,
			Direction:   models.LedgerDirectionDebit,
			AmountMinor: payout.AmountMinor,
		},
	}
	totalCredit := payout.AmountMinor
	// Provider fee expense is posted in the same source-currency ledger
	// transaction when the fee is charged in the user's wallet currency. For
	// cross-currency/stablecoin fees charged in another currency, the fee is
	// recorded explicitly on the payout and in ledger metadata.
	if feeMinor > 0 && strings.EqualFold(feeCurrency, payout.Currency) {
		feeAccount, err := s.ledgerService.EnsureAccount(
			ctx,
			repo.ProviderFeeExpenseAccountKey(models.PaymentProviderFlutterwave, payout.Currency),
			models.LedgerAccountTypeProviderFeeExpense,
			payout.Currency,
			nil,
			nil,
		)
		if err != nil {
			return nil, fmt.Errorf("ensure provider fee expense account: %w", err)
		}
		entries = append(entries, PostingEntry{
			AccountID:   feeAccount.ID,
			Direction:   models.LedgerDirectionDebit,
			AmountMinor: feeMinor,
		})
		totalCredit += feeMinor
	}
	entries = append(entries, PostingEntry{
		AccountID:   clearingAccount.ID,
		Direction:   models.LedgerDirectionCredit,
		AmountMinor: totalCredit,
	})
	paymentMethod := "bank_transfer"
	if payout.DestinationType == models.PayoutDestinationTypeCrypto {
		paymentMethod = "crypto_transfer"
	}

	transaction, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "payout:complete:" + payout.ID.String(),
		Description:    "Complete payout " + payout.ProviderReference,
		Currency:       payout.Currency,
		Metadata: map[string]any{
			"source":                   "payout_complete",
			"provider":                 models.PaymentProviderFlutterwave,
			"payment_method":           paymentMethod,
			"payout_id":                payout.ID.String(),
			"user_id":                  payout.UserID.String(),
			"provider_reference":       payout.ProviderReference,
			"provider_transfer_id":     result.ID,
			"provider_status":          providerStatus,
			"provider_fee_minor":       feeMinor,
			"provider_fee_currency":    feeCurrency,
			"destination_currency":     payout.DestinationCurrency,
			"destination_type":         payout.DestinationType,
			"destination_amount_minor": payout.DestinationAmountMinor,
			"conversion_fee_minor":     payout.ConversionFeeMinor,
			"conversion_fee_currency":  payout.ConversionFeeCurrency,
			"conversion_amount_minor":  payout.ConversionAmountMinor,
		},
		Entries: entries,
	})
	if err != nil {
		return nil, fmt.Errorf("post payout completion: %w", err)
	}

	paid, err := s.payouts.MarkPayoutPaid(
		ctx,
		payout.ID,
		providerStatus,
		feeMinor,
		feeCurrency,
		transaction.ID,
	)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.payouts.GetPayoutByID(ctx, payout.ID)
			if getErr == nil && current.Status == models.PayoutStatusPaid {
				return current, nil
			}
		}
		return nil, err
	}
	slog.Info("payout.paid",
		"payout_id", paid.ID.String(),
		"user_id", paid.UserID.String(),
		"amount_minor", paid.AmountMinor,
		"fee_minor", paid.FeeMinor,
		"currency", paid.Currency,
		"destination_currency", paid.DestinationCurrency,
		"destination_type", paid.DestinationType,
	)
	return paid, nil
}

func (s *PayoutService) markPayoutFailed(
	ctx context.Context,
	payout *models.Payout,
	providerStatus string,
	reason string,
) *models.Payout {
	failCtx, cancel := context.WithTimeout(context.Background(), payoutFinalizeTimeout)
	defer cancel()
	reason = truncatePayoutError(reason)
	failed, err := s.payouts.MarkPayoutFailed(failCtx, payout.ID, providerStatus, reason)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.payouts.GetPayoutByID(failCtx, payout.ID)
			if getErr == nil {
				return current
			}
		}
		slog.Error("payout.mark_failed_error", "payout_id", payout.ID.String(), "error", err)
		return payout
	}
	return failed
}

func (s *PayoutService) markPayoutFailedAndRelease(
	ctx context.Context,
	payout *models.Payout,
	providerStatus string,
	reason string,
) (*models.Payout, error) {
	failCtx, cancel := context.WithTimeout(context.Background(), payoutFinalizeTimeout)
	defer cancel()
	failed, err := s.payouts.MarkPayoutFailed(
		failCtx,
		payout.ID,
		providerStatus,
		truncatePayoutError(reason),
	)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.payouts.GetPayoutByID(failCtx, payout.ID)
			if getErr == nil {
				if current.Status == models.PayoutStatusFailed &&
					current.ReserveLedgerTxID != nil &&
					current.ReleaseLedgerTxID == nil {
					return s.releasePayoutReservation(failCtx, current)
				}
				return current, nil
			}
		}
		return nil, err
	}
	if failed.ReserveLedgerTxID == nil || failed.ReleaseLedgerTxID != nil {
		return failed, nil
	}
	return s.releasePayoutReservation(failCtx, failed)
}

func (s *PayoutService) releasePayoutReservation(
	ctx context.Context,
	payout *models.Payout,
) (*models.Payout, error) {
	if payout.ReleaseLedgerTxID != nil || payout.ReserveLedgerTxID == nil {
		return payout, nil
	}
	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, payout.UserID); err != nil {
		return nil, fmt.Errorf("ensure payout user wallets: %w", err)
	}
	_, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(ctx, payout.UserID, payout.Currency)
	if err != nil {
		return nil, fmt.Errorf("get payout available wallet: %w", err)
	}
	pendingAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.PayoutPendingAccountKey(models.PaymentProviderFlutterwave, payout.Currency),
		models.LedgerAccountTypePayoutPending,
		payout.Currency,
		nil,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("ensure payout pending account: %w", err)
	}
	transaction, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "payout:release:" + payout.ID.String(),
		Description:    "Release failed payout " + payout.ProviderReference,
		Currency:       payout.Currency,
		Metadata: map[string]any{
			"source":             "payout_release",
			"provider":           models.PaymentProviderFlutterwave,
			"payment_method":     "bank_transfer",
			"payout_id":          payout.ID.String(),
			"user_id":            payout.UserID.String(),
			"provider_reference": payout.ProviderReference,
		},
		Entries: []PostingEntry{
			{
				AccountID:   pendingAccount.ID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: payout.AmountMinor,
			},
			{
				AccountID:   availableAccountID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: payout.AmountMinor,
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("post payout release: %w", err)
	}
	released, err := s.payouts.MarkPayoutReleased(ctx, payout.ID, transaction.ID)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.payouts.GetPayoutByID(ctx, payout.ID)
			if getErr == nil && current.ReleaseLedgerTxID != nil {
				return current, nil
			}
		}
		return nil, err
	}
	return released, nil
}

// ApplyTransferWebhook reconciles one verified transfer.completed webhook. It
// validates the provider transfer against the stored payout and applies the
// final paid/failed state and ledger posting idempotently.
func (s *PayoutService) ApplyTransferWebhook(
	ctx context.Context,
	result *flutterwave.TransferResult,
) (*models.Payout, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, payoutOperationTimeout)
	defer cancel()

	if result == nil || result.ID <= 0 {
		return nil, false, ErrPayoutInvalidProviderReply
	}
	providerTxID := strconv.FormatInt(result.ID, 10)
	payout, err := s.payouts.GetPayoutByProviderTransferID(
		ctx,
		models.PaymentProviderFlutterwave,
		providerTxID,
	)
	if err == nil {
		if err := validateFinalPayoutTransferResult(payout, result); err != nil {
			return nil, false, err
		}
		return s.applyFinalTransferWebhook(ctx, payout, result)
	}
	if !errors.Is(err, repo.ErrPayoutNotFound) {
		return nil, false, err
	}
	// The transfer may be the conversion leg of a durable stablecoin payout.
	payout, err = s.payouts.GetPayoutByConversionTransferID(ctx, providerTxID)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutNotFound) {
			return nil, false, ErrPayoutNotFound
		}
		return nil, false, err
	}
	if err := validatePayoutConversionTransferResult(payout, result); err != nil {
		return nil, false, err
	}
	providerStatus := strings.ToLower(strings.TrimSpace(result.Status))
	providerSuccess := providerStatus == "successful" || providerStatus == "completed"
	providerFailed := providerStatus == "failed" || providerStatus == "cancelled" ||
		providerStatus == "canceled" || providerStatus == "reversed"
	if payout.Status == models.PayoutStatusPaid || payout.Status == models.PayoutStatusFailed ||
		payout.Status == models.PayoutStatusCancelled {
		if providerSuccess {
			return payout, false, nil
		}
		if providerFailed {
			return payout, false, nil
		}
		return payout, false, ErrPayoutStateConflict
	}
	if payout.Status != models.PayoutStatusProcessing {
		return payout, false, ErrPayoutStateConflict
	}
	if providerSuccess && payout.ProviderTransferID != nil {
		// Conversion already processed and the final payout transfer was
		// initiated; duplicate conversion delivery is an idempotent no-op.
		return payout, false, nil
	}
	switch providerStatus {
	case "successful", "completed":
		updated, err := s.applyPayoutConversionResult(ctx, payout, result)
		if err != nil {
			return nil, false, err
		}
		return updated, true, nil
	case "failed", "cancelled", "canceled", "reversed":
		failed, err := s.markPayoutFailedAndRelease(
			ctx,
			payout,
			providerStatus,
			"provider conversion "+providerStatus,
		)
		if err != nil {
			return nil, false, err
		}
		return failed, true, nil
	default:
		return payout, false, nil
	}
}

func (s *PayoutService) applyFinalTransferWebhook(
	ctx context.Context,
	payout *models.Payout,
	result *flutterwave.TransferResult,
) (*models.Payout, bool, error) {
	if payout.Status == models.PayoutStatusPaid ||
		payout.Status == models.PayoutStatusFailed ||
		payout.Status == models.PayoutStatusCancelled {
		providerStatus := strings.ToLower(strings.TrimSpace(result.Status))
		providerSuccess := providerStatus == "successful" || providerStatus == "completed"
		if (payout.Status == models.PayoutStatusPaid && providerSuccess) ||
			(payout.Status != models.PayoutStatusPaid && !providerSuccess) {
			return payout, false, nil
		}
		return nil, false, ErrPayoutInvalidProviderReply
	}
	if payout.Status != models.PayoutStatusProcessing {
		return payout, false, ErrPayoutStateConflict
	}

	switch strings.ToLower(strings.TrimSpace(result.Status)) {
	case "successful", "completed":
		paid, err := s.completePayout(ctx, payout, result)
		if err != nil {
			return nil, false, err
		}
		return paid, true, nil
	case "failed", "cancelled", "canceled", "reversed":
		normalizedStatus := strings.ToLower(strings.TrimSpace(result.Status))
		failed, err := s.markPayoutFailedAndRelease(
			ctx,
			payout,
			normalizedStatus,
			"provider transfer "+normalizedStatus,
		)
		if err != nil {
			return nil, false, err
		}
		return failed, true, nil
	default:
		return payout, false, nil
	}
}

// ReconcileProcessingPayouts checks stale processing payouts against
// Flutterwave as a fallback for missed transfer webhooks.
func (s *PayoutService) ReconcileProcessingPayouts(
	ctx context.Context,
) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	payouts, err := s.payouts.ListPayoutsForReconciliation(ctx, 50)
	if err != nil {
		return 0, err
	}
	reconciled := 0
	for i := range payouts {
		payout := payouts[i]
		itemCtx, itemCancel := context.WithTimeout(ctx, payoutOperationTimeout)
		_, err := s.refreshPayout(itemCtx, &payout)
		itemCancel()
		if err != nil {
			if errors.Is(err, ErrPayoutsNotConfigured) {
				return reconciled, err
			}
			slog.Warn("payout.reconcile_failed",
				"payout_id", payout.ID.String(),
				"error", err,
			)
			continue
		}
		reconciled++
	}
	return reconciled, nil
}

func (s *PayoutService) markPayoutAmbiguous(
	ctx context.Context,
	payout *models.Payout,
	providerStatus string,
	reason string,
) *models.Payout {
	failCtx, cancel := context.WithTimeout(context.Background(), payoutFinalizeTimeout)
	defer cancel()
	updated, err := s.payouts.RecordPayoutProviderError(
		failCtx,
		payout.ID,
		providerStatus,
		truncatePayoutError(reason),
	)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.payouts.GetPayoutByID(failCtx, payout.ID)
			if getErr == nil {
				return current
			}
		}
		slog.Error("payout.record_ambiguous_error_failed",
			"payout_id", payout.ID.String(),
			"error", err,
		)
		return payout
	}
	return updated
}

func isDefinitePayoutProviderRejection(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, flutterwave.ErrNotConfigured) ||
		errors.Is(err, flutterwave.ErrUnauthorized) ||
		errors.Is(err, flutterwave.ErrNotFound) ||
		errors.Is(err, flutterwave.ErrRateLimited) ||
		errors.Is(err, flutterwave.ErrInvalidRequest) {
		return true
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "already exists") ||
		strings.Contains(lower, "already been used") ||
		strings.Contains(lower, "duplicate") {
		// The provider accepted a transfer with this reference in an earlier
		// ambiguous attempt; keep funds reserved for reconciliation.
		return false
	}
	var apiErr *flutterwave.APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 400 && apiErr.StatusCode < 500
	}
	return false
}

func normalizePayoutPagination(limit int, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultPayoutListLimit
	}
	if limit > maxPayoutListLimit {
		limit = maxPayoutListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func isValidPayoutAccountNumber(accountNumber string) bool {
	if len(accountNumber) < 6 || len(accountNumber) > 20 {
		return false
	}
	for i := 0; i < len(accountNumber); i++ {
		if accountNumber[i] < '0' || accountNumber[i] > '9' {
			return false
		}
	}
	return true
}

func isValidInternationalPayoutAccountNumber(accountNumber string) bool {
	if len(accountNumber) < 4 || len(accountNumber) > 34 {
		return false
	}
	for i := 0; i < len(accountNumber); i++ {
		ch := accountNumber[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' {
			continue
		}
		return false
	}
	return true
}

func isValidStablecoinPayoutAddress(network, address string) bool {
	switch network {
	case "POLYGON", "ETHEREUM", "BASE":
		if len(address) != 42 || (!strings.HasPrefix(address, "0x") && !strings.HasPrefix(address, "0X")) {
			return false
		}
		for i := 2; i < len(address); i++ {
			ch := address[i]
			if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
				continue
			}
			return false
		}
		return true
	case "SOLANA":
		if len(address) < 32 || len(address) > 64 {
			return false
		}
		for i := 0; i < len(address); i++ {
			ch := address[i]
			if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
				continue
			}
			return false
		}
		return true
	default:
		return false
	}
}

func normalizePayoutMeta(meta map[string]string) (map[string]string, error) {
	if len(meta) == 0 {
		return nil, nil
	}
	if len(meta) > 40 {
		return nil, ErrPayoutInvalidMeta
	}
	normalized := make(map[string]string, len(meta))
	for rawKey, rawValue := range meta {
		key := strings.TrimSpace(rawKey)
		value := strings.TrimSpace(rawValue)
		if key == "" || len(key) > 64 || value == "" || len(value) > 512 {
			return nil, ErrPayoutInvalidMeta
		}
		for i := 0; i < len(key); i++ {
			ch := key[i]
			if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') &&
				(ch < '0' || ch > '9') && ch != '_' {
				return nil, ErrPayoutInvalidMeta
			}
		}
		for _, r := range value {
			if r < 32 || r == 127 {
				return nil, ErrPayoutInvalidMeta
			}
		}
		normalized[key] = value
	}
	if accountType, ok := normalized["account_type"]; ok {
		normalized["account_type"] = strings.ToLower(accountType)
	}
	return normalized, nil
}

func validateInternationalUSDPayoutMeta(meta map[string]string) error {
	required := []string{
		"routing_number",
		"swift_code",
		"bank_name",
		"account_type",
		"beneficiary_address",
		"postal_code",
		"street_number",
		"street_name",
	}
	for _, key := range required {
		if strings.TrimSpace(meta[key]) == "" {
			return ErrPayoutInvalidMeta
		}
	}
	accountType := strings.ToLower(strings.TrimSpace(meta["account_type"]))
	if accountType != "checking" && accountType != "depository" {
		return ErrPayoutInvalidMeta
	}
	return nil
}

func encryptPayoutDetails(meta map[string]string, key []byte) ([]byte, string, error) {
	if len(meta) == 0 {
		return nil, "", nil
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return nil, "", err
	}
	encrypted, err := encryptPaymentIdentity(string(encoded), key)
	if err != nil {
		return nil, "", err
	}
	return encrypted, string(encoded), nil
}

func decryptPayoutDetails(encrypted []byte, key []byte) (string, error) {
	if len(encrypted) == 0 {
		return "", nil
	}
	return decryptPaymentIdentity(encrypted, key)
}

func decryptPayoutDetailsMap(encrypted []byte, key []byte) (map[string]string, error) {
	decoded, err := decryptPayoutDetails(encrypted, key)
	if err != nil || decoded == "" {
		return nil, err
	}
	var meta map[string]string
	if err := json.Unmarshal([]byte(decoded), &meta); err != nil {
		return nil, err
	}
	return meta, nil
}

func isPayoutStatus(status string) bool {
	switch status {
	case models.PayoutStatusPending,
		models.PayoutStatusProcessing,
		models.PayoutStatusPaid,
		models.PayoutStatusFailed,
		models.PayoutStatusCancelled:
		return true
	default:
		return false
	}
}

func sanitizePayoutError(text string, accountNumber string) string {
	if accountNumber != "" {
		text = strings.ReplaceAll(text, accountNumber, "[redacted]")
	}
	return truncatePayoutError(text)
}

func truncatePayoutError(text string) string {
	text = strings.ToValidUTF8(text, "")
	if len(text) > payoutMaxErrorLen {
		text = text[:payoutMaxErrorLen]
	}
	return text
}
