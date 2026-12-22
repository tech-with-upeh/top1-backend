package handlers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"top1/internal/services"

	"github.com/gin-gonic/gin"
)

const flutterwaveWebhookMaxBytes = 2 << 20

// FlutterwaveWebhookHandler receives and authenticates Flutterwave webhooks.
type FlutterwaveWebhookHandler struct {
	service FlutterwaveWebhookService
}

type FlutterwaveWebhookService interface {
	HandleWebhook(
		ctx context.Context,
		raw []byte,
		hashHeader string,
	) (string, error)
}

func NewFlutterwaveWebhookHandler(
	service FlutterwaveWebhookService,
) *FlutterwaveWebhookHandler {
	return &FlutterwaveWebhookHandler{service: service}
}

// Handle receives Flutterwave webhook deliveries. Authentication is the
// shared verif-hash header, not a bearer token, so this route is public.
//
// @Summary      Receive a Flutterwave webhook
// @Description  Authenticates the verif-hash header, archives the delivery and queues idempotent processing. Payment credits happen asynchronously after Flutterwave transaction verification.
// @Tags         Webhooks
// @Accept       json
// @Produce      json
// @Param        verif-hash header string true "Shared webhook secret configured in the Flutterwave dashboard"
// @Success      200 {object} map[string]string "Webhook accepted"
// @Failure      400 {object} map[string]string "Invalid webhook payload"
// @Failure      401 {object} map[string]string "Invalid webhook hash"
// @Failure      413 {object} map[string]string "Webhook payload too large"
// @Failure      500 {object} map[string]string "Webhook processing failed"
// @Failure      503 {object} map[string]string "Webhook is not configured"
// @Router       /webhooks/flutterwave [post]
func (h *FlutterwaveWebhookHandler) Handle(c *gin.Context) {
	body, err := io.ReadAll(
		io.LimitReader(c.Request.Body, flutterwaveWebhookMaxBytes+1),
	)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid webhook body"})
		return
	}
	if len(body) > flutterwaveWebhookMaxBytes {
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Webhook payload too large"})
		return
	}

	_, err = h.service.HandleWebhook(
		c.Request.Context(),
		body,
		c.GetHeader("verif-hash"),
	)
	if err != nil {
		switch {
		case errors.Is(err, services.ErrWebhookNotConfigured):
			slog.Error("flutterwave_webhook.not_configured")
			c.JSON(http.StatusServiceUnavailable, gin.H{
				"error": "Webhook is not configured",
			})
		case errors.Is(err, services.ErrInvalidWebhookSignature):
			slog.Warn("flutterwave_webhook.invalid_signature",
				"remote_addr", c.ClientIP(),
			)
			c.JSON(http.StatusUnauthorized, gin.H{
				"error": "Invalid webhook hash",
			})
		case errors.Is(err, services.ErrInvalidWebhookPayload):
			slog.Warn("flutterwave_webhook.invalid_payload")
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid webhook payload",
			})
		default:
			slog.Error("flutterwave_webhook.failed", "error", err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error": "Webhook processing failed",
			})
		}
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
