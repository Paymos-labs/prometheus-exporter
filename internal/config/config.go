package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	DefaultAPIURL              = "https://api.paymos.io"
	DefaultListenAddress       = ":9820"
	DefaultTelemetryPath       = "/metrics"
	DefaultScrapeTimeout       = 10 * time.Second
	DefaultScrapeCacheTTL      = 0 * time.Second
	DefaultSampleLimit         = 100
	DefaultLookback            = 24 * time.Hour
	DefaultMaxRetries          = 1
	DefaultMaxRequestsInFlight = 10
	DefaultLogFormat           = "text"

	MaxScrapeTimeout  = 5 * time.Minute
	MaxScrapeCacheTTL = 5 * time.Minute
	MaxSampleLimit    = 100
	MaxLookback       = 365 * 24 * time.Hour
	MaxRetriesLimit   = 3
	MaxInFlightLimit  = 1000
)

// Credentials holds a single Paymos Merchant API key/secret pair.
// Secrets are never exposed through String, GoString, or slog.LogValuer.
type Credentials struct {
	APIKey    string
	APISecret string
}

// Configured reports whether both key and secret are populated.
func (c Credentials) Configured() bool {
	return c.APIKey != "" && c.APISecret != ""
}

// MaskedKey returns a non-secret display prefix of the API key without exposing secret bytes.
func (c Credentials) MaskedKey() string {
	if c.APIKey == "" {
		return ""
	}
	for _, prefix := range []string{"pk_live_", "pk_test_", "rk_live_", "rk_test_", "pk_", "rk_"} {
		if strings.HasPrefix(c.APIKey, prefix) {
			return prefix + "****"
		}
	}
	return "****"
}

// String redacts credentials for safe formatting.
func (c Credentials) String() string {
	if !c.Configured() {
		return "<unconfigured>"
	}
	return fmt.Sprintf("key=%s secret=[REDACTED]", c.MaskedKey())
}

// GoString redacts credentials even for %#v formatting.
func (c Credentials) GoString() string {
	return "Credentials{" + c.String() + "}"
}

// LogValue implements slog.LogValuer so secrets never enter structured logs.
func (c Credentials) LogValue() slog.Value {
	if !c.Configured() {
		return slog.StringValue("unconfigured")
	}
	return slog.GroupValue(
		slog.String("api_key", c.MaskedKey()),
		slog.String("api_secret", "[REDACTED]"),
	)
}

// Config contains validated runtime settings for the Paymos Prometheus exporter.
type Config struct {
	APIURL                 string
	AllowInsecureHTTP      bool
	Payment                Credentials
	Payout                 Credentials
	ListenAddress          string
	TelemetryPath          string
	ScrapeTimeout          time.Duration
	ScrapeCacheTTL         time.Duration
	SampleLimit            int
	Lookback               time.Duration
	ProjectID              string
	MaxRetries             int
	MaxRequestsInFlight    int
	DisableExporterMetrics bool
	LogLevel               slog.Level
	LogFormat              string
	ShowVersion            bool
}

// String returns a redacted human-readable summary of Config.
func (c Config) String() string {
	return fmt.Sprintf(
		"Config{api_url=%q allow_insecure_http=%t payment=%s payout=%s listen=%q telemetry_path=%q scrape_timeout=%s scrape_cache_ttl=%s sample_limit=%d lookback=%s project_id=%q max_retries=%d max_requests_in_flight=%d disable_exporter_metrics=%t log_level=%s log_format=%q}",
		c.APIURL,
		c.AllowInsecureHTTP,
		c.Payment.String(),
		c.Payout.String(),
		c.ListenAddress,
		c.TelemetryPath,
		c.ScrapeTimeout,
		c.ScrapeCacheTTL,
		c.SampleLimit,
		c.Lookback,
		c.ProjectID,
		c.MaxRetries,
		c.MaxRequestsInFlight,
		c.DisableExporterMetrics,
		c.LogLevel.String(),
		c.LogFormat,
	)
}

// GoString ensures %#v never leaks secrets.
func (c Config) GoString() string {
	return c.String()
}

// LogValue implements slog.LogValuer with all API secrets redacted.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("api_url", c.APIURL),
		slog.Bool("allow_insecure_http", c.AllowInsecureHTTP),
		slog.Any("payment", c.Payment),
		slog.Any("payout", c.Payout),
		slog.String("listen_address", c.ListenAddress),
		slog.String("telemetry_path", c.TelemetryPath),
		slog.Duration("scrape_timeout", c.ScrapeTimeout),
		slog.Duration("scrape_cache_ttl", c.ScrapeCacheTTL),
		slog.Int("sample_limit", c.SampleLimit),
		slog.Duration("lookback", c.Lookback),
		slog.String("project_id", c.ProjectID),
		slog.Int("max_retries", c.MaxRetries),
		slog.Int("max_requests_in_flight", c.MaxRequestsInFlight),
		slog.Bool("disable_exporter_metrics", c.DisableExporterMetrics),
		slog.String("log_level", c.LogLevel.String()),
		slog.String("log_format", c.LogFormat),
	)
}

func defaultConfig() (Config, string) {
	return Config{
		APIURL:                 DefaultAPIURL,
		AllowInsecureHTTP:      false,
		ListenAddress:          DefaultListenAddress,
		TelemetryPath:          DefaultTelemetryPath,
		ScrapeTimeout:          DefaultScrapeTimeout,
		ScrapeCacheTTL:         DefaultScrapeCacheTTL,
		SampleLimit:            DefaultSampleLimit,
		Lookback:               DefaultLookback,
		MaxRetries:             DefaultMaxRetries,
		MaxRequestsInFlight:    DefaultMaxRequestsInFlight,
		DisableExporterMetrics: false,
		LogLevel:               slog.LevelInfo,
		LogFormat:              DefaultLogFormat,
	}, "info"
}

func newFlagSet(cfg *Config, logLevelStr *string, out io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("paymos-exporter", flag.ContinueOnError)
	fs.SetOutput(out)

	fs.StringVar(&cfg.APIURL, "api-url", cfg.APIURL, "Paymos Merchant API base URL (env: PAYMOS_API_URL)")
	fs.BoolVar(&cfg.AllowInsecureHTTP, "allow-insecure-http", cfg.AllowInsecureHTTP, "Allow plain HTTP for PAYMOS_API_URL (env: PAYMOS_ALLOW_INSECURE_HTTP)")
	fs.StringVar(&cfg.Payment.APIKey, "payment-api-key", cfg.Payment.APIKey, "Paymos Payment API key pk_* (env: PAYMOS_PAYMENT_API_KEY)")
	fs.StringVar(&cfg.Payment.APISecret, "payment-api-secret", cfg.Payment.APISecret, "Paymos Payment API secret (env: PAYMOS_PAYMENT_API_SECRET)")
	fs.StringVar(&cfg.Payout.APIKey, "payout-api-key", cfg.Payout.APIKey, "Paymos Payout API key rk_* (env: PAYMOS_PAYOUT_API_KEY)")
	fs.StringVar(&cfg.Payout.APISecret, "payout-api-secret", cfg.Payout.APISecret, "Paymos Payout API secret (env: PAYMOS_PAYOUT_API_SECRET)")
	fs.StringVar(&cfg.ListenAddress, "web.listen-address", cfg.ListenAddress, "Address on which to expose metrics and web interface (env: PAYMOS_LISTEN_ADDRESS)")
	fs.StringVar(&cfg.TelemetryPath, "web.telemetry-path", cfg.TelemetryPath, "Path under which to expose metrics (env: PAYMOS_TELEMETRY_PATH)")
	fs.DurationVar(&cfg.ScrapeTimeout, "scrape-timeout", cfg.ScrapeTimeout, "Maximum duration per Paymos API scrape (env: PAYMOS_SCRAPE_TIMEOUT)")
	fs.DurationVar(&cfg.ScrapeCacheTTL, "scrape-cache-ttl", cfg.ScrapeCacheTTL, "Optional minimum cache TTL between upstream scrapes (env: PAYMOS_SCRAPE_CACHE_TTL)")
	fs.IntVar(&cfg.SampleLimit, "sample-limit", cfg.SampleLimit, "Maximum items per list endpoint sample page, 1..100 (env: PAYMOS_SAMPLE_LIMIT)")
	fs.DurationVar(&cfg.Lookback, "lookback", cfg.Lookback, "Lookback window for invoices and withdrawals created_from filter; 0 disables (env: PAYMOS_LOOKBACK)")
	fs.StringVar(&cfg.ProjectID, "project-id", cfg.ProjectID, "Optional prj_* filter applied to invoices and payment channels (env: PAYMOS_PROJECT_ID)")
	fs.IntVar(&cfg.MaxRetries, "max-retries", cfg.MaxRetries, "Maximum GET retry attempts on 429/5xx/transport errors, 0..3 (env: PAYMOS_MAX_RETRIES)")
	fs.IntVar(&cfg.MaxRequestsInFlight, "web.max-requests", cfg.MaxRequestsInFlight, "Maximum number of parallel /metrics scrape requests (env: PAYMOS_MAX_REQUESTS_IN_FLIGHT)")
	fs.BoolVar(&cfg.DisableExporterMetrics, "web.disable-exporter-metrics", cfg.DisableExporterMetrics, "Exclude Go and process runtime metrics from /metrics (env: PAYMOS_DISABLE_EXPORTER_METRICS)")
	fs.StringVar(logLevelStr, "log.level", *logLevelStr, "Log level: debug, info, warn, error (env: PAYMOS_LOG_LEVEL)")
	fs.StringVar(&cfg.LogFormat, "log.format", cfg.LogFormat, "Log format: text or json (env: PAYMOS_LOG_FORMAT)")
	fs.BoolVar(&cfg.ShowVersion, "version", false, "Print version information and exit")

	return fs
}

// WriteUsage writes CLI flag documentation and defaults to w.
func WriteUsage(w io.Writer) {
	cfg, logLevelStr := defaultConfig()
	fs := newFlagSet(&cfg, &logLevelStr, w)
	fmt.Fprintln(w, "Usage: paymos-exporter [flags]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Flags (CLI flags override environment variables):")
	fs.PrintDefaults()
}

// Load parses CLI flags first (handling --help and --version immediately),
// then applies environment variables only for flags not explicitly supplied on the CLI.
func Load(args []string, getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}

	cfg, logLevelStr := defaultConfig()
	fs := newFlagSet(&cfg, &logLevelStr, io.Discard)

	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected positional arguments: %v", fs.Args())
	}

	if cfg.ShowVersion {
		return cfg, nil
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})

	applyEnvString := func(flagName, envName string, dst *string) {
		if visited[flagName] {
			return
		}
		if raw := getenv(envName); raw != "" {
			*dst = raw
		}
	}
	applyEnvBool := func(flagName, envName string, dst *bool) error {
		if visited[flagName] {
			return nil
		}
		raw := strings.TrimSpace(getenv(envName))
		if raw == "" {
			return nil
		}
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("invalid boolean for %s: %w", envName, err)
		}
		*dst = v
		return nil
	}
	applyEnvDuration := func(flagName, envName string, dst *time.Duration) error {
		if visited[flagName] {
			return nil
		}
		raw := strings.TrimSpace(getenv(envName))
		if raw == "" {
			return nil
		}
		v, err := time.ParseDuration(raw)
		if err != nil {
			return fmt.Errorf("invalid duration for %s: %w", envName, err)
		}
		*dst = v
		return nil
	}
	applyEnvInt := func(flagName, envName string, dst *int) error {
		if visited[flagName] {
			return nil
		}
		raw := strings.TrimSpace(getenv(envName))
		if raw == "" {
			return nil
		}
		v, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("invalid integer for %s: %w", envName, err)
		}
		*dst = v
		return nil
	}

	applyEnvString("api-url", "PAYMOS_API_URL", &cfg.APIURL)
	if err := applyEnvBool("allow-insecure-http", "PAYMOS_ALLOW_INSECURE_HTTP", &cfg.AllowInsecureHTTP); err != nil {
		return Config{}, err
	}
	applyEnvString("payment-api-key", "PAYMOS_PAYMENT_API_KEY", &cfg.Payment.APIKey)
	applyEnvString("payment-api-secret", "PAYMOS_PAYMENT_API_SECRET", &cfg.Payment.APISecret)
	applyEnvString("payout-api-key", "PAYMOS_PAYOUT_API_KEY", &cfg.Payout.APIKey)
	applyEnvString("payout-api-secret", "PAYMOS_PAYOUT_API_SECRET", &cfg.Payout.APISecret)
	applyEnvString("web.listen-address", "PAYMOS_LISTEN_ADDRESS", &cfg.ListenAddress)
	applyEnvString("web.telemetry-path", "PAYMOS_TELEMETRY_PATH", &cfg.TelemetryPath)
	if err := applyEnvDuration("scrape-timeout", "PAYMOS_SCRAPE_TIMEOUT", &cfg.ScrapeTimeout); err != nil {
		return Config{}, err
	}
	if err := applyEnvDuration("scrape-cache-ttl", "PAYMOS_SCRAPE_CACHE_TTL", &cfg.ScrapeCacheTTL); err != nil {
		return Config{}, err
	}
	if err := applyEnvInt("sample-limit", "PAYMOS_SAMPLE_LIMIT", &cfg.SampleLimit); err != nil {
		return Config{}, err
	}
	if err := applyEnvDuration("lookback", "PAYMOS_LOOKBACK", &cfg.Lookback); err != nil {
		return Config{}, err
	}
	applyEnvString("project-id", "PAYMOS_PROJECT_ID", &cfg.ProjectID)
	if err := applyEnvInt("max-retries", "PAYMOS_MAX_RETRIES", &cfg.MaxRetries); err != nil {
		return Config{}, err
	}
	if err := applyEnvInt("web.max-requests", "PAYMOS_MAX_REQUESTS_IN_FLIGHT", &cfg.MaxRequestsInFlight); err != nil {
		return Config{}, err
	}
	if err := applyEnvBool("web.disable-exporter-metrics", "PAYMOS_DISABLE_EXPORTER_METRICS", &cfg.DisableExporterMetrics); err != nil {
		return Config{}, err
	}
	applyEnvString("log.level", "PAYMOS_LOG_LEVEL", &logLevelStr)
	applyEnvString("log.format", "PAYMOS_LOG_FORMAT", &cfg.LogFormat)

	level, err := parseLogLevel(logLevelStr)
	if err != nil {
		return Config{}, err
	}
	cfg.LogLevel = level

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Validate enforces all security and operational invariants on Config.
func (c *Config) Validate() error {
	normalizedURL, err := validateAPIURL(c.APIURL, c.AllowInsecureHTTP)
	if err != nil {
		return err
	}
	c.APIURL = normalizedURL

	if err := validateCredentialPair("payment", "PAYMOS_PAYMENT_API_KEY", "PAYMOS_PAYMENT_API_SECRET", "pk_", "rk_", c.Payment); err != nil {
		return err
	}
	if err := validateCredentialPair("payout", "PAYMOS_PAYOUT_API_KEY", "PAYMOS_PAYOUT_API_SECRET", "rk_", "pk_", c.Payout); err != nil {
		return err
	}
	if !c.Payment.Configured() && !c.Payout.Configured() {
		return errors.New("at least one Paymos credential pair must be configured: Payment (PAYMOS_PAYMENT_API_KEY + PAYMOS_PAYMENT_API_SECRET) and/or Payout (PAYMOS_PAYOUT_API_KEY + PAYMOS_PAYOUT_API_SECRET)")
	}

	if err := validateListenAddress(c.ListenAddress); err != nil {
		return err
	}
	if err := validateTelemetryPath(c.TelemetryPath); err != nil {
		return err
	}

	if c.ScrapeTimeout <= 0 || c.ScrapeTimeout > MaxScrapeTimeout {
		return fmt.Errorf("scrape timeout must be > 0 and <= %s, got %s", MaxScrapeTimeout, c.ScrapeTimeout)
	}
	if c.ScrapeCacheTTL < 0 || c.ScrapeCacheTTL > MaxScrapeCacheTTL {
		return fmt.Errorf("scrape cache TTL must be >= 0 and <= %s, got %s", MaxScrapeCacheTTL, c.ScrapeCacheTTL)
	}
	if c.SampleLimit < 1 || c.SampleLimit > MaxSampleLimit {
		return fmt.Errorf("sample limit must be between 1 and %d, got %d", MaxSampleLimit, c.SampleLimit)
	}
	if c.Lookback < 0 || c.Lookback > MaxLookback {
		return fmt.Errorf("lookback must be >= 0 and <= %s, got %s", MaxLookback, c.Lookback)
	}
	if c.ProjectID != "" {
		if hasControlOrSpace(c.ProjectID) || !strings.HasPrefix(c.ProjectID, "prj_") || len(c.ProjectID) <= len("prj_") || len(c.ProjectID) > 64 {
			return errors.New("project-id must be a valid Paymos project identifier starting with prj_")
		}
	}
	if c.MaxRetries < 0 || c.MaxRetries > MaxRetriesLimit {
		return fmt.Errorf("max retries must be between 0 and %d, got %d", MaxRetriesLimit, c.MaxRetries)
	}
	if c.MaxRequestsInFlight < 1 || c.MaxRequestsInFlight > MaxInFlightLimit {
		return fmt.Errorf("max requests in flight must be between 1 and %d, got %d", MaxInFlightLimit, c.MaxRequestsInFlight)
	}

	c.LogFormat = strings.ToLower(strings.TrimSpace(c.LogFormat))
	if c.LogFormat != "text" && c.LogFormat != "json" {
		return fmt.Errorf("log format must be text or json, got %q", c.LogFormat)
	}
	return nil
}

func validateAPIURL(raw string, allowInsecureHTTP bool) (string, error) {
	if raw == "" {
		return "", errors.New("PAYMOS_API_URL is required")
	}
	if hasControlOrSpace(raw) {
		return "", errors.New("PAYMOS_API_URL must not contain whitespace or control characters")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid PAYMOS_API_URL: %w", err)
	}
	if parsed.User != nil {
		return "", errors.New("PAYMOS_API_URL must not contain embedded userinfo or credentials")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return "", errors.New("PAYMOS_API_URL must not contain a query string")
	}
	if parsed.Fragment != "" || parsed.RawFragment != "" {
		return "", errors.New("PAYMOS_API_URL must not contain a fragment")
	}
	if parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New("PAYMOS_API_URL must specify a valid host")
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "https":
	case "http":
		if !allowInsecureHTTP {
			return "", errors.New("PAYMOS_API_URL must use https (pass --allow-insecure-http to permit plain http)")
		}
	default:
		return "", fmt.Errorf("PAYMOS_API_URL scheme must be https, got %q", parsed.Scheme)
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return "", errors.New("PAYMOS_API_URL must be an origin without a path (for example https://api.paymos.io)")
	}
	return strings.TrimRight(scheme+"://"+parsed.Host, "/"), nil
}

func validateCredentialPair(kind, keyEnv, secretEnv, requiredPrefix, swappedPrefix string, creds Credentials) error {
	keyBlank := strings.TrimSpace(creds.APIKey) == ""
	secretBlank := strings.TrimSpace(creds.APISecret) == ""
	if creds.APIKey != "" && keyBlank {
		return fmt.Errorf("%s must not be whitespace-only", keyEnv)
	}
	if creds.APISecret != "" && secretBlank {
		return fmt.Errorf("%s must not be whitespace-only", secretEnv)
	}
	if keyBlank != secretBlank {
		return fmt.Errorf("incomplete %s credentials: %s and %s must both be set or both be empty", kind, keyEnv, secretEnv)
	}
	if !keyBlank {
		if hasControlOrSpace(creds.APIKey) {
			return fmt.Errorf("%s must not contain whitespace or control characters", keyEnv)
		}
		if strings.ContainsRune(creds.APIKey, ':') {
			return fmt.Errorf("%s must not contain ':'", keyEnv)
		}
		if strings.HasPrefix(creds.APIKey, swappedPrefix) {
			return fmt.Errorf("%s has prefix %s; use the matching credential variable instead", keyEnv, swappedPrefix)
		}
		if !strings.HasPrefix(creds.APIKey, requiredPrefix) || len(creds.APIKey) <= len(requiredPrefix) {
			return fmt.Errorf("%s must start with %s", keyEnv, requiredPrefix)
		}
		if hasControlChar(creds.APISecret) {
			return fmt.Errorf("%s must not contain control characters", secretEnv)
		}
	}
	return nil
}

func validateListenAddress(addr string) error {
	if addr == "" || hasControlOrSpace(addr) {
		return errors.New("listen address must be a valid host:port (for example :9820 or 127.0.0.1:9820)")
	}
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("invalid listen port in %q: must be 0..65535", addr)
	}
	return nil
}

func validateTelemetryPath(p string) error {
	if p == "" || !strings.HasPrefix(p, "/") {
		return fmt.Errorf("telemetry path must start with '/': %q", p)
	}
	if hasControlOrSpace(p) || strings.ContainsAny(p, "?#{}\\") || strings.Contains(p, "//") {
		return fmt.Errorf("telemetry path %q contains disallowed characters or segments", p)
	}
	cleaned := path.Clean(p)
	if p != cleaned {
		return fmt.Errorf("telemetry path %q must be canonical (expected %q)", p, cleaned)
	}
	if cleaned == "/" || cleaned == "/healthz" {
		return fmt.Errorf("telemetry path %q conflicts with built-in routes '/' and '/healthz'", p)
	}
	return nil
}

func parseLogLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("invalid log level %q: expected debug, info, warn, or error", raw)
	}
}

func hasControlOrSpace(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return true
		}
	}
	return false
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}
