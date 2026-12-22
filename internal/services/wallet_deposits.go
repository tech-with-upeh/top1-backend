package services

import (
	"context"
	"errors"
	"sort"
	"strings"
	"uuid"

	"top1/internal/models"
)

const (
	defaultWalletDepositListLimit = 20
	maxWalletDepositListLimit     = 100
	maxWalletDepositMergeFetch    = 500
)

var ErrWalletDepositInvalidUserID = errors.New("invalid wallet deposit user id")

type WalletPaymentIntentLister interface {
	ListPaymentIntents(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.PaymentIntentListResponse, error)
}

type WalletVirtualAccountDepositLister interface {
	ListDeposits(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.FlutterwaveVirtualAccountDepositListResponse, error)
}

type WalletCryptoDepositLister interface {
	ListCryptoDeposits(
		ctx context.Context,
		userID string,
		limit int,
		offset int,
	) (*models.CryptoDepositListResponse, error)
}

// WalletDepositService merges the three funding histories (fiat top-up
// intents, NGN virtual-account deposits, and external USDT/USDC deposits) into
// one newest-first feed for GET /api/v1/wallet/deposits.
type WalletDepositService struct {
	paymentIntents  WalletPaymentIntentLister
	virtualAccounts WalletVirtualAccountDepositLister
	cryptoDeposits  WalletCryptoDepositLister
}

func NewWalletDepositService(
	paymentIntents WalletPaymentIntentLister,
	virtualAccounts WalletVirtualAccountDepositLister,
	cryptoDeposits WalletCryptoDepositLister,
) *WalletDepositService {
	return &WalletDepositService{
		paymentIntents:  paymentIntents,
		virtualAccounts: virtualAccounts,
		cryptoDeposits:  cryptoDeposits,
	}
}

func (s *WalletDepositService) ListDeposits(
	ctx context.Context,
	userID string,
	limit int,
	offset int,
) (*models.WalletDepositListResponse, error) {
	if _, err := uuid.Parse(strings.TrimSpace(userID)); err != nil {
		return nil, ErrWalletDepositInvalidUserID
	}
	if limit <= 0 {
		limit = defaultWalletDepositListLimit
	}
	if limit > maxWalletDepositListLimit {
		limit = maxWalletDepositListLimit
	}
	if offset < 0 {
		offset = 0
	}
	fetchLimit := limit + offset
	if fetchLimit > maxWalletDepositMergeFetch {
		fetchLimit = maxWalletDepositMergeFetch
	}

	entries := make([]models.WalletDepositEntry, 0, fetchLimit*3)
	if s.paymentIntents != nil {
		response, err := s.paymentIntents.ListPaymentIntents(ctx, userID, fetchLimit, 0)
		if err != nil {
			return nil, err
		}
		if response != nil {
			for _, intent := range response.PaymentIntents {
				reference := ""
				if intent.ProviderTransactionID != nil {
					reference = strings.TrimSpace(*intent.ProviderTransactionID)
				}
				entries = append(entries, models.WalletDepositEntry{
					ID:                intent.ID,
					Type:              models.WalletDepositTypeFiatTopup,
					Status:            intent.Status,
					Currency:          intent.Currency,
					AmountMinor:       intent.AmountMinor,
					Method:            "checkout",
					Provider:          intent.Provider,
					ProviderReference: reference,
					Reference:         intent.TxRef,
					CreatedAt:         intent.CreatedAt,
					UpdatedAt:         intent.UpdatedAt,
				})
			}
		}
	}
	if s.virtualAccounts != nil {
		response, err := s.virtualAccounts.ListDeposits(ctx, userID, fetchLimit, 0)
		if err != nil {
			return nil, err
		}
		if response != nil {
			for _, deposit := range response.Deposits {
				reference := deposit.ProviderTransactionID
				if deposit.ProviderReference != nil && strings.TrimSpace(*deposit.ProviderReference) != "" {
					reference = strings.TrimSpace(*deposit.ProviderReference)
				}
				entries = append(entries, models.WalletDepositEntry{
					ID:                deposit.ID,
					Type:              models.WalletDepositTypeVirtualAccountDeposit,
					Status:            deposit.Status,
					Currency:          deposit.Currency,
					AmountMinor:       deposit.AmountMinor,
					Method:            "bank_transfer",
					Provider:          deposit.Provider,
					ProviderReference: reference,
					Reference:         deposit.TxRef,
					CreatedAt:         deposit.CreatedAt,
					UpdatedAt:         deposit.UpdatedAt,
				})
			}
		}
	}
	if s.cryptoDeposits != nil {
		response, err := s.cryptoDeposits.ListCryptoDeposits(ctx, userID, fetchLimit, 0)
		if err != nil {
			return nil, err
		}
		if response != nil {
			for _, deposit := range response.Deposits {
				entries = append(entries, models.WalletDepositEntry{
					ID:                deposit.ID,
					Type:              models.WalletDepositTypeCryptoDeposit,
					Status:            deposit.Status,
					Currency:          deposit.Coin,
					AmountMinor:       deposit.AmountMinor,
					Method:            "stablecoin",
					Provider:          deposit.Provider,
					ProviderReference: deposit.TxHash,
					Reference:         deposit.TxHash,
					ConversionID:      deposit.ConversionID,
					CreatedAt:         deposit.CreatedAt,
					UpdatedAt:         deposit.UpdatedAt,
				})
			}
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if !entries[i].CreatedAt.Equal(entries[j].CreatedAt) {
			return entries[i].CreatedAt.After(entries[j].CreatedAt)
		}
		return entries[i].ID.String() > entries[j].ID.String()
	})
	start := offset
	if start > len(entries) {
		start = len(entries)
	}
	end := start + limit
	if end > len(entries) {
		end = len(entries)
	}
	result := entries[start:end]
	if result == nil {
		result = []models.WalletDepositEntry{}
	}
	return &models.WalletDepositListResponse{
		Deposits: result,
		Limit:    limit,
		Offset:   offset,
	}, nil
}
