package repo

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
)

var (
	ErrVirtualAccountNotFound        = errors.New("virtual account not found")
	ErrVirtualAccountStateConflict   = errors.New("virtual account is not provisioning")
	ErrVirtualAccountDepositNotFound = errors.New("virtual account deposit not found")
	ErrVirtualAccountDepositMismatch = errors.New("virtual account deposit does not match the verified payment")
)

type ClaimVirtualAccountProvisioningParams struct {
	UserID            uuid.UUID
	TxRef             string
	IdentityType      string
	IdentityEncrypted []byte
}

// ClaimVirtualAccountProvisioning atomically inserts a provisioning row for a
// user or reclaims a failed/stale attempt. If no row can be claimed because the
// account is active or another attempt is in progress, it returns the existing
// row with claimed=false.
func (r *FlutterwaveRepository) ClaimVirtualAccountProvisioning(
	ctx context.Context,
	params ClaimVirtualAccountProvisioningParams,
) (*models.FlutterwaveVirtualAccount, bool, error) {
	row, err := r.queries.ClaimFlutterwaveVirtualAccount(
		ctx,
		sqlc.ClaimFlutterwaveVirtualAccountParams{
			ID:                toPGUUID(uuid.New()),
			UserID:            toPGUUID(params.UserID),
			TxRef:             params.TxRef,
			IdentityType:      params.IdentityType,
			IdentityEncrypted: append([]byte(nil), params.IdentityEncrypted...),
		},
	)
	if err == nil {
		mapped := mapFlutterwaveVirtualAccount(row)
		return &mapped, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}

	existing, err := r.queries.GetFlutterwaveVirtualAccountByUserID(
		ctx,
		toPGUUID(params.UserID),
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, ErrVirtualAccountNotFound
		}
		return nil, false, err
	}

	mapped := mapFlutterwaveVirtualAccount(existing)
	return &mapped, false, nil
}

func (r *FlutterwaveRepository) GetVirtualAccountByUserID(
	ctx context.Context,
	userID uuid.UUID,
) (*models.FlutterwaveVirtualAccount, error) {
	row, err := r.queries.GetFlutterwaveVirtualAccountByUserID(
		ctx,
		toPGUUID(userID),
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVirtualAccountNotFound
		}
		return nil, err
	}

	mapped := mapFlutterwaveVirtualAccount(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) GetVirtualAccountByTxRef(
	ctx context.Context,
	txRef string,
) (*models.FlutterwaveVirtualAccount, error) {
	row, err := r.queries.GetFlutterwaveVirtualAccountByTxRef(ctx, txRef)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVirtualAccountNotFound
		}
		return nil, err
	}

	mapped := mapFlutterwaveVirtualAccount(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) MarkVirtualAccountActive(
	ctx context.Context,
	id uuid.UUID,
	accountNumber string,
	bankName string,
	orderRef string,
	flwRef string,
) (*models.FlutterwaveVirtualAccount, error) {
	var providerReference *string
	if strings.TrimSpace(flwRef) != "" {
		trimmed := strings.TrimSpace(flwRef)
		providerReference = &trimmed
	}

	row, err := r.queries.MarkFlutterwaveVirtualAccountActive(
		ctx,
		sqlc.MarkFlutterwaveVirtualAccountActiveParams{
			ID:            toPGUUID(id),
			AccountNumber: &accountNumber,
			BankName:      &bankName,
			OrderRef:      &orderRef,
			FlwRef:        providerReference,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVirtualAccountStateConflict
		}
		return nil, err
	}

	mapped := mapFlutterwaveVirtualAccount(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) MarkVirtualAccountFailed(
	ctx context.Context,
	id uuid.UUID,
	lastError string,
) error {
	_, err := r.queries.MarkFlutterwaveVirtualAccountFailed(
		ctx,
		sqlc.MarkFlutterwaveVirtualAccountFailedParams{
			ID:        toPGUUID(id),
			LastError: &lastError,
		},
	)
	return err
}

// GetOrCreateVirtualAccountDeposit records one verified static virtual account
// deposit. The provider transaction id is unique; an existing deposit must
// match the same account, currency and amount or a mismatch error is returned.
func (r *FlutterwaveRepository) GetOrCreateVirtualAccountDeposit(
	ctx context.Context,
	deposit *models.FlutterwaveVirtualAccountDeposit,
) (*models.FlutterwaveVirtualAccountDeposit, bool, error) {
	id := deposit.ID
	if id == uuid.Nil() {
		id = uuid.New()
	}
	provider := strings.TrimSpace(deposit.Provider)
	if provider == "" {
		provider = models.PaymentProviderFlutterwave
	}

	var providerReference *string
	if deposit.ProviderReference != nil && strings.TrimSpace(*deposit.ProviderReference) != "" {
		trimmed := strings.TrimSpace(*deposit.ProviderReference)
		providerReference = &trimmed
	}

	row, err := r.queries.CreateFlutterwaveVirtualAccountDeposit(
		ctx,
		sqlc.CreateFlutterwaveVirtualAccountDepositParams{
			ID:                    toPGUUID(id),
			VirtualAccountID:      toPGUUID(deposit.VirtualAccountID),
			UserID:                toPGUUID(deposit.UserID),
			Provider:              provider,
			ProviderTransactionID: deposit.ProviderTransactionID,
			ProviderReference:     providerReference,
			TxRef:                 deposit.TxRef,
			Currency:              deposit.Currency,
			AmountMinor:           deposit.AmountMinor,
		},
	)
	if err == nil {
		mapped := mapFlutterwaveVirtualAccountDeposit(row)
		return &mapped, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, false, err
	}

	existingRow, err := r.queries.GetFlutterwaveVirtualAccountDepositByProviderTransaction(
		ctx,
		sqlc.GetFlutterwaveVirtualAccountDepositByProviderTransactionParams{
			Provider:              provider,
			ProviderTransactionID: deposit.ProviderTransactionID,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, ErrVirtualAccountDepositNotFound
		}
		return nil, false, err
	}

	existing := mapFlutterwaveVirtualAccountDeposit(existingRow)
	if existing.VirtualAccountID != deposit.VirtualAccountID ||
		existing.UserID != deposit.UserID ||
		existing.TxRef != deposit.TxRef ||
		existing.Currency != deposit.Currency ||
		existing.AmountMinor != deposit.AmountMinor {
		return nil, false, ErrVirtualAccountDepositMismatch
	}

	return &existing, false, nil
}

// ListVirtualAccountDepositsByUser returns verified NGN virtual-account
// deposits for one user, newest first.
func (r *FlutterwaveRepository) ListVirtualAccountDepositsByUser(
	ctx context.Context,
	userID uuid.UUID,
	limit int,
	offset int,
) ([]models.FlutterwaveVirtualAccountDeposit, error) {
	rows, err := r.queries.ListFlutterwaveVirtualAccountDepositsByUser(
		ctx,
		sqlc.ListFlutterwaveVirtualAccountDepositsByUserParams{
			UserID: toPGUUID(userID),
			Limit:  int32(limit),
			Offset: int32(offset),
		},
	)
	if err != nil {
		return nil, err
	}
	deposits := make([]models.FlutterwaveVirtualAccountDeposit, 0, len(rows))
	for _, row := range rows {
		deposits = append(deposits, mapFlutterwaveVirtualAccountDeposit(row))
	}
	return deposits, nil
}

// GetVirtualAccountDepositByProviderTransaction loads one recorded deposit by
// provider transaction id.
func (r *FlutterwaveRepository) GetVirtualAccountDepositByProviderTransaction(
	ctx context.Context,
	provider string,
	providerTransactionID string,
) (*models.FlutterwaveVirtualAccountDeposit, error) {
	if strings.TrimSpace(provider) == "" {
		provider = models.PaymentProviderFlutterwave
	}
	row, err := r.queries.GetFlutterwaveVirtualAccountDepositByProviderTransaction(
		ctx,
		sqlc.GetFlutterwaveVirtualAccountDepositByProviderTransactionParams{
			Provider:              provider,
			ProviderTransactionID: providerTransactionID,
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVirtualAccountDepositNotFound
		}
		return nil, err
	}

	mapped := mapFlutterwaveVirtualAccountDeposit(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) MarkVirtualAccountDepositSucceeded(
	ctx context.Context,
	id uuid.UUID,
	ledgerTransactionID uuid.UUID,
) (*models.FlutterwaveVirtualAccountDeposit, error) {
	row, err := r.queries.MarkFlutterwaveVirtualAccountDepositSucceeded(
		ctx,
		sqlc.MarkFlutterwaveVirtualAccountDepositSucceededParams{
			ID:                  toPGUUID(id),
			LedgerTransactionID: toPGUUID(ledgerTransactionID),
		},
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrVirtualAccountDepositNotFound
		}
		return nil, err
	}

	mapped := mapFlutterwaveVirtualAccountDeposit(row)
	return &mapped, nil
}

func (r *FlutterwaveRepository) MarkVirtualAccountDepositFailed(
	ctx context.Context,
	id uuid.UUID,
	failureReason string,
) error {
	_, err := r.queries.MarkFlutterwaveVirtualAccountDepositFailed(
		ctx,
		sqlc.MarkFlutterwaveVirtualAccountDepositFailedParams{
			ID:            toPGUUID(id),
			FailureReason: &failureReason,
		},
	)
	return err
}

func mapFlutterwaveVirtualAccount(
	row sqlc.FlutterwaveVirtualAccount,
) models.FlutterwaveVirtualAccount {
	return models.FlutterwaveVirtualAccount{
		ID:                uuid.UUID(row.ID.Bytes),
		UserID:            uuid.UUID(row.UserID.Bytes),
		Provider:          row.Provider,
		Currency:          row.Currency,
		TxRef:             row.TxRef,
		Status:            row.Status,
		AccountNumber:     row.AccountNumber,
		BankName:          row.BankName,
		OrderRef:          row.OrderRef,
		ProviderReference: row.FlwRef,
		ProvisionedAt:     nullableTime(row.ProvisionedAt),
		CreatedAt:         row.CreatedAt.Time,
		UpdatedAt:         row.UpdatedAt.Time,
		IdentityType:      row.IdentityType,
		IdentityEncrypted: append([]byte(nil), row.IdentityEncrypted...),
		LastError:         row.LastError,
	}
}

func mapFlutterwaveVirtualAccountDeposit(
	row sqlc.FlutterwaveVirtualAccountDeposit,
) models.FlutterwaveVirtualAccountDeposit {
	return models.FlutterwaveVirtualAccountDeposit{
		ID:                    uuid.UUID(row.ID.Bytes),
		VirtualAccountID:      uuid.UUID(row.VirtualAccountID.Bytes),
		UserID:                uuid.UUID(row.UserID.Bytes),
		Provider:              row.Provider,
		ProviderTransactionID: row.ProviderTransactionID,
		ProviderReference:     row.ProviderReference,
		TxRef:                 row.TxRef,
		Currency:              row.Currency,
		AmountMinor:           row.AmountMinor,
		Status:                row.Status,
		LedgerTransactionID:   nullableUUID(row.LedgerTransactionID),
		FailureReason:         row.FailureReason,
		SucceededAt:           nullableTime(row.SucceededAt),
		CreatedAt:             row.CreatedAt.Time,
		UpdatedAt:             row.UpdatedAt.Time,
	}
}
