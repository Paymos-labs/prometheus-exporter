package paymos

import (
	"crypto/sha256"
	"encoding/hex"
	"math"
	"testing"
)

// TestConformanceSigningVectors pins all canonical request signing vectors from
// Paymos SDK conformance contract (schema 1).
func TestConformanceSigningVectors(t *testing.T) {
	t.Run("post_signing", func(t *testing.T) {
		const (
			apiKey        = "pk_test_key"
			apiSecret     = "sk_test_secret"
			timestamp     = "1700000000"
			method        = "POST"
			path          = "/v1/invoices"
			query         = ""
			body          = `{"amount":"10.00"}`
			wantBodyHash  = "e9eb495accbce2a0e95bbe079b9f9e42ccae20371c1516e3ed3036d2a787cf53"
			wantSignature = "AS+pbf8GlSGee9Oh5XhpasBpXB488AGEoqjDMx+dwak="
			wantAuth      = "HMAC-SHA256 pk_test_key:AS+pbf8GlSGee9Oh5XhpasBpXB488AGEoqjDMx+dwak="
		)

		sum := sha256.Sum256([]byte(body))
		if gotHash := hex.EncodeToString(sum[:]); gotHash != wantBodyHash {
			t.Fatalf("body sha256 mismatch: got %q, want %q", gotHash, wantBodyHash)
		}

		sts := StringToSign(timestamp, method, path, query, []byte(body))
		if gotSig := Sign(apiSecret, sts); gotSig != wantSignature {
			t.Fatalf("signature mismatch: got %q, want %q", gotSig, wantSignature)
		}

		if gotAuth := AuthorizationHeader(apiKey, apiSecret, timestamp, method, path, query, []byte(body)); gotAuth != wantAuth {
			t.Fatalf("authorization mismatch: got %q, want %q", gotAuth, wantAuth)
		}
	})

	t.Run("post_empty_body_signing", func(t *testing.T) {
		const (
			apiKey        = "pk_test_key"
			apiSecret     = "sk_test_secret"
			timestamp     = "1700000000"
			method        = "POST"
			path          = "/v1/invoices/inv_74BPZFhr9qy9Uz2fbRkdJX/cancel"
			query         = ""
			wantSignature = "3vOr/bIyVDPQWapX33E1H5tdzAseP+orHIX0q/HNuR8="
			wantAuth      = "HMAC-SHA256 pk_test_key:3vOr/bIyVDPQWapX33E1H5tdzAseP+orHIX0q/HNuR8="
		)

		sts := StringToSign(timestamp, method, path, query, nil)
		wantSTS := "1700000000\nPOST\n/v1/invoices/inv_74BPZFhr9qy9Uz2fbRkdJX/cancel\n\n"
		if sts != wantSTS {
			t.Fatalf("string-to-sign mismatch: got %q, want %q", sts, wantSTS)
		}

		if gotSig := Sign(apiSecret, sts); gotSig != wantSignature {
			t.Fatalf("signature mismatch: got %q, want %q", gotSig, wantSignature)
		}

		if gotAuth := AuthorizationHeader(apiKey, apiSecret, timestamp, method, path, query, []byte("")); gotAuth != wantAuth {
			t.Fatalf("authorization mismatch: got %q, want %q", gotAuth, wantAuth)
		}
	})

	t.Run("get_query_signing", func(t *testing.T) {
		const (
			apiKey        = "pk_test_key"
			apiSecret     = "sk_test_secret"
			timestamp     = "1700000000"
			method        = "GET"
			path          = "/v1/invoices"
			wantQuery     = "?limit=50&project_id=prj%2Fa&status=paid&status=paid_over"
			wantSignature = "O8M5GGSzzJAgj5w1jDViIWS4njJvohvnZi7+twuG+e0="
		)

		projectID := "prj/a"
		gotQuery, err := BuildQuery(InvoiceListParams{
			Limit:     50,
			ProjectID: &projectID,
			Status:    []InvoiceStatus{InvoicePaidOver, InvoicePaid},
		})
		if err != nil {
			t.Fatalf("BuildQuery returned error: %v", err)
		}
		if gotQuery != wantQuery {
			t.Fatalf("query mismatch: got %q, want %q", gotQuery, wantQuery)
		}

		gotMapQuery, err := BuildQuery(map[string]any{
			"status":     []string{"paid_over", "paid"},
			"project_id": "prj/a",
			"limit":      50,
		})
		if err != nil || gotMapQuery != wantQuery {
			t.Fatalf("map BuildQuery mismatch: got %q, err=%v", gotMapQuery, err)
		}

		sts := StringToSign(timestamp, method, path, gotQuery, nil)
		if gotSig := Sign(apiSecret, sts); gotSig != wantSignature {
			t.Fatalf("GET signature mismatch: got %q, want %q", gotSig, wantSignature)
		}

		wantAuth := "HMAC-SHA256 " + apiKey + ":" + wantSignature
		if gotAuth := AuthorizationHeader(apiKey, apiSecret, timestamp, method, path, gotQuery, nil); gotAuth != wantAuth {
			t.Fatalf("GET authorization mismatch: got %q, want %q", gotAuth, wantAuth)
		}
	})
}

func TestBuildQueryRFC3986SpacesAndEmpty(t *testing.T) {
	q, err := BuildQuery(InvoiceListParams{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if q != "" {
		t.Fatalf("expected empty query, got %q", q)
	}

	ext := "order 42/a"
	q, err = BuildQuery(InvoiceListParams{ExternalOrderID: &ext, Limit: 25})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := "?external_order_id=order%2042%2Fa&limit=25"; q != want {
		t.Fatalf("query mismatch: got %q, want %q", q, want)
	}
}

func TestParseDecimalFloat(t *testing.T) {
	valid := []struct {
		raw  string
		want float64
	}{
		{"0", 0},
		{"0.00", 0},
		{"1234.56", 1234.56},
		{"0.000001", 0.000001},
		{"-12.50", -12.50},
		{"999999999.123456", 999999999.123456},
	}
	for _, tc := range valid {
		got, err := ParseDecimalFloat(tc.raw)
		if err != nil {
			t.Fatalf("ParseDecimalFloat(%q) returned unexpected error: %v", tc.raw, err)
		}
		if math.Abs(got-tc.want) > 1e-12 {
			t.Fatalf("ParseDecimalFloat(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}

	invalid := []string{
		"",
		" ",
		" 10.00",
		"10.00 ",
		"NaN",
		"nan",
		"Inf",
		"+Inf",
		"-Inf",
		"Infinity",
		"1e10",
		"1e400",
		"1_000.00",
		"+10.00",
		"10.",
		".5",
		"-",
		"-.",
		"abc",
		"0x10",
	}
	for _, raw := range invalid {
		if got, err := ParseDecimalFloat(raw); err == nil {
			t.Fatalf("ParseDecimalFloat(%q) unexpectedly succeeded with %v", raw, got)
		}
	}
}
