package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/Paymos-labs/prometheus-exporter/internal/paymos"
)

func verifyHMAC(t *testing.T, r *http.Request, key, secret string) {
	t.Helper()
	ts := r.Header.Get("X-Request-Timestamp")
	if ts == "" {
		t.Errorf("missing X-Request-Timestamp on %s", r.URL.Path)
		return
	}
	rawQuery := ""
	if r.URL.RawQuery != "" {
		rawQuery = "?" + r.URL.RawQuery
	}
	want := paymos.AuthorizationHeader(key, secret, ts, r.Method, r.URL.Path, rawQuery, nil)
	if got := r.Header.Get("Authorization"); got != want {
		t.Errorf("HMAC mismatch on %s%s:\n got %q\nwant %q", r.URL.Path, rawQuery, got, want)
	}
}

func TestPaymosCollectorEndToEndDualCredentials(t *testing.T) {
	const (
		paymentKey    = "pk_test_collector"
		paymentSecret = "sk_test_payment_secret"
		payoutKey     = "rk_test_collector"
		payoutSecret  = "sk_test_payout_secret"
		fixedUnix     = int64(1700086400)
	)
	fixedNow := func() time.Time { return time.Unix(fixedUnix, 0) }

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/balances":
			verifyHMAC(t, r, payoutKey, payoutSecret)
			if r.URL.RawQuery != "" {
				t.Errorf("balances must not send query params, got %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`[
				{"currency":"USDT","available":"12500.50"},
				{"currency":"USDC","available":"4300.00"},
				{"currency":"USD1","available":"250.25"},
				{"currency":"DAI","available":"100.00"},
				{"currency":"XAUT","available":"1.25"}
			]`))
		case "/v1/withdrawals":
			verifyHMAC(t, r, payoutKey, payoutSecret)
			if r.URL.RawQuery != "created_from=1700000000&limit=100" {
				t.Errorf("unexpected withdrawals query: %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{
				"items": [
					{"withdrawal_id":"wdr_1","external_order_id":"o1","status":"completed","is_final":true,"is_test":true,"amount":"500.00","currency":"USDT","network":"TRC20","destination_address":"T1","created_at":1700050000},
					{"withdrawal_id":"wdr_2","external_order_id":"o2","status":"completed","is_final":true,"is_test":true,"amount":"200.00","currency":"USDC","network":"ARB","destination_address":"0x1","created_at":1700060000},
					{"withdrawal_id":"wdr_3","external_order_id":"o3","status":"signed","is_final":false,"is_test":true,"amount":"50.00","currency":"USDT","network":"TON","destination_address":"UQ1","created_at":1700070000},
					{"withdrawal_id":"wdr_4","external_order_id":"o4","status":"failed","is_final":true,"is_test":true,"amount":"10.00","currency":"USDT","network":"TRC20","destination_address":"T2","created_at":1700080000}
				],
				"next_cursor": null
			}`))
		case "/v1/invoices":
			verifyHMAC(t, r, paymentKey, paymentSecret)
			if r.URL.RawQuery != "created_from=1700000000&limit=100&project_id=prj_main" {
				t.Errorf("unexpected invoices query: %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{
				"items": [
					{"invoice_id":"inv_1","project_id":"prj_main","external_order_id":"e1","status":"paid","is_final":true,"is_test":true,"amount":"100.00","currency":"USD","created_at":1700050000},
					{"invoice_id":"inv_2","project_id":"prj_main","external_order_id":"e2","status":"paid","is_final":true,"is_test":true,"amount":"50.00","currency":"USD","created_at":1700060000},
					{"invoice_id":"inv_3","project_id":"prj_main","external_order_id":"e3","status":"paid_over","is_final":true,"is_test":true,"amount":"25.00","currency":"USD","created_at":1700070000},
					{"invoice_id":"inv_4","project_id":"prj_main","external_order_id":"e4","status":"expired","is_final":true,"is_test":true,"amount":"75.00","currency":"USD","created_at":1700075000,"paid_late_at":1700079000},
					{"invoice_id":"inv_5","project_id":"prj_main","external_order_id":"e5","status":"confirming","is_final":false,"is_test":true,"amount":"30.00","currency":"USD","created_at":1700080000}
				],
				"next_cursor": "cur_more_invoices"
			}`))
		case "/v1/payment-channels":
			verifyHMAC(t, r, paymentKey, paymentSecret)
			if r.URL.RawQuery != "limit=100&project_id=prj_main" {
				t.Errorf("unexpected payment-channels query (must not include created_from): %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{
				"items": [
					{"id":"pc_1","project_id":"prj_main","external_id":"u1","status":"active","is_accepting_payments":true,"is_fully_provisioned":true,"is_test":true,"applied_fee_percent":1.0,"customer_fee_percent":0,"created_at":1700000000,"updated_at":1700000000},
					{"id":"pc_2","project_id":"prj_main","external_id":"u2","status":"active","is_accepting_payments":true,"is_fully_provisioned":true,"is_test":true,"applied_fee_percent":1.0,"customer_fee_percent":0,"created_at":1700000000,"updated_at":1700000000},
					{"id":"pc_3","project_id":"prj_main","external_id":"u3","status":"blocked","is_accepting_payments":false,"is_fully_provisioned":true,"is_test":true,"applied_fee_percent":1.0,"customer_fee_percent":0,"created_at":1700000000,"updated_at":1700000000}
				],
				"next_cursor": null
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	payoutClient, err := paymos.NewClient(payoutKey, payoutSecret, paymos.WithBaseURL(srv.URL), paymos.WithClock(fixedNow), paymos.WithRetry(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	paymentClient, err := paymos.NewClient(paymentKey, paymentSecret, paymos.WithBaseURL(srv.URL), paymos.WithClock(fixedNow), paymos.WithRetry(0, 0))
	if err != nil {
		t.Fatal(err)
	}

	col, err := New(Options{
		PayoutClient:  payoutClient,
		PaymentClient: paymentClient,
		ScrapeTimeout: 5 * time.Second,
		SampleLimit:   100,
		Lookback:      24 * time.Hour,
		ProjectID:     "prj_main",
		Now:           fixedNow,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Verify 0 promlint problems across all exported metrics.
	problems, err := testutil.CollectAndLint(col)
	if err != nil {
		t.Fatalf("CollectAndLint failed: %v", err)
	}
	if len(problems) != 0 {
		t.Fatalf("expected 0 promlint problems, got: %#v", problems)
	}

	reg := prometheus.NewPedanticRegistry()
	if err := reg.Register(col); err != nil {
		t.Fatalf("PedanticRegistry register failed: %v", err)
	}

	expected := `
# HELP paymos_up Whether the last scrape of all enabled Paymos Merchant API endpoints succeeded (1 = up, 0 = error).
# TYPE paymos_up gauge
paymos_up 1
# HELP paymos_endpoint_up Whether the last scrape of a specific Paymos Merchant API endpoint succeeded (1 = up, 0 = error).
# TYPE paymos_endpoint_up gauge
paymos_endpoint_up{endpoint="balances"} 1
paymos_endpoint_up{endpoint="invoices"} 1
paymos_endpoint_up{endpoint="payment_channels"} 1
paymos_endpoint_up{endpoint="withdrawals"} 1
# HELP paymos_scrape_errors_total Total number of Paymos Merchant API scrape errors by endpoint.
# TYPE paymos_scrape_errors_total counter
paymos_scrape_errors_total{endpoint="balances"} 0
paymos_scrape_errors_total{endpoint="invoices"} 0
paymos_scrape_errors_total{endpoint="payment_channels"} 0
paymos_scrape_errors_total{endpoint="withdrawals"} 0
# HELP paymos_balance_available Merchant available balance per asset from GET /v1/balances (requires Payout rk_ credentials).
# TYPE paymos_balance_available gauge
paymos_balance_available{asset="DAI"} 100
paymos_balance_available{asset="USD1"} 250.25
paymos_balance_available{asset="USDC"} 4300
paymos_balance_available{asset="USDT"} 12500.5
paymos_balance_available{asset="XAUT"} 1.25
# HELP paymos_withdrawals_recent Number of withdrawals by status in the bounded recent sample from GET /v1/withdrawals.
# TYPE paymos_withdrawals_recent gauge
paymos_withdrawals_recent{status="cancelled"} 0
paymos_withdrawals_recent{status="cancelling"} 0
paymos_withdrawals_recent{status="completed"} 2
paymos_withdrawals_recent{status="created"} 0
paymos_withdrawals_recent{status="failed"} 1
paymos_withdrawals_recent{status="pending_review"} 0
paymos_withdrawals_recent{status="signed"} 1
# HELP paymos_withdrawals_recent_truncated Whether GET /v1/withdrawals returned a non-null next_cursor indicating more items beyond the sample limit (1 = truncated, 0 = complete).
# TYPE paymos_withdrawals_recent_truncated gauge
paymos_withdrawals_recent_truncated 0
# HELP paymos_invoices_recent Number of invoices by status in the bounded recent sample from GET /v1/invoices.
# TYPE paymos_invoices_recent gauge
paymos_invoices_recent{status="awaiting_client"} 0
paymos_invoices_recent{status="awaiting_payment"} 0
paymos_invoices_recent{status="cancelled"} 0
paymos_invoices_recent{status="confirming"} 1
paymos_invoices_recent{status="expired"} 1
paymos_invoices_recent{status="paid"} 2
paymos_invoices_recent{status="paid_over"} 1
paymos_invoices_recent{status="underpaid"} 0
paymos_invoices_recent{status="underpaid_waiting"} 0
# HELP paymos_invoices_recent_paid_late Number of sampled invoices carrying a paid_late_at mark from GET /v1/invoices.
# TYPE paymos_invoices_recent_paid_late gauge
paymos_invoices_recent_paid_late 1
# HELP paymos_invoices_recent_truncated Whether GET /v1/invoices returned a non-null next_cursor indicating more items beyond the sample limit (1 = truncated, 0 = complete).
# TYPE paymos_invoices_recent_truncated gauge
paymos_invoices_recent_truncated 1
# HELP paymos_payment_channels Number of payment channels by status in the bounded sample from GET /v1/payment-channels.
# TYPE paymos_payment_channels gauge
paymos_payment_channels{status="active"} 2
paymos_payment_channels{status="blocked"} 1
paymos_payment_channels{status="provisioning"} 0
# HELP paymos_payment_channels_accepting_payments Number of sampled payment channels currently accepting payments (is_accepting_payments=true).
# TYPE paymos_payment_channels_accepting_payments gauge
paymos_payment_channels_accepting_payments 2
# HELP paymos_payment_channels_truncated Whether GET /v1/payment-channels returned a non-null next_cursor indicating more items beyond the sample limit (1 = truncated, 0 = complete).
# TYPE paymos_payment_channels_truncated gauge
paymos_payment_channels_truncated 0
`

	err = testutil.GatherAndCompare(reg, strings.NewReader(expected),
		"paymos_up",
		"paymos_endpoint_up",
		"paymos_scrape_errors_total",
		"paymos_balance_available",
		"paymos_withdrawals_recent",
		"paymos_withdrawals_recent_truncated",
		"paymos_invoices_recent",
		"paymos_invoices_recent_paid_late",
		"paymos_invoices_recent_truncated",
		"paymos_payment_channels",
		"paymos_payment_channels_accepting_payments",
		"paymos_payment_channels_truncated",
	)
	if err != nil {
		t.Fatalf("GatherAndCompare mismatch:\n%v", err)
	}

	mfs, err := reg.Gather()
	if err != nil {
		t.Fatalf("Gather failed: %v", err)
	}
	foundDuration, foundBuildInfo := false, false
	for _, mf := range mfs {
		switch mf.GetName() {
		case "paymos_scrape_duration_seconds":
			foundDuration = true
			if mf.GetMetric()[0].GetGauge().GetValue() < 0 {
				t.Fatal("scrape duration must be non-negative")
			}
		case "paymos_exporter_build_info":
			foundBuildInfo = true
			if mf.GetMetric()[0].GetGauge().GetValue() != 1 {
				t.Fatal("build info gauge must be 1")
			}
		}
	}
	if !foundDuration || !foundBuildInfo {
		t.Fatalf("missing expected runtime metrics: duration=%t build_info=%t", foundDuration, foundBuildInfo)
	}
}

func TestPartialCredentialModes(t *testing.T) {
	t.Run("payment-only does not call payout endpoints or expose payout metrics", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/invoices", "/v1/payment-channels":
				_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
			default:
				t.Errorf("unexpected endpoint called in payment-only mode: %s", r.URL.Path)
				w.WriteHeader(http.StatusForbidden)
			}
		}))
		defer srv.Close()

		paymentClient, _ := paymos.NewClient("pk_test_only", "sk_test", paymos.WithBaseURL(srv.URL), paymos.WithRetry(0, 0))
		col, err := New(Options{PaymentClient: paymentClient, ScrapeTimeout: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if problems, err := testutil.CollectAndLint(col); err != nil || len(problems) != 0 {
			t.Fatalf("payment-only promlint failed: err=%v problems=%#v", err, problems)
		}
		reg := prometheus.NewPedanticRegistry()
		reg.MustRegister(col)

		mfs, err := reg.Gather()
		if err != nil {
			t.Fatalf("Gather failed: %v", err)
		}
		for _, mf := range mfs {
			if strings.HasPrefix(mf.GetName(), "paymos_balance_") || strings.HasPrefix(mf.GetName(), "paymos_withdrawals_") {
				t.Fatalf("payout metric %q must not exist in payment-only mode", mf.GetName())
			}
		}
	})

	t.Run("payout-only does not call payment endpoints or expose payment metrics", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/v1/balances":
				_, _ = w.Write([]byte(`[{"currency":"USDT","available":"10.00"}]`))
			case "/v1/withdrawals":
				_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
			default:
				t.Errorf("unexpected endpoint called in payout-only mode: %s", r.URL.Path)
				w.WriteHeader(http.StatusForbidden)
			}
		}))
		defer srv.Close()

		payoutClient, _ := paymos.NewClient("rk_test_only", "sk_test", paymos.WithBaseURL(srv.URL), paymos.WithRetry(0, 0))
		col, err := New(Options{PayoutClient: payoutClient, ScrapeTimeout: 5 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if problems, err := testutil.CollectAndLint(col); err != nil || len(problems) != 0 {
			t.Fatalf("payout-only promlint failed: err=%v problems=%#v", err, problems)
		}
		reg := prometheus.NewPedanticRegistry()
		reg.MustRegister(col)

		mfs, err := reg.Gather()
		if err != nil {
			t.Fatalf("Gather failed: %v", err)
		}
		for _, mf := range mfs {
			if strings.HasPrefix(mf.GetName(), "paymos_invoices_") || strings.HasPrefix(mf.GetName(), "paymos_payment_channels") {
				t.Fatalf("payment metric %q must not exist in payout-only mode", mf.GetName())
			}
		}
	})
}

func TestUpstreamErrorHandlingAndRecovery(t *testing.T) {
	var failBalances atomic.Bool
	failBalances.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/balances":
			if failBalances.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"type":"about:blank","title":"Unavailable","status":503,"detail":"Try later.","code":"service_unavailable"}`))
				return
			}
			_, _ = w.Write([]byte(`[{"currency":"USDT","available":"42.00"}]`))
		case "/v1/withdrawals":
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	payoutClient, _ := paymos.NewClient("rk_test_err", "sk_test", paymos.WithBaseURL(srv.URL), paymos.WithRetry(0, 0))
	col, err := New(Options{PayoutClient: payoutClient, ScrapeTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(col)

	err = testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP paymos_up Whether the last scrape of all enabled Paymos Merchant API endpoints succeeded (1 = up, 0 = error).
# TYPE paymos_up gauge
paymos_up 0
# HELP paymos_endpoint_up Whether the last scrape of a specific Paymos Merchant API endpoint succeeded (1 = up, 0 = error).
# TYPE paymos_endpoint_up gauge
paymos_endpoint_up{endpoint="balances"} 0
paymos_endpoint_up{endpoint="withdrawals"} 1
# HELP paymos_scrape_errors_total Total number of Paymos Merchant API scrape errors by endpoint.
# TYPE paymos_scrape_errors_total counter
paymos_scrape_errors_total{endpoint="balances"} 1
paymos_scrape_errors_total{endpoint="withdrawals"} 0
`), "paymos_up", "paymos_endpoint_up", "paymos_scrape_errors_total")
	if err != nil {
		t.Fatalf("failed scrape assertions:\n%v", err)
	}

	failBalances.Store(false)
	err = testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP paymos_up Whether the last scrape of all enabled Paymos Merchant API endpoints succeeded (1 = up, 0 = error).
# TYPE paymos_up gauge
paymos_up 1
# HELP paymos_endpoint_up Whether the last scrape of a specific Paymos Merchant API endpoint succeeded (1 = up, 0 = error).
# TYPE paymos_endpoint_up gauge
paymos_endpoint_up{endpoint="balances"} 1
paymos_endpoint_up{endpoint="withdrawals"} 1
# HELP paymos_scrape_errors_total Total number of Paymos Merchant API scrape errors by endpoint.
# TYPE paymos_scrape_errors_total counter
paymos_scrape_errors_total{endpoint="balances"} 1
paymos_scrape_errors_total{endpoint="withdrawals"} 0
# HELP paymos_balance_available Merchant available balance per asset from GET /v1/balances (requires Payout rk_ credentials).
# TYPE paymos_balance_available gauge
paymos_balance_available{asset="USDT"} 42
`), "paymos_up", "paymos_endpoint_up", "paymos_scrape_errors_total", "paymos_balance_available")
	if err != nil {
		t.Fatalf("recovery scrape assertions:\n%v", err)
	}
}

func TestMalformedBalanceRejectedSafely(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/balances":
			_, _ = w.Write([]byte(`[{"currency":"USDT","available":"NaN"}]`))
		case "/v1/withdrawals":
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		}
	}))
	defer srv.Close()

	payoutClient, _ := paymos.NewClient("rk_test_nan", "sk_test", paymos.WithBaseURL(srv.URL), paymos.WithRetry(0, 0))
	col, err := New(Options{PayoutClient: payoutClient, ScrapeTimeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewPedanticRegistry()
	reg.MustRegister(col)

	err = testutil.GatherAndCompare(reg, strings.NewReader(`
# HELP paymos_up Whether the last scrape of all enabled Paymos Merchant API endpoints succeeded (1 = up, 0 = error).
# TYPE paymos_up gauge
paymos_up 0
# HELP paymos_scrape_errors_total Total number of Paymos Merchant API scrape errors by endpoint.
# TYPE paymos_scrape_errors_total counter
paymos_scrape_errors_total{endpoint="balances"} 1
paymos_scrape_errors_total{endpoint="withdrawals"} 0
`), "paymos_up", "paymos_scrape_errors_total")
	if err != nil {
		t.Fatalf("malformed balance assertions failed:\n%v", err)
	}
}

func TestSingleflightCoalescesConcurrentScrapesWithoutCache(t *testing.T) {
	var apiHits atomic.Int32
	entered := make(chan struct{}, 2)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiHits.Add(1)
		entered <- struct{}{}
		<-release
		switch r.URL.Path {
		case "/v1/balances":
			_, _ = w.Write([]byte(`[{"currency":"USDT","available":"250.00"}]`))
		case "/v1/withdrawals":
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		}
	}))
	defer srv.Close()

	payoutClient, _ := paymos.NewClient("rk_test_sf", "sk_test", paymos.WithBaseURL(srv.URL), paymos.WithRetry(0, 0))
	col, err := New(Options{
		PayoutClient:  payoutClient,
		ScrapeTimeout: 5 * time.Second,
		CacheTTL:      0, // Explicitly 0: singleflight must still coalesce in-flight scrapes!
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	const callers = 8
	var wg sync.WaitGroup
	errs := make(chan error, callers)

	// Start leader first so the singleflight call is definitely in-flight before followers join.
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := reg.Gather(); err != nil {
			errs <- err
		}
	}()

	// Wait until leader has reached the upstream server on both endpoints.
	<-entered
	<-entered

	// Launch 7 concurrent followers while leader is still blocked upstream.
	for i := 1; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := reg.Gather(); err != nil {
				errs <- err
			}
		}()
	}

	// Give followers a moment to park on <-call.done, then release upstream.
	time.Sleep(30 * time.Millisecond)
	close(release)

	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Gather error: %v", err)
	}
	if got := apiHits.Load(); got != 2 {
		t.Fatalf("expected singleflight to issue exactly 2 upstream calls (1 scrape), got %d", got)
	}
}

func TestBaseContextGracefulCancellation(t *testing.T) {
	started := make(chan struct{}, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer srv.Close()

	baseCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	payoutClient, _ := paymos.NewClient("rk_test_cancel", "sk_test", paymos.WithBaseURL(srv.URL), paymos.WithRetry(0, 0))
	col, err := New(Options{
		PayoutClient:  payoutClient,
		BaseContext:   baseCtx,
		ScrapeTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		_, _ = reg.Gather()
	}()

	<-started
	cancel()

	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatal("scrape did not abort promptly when BaseContext was cancelled")
	}
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("expected prompt cancellation well before 5s ScrapeTimeout, elapsed=%v", elapsed)
	}
}

func TestScrapeCacheTTLAndBackwardClockJump(t *testing.T) {
	var apiHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiHits.Add(1)
		switch r.URL.Path {
		case "/v1/balances":
			_, _ = w.Write([]byte(`[{"currency":"USDT","available":"100.00"}]`))
		case "/v1/withdrawals":
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		}
	}))
	defer srv.Close()

	var currentTime atomic.Int64
	currentTime.Store(1700000000)
	nowFn := func() time.Time { return time.Unix(currentTime.Load(), 0) }

	payoutClient, _ := paymos.NewClient("rk_test_cache", "sk_test", paymos.WithBaseURL(srv.URL), paymos.WithRetry(0, 0))
	col, err := New(Options{
		PayoutClient:  payoutClient,
		ScrapeTimeout: 5 * time.Second,
		CacheTTL:      10 * time.Second,
		Now:           nowFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	reg.MustRegister(col)

	// 16 concurrent scrapes within TTL should hit the upstream only once (2 endpoints = 2 hits).
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := reg.Gather(); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Gather error: %v", err)
	}
	if got := apiHits.Load(); got != 2 {
		t.Fatalf("expected exactly 2 upstream calls under cache TTL, got %d", got)
	}

	// Advancing clock past CacheTTL triggers a fresh scrape (+2 hits = 4).
	currentTime.Store(1700000011)
	if _, err := reg.Gather(); err != nil {
		t.Fatalf("Gather after TTL expiry failed: %v", err)
	}
	if got := apiHits.Load(); got != 4 {
		t.Fatalf("expected 4 total upstream calls after TTL expiry, got %d", got)
	}

	// Backward wall-clock jump (now < cachedAt) must NOT serve stale cache indefinitely (+2 hits = 6).
	currentTime.Store(1699999900)
	if _, err := reg.Gather(); err != nil {
		t.Fatalf("Gather after backward clock jump failed: %v", err)
	}
	if got := apiHits.Load(); got != 6 {
		t.Fatalf("expected 6 total upstream calls after backward clock jump, got %d", got)
	}
}
