package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

const (
	virtualAccountProvisionTimeout = 25 * time.Second
	virtualAccountStaleAfter       = 2 * time.Minute
	virtualAccountMaxErrorLen      = 1000
	defaultVADepositListLimit      = 20
	maxVADepositListLimit          = 100
)

var (
	ErrVirtualAccountInvalidUserID       = errors.New("invalid virtual account user id")
	ErrVirtualAccountInvalidIdentity     = errors.New("provide exactly one valid 11-digit BVN or NIN to set up bank-transfer funding")
	ErrVirtualAccountNotFound            = errors.New("virtual account not found")
	ErrVirtualAccountProvisioning        = errors.New("virtual account provisioning is already in progress")
	ErrVirtualAccountNotConfigured       = errors.New("virtual account provisioning is not configured")
	ErrVirtualAccountProviderFailed      = errors.New("virtual account provider is unavailable")
	ErrVirtualAccountUnsupportedCurrency = errors.New("virtual accounts are only available for NGN wallets")
)

// FlutterwaveVirtualAccountClient is implemented by *flutterwave.Client and
// test fakes.
type FlutterwaveVirtualAccountClient interface {
	Enabled() bool
	CreateStaticVirtualAccount(
		ctx context.Context,
		input flutterwave.CreateStaticVirtualAccountInput,
	) (*flutterwave.StaticVirtualAccount, error)
}

type FlutterwaveVirtualAccountService struct {
	payments      *repo.FlutterwaveRepository
	authRepo      *repo.AuthRepository
	provider      FlutterwaveVirtualAccountClient
	encryptionKey string
}

func NewFlutterwaveVirtualAccountService(
	payments *repo.FlutterwaveRepository,
	authRepo *repo.AuthRepository,
	provider FlutterwaveVirtualAccountClient,
	encryptionKey string,
) *FlutterwaveVirtualAccountService {
	return &FlutterwaveVirtualAccountService{
		payments:      payments,
		authRepo:      authRepo,
		provider:      provider,
		encryptionKey: encryptionKey,
	}
}

// ProvisionVirtualAccount is the explicit opt-in for bank-transfer funding. It
// returns the user's existing active NGN static virtual account or creates one
// via Flutterwave. Users who never opt in keep their normal ledger wallets and
// have no virtual-account row. BVN/NIN is encrypted before storage and is never
// returned to clients. On retries, a failed or stale attempt is reclaimed with
// the same deterministic tx_ref.
func (s *FlutterwaveVirtualAccountService) ProvisionVirtualAccount(
	ctx context.Context,
	userID string,
	bvn string,
	nin string,
) (*models.FlutterwaveVirtualAccount, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, virtualAccountProvisionTimeout)
	defer cancel()

	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, false, ErrVirtualAccountInvalidUserID
	}

	existing, err := s.payments.GetVirtualAccountByUserID(ctx, parsedUserID)
	if err == nil {
		switch existing.Status {
		case models.FlutterwaveVirtualAccountStatusActive:
			return existing, false, nil
		case models.FlutterwaveVirtualAccountStatusProvisioning:
			if time.Since(existing.UpdatedAt) < virtualAccountStaleAfter {
				return nil, false, ErrVirtualAccountProvisioning
			}
		}
	} else if !errors.Is(err, repo.ErrVirtualAccountNotFound) {
		return nil, false, err
	}

	accountOwner, err := s.authRepo.GetUserByID(ctx, parsedUserID.String())
	if err != nil {
		return nil, false, fmt.Errorf("load user for virtual account: %w", err)
	}
	if models.BaseCurrencyForNationality(accountOwner.Nationality) != models.CurrencyNGN {
		return nil, false, ErrVirtualAccountUnsupportedCurrency
	}

	identityType, identityValue, err := normalizeVirtualAccountIdentity(bvn, nin)
	if err != nil {
		return nil, false, err
	}
	if s.provider == nil || !s.provider.Enabled() {
		return nil, false, ErrVirtualAccountNotConfigured
	}

	key, err := parsePaymentsEncryptionKey(s.encryptionKey)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrVirtualAccountNotConfigured, err)
	}
	encryptedIdentity, err := encryptPaymentIdentity(identityValue, key)
	if err != nil {
		return nil, false, fmt.Errorf("encrypt payment identity: %w", err)
	}

	account, claimed, err := s.payments.ClaimVirtualAccountProvisioning(
		ctx,
		repo.ClaimVirtualAccountProvisioningParams{
			UserID:            parsedUserID,
			TxRef:             virtualAccountTxRef(parsedUserID),
			IdentityType:      identityType,
			IdentityEncrypted: encryptedIdentity,
		},
	)
	if err != nil {
		return nil, false, err
	}
	if !claimed {
		if account.Status == models.FlutterwaveVirtualAccountStatusActive {
			return account, false, nil
		}
		return nil, false, ErrVirtualAccountProvisioning
	}

	user := accountOwner
	phoneNumber := ""
	if user.PhoneNumber != nil {
		phoneNumber = strings.TrimSpace(*user.PhoneNumber)
	}

	input := flutterwave.CreateStaticVirtualAccountInput{
		Email:       user.Email,
		FirstName:   user.FirstName,
		LastName:    user.LastName,
		PhoneNumber: phoneNumber,
		Narration:   "Top1 wallet funding",
		TxRef:       account.TxRef,
	}
	if identityType == models.FlutterwaveVirtualAccountIdentityBVN {
		input.BVN = identityValue
	} else {
		input.NIN = identityValue
	}

	created, err := s.provider.CreateStaticVirtualAccount(ctx, input)
	if err != nil {
		safeError := sanitizeVirtualAccountError(err.Error(), identityValue)
		s.markVirtualAccountFailed(ctx, account.ID, safeError)
		if errors.Is(err, flutterwave.ErrNotConfigured) {
			return nil, false, ErrVirtualAccountNotConfigured
		}
		return nil, false, fmt.Errorf("%w: %s", ErrVirtualAccountProviderFailed, safeError)
	}
	if created == nil {
		s.markVirtualAccountFailed(ctx, account.ID, "provider returned an empty virtual account")
		return nil, false, fmt.Errorf("%w: empty provider response", ErrVirtualAccountProviderFailed)
	}

	active, err := s.payments.MarkVirtualAccountActive(
		ctx,
		account.ID,
		created.AccountNumber,
		created.BankName,
		created.OrderRef,
		created.FLWRef,
	)
	if err != nil {
		return nil, false, fmt.Errorf("persist virtual account: %w", err)
	}

	slog.Info("flutterwave_virtual_account.provisioned",
		"user_id", parsedUserID.String(),
		"virtual_account_id", active.ID.String(),
	)
	return active, true, nil
}

// ListDeposits returns verified bank-transfer deposits credited through the
// user's NGN virtual account, newest first.
func (s *FlutterwaveVirtualAccountService) ListDeposits(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.FlutterwaveVirtualAccountDepositListResponse, error) {
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrVirtualAccountInvalidUserID
	}
	if limit <= 0 {
		limit = defaultVADepositListLimit
	}
	if limit > maxVADepositListLimit {
		limit = maxVADepositListLimit
	}
	if offset < 0 {
		offset = 0
	}
	deposits, err := s.payments.ListVirtualAccountDepositsByUser(ctx, parsedUserID, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.FlutterwaveVirtualAccountDepositListResponse{
		Deposits: deposits,
		Limit:    limit,
		Offset:   offset,
	}, nil
}

// GetVirtualAccount returns the user's recorded virtual account, including a
// failed/provisioning attempt, or ErrVirtualAccountNotFound when none exists.
func (s *FlutterwaveVirtualAccountService) GetVirtualAccount(
	ctx context.Context,
	userID string,
) (*models.FlutterwaveVirtualAccount, error) {
	parsedUserID, err := uuid.Parse(strings.TrimSpace(userID))
	if err != nil {
		return nil, ErrVirtualAccountInvalidUserID
	}

	account, err := s.payments.GetVirtualAccountByUserID(ctx, parsedUserID)
	if err != nil {
		if errors.Is(err, repo.ErrVirtualAccountNotFound) {
			return nil, ErrVirtualAccountNotFound
		}
		return nil, err
	}
	return account, nil
}

func (s *FlutterwaveVirtualAccountService) markVirtualAccountFailed(
	ctx context.Context,
	id uuid.UUID,
	errorText string,
) {
	// The request context may already be cancelled; persist the failure with a
	// short detached context so a retry can reclaim the row immediately.
	failCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.payments.MarkVirtualAccountFailed(
		failCtx,
		id,
		truncateVirtualAccountError(errorText),
	); err != nil {
		slog.Error("flutterwave_virtual_account.mark_failed_error",
			"virtual_account_id", id.String(),
			"error", err,
		)
	}
}

func virtualAccountTxRef(userID uuid.UUID) string {
	return "top1-va-" + userID.String()
}

func normalizeVirtualAccountIdentity(
	bvn string,
	nin string,
) (string, string, error) {
	trimmedBVN := strings.TrimSpace(bvn)
	trimmedNIN := strings.TrimSpace(nin)

	if (trimmedBVN == "") == (trimmedNIN == "") {
		return "", "", ErrVirtualAccountInvalidIdentity
	}

	identityType := models.FlutterwaveVirtualAccountIdentityBVN
	identityValue := trimmedBVN
	if identityValue == "" {
		identityType = models.FlutterwaveVirtualAccountIdentityNIN
		identityValue = trimmedNIN
	}

	if len(identityValue) != 11 {
		return "", "", ErrVirtualAccountInvalidIdentity
	}
	for i := 0; i < len(identityValue); i++ {
		if identityValue[i] < '0' || identityValue[i] > '9' {
			return "", "", ErrVirtualAccountInvalidIdentity
		}
	}

	return identityType, identityValue, nil
}

func sanitizeVirtualAccountError(text string, identityValue string) string {
	if identityValue != "" {
		text = strings.ReplaceAll(text, identityValue, "[redacted]")
	}
	return truncateVirtualAccountError(text)
}

func truncateVirtualAccountError(text string) string {
	text = strings.ToValidUTF8(text, "")
	if len(text) > virtualAccountMaxErrorLen {
		text = text[:virtualAccountMaxErrorLen]
	}
	return text
}
