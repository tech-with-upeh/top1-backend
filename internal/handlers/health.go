package handlers

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type HealthHandler struct {
	pool  *pgxpool.Pool
	redis *redis.Client
}

func NewHealthHandler(pool *pgxpool.Pool, redisClient *redis.Client) *HealthHandler {
	return &HealthHandler{pool: pool, redis: redisClient}
}

// Live godoc
//
// @Summary     Liveness check
// @Description Returns 200 while the process is running.
// @Tags        Health
// @Produce     json
// @Success     200 {object} map[string]string "Process is alive"
// @Router      /livez [get]
func (h *HealthHandler) Live(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Ready godoc
//
// @Summary     Readiness check
// @Description Checks PostgreSQL and Redis connectivity.
// @Tags        Health
// @Produce     json
// @Success     200 {object} map[string]interface{} "Dependencies are healthy"
// @Failure     503 {object} map[string]interface{} "One or more dependencies are unavailable"
// @Router      /readyz [get]
func (h *HealthHandler) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	checks := gin.H{
		"postgres": "ok",
		"redis":    "ok",
	}

	healthy := true

	if err := h.pool.Ping(ctx); err != nil {
		slog.Error("readiness: postgres unavailable", "error", err)
		checks["postgres"] = "unavailable"
		healthy = false
	}

	if err := h.redis.Ping(ctx).Err(); err != nil {
		slog.Error("readiness: redis unavailable", "error", err)
		checks["redis"] = "unavailable"
		healthy = false
	}

	status := http.StatusOK
	overall := "ready"

	if !healthy {
		status = http.StatusServiceUnavailable
		overall = "not_ready"
	}

	c.JSON(status, gin.H{
		"status": overall,
		"checks": checks,
	})
}

// HealthCheck godoc
//
// @Summary     Health check
// @Description Backwards-compatible API health endpoint.
// @Tags        Health
// @Produce     json
// @Success     200 {object} map[string]interface{} "API is healthy"
// @Router      / [get]
func (h *HealthHandler) HealthCheck(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"msg":    "Top 1",
		"status": "success",
	})
}
