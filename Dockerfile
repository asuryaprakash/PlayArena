# Multi-stage Cloud Container for PlayArena (offline-safe with vendored Go modules)
FROM golang:1.16-alpine AS builder
WORKDIR /app
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -mod=vendor -o /playarena ./cmd/server

FROM alpine:3.18
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /data
COPY --from=builder /playarena /usr/local/bin/playarena
EXPOSE 8080
ENV PLAYARENA_ADDR=:8080
ENV PLAYARENA_DSN=/data/playarena.db
ENTRYPOINT ["/usr/local/bin/playarena"]
