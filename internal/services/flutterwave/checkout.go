package flutterwave

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	checkoutMaxURLLength = 2048
	// DefaultCheckoutPaymentOptions are the Flutterwave Standard Checkout
	// channels enabled for NGN wallet top-ups.
	DefaultCheckoutPaymentOptions = "card,banktransfer,ussd"
)

// InitializeCheckoutInput is the server-side input for creating a Flutterwave
// Standard Checkout payment link tied to one Top1 payment intent.
type InitializeCheckoutInput struct {
	TxRef          string
	AmountMinor    int64
	Currency       string
	RedirectURL    string
	CustomerEmail  string
	CustomerName   string
	CustomerPhone  string
	Title          string
	Description    string
	PaymentOptions string
	Meta           map[string]any
}

// CheckoutSession is the provider-hosted checkout link returned by Flutterwave.
type CheckoutSession struct {
	Link    string
	Message string
}

type initializeCheckoutRequest struct {
	TxRef          string                     `json:"tx_ref"`
	Amount         json.Number                `json:"amount"`
	Currency       string                     `json:"currency"`
	RedirectURL    string                     `json:"redirect_url"`
	PaymentOptions string                     `json:"payment_options,omitempty"`
	Customer       initializeCheckoutCustomer `json:"customer"`
	Customizations *checkoutCustomizations    `json:"customizations,omitempty"`
	Meta           map[string]any             `json:"meta,omitempty"`
}

type initializeCheckoutCustomer struct {
	Email       string `json:"email"`
	Name        string `json:"name,omitempty"`
	PhoneNumber string `json:"phonenumber,omitempty"`
}

type checkoutCustomizations struct {
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

type rawCheckoutSession struct {
	Link string `json:"link"`
}

// InitializeCheckout creates a Flutterwave Standard Checkout hosted payment
// link. Amounts are sent as exact decimal major-unit JSON numbers derived from
// integer minor units; no floating-point conversion is used.
func (c *Client) InitializeCheckout(
	ctx context.Context,
	input InitializeCheckoutInput,
) (*CheckoutSession, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}

	requestBody, err := normalizeCheckoutRequest(input)
	if err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: encode checkout request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.baseURL+"/payments",
		bytes.NewReader(encoded),
	)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build checkout request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: checkout request failed: %w", err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("flutterwave: read checkout response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("%w: response body too large", ErrInvalidResponse)
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, c.mapHTTPError(res.StatusCode, body)
	}

	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode checkout envelope", ErrInvalidResponse)
	}
	if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") ||
		len(bytes.TrimSpace(envelope.Data)) == 0 {
		return nil, fmt.Errorf("%w: checkout initialization was not successful", ErrInvalidResponse)
	}

	var data rawCheckoutSession
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		return nil, fmt.Errorf("%w: decode checkout data", ErrInvalidResponse)
	}

	link := strings.TrimSpace(data.Link)
	if link == "" || len(link) > checkoutMaxURLLength {
		return nil, fmt.Errorf("%w: checkout link is invalid", ErrInvalidResponse)
	}
	parsedLink, err := url.Parse(link)
	if err != nil || parsedLink.Scheme != "https" || parsedLink.Host == "" {
		return nil, fmt.Errorf("%w: checkout link must be an https URL", ErrInvalidResponse)
	}

	return &CheckoutSession{
		Link:    link,
		Message: strings.TrimSpace(envelope.Message),
	}, nil
}

func normalizeCheckoutRequest(
	input InitializeCheckoutInput,
) (initializeCheckoutRequest, error) {
	txRef := strings.TrimSpace(input.TxRef)
	currency := strings.ToUpper(strings.TrimSpace(input.Currency))
	redirectURL := strings.TrimSpace(input.RedirectURL)
	email := strings.TrimSpace(input.CustomerEmail)
	customerName := strings.TrimSpace(input.CustomerName)
	customerPhone := strings.TrimSpace(input.CustomerPhone)
	title := strings.TrimSpace(input.Title)
	description := strings.TrimSpace(input.Description)
	paymentOptions := strings.TrimSpace(input.PaymentOptions)

	switch {
	case txRef == "" || len(txRef) > 128:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: tx_ref is invalid", ErrInvalidRequest)
	case input.AmountMinor <= 0:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: amount must be positive", ErrInvalidRequest)
	case !isThreeLetterCurrency(currency):
		return initializeCheckoutRequest{}, fmt.Errorf("%w: currency is invalid", ErrInvalidRequest)
	case redirectURL == "" || len(redirectURL) > checkoutMaxURLLength:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: redirect_url is invalid", ErrInvalidRequest)
	case !isHTTPURL(redirectURL):
		return initializeCheckoutRequest{}, fmt.Errorf("%w: redirect_url must be an http(s) URL", ErrInvalidRequest)
	case email == "" || len(email) > 254 || !strings.Contains(email, "@"):
		return initializeCheckoutRequest{}, fmt.Errorf("%w: customer email is invalid", ErrInvalidRequest)
	case len(customerName) > 128:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: customer name is invalid", ErrInvalidRequest)
	case len(customerPhone) > 32:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: customer phone is invalid", ErrInvalidRequest)
	case len(title) > 128:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: title is invalid", ErrInvalidRequest)
	case len(description) > 256:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: description is invalid", ErrInvalidRequest)
	case len(paymentOptions) > 128:
		return initializeCheckoutRequest{}, fmt.Errorf("%w: payment options are invalid", ErrInvalidRequest)
	}

	amount, err := formatCheckoutAmount(input.AmountMinor)
	if err != nil {
		return initializeCheckoutRequest{}, err
	}

	requestBody := initializeCheckoutRequest{
		TxRef:          txRef,
		Amount:         json.Number(amount),
		Currency:       currency,
		RedirectURL:    redirectURL,
		PaymentOptions: paymentOptions,
		Customer: initializeCheckoutCustomer{
			Email:       email,
			Name:        customerName,
			PhoneNumber: customerPhone,
		},
		Meta: input.Meta,
	}
	if title != "" || description != "" {
		requestBody.Customizations = &checkoutCustomizations{
			Title:       title,
			Description: description,
		}
	}
	return requestBody, nil
}

func formatCheckoutAmount(amountMinor int64) (string, error) {
	if amountMinor <= 0 {
		return "", fmt.Errorf("%w: amount must be positive", ErrInvalidRequest)
	}
	whole := amountMinor / 100
	fraction := amountMinor % 100
	if fraction == 0 {
		return strconv.FormatInt(whole, 10), nil
	}
	return fmt.Sprintf("%d.%02d", whole, fraction), nil
}

func isThreeLetterCurrency(currency string) bool {
	if len(currency) != 3 {
		return false
	}
	for i := 0; i < len(currency); i++ {
		if currency[i] < 'A' || currency[i] > 'Z' {
			return false
		}
	}
	return true
}

func isHTTPURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return false
	}
	return parsed.Scheme == "https" || parsed.Scheme == "http"
}
