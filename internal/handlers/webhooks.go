package handlers

import (
	"errors"
	"io"
	"log/slog"
	"net/http"

	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

const diditWebhookMaxBytes = 2 << 20

type DiditWebhookHandler struct {
	verificationService *services.VerificationService
}

func NewDiditWebhookHandler(
	verificationService *services.VerificationService,
) *DiditWebhookHandler {
	return &DiditWebhookHandler{verificationService: verificationService}
}

// Handle receives Didit session webhooks. The request is authenticated with
// X-Signature-V2 (HMAC-SHA256 over the canonical body), so this route is
// public and must not be wrapped in the JWT middleware.
func (h *DiditWebhookHandler) Handle(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, diditWebhookMaxBytes))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid webhook body"})
		return
	}

	outcome, err := h.verificationService.HandleDiditWebhook(
		c.Request.Context(),
		body,
		c.GetHeader("X-Signature-V2"),
	)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrWebhookNotConfigured),
			errors.Is(err, services.ErrVerificationUnavailable):
			// 503 so Didit retries once the secret is configured.
			slog.Error("didit_webhook.not_configured")
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "Webhook is not configured",
			})
		case errors.Is(err, services.ErrInvalidWebhookSignature):
			slog.Warn("didit_webhook.invalid_signature",
				"remote_addr", c.ClientIP(),
			)
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid signature",
			})
		case errors.Is(err, services.ErrStaleWebhook):
			slog.Warn("didit_webhook.stale")
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Stale webhook",
			})
		case errors.Is(err, services.ErrInvalidWebhookPayload):
			slog.Warn("didit_webhook.invalid_payload")
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid webhook payload",
			})
		default:
			slog.Error("didit_webhook.failed", "error", err)
			// 5xx makes Didit retry the delivery.
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Webhook processing failed",
			})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok", "outcome": outcome})
}
