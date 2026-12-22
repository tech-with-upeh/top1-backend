# ---------------------------------------------------------------------------
# Base: toolchain + module cache. Shared by the dev and production stages.
# ---------------------------------------------------------------------------
FROM golang:1.27-alpine AS base

WORKDIR /app

# The Go image already ships CA certificates and busybox wget. Avoid apk here so
# the build does not depend on Alpine CDN access.

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# ---------------------------------------------------------------------------
# Dev: Go toolchain + Air for hot reload. Source is bind-mounted by compose.
# ---------------------------------------------------------------------------
FROM base AS dev

RUN go install github.com/air-verse/air@latest
ENV PATH="/go/bin:${PATH}"

EXPOSE 8000

CMD ["air", "-c", ".air.api.toml"]

# ---------------------------------------------------------------------------
# Build: static API + worker binaries.
# ---------------------------------------------------------------------------
FROM base AS build

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api \
 && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker

# ---------------------------------------------------------------------------
# Runtime: small, non-root image for production.
# ---------------------------------------------------------------------------
FROM alpine:3.21 AS runtime

RUN addgroup -S app \
 && adduser -S -G app app

# Reuse the CA bundle from the build image instead of relying on apk.
COPY --from=base /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt

WORKDIR /app

COPY --from=build /out/api /usr/local/bin/api
COPY --from=build /out/worker /usr/local/bin/worker

USER app

EXPOSE 8000

CMD ["api"]
