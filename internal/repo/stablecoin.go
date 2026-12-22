package repo

import (
	"context"
	"errors"
	"strings"
	"uuid"

	"top1/internal/db/sqlc"
	"top1/internal/models"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrCryptoDepositNotFound    = errors.New("crypto deposit not found")
	ErrCryptoDepositDuplicate   = errors.New("crypto deposit transaction already recorded")
	ErrWalletConversionNotFound = errors.New("wallet conversion not found")
)

type StablecoinRepository struct {
	pool    *pgxpool.Pool
	queries *sqlc.Queries
}

func NewStablecoinRepository(pool *pgxpool.Pool) *StablecoinRepository {
	return &StablecoinRepository{
		pool:    pool,
		queries: sqlc.New(pool),
	}
}

func (r *StablecoinRepository) CreateCryptoDeposit(
	ctx context.Context,
	deposit *models.CryptoDeposit,
) (*models.CryptoDeposit, error) {
	id := deposit.ID
	if id == uuid.Nil() {
		id = uuid.New()
	}
	row, err := r.queries.CreateCryptoDeposit(ctx, sqlc.CreateCryptoDepositParams{
		ID:          toPGUUID(id),
		UserID:      toPGUUID(deposit.UserID),
		Coin:        deposit.Coin,
		Network:     deposit.Network,
		TxHash:      deposit.TxHash,
		Address:     deposit.Address,
		AmountMinor: deposit.AmountMinor,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCryptoDepositDuplicate
		}
		return nil, err
	}
	mapped := mapCryptoDeposit(row)
	return &mapped, nil
}

func (r *StablecoinRepository) GetCryptoDepositByID(
	ctx context.Context,
	id uuid.UUID,
) (*models.CryptoDeposit, error) {
	row, err := r.queries.GetCryptoDepositByID(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCryptoDepositNotFound
		}
		return nil, err
	}
	mapped := mapCryptoDeposit(row)
	return &mapped, nil
}

func (r *StablecoinRepository) GetCryptoDepositByTx(
	ctx context.Context,
	provider string,
	coin string,
	network string,
	txHash string,
) (*models.CryptoDeposit, error) {
	if strings.TrimSpace(provider) == "" {
		provider = models.PaymentProviderFlutterwave
	}
	row, err := r.queries.GetCryptoDepositByTx(ctx, sqlc.GetCryptoDepositByTxParams{
		Provider: provider,
		Coin:     coin,
		Network:  network,
		TxHash:   txHash,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCryptoDepositNotFound
		}
		return nil, err
	}
	mapped := mapCryptoDeposit(row)
	return &mapped, nil
}

func (r *StablecoinRepository) GetCryptoDepositByConversionID(
	ctx context.Context,
	conversionID uuid.UUID,
) (*models.CryptoDeposit, error) {
	row, err := r.queries.GetCryptoDepositByConversionID(ctx, toPGUUID(conversionID))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCryptoDepositNotFound
		}
		return nil, err
	}
	mapped := mapCryptoDeposit(row)
	return &mapped, nil
}

func (r *StablecoinRepository) ListCryptoDepositsByUser(
	ctx context.Context,
	userID uuid.UUID,
	limit int,
	offset int,
) ([]models.CryptoDeposit, error) {
	rows, err := r.queries.ListCryptoDepositsByUser(ctx, sqlc.ListCryptoDepositsByUserParams{
		UserID: toPGUUID(userID),
		Limit:  int32(limit),
		Offset: int32(offset),
	})
	if err != nil {
		return nil, err
	}
	deposits := make([]models.CryptoDeposit, 0, len(rows))
	for _, row := range rows {
		deposits = append(deposits, mapCryptoDeposit(row))
	}
	return deposits, nil
}

func (r *StablecoinRepository) SetCryptoDepositConversion(
	ctx context.Context,
	id uuid.UUID,
	conversionID uuid.UUID,
) (*models.CryptoDeposit, error) {
	row, err := r.queries.SetCryptoDepositConversion(ctx, sqlc.SetCryptoDepositConversionParams{
		ID:           toPGUUID(id),
		ConversionID: toPGUUID(conversionID),
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCryptoDepositNotFound
		}
		return nil, err
	}
	mapped := mapCryptoDeposit(row)
	return &mapped, nil
}

func (r *StablecoinRepository) MarkCryptoDepositCredited(
	ctx context.Context,
	id uuid.UUID,
	ledgerTransactionID uuid.UUID,
	conversionID *uuid.UUID,
) (*models.CryptoDeposit, error) {
	var conversion pgtype.UUID
	if conversionID != nil {
		conversion = toPGUUID(*conversionID)
	}
	row, err := r.queries.MarkCryptoDepositCredited(ctx, sqlc.MarkCryptoDepositCreditedParams{
		ID:                  toPGUUID(id),
		LedgerTransactionID: toPGUUID(ledgerTransactionID),
		ConversionID:        conversion,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCryptoDepositNotFound
		}
		return nil, err
	}
	mapped := mapCryptoDeposit(row)
	return &mapped, nil
}

func (r *StablecoinRepository) MarkCryptoDepositFailed(
	ctx context.Context,
	id uuid.UUID,
	reason string,
	conversionID *uuid.UUID,
) (*models.CryptoDeposit, error) {
	trimmed := strings.TrimSpace(reason)
	var conversion pgtype.UUID
	if conversionID != nil {
		conversion = toPGUUID(*conversionID)
	}
	row, err := r.queries.MarkCryptoDepositFailed(ctx, sqlc.MarkCryptoDepositFailedParams{
		ID:            toPGUUID(id),
		FailureReason: &trimmed,
		ConversionID:  conversion,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrCryptoDepositNotFound
		}
		return nil, err
	}
	mapped := mapCryptoDeposit(row)
	return &mapped, nil
}

func (r *StablecoinRepository) CreateWalletConversion(
	ctx context.Context,
	conversion *models.WalletConversion,
) (*models.WalletConversion, error) {
	id := conversion.ID
	if id == uuid.Nil() {
		id = uuid.New()
	}
	row, err := r.queries.CreateWalletConversion(ctx, sqlc.CreateWalletConversionParams{
		ID:                     toPGUUID(id),
		UserID:                 toPGUUID(conversion.UserID),
		ProviderReference:      conversion.ProviderReference,
		SourceCurrency:         conversion.SourceCurrency,
		DestinationCurrency:    conversion.DestinationCurrency,
		SourceAmountMinor:      conversion.SourceAmountMinor,
		DestinationAmountMinor: conversion.DestinationAmountMinor,
	})
	if err != nil {
		return nil, err
	}
	mapped := mapWalletConversion(row)
	return &mapped, nil
}

func (r *StablecoinRepository) GetWalletConversionByID(
	ctx context.Context,
	id uuid.UUID,
) (*models.WalletConversion, error) {
	row, err := r.queries.GetWalletConversionByID(ctx, toPGUUID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrWalletConversionNotFound
		}
		return nil, err
	}
	mapped := mapWalletConversion(row)
	return &mapped, nil
}

func (r *StablecoinRepository) GetWalletConversionByReference(
	ctx context.Context,
	provider string,
	reference string,
) (*models.WalletConversion, error) {
	if strings.TrimSpace(provider) == "" {
		provider = models.PaymentProviderFlutterwave
	}
	row, err := r.queries.GetWalletConversionByReference(ctx, sqlc.GetWalletConversionByReferenceParams{
		Provider:          provider,
		ProviderReference: reference,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrWalletConversionNotFound
		}
		return nil, err
	}
	mapped := mapWalletConversion(row)
	return &mapped, nil
}

func (r *StablecoinRepository) GetWalletConversionByTransferID(
	ctx context.Context,
	provider string,
	transferID string,
) (*models.WalletConversion, error) {
	if strings.TrimSpace(provider) == "" {
		provider = models.PaymentProviderFlutterwave
	}
	row, err := r.queries.GetWalletConversionByTransferID(ctx, sqlc.GetWalletConversionByTransferIDParams{
		Provider:           provider,
		ProviderTransferID: &transferID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrWalletConversionNotFound
		}
		return nil, err
	}
	mapped := mapWalletConversion(row)
	return &mapped, nil
}

func (r *StablecoinRepository) ListWalletConversionsByUser(
	ctx context.Context,
	userID uuid.UUID,
	limit int,
	offset int,
) ([]models.WalletConversion, error) {
	rows, err := r.queries.ListWalletConversionsByUser(ctx, sqlc.ListWalletConversionsByUserParams{
		UserID: toPGUUID(userID),
		Limit:  int32(limit),
		Offset: int32(offset),
	})
	if err != nil {
		return nil, err
	}
	conversions := make([]models.WalletConversion, 0, len(rows))
	for _, row := range rows {
		conversions = append(conversions, mapWalletConversion(row))
	}
	return conversions, nil
}

func (r *StablecoinRepository) MarkWalletConversionProcessing(
	ctx context.Context,
	id uuid.UUID,
	providerTransferID string,
) (*models.WalletConversion, error) {
	row, err := r.queries.MarkWalletConversionProcessing(ctx, sqlc.MarkWalletConversionProcessingParams{
		ID:                 toPGUUID(id),
		ProviderTransferID: &providerTransferID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapWalletConversion(row)
	return &mapped, nil
}

func (r *StablecoinRepository) MarkWalletConversionCompleted(
	ctx context.Context,
	id uuid.UUID,
	ledgerTransactionID uuid.UUID,
	feeMinor int64,
	feeCurrency string,
) (*models.WalletConversion, error) {
	var feeCurrencyPtr *string
	if trimmed := strings.ToUpper(strings.TrimSpace(feeCurrency)); trimmed != "" {
		feeCurrencyPtr = &trimmed
	}
	row, err := r.queries.MarkWalletConversionCompleted(ctx, sqlc.MarkWalletConversionCompletedParams{
		ID:                  toPGUUID(id),
		LedgerTransactionID: toPGUUID(ledgerTransactionID),
		FeeMinor:            feeMinor,
		FeeCurrency:         feeCurrencyPtr,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapWalletConversion(row)
	return &mapped, nil
}

func (r *StablecoinRepository) MarkWalletConversionFailed(
	ctx context.Context,
	id uuid.UUID,
	reason string,
) (*models.WalletConversion, error) {
	trimmed := strings.TrimSpace(reason)
	row, err := r.queries.MarkWalletConversionFailed(ctx, sqlc.MarkWalletConversionFailedParams{
		ID:            toPGUUID(id),
		FailureReason: &trimmed,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrPayoutStateConflict
		}
		return nil, err
	}
	mapped := mapWalletConversion(row)
	return &mapped, nil
}

func (r *StablecoinRepository) ListWalletConversionsForReconciliation(
	ctx context.Context,
	limit int,
) ([]models.WalletConversion, error) {
	rows, err := r.queries.ListWalletConversionsForReconciliation(ctx, int32(limit))
	if err != nil {
		return nil, err
	}
	conversions := make([]models.WalletConversion, 0, len(rows))
	for _, row := range rows {
		conversions = append(conversions, mapWalletConversion(row))
	}
	return conversions, nil
}

func mapCryptoDeposit(row sqlc.CryptoDeposit) models.CryptoDeposit {
	return models.CryptoDeposit{
		ID:                  uuid.UUID(row.ID.Bytes),
		UserID:              uuid.UUID(row.UserID.Bytes),
		Provider:            row.Provider,
		Coin:                row.Coin,
		Network:             row.Network,
		TxHash:              row.TxHash,
		Address:             row.Address,
		AmountMinor:         row.AmountMinor,
		Status:              row.Status,
		ConversionID:        nullableUUID(row.ConversionID),
		LedgerTransactionID: nullableUUID(row.LedgerTransactionID),
		FailureReason:       row.FailureReason,
		CreatedAt:           row.CreatedAt.Time,
		UpdatedAt:           row.UpdatedAt.Time,
	}
}

func mapWalletConversion(row sqlc.WalletConversion) models.WalletConversion {
	return models.WalletConversion{
		ID:                     uuid.UUID(row.ID.Bytes),
		UserID:                 uuid.UUID(row.UserID.Bytes),
		Provider:               row.Provider,
		ProviderReference:      row.ProviderReference,
		ProviderTransferID:     row.ProviderTransferID,
		SourceCurrency:         row.SourceCurrency,
		DestinationCurrency:    row.DestinationCurrency,
		SourceAmountMinor:      row.SourceAmountMinor,
		DestinationAmountMinor: row.DestinationAmountMinor,
		FeeMinor:               row.FeeMinor,
		FeeCurrency:            row.FeeCurrency,
		Status:                 row.Status,
		FailureReason:          row.FailureReason,
		LedgerTransactionID:    nullableUUID(row.LedgerTransactionID),
		CompletedAt:            nullableTime(row.CompletedAt),
		CreatedAt:              row.CreatedAt.Time,
		UpdatedAt:              row.UpdatedAt.Time,
	}
}
