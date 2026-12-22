package services

import (
	"context"
	"errors"
	"sort"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
)

type ProfileService struct {
	businesses    *repo.BusinessRepository
	creators      *repo.CreatorRepository
	verifications *repo.VerificationRepository
}

func NewProfileService(
	businesses *repo.BusinessRepository,
	creators *repo.CreatorRepository,
	verifications *repo.VerificationRepository,
) *ProfileService {
	return &ProfileService{
		businesses:    businesses,
		creators:      creators,
		verifications: verifications,
	}
}

// List returns every profile the authenticated user owns or is an active
// member of, newest first, with the tier-2 state attached to business
// profiles.
func (s *ProfileService) List(
	ctx context.Context,
	userID string,
) (*models.ProfileListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	businesses, err := s.businesses.ListByUserID(ctx, userID)
	if err != nil {
		return nil, err
	}

	latest := make(map[uuid.UUID]models.RepresentativeVerificationSession, len(businesses))
	latestBusiness := make(map[uuid.UUID]models.BusinessVerificationSession, len(businesses))
	for _, business := range businesses {
		session, sessionErr := s.verifications.GetLatestByProfileID(ctx, business.ID)
		if sessionErr == nil {
			latest[business.ID] = *session
		} else if !errors.Is(sessionErr, repo.ErrRepresentativeVerificationNotFound) {
			return nil, sessionErr
		}

		businessSession, businessErr := s.verifications.GetLatestBusinessByProfileID(ctx, business.ID)
		if businessErr == nil {
			latestBusiness[business.ID] = *businessSession
		} else if !errors.Is(businessErr, repo.ErrBusinessVerificationNotFound) {
			return nil, businessErr
		}
	}

	profiles := make([]models.ProfileSummary, 0, len(businesses)+1)

	creator, err := s.creators.GetByUserID(ctx, userID)
	if err != nil {
		if !errors.Is(err, repo.ErrCreatorProfileNotFound) {
			return nil, err
		}
	} else {
		profiles = append(profiles, models.ProfileSummary{
			ID:                    creator.ID,
			ProfileType:           creator.ProfileType,
			DisplayName:           creator.DisplayName,
			Country:               creator.Country,
			City:                  creator.City,
			Status:                creator.Status,
			OnboardingCompletedAt: creator.OnboardingCompletedAt,
			CreatedAt:             creator.CreatedAt,
			UpdatedAt:             creator.UpdatedAt,
		})
	}

	for _, business := range businesses {
		summary := &models.BusinessProfileSummary{
			VerificationTier:           business.VerificationTier,
			TierUpdatedAt:              business.TierUpdatedAt,
			RepresentativeVerifiedAt:   business.RepresentativeVerifiedAt,
			RepresentativeKYCExpiresAt: business.RepresentativeKYCExpiresAt,
			RepresentativeVerifiedBy:   business.RepresentativeVerifiedBy,
			RepresentativeRole:         business.RepresentativeRole,
			MemberRole:                 business.MemberRole,
			BusinessVerifiedAt:         business.BusinessVerifiedAt,
			BusinessVerifiedBy:         business.BusinessVerifiedBy,
			BusinessVerifiedRole:       business.BusinessVerifiedRole,
			BusinessLegalName:          business.BusinessLegalName,
			BusinessRegistrationNumber: business.BusinessRegistrationNumber,
			BusinessRegistryCountry:    business.BusinessRegistryCountry,
			BusinessRegistryStatus:     business.BusinessRegistryStatus,
			NextStep:                   nextStep(business.VerificationTier, business.MemberRole, latest[business.ID], latestBusiness[business.ID]),
		}

		if session, ok := latest[business.ID]; ok {
			mapped := *mapAPI(&session)
			summary.RepresentativeVerification = &mapped
		}

		if businessSession, ok := latestBusiness[business.ID]; ok {
			mapped := *mapBusinessAPI(&businessSession)
			summary.BusinessVerification = &mapped
		}

		profiles = append(profiles, models.ProfileSummary{
			ID:                    business.ID,
			ProfileType:           business.ProfileType,
			DisplayName:           business.DisplayName,
			Country:               business.Country,
			City:                  business.City,
			Status:                business.Status,
			OnboardingCompletedAt: business.OnboardingCompletedAt,
			Business:              summary,
			CreatedAt:             business.CreatedAt,
			UpdatedAt:             business.UpdatedAt,
		})
	}

	sort.Slice(profiles, func(i, j int) bool {
		return profiles[i].CreatedAt.After(profiles[j].CreatedAt)
	})

	return &models.ProfileListResponse{Profiles: profiles}, nil
}

func nextStep(
	tier int,
	memberRole string,
	session models.RepresentativeVerificationSession,
	businessSession models.BusinessVerificationSession,
) models.BusinessNextStep {
	if tier >= models.BusinessTierLegallyVerified {
		return models.BusinessNextStep{
			Tier:    models.BusinessTierLegallyVerified,
			Action:  "none",
			Allowed: false,
			Reason:  "Your business is fully verified.",
		}
	}

	if tier >= models.BusinessTierRepresentativeVerified {
		if !models.CanVerifyBusiness(memberRole) {
			return models.BusinessNextStep{
				Tier:    models.BusinessTierLegallyVerified,
				Action:  "business_verification",
				Allowed: false,
				Reason:  "Your role on this business cannot start business verification.",
			}
		}

		switch businessSession.Status {
		case models.BusinessVerificationCreated,
			models.BusinessVerificationInProgress,
			models.BusinessVerificationAwaitingUser,
			models.BusinessVerificationInReview,
			models.BusinessVerificationResubmitted:
			return models.BusinessNextStep{
				Tier:    models.BusinessTierLegallyVerified,
				Action:  "resume_business_verification",
				Allowed: true,
			}
		default:
			return models.BusinessNextStep{
				Tier:    models.BusinessTierLegallyVerified,
				Action:  "business_verification",
				Allowed: true,
			}
		}
	}

	switch session.Status {
	case "":
		return models.BusinessNextStep{
			Tier:    models.BusinessTierRepresentativeVerified,
			Action:  "start_representative_verification",
			Allowed: true,
		}
	case models.RepresentativeVerificationCreated,
		models.RepresentativeVerificationInProgress,
		models.RepresentativeVerificationAwaitingUser,
		models.RepresentativeVerificationInReview,
		models.RepresentativeVerificationResubmitted:
		return models.BusinessNextStep{
			Tier:    models.BusinessTierRepresentativeVerified,
			Action:  "resume_representative_verification",
			Allowed: true,
		}
	default:
		return models.BusinessNextStep{
			Tier:    models.BusinessTierRepresentativeVerified,
			Action:  "start_representative_verification",
			Allowed: true,
		}
	}
}
