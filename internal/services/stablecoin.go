package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

const (
	stablecoinOperationTimeout      = 25 * time.Second
	stablecoinFinalizeTimeout       = 5 * time.Second
	stablecoinCapabilityCacheTTL    = 5 * time.Minute
	stablecoinStatementLookbackDays = 30
	defaultCryptoListLimit          = 20
	maxCryptoListLimit              = 100
	stablecoinMaxErrorLen           = 1000
)

var (
	ErrStablecoinFundingDisabled       = errors.New("stablecoin funding is disabled")
	ErrStablecoinServiceNotConfigured  = errors.New("stablecoin conversion service is not configured")
	ErrStablecoinInvalidUserID         = errors.New("invalid stablecoin user id")
	ErrStablecoinInvalidDepositID      = errors.New("invalid crypto deposit id")
	ErrStablecoinInvalidConversionID   = errors.New("invalid wallet conversion id")
	ErrStablecoinInvalidCoin           = errors.New("only USDT and USDC are supported")
	ErrStablecoinInvalidNetwork        = errors.New("unsupported stablecoin network for this coin")
	ErrStablecoinInvalidTxHash         = errors.New("invalid crypto transaction hash")
	ErrStablecoinInvalidAmount         = errors.New("invalid stablecoin amount")
	ErrStablecoinUnsupportedCurrency   = errors.New("stablecoin conversion is not supported for this wallet currency")
	ErrStablecoinDepositNotVerified    = errors.New("deposit transaction was not found in the verified wallet statement")
	ErrStablecoinDepositAmountMismatch = errors.New("deposit amount does not match the verified wallet statement")
	ErrStablecoinDepositDuplicate      = errors.New("crypto deposit transaction has already been claimed")
	ErrStablecoinDepositNotFound       = errors.New("crypto deposit not found")
	ErrStablecoinConversionNotFound    = errors.New("wallet conversion not found")
	ErrStablecoinStateConflict         = errors.New("stablecoin conversion state does not allow this operation")
	ErrStablecoinProviderFailed        = errors.New("stablecoin provider is unavailable")
	ErrStablecoinInvalidProviderReply  = errors.New("stablecoin provider returned an invalid response")
)

// StablecoinProvider is implemented by *flutterwave.Client and test fakes.
type StablecoinProvider interface {
	Enabled() bool
	GetStablecoinCapabilities(ctx context.Context) (*flutterwave.StablecoinCapabilities, error)
	ListWalletStatement(
		ctx context.Context,
		query flutterwave.WalletStatementQuery,
	) ([]flutterwave.WalletStatementTransaction, error)
	InitiateTransfer(
		ctx context.Context,
		input flutterwave.InitiateTransferInput,
	) (*flutterwave.TransferResult, error)
	VerifyTransfer(ctx context.Context, transferID int64) (*flutterwave.TransferResult, error)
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

type StablecoinService struct {
	repo            *repo.StablecoinRepository
	authRepo        *repo.AuthRepository
	ledgerRepo      *repo.LedgerRepository
	ledgerService   *LedgerService
	provider        StablecoinProvider
	merchantID      string
	fundingEnabled  bool
	referenceSuffix string
	now             func() time.Time

	capMu     sync.Mutex
	capCache  *flutterwave.StablecoinCapabilities
	capExpiry time.Time
}

func NewStablecoinService(
	stablecoinRepo *repo.StablecoinRepository,
	authRepo *repo.AuthRepository,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	provider StablecoinProvider,
	merchantID string,
	fundingEnabled bool,
	referenceSuffix string,
) *StablecoinService {
	return &StablecoinService{
		repo:            stablecoinRepo,
		authRepo:        authRepo,
		ledgerRepo:      ledgerRepo,
		ledgerService:   ledgerService,
		provider:        provider,
		merchantID:      strings.TrimSpace(merchantID),
		fundingEnabled:  fundingEnabled,
		referenceSuffix: strings.TrimSpace(referenceSuffix),
		now:             time.Now,
	}
}

func (s *StablecoinService) configured() bool {
	return s.provider != nil && s.provider.Enabled() && s.merchantID != ""
}

func (s *StablecoinService) capabilities(ctx context.Context) (*flutterwave.StablecoinCapabilities, error) {
	s.capMu.Lock()
	defer s.capMu.Unlock()
	if s.capCache != nil && s.now().Before(s.capExpiry) {
		return s.capCache, nil
	}
	caps, err := s.provider.GetStablecoinCapabilities(ctx)
	if err != nil {
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, ErrStablecoinServiceNotConfigured
		}
		return nil, fmt.Errorf("%w: %s", ErrStablecoinProviderFailed, sanitizeStablecoinError(err.Error()))
	}
	if caps == nil {
		return nil, fmt.Errorf("%w: empty stablecoin capabilities", ErrStablecoinInvalidProviderReply)
	}
	s.capCache = caps
	s.capExpiry = s.now().Add(stablecoinCapabilityCacheTTL)
	return caps, nil
}

func (s *StablecoinService) invalidateCapabilitiesCache() {
	s.capMu.Lock()
	s.capCache = nil
	s.capExpiry = time.Time{}
	s.capMu.Unlock()
}

// GetDepositConfig returns current merchant-level USDT/USDC inbound addresses
// and whether the user's base fiat wallet can receive converted crypto deposits.
func (s *StablecoinService) GetDepositConfig(
	ctx context.Context,
	userID string,
) (*models.StablecoinDepositConfig, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrStablecoinInvalidUserID
	}
	user, err := s.authRepo.GetUserByID(ctx, parsedUserID.String())
	if err != nil {
		return nil, fmt.Errorf("load stablecoin user: %w", err)
	}
	baseCurrency := models.BaseCurrencyForNationality(user.Nationality)
	response := &models.StablecoinDepositConfig{
		Enabled:          false,
		DepositAddresses: []models.StablecoinDepositAddress{},
		ConvertibleFiat:  append([]string(nil), models.StablecoinConvertibleFiatCurrencies...),
	}
	if !s.fundingEnabled || !s.configured() ||
		!models.IsStablecoinConvertibleFiat(baseCurrency) {
		return response, nil
	}
	caps, err := s.capabilities(ctx)
	if err != nil {
		return nil, err
	}
	addresses := make([]models.StablecoinDepositAddress, 0)
	seen := map[string]struct{}{}
	for _, inbound := range caps.InboundAddresses {
		coin := strings.ToUpper(strings.TrimSpace(inbound.Currency))
		network := models.NormalizeStablecoinNetwork(inbound.Network)
		address := strings.TrimSpace(inbound.Address)
		if coin != models.CurrencyUSDT && coin != models.CurrencyUSDC {
			continue
		}
		if !models.IsSupportedStablecoinNetwork(network) ||
			address == "" || !stablecoinPairAllowed(caps, coin, baseCurrency) {
			continue
		}
		key := coin + ":" + network + ":" + address
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		addresses = append(addresses, models.StablecoinDepositAddress{
			Coin:    coin,
			Network: network,
			Address: address,
		})
	}
	sort.Slice(addresses, func(i, j int) bool {
		if addresses[i].Coin != addresses[j].Coin {
			return addresses[i].Coin < addresses[j].Coin
		}
		return addresses[i].Network < addresses[j].Network
	})
	response.Enabled = len(addresses) > 0
	response.DepositAddresses = addresses
	return response, nil
}

func stablecoinPairAllowed(
	caps *flutterwave.StablecoinCapabilities,
	debitCurrency string,
	creditCurrency string,
) bool {
	if caps == nil {
		return false
	}
	if len(caps.AllowedPairs) == 0 {
		return true
	}
	for _, pair := range caps.AllowedPairs {
		if strings.EqualFold(pair.DebitCurrency, debitCurrency) &&
			strings.EqualFold(pair.CreditCurrency, creditCurrency) {
			return true
		}
	}
	return false
}

func (s *StablecoinService) inboundAddress(
	caps *flutterwave.StablecoinCapabilities,
	coin string,
	network string,
) (string, bool) {
	for _, inbound := range caps.InboundAddresses {
		if strings.EqualFold(inbound.Currency, coin) &&
			models.NormalizeStablecoinNetwork(inbound.Network) == network &&
			strings.TrimSpace(inbound.Address) != "" {
			return strings.TrimSpace(inbound.Address), true
		}
	}
	return "", false
}

// CreateCryptoDeposit verifies an external USDT/USDC transfer against
// Flutterwave's merchant wallet statement by transaction hash, records the
// deposit, and starts an automatic conversion into the user's base fiat wallet.
func (s *StablecoinService) CreateCryptoDeposit(
	ctx context.Context,
	userID string,
	coinRaw string,
	networkRaw string,
	txHashRaw string,
	amountMinor int64,
) (*models.CryptoDeposit, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, false, ErrStablecoinInvalidUserID
	}
	if !s.fundingEnabled {
		return nil, false, ErrStablecoinFundingDisabled
	}
	if !s.configured() {
		return nil, false, ErrStablecoinServiceNotConfigured
	}

	coin := strings.ToUpper(strings.TrimSpace(coinRaw))
	if coin != models.CurrencyUSDT && coin != models.CurrencyUSDC {
		return nil, false, ErrStablecoinInvalidCoin
	}
	network := models.NormalizeStablecoinNetwork(networkRaw)
	if !models.IsSupportedStablecoinNetwork(network) {
		return nil, false, ErrStablecoinInvalidNetwork
	}
	txHash := strings.TrimSpace(txHashRaw)
	if !isValidCryptoDepositTxHash(txHash) {
		return nil, false, ErrStablecoinInvalidTxHash
	}
	normalizedTxHash := strings.ToLower(txHash)
	if amountMinor < 0 {
		return nil, false, ErrStablecoinInvalidAmount
	}

	user, err := s.authRepo.GetUserByID(ctx, parsedUserID.String())
	if err != nil {
		return nil, false, fmt.Errorf("load stablecoin user: %w", err)
	}
	baseCurrency := models.BaseCurrencyForNationality(user.Nationality)
	if !models.IsStablecoinConvertibleFiat(baseCurrency) {
		return nil, false, ErrStablecoinUnsupportedCurrency
	}
	caps, err := s.capabilities(ctx)
	if err != nil {
		return nil, false, err
	}
	address, ok := s.inboundAddress(caps, coin, network)
	if !ok || !stablecoinPairAllowed(caps, coin, baseCurrency) {
		return nil, false, ErrStablecoinInvalidNetwork
	}

	now := s.now().UTC()
	transactions, err := s.provider.ListWalletStatement(ctx, flutterwave.WalletStatementQuery{
		From:     now.AddDate(0, 0, -stablecoinStatementLookbackDays).Format("2006-01-02"),
		To:       now.AddDate(0, 0, 1).Format("2006-01-02"),
		Currency: coin,
		Type:     "C",
	})
	if err != nil {
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, false, ErrStablecoinServiceNotConfigured
		}
		return nil, false, fmt.Errorf("%w: %s", ErrStablecoinProviderFailed, sanitizeStablecoinError(err.Error()))
	}
	var matched *flutterwave.WalletStatementTransaction
	for i := range transactions {
		txn := transactions[i]
		if strings.ToUpper(strings.TrimSpace(txn.Currency)) != coin {
			continue
		}
		if txn.Type != "" && txn.Type != "C" {
			continue
		}
		if statementTransactionMatchesTxHash(txn, normalizedTxHash) {
			matched = &txn
			break
		}
	}
	if matched == nil || matched.AmountMinor <= 0 {
		return nil, false, ErrStablecoinDepositNotVerified
	}
	if amountMinor > 0 && amountMinor != matched.AmountMinor {
		return nil, false, ErrStablecoinDepositAmountMismatch
	}
	amountMinor = matched.AmountMinor

	created, err := s.repo.CreateCryptoDeposit(ctx, &models.CryptoDeposit{
		ID:          uuid.New(),
		UserID:      parsedUserID,
		Provider:    models.PaymentProviderFlutterwave,
		Coin:        coin,
		Network:     network,
		TxHash:      normalizedTxHash,
		Address:     address,
		AmountMinor: amountMinor,
	})
	if err != nil {
		if errors.Is(err, repo.ErrCryptoDepositDuplicate) {
			existing, getErr := s.repo.GetCryptoDepositByTx(
				ctx,
				models.PaymentProviderFlutterwave,
				coin,
				network,
				normalizedTxHash,
			)
			if getErr != nil {
				return nil, false, getErr
			}
			if existing.UserID != parsedUserID {
				return nil, false, ErrStablecoinDepositDuplicate
			}
			s.attachDepositConversion(ctx, existing)
			return existing, false, nil
		}
		return nil, false, err
	}

	updated, err := s.startDepositConversion(ctx, created, baseCurrency)
	if err != nil {
		return nil, false, err
	}
	s.attachDepositConversion(ctx, updated)
	slog.Info("crypto_deposit.created",
		"deposit_id", created.ID.String(),
		"user_id", parsedUserID.String(),
		"coin", coin,
		"network", network,
		"amount_minor", amountMinor,
	)
	return updated, true, nil
}

func statementTransactionMatchesTxHash(
	txn flutterwave.WalletStatementTransaction,
	normalizedTxHash string,
) bool {
	reference := strings.ToLower(strings.TrimSpace(txn.Reference))
	if reference == normalizedTxHash {
		return true
	}
	if reference != "" && strings.TrimPrefix(reference, "0x") == strings.TrimPrefix(normalizedTxHash, "0x") {
		return true
	}
	remarks := strings.ToLower(txn.Remarks)
	return strings.Contains(remarks, normalizedTxHash)
}

func isValidCryptoDepositTxHash(raw string) bool {
	if len(raw) < 8 || len(raw) > 160 {
		return false
	}
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') || ch == 'x' || ch == 'X' {
			continue
		}
		return false
	}
	return true
}

func (s *StablecoinService) startDepositConversion(
	ctx context.Context,
	deposit *models.CryptoDeposit,
	baseCurrency string,
) (*models.CryptoDeposit, error) {
	coin := deposit.Coin
	unitFiatMinor := pow10Int64(models.CurrencyDecimals(baseCurrency))
	rate, err := s.provider.GetTransferRate(ctx, unitFiatMinor, baseCurrency, coin)
	if err != nil {
		s.failDeposit(ctx, deposit, "stablecoin rate quote failed: "+sanitizeStablecoinError(err.Error()), nil)
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, ErrStablecoinServiceNotConfigured
		}
		return nil, fmt.Errorf("%w: %s", ErrStablecoinProviderFailed, sanitizeStablecoinError(err.Error()))
	}
	if rate == nil || rate.SourceAmountMinor <= 0 ||
		!strings.EqualFold(rate.SourceCurrency, coin) ||
		!strings.EqualFold(rate.DestinationCurrency, baseCurrency) {
		s.failDeposit(ctx, deposit, "invalid stablecoin rate quote", nil)
		return nil, ErrStablecoinInvalidProviderReply
	}
	grossDestinationMinor := mulDivFloor(deposit.AmountMinor, unitFiatMinor, rate.SourceAmountMinor)

	// Flutterwave's conversion transfer request for stablecoin -> fiat uses the
	// destination fiat currency as `currency` and the stablecoin as
	// `debit_currency`, so quote the fee with the same orientation.
	feeResult, err := s.provider.GetTransferFee(
		ctx,
		grossDestinationMinor,
		baseCurrency,
		coin,
		"wallet",
	)
	if err != nil {
		s.failDeposit(ctx, deposit, "stablecoin fee quote failed: "+sanitizeStablecoinError(err.Error()), nil)
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, ErrStablecoinServiceNotConfigured
		}
		return nil, fmt.Errorf("%w: %s", ErrStablecoinProviderFailed, sanitizeStablecoinError(err.Error()))
	}
	netSourceMinor := deposit.AmountMinor
	fiatFeeMinor := int64(0)
	if feeResult != nil && feeResult.FeeMinor > 0 {
		if strings.EqualFold(feeResult.Currency, coin) {
			if feeResult.FeeMinor >= deposit.AmountMinor {
				s.failDeposit(ctx, deposit, "stablecoin amount does not cover conversion fee", nil)
				return nil, ErrStablecoinInvalidAmount
			}
			netSourceMinor = deposit.AmountMinor - feeResult.FeeMinor
		} else if strings.EqualFold(feeResult.Currency, baseCurrency) {
			fiatFeeMinor = feeResult.FeeMinor
		} else {
			s.failDeposit(ctx, deposit, "unexpected stablecoin conversion fee currency", nil)
			return nil, ErrStablecoinInvalidProviderReply
		}
	}
	destinationMinor := mulDivFloor(netSourceMinor, unitFiatMinor, rate.SourceAmountMinor) - fiatFeeMinor
	if destinationMinor <= 0 {
		s.failDeposit(ctx, deposit, "stablecoin deposit is too small to convert", nil)
		return nil, ErrStablecoinInvalidAmount
	}

	conversionID := uuid.New()
	conversion, err := s.repo.CreateWalletConversion(ctx, &models.WalletConversion{
		ID:                     conversionID,
		UserID:                 deposit.UserID,
		Provider:               models.PaymentProviderFlutterwave,
		ProviderReference:      "top1-convert-" + conversionID.String() + s.referenceSuffix,
		SourceCurrency:         coin,
		DestinationCurrency:    baseCurrency,
		SourceAmountMinor:      deposit.AmountMinor,
		DestinationAmountMinor: destinationMinor,
	})
	if err != nil {
		s.failDeposit(ctx, deposit, "persist conversion failed: "+truncateStablecoinError(err.Error()), nil)
		return nil, err
	}
	if _, err := s.repo.SetCryptoDepositConversion(ctx, deposit.ID, conversion.ID); err != nil {
		return nil, err
	}
	deposit.ConversionID = &conversion.ID

	result, err := s.provider.InitiateTransfer(ctx, flutterwave.InitiateTransferInput{
		Reference:     conversion.ProviderReference,
		AmountMinor:   conversion.DestinationAmountMinor,
		Currency:      conversion.DestinationCurrency,
		DebitCurrency: conversion.SourceCurrency,
		AccountBank:   "flutterwave",
		AccountNumber: s.merchantID,
		Narration:     "Top1 crypto deposit conversion " + conversion.ID.String(),
	})
	if err != nil {
		safeError := sanitizeStablecoinError(err.Error())
		s.failConversionAndDeposit(ctx, conversion, deposit, "provider conversion failed: "+safeError)
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, ErrStablecoinServiceNotConfigured
		}
		return nil, fmt.Errorf("%w: %s", ErrStablecoinProviderFailed, safeError)
	}
	if err := validateConversionProviderResult(conversion, result); err != nil {
		s.failConversionAndDeposit(ctx, conversion, deposit, "provider returned an invalid conversion response")
		return nil, ErrStablecoinInvalidProviderReply
	}
	processing, err := s.repo.MarkWalletConversionProcessing(
		ctx,
		conversion.ID,
		strconv.FormatInt(result.ID, 10),
	)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(strings.TrimSpace(result.Status)) {
	case "successful", "completed":
		if _, _, err := s.completeConversion(ctx, processing, result); err != nil {
			return nil, err
		}
		fresh, getErr := s.repo.GetCryptoDepositByID(ctx, deposit.ID)
		if getErr == nil {
			return fresh, nil
		}
	default:
	}
	fresh, err := s.repo.GetCryptoDepositByID(ctx, deposit.ID)
	if err != nil {
		return processingDeposit(deposit, processing), nil
	}
	return fresh, nil
}

func processingDeposit(deposit *models.CryptoDeposit, conversion *models.WalletConversion) *models.CryptoDeposit {
	copied := *deposit
	copied.Conversion = conversion
	if deposit.ConversionID == nil {
		id := conversion.ID
		copied.ConversionID = &id
	}
	return &copied
}

func (s *StablecoinService) failDeposit(
	ctx context.Context,
	deposit *models.CryptoDeposit,
	reason string,
	conversionID *uuid.UUID,
) {
	failCtx, cancel := context.WithTimeout(context.Background(), stablecoinFinalizeTimeout)
	defer cancel()
	_, _ = s.repo.MarkCryptoDepositFailed(failCtx, deposit.ID, truncateStablecoinError(reason), conversionID)
}

func (s *StablecoinService) failConversionAndDeposit(
	ctx context.Context,
	conversion *models.WalletConversion,
	deposit *models.CryptoDeposit,
	reason string,
) {
	failCtx, cancel := context.WithTimeout(context.Background(), stablecoinFinalizeTimeout)
	defer cancel()
	trimmed := truncateStablecoinError(reason)
	_, _ = s.repo.MarkWalletConversionFailed(failCtx, conversion.ID, trimmed)
	if deposit != nil {
		_, _ = s.repo.MarkCryptoDepositFailed(failCtx, deposit.ID, trimmed, &conversion.ID)
	} else if existingDeposit, err := s.repo.GetCryptoDepositByConversionID(failCtx, conversion.ID); err == nil {
		_, _ = s.repo.MarkCryptoDepositFailed(failCtx, existingDeposit.ID, trimmed, &conversion.ID)
	}
}

func validateConversionProviderResult(
	conversion *models.WalletConversion,
	result *flutterwave.TransferResult,
) error {
	if conversion == nil || result == nil || result.ID <= 0 ||
		strings.TrimSpace(result.Reference) != conversion.ProviderReference {
		return ErrStablecoinInvalidProviderReply
	}
	if !strings.EqualFold(result.Currency, conversion.DestinationCurrency) {
		return ErrStablecoinInvalidProviderReply
	}
	if result.DebitCurrency != "" &&
		!strings.EqualFold(result.DebitCurrency, conversion.SourceCurrency) {
		return ErrStablecoinInvalidProviderReply
	}
	if result.AmountMinor > 0 && result.AmountMinor != conversion.DestinationAmountMinor {
		return ErrStablecoinInvalidProviderReply
	}
	if result.FeeMinor < 0 {
		return ErrStablecoinInvalidProviderReply
	}
	return nil
}

// RefreshConversion verifies a processing wallet conversion with Flutterwave.
func (s *StablecoinService) RefreshConversion(
	ctx context.Context,
	userID string,
	conversionID string,
) (*models.WalletConversion, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrStablecoinInvalidUserID
	}
	parsedID, err := uuid.Parse(strings.TrimSpace(conversionID))
	if err != nil {
		return nil, ErrStablecoinInvalidConversionID
	}
	conversion, err := s.repo.GetWalletConversionByID(ctx, parsedID)
	if err != nil {
		if errors.Is(err, repo.ErrWalletConversionNotFound) {
			return nil, ErrStablecoinConversionNotFound
		}
		return nil, err
	}
	if conversion.UserID != parsedUserID {
		return nil, ErrStablecoinConversionNotFound
	}
	return s.refreshConversion(ctx, conversion)
}

func (s *StablecoinService) refreshConversion(
	ctx context.Context,
	conversion *models.WalletConversion,
) (*models.WalletConversion, error) {
	switch conversion.Status {
	case models.WalletConversionStatusCompleted:
		return conversion, nil
	case models.WalletConversionStatusFailed:
		s.ensureFailedConversionDepositFailed(ctx, conversion)
		return conversion, nil
	case models.WalletConversionStatusPending, models.WalletConversionStatusProcessing:
	default:
		return nil, ErrStablecoinStateConflict
	}
	if conversion.ProviderTransferID == nil ||
		strings.TrimSpace(*conversion.ProviderTransferID) == "" {
		return nil, ErrStablecoinStateConflict
	}
	if !s.configured() {
		return nil, ErrStablecoinServiceNotConfigured
	}
	transferID, err := strconv.ParseInt(strings.TrimSpace(*conversion.ProviderTransferID), 10, 64)
	if err != nil || transferID <= 0 {
		return nil, ErrStablecoinStateConflict
	}
	result, err := s.provider.VerifyTransfer(ctx, transferID)
	if err != nil {
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, ErrStablecoinServiceNotConfigured
		}
		return nil, fmt.Errorf("%w: %s", ErrStablecoinProviderFailed, sanitizeStablecoinError(err.Error()))
	}
	if result == nil || result.ID != transferID {
		return nil, ErrStablecoinInvalidProviderReply
	}
	if err := validateConversionProviderResult(conversion, result); err != nil {
		return nil, err
	}
	return s.applyConversionResult(ctx, conversion, result)
}

func (s *StablecoinService) applyConversionResult(
	ctx context.Context,
	conversion *models.WalletConversion,
	result *flutterwave.TransferResult,
) (*models.WalletConversion, error) {
	status := strings.ToLower(strings.TrimSpace(result.Status))
	switch status {
	case "successful", "completed":
		updated, _, err := s.completeConversion(ctx, conversion, result)
		return updated, err
	case "failed", "cancelled", "canceled", "reversed":
		_, err := s.markConversionFailed(ctx, conversion, "provider conversion "+status)
		latest, getErr := s.repo.GetWalletConversionByID(ctx, conversion.ID)
		if getErr != nil {
			return nil, getErr
		}
		return latest, err
	default:
		return conversion, nil
	}
}

func (s *StablecoinService) completeConversion(
	ctx context.Context,
	conversion *models.WalletConversion,
	result *flutterwave.TransferResult,
) (*models.WalletConversion, bool, error) {
	if conversion.Status == models.WalletConversionStatusCompleted {
		return conversion, false, nil
	}
	if conversion.Status != models.WalletConversionStatusPending &&
		conversion.Status != models.WalletConversionStatusProcessing {
		return nil, false, ErrStablecoinStateConflict
	}
	if conversion.ProviderTransferID == nil || strings.TrimSpace(*conversion.ProviderTransferID) == "" {
		processing, err := s.repo.MarkWalletConversionProcessing(
			ctx,
			conversion.ID,
			strconv.FormatInt(result.ID, 10),
		)
		if err != nil {
			return nil, false, err
		}
		conversion = processing
	}
	destinationAmount := conversion.DestinationAmountMinor
	if result.AmountMinor > 0 {
		destinationAmount = result.AmountMinor
	}
	if destinationAmount <= 0 {
		return nil, false, ErrStablecoinInvalidProviderReply
	}
	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, conversion.UserID); err != nil {
		return nil, false, fmt.Errorf("ensure conversion user wallet: %w", err)
	}
	_, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(
		ctx,
		conversion.UserID,
		conversion.DestinationCurrency,
	)
	if err != nil {
		return nil, false, fmt.Errorf("get conversion wallet account: %w", err)
	}
	clearingAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, conversion.DestinationCurrency),
		models.LedgerAccountTypeProviderClearing,
		conversion.DestinationCurrency,
		nil,
		nil,
	)
	if err != nil {
		return nil, false, fmt.Errorf("ensure conversion clearing account: %w", err)
	}
	feeCurrency := strings.ToUpper(strings.TrimSpace(result.FeeCurrency))
	if feeCurrency == "" {
		for _, code := range []string{conversion.SourceCurrency, conversion.DestinationCurrency} {
			if models.IsSupportedStablecoin(code) {
				feeCurrency = code
				break
			}
		}
	}
	transaction, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "conversion:complete:" + conversion.ID.String(),
		Description:    "Complete crypto deposit conversion " + conversion.ProviderReference,
		Currency:       conversion.DestinationCurrency,
		Metadata: map[string]any{
			"source":                   "crypto_deposit_conversion",
			"provider":                 models.PaymentProviderFlutterwave,
			"payment_method":           "stablecoin_conversion",
			"conversion_id":            conversion.ID.String(),
			"user_id":                  conversion.UserID.String(),
			"provider_reference":       conversion.ProviderReference,
			"provider_transfer_id":     result.ID,
			"source_currency":          conversion.SourceCurrency,
			"source_amount_minor":      conversion.SourceAmountMinor,
			"destination_currency":     conversion.DestinationCurrency,
			"destination_amount_minor": destinationAmount,
			"provider_fee_minor":       result.FeeMinor,
			"provider_fee_currency":    feeCurrency,
		},
		Entries: []PostingEntry{
			{
				AccountID:   clearingAccount.ID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: destinationAmount,
			},
			{
				AccountID:   availableAccountID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: destinationAmount,
			},
		},
	})
	if err != nil {
		return nil, false, fmt.Errorf("post conversion completion: %w", err)
	}
	completed, err := s.repo.MarkWalletConversionCompleted(
		ctx,
		conversion.ID,
		transaction.ID,
		result.FeeMinor,
		feeCurrency,
	)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.repo.GetWalletConversionByID(ctx, conversion.ID)
			if getErr == nil && current.Status == models.WalletConversionStatusCompleted {
				return current, false, nil
			}
		}
		return nil, false, err
	}
	if deposit, err := s.repo.GetCryptoDepositByConversionID(ctx, conversion.ID); err == nil {
		if _, err := s.repo.MarkCryptoDepositCredited(
			ctx,
			deposit.ID,
			transaction.ID,
			&conversion.ID,
		); err != nil {
			return nil, false, err
		}
	} else if !errors.Is(err, repo.ErrCryptoDepositNotFound) {
		return nil, false, err
	}
	slog.Info("wallet_conversion.completed",
		"conversion_id", completed.ID.String(),
		"user_id", completed.UserID.String(),
		"source_currency", completed.SourceCurrency,
		"destination_currency", completed.DestinationCurrency,
		"destination_amount_minor", destinationAmount,
		"fee_minor", completed.FeeMinor,
	)
	return completed, true, nil
}

func (s *StablecoinService) markConversionFailed(
	ctx context.Context,
	conversion *models.WalletConversion,
	reason string,
) (*models.WalletConversion, error) {
	failCtx, cancel := context.WithTimeout(context.Background(), stablecoinFinalizeTimeout)
	defer cancel()
	trimmed := truncateStablecoinError(reason)
	failed, err := s.repo.MarkWalletConversionFailed(failCtx, conversion.ID, trimmed)
	if err != nil {
		if errors.Is(err, repo.ErrPayoutStateConflict) {
			current, getErr := s.repo.GetWalletConversionByID(failCtx, conversion.ID)
			if getErr == nil {
				s.ensureFailedConversionDepositFailed(failCtx, current)
				return current, nil
			}
		}
		return nil, err
	}
	if deposit, getErr := s.repo.GetCryptoDepositByConversionID(failCtx, conversion.ID); getErr == nil {
		_, _ = s.repo.MarkCryptoDepositFailed(failCtx, deposit.ID, trimmed, &conversion.ID)
	}
	return failed, nil
}

func (s *StablecoinService) ensureFailedConversionDepositFailed(
	ctx context.Context,
	conversion *models.WalletConversion,
) {
	deposit, err := s.repo.GetCryptoDepositByConversionID(ctx, conversion.ID)
	if err != nil || deposit.Status == models.CryptoDepositStatusCredited {
		return
	}
	reason := "conversion failed"
	if conversion.FailureReason != nil && strings.TrimSpace(*conversion.FailureReason) != "" {
		reason = *conversion.FailureReason
	}
	_, _ = s.repo.MarkCryptoDepositFailed(ctx, deposit.ID, reason, &conversion.ID)
}

// ApplyTransferWebhook reconciles one verified transfer.completed webhook that
// belongs to a crypto deposit conversion.
func (s *StablecoinService) ApplyTransferWebhook(
	ctx context.Context,
	result *flutterwave.TransferResult,
) (*models.WalletConversion, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()
	if result == nil || result.ID <= 0 {
		return nil, false, ErrStablecoinInvalidProviderReply
	}
	providerTransferID := strconv.FormatInt(result.ID, 10)
	conversion, err := s.repo.GetWalletConversionByTransferID(
		ctx,
		models.PaymentProviderFlutterwave,
		providerTransferID,
	)
	if err != nil {
		if !errors.Is(err, repo.ErrWalletConversionNotFound) {
			return nil, false, err
		}
		conversion, err = s.repo.GetWalletConversionByReference(
			ctx,
			models.PaymentProviderFlutterwave,
			strings.TrimSpace(result.Reference),
		)
		if err != nil {
			if errors.Is(err, repo.ErrWalletConversionNotFound) {
				return nil, false, ErrStablecoinConversionNotFound
			}
			return nil, false, err
		}
	}
	if err := validateConversionProviderResult(conversion, result); err != nil {
		return nil, false, err
	}
	if conversion.Status == models.WalletConversionStatusCompleted ||
		conversion.Status == models.WalletConversionStatusFailed {
		providerStatus := strings.ToLower(strings.TrimSpace(result.Status))
		providerSuccess := providerStatus == "successful" || providerStatus == "completed"
		providerFailed := providerStatus == "failed" || providerStatus == "cancelled" ||
			providerStatus == "canceled" || providerStatus == "reversed"
		if (conversion.Status == models.WalletConversionStatusCompleted && providerSuccess) ||
			(conversion.Status == models.WalletConversionStatusFailed && providerFailed) {
			return conversion, false, nil
		}
		return nil, false, ErrStablecoinInvalidProviderReply
	}
	switch strings.ToLower(strings.TrimSpace(result.Status)) {
	case "successful", "completed":
		updated, changed, err := s.completeConversion(ctx, conversion, result)
		return updated, changed, err
	case "failed", "cancelled", "canceled", "reversed":
		normalized := strings.ToLower(strings.TrimSpace(result.Status))
		updated, err := s.markConversionFailed(ctx, conversion, "provider conversion "+normalized)
		if err != nil {
			return nil, false, err
		}
		return updated, true, nil
	default:
		return conversion, false, nil
	}
}

// ReconcileProcessingConversions verifies stale processing conversions as a
// fallback for missed transfer webhooks.
func (s *StablecoinService) ReconcileProcessingConversions(
	ctx context.Context,
) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	conversions, err := s.repo.ListWalletConversionsForReconciliation(ctx, 50)
	if err != nil {
		return 0, err
	}
	reconciled := 0
	for i := range conversions {
		conversion := conversions[i]
		itemCtx, itemCancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
		_, err := s.refreshConversion(itemCtx, &conversion)
		itemCancel()
		if err != nil {
			if errors.Is(err, ErrStablecoinServiceNotConfigured) {
				return reconciled, err
			}
			slog.Warn("wallet_conversion.reconcile_failed",
				"conversion_id", conversion.ID.String(),
				"error", err,
			)
			continue
		}
		reconciled++
	}
	return reconciled, nil
}

func (s *StablecoinService) ListCryptoDeposits(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.CryptoDepositListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrStablecoinInvalidUserID
	}
	limit, offset = normalizeStablecoinPagination(limit, offset)
	deposits, err := s.repo.ListCryptoDepositsByUser(ctx, parsedUserID, limit, offset)
	if err != nil {
		return nil, err
	}
	for i := range deposits {
		s.attachDepositConversion(ctx, &deposits[i])
	}
	return &models.CryptoDepositListResponse{
		Deposits: deposits,
		Limit:    limit,
		Offset:   offset,
	}, nil
}

func (s *StablecoinService) GetCryptoDeposit(
	ctx context.Context,
	userID string,
	depositID string,
) (*models.CryptoDeposit, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrStablecoinInvalidUserID
	}
	parsedID, err := uuid.Parse(strings.TrimSpace(depositID))
	if err != nil {
		return nil, ErrStablecoinInvalidDepositID
	}
	deposit, err := s.repo.GetCryptoDepositByID(ctx, parsedID)
	if err != nil {
		if errors.Is(err, repo.ErrCryptoDepositNotFound) {
			return nil, ErrStablecoinDepositNotFound
		}
		return nil, err
	}
	if deposit.UserID != parsedUserID {
		return nil, ErrStablecoinDepositNotFound
	}
	s.attachDepositConversion(ctx, deposit)
	return deposit, nil
}

func (s *StablecoinService) attachDepositConversion(
	ctx context.Context,
	deposit *models.CryptoDeposit,
) {
	if deposit == nil || deposit.ConversionID == nil {
		return
	}
	conversion, err := s.repo.GetWalletConversionByID(ctx, *deposit.ConversionID)
	if err == nil {
		deposit.Conversion = conversion
	}
}

func (s *StablecoinService) ListConversions(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.WalletConversionListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrStablecoinInvalidUserID
	}
	limit, offset = normalizeStablecoinPagination(limit, offset)
	conversions, err := s.repo.ListWalletConversionsByUser(ctx, parsedUserID, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.WalletConversionListResponse{
		Conversions: conversions,
		Limit:       limit,
		Offset:      offset,
	}, nil
}

func (s *StablecoinService) GetConversion(
	ctx context.Context,
	userID string,
	conversionID string,
) (*models.WalletConversion, error) {
	ctx, cancel := context.WithTimeout(ctx, stablecoinOperationTimeout)
	defer cancel()
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrStablecoinInvalidUserID
	}
	parsedID, err := uuid.Parse(strings.TrimSpace(conversionID))
	if err != nil {
		return nil, ErrStablecoinInvalidConversionID
	}
	conversion, err := s.repo.GetWalletConversionByID(ctx, parsedID)
	if err != nil {
		if errors.Is(err, repo.ErrWalletConversionNotFound) {
			return nil, ErrStablecoinConversionNotFound
		}
		return nil, err
	}
	if conversion.UserID != parsedUserID {
		return nil, ErrStablecoinConversionNotFound
	}
	return conversion, nil
}

func normalizeStablecoinPagination(limit int, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultCryptoListLimit
	}
	if limit > maxCryptoListLimit {
		limit = maxCryptoListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func pow10Int64(decimals int) int64 {
	value := int64(1)
	for i := 0; i < decimals; i++ {
		value *= 10
	}
	return value
}

func mulDivFloor(a, b, c int64) int64 {
	if c <= 0 {
		return 0
	}
	result := new(big.Int).Mul(big.NewInt(a), big.NewInt(b))
	result.Div(result, big.NewInt(c))
	if !result.IsInt64() {
		return 0
	}
	return result.Int64()
}

func sanitizeStablecoinError(text string) string {
	return truncateStablecoinError(strings.ToValidUTF8(text, ""))
}

func truncateStablecoinError(text string) string {
	text = strings.ToValidUTF8(text, "")
	if len(text) > stablecoinMaxErrorLen {
		text = text[:stablecoinMaxErrorLen]
	}
	return text
}

func isDefiniteStablecoinProviderRejection(err error) bool {
	return isDefinitePayoutProviderRejection(err)
}
