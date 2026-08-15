# syntax=docker/dockerfile:1.7

# ---- Build stage ----
# Use a fixed slim image. BuildKit handles target arch; pure-Go (CGO_ENABLED=0)
# produces a static binary with no CPU-specific instructions, so one stage
# builds for both linux/arm64 (Apple M) and linux/amd64.
FROM golang:1.22-alpine AS builder

WORKDIR /src

# Cache module downloads.
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Pure-Go SQLite driver (modernc.org/sqlite) needs no CGO.
ENV CGO_ENABLED=0 GOOS=linux
RUN go build -trimpath -ldflags="-s -w" -o /out/community-tool-api .

# ---- Runtime stage ----
FROM alpine:3.20

# sqlite CLI is handy for inspecting the mounted DB; ca-certificates for any
# outbound TLS; tzdata for correct local date handling in stats.
RUN apk add --no-cache ca-certificates tzdata sqlite && \
    addgroup -S app && adduser -S -G app app

# Persistent data directory; mount a host volume here to keep community.db.
RUN mkdir -p /data && chown -R app:app /data
VOLUME ["/data"]

WORKDIR /app
COPY --from=builder /out/community-tool-api /app/community-tool-api

USER app

ENV TZ=Asia/Shanghai \
    DB_PATH=/data/community.db

EXPOSE 8101

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8101/health || exit 1

ENTRYPOINT ["/app/community-tool-api"]
