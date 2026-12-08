# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS builder

WORKDIR /src

ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=1.0.0
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -trimpath \
    -ldflags="-s -w -X github.com/Paymos-labs/prometheus-exporter/internal/version.Version=${VERSION} -X github.com/Paymos-labs/prometheus-exporter/internal/version.Commit=${COMMIT} -X github.com/Paymos-labs/prometheus-exporter/internal/version.BuildDate=${BUILD_DATE}" \
    -o /out/paymos-exporter \
    ./cmd/paymos-exporter

FROM gcr.io/distroless/static-debian12:nonroot

LABEL org.opencontainers.image.title="Paymos Prometheus Exporter" \
      org.opencontainers.image.description="Prometheus exporter for the Paymos Merchant API (balances, invoices, withdrawals, and payment channels)." \
      org.opencontainers.image.url="https://github.com/Paymos-labs/prometheus-exporter" \
      org.opencontainers.image.source="https://github.com/Paymos-labs/prometheus-exporter" \
      org.opencontainers.image.vendor="Paymos Labs" \
      org.opencontainers.image.licenses="MIT"

COPY --from=builder /out/paymos-exporter /paymos-exporter

EXPOSE 9820

USER nonroot:nonroot

ENTRYPOINT ["/paymos-exporter"]
