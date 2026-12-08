package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Paymos-labs/prometheus-exporter/internal/config"
)

func TestRunHelpAndVersionExitZero(t *testing.T) {
	badEnv := func(k string) string {
		if k == "PAYMOS_SCRAPE_TIMEOUT" {
			return "invalid"
		}
		return ""
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"--help"}, badEnv, &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 for --help, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "Usage: paymos-exporter") {
		t.Fatalf("expected usage text on stdout, got %q", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--version"}, badEnv, &out, &errBuf); code != 0 {
		t.Fatalf("expected exit 0 for --version, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "paymos-exporter ") {
		t.Fatalf("expected version banner on stdout, got %q", out.String())
	}
}

func TestHTTPServerEndpointsEndToEnd(t *testing.T) {
	var upstreamHits atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/balances":
			_, _ = w.Write([]byte(`[{"currency":"USDT","available":"777.50"}]`))
		case "/v1/withdrawals":
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		case "/v1/invoices":
			_, _ = w.Write([]byte(`{"items":[{"invoice_id":"inv_1","project_id":"prj_1","external_order_id":"o1","status":"paid","is_final":true,"is_test":true,"amount":"20.00","currency":"USD","created_at":1700000000}],"next_cursor":null}`))
		case "/v1/payment-channels":
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()

	cfg, err := config.Load([]string{
		"--api-url=" + upstream.URL,
		"--allow-insecure-http",
		"--payment-api-key=pk_test_srv",
		"--payment-api-secret=sk_test_pay",
		"--payout-api-key=rk_test_srv",
		"--payout-api-secret=sk_test_out",
		"--scrape-timeout=5s",
		"--web.disable-exporter-metrics",
	}, nil)
	if err != nil {
		t.Fatalf("config.Load failed: %v", err)
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	col, err := buildCollector(context.Background(), cfg, logger)
	if err != nil {
		t.Fatalf("buildCollector failed: %v", err)
	}
	reg := buildRegistry(col, false)
	srv, err := newServer(cfg, reg, logger)
	if err != nil {
		t.Fatalf("newServer failed: %v", err)
	}

	// Verify explicit HTTP timeouts are configured.
	if srv.ReadHeaderTimeout != 5*time.Second || srv.ReadTimeout != 10*time.Second || srv.IdleTimeout != 60*time.Second || srv.WriteTimeout != 15*time.Second {
		t.Fatalf("unexpected server timeouts: header=%v read=%v write=%v idle=%v",
			srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout)
	}

	ts := httptest.NewServer(srv.Handler)
	defer ts.Close()

	// 1. /healthz must return 200 ok without calling upstream Paymos API.
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok\n" {
		t.Fatalf("unexpected /healthz response: status=%d body=%q", resp.StatusCode, string(body))
	}
	if upstreamHits.Load() != 0 {
		t.Fatalf("/healthz must not scrape upstream API, got %d hits", upstreamHits.Load())
	}

	// 2. POST /healthz must return 405 Method Not Allowed.
	postResp, err := http.Post(ts.URL+"/healthz", "text/plain", nil)
	if err != nil {
		t.Fatalf("POST /healthz failed: %v", err)
	}
	_ = postResp.Body.Close()
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 for POST /healthz, got %d", postResp.StatusCode)
	}

	// 3. Landing page / links /metrics and https://paymos.io/docs/overview.
	idxResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	idxBody, _ := io.ReadAll(idxResp.Body)
	_ = idxResp.Body.Close()
	if idxResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", idxResp.StatusCode)
	}
	if !strings.Contains(string(idxBody), `href="/metrics"`) || !strings.Contains(string(idxBody), `https://paymos.io/docs/overview`) {
		t.Fatalf("landing page missing required links: %s", string(idxBody))
	}

	// 4. Unknown path returns 404.
	notFoundResp, err := http.Get(ts.URL + "/does-not-exist")
	if err != nil {
		t.Fatalf("GET /does-not-exist failed: %v", err)
	}
	_ = notFoundResp.Body.Close()
	if notFoundResp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 on unknown route, got %d", notFoundResp.StatusCode)
	}

	// 5. GET /metrics triggers scrape and emits Prometheus exposition text.
	mResp, err := http.Get(ts.URL + "/metrics")
	if err != nil {
		t.Fatalf("GET /metrics failed: %v", err)
	}
	mBody, _ := io.ReadAll(mResp.Body)
	_ = mResp.Body.Close()
	if mResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /metrics, got %d", mResp.StatusCode)
	}
	text := string(mBody)
	for _, wantLine := range []string{
		"paymos_up 1",
		`paymos_balance_available{asset="USDT"} 777.5`,
		`paymos_invoices_recent{status="paid"} 1`,
		`paymos_payment_channels{status="active"} 0`,
		`paymos_withdrawals_recent{status="completed"} 0`,
	} {
		if !strings.Contains(text, wantLine) {
			t.Fatalf("/metrics missing line %q\nfull output:\n%s", wantLine, text)
		}
	}
	if upstreamHits.Load() != 4 {
		t.Fatalf("expected 4 upstream calls during /metrics scrape, got %d", upstreamHits.Load())
	}
}
