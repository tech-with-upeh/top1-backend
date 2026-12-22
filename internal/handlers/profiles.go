package handlers

import (
	"log/slog"
	"net/http"

	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

type ProfileHandler struct {
	profileService *services.ProfileService
}

func NewProfileHandler(profileService *services.ProfileService) *ProfileHandler {
	return &ProfileHandler{profileService: profileService}
}

// List godoc
//
// @Summary      List profiles
// @Description  Returns every creator and business profile owned by the authenticated user, newest first, with verification tier and tier-2 state for businesses.
// @Tags         Profiles
// @Produce      json
// @Security     BearerAuth
// @Success      200 {object} models.ProfileListResponse "Profiles"
// @Failure      401 {object} map[string]string "Unauthorized"
// @Failure      500 {object} map[string]string "Internal server error"
// @Router       /profile [get]
func (h *ProfileHandler) List(c *gin.Context) {
	userID, ok := currentUserID(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
		return
	}

	profiles, err := h.profileService.List(c.Request.Context(), userID)
	if err != nil {
		slog.Error("profiles.list_failed", "user_id", userID, "error", err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": "Something went wrong",
		})
		return
	}

	c.JSON(http.StatusOK, profiles)
}
