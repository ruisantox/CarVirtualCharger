# Stage 1: Build React + Vite UI
FROM node:22-alpine AS ui-builder
WORKDIR /ui
COPY ui/package*.json ./
RUN npm ci
COPY ui/ ./
RUN npm run build

# Stage 2: Build static Go binary with embedded UI
FROM golang:1.25-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY *.go ./
COPY --from=ui-builder /ui/dist ./ui/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/car-virtual-charger .

# Stage 3: Minimal Alpine runtime
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget && \
    mkdir -p /data && \
    chmod 0755 /data

COPY --from=go-builder /out/car-virtual-charger /usr/local/bin/car-virtual-charger

VOLUME ["/data"]
EXPOSE 8099 4712

ENV DATA_DIR=/data \
    WEB_PORT=8099 \
    EEBUS_PORT=4712

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- "http://127.0.0.1:${WEB_PORT:-8099}/api/health" >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/usr/local/bin/car-virtual-charger"]
