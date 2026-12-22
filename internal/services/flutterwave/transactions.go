package flutterwave

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
)

const maxResponseBytes = 4 << 20

var (
	// ErrNotConfigured means FLUTTERWAVE_SECRET_KEY is missing.
	ErrNotConfigured = errors.New("flutterwave: secret key is not configured")
	// ErrUnauthorized means Flutterwave rejected the secret key (401/403).
	ErrUnauthorized = errors.New("flutterwave: credentials were rejected")
	// ErrNotFound means the provider transaction does not exist.
	ErrNotFound = errors.New("flutterwave: transaction not found")
	// ErrRateLimited means Flutterwave returned HTTP 429.
	ErrRateLimited = errors.New("flutterwave: rate limited")
	// ErrProviderUnavailable means Flutterwave returned a 5xx response.
	ErrProviderUnavailable = errors.New("flutterwave: provider unavailable")
	// ErrInvalidResponse means the response could not be trusted.
	ErrInvalidResponse = errors.New("flutterwave: invalid response")
)

// APIError carries a non-2xx response from Flutterwave.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("flutterwave: request failed with status %d", e.StatusCode)
	}
	return fmt.Sprintf("flutterwave: request failed with status %d: %s", e.StatusCode, e.Message)
}

// MajorAmount decodes a JSON decimal amount exactly into integer minor units.
// Launch currencies NGN and USD both have two decimal places.
type MajorAmount struct {
	Minor int64
	Valid bool
}

func (a *MajorAmount) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return errors.New("empty amount")
	}

	raw := string(trimmed)
	if trimmed[0] == '"' {
		if err := json.Unmarshal(trimmed, &raw); err != nil {
			return errors.New("invalid amount string")
		}
	} else if trimmed[0] == '{' || trimmed[0] == '[' ||
		trimmed[0] == 't' || trimmed[0] == 'f' || trimmed[0] == 'n' {
		return errors.New("invalid amount type")
	}

	minor, err := ParseMajorAmountMinor(raw)
	if err != nil {
		return err
	}
	a.Minor = minor
	a.Valid = true
	return nil
}

// ParseMajorAmountMinor converts an exact decimal major-unit amount (for
// example "100.50") to integer minor units (10050). It rejects more than two
// decimal places and values that would overflow int64.
func ParseMajorAmountMinor(raw string) (int64, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0, errors.New("amount is empty")
	}

	whole := value
	fraction := ""
	if dot := strings.IndexByte(value, '.'); dot >= 0 {
		if strings.IndexByte(value[dot+1:], '.') >= 0 {
			return 0, errors.New("amount has multiple decimal points")
		}
		whole = value[:dot]
		fraction = value[dot+1:]
		if len(fraction) == 0 || len(fraction) > 2 {
			return 0, errors.New("amount must have at most two decimal places")
		}
		if strings.IndexByte(fraction, '-') >= 0 || strings.IndexByte(fraction, '+') >= 0 {
			return 0, errors.New("invalid amount")
		}
	}

	if whole == "" {
		return 0, errors.New("amount has no integer part")
	}

	var wholeValue int64
	for i := 0; i < len(whole); i++ {
		ch := whole[i]
		if ch < '0' || ch > '9' {
			return 0, errors.New("amount must be non-negative")
		}
		digit := int64(ch - '0')
		if wholeValue > (math.MaxInt64-digit)/10 {
			return 0, errors.New("amount overflows int64 minor units")
		}
		wholeValue = wholeValue*10 + digit
	}

	var fractionalValue int64
	if fraction != "" {
		for i := 0; i < len(fraction); i++ {
			ch := fraction[i]
			if ch < '0' || ch > '9' {
				return 0, errors.New("invalid amount")
			}
			fractionalValue = fractionalValue*10 + int64(ch-'0')
		}
		if len(fraction) == 1 {
			fractionalValue *= 10
		}
	}

	if wholeValue > (math.MaxInt64-fractionalValue)/100 {
		return 0, errors.New("amount overflows int64 minor units")
	}

	return wholeValue*100 + fractionalValue, nil
}

// TransactionVerification is the subset of Flutterwave's transaction verify
// response that Top1 uses to decide whether a payment can be credited.
type TransactionVerification struct {
	ID          int64
	TxRef       string
	FlwRef      string
	Status      string
	Currency    string
	AmountMinor int64
	PaymentType string
	CreatedAt   string
}

type apiEnvelope struct {
	Status  string          `json:"status"`
	Message string          `json:"message"`
	Code    string          `json:"code"`
	Data    json.RawMessage `json:"data"`
}

type rawTransaction struct {
	ID          int64           `json:"id"`
	TxRef       string          `json:"tx_ref"`
	FlwRef      string          `json:"flw_ref"`
	Status      string          `json:"status"`
	Currency    string          `json:"currency"`
	Amount      MajorAmount     `json:"amount"`
	PaymentType string          `json:"payment_type"`
	CreatedAt   string          `json:"created_at"`
	Meta        json.RawMessage `json:"meta"`
}

// VerifyTransaction fetches the authoritative provider record for a
// transaction. Callers must not credit a webhook before this succeeds and
// matches the recorded payment intent.
func (c *Client) VerifyTransaction(
	ctx context.Context,
	transactionID int64,
) (*TransactionVerification, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}
	if transactionID <= 0 {
		return nil, fmt.Errorf("%w: invalid transaction id", ErrInvalidResponse)
	}

	path := "/transactions/" + strconv.FormatInt(transactionID, 10) + "/verify"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build verify request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Accept", "application/json")

	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: verify request failed: %w", err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("flutterwave: read verify response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("%w: response body too large", ErrInvalidResponse)
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, c.mapHTTPError(res.StatusCode, body)
	}

	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode envelope", ErrInvalidResponse)
	}
	if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") ||
		len(bytes.TrimSpace(envelope.Data)) == 0 {
		return nil, fmt.Errorf("%w: verification was not successful", ErrInvalidResponse)
	}

	var data rawTransaction
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		return nil, fmt.Errorf("%w: decode transaction data", ErrInvalidResponse)
	}

	if data.ID != transactionID {
		return nil, fmt.Errorf("%w: transaction id mismatch", ErrInvalidResponse)
	}

	txRef := strings.TrimSpace(data.TxRef)
	if txRef == "" {
		return nil, fmt.Errorf("%w: transaction reference is missing", ErrInvalidResponse)
	}

	currency := strings.ToUpper(strings.TrimSpace(data.Currency))
	if len(currency) != 3 {
		return nil, fmt.Errorf("%w: transaction currency is invalid", ErrInvalidResponse)
	}
	for i := 0; i < len(currency); i++ {
		if currency[i] < 'A' || currency[i] > 'Z' {
			return nil, fmt.Errorf("%w: transaction currency is invalid", ErrInvalidResponse)
		}
	}

	status := strings.ToLower(strings.TrimSpace(data.Status))
	if status == "" {
		return nil, fmt.Errorf("%w: transaction status is missing", ErrInvalidResponse)
	}
	if !data.Amount.Valid || data.Amount.Minor <= 0 {
		return nil, fmt.Errorf("%w: transaction amount is invalid", ErrInvalidResponse)
	}

	return &TransactionVerification{
		ID:          data.ID,
		TxRef:       txRef,
		FlwRef:      strings.TrimSpace(data.FlwRef),
		Status:      status,
		Currency:    currency,
		AmountMinor: data.Amount.Minor,
		PaymentType: strings.TrimSpace(data.PaymentType),
		CreatedAt:   strings.TrimSpace(data.CreatedAt),
	}, nil
}

func (c *Client) mapHTTPError(statusCode int, body []byte) error {
	var envelope apiEnvelope
	_ = json.Unmarshal(body, &envelope)

	message := strings.TrimSpace(envelope.Message)
	if len(message) > 300 {
		message = message[:300]
	}
	if c != nil && c.secretKey != "" {
		message = strings.ReplaceAll(message, c.secretKey, "[redacted]")
	}

	switch {
	case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
		return fmt.Errorf("%w: %s", ErrUnauthorized, message)
	case statusCode == http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, message)
	case statusCode == http.StatusTooManyRequests:
		return fmt.Errorf("%w", ErrRateLimited)
	case statusCode >= 500:
		return fmt.Errorf("%w: status %d", ErrProviderUnavailable, statusCode)
	default:
		return &APIError{
			StatusCode: statusCode,
			Code:       envelope.Code,
			Message:    message,
		}
	}
}
