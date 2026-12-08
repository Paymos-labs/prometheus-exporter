# Changelog

All notable changes to `paymos-exporter` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [1.0.0] - 2026-12-08

### Added

- Initial production release of the official Paymos Prometheus Exporter (`github.com/Paymos-labs/prometheus-exporter`).
- Canonical Paymos Merchant API HMAC-SHA256 request signing (`Authorization: HMAC-SHA256 <key>:<sig>`, `X-Request-Timestamp`, RFC 3986 sorted query encoding, empty-body signing) verified against all Paymos SDK conformance vectors.
- Independent optional Payment (`pk_`) and Payout (`rk_`) credential configuration with fail-closed validation, strict `pk_`/`rk_` key prefix checks, strict HTTPS enforcement on `PAYMOS_API_URL`, and full secret redaction in logs.
- Custom `prometheus.Collector` (`PaymosCollector`), verified against `promlint`, exposing:
  - Exporter & scrape health metrics: `paymos_up`, `paymos_endpoint_up`, `paymos_scrape_duration_seconds`, `paymos_scrape_errors_total`, `paymos_exporter_build_info`.
  - Payout-key (`rk_`) metrics: `paymos_balance_available`, `paymos_withdrawals_recent`, `paymos_withdrawals_recent_truncated`.
  - Payment-key (`pk_`) metrics: `paymos_invoices_recent`, `paymos_invoices_recent_paid_late`, `paymos_invoices_recent_truncated`, `paymos_payment_channels`, `paymos_payment_channels_accepting_payments`, `paymos_payment_channels_truncated`.
- Singleflight concurrent scrape coalescing with bounded timeout, graceful shutdown context cancellation, optional minimum scrape cache TTL (`--scrape-cache-ttl`), explicit HTTP server timeouts, `/metrics`, `/healthz`, landing page `/`, and graceful `SIGINT`/`SIGTERM` shutdown.
- Multi-stage distroless `Dockerfile`, `.dockerignore`, `Makefile`, and GitHub Actions CI matrix for Go 1.22 and 1.23 with `govulncheck`.
