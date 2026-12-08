package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadValidation(t *testing.T) {
	t.Run("valid payment and payout from env", func(t *testing.T) {
		cfg, err := Load(nil, envMap(map[string]string{
			"PAYMOS_PAYMENT_API_KEY":    "pk_live_1234567890",
			"PAYMOS_PAYMENT_API_SECRET": "sk_live_payment_secret",
			"PAYMOS_PAYOUT_API_KEY":     "rk_live_0987654321",
			"PAYMOS_PAYOUT_API_SECRET":  "sk_live_payout_secret",
			"PAYMOS_API_URL":            "https://api.paymos.io/",
			"PAYMOS_PROJECT_ID":         "prj_123abc",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.APIURL != "https://api.paymos.io" {
			t.Fatalf("expected trimmed APIURL, got %q", cfg.APIURL)
		}
		if !cfg.Payment.Configured() || !cfg.Payout.Configured() {
			t.Fatal("expected both credential pairs configured")
		}
		if cfg.ListenAddress != DefaultListenAddress || cfg.TelemetryPath != DefaultTelemetryPath {
			t.Fatalf("unexpected defaults: listen=%q path=%q", cfg.ListenAddress, cfg.TelemetryPath)
		}
	})

	t.Run("CLI flags override env including malformed ignored env vars", func(t *testing.T) {
		cfg, err := Load([]string{
			"--api-url=http://127.0.0.1:8080",
			"--allow-insecure-http",
			"--payment-api-key=pk_test_cli",
			"--payment-api-secret=sk_test_cli",
			"--web.listen-address=127.0.0.1:9999",
			"--web.telemetry-path=/custom-metrics",
			"--scrape-timeout=5s",
			"--scrape-cache-ttl=3s",
			"--sample-limit=50",
			"--lookback=0s",
			"--log.level=debug",
			"--log.format=json",
		}, envMap(map[string]string{
			"PAYMOS_API_URL":             "https://api.paymos.io",
			"PAYMOS_SCRAPE_TIMEOUT":      "not-a-duration",
			"PAYMOS_SAMPLE_LIMIT":        "not-an-int",
			"PAYMOS_ALLOW_INSECURE_HTTP": "not-a-bool",
		}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if cfg.APIURL != "http://127.0.0.1:8080" || !cfg.AllowInsecureHTTP {
			t.Fatalf("unexpected API URL settings: %+v", cfg)
		}
		if cfg.ListenAddress != "127.0.0.1:9999" || cfg.TelemetryPath != "/custom-metrics" {
			t.Fatalf("unexpected web settings: %+v", cfg)
		}
		if cfg.ScrapeTimeout != 5*time.Second || cfg.ScrapeCacheTTL != 3*time.Second || cfg.SampleLimit != 50 || cfg.Lookback != 0 {
			t.Fatalf("unexpected scrape settings: %+v", cfg)
		}
		if cfg.LogLevel != slog.LevelDebug || cfg.LogFormat != "json" {
			t.Fatalf("unexpected log settings: level=%v format=%q", cfg.LogLevel, cfg.LogFormat)
		}
	})

	t.Run("version flag works without credentials or valid env vars", func(t *testing.T) {
		cfg, err := Load([]string{"--version"}, envMap(map[string]string{
			"PAYMOS_SAMPLE_LIMIT": "broken",
		}))
		if err != nil {
			t.Fatalf("unexpected error for --version: %v", err)
		}
		if !cfg.ShowVersion {
			t.Fatal("expected ShowVersion=true")
		}
	})

	t.Run("help flag returns flag.ErrHelp even with broken env", func(t *testing.T) {
		_, err := Load([]string{"--help"}, envMap(map[string]string{
			"PAYMOS_SCRAPE_TIMEOUT": "broken",
		}))
		if !errors.Is(err, flag.ErrHelp) {
			t.Fatalf("expected flag.ErrHelp, got %v", err)
		}
		var usage bytes.Buffer
		WriteUsage(&usage)
		if !strings.Contains(usage.String(), "Usage: paymos-exporter") || !strings.Contains(usage.String(), "web.listen-address") {
			t.Fatalf("unexpected usage text: %s", usage.String())
		}
	})

	cases := []struct {
		name    string
		args    []string
		env     map[string]string
		wantErr string
	}{
		{
			name:    "missing all credentials fails closed",
			env:     map[string]string{},
			wantErr: "at least one Paymos credential pair",
		},
		{
			name: "half-configured payment key without secret",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY": "pk_live_123",
			},
			wantErr: "incomplete payment credentials",
		},
		{
			name: "half-configured payment secret without key",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
			},
			wantErr: "incomplete payment credentials",
		},
		{
			name: "half-configured payout key without secret",
			env: map[string]string{
				"PAYMOS_PAYOUT_API_KEY": "rk_live_123",
			},
			wantErr: "incomplete payout credentials",
		},
		{
			name: "half-configured payout secret without key",
			env: map[string]string{
				"PAYMOS_PAYOUT_API_SECRET": "sk_live_123",
			},
			wantErr: "incomplete payout credentials",
		},
		{
			name: "swapped rk key in payment",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "rk_live_wrong",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_secret",
			},
			wantErr: "prefix rk_",
		},
		{
			name: "swapped pk key in payout",
			env: map[string]string{
				"PAYMOS_PAYOUT_API_KEY":    "pk_live_wrong",
				"PAYMOS_PAYOUT_API_SECRET": "sk_live_secret",
			},
			wantErr: "prefix pk_",
		},
		{
			name: "secret accidentally placed in payment api key",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "sk_live_not_a_key",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_secret",
			},
			wantErr: "must start with pk_",
		},
		{
			name: "secret accidentally placed in payout api key",
			env: map[string]string{
				"PAYMOS_PAYOUT_API_KEY":    "sk_live_not_a_key",
				"PAYMOS_PAYOUT_API_SECRET": "sk_live_secret",
			},
			wantErr: "must start with rk_",
		},
		{
			name: "colon in payment api key rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_abc:def",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_secret",
			},
			wantErr: "must not contain ':'",
		},
		{
			name: "colon in payout api key rejected",
			env: map[string]string{
				"PAYMOS_PAYOUT_API_KEY":    "rk_live_abc:def",
				"PAYMOS_PAYOUT_API_SECRET": "sk_live_secret",
			},
			wantErr: "must not contain ':'",
		},
		{
			name: "control character in secret rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_\n123",
			},
			wantErr: "control characters",
		},
		{
			name: "plain http rejected by default",
			env: map[string]string{
				"PAYMOS_API_URL":            "http://api.paymos.io",
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
			},
			wantErr: "must use https",
		},
		{
			name: "ftp scheme rejected even with allow-insecure-http",
			args: []string{"--allow-insecure-http"},
			env: map[string]string{
				"PAYMOS_API_URL":            "ftp://api.paymos.io",
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
			},
			wantErr: "scheme must be https",
		},
		{
			name: "embedded userinfo rejected",
			env: map[string]string{
				"PAYMOS_API_URL":            "https://user:pass@api.paymos.io",
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
			},
			wantErr: "userinfo",
		},
		{
			name: "query string in API URL rejected",
			env: map[string]string{
				"PAYMOS_API_URL":            "https://api.paymos.io?foo=bar",
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
			},
			wantErr: "query string",
		},
		{
			name: "fragment in API URL rejected",
			env: map[string]string{
				"PAYMOS_API_URL":            "https://api.paymos.io#section",
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
			},
			wantErr: "fragment",
		},
		{
			name: "path in API URL rejected",
			env: map[string]string{
				"PAYMOS_API_URL":            "https://api.paymos.io/v1",
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
			},
			wantErr: "origin without a path",
		},
		{
			name: "zero scrape timeout rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_SCRAPE_TIMEOUT":     "0s",
			},
			wantErr: "scrape timeout",
		},
		{
			name: "negative scrape cache TTL rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_SCRAPE_CACHE_TTL":   "-1s",
			},
			wantErr: "scrape cache TTL",
		},
		{
			name: "sample limit above API max 100 rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_SAMPLE_LIMIT":       "101",
			},
			wantErr: "sample limit",
		},
		{
			name: "invalid listen address rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_LISTEN_ADDRESS":     "not-a-hostport",
			},
			wantErr: "invalid listen address",
		},
		{
			name: "out-of-range listen port rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_LISTEN_ADDRESS":     ":70000",
			},
			wantErr: "invalid listen port",
		},
		{
			name: "telemetry path conflicting with healthz rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_TELEMETRY_PATH":     "/healthz",
			},
			wantErr: "conflicts",
		},
		{
			name: "telemetry path with braces rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_TELEMETRY_PATH":     "/metrics/{id}",
			},
			wantErr: "disallowed characters",
		},
		{
			name: "telemetry path with backslash rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_TELEMETRY_PATH":     `/metrics\foo`,
			},
			wantErr: "disallowed characters",
		},
		{
			name: "telemetry path with double slash rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_TELEMETRY_PATH":     "//metrics",
			},
			wantErr: "disallowed characters",
		},
		{
			name: "telemetry path non-canonical trailing slash rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_TELEMETRY_PATH":     "/metrics/",
			},
			wantErr: "must be canonical",
		},
		{
			name: "telemetry path dot-dot traversal rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_TELEMETRY_PATH":     "/a/../healthz",
			},
			wantErr: "must be canonical",
		},
		{
			name: "invalid project id rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_PROJECT_ID":         "invalid_project",
			},
			wantErr: "prj_",
		},
		{
			name: "invalid log format rejected",
			env: map[string]string{
				"PAYMOS_PAYMENT_API_KEY":    "pk_live_123",
				"PAYMOS_PAYMENT_API_SECRET": "sk_live_123",
				"PAYMOS_LOG_FORMAT":         "xml",
			},
			wantErr: "log format",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(tc.args, envMap(tc.env))
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error mismatch: got %q, want substring %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestMaskedKeyAndConfigNeverLeaksSecrets(t *testing.T) {
	maskCases := []struct {
		key  string
		want string
	}{
		{"", ""},
		{"pk_live_abcdefgh1234", "pk_live_****"},
		{"pk_test_abcdefgh1234", "pk_test_****"},
		{"rk_live_abcdefgh1234", "rk_live_****"},
		{"rk_test_abcdefgh1234", "rk_test_****"},
		{"pk_custom", "pk_****"},
		{"rk_custom", "rk_****"},
		{"ключ_секрет", "****"},
	}
	for _, tc := range maskCases {
		if got := (Credentials{APIKey: tc.key}).MaskedKey(); got != tc.want {
			t.Fatalf("MaskedKey(%q) = %q, want %q", tc.key, got, tc.want)
		}
	}

	const (
		paymentSecret = "sk_live_super_secret_payment_value"
		payoutSecret  = "sk_live_super_secret_payout_value"
	)
	cfg, err := Load(nil, envMap(map[string]string{
		"PAYMOS_PAYMENT_API_KEY":    "pk_live_1234567890",
		"PAYMOS_PAYMENT_API_SECRET": paymentSecret,
		"PAYMOS_PAYOUT_API_KEY":     "rk_live_0987654321",
		"PAYMOS_PAYOUT_API_SECRET":  payoutSecret,
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	logger.Info("config check", "config", cfg)

	outputs := []string{
		cfg.String(),
		fmt.Sprintf("%#v", cfg),
		cfg.Payment.String(),
		cfg.Payout.GoString(),
		buf.String(),
	}
	for i, out := range outputs {
		if strings.Contains(out, paymentSecret) || strings.Contains(out, payoutSecret) {
			t.Fatalf("output %d leaked API secret: %s", i, out)
		}
		if strings.Contains(out, "1234567890") || strings.Contains(out, "0987654321") {
			t.Fatalf("output %d leaked API key suffix: %s", i, out)
		}
		if !strings.Contains(out, "[REDACTED]") {
			t.Fatalf("output %d expected [REDACTED] marker: %s", i, out)
		}
	}
}
