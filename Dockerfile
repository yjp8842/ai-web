# AI-Web: the portal screens and the BFF in one image. The BFF serves the
# built screens and /api/v1 on one port.

# 1. Screens (web/dist)
FROM node:22-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

# 2. BFF binary
FROM golang:1.26-alpine AS bff
WORKDIR /src
COPY go.mod ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/bff ./cmd/bff

# 3. Run
FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata wget && adduser -D -H -u 10001 aiweb
WORKDIR /app
COPY --from=bff /out/bff /app/bff
COPY --from=web /src/web/dist /app/web
ENV BFF_ADDR=:8080 \
    BFF_WEB_DIR=/app/web \
    BFF_ENV_FILE=/app/no-env-file
USER aiweb
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/api/v1/status || exit 1
ENTRYPOINT ["/app/bff"]
