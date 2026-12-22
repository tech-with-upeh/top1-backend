package handlers

import (
	"errors"
	"log/slog"
	"net/http"

	"top1/internal/models"
	"top1/internal/services"
	"top1/internal/utils"

	"github.com/gin-gonic/gin"
)

type CreatorHandler struct {
	creatorService *services.CreatorService
}

func NewCreatorHandler(creatorService *services.CreatorService) *CreatorHandler {
	return &CreatorHandler{creatorService: creatorService}
}

type CreatorSocialAccountRequest struct {
	Platform       string   `json:"platform" binding:"required,min=1,max=30"`
	Handle         string   `json:"handle" binding:"required,min=1,max=100"`
	ProfileURL     string   `json:"profile_url" binding:"required,url"`
	BestPosts      []string `json:"best_posts" binding:"required,min=3,max=10,dive,url"`
	Niches         []string `json:"niches" binding:"omitempty,max=10"`
	ContentFormats []string `json:"content_formats" binding:"omitempty,max=10"`
}

type CreatorAudienceRequest struct {
	PrimaryCountry string   `json:"primary_country" binding:"required,len=2"`
	OtherCountries []string `json:"other_countries" binding:"omitempty,max=20,dive,len=2"`
	AgeRanges      []string `json:"age_ranges" binding:"required,min=1,max=6"`
}

type CreatorOnboardingRequest struct {
	DisplayName      string                        `json:"display_name" binding:"required,min=1,max=60"`
	Country          string                        `json:"country" binding:"required,len=2"`
	Timezone         string                        `json:"timezone" binding:"required,min=1,max=64"`
	ContentLanguages []string                      `json:"content_languages" binding:"omitempty,max=10"`
	Niches           []string                      `json:"niches" binding:"required,min=1,max=10"`
	ContentFormats   []string                      `json:"content_formats" binding:"required,min=1,max=10"`
	SocialAccounts   []CreatorSocialAccountRequest `json:"social_accounts" binding:"required,min=1,max=10,dive"`
	Audience         *CreatorAudienceRequest       `json:"audience"`
}

// Onboard godoc
//
// @Summary      Create creator onboarding profile
// @Description  Creates the authenticated user's creator profile with social accounts and audience data. The profile is placed in pending review and a confirmation email is queued.
// @Tags         Creators
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body CreatorOnboardingRequest true "Creator onboarding payload"
// @Success      201 {object} models.CreatorProfile "Creator profile created"
// @Failure      400 {object} map[string]string "Invalid request"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      409 {object} map[string]string "Creator profile already exists"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /creators/onboarding [post]
func (h *CreatorHandler) Onboard(c *gin.Context) {
	var req CreatorOnboardingRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid creator onboarding details",
		})
		return
	}

	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Unauthorized",
		})
		return
	}

	userIDString, ok := userID.(string)
	if !ok || userIDString == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Unauthorized",
		})
		return
	}

	input := models.CreatorOnboarding{
		DisplayName:      req.DisplayName,
		Country:          req.Country,
		Timezone:         req.Timezone,
		ContentLanguages: req.ContentLanguages,
		Niches:           req.Niches,
		ContentFormats:   req.ContentFormats,
		SocialAccounts:   mapSocialAccounts(req.SocialAccounts),
		Audience:         mapAudience(req.Audience),
	}

	profile, err := h.creatorService.Onboard(
		c.Request.Context(),
		userIDString,
		input,
	)
	if err != nil {
		var validationErr *utils.ValidationError
		if errors.As(err, &validationErr) {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": validationErr.Error(),
				"field": validationErr.Field,
			})
			return
		}

		if errors.Is(err, services.ErrCreatorProfileExists) {
			c.JSON(http.StatusConflict, gin.H{
				"error": "A creator profile already exists for this account",
			})
			return
		}

		slog.Error("Failed to create creator profile", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Something went wrong",
		})
		return
	}

	c.JSON(http.StatusCreated, profile)
}

// GetMe godoc
//
// @Summary      Get creator profile
// @Description  Returns the authenticated user's creator profile, social accounts, availability defaults and preferences.
// @Tags         Creators
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} models.CreatorProfile "Creator profile"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Creator profile not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /creators/me [get]
func (h *CreatorHandler) GetMe(c *gin.Context) {
	userID, exists := c.Get("userID")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Unauthorized",
		})
		return
	}

	userIDString, ok := userID.(string)
	if !ok || userIDString == "" {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Unauthorized",
		})
		return
	}

	profile, err := h.creatorService.GetMe(
		c.Request.Context(),
		userIDString,
	)
	if err != nil {
		if errors.Is(err, services.ErrCreatorProfileNotFound) {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Creator profile not found",
			})
			return
		}

		slog.Error("Failed to get creator profile", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Something went wrong",
		})
		return
	}

	c.JSON(http.StatusOK, profile)
}

func mapSocialAccounts(
	requests []CreatorSocialAccountRequest,
) []models.CreatorSocialAccountInput {
	accounts := make([]models.CreatorSocialAccountInput, 0, len(requests))

	for _, request := range requests {
		accounts = append(accounts, models.CreatorSocialAccountInput{
			Platform:       request.Platform,
			Handle:         request.Handle,
			ProfileURL:     request.ProfileURL,
			BestPosts:      request.BestPosts,
			Niches:         request.Niches,
			ContentFormats: request.ContentFormats,
		})
	}

	return accounts
}

func mapAudience(
	request *CreatorAudienceRequest,
) *models.CreatorAudience {
	if request == nil {
		return nil
	}

	return &models.CreatorAudience{
		PrimaryCountry: request.PrimaryCountry,
		OtherCountries: request.OtherCountries,
		AgeRanges:      request.AgeRanges,
	}
}
