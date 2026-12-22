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

	"github.com/jackc/pgx/v5"
)

const (
	CampaignMinBudgetMinor int64 = 100
	CampaignMaxBudgetMinor int64 = 1_000_000_000

	defaultCampaignListLimit = 20
	maxCampaignListLimit     = 100
	campaignOperationTimeout = 20 * time.Second
	campaignFinalizeTimeout  = 5 * time.Second
	campaignMaxErrorLen      = 1000
)

var (
	ErrCampaignInvalidUserID           = errors.New("invalid campaign user id")
	ErrCampaignInvalidID               = errors.New("invalid campaign id")
	ErrCampaignInvalidCreatorID        = errors.New("invalid campaign creator user id")
	ErrCampaignNotFound                = errors.New("campaign not found")
	ErrCampaignCreatorNotFound         = errors.New("campaign creator not found")
	ErrCampaignInvalidTitle            = errors.New("campaign title is invalid")
	ErrCampaignInvalidDescription      = errors.New("campaign description is invalid")
	ErrCampaignInvalidCurrency         = errors.New("campaign currency is not supported")
	ErrCampaignInvalidBudget           = errors.New("campaign budget is out of range")
	ErrCampaignInvalidAmount           = errors.New("campaign award amount is invalid")
	ErrCampaignInvalidIdempotency      = errors.New("campaign idempotency key is invalid")
	ErrCampaignAwardConflict           = errors.New("campaign award idempotency key was already used with different parameters")
	ErrCampaignAwardFailed             = errors.New("campaign award previously failed; use a new Idempotency-Key")
	ErrCampaignNotFundable             = errors.New("campaign is not fundable")
	ErrCampaignNotActive               = errors.New("campaign is not active")
	ErrCampaignNotClosable             = errors.New("campaign cannot be closed while awards are pending or state is not closable")
	ErrCampaignInsufficientFunds       = errors.New("insufficient available wallet balance")
	ErrCampaignAllocationExceeded      = errors.New("campaign award exceeds available campaign budget")
	ErrCampaignAwardNotReserved        = errors.New("campaign award is not reserved")
	ErrCampaignCreatorCurrencyMismatch = errors.New("campaign creator wallet currency does not match campaign currency")
)

type CampaignService struct {
	campaigns     *repo.CampaignRepository
	ledgerRepo    *repo.LedgerRepository
	ledgerService *LedgerService
	authRepo      *repo.AuthRepository
}

func NewCampaignService(
	campaigns *repo.CampaignRepository,
	ledgerRepo *repo.LedgerRepository,
	ledgerService *LedgerService,
	authRepo *repo.AuthRepository,
) *CampaignService {
	return &CampaignService{
		campaigns:     campaigns,
		ledgerRepo:    ledgerRepo,
		ledgerService: ledgerService,
		authRepo:      authRepo,
	}
}

func (s *CampaignService) CreateCampaign(
	ctx context.Context,
	ownerUserID string,
	title string,
	description string,
	rawCurrency string,
	budgetMinor int64,
) (*models.Campaign, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignOperationTimeout)
	defer cancel()

	parsedOwnerID, err := uuid.Parse(strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, ErrCampaignInvalidUserID
	}
	title = strings.TrimSpace(title)
	description = strings.TrimSpace(description)
	if title == "" || len(title) > 200 {
		return nil, ErrCampaignInvalidTitle
	}
	if len(description) > 4000 {
		return nil, ErrCampaignInvalidDescription
	}
	owner, err := s.authRepo.GetUserByID(ctx, parsedOwnerID.String())
	if err != nil {
		return nil, fmt.Errorf("load campaign owner: %w", err)
	}
	baseCurrency := models.BaseCurrencyForNationality(owner.Nationality)
	currency := strings.ToUpper(strings.TrimSpace(rawCurrency))
	if currency == "" {
		currency = baseCurrency
	}
	if !models.IsSupportedFiatCurrency(currency) || currency != baseCurrency {
		return nil, ErrCampaignInvalidCurrency
	}
	if budgetMinor < CampaignMinBudgetMinor || budgetMinor > CampaignMaxBudgetMinor {
		return nil, ErrCampaignInvalidBudget
	}

	created, err := s.campaigns.CreateCampaign(ctx, &models.Campaign{
		ID:          uuid.New(),
		OwnerUserID: parsedOwnerID,
		Title:       title,
		Description: description,
		Currency:    currency,
		BudgetMinor: budgetMinor,
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

func (s *CampaignService) GetCampaign(
	ctx context.Context,
	ownerUserID string,
	campaignID string,
) (*models.Campaign, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignOperationTimeout)
	defer cancel()

	parsedOwnerID, err := uuid.Parse(strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, ErrCampaignInvalidUserID
	}
	parsedCampaignID, err := uuid.Parse(strings.TrimSpace(campaignID))
	if err != nil {
		return nil, ErrCampaignInvalidID
	}
	return s.ownedCampaign(ctx, parsedOwnerID, parsedCampaignID)
}

func (s *CampaignService) ListCampaigns(
	ctx context.Context,
	ownerUserID string,
	limit int,
	offset int,
) (*models.CampaignListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignOperationTimeout)
	defer cancel()

	parsedOwnerID, err := uuid.Parse(strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, ErrCampaignInvalidUserID
	}
	limit, offset = normalizeCampaignPagination(limit, offset)

	campaigns, err := s.campaigns.ListCampaignsByOwner(ctx, parsedOwnerID, limit, offset)
	if err != nil {
		return nil, err
	}
	return &models.CampaignListResponse{
		Campaigns: campaigns,
		Limit:     limit,
		Offset:    offset,
	}, nil
}

// FundCampaign moves the full campaign budget from the owner's available
// wallet into the campaign's ledger escrow account. Repeating the call on an
// active campaign returns the funded campaign without posting again.
func (s *CampaignService) FundCampaign(
	ctx context.Context,
	ownerUserID string,
	campaignID string,
) (*models.Campaign, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignOperationTimeout)
	defer cancel()

	parsedOwnerID, err := uuid.Parse(strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, ErrCampaignInvalidUserID
	}
	parsedCampaignID, err := uuid.Parse(strings.TrimSpace(campaignID))
	if err != nil {
		return nil, ErrCampaignInvalidID
	}
	campaign, err := s.ownedCampaign(ctx, parsedOwnerID, parsedCampaignID)
	if err != nil {
		return nil, err
	}
	if campaign.Status == models.CampaignStatusActive &&
		campaign.FundedMinor == campaign.BudgetMinor {
		return campaign, nil
	}
	if campaign.Status != models.CampaignStatusDraft {
		return nil, ErrCampaignNotFundable
	}

	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, parsedOwnerID); err != nil {
		return nil, fmt.Errorf("ensure owner wallets: %w", err)
	}
	_, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(
		ctx,
		parsedOwnerID,
		campaign.Currency,
	)
	if err != nil {
		return nil, fmt.Errorf("get owner available wallet account: %w", err)
	}
	reserveAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.CampaignReserveAccountKey(campaign.ID, campaign.Currency),
		models.LedgerAccountTypeCampaignReserve,
		campaign.Currency,
		nil,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("ensure campaign reserve account: %w", err)
	}

	_, _, err = s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "campaign:fund:" + campaign.ID.String(),
		Description:    "Fund campaign " + campaign.Title,
		Currency:       campaign.Currency,
		Metadata: map[string]any{
			"campaign_id":   campaign.ID.String(),
			"owner_user_id": parsedOwnerID.String(),
		},
		Entries: []PostingEntry{
			{
				AccountID:   availableAccountID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: campaign.BudgetMinor,
			},
			{
				AccountID:   reserveAccount.ID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: campaign.BudgetMinor,
			},
		},
	})
	if err != nil {
		if errors.Is(err, ErrLedgerInsufficientFunds) {
			return nil, fmt.Errorf("%w: %v", ErrCampaignInsufficientFunds, err)
		}
		return nil, fmt.Errorf("post campaign funding: %w", err)
	}

	funded, err := s.campaigns.MarkCampaignFunded(ctx, campaign.ID)
	if err != nil {
		if errors.Is(err, repo.ErrCampaignStateConflict) {
			current, getErr := s.campaigns.GetCampaignByID(ctx, campaign.ID)
			if getErr == nil && current.Status == models.CampaignStatusActive {
				return current, nil
			}
		}
		return nil, err
	}
	slog.Info("campaign.funded",
		"campaign_id", funded.ID.String(),
		"owner_user_id", parsedOwnerID.String(),
		"amount_minor", funded.FundedMinor,
		"currency", funded.Currency,
	)
	return funded, nil
}

// CloseCampaign closes a draft campaign or refunds the unallocated escrow
// balance of an active campaign back to the owner's available wallet.
func (s *CampaignService) CloseCampaign(
	ctx context.Context,
	ownerUserID string,
	campaignID string,
) (*models.Campaign, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignOperationTimeout)
	defer cancel()

	parsedOwnerID, err := uuid.Parse(strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, ErrCampaignInvalidUserID
	}
	parsedCampaignID, err := uuid.Parse(strings.TrimSpace(campaignID))
	if err != nil {
		return nil, ErrCampaignInvalidID
	}
	campaign, err := s.ownedCampaign(ctx, parsedOwnerID, parsedCampaignID)
	if err != nil {
		return nil, err
	}

	switch campaign.Status {
	case models.CampaignStatusClosed:
		return campaign, nil
	case models.CampaignStatusDraft:
		closed, err := s.campaigns.MarkCampaignClosed(ctx, campaign.ID)
		if err != nil {
			if errors.Is(err, repo.ErrCampaignStateConflict) {
				current, getErr := s.campaigns.GetCampaignByID(ctx, campaign.ID)
				if getErr == nil && current.Status == models.CampaignStatusClosed {
					return current, nil
				}
			}
			return nil, err
		}
		return closed, nil
	case models.CampaignStatusActive:
		claimed, err := s.campaigns.ClaimCampaignRefund(ctx, campaign.ID)
		if err != nil {
			if errors.Is(err, repo.ErrCampaignStateConflict) {
				current, getErr := s.campaigns.GetCampaignByID(ctx, campaign.ID)
				if getErr == nil && current.Status == models.CampaignStatusClosed {
					return current, nil
				}
				if getErr == nil && current.Status == models.CampaignStatusRefundPending {
					return s.finishCampaignRefund(ctx, current)
				}
			}
			return nil, ErrCampaignNotClosable
		}
		return s.finishCampaignRefund(ctx, claimed)
	case models.CampaignStatusRefundPending:
		return s.finishCampaignRefund(ctx, campaign)
	default:
		return nil, ErrCampaignNotClosable
	}
}

func (s *CampaignService) finishCampaignRefund(
	ctx context.Context,
	campaign *models.Campaign,
) (*models.Campaign, error) {
	if campaign.RefundedMinor > 0 {
		if _, err := s.ledgerRepo.EnsureUserWallets(ctx, campaign.OwnerUserID); err != nil {
			return nil, fmt.Errorf("ensure owner wallets: %w", err)
		}
		_, availableAccountID, err := s.ledgerRepo.GetWalletAccountIDs(
			ctx,
			campaign.OwnerUserID,
			campaign.Currency,
		)
		if err != nil {
			return nil, fmt.Errorf("get owner available wallet account: %w", err)
		}
		reserveAccount, err := s.ledgerService.EnsureAccount(
			ctx,
			repo.CampaignReserveAccountKey(campaign.ID, campaign.Currency),
			models.LedgerAccountTypeCampaignReserve,
			campaign.Currency,
			nil,
			nil,
		)
		if err != nil {
			return nil, fmt.Errorf("ensure campaign reserve account: %w", err)
		}
		if _, _, err := s.ledgerService.Post(ctx, PostingRequest{
			IdempotencyKey: "campaign:refund:" + campaign.ID.String(),
			Description:    "Refund closed campaign " + campaign.Title,
			Currency:       campaign.Currency,
			Metadata: map[string]any{
				"source":        "campaign_refund",
				"campaign_id":   campaign.ID.String(),
				"owner_user_id": campaign.OwnerUserID.String(),
			},
			Entries: []PostingEntry{
				{
					AccountID:   reserveAccount.ID,
					Direction:   models.LedgerDirectionDebit,
					AmountMinor: campaign.RefundedMinor,
				},
				{
					AccountID:   availableAccountID,
					Direction:   models.LedgerDirectionCredit,
					AmountMinor: campaign.RefundedMinor,
				},
			},
		}); err != nil {
			return nil, fmt.Errorf("post campaign refund: %w", err)
		}
	}

	closed, err := s.campaigns.MarkCampaignClosed(ctx, campaign.ID)
	if err != nil {
		if errors.Is(err, repo.ErrCampaignStateConflict) {
			current, getErr := s.campaigns.GetCampaignByID(ctx, campaign.ID)
			if getErr == nil && current.Status == models.CampaignStatusClosed {
				return current, nil
			}
		}
		return nil, err
	}
	slog.Info("campaign.closed",
		"campaign_id", closed.ID.String(),
		"refunded_minor", closed.RefundedMinor,
	)
	return closed, nil
}

// AwardCampaign releases funds from an active campaign's escrow account to a
// creator's available wallet. Admin-only at the route layer. Optional
// idempotency keys replay released awards.
func (s *CampaignService) AwardCampaign(
	ctx context.Context,
	adminUserID string,
	campaignID string,
	creatorUserID string,
	amountMinor int64,
	idempotencyKey string,
) (*models.CampaignAward, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignOperationTimeout)
	defer cancel()

	parsedAdminID, err := uuid.Parse(strings.TrimSpace(adminUserID))
	if err != nil {
		return nil, false, ErrCampaignInvalidUserID
	}
	parsedCampaignID, err := uuid.Parse(strings.TrimSpace(campaignID))
	if err != nil {
		return nil, false, ErrCampaignInvalidID
	}
	parsedCreatorID, err := uuid.Parse(strings.TrimSpace(creatorUserID))
	if err != nil {
		return nil, false, ErrCampaignInvalidCreatorID
	}
	if amountMinor <= 0 {
		return nil, false, ErrCampaignInvalidAmount
	}
	key := strings.TrimSpace(idempotencyKey)
	if err := validatePaymentIntentIdempotencyKey(key); err != nil {
		return nil, false, ErrCampaignInvalidIdempotency
	}

	campaign, err := s.campaigns.GetCampaignByID(ctx, parsedCampaignID)
	if err != nil {
		if errors.Is(err, repo.ErrCampaignNotFound) {
			return nil, false, ErrCampaignNotFound
		}
		return nil, false, err
	}
	if campaign.Status != models.CampaignStatusActive {
		return nil, false, ErrCampaignNotActive
	}

	creator, err := s.authRepo.GetUserByID(ctx, parsedCreatorID.String())
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, false, ErrCampaignCreatorNotFound
		}
		return nil, false, fmt.Errorf("load campaign creator: %w", err)
	}
	if models.BaseCurrencyForNationality(creator.Nationality) != campaign.Currency {
		return nil, false, ErrCampaignCreatorCurrencyMismatch
	}

	var (
		award   *models.CampaignAward
		created bool
	)
	if key != "" {
		existing, err := s.campaigns.GetCampaignAwardByCampaignAndKey(
			ctx,
			parsedCampaignID,
			key,
		)
		if err == nil {
			award, created, err = s.replayOrResumeCampaignAward(
				existing,
				parsedCreatorID,
				amountMinor,
			)
			if err != nil || award.Status == models.CampaignAwardStatusReleased {
				return award, created, err
			}
		} else if !errors.Is(err, repo.ErrCampaignAwardNotFound) {
			return nil, false, err
		}
	}

	if award == nil {
		var keyPtr *string
		if key != "" {
			keyPtr = &key
		}
		reserved, err := s.campaigns.ReserveCampaignAward(ctx, &models.CampaignAward{
			ID:             uuid.New(),
			CampaignID:     parsedCampaignID,
			CreatorUserID:  parsedCreatorID,
			Currency:       campaign.Currency,
			AmountMinor:    amountMinor,
			IdempotencyKey: keyPtr,
		})
		if err != nil {
			switch {
			case errors.Is(err, repo.ErrCampaignAwardDuplicateKey):
				existing, getErr := s.campaigns.GetCampaignAwardByCampaignAndKey(
					ctx,
					parsedCampaignID,
					key,
				)
				if getErr != nil {
					return nil, false, getErr
				}
				award, created, err = s.replayOrResumeCampaignAward(
					existing,
					parsedCreatorID,
					amountMinor,
				)
				if err != nil || award.Status == models.CampaignAwardStatusReleased {
					return award, created, err
				}
			case errors.Is(err, repo.ErrCampaignAllocationExceeded):
				return nil, false, ErrCampaignAllocationExceeded
			default:
				return nil, false, err
			}
		} else {
			award = reserved
			created = true
		}
	}

	if _, err := s.ledgerRepo.EnsureUserWallets(ctx, parsedCreatorID); err != nil {
		s.failCampaignAward(ctx, award, campaign.ID, "ensure creator wallets: "+truncateCampaignError(err.Error()))
		return nil, false, fmt.Errorf("ensure creator wallets: %w", err)
	}
	_, creatorAvailableID, err := s.ledgerRepo.GetWalletAccountIDs(
		ctx,
		parsedCreatorID,
		award.Currency,
	)
	if err != nil {
		s.failCampaignAward(ctx, award, campaign.ID, "get creator wallet: "+truncateCampaignError(err.Error()))
		return nil, false, fmt.Errorf("get creator available wallet account: %w", err)
	}
	reserveAccount, err := s.ledgerService.EnsureAccount(
		ctx,
		repo.CampaignReserveAccountKey(campaign.ID, award.Currency),
		models.LedgerAccountTypeCampaignReserve,
		award.Currency,
		nil,
		nil,
	)
	if err != nil {
		s.failCampaignAward(ctx, award, campaign.ID, "ensure campaign reserve: "+truncateCampaignError(err.Error()))
		return nil, false, fmt.Errorf("ensure campaign reserve account: %w", err)
	}

	transaction, _, err := s.ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "campaign:award:" + award.ID.String(),
		Description:    "Campaign award",
		Currency:       award.Currency,
		Metadata: map[string]any{
			"source":          "campaign_award",
			"campaign_id":     campaign.ID.String(),
			"award_id":        award.ID.String(),
			"creator_user_id": parsedCreatorID.String(),
			"admin_user_id":   parsedAdminID.String(),
		},
		Entries: []PostingEntry{
			{
				AccountID:   reserveAccount.ID,
				Direction:   models.LedgerDirectionDebit,
				AmountMinor: award.AmountMinor,
			},
			{
				AccountID:   creatorAvailableID,
				Direction:   models.LedgerDirectionCredit,
				AmountMinor: award.AmountMinor,
			},
		},
	})
	if err != nil {
		s.failCampaignAward(ctx, award, campaign.ID, "post award ledger: "+truncateCampaignError(err.Error()))
		return nil, false, fmt.Errorf("post campaign award: %w", err)
	}

	released, err := s.campaigns.MarkCampaignAwardReleased(ctx, award.ID, transaction.ID)
	if err != nil {
		return nil, false, fmt.Errorf("mark campaign award released: %w", err)
	}
	slog.Info("campaign.award_released",
		"campaign_id", campaign.ID.String(),
		"award_id", released.ID.String(),
		"creator_user_id", parsedCreatorID.String(),
		"amount_minor", released.AmountMinor,
	)
	return released, created, nil
}

func (s *CampaignService) replayOrResumeCampaignAward(
	existing *models.CampaignAward,
	creatorUserID uuid.UUID,
	amountMinor int64,
) (*models.CampaignAward, bool, error) {
	if existing.CreatorUserID != creatorUserID || existing.AmountMinor != amountMinor {
		return nil, false, ErrCampaignAwardConflict
	}
	switch existing.Status {
	case models.CampaignAwardStatusReleased:
		return existing, false, nil
	case models.CampaignAwardStatusFailed:
		return nil, false, ErrCampaignAwardFailed
	default:
		return existing, false, nil
	}
}

func (s *CampaignService) failCampaignAward(
	ctx context.Context,
	award *models.CampaignAward,
	campaignID uuid.UUID,
	reason string,
) {
	failCtx, cancel := context.WithTimeout(context.Background(), campaignFinalizeTimeout)
	defer cancel()
	reason = truncateCampaignError(reason)
	if _, err := s.campaigns.MarkCampaignAwardFailed(failCtx, award.ID, reason); err != nil {
		slog.Error("campaign.award_mark_failed_error", "award_id", award.ID.String(), "error", err)
	}
	if _, err := s.campaigns.ReleaseCampaignAllocated(failCtx, campaignID, award.AmountMinor); err != nil {
		slog.Error("campaign.award_release_allocation_error", "campaign_id", campaignID.String(), "error", err)
	}
}

func (s *CampaignService) ListCampaignAwards(
	ctx context.Context,
	ownerUserID string,
	campaignID string,
	limit int,
	offset int,
) (*models.CampaignAwardListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, campaignOperationTimeout)
	defer cancel()

	parsedOwnerID, err := uuid.Parse(strings.TrimSpace(ownerUserID))
	if err != nil {
		return nil, ErrCampaignInvalidUserID
	}
	parsedCampaignID, err := uuid.Parse(strings.TrimSpace(campaignID))
	if err != nil {
		return nil, ErrCampaignInvalidID
	}
	if _, err := s.ownedCampaign(ctx, parsedOwnerID, parsedCampaignID); err != nil {
		return nil, err
	}
	limit, offset = normalizeCampaignPagination(limit, offset)
	awards, err := s.campaigns.ListCampaignAwardsByCampaign(
		ctx,
		parsedCampaignID,
		limit,
		offset,
	)
	if err != nil {
		return nil, err
	}
	return &models.CampaignAwardListResponse{
		Awards: awards,
		Limit:  limit,
		Offset: offset,
	}, nil
}

func (s *CampaignService) ownedCampaign(
	ctx context.Context,
	ownerUserID uuid.UUID,
	campaignID uuid.UUID,
) (*models.Campaign, error) {
	campaign, err := s.campaigns.GetCampaignByID(ctx, campaignID)
	if err != nil {
		if errors.Is(err, repo.ErrCampaignNotFound) {
			return nil, ErrCampaignNotFound
		}
		return nil, err
	}
	if campaign.OwnerUserID != ownerUserID {
		return nil, ErrCampaignNotFound
	}
	return campaign, nil
}

func normalizeCampaignPagination(limit int, offset int) (int, int) {
	if limit <= 0 {
		limit = defaultCampaignListLimit
	}
	if limit > maxCampaignListLimit {
		limit = maxCampaignListLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func truncateCampaignError(text string) string {
	text = strings.ToValidUTF8(text, "")
	if len(text) > campaignMaxErrorLen {
		text = text[:campaignMaxErrorLen]
	}
	return text
}
