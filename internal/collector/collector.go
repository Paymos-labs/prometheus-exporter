package collector

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/Paymos-labs/prometheus-exporter/internal/paymos"
	"github.com/Paymos-labs/prometheus-exporter/internal/version"
)

const (
	EndpointBalances        = "balances"
	EndpointWithdrawals     = "withdrawals"
	EndpointInvoices        = "invoices"
	EndpointPaymentChannels = "payment_channels"
)

// PayoutAPI defines the Payout-key (rk_) read operations used by PaymosCollector.
type PayoutAPI interface {
	GetBalances(ctx context.Context) ([]paymos.Balance, error)
	ListWithdrawals(ctx context.Context, params paymos.WithdrawalListParams) (paymos.Page[paymos.Withdrawal], error)
}

// PaymentAPI defines the Payment-key (pk_) read operations used by PaymosCollector.
type PaymentAPI interface {
	ListInvoices(ctx context.Context, params paymos.InvoiceListParams) (paymos.Page[paymos.InvoiceListItem], error)
	ListPaymentChannels(ctx context.Context, params paymos.PaymentChannelListParams) (paymos.Page[paymos.PaymentChannel], error)
}

// Options configures PaymosCollector scraping behavior.
type Options struct {
	PayoutClient  PayoutAPI
	PaymentClient PaymentAPI
	BaseContext   context.Context
	ScrapeTimeout time.Duration
	CacheTTL      time.Duration
	SampleLimit   int
	Lookback      time.Duration
	ProjectID     string
	Logger        *slog.Logger
	Now           func() time.Time
}

type scrapeCall struct {
	done   chan struct{}
	snap   *scrapeSnapshot
	errors map[string]uint64
}

// PaymosCollector implements prometheus.Collector for the Paymos Merchant API.
type PaymosCollector struct {
	payoutClient  PayoutAPI
	paymentClient PaymentAPI
	baseCtx       context.Context
	scrapeTimeout time.Duration
	cacheTTL      time.Duration
	sampleLimit   int
	lookback      time.Duration
	projectID     string
	logger        *slog.Logger
	now           func() time.Time

	enabledEndpoints []string

	// Always-registered descriptors
	buildInfoDesc      *prometheus.Desc
	upDesc             *prometheus.Desc
	endpointUpDesc     *prometheus.Desc
	scrapeDurationDesc *prometheus.Desc
	scrapeErrorsDesc   *prometheus.Desc

	// Payout-key (rk_) descriptors
	balanceAvailableDesc     *prometheus.Desc
	withdrawalsRecentDesc    *prometheus.Desc
	withdrawalsTruncatedDesc *prometheus.Desc

	// Payment-key (pk_) descriptors
	invoicesRecentDesc           *prometheus.Desc
	invoicesRecentPaidLateDesc   *prometheus.Desc
	invoicesTruncatedDesc        *prometheus.Desc
	paymentChannelsDesc          *prometheus.Desc
	paymentChannelsAcceptingDesc *prometheus.Desc
	paymentChannelsTruncatedDesc *prometheus.Desc

	mu             sync.Mutex
	inFlight       *scrapeCall
	scrapeErrors   map[string]uint64
	cachedAt       time.Time
	cachedSnapshot *scrapeSnapshot
}

type balanceSample struct {
	asset string
	value float64
}

type statusCount struct {
	status string
	count  float64
}

type scrapeSnapshot struct {
	up             bool
	durationSec    float64
	endpointUp     map[string]bool
	balancesOK     bool
	balances       []balanceSample
	withdrawalsOK  bool
	withdrawals    []statusCount
	withdrawalsTr  bool
	invoicesOK     bool
	invoices       []statusCount
	invoicesLate   float64
	invoicesTr     bool
	channelsOK     bool
	channels       []statusCount
	channelsAccept float64
	channelsTr     bool
}

// New constructs a validated PaymosCollector.
func New(opts Options) (*PaymosCollector, error) {
	if opts.PayoutClient == nil && opts.PaymentClient == nil {
		return nil, errors.New("at least one Paymos API client (payout or payment) is required")
	}
	if opts.BaseContext == nil {
		opts.BaseContext = context.Background()
	}
	if opts.ScrapeTimeout <= 0 {
		opts.ScrapeTimeout = 10 * time.Second
	}
	if opts.SampleLimit < 1 || opts.SampleLimit > 100 {
		opts.SampleLimit = 100
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}

	endpoints := make([]string, 0, 4)
	scrapeErrors := make(map[string]uint64, 4)
	if opts.PayoutClient != nil {
		endpoints = append(endpoints, EndpointBalances, EndpointWithdrawals)
		scrapeErrors[EndpointBalances] = 0
		scrapeErrors[EndpointWithdrawals] = 0
	}
	if opts.PaymentClient != nil {
		endpoints = append(endpoints, EndpointInvoices, EndpointPaymentChannels)
		scrapeErrors[EndpointInvoices] = 0
		scrapeErrors[EndpointPaymentChannels] = 0
	}

	c := &PaymosCollector{
		payoutClient:     opts.PayoutClient,
		paymentClient:    opts.PaymentClient,
		baseCtx:          opts.BaseContext,
		scrapeTimeout:    opts.ScrapeTimeout,
		cacheTTL:         opts.CacheTTL,
		sampleLimit:      opts.SampleLimit,
		lookback:         opts.Lookback,
		projectID:        opts.ProjectID,
		logger:           opts.Logger,
		now:              opts.Now,
		enabledEndpoints: endpoints,
		scrapeErrors:     scrapeErrors,

		buildInfoDesc: prometheus.NewDesc(
			"paymos_exporter_build_info",
			"A metric with a constant '1' value labeled by version and Go version of the Paymos exporter.",
			[]string{"version", "go_version"},
			nil,
		),
		upDesc: prometheus.NewDesc(
			"paymos_up",
			"Whether the last scrape of all enabled Paymos Merchant API endpoints succeeded (1 = up, 0 = error).",
			nil,
			nil,
		),
		endpointUpDesc: prometheus.NewDesc(
			"paymos_endpoint_up",
			"Whether the last scrape of a specific Paymos Merchant API endpoint succeeded (1 = up, 0 = error).",
			[]string{"endpoint"},
			nil,
		),
		scrapeDurationDesc: prometheus.NewDesc(
			"paymos_scrape_duration_seconds",
			"Duration of the Paymos Merchant API scrape in seconds.",
			nil,
			nil,
		),
		scrapeErrorsDesc: prometheus.NewDesc(
			"paymos_scrape_errors_total",
			"Total number of Paymos Merchant API scrape errors by endpoint.",
			[]string{"endpoint"},
			nil,
		),
		balanceAvailableDesc: prometheus.NewDesc(
			"paymos_balance_available",
			"Merchant available balance per asset from GET /v1/balances (requires Payout rk_ credentials).",
			[]string{"asset"},
			nil,
		),
		withdrawalsRecentDesc: prometheus.NewDesc(
			"paymos_withdrawals_recent",
			"Number of withdrawals by status in the bounded recent sample from GET /v1/withdrawals.",
			[]string{"status"},
			nil,
		),
		withdrawalsTruncatedDesc: prometheus.NewDesc(
			"paymos_withdrawals_recent_truncated",
			"Whether GET /v1/withdrawals returned a non-null next_cursor indicating more items beyond the sample limit (1 = truncated, 0 = complete).",
			nil,
			nil,
		),
		invoicesRecentDesc: prometheus.NewDesc(
			"paymos_invoices_recent",
			"Number of invoices by status in the bounded recent sample from GET /v1/invoices.",
			[]string{"status"},
			nil,
		),
		invoicesRecentPaidLateDesc: prometheus.NewDesc(
			"paymos_invoices_recent_paid_late",
			"Number of sampled invoices carrying a paid_late_at mark from GET /v1/invoices.",
			nil,
			nil,
		),
		invoicesTruncatedDesc: prometheus.NewDesc(
			"paymos_invoices_recent_truncated",
			"Whether GET /v1/invoices returned a non-null next_cursor indicating more items beyond the sample limit (1 = truncated, 0 = complete).",
			nil,
			nil,
		),
		paymentChannelsDesc: prometheus.NewDesc(
			"paymos_payment_channels",
			"Number of payment channels by status in the bounded sample from GET /v1/payment-channels.",
			[]string{"status"},
			nil,
		),
		paymentChannelsAcceptingDesc: prometheus.NewDesc(
			"paymos_payment_channels_accepting_payments",
			"Number of sampled payment channels currently accepting payments (is_accepting_payments=true).",
			nil,
			nil,
		),
		paymentChannelsTruncatedDesc: prometheus.NewDesc(
			"paymos_payment_channels_truncated",
			"Whether GET /v1/payment-channels returned a non-null next_cursor indicating more items beyond the sample limit (1 = truncated, 0 = complete).",
			nil,
			nil,
		),
	}
	return c, nil
}

// Describe implements prometheus.Collector.
func (c *PaymosCollector) Describe(ch chan<- *prometheus.Desc) {
	ch <- c.buildInfoDesc
	ch <- c.upDesc
	ch <- c.endpointUpDesc
	ch <- c.scrapeDurationDesc
	ch <- c.scrapeErrorsDesc

	if c.payoutClient != nil {
		ch <- c.balanceAvailableDesc
		ch <- c.withdrawalsRecentDesc
		ch <- c.withdrawalsTruncatedDesc
	}
	if c.paymentClient != nil {
		ch <- c.invoicesRecentDesc
		ch <- c.invoicesRecentPaidLateDesc
		ch <- c.invoicesTruncatedDesc
		ch <- c.paymentChannelsDesc
		ch <- c.paymentChannelsAcceptingDesc
		ch <- c.paymentChannelsTruncatedDesc
	}
}

// Collect implements prometheus.Collector.
// Concurrent scrapes coalesce onto one singleflight upstream fetch (even when CacheTTL is 0)
// and optionally reuse a fresh cached snapshot within CacheTTL.
func (c *PaymosCollector) Collect(ch chan<- prometheus.Metric) {
	c.mu.Lock()
	now := c.now()
	if c.cacheTTL > 0 && c.cachedSnapshot != nil {
		elapsed := now.Sub(c.cachedAt)
		if elapsed >= 0 && elapsed < c.cacheTTL {
			snap := c.cachedSnapshot
			errCounts := c.copyErrorCountsLocked()
			c.mu.Unlock()
			c.emit(ch, snap, errCounts)
			return
		}
	}

	if call := c.inFlight; call != nil {
		c.mu.Unlock()
		<-call.done
		c.emit(ch, call.snap, call.errors)
		return
	}

	call := &scrapeCall{done: make(chan struct{})}
	c.inFlight = call
	c.mu.Unlock()

	snap, failedEndpoints := c.scrape(now)

	c.mu.Lock()
	for _, ep := range failedEndpoints {
		c.scrapeErrors[ep]++
	}
	errCounts := c.copyErrorCountsLocked()
	call.snap = snap
	call.errors = errCounts
	if c.cacheTTL > 0 {
		c.cachedSnapshot = snap
		c.cachedAt = c.now()
	}
	c.inFlight = nil
	close(call.done)
	c.mu.Unlock()

	c.emit(ch, snap, errCounts)
}

func (c *PaymosCollector) copyErrorCountsLocked() map[string]uint64 {
	out := make(map[string]uint64, len(c.scrapeErrors))
	for k, v := range c.scrapeErrors {
		out[k] = v
	}
	return out
}

func (c *PaymosCollector) scrape(now time.Time) (*scrapeSnapshot, []string) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(c.baseCtx, c.scrapeTimeout)
	defer cancel()

	snap := &scrapeSnapshot{
		up:         true,
		endpointUp: make(map[string]bool, len(c.enabledEndpoints)),
	}

	var (
		wg              sync.WaitGroup
		resultMu        sync.Mutex
		failedEndpoints []string
	)

	recordFailure := func(endpoint string, err error) {
		resultMu.Lock()
		snap.endpointUp[endpoint] = false
		failedEndpoints = append(failedEndpoints, endpoint)
		resultMu.Unlock()
		c.logger.Warn("paymos scrape endpoint failed", "endpoint", endpoint, "error", err)
	}

	recordSuccess := func(endpoint string, apply func()) {
		resultMu.Lock()
		snap.endpointUp[endpoint] = true
		apply()
		resultMu.Unlock()
	}

	var createdFrom *int64
	if c.lookback > 0 {
		ts := now.Add(-c.lookback).Unix()
		if ts < 0 {
			ts = 0
		}
		createdFrom = &ts
	}
	var projectID *string
	if c.projectID != "" {
		pid := c.projectID
		projectID = &pid
	}

	if c.payoutClient != nil {
		wg.Add(2)

		go func() {
			defer wg.Done()
			balances, err := c.payoutClient.GetBalances(ctx)
			if err != nil {
				recordFailure(EndpointBalances, err)
				return
			}
			parsed, err := parseBalances(balances)
			if err != nil {
				recordFailure(EndpointBalances, err)
				return
			}
			recordSuccess(EndpointBalances, func() {
				snap.balancesOK = true
				snap.balances = parsed
			})
		}()

		go func() {
			defer wg.Done()
			page, err := c.payoutClient.ListWithdrawals(ctx, paymos.WithdrawalListParams{
				Limit:       c.sampleLimit,
				CreatedFrom: createdFrom,
			})
			if err != nil {
				recordFailure(EndpointWithdrawals, err)
				return
			}
			counts := countWithdrawalStatuses(page.Items)
			truncated := page.NextCursor != nil && *page.NextCursor != ""
			recordSuccess(EndpointWithdrawals, func() {
				snap.withdrawalsOK = true
				snap.withdrawals = counts
				snap.withdrawalsTr = truncated
			})
		}()
	}

	if c.paymentClient != nil {
		wg.Add(2)

		go func() {
			defer wg.Done()
			page, err := c.paymentClient.ListInvoices(ctx, paymos.InvoiceListParams{
				Limit:       c.sampleLimit,
				ProjectID:   projectID,
				CreatedFrom: createdFrom,
			})
			if err != nil {
				recordFailure(EndpointInvoices, err)
				return
			}
			counts, paidLate := countInvoiceStatuses(page.Items)
			truncated := page.NextCursor != nil && *page.NextCursor != ""
			recordSuccess(EndpointInvoices, func() {
				snap.invoicesOK = true
				snap.invoices = counts
				snap.invoicesLate = float64(paidLate)
				snap.invoicesTr = truncated
			})
		}()

		go func() {
			defer wg.Done()
			page, err := c.paymentClient.ListPaymentChannels(ctx, paymos.PaymentChannelListParams{
				Limit:     c.sampleLimit,
				ProjectID: projectID,
			})
			if err != nil {
				recordFailure(EndpointPaymentChannels, err)
				return
			}
			counts, accepting := countPaymentChannelStatuses(page.Items)
			truncated := page.NextCursor != nil && *page.NextCursor != ""
			recordSuccess(EndpointPaymentChannels, func() {
				snap.channelsOK = true
				snap.channels = counts
				snap.channelsAccept = float64(accepting)
				snap.channelsTr = truncated
			})
		}()
	}

	wg.Wait()
	snap.up = len(failedEndpoints) == 0
	snap.durationSec = time.Since(start).Seconds()
	return snap, failedEndpoints
}

func (c *PaymosCollector) emit(ch chan<- prometheus.Metric, snap *scrapeSnapshot, errCounts map[string]uint64) {
	ch <- prometheus.MustNewConstMetric(
		c.buildInfoDesc,
		prometheus.GaugeValue,
		1,
		version.Version,
		version.GoVersion(),
	)
	ch <- prometheus.MustNewConstMetric(c.upDesc, prometheus.GaugeValue, boolToFloat(snap.up))
	ch <- prometheus.MustNewConstMetric(c.scrapeDurationDesc, prometheus.GaugeValue, snap.durationSec)

	for _, endpoint := range c.enabledEndpoints {
		ch <- prometheus.MustNewConstMetric(
			c.endpointUpDesc,
			prometheus.GaugeValue,
			boolToFloat(snap.endpointUp[endpoint]),
			endpoint,
		)
		ch <- prometheus.MustNewConstMetric(
			c.scrapeErrorsDesc,
			prometheus.CounterValue,
			float64(errCounts[endpoint]),
			endpoint,
		)
	}

	if snap.balancesOK {
		for _, bal := range snap.balances {
			ch <- prometheus.MustNewConstMetric(c.balanceAvailableDesc, prometheus.GaugeValue, bal.value, bal.asset)
		}
	}

	if snap.withdrawalsOK {
		for _, sc := range snap.withdrawals {
			ch <- prometheus.MustNewConstMetric(c.withdrawalsRecentDesc, prometheus.GaugeValue, sc.count, sc.status)
		}
		ch <- prometheus.MustNewConstMetric(c.withdrawalsTruncatedDesc, prometheus.GaugeValue, boolToFloat(snap.withdrawalsTr))
	}

	if snap.invoicesOK {
		for _, sc := range snap.invoices {
			ch <- prometheus.MustNewConstMetric(c.invoicesRecentDesc, prometheus.GaugeValue, sc.count, sc.status)
		}
		ch <- prometheus.MustNewConstMetric(c.invoicesRecentPaidLateDesc, prometheus.GaugeValue, snap.invoicesLate)
		ch <- prometheus.MustNewConstMetric(c.invoicesTruncatedDesc, prometheus.GaugeValue, boolToFloat(snap.invoicesTr))
	}

	if snap.channelsOK {
		for _, sc := range snap.channels {
			ch <- prometheus.MustNewConstMetric(c.paymentChannelsDesc, prometheus.GaugeValue, sc.count, sc.status)
		}
		ch <- prometheus.MustNewConstMetric(c.paymentChannelsAcceptingDesc, prometheus.GaugeValue, snap.channelsAccept)
		ch <- prometheus.MustNewConstMetric(c.paymentChannelsTruncatedDesc, prometheus.GaugeValue, boolToFloat(snap.channelsTr))
	}
}

func parseBalances(items []paymos.Balance) ([]balanceSample, error) {
	seen := make(map[string]struct{}, len(items))
	result := make([]balanceSample, 0, len(items))
	for _, item := range items {
		asset := strings.TrimSpace(item.Currency)
		if asset == "" {
			return nil, errors.New("balance entry missing currency")
		}
		if _, dup := seen[asset]; dup {
			return nil, fmt.Errorf("duplicate balance entry for asset %q", asset)
		}
		seen[asset] = struct{}{}

		val, err := paymos.ParseDecimalFloat(item.Available)
		if err != nil {
			return nil, fmt.Errorf("invalid available balance for %s: %w", asset, err)
		}
		result = append(result, balanceSample{asset: asset, value: val})
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].asset < result[j].asset
	})
	return result, nil
}

func countWithdrawalStatuses(items []paymos.Withdrawal) []statusCount {
	counts := make(map[string]float64, len(paymos.AllWithdrawalStatuses))
	for _, s := range paymos.AllWithdrawalStatuses {
		counts[string(s)] = 0
	}
	for _, item := range items {
		status := string(item.Status)
		if status == "" {
			status = "unknown"
		}
		counts[status]++
	}
	return orderedStatusCounts(counts, withdrawalStatusOrder())
}

func countInvoiceStatuses(items []paymos.InvoiceListItem) ([]statusCount, int) {
	counts := make(map[string]float64, len(paymos.AllInvoiceStatuses))
	for _, s := range paymos.AllInvoiceStatuses {
		counts[string(s)] = 0
	}
	paidLate := 0
	for _, item := range items {
		status := string(item.Status)
		if status == "" {
			status = "unknown"
		}
		counts[status]++
		if item.PaidLateAt != nil {
			paidLate++
		}
	}
	return orderedStatusCounts(counts, invoiceStatusOrder()), paidLate
}

func countPaymentChannelStatuses(items []paymos.PaymentChannel) ([]statusCount, int) {
	counts := make(map[string]float64, len(paymos.AllPaymentChannelStatuses))
	for _, s := range paymos.AllPaymentChannelStatuses {
		counts[string(s)] = 0
	}
	accepting := 0
	for _, item := range items {
		status := string(item.Status)
		if status == "" {
			status = "unknown"
		}
		counts[status]++
		if item.IsAcceptingPayments {
			accepting++
		}
	}
	return orderedStatusCounts(counts, paymentChannelStatusOrder()), accepting
}

func orderedStatusCounts(counts map[string]float64, canonical []string) []statusCount {
	seen := make(map[string]struct{}, len(canonical))
	result := make([]statusCount, 0, len(counts))
	for _, status := range canonical {
		result = append(result, statusCount{status: status, count: counts[status]})
		seen[status] = struct{}{}
	}
	var extras []string
	for status := range counts {
		if _, ok := seen[status]; !ok {
			extras = append(extras, status)
		}
	}
	sort.Strings(extras)
	for _, status := range extras {
		result = append(result, statusCount{status: status, count: counts[status]})
	}
	return result
}

func withdrawalStatusOrder() []string {
	out := make([]string, len(paymos.AllWithdrawalStatuses))
	for i, s := range paymos.AllWithdrawalStatuses {
		out[i] = string(s)
	}
	return out
}

func invoiceStatusOrder() []string {
	out := make([]string, len(paymos.AllInvoiceStatuses))
	for i, s := range paymos.AllInvoiceStatuses {
		out[i] = string(s)
	}
	return out
}

func paymentChannelStatusOrder() []string {
	out := make([]string, len(paymos.AllPaymentChannelStatuses))
	for i, s := range paymos.AllPaymentChannelStatuses {
		out[i] = string(s)
	}
	return out
}

func boolToFloat(v bool) float64 {
	if v {
		return 1
	}
	return 0
}
