package paymos

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// InvoiceStatus enumerates canonical invoice statuses returned by GET /v1/invoices.
type InvoiceStatus string

const (
	InvoiceAwaitingClient   InvoiceStatus = "awaiting_client"
	InvoiceAwaitingPayment  InvoiceStatus = "awaiting_payment"
	InvoiceConfirming       InvoiceStatus = "confirming"
	InvoiceUnderpaidWaiting InvoiceStatus = "underpaid_waiting"
	InvoicePaid             InvoiceStatus = "paid"
	InvoicePaidOver         InvoiceStatus = "paid_over"
	InvoiceUnderpaid        InvoiceStatus = "underpaid"
	InvoiceExpired          InvoiceStatus = "expired"
	InvoiceCancelled        InvoiceStatus = "cancelled"
)

// AllInvoiceStatuses lists every canonical Paymos invoice status in stable order.
var AllInvoiceStatuses = []InvoiceStatus{
	InvoiceAwaitingClient,
	InvoiceAwaitingPayment,
	InvoiceConfirming,
	InvoiceUnderpaidWaiting,
	InvoicePaid,
	InvoicePaidOver,
	InvoiceUnderpaid,
	InvoiceExpired,
	InvoiceCancelled,
}

// WithdrawalStatus enumerates canonical withdrawal statuses returned by GET /v1/withdrawals.
type WithdrawalStatus string

const (
	WithdrawalCreated       WithdrawalStatus = "created"
	WithdrawalPendingReview WithdrawalStatus = "pending_review"
	WithdrawalSigned        WithdrawalStatus = "signed"
	WithdrawalCancelling    WithdrawalStatus = "cancelling"
	WithdrawalCompleted     WithdrawalStatus = "completed"
	WithdrawalFailed        WithdrawalStatus = "failed"
	WithdrawalCancelled     WithdrawalStatus = "cancelled"
)

// AllWithdrawalStatuses lists every canonical Paymos withdrawal status in stable order.
var AllWithdrawalStatuses = []WithdrawalStatus{
	WithdrawalCreated,
	WithdrawalPendingReview,
	WithdrawalSigned,
	WithdrawalCancelling,
	WithdrawalCompleted,
	WithdrawalFailed,
	WithdrawalCancelled,
}

// PaymentChannelStatus enumerates canonical statuses returned by GET /v1/payment-channels.
type PaymentChannelStatus string

const (
	PaymentChannelActive       PaymentChannelStatus = "active"
	PaymentChannelBlocked      PaymentChannelStatus = "blocked"
	PaymentChannelProvisioning PaymentChannelStatus = "provisioning"
)

// AllPaymentChannelStatuses lists every canonical Paymos payment channel status in stable order.
var AllPaymentChannelStatuses = []PaymentChannelStatus{
	PaymentChannelActive,
	PaymentChannelBlocked,
	PaymentChannelProvisioning,
}

// Page mirrors the Paymos forward-only cursor pagination envelope.
type Page[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// Balance matches GET /v1/balances (Payout rk_ key required).
// The Paymos Merchant API returns available balance per asset as a decimal string.
type Balance struct {
	Currency  string `json:"currency"`
	Available string `json:"available"`
}

// InvoiceListParams mirrors the query filter contract of GET /v1/invoices.
type InvoiceListParams struct {
	Limit           int             `json:"limit,omitempty"`
	Cursor          *string         `json:"cursor,omitempty"`
	Status          []InvoiceStatus `json:"status,omitempty"`
	ExternalOrderID *string         `json:"external_order_id,omitempty"`
	ProjectID       *string         `json:"project_id,omitempty"`
	CreatedFrom     *int64          `json:"created_from,omitempty"`
	CreatedTo       *int64          `json:"created_to,omitempty"`
}

// InvoiceListItem mirrors items[] in GET /v1/invoices.
type InvoiceListItem struct {
	InvoiceID       string        `json:"invoice_id"`
	ProjectID       string        `json:"project_id"`
	ExternalOrderID string        `json:"external_order_id"`
	ClientID        *string       `json:"client_id,omitempty"`
	Status          InvoiceStatus `json:"status"`
	IsFinal         bool          `json:"is_final"`
	IsTest          bool          `json:"is_test"`
	Amount          string        `json:"amount"`
	Currency        string        `json:"currency"`
	Network         *string       `json:"network,omitempty"`
	CreatedAt       int64         `json:"created_at"`
	ExpiresAt       *int64        `json:"expires_at,omitempty"`
	CompletedAt     *int64        `json:"completed_at,omitempty"`
	PaidLateAt      *int64        `json:"paid_late_at,omitempty"`
}

// WithdrawalListParams mirrors the query filter contract of GET /v1/withdrawals.
type WithdrawalListParams struct {
	Limit           int                `json:"limit,omitempty"`
	Cursor          *string            `json:"cursor,omitempty"`
	Status          []WithdrawalStatus `json:"status,omitempty"`
	ExternalOrderID *string            `json:"external_order_id,omitempty"`
	CreatedFrom     *int64             `json:"created_from,omitempty"`
	CreatedTo       *int64             `json:"created_to,omitempty"`
}

// Withdrawal mirrors items[] in GET /v1/withdrawals.
type Withdrawal struct {
	WithdrawalID       string           `json:"withdrawal_id"`
	ExternalOrderID    string           `json:"external_order_id"`
	Status             WithdrawalStatus `json:"status"`
	IsFinal            bool             `json:"is_final"`
	IsTest             bool             `json:"is_test"`
	Amount             string           `json:"amount"`
	Fee                *string          `json:"fee,omitempty"`
	Currency           string           `json:"currency"`
	Network            string           `json:"network"`
	DestinationAddress string           `json:"destination_address"`
	TxHash             *string          `json:"tx_hash,omitempty"`
	ExplorerURL        *string          `json:"explorer_url,omitempty"`
	CreatedAt          int64            `json:"created_at"`
	CompletedAt        *int64           `json:"completed_at,omitempty"`
	FailedAt           *int64           `json:"failed_at,omitempty"`
	CancelledAt        *int64           `json:"cancelled_at,omitempty"`
}

// PaymentChannelListParams mirrors the closed query filter contract of GET /v1/payment-channels.
// Note: payment channels intentionally do not support created_from/created_to.
type PaymentChannelListParams struct {
	Limit      int                    `json:"limit,omitempty"`
	Cursor     *string                `json:"cursor,omitempty"`
	Status     []PaymentChannelStatus `json:"status,omitempty"`
	ExternalID *string                `json:"external_id,omitempty"`
	ProjectID  *string                `json:"project_id,omitempty"`
}

// PaymentChannel mirrors items[] in GET /v1/payment-channels.
type PaymentChannel struct {
	ID                  string               `json:"id"`
	ProjectID           string               `json:"project_id"`
	ExternalID          string               `json:"external_id"`
	Status              PaymentChannelStatus `json:"status"`
	IsAcceptingPayments bool                 `json:"is_accepting_payments"`
	IsFullyProvisioned  bool                 `json:"is_fully_provisioned"`
	IsTest              bool                 `json:"is_test"`
	AppliedFeePercent   float64              `json:"applied_fee_percent"`
	CustomerFeePercent  int                  `json:"customer_fee_percent"`
	CreatedAt           int64                `json:"created_at"`
	UpdatedAt           int64                `json:"updated_at"`
}

// ServerTime mirrors GET /v1/time.
type ServerTime struct {
	ServerTime int64 `json:"server_time"`
}

// ParseDecimalFloat parses a canonical base-10 Paymos decimal string (such as "123.45" or "0")
// into a finite float64, rejecting NaN, Inf, scientific notation, underscores, and whitespace.
func ParseDecimalFloat(raw string) (float64, error) {
	if !isStrictDecimal(raw) {
		return 0, fmt.Errorf("invalid decimal amount %q", raw)
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid decimal amount %q: %w", raw, err)
	}
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errors.New("decimal amount is not finite")
	}
	return v, nil
}

func isStrictDecimal(s string) bool {
	if s == "" {
		return false
	}
	i := 0
	if s[0] == '-' {
		i = 1
		if i == len(s) {
			return false
		}
	}
	intDigits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		intDigits++
		i++
	}
	if intDigits == 0 {
		return false
	}
	if i == len(s) {
		return true
	}
	if s[i] != '.' {
		return false
	}
	i++
	fracDigits := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		fracDigits++
		i++
	}
	return fracDigits > 0 && i == len(s)
}
