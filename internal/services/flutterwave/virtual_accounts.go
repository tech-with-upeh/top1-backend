package flutterwave

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

var (
	// ErrInvalidRequest means the caller supplied incomplete or conflicting
	// request fields before any provider call was made.
	ErrInvalidRequest = errors.New("flutterwave: invalid request")
)

// CreateStaticVirtualAccountInput is the server-side input for creating a
// reusable NGN static virtual account. Exactly one of BVN or NIN is required
// by Flutterwave.
type CreateStaticVirtualAccountInput struct {
	Email       string
	FirstName   string
	LastName    string
	PhoneNumber string
	Narration   string
	TxRef       string
	BVN         string
	NIN         string
}

// StaticVirtualAccount is the subset of Flutterwave's virtual account response
// that Top1 stores and returns to the authenticated user.
type StaticVirtualAccount struct {
	AccountNumber   string
	BankName        string
	OrderRef        string
	FLWRef          string
	ResponseCode    string
	ResponseMessage string
}

type createStaticVirtualAccountRequest struct {
	Email       string `json:"email"`
	Currency    string `json:"currency"`
	IsPermanent bool   `json:"is_permanent"`
	TxRef       string `json:"tx_ref"`
	FirstName   string `json:"firstname"`
	LastName    string `json:"lastname"`
	PhoneNumber string `json:"phonenumber,omitempty"`
	Narration   string `json:"narration,omitempty"`
	BVN         string `json:"bvn,omitempty"`
	NIN         string `json:"nin,omitempty"`
}

type rawStaticVirtualAccount struct {
	ResponseCode    string `json:"response_code"`
	ResponseMessage string `json:"response_message"`
	FLWRef          string `json:"flw_ref"`
	OrderRef        string `json:"order_ref"`
	AccountNumber   string `json:"account_number"`
	BankName        string `json:"bank_name"`
	Currency        string `json:"currency"`
}

// CreateStaticVirtualAccount creates one reusable NGN static virtual account.
// The caller supplies a stable tx_ref and identity number; the API key never
// leaves the server.
func (c *Client) CreateStaticVirtualAccount(
	ctx context.Context,
	input CreateStaticVirtualAccountInput,
) (*StaticVirtualAccount, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}

	requestBody, err := normalizeStaticVirtualAccountRequest(input)
	if err != nil {
		return nil, err
	}

	encoded, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: encode virtual account request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.baseURL+"/virtual-account-numbers",
		bytes.NewReader(encoded),
	)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build virtual account request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: virtual account request failed: %w", err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("flutterwave: read virtual account response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("%w: response body too large", ErrInvalidResponse)
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, c.mapHTTPError(res.StatusCode, body)
	}

	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode virtual account envelope", ErrInvalidResponse)
	}
	if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") ||
		len(bytes.TrimSpace(envelope.Data)) == 0 {
		return nil, fmt.Errorf("%w: virtual account creation was not successful", ErrInvalidResponse)
	}

	var data rawStaticVirtualAccount
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		return nil, fmt.Errorf("%w: decode virtual account data", ErrInvalidResponse)
	}

	accountNumber := strings.TrimSpace(data.AccountNumber)
	bankName := strings.TrimSpace(data.BankName)
	orderRef := strings.TrimSpace(data.OrderRef)
	flwRef := strings.TrimSpace(data.FLWRef)
	if accountNumber == "" || len(accountNumber) > 64 {
		return nil, fmt.Errorf("%w: virtual account number is invalid", ErrInvalidResponse)
	}
	if bankName == "" || len(bankName) > 128 {
		return nil, fmt.Errorf("%w: virtual account bank name is invalid", ErrInvalidResponse)
	}
	if orderRef == "" || len(orderRef) > 128 {
		return nil, fmt.Errorf("%w: virtual account order reference is invalid", ErrInvalidResponse)
	}
	if len(flwRef) > 256 {
		return nil, fmt.Errorf("%w: virtual account provider reference is invalid", ErrInvalidResponse)
	}

	currency := strings.ToUpper(strings.TrimSpace(data.Currency))
	if currency != "" && currency != "NGN" {
		return nil, fmt.Errorf("%w: virtual account currency is not NGN", ErrInvalidResponse)
	}

	return &StaticVirtualAccount{
		AccountNumber:   accountNumber,
		BankName:        bankName,
		OrderRef:        orderRef,
		FLWRef:          flwRef,
		ResponseCode:    strings.TrimSpace(data.ResponseCode),
		ResponseMessage: strings.TrimSpace(data.ResponseMessage),
	}, nil
}

func normalizeStaticVirtualAccountRequest(
	input CreateStaticVirtualAccountInput,
) (createStaticVirtualAccountRequest, error) {
	email := strings.TrimSpace(input.Email)
	firstName := strings.TrimSpace(input.FirstName)
	lastName := strings.TrimSpace(input.LastName)
	phoneNumber := strings.TrimSpace(input.PhoneNumber)
	narration := strings.TrimSpace(input.Narration)
	txRef := strings.TrimSpace(input.TxRef)
	bvn := strings.TrimSpace(input.BVN)
	nin := strings.TrimSpace(input.NIN)

	switch {
	case email == "" || len(email) > 254:
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: email is invalid", ErrInvalidRequest)
	case firstName == "" || len(firstName) > 50:
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: first name is invalid", ErrInvalidRequest)
	case lastName == "" || len(lastName) > 50:
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: last name is invalid", ErrInvalidRequest)
	case len(phoneNumber) > 30:
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: phone number is invalid", ErrInvalidRequest)
	case len(narration) > 128:
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: narration is invalid", ErrInvalidRequest)
	case txRef == "" || len(txRef) > 128:
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: tx_ref is invalid", ErrInvalidRequest)
	case (bvn == "") == (nin == ""):
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: exactly one of bvn or nin is required", ErrInvalidRequest)
	case len(bvn) > 32 || len(nin) > 32:
		return createStaticVirtualAccountRequest{}, fmt.Errorf("%w: identity number is invalid", ErrInvalidRequest)
	}

	return createStaticVirtualAccountRequest{
		Email:       email,
		Currency:    "NGN",
		IsPermanent: true,
		TxRef:       txRef,
		FirstName:   firstName,
		LastName:    lastName,
		PhoneNumber: phoneNumber,
		Narration:   narration,
		BVN:         bvn,
		NIN:         nin,
	}, nil
}
