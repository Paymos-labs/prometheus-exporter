package paymos

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxErrorDetailRunes = 256

// ProblemError represents one field-level validation detail inside a Problem Details payload.
type ProblemError struct {
	Code    string  `json:"code"`
	Field   *string `json:"field"`
	Message string  `json:"message"`
}

// Problem represents an RFC 9457 / Paymos Problem Details error response.
type Problem struct {
	Type   string         `json:"type"`
	Title  string         `json:"title"`
	Status int            `json:"status"`
	Detail string         `json:"detail"`
	Code   string         `json:"code"`
	Field  *string        `json:"field"`
	Errors []ProblemError `json:"errors"`
}

// APIError is returned for any non-2xx Paymos Merchant API response.
type APIError struct {
	Status  int
	Body    []byte
	Header  http.Header
	Problem Problem
}

// Error formats a concise, log-safe description without exposing credentials or splitting UTF-8 runes.
func (e *APIError) Error() string {
	detail := strings.TrimSpace(e.Problem.Detail)
	if detail == "" {
		detail = strings.TrimSpace(e.Problem.Code)
	}
	if detail == "" {
		detail = truncateRunes(strings.TrimSpace(string(e.Body)), maxErrorDetailRunes)
	}
	if detail == "" {
		detail = http.StatusText(e.Status)
	}
	return fmt.Sprintf("Paymos API %d (%s): %s", e.Status, e.Kind(), detail)
}

// Code returns the authoritative top-level Paymos error code when present.
func (e *APIError) Code() string {
	return e.Problem.Code
}

// Kind classifies the HTTP status per the Paymos SDK conformance contract.
func (e *APIError) Kind() string {
	switch e.Status {
	case http.StatusBadRequest:
		return "validation"
	case http.StatusUnauthorized:
		return "authentication"
	case http.StatusForbidden:
		return "permission"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusGone:
		return "gone"
	case http.StatusTooManyRequests:
		return "rate_limit"
	case http.StatusServiceUnavailable:
		return "unavailable"
	default:
		if e.Status >= 500 {
			return "server"
		}
		return "api"
	}
}

// RetryAfter parses the HTTP Retry-After header if present.
func (e *APIError) RetryAfter() (time.Duration, bool) {
	return parseRetryAfter(e.Header.Get("Retry-After"))
}

func newAPIError(status int, body []byte, header http.Header) *APIError {
	errVal := &APIError{
		Status: status,
		Body:   append([]byte(nil), body...),
		Header: header.Clone(),
	}
	var wire struct {
		Type   *string        `json:"type"`
		Title  *string        `json:"title"`
		Status *int           `json:"status"`
		Detail *string        `json:"detail"`
		Code   *string        `json:"code"`
		Field  *string        `json:"field"`
		Errors []ProblemError `json:"errors"`
	}
	if json.Unmarshal(body, &wire) == nil &&
		wire.Status != nil && *wire.Status == status &&
		wire.Type != nil && wire.Title != nil && wire.Detail != nil && wire.Code != nil {
		errVal.Problem = Problem{
			Type:   *wire.Type,
			Title:  *wire.Title,
			Status: *wire.Status,
			Detail: *wire.Detail,
			Code:   *wire.Code,
			Field:  wire.Field,
			Errors: wire.Errors,
		}
	}
	return errVal
}

func parseRetryAfter(value string) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if isASCIIDigits(value) {
		seconds, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			// Overflowing uint64 means an enormous delay; cap safely at math.MaxInt64.
			return time.Duration(math.MaxInt64), true
		}
		const maxSeconds = uint64(math.MaxInt64) / uint64(time.Second)
		if seconds >= maxSeconds {
			return time.Duration(math.MaxInt64), true
		}
		return time.Duration(seconds) * time.Second, true
	}
	date, err := http.ParseTime(value)
	if err != nil {
		return 0, false
	}
	delay := time.Until(date)
	if delay < 0 {
		delay = 0
	}
	return delay, true
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i] + "..."
		}
		count++
	}
	return s
}
