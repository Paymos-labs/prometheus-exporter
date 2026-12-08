# Paymos Prometheus Exporter

Official [Prometheus](https://prometheus.io/) exporter for the [Paymos](https://paymos.io) Merchant API.

[Paymos](https://paymos.io) is a custodial cryptocurrency payment processor supporting four stablecoins (`USDT`, `USDC`, `USD1`, `DAI`) and one gold-backed asset (`XAUT`) across 13 deposit networks (11 withdrawal networks; NEAR and Sui are deposit-only), with a 1.0% standard incoming processing fee (0.3% on request for high-volume merchants) and 0% Paymos withdrawal commission (network fee only).

This exporter authenticates with your scoped Paymos HMAC-SHA256 API keys and exposes real-time merchant balances, recent invoice and withdrawal state distributions, payment channel counts, and scrape health metrics in standard Prometheus exposition format.

[![Watch: Paymos API Quickstart in 10 Minutes — Sandbox to Signed Webhooks](https://i.ytimg.com/vi/aHQfHszuRBo/maxresdefault.jpg)](https://www.youtube.com/watch?v=aHQfHszuRBo)

> **Video walkthrough:** [Paymos API Quickstart on YouTube](https://www.youtube.com/watch?v=aHQfHszuRBo) · More guides on [`@paymos_io`](https://www.youtube.com/@paymos_io)

## Features

- **Exact Paymos Merchant API parity:** Implements canonical Paymos HMAC-SHA256 request signing (`Authorization: HMAC-SHA256 <key>:<signature>` and `X-Request-Timestamp`), RFC 3986 sorted query encoding, and empty-body hash rules matching the official [Paymos Go SDK](https://github.com/Paymos-labs/go-sdk).
- **Scoped least-privilege credentials:** Supports Payment (`pk_*`) credentials, Payout (`rk_*`) credentials, or both independently. Only endpoints authorized by the configured key pair(s) are scraped and exposed.
- **Prometheus & `promlint` compliant:** Custom `prometheus.Collector` verified with `testutil.CollectAndLint`, exposing `paymos_up`, per-endpoint `paymos_endpoint_up`, monotonic `paymos_scrape_errors_total`, `paymos_scrape_duration_seconds`, and bounded sample truncation indicators (`*_truncated`).
- **Rate-limit and HA friendly:** Coalesces concurrent in-flight scrapes via singleflight, enforces a bounded per-scrape context timeout linked to graceful shutdown, supports an optional `--scrape-cache-ttl` for HA Prometheus pairs, and never calls the Paymos API from `/healthz`.
- **Hardened by default:** Enforces HTTPS on `PAYMOS_API_URL`, rejects embedded URL credentials/queries/fragments/paths, refuses HTTP redirects on signed requests, redacts all API secrets in logs, and ships as a non-root distroless container.

## Quick Start

### Binary (`go install`)

```bash
go install github.com/Paymos-labs/prometheus-exporter/cmd/paymos-exporter@v1.0.0
```

Run with Payout credentials (`rk_*`) for balances and withdrawals, Payment credentials (`pk_*`) for invoices and payment channels, or both:

```bash
export PAYMOS_PAYMENT_API_KEY="pk_live_..."
export PAYMOS_PAYMENT_API_SECRET="sk_live_..."
export PAYMOS_PAYOUT_API_KEY="rk_live_..."
export PAYMOS_PAYOUT_API_SECRET="sk_live_..."

paymos-exporter
```

Verify the endpoints:

```bash
curl -fsS http://127.0.0.1:9820/healthz
curl -fsS http://127.0.0.1:9820/metrics | grep '^paymos_'
```

### Docker

```bash
docker build -t paymos-exporter:1.0.0 .

docker run --rm -p 9820:9820 \
  -e PAYMOS_PAYMENT_API_KEY="pk_live_..." \
  -e PAYMOS_PAYMENT_API_SECRET="sk_live_..." \
  -e PAYMOS_PAYOUT_API_KEY="rk_live_..." \
  -e PAYMOS_PAYOUT_API_SECRET="sk_live_..." \
  paymos-exporter:1.0.0
```

## Exported Metrics

All metrics use the `paymos_` namespace and pass `promlint` / `promtool check metrics`.

### Always Exported

| Metric | Type | Labels | Description |
| --- | --- | --- | --- |
| `paymos_up` | Gauge | — | `1` if every enabled Paymos API endpoint succeeded on the last scrape, `0` otherwise. |
| `paymos_endpoint_up` | Gauge | `endpoint` | `1` if the named endpoint (`balances`, `withdrawals`, `invoices`, `payment_channels`) succeeded on the last scrape, `0` otherwise. |
| `paymos_scrape_duration_seconds` | Gauge | — | Wall-clock duration of the Paymos Merchant API scrape in seconds. |
| `paymos_scrape_errors_total` | Counter | `endpoint` | Cumulative count of scrape errors per enabled endpoint. Pre-initialized to `0` on startup. |
| `paymos_exporter_build_info` | Gauge | `version`, `go_version` | Constant `1` labeled with exporter and Go build metadata. |

### Payout Key (`rk_*`) Metrics

Exposed only when `PAYMOS_PAYOUT_API_KEY` and `PAYMOS_PAYOUT_API_SECRET` are configured.

| Metric | Type | Labels | Endpoint | Description |
| --- | --- | --- | --- | --- |
| `paymos_balance_available` | Gauge | `asset` | `GET /v1/balances` | Available merchant balance per asset (`USDT`, `USDC`, `USD1`, `DAI`, `XAUT`), totalled across networks. |
| `paymos_withdrawals_recent` | Gauge | `status` | `GET /v1/withdrawals` | Number of withdrawals by status (`created`, `pending_review`, `signed`, `cancelling`, `completed`, `failed`, `cancelled`) within the bounded sample page and lookback window. |
| `paymos_withdrawals_recent_truncated` | Gauge | — | `GET /v1/withdrawals` | `1` if `next_cursor` was non-null (more withdrawals exist beyond `--sample-limit`), `0` otherwise. |

> **Note on balances:** `GET /v1/balances` returns available balance per asset (`currency` and `available`). In-flight payouts (`created`, `pending_review`, `signed`, `cancelling`) are observed through `paymos_withdrawals_recent`.

### Payment Key (`pk_*`) Metrics

Exposed only when `PAYMOS_PAYMENT_API_KEY` and `PAYMOS_PAYMENT_API_SECRET` are configured.

| Metric | Type | Labels | Endpoint | Description |
| --- | --- | --- | --- | --- |
| `paymos_invoices_recent` | Gauge | `status` | `GET /v1/invoices` | Number of invoices by status (`awaiting_client`, `awaiting_payment`, `confirming`, `underpaid_waiting`, `paid`, `paid_over`, `underpaid`, `expired`, `cancelled`) within the bounded sample page and lookback window. |
| `paymos_invoices_recent_paid_late` | Gauge | — | `GET /v1/invoices` | Number of sampled invoices with a non-null `paid_late_at` mark. |
| `paymos_invoices_recent_truncated` | Gauge | — | `GET /v1/invoices` | `1` if `next_cursor` was non-null (more invoices exist beyond `--sample-limit`), `0` otherwise. |
| `paymos_payment_channels` | Gauge | `status` | `GET /v1/payment-channels` | Number of payment channels by status (`active`, `blocked`, `provisioning`) within the bounded sample page. |
| `paymos_payment_channels_accepting_payments` | Gauge | — | `GET /v1/payment-channels` | Number of sampled payment channels with `is_accepting_payments=true`. |
| `paymos_payment_channels_truncated` | Gauge | — | `GET /v1/payment-channels` | `1` if `next_cursor` was non-null (more payment channels exist beyond `--sample-limit`), `0` otherwise. |

> **Bounded sampling semantics:** List metrics (`paymos_invoices_recent`, `paymos_withdrawals_recent`, `paymos_payment_channels`) fetch a single newest-first page of up to `--sample-limit` items (API maximum: `100`) per scrape so each scrape makes at most one HTTP call per endpoint and never exhausts Paymos API rate limits. For `invoices` and `withdrawals`, `--lookback` (default `24h`) narrows the window via `created_from` (Unix seconds); `--project-id` optionally scopes `invoices` and `payment_channels` to one project. Watch the `*_truncated` gauges if your volume exceeds 100 items per lookback window and tighten `--lookback` accordingly.

## Configuration

Every option can be set via environment variable or CLI flag. CLI flags take precedence over environment variables (and environment variables for explicitly passed flags are ignored).

| CLI Flag | Environment Variable | Default | Description |
| --- | --- | --- | --- |
| `--api-url` | `PAYMOS_API_URL` | `https://api.paymos.io` | Paymos Merchant API origin (HTTPS required unless `--allow-insecure-http` is set). |
| `--allow-insecure-http` | `PAYMOS_ALLOW_INSECURE_HTTP` | `false` | Permit plain HTTP for local testing/proxies. |
| `--payment-api-key` | `PAYMOS_PAYMENT_API_KEY` | — | Paymos Payment API key (`pk_live_*` or `pk_test_*`). Must be paired with `--payment-api-secret`. |
| `--payment-api-secret` | `PAYMOS_PAYMENT_API_SECRET` | — | Paymos Payment API secret. |
| `--payout-api-key` | `PAYMOS_PAYOUT_API_KEY` | — | Paymos Payout API key (`rk_live_*` or `rk_test_*`). Must be paired with `--payout-api-secret`. |
| `--payout-api-secret` | `PAYMOS_PAYOUT_API_SECRET` | — | Paymos Payout API secret. |
| `--web.listen-address` | `PAYMOS_LISTEN_ADDRESS` | `:9820` | Listen address for HTTP server. |
| `--web.telemetry-path` | `PAYMOS_TELEMETRY_PATH` | `/metrics` | Canonical HTTP path for Prometheus exposition. |
| `--web.max-requests` | `PAYMOS_MAX_REQUESTS_IN_FLIGHT` | `10` | Maximum concurrent `/metrics` requests (`1..1000`). |
| `--web.disable-exporter-metrics` | `PAYMOS_DISABLE_EXPORTER_METRICS` | `false` | Exclude Go and process runtime metrics from `/metrics`. |
| `--scrape-timeout` | `PAYMOS_SCRAPE_TIMEOUT` | `10s` | Per-scrape context timeout (`> 0s` and `<= 5m`). |
| `--scrape-cache-ttl` | `PAYMOS_SCRAPE_CACHE_TTL` | `0s` | Optional minimum TTL between upstream scrapes (`0s..5m`); useful for HA Prometheus pairs. |
| `--sample-limit` | `PAYMOS_SAMPLE_LIMIT` | `100` | Items fetched per list endpoint (`1..100`). |
| `--lookback` | `PAYMOS_LOOKBACK` | `24h` | Lookback duration for `created_from` on invoices and withdrawals (`0s` disables). |
| `--project-id` | `PAYMOS_PROJECT_ID` | — | Optional `prj_*` filter applied to invoices and payment channels. |
| `--max-retries` | `PAYMOS_MAX_RETRIES` | `1` | Bounded GET retry count on `429`, `5xx`, or transport errors (`0..3`). |
| `--log.level` | `PAYMOS_LOG_LEVEL` | `info` | Log verbosity (`debug`, `info`, `warn`, `error`). |
| `--log.format` | `PAYMOS_LOG_FORMAT` | `text` | Log output format (`text` or `json`). |
| `--version` | — | `false` | Print version and build metadata and exit. |

## Prometheus Configuration

Add a scrape job to `prometheus.yml`:

```yaml
scrape_configs:
  - job_name: paymos
    scrape_interval: 30s
    scrape_timeout: 12s
    metrics_path: /metrics
    static_configs:
      - targets:
          - paymos-exporter:9820
```

> Keep `scrape_timeout` slightly higher than `--scrape-timeout` (default `10s`) so Prometheus waits for graceful partial-error responses instead of aborting scrapes early. In high-availability Prometheus deployments with two scrapers, set `PAYMOS_SCRAPE_CACHE_TTL=10s` to deduplicate upstream Paymos API calls.

## PromQL & Alerting Examples

```promql
# Exporter reachability to all enabled Paymos API endpoints
paymos_up == 0

# Specific Paymos endpoint failing over 5 minutes
increase(paymos_scrape_errors_total[5m]) > 0

# Available USDT treasury balance below threshold
paymos_balance_available{asset="USDT"} < 5000

# Total available stablecoin balance across USD-pegged stablecoins
sum(paymos_balance_available{asset=~"USDT|USDC|USD1|DAI"})

# Failed withdrawals observed in the lookback sample
paymos_withdrawals_recent{status="failed"} > 0

# In-flight withdrawals currently awaiting review or broadcast
sum(paymos_withdrawals_recent{status=~"created|pending_review|signed|cancelling"})

# Invoices that received full late off-invoice payment after expiry/underpayment
paymos_invoices_recent_paid_late > 0

# Sample window hit the 100-item page cap (consider shortening PAYMOS_LOOKBACK)
paymos_invoices_recent_truncated == 1
```

## Security Notes

- **Never commit or pass secrets in CLI arguments in shared environments:** Prefer environment variables mounted from a secret manager (Kubernetes Secrets, Vault, systemd `EnvironmentFile=`) rather than CLI flags visible in `ps`.
- **Least-privilege keys:** If you only need invoice and payment channel telemetry, omit Payout (`rk_*`) credentials completely. If you only need treasury balance and withdrawal telemetry, omit Payment (`pk_*`) credentials.
- **Payout key IP allowlist:** If your live Payout (`rk_*`) key uses an IP allowlist in the Paymos Dashboard, add the egress IP of the host running `paymos-exporter`.
- **Network binding:** Bind to loopback (`--web.listen-address=127.0.0.1:9820`) or a private monitoring network; do not expose `/metrics` to the public internet without authentication/TLS at your reverse proxy.
- **No secret logging:** API secrets are redacted (`[REDACTED]`) across structured logs and string formatting, and signed requests never follow HTTP redirects.

## Links & Resources

- **Website:** [paymos.io](https://paymos.io)
- **Documentation Overview:** [paymos.io/docs/overview](https://paymos.io/docs/overview)
- **Server SDKs & API Signing:** [paymos.io/docs/server-sdks](https://paymos.io/docs/server-sdks)
- **Pricing & Fees:** [paymos.io/pricing](https://paymos.io/pricing)
- **YouTube Channel:** [@paymos_io](https://www.youtube.com/@paymos_io)
- **Support:** `support@paymos.io`

## License

MIT License — see [LICENSE](LICENSE). Copyright (c) 2026 Paymos Labs.
