package paymos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Paymos-labs/prometheus-exporter/internal/version"
)

const (
	defaultBaseURL       = "https://api.paymos.io"
	defaultBaseDelay     = 150 * time.Millisecond
	maxBackoffDelay      = 2 * time.Second
	maxResponseBodyBytes = 10 << 20 // 10 MiB safety cap per API response
)

// HTTPDoer matches *http.Client for dependency injection in tests.
type HTTPDoer interface {
	Do(*http.Request) (*http.Response, error)
}

// Option customizes a Paymos Merchant API Client.
type Option func(*Client) error

// WithBaseURL sets the already-validated Paymos Merchant API origin.
func WithBaseURL(baseURL string) Option {
	return func(c *Client) error {
		trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
		if trimmed == "" {
			return errors.New("base URL is required")
		}
		c.baseURL = trimmed
		return nil
	}
}

// WithHTTPClient overrides the HTTP transport implementation.
func WithHTTPClient(doer HTTPDoer) Option {
	return func(c *Client) error {
		if doer == nil {
			return errors.New("HTTP client is required")
		}
		c.http = doer
		return nil
	}
}

// WithRetry configures bounded GET retry attempts and exponential base delay.
func WithRetry(maxRetries int, baseDelay time.Duration) Option {
	return func(c *Client) error {
		if maxRetries < 0 || baseDelay < 0 {
			return errors.New("invalid retry options")
		}
		c.maxRetries = maxRetries
		c.baseDelay = baseDelay
		return nil
	}
}

// WithClock overrides the clock used for X-Request-Timestamp signing.
func WithClock(clock func() time.Time) Option {
	return func(c *Client) error {
		if clock == nil {
			return errors.New("clock function is required")
		}
		c.clock = clock
		return nil
	}
}

// WithUserAgent overrides the outbound User-Agent header.
func WithUserAgent(ua string) Option {
	return func(c *Client) error {
		if strings.TrimSpace(ua) == "" {
			return errors.New("user agent is required")
		}
		c.userAgent = ua
		return nil
	}
}

// Client is a read-only HMAC-SHA256 authenticated Paymos Merchant API client.
type Client struct {
	apiKey     string
	apiSecret  string
	baseURL    string
	userAgent  string
	http       HTTPDoer
	maxRetries int
	baseDelay  time.Duration
	clock      func() time.Time
}

func defaultHTTPClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
	}).DialContext
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	transport.ExpectContinueTimeout = 1 * time.Second
	transport.MaxIdleConnsPerHost = 4

	return &http.Client{
		// Rely on per-request context timeouts rather than a hardcoded client timeout.
		Timeout:   0,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// NewClient constructs an authenticated Paymos Merchant API client.
// By default, redirects are never followed so signed Authorization headers cannot leak.
func NewClient(apiKey, apiSecret string, opts ...Option) (*Client, error) {
	if strings.TrimSpace(apiKey) == "" || strings.TrimSpace(apiSecret) == "" {
		return nil, errors.New("api key and secret are required")
	}
	c := &Client{
		apiKey:     apiKey,
		apiSecret:  apiSecret,
		baseURL:    defaultBaseURL,
		userAgent:  version.UserAgent(),
		http:       defaultHTTPClient(),
		maxRetries: 1,
		baseDelay:  defaultBaseDelay,
		clock:      time.Now,
	}
	for _, opt := range opts {
		if err := opt(c); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// GetBalances calls GET /v1/balances (requires Payout rk_ credentials).
func (c *Client) GetBalances(ctx context.Context) ([]Balance, error) {
	var balances []Balance
	if err := c.get(ctx, "/v1/balances", "", &balances); err != nil {
		return nil, err
	}
	if balances == nil {
		return nil, errors.New("Paymos GET /v1/balances returned null balance array")
	}
	return balances, nil
}

// ListWithdrawals calls GET /v1/withdrawals (requires Payout rk_ credentials).
func (c *Client) ListWithdrawals(ctx context.Context, params WithdrawalListParams) (Page[Withdrawal], error) {
	query, err := BuildQuery(params)
	if err != nil {
		return Page[Withdrawal]{}, err
	}
	var page Page[Withdrawal]
	if err := c.get(ctx, "/v1/withdrawals", query, &page); err != nil {
		return Page[Withdrawal]{}, err
	}
	if page.Items == nil {
		return Page[Withdrawal]{}, errors.New("Paymos GET /v1/withdrawals returned null or missing items")
	}
	return page, nil
}

// ListInvoices calls GET /v1/invoices (requires Payment pk_ credentials).
func (c *Client) ListInvoices(ctx context.Context, params InvoiceListParams) (Page[InvoiceListItem], error) {
	query, err := BuildQuery(params)
	if err != nil {
		return Page[InvoiceListItem]{}, err
	}
	var page Page[InvoiceListItem]
	if err := c.get(ctx, "/v1/invoices", query, &page); err != nil {
		return Page[InvoiceListItem]{}, err
	}
	if page.Items == nil {
		return Page[InvoiceListItem]{}, errors.New("Paymos GET /v1/invoices returned null or missing items")
	}
	return page, nil
}

// ListPaymentChannels calls GET /v1/payment-channels (requires Payment pk_ credentials).
func (c *Client) ListPaymentChannels(ctx context.Context, params PaymentChannelListParams) (Page[PaymentChannel], error) {
	query, err := BuildQuery(params)
	if err != nil {
		return Page[PaymentChannel]{}, err
	}
	var page Page[PaymentChannel]
	if err := c.get(ctx, "/v1/payment-channels", query, &page); err != nil {
		return Page[PaymentChannel]{}, err
	}
	if page.Items == nil {
		return Page[PaymentChannel]{}, errors.New("Paymos GET /v1/payment-channels returned null or missing items")
	}
	return page, nil
}

// GetServerTime calls GET /v1/time.
func (c *Client) GetServerTime(ctx context.Context) (ServerTime, error) {
	var st ServerTime
	if err := c.get(ctx, "/v1/time", "", &st); err != nil {
		return ServerTime{}, err
	}
	return st, nil
}

func (c *Client) get(ctx context.Context, path, query string, target any) error {
	const method = http.MethodGet

	for attempt := 0; attempt <= c.maxRetries; attempt++ {
		timestamp := strconv.FormatInt(c.clock().Unix(), 10)
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path+query, nil)
		if err != nil {
			return fmt.Errorf("create Paymos request: %w", err)
		}
		req.Header.Set("Authorization", AuthorizationHeader(c.apiKey, c.apiSecret, timestamp, method, path, query, nil))
		req.Header.Set("X-Request-Timestamp", timestamp)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)

		resp, doErr := c.http.Do(req)
		if doErr != nil {
			if resp != nil && resp.Body != nil {
				_ = resp.Body.Close()
			}
			if attempt < c.maxRetries && ctx.Err() == nil {
				delay := c.backoffDelay(attempt)
				if !canWaitWithinDeadline(ctx, delay) {
					return fmt.Errorf("Paymos GET %s failed: %w", path, doErr)
				}
				if err := waitContext(ctx, delay); err != nil {
					return err
				}
				continue
			}
			return fmt.Errorf("Paymos GET %s failed: %w", path, doErr)
		}

		body, readErr := readBoundedBody(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return fmt.Errorf("read Paymos GET %s response: %w", path, readErr)
		}

		if attempt < c.maxRetries && (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError) {
			delay := c.backoffDelay(attempt)
			if parsed, ok := parseRetryAfter(resp.Header.Get("Retry-After")); ok && parsed > delay {
				// Respect explicit Retry-After without clamping it downward.
				delay = parsed
			}
			if !canWaitWithinDeadline(ctx, delay) {
				// Fail fast with the upstream APIError instead of retrying early or hanging until deadline.
				return newAPIError(resp.StatusCode, body, resp.Header)
			}
			if err := waitContext(ctx, delay); err != nil {
				return err
			}
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return newAPIError(resp.StatusCode, body, resp.Header)
		}

		if target == nil {
			return nil
		}
		if len(bytes.TrimSpace(body)) == 0 {
			return fmt.Errorf("Paymos GET %s returned empty response body", path)
		}
		if err := json.Unmarshal(body, target); err != nil {
			return fmt.Errorf("Paymos GET %s returned invalid JSON: %w", path, err)
		}
		return nil
	}
	return errors.New("Paymos request exhausted retries")
}

// backoffDelay computes min(baseDelay * 2^attempt, maxBackoffDelay) without integer overflow.
func (c *Client) backoffDelay(attempt int) time.Duration {
	if c.baseDelay <= 0 {
		return 0
	}
	delay := c.baseDelay
	if delay >= maxBackoffDelay {
		return maxBackoffDelay
	}
	for i := 0; i < attempt; i++ {
		if delay >= maxBackoffDelay/2 {
			return maxBackoffDelay
		}
		delay *= 2
	}
	return delay
}

func canWaitWithinDeadline(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		return true
	}
	return time.Until(deadline) > delay
}

func readBoundedBody(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponseBodyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBodyBytes {
		return nil, fmt.Errorf("response body exceeded %d byte limit", maxResponseBodyBytes)
	}
	return data, nil
}

func waitContext(ctx context.Context, delay time.Duration) error {
	if delay <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
