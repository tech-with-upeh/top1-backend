package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"uuid"

	"top1/internal/models"
	"top1/internal/services"
	"top1/internal/utils"

	"github.com/gin-gonic/gin"
)

type BusinessHandler struct {
	businessService *services.BusinessService
}

func NewBusinessHandler(businessService *services.BusinessService) *BusinessHandler {
	return &BusinessHandler{businessService: businessService}
}

type BusinessTargetAudienceRequest struct {
	PrimaryCountry string   `json:"primary_country" binding:"required,len=2"`
	OtherCountries []string `json:"other_countries" binding:"omitempty,max=20,dive,len=2"`
	AgeRanges      []string `json:"age_ranges" binding:"required,min=1,max=6"`
	Languages      []string `json:"languages" binding:"omitempty,max=10"`
}

type BusinessListResponse struct {
	Businesses []models.BusinessProfile `json:"businesses"`
}

type BusinessOnboardingRequest struct {
	DisplayName string  `json:"display_name" binding:"required,min=1,max=60"`
	Country     string  `json:"country" binding:"required,len=2"`
	City        *string `json:"city" binding:"omitempty,max=80"`
	Timezone    string  `json:"timezone" binding:"required,min=1,max=64"`
	Description *string `json:"description" binding:"omitempty,max=500"`

	Industry     string  `json:"industry" binding:"required,min=1,max=40"`
	BusinessType string  `json:"business_type" binding:"omitempty,min=1,max=20"`
	Website      *string `json:"website" binding:"omitempty,max=200"`
	CompanySize  string  `json:"company_size" binding:"required,min=1,max=20"`
	ContactRole  *string `json:"contact_role" binding:"omitempty,max=80"`

	Goals          []string                       `json:"goals" binding:"required,min=1,max=6"`
	TargetAudience *BusinessTargetAudienceRequest `json:"target_audience" binding:"required"`

	PreferredPlatforms      []string `json:"preferred_platforms" binding:"omitempty,max=10"`
	PreferredNiches         []string `json:"preferred_niches" binding:"omitempty,max=10"`
	PreferredContentFormats []string `json:"preferred_content_formats" binding:"omitempty,max=10"`
}

// Onboard godoc
//
// @Summary      Create a business profile
// @Description  Creates a business profile owned by the authenticated user. A user can own multiple businesses. The profile is active immediately at verification tier 1 and an acknowledgement email is queued.
// @Tags         Businesses
// @Accept       json
// @Produce      json
// @Security     BearerAuth
// @Param        request body BusinessOnboardingRequest true "Business onboarding payload"
// @Success      201 {object} models.BusinessProfile "Business profile created"
// @Failure      400 {object} map[string]string "Invalid request"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      429 {object} map[string]string "Rate limit exceeded"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /businesses/onboarding [post]
func (h *BusinessHandler) Onboard(c *gin.Context) {
	var req BusinessOnboardingRequest

	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid business onboarding details",
		})
		return
	}

	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Unauthorized",
		})
		return
	}

	profile, err := h.businessService.Onboard(
		c.Request.Context(),
		userID,
		mapBusinessOnboarding(req),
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

		slog.Error("Failed to create business profile", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Something went wrong",
		})
		return
	}

	c.JSON(http.StatusCreated, profile)
}

// List godoc
//
// @Summary      List business profiles
// @Description  Returns every business profile owned by the authenticated user, newest first.
// @Tags         Businesses
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} BusinessListResponse "Business profiles"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /businesses [get]
func (h *BusinessHandler) List(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Unauthorized",
		})
		return
	}

	profiles, err := h.businessService.List(c.Request.Context(), userID)
	if err != nil {
		slog.Error("Failed to list business profiles", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Something went wrong",
		})
		return
	}

	c.JSON(http.StatusOK, BusinessListResponse{
		Businesses: profiles,
	})
}

// Get godoc
//
// @Summary      Get a business profile
// @Description  Returns one business profile owned by the authenticated user.
// @Tags         Businesses
// @Produce      json
// @Security     BearerAuth
// @Param        id path string true "Business profile ID"
// @Success      200 {object} models.BusinessProfile "Business profile"
// @Failure      400 {object} map[string]string "Invalid business profile ID"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      404 {object} map[string]string "Business profile not found"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /businesses/{id} [get]
func (h *BusinessHandler) Get(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{
			"error": "Unauthorized",
		})
		return
	}

	businessID := c.Param("id")
	if _, err := uuid.Parse(businessID); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "Invalid business profile ID",
		})
		return
	}

	profile, err := h.businessService.Get(
		c.Request.Context(),
		userID,
		businessID,
	)
	if err != nil {
		if errors.Is(err, services.ErrBusinessProfileNotFound) {
			c.JSON(http.StatusNotFound, gin.H{
				"error": "Business profile not found",
			})
			return
		}

		slog.Error("Failed to get business profile", "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Something went wrong",
		})
		return
	}

	c.JSON(http.StatusOK, profile)
}

func currentUserID(c *gin.Context) (string, bool) {
	userID, exists := c.Get("userID")
	if !exists {
		return "", false
	}

	userIDString, ok := userID.(string)
	if !ok || userIDString == "" {
		return "", false
	}

	return userIDString, true
}

func mapBusinessOnboarding(
	request BusinessOnboardingRequest,
) models.BusinessOnboarding {
	var audience *models.BusinessTargetAudience

	if request.TargetAudience != nil {
		audience = &models.BusinessTargetAudience{
			PrimaryCountry: request.TargetAudience.PrimaryCountry,
			OtherCountries: request.TargetAudience.OtherCountries,
			AgeRanges:      request.TargetAudience.AgeRanges,
			Languages:      request.TargetAudience.Languages,
		}
	}

	return models.BusinessOnboarding{
		DisplayName:             request.DisplayName,
		Country:                 request.Country,
		City:                    request.City,
		Timezone:                request.Timezone,
		Description:             request.Description,
		Industry:                request.Industry,
		BusinessType:            request.BusinessType,
		Website:                 request.Website,
		CompanySize:             request.CompanySize,
		ContactRole:             request.ContactRole,
		Goals:                   request.Goals,
		TargetAudience:          audience,
		PreferredPlatforms:      request.PreferredPlatforms,
		PreferredNiches:         request.PreferredNiches,
		PreferredContentFormats: request.PreferredContentFormats,
	}
}
