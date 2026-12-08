package paymos

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) Do(r *http.Request) (*http.Response, error) { return f(r) }

type trackingCloser struct {
	io.Reader
	closed atomic.Bool
}

func (c *trackingCloser) Close() error {
	c.closed.Store(true)
	return nil
}

func TestDefaultHTTPClientConfiguration(t *testing.T) {
	c, err := NewClient("rk_test_key", "sk_test_secret")
	if err != nil {
		t.Fatal(err)
	}
	hc, ok := c.http.(*http.Client)
	if !ok {
		t.Fatalf("expected *http.Client, got %T", c.http)
	}
	if hc.Timeout != 0 {
		t.Fatalf("expected Timeout=0 (relying on ctx deadline), got %v", hc.Timeout)
	}
	tr, ok := hc.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", hc.Transport)
	}
	if tr.MaxIdleConnsPerHost != 4 || tr.TLSHandshakeTimeout != 5*time.Second || tr.IdleConnTimeout != 90*time.Second {
		t.Fatalf("unexpected transport settings: %+v", tr)
	}
}

func TestClientEndpointsAndWireSignature(t *testing.T) {
	const (
		apiKey    = "rk_test_key"
		apiSecret = "sk_test_secret"
		fixedUnix = int64(1700000000)
	)
	fixedClock := func() time.Time { return time.Unix(fixedUnix, 0) }

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("expected GET, got %s", r.Method)
		}
		if gotTS := r.Header.Get("X-Request-Timestamp"); gotTS != "1700000000" {
			t.Errorf("timestamp mismatch: got %q", gotTS)
		}
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "paymos-") {
			t.Errorf("expected paymos- user-agent prefix, got %q", r.Header.Get("User-Agent"))
		}
		rawQuery := ""
		if r.URL.RawQuery != "" {
			rawQuery = "?" + r.URL.RawQuery
		}
		wantAuth := AuthorizationHeader(apiKey, apiSecret, "1700000000", r.Method, r.URL.Path, rawQuery, nil)
		if gotAuth := r.Header.Get("Authorization"); gotAuth != wantAuth {
			t.Errorf("Authorization mismatch on %s%s:\n got %q\nwant %q", r.URL.Path, rawQuery, gotAuth, wantAuth)
		}

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/balances":
			_, _ = w.Write([]byte(`[{"currency":"USDT","available":"1500.25"},{"currency":"XAUT","available":"2.500000"}]`))
		case "/v1/withdrawals":
			if r.URL.RawQuery != "created_from=1699913600&limit=50" {
				t.Errorf("unexpected withdrawals query: %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"items":[{"withdrawal_id":"wdr_1","external_order_id":"ord_1","status":"completed","is_final":true,"is_test":true,"amount":"100.00","currency":"USDT","network":"TRC20","destination_address":"T123","created_at":1699999000}],"next_cursor":null}`))
		case "/v1/invoices":
			if r.URL.RawQuery != "created_from=1699913600&limit=50&project_id=prj_abc" {
				t.Errorf("unexpected invoices query: %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"items":[{"invoice_id":"inv_1","project_id":"prj_abc","external_order_id":"ord_1","status":"paid","is_final":true,"is_test":true,"amount":"49.99","currency":"USD","created_at":1699999000,"paid_late_at":null}],"next_cursor":"cur_next"}`))
		case "/v1/payment-channels":
			if r.URL.RawQuery != "limit=50&project_id=prj_abc" {
				t.Errorf("unexpected payment-channels query: %q", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"items":[{"id":"pc_1","project_id":"prj_abc","external_id":"cust_1","status":"active","is_accepting_payments":true,"is_fully_provisioned":true,"is_test":true,"applied_fee_percent":1.0,"customer_fee_percent":0,"created_at":1699990000,"updated_at":1699995000}],"next_cursor":null}`))
		case "/v1/time":
			_, _ = w.Write([]byte(`{"server_time":1700000000}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client, err := NewClient(apiKey, apiSecret, WithBaseURL(srv.URL), WithClock(fixedClock), WithRetry(0, 0))
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	ctx := context.Background()
	balances, err := client.GetBalances(ctx)
	if err != nil {
		t.Fatalf("GetBalances failed: %v", err)
	}
	if len(balances) != 2 || balances[0].Currency != "USDT" || balances[0].Available != "1500.25" || balances[1].Currency != "XAUT" {
		t.Fatalf("unexpected balances: %#v", balances)
	}

	from := int64(1699913600)
	projectID := "prj_abc"

	wPage, err := client.ListWithdrawals(ctx, WithdrawalListParams{Limit: 50, CreatedFrom: &from})
	if err != nil {
		t.Fatalf("ListWithdrawals failed: %v", err)
	}
	if len(wPage.Items) != 1 || wPage.Items[0].Status != WithdrawalCompleted || wPage.NextCursor != nil {
		t.Fatalf("unexpected withdrawals page: %#v", wPage)
	}

	iPage, err := client.ListInvoices(ctx, InvoiceListParams{Limit: 50, ProjectID: &projectID, CreatedFrom: &from})
	if err != nil {
		t.Fatalf("ListInvoices failed: %v", err)
	}
	if len(iPage.Items) != 1 || iPage.Items[0].Status != InvoicePaid || iPage.NextCursor == nil || *iPage.NextCursor != "cur_next" {
		t.Fatalf("unexpected invoices page: %#v", iPage)
	}

	cPage, err := client.ListPaymentChannels(ctx, PaymentChannelListParams{Limit: 50, ProjectID: &projectID})
	if err != nil {
		t.Fatalf("ListPaymentChannels failed: %v", err)
	}
	if len(cPage.Items) != 1 || cPage.Items[0].Status != PaymentChannelActive || !cPage.Items[0].IsAcceptingPayments {
		t.Fatalf("unexpected payment channels page: %#v", cPage)
	}

	st, err := client.GetServerTime(ctx)
	if err != nil || st.ServerTime != 1700000000 {
		t.Fatalf("unexpected server time: %#v, err=%v", st, err)
	}
}

func TestClientRejectsEmptyNullAndMissingItemsResponses(t *testing.T) {
	badPayloads := []struct {
		name string
		body string
	}{
		{"empty_body", ""},
		{"whitespace_only", "   \n\t  "},
		{"json_null", "null"},
		{"empty_object", "{}"},
		{"null_items", `{"items":null,"next_cursor":null}`},
	}

	for _, tc := range badPayloads {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client, err := NewClient("rk_test_key", "sk_test_secret", WithBaseURL(srv.URL), WithRetry(0, 0))
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()

			if _, err := client.GetBalances(ctx); err == nil {
				t.Errorf("GetBalances unexpectedly accepted %q", tc.body)
			}
			if _, err := client.ListWithdrawals(ctx, WithdrawalListParams{Limit: 10}); err == nil {
				t.Errorf("ListWithdrawals unexpectedly accepted %q", tc.body)
			}
			if _, err := client.ListInvoices(ctx, InvoiceListParams{Limit: 10}); err == nil {
				t.Errorf("ListInvoices unexpectedly accepted %q", tc.body)
			}
			if _, err := client.ListPaymentChannels(ctx, PaymentChannelListParams{Limit: 10}); err == nil {
				t.Errorf("ListPaymentChannels unexpectedly accepted %q", tc.body)
			}
		})
	}

	t.Run("valid empty collections still succeed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/v1/balances" {
				_, _ = w.Write([]byte(`[]`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[],"next_cursor":null}`))
		}))
		defer srv.Close()

		client, _ := NewClient("rk_test_key", "sk_test_secret", WithBaseURL(srv.URL), WithRetry(0, 0))
		ctx := context.Background()
		if bals, err := client.GetBalances(ctx); err != nil || len(bals) != 0 {
			t.Fatalf("expected empty balances slice, got %v, err=%v", bals, err)
		}
		if p, err := client.ListWithdrawals(ctx, WithdrawalListParams{}); err != nil || len(p.Items) != 0 {
			t.Fatalf("expected empty withdrawals page, got %v, err=%v", p, err)
		}
		if p, err := client.ListInvoices(ctx, InvoiceListParams{}); err != nil || len(p.Items) != 0 {
			t.Fatalf("expected empty invoices page, got %v, err=%v", p, err)
		}
		if p, err := client.ListPaymentChannels(ctx, PaymentChannelListParams{}); err != nil || len(p.Items) != 0 {
			t.Fatalf("expected empty payment channels page, got %v, err=%v", p, err)
		}
	})
}

func TestClientRetryAndProblemDetails(t *testing.T) {
	t.Run("retries 429 and succeeds", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"type":"about:blank","title":"Too Many Requests","status":429,"detail":"Slow down.","code":"rate_limit_exceeded"}`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		}))
		defer srv.Close()

		client, err := NewClient("rk_test", "sk_test", WithBaseURL(srv.URL), WithRetry(1, time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.GetBalances(context.Background()); err != nil {
			t.Fatalf("expected retry to succeed, got %v", err)
		}
		if attempts.Load() != 2 {
			t.Fatalf("expected 2 attempts, got %d", attempts.Load())
		}
	})

	t.Run("explicit Retry-After beyond ctx deadline fails fast with APIError", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"type":"about:blank","title":"Too Many Requests","status":429,"detail":"Rate limited.","code":"rate_limit_exceeded"}`))
		}))
		defer srv.Close()

		client, err := NewClient("rk_test", "sk_test", WithBaseURL(srv.URL), WithRetry(2, time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()

		start := time.Now()
		_, err = client.GetBalances(ctx)
		elapsed := time.Since(start)

		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTooManyRequests {
			t.Fatalf("expected 429 *APIError, got %T (%v)", err, err)
		}
		if attempts.Load() != 1 {
			t.Fatalf("must not retry early when Retry-After exceeds deadline; got %d attempts", attempts.Load())
		}
		if elapsed >= 150*time.Millisecond {
			t.Fatalf("expected fail-fast return well before deadline, elapsed=%v", elapsed)
		}
	})

	t.Run("closes non-nil response body when HTTP client returns error", func(t *testing.T) {
		body := &trackingCloser{Reader: strings.NewReader("partial")}
		doer := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: body}, errors.New("transport aborted")
		})
		client, err := NewClient("rk_test", "sk_test", WithHTTPClient(doer), WithRetry(0, 0))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.GetBalances(context.Background()); err == nil {
			t.Fatal("expected transport error")
		}
		if !body.closed.Load() {
			t.Fatal("expected non-nil response body to be closed on doErr")
		}
	})

	t.Run("does not retry 403 and parses problem details", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			attempts.Add(1)
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"type":"about:blank","title":"Forbidden","status":403,"detail":"Balances require a Payout (rk_) key.","code":"payout_key_required"}`))
		}))
		defer srv.Close()

		client, err := NewClient("pk_test", "sk_test", WithBaseURL(srv.URL), WithRetry(2, time.Millisecond))
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetBalances(context.Background())
		var apiErr *APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("expected *APIError, got %T (%v)", err, err)
		}
		if apiErr.Status != 403 || apiErr.Kind() != "permission" || apiErr.Code() != "payout_key_required" {
			t.Fatalf("unexpected APIError: %#v", apiErr)
		}
		if attempts.Load() != 1 {
			t.Fatalf("403 must not retry, got %d attempts", attempts.Load())
		}
	})

	t.Run("multi-error problem details preserves top-level code", func(t *testing.T) {
		body, _ := json.Marshal(map[string]any{
			"type":   "about:blank",
			"title":  "Bad Request",
			"status": 400,
			"detail": "Validation failed.",
			"code":   "validation_failed",
			"errors": []map[string]any{
				{"code": "field_required", "field": "address", "message": "Required."},
			},
		})
		apiErr := newAPIError(400, body, make(http.Header))
		if apiErr.Code() != "validation_failed" || apiErr.Kind() != "validation" || len(apiErr.Problem.Errors) != 1 {
			t.Fatalf("unexpected parsed problem details: %#v", apiErr)
		}
	})

	t.Run("does not follow redirects on signed requests", func(t *testing.T) {
		redirectTargetHit := atomic.Bool{}
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			redirectTargetHit.Store(true)
			_, _ = w.Write([]byte(`[]`))
		}))
		defer target.Close()

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/v1/balances", http.StatusTemporaryRedirect)
		}))
		defer srv.Close()

		client, err := NewClient("rk_test", "sk_test", WithBaseURL(srv.URL), WithRetry(0, 0))
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetBalances(context.Background())
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusTemporaryRedirect {
			t.Fatalf("expected 307 APIError, got %v", err)
		}
		if redirectTargetHit.Load() {
			t.Fatal("client followed redirect and leaked signed Authorization header")
		}
	})
}

func TestParseRetryAfterAndBackoffOverflow(t *testing.T) {
	if d, ok := parseRetryAfter("120"); !ok || d != 120*time.Second {
		t.Fatalf("expected 120s, got %v (%t)", d, ok)
	}
	if d, ok := parseRetryAfter("0"); !ok || d != 0 {
		t.Fatalf("expected 0s, got %v (%t)", d, ok)
	}
	if _, ok := parseRetryAfter("-5"); ok {
		t.Fatal("negative Retry-After must be rejected")
	}
	if _, ok := parseRetryAfter("+5"); ok {
		t.Fatal("signed +5 Retry-After must be rejected")
	}
	if d, ok := parseRetryAfter("99999999999999999999999999999"); !ok || d != time.Duration(math.MaxInt64) {
		t.Fatalf("expected overflow cap to MaxInt64, got %v (%t)", d, ok)
	}
	if d, ok := parseRetryAfter("9223372037"); !ok || d != time.Duration(math.MaxInt64) {
		t.Fatalf("expected seconds > MaxInt64/Second to cap safely, got %v (%t)", d, ok)
	}

	c := &Client{baseDelay: 500 * time.Millisecond}
	if got := c.backoffDelay(100); got != maxBackoffDelay {
		t.Fatalf("expected backoff cap %v, got %v", maxBackoffDelay, got)
	}
}

func TestAPIErrorTruncatesUTF8Safely(t *testing.T) {
	// 300 4-byte runes ("🚀") would be corrupted by byte slicing at 256.
	raw := strings.Repeat("🚀", 300)
	errVal := newAPIError(502, []byte(raw), make(http.Header))
	msg := errVal.Error()
	if !utf8.ValidString(msg) {
		t.Fatalf("APIError.Error() produced invalid UTF-8: %q", msg)
	}
	if !strings.HasSuffix(msg, "...") {
		t.Fatalf("expected ellipsis suffix on truncated body, got %q", msg)
	}
}
