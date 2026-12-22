package flutterwave

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

const (
	transferMaxStatusLength = 64
	transferMaxIDLength     = 128
)

// InitiateTransferInput is the server-side input for one Flutterwave transfer.
// It supports local fiat bank payouts, cross-currency fiat payouts via
// DebitCurrency, merchant wallet conversions (AccountBank "flutterwave"), and
// stablecoin payouts to external wallet addresses on supported networks. The
// beneficiary account number must already be decrypted by the caller and is
// never logged by this client.
type InitiateTransferInput struct {
	Reference     string
	AmountMinor   int64
	Currency      string
	DebitCurrency string
	AccountBank   string
	AccountNumber string
	AccountName   string
	Narration     string
	// Meta is sent as Flutterwave's single-object meta array. USD
	// international transfers require routing_number, swift_code, bank_name,
	// account_type, beneficiary_address, postal_code, street_number and
	// street_name; USD domiciliary accounts may supply bank-specific fields.
	Meta map[string]string
}

// TransferResult is the subset of Flutterwave transfer responses Top1 stores.
type TransferResult struct {
	ID               int64
	Reference        string
	Status           string
	Currency         string
	DebitCurrency    string
	AmountMinor      int64
	FeeMinor         int64
	FeeCurrency      string
	DebitAmountMinor int64
}

type initiateTransferRequest struct {
	AccountBank     string              `json:"account_bank,omitempty"`
	AccountNumber   string              `json:"account_number"`
	DebitCurrency   string              `json:"debit_currency,omitempty"`
	Amount          json.Number         `json:"amount"`
	Currency        string              `json:"currency"`
	Reference       string              `json:"reference"`
	Narration       string              `json:"narration,omitempty"`
	BeneficiaryName string              `json:"beneficiary_name,omitempty"`
	Meta            []map[string]string `json:"meta,omitempty"`
}

type rawTransfer struct {
	ID            json.RawMessage `json:"id"`
	Reference     string          `json:"reference"`
	Status        string          `json:"status"`
	Currency      string          `json:"currency"`
	DebitCurrency string          `json:"debit_currency"`
	Amount        json.RawMessage `json:"amount"`
	Fee           json.RawMessage `json:"fee"`
	Meta          json.RawMessage `json:"meta"`
}

// InitiateTransfer starts a Flutterwave transfer. Callers must verify the
// resulting status before treating a payout as paid.
func (c *Client) InitiateTransfer(
	ctx context.Context,
	input InitiateTransferInput,
) (*TransferResult, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}

	requestBody, err := normalizeInitiateTransferRequest(input)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(requestBody)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: encode transfer request: %w", err)
	}

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		c.baseURL+"/transfers",
		bytes.NewReader(encoded),
	)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build transfer request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	body, err := c.doTransferRequest(req)
	if err != nil {
		return nil, err
	}
	result, err := parseTransferEnvelope(body)
	if err != nil {
		return nil, err
	}
	if result.Reference != requestBody.Reference {
		return nil, fmt.Errorf("%w: transfer reference mismatch", ErrInvalidResponse)
	}
	return result, nil
}

// VerifyTransfer fetches Flutterwave's authoritative transfer record.
func (c *Client) VerifyTransfer(
	ctx context.Context,
	transferID int64,
) (*TransferResult, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}
	if transferID <= 0 {
		return nil, fmt.Errorf("%w: invalid transfer id", ErrInvalidRequest)
	}

	path := "/transfers/" + strconv.FormatInt(transferID, 10)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build verify transfer request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Accept", "application/json")

	body, err := c.doTransferRequest(req)
	if err != nil {
		return nil, err
	}
	return parseTransferEnvelope(body)
}

func (c *Client) doTransferRequest(req *http.Request) ([]byte, error) {
	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: transfer request failed: %w", err)
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("flutterwave: read transfer response: %w", err)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("%w: response body too large", ErrInvalidResponse)
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return nil, c.mapHTTPError(res.StatusCode, body)
	}
	return body, nil
}

func parseTransferEnvelope(body []byte) (*TransferResult, error) {
	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode transfer envelope", ErrInvalidResponse)
	}
	if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") ||
		len(bytes.TrimSpace(envelope.Data)) == 0 {
		return nil, fmt.Errorf("%w: transfer request was not successful", ErrInvalidResponse)
	}
	var data rawTransfer
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		return nil, fmt.Errorf("%w: decode transfer data", ErrInvalidResponse)
	}
	id, err := parseTransferID(data.ID)
	if err != nil || id <= 0 {
		return nil, fmt.Errorf("%w: transfer id is invalid", ErrInvalidResponse)
	}
	reference := strings.TrimSpace(data.Reference)
	if reference == "" || len(reference) > transferMaxIDLength {
		return nil, fmt.Errorf("%w: transfer reference is invalid", ErrInvalidResponse)
	}
	status := strings.ToLower(strings.TrimSpace(data.Status))
	if status == "" || len(status) > transferMaxStatusLength {
		return nil, fmt.Errorf("%w: transfer status is invalid", ErrInvalidResponse)
	}
	currency := strings.ToUpper(strings.TrimSpace(data.Currency))
	if !isValidAssetCurrency(currency) {
		return nil, fmt.Errorf("%w: transfer currency is invalid", ErrInvalidResponse)
	}
	debitCurrency := strings.ToUpper(strings.TrimSpace(data.DebitCurrency))
	if debitCurrency != "" && !isValidAssetCurrency(debitCurrency) {
		return nil, fmt.Errorf("%w: transfer debit_currency is invalid", ErrInvalidResponse)
	}
	feeCurrency := transferFeeCurrency(currency, debitCurrency)

	amountMinor := int64(0)
	if amountPresent(data.Amount) {
		parsed, err := parseDecimalMinor(data.Amount, assetDecimals(currency), roundReject)
		if err != nil || parsed <= 0 {
			return nil, fmt.Errorf("%w: transfer amount is invalid", ErrInvalidResponse)
		}
		amountMinor = parsed
	}
	feeMinor := int64(0)
	if amountPresent(data.Fee) {
		parsed, err := parseDecimalMinor(data.Fee, assetDecimals(feeCurrency), roundHalfUp)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("%w: transfer fee is invalid", ErrInvalidResponse)
		}
		feeMinor = parsed
	}
	debitAmountMinor := int64(0)
	if rawDebit := extractDebitAmountRaw(data.Meta); amountPresent(rawDebit) {
		sourceCurrency := debitCurrency
		if sourceCurrency == "" {
			sourceCurrency = currency
		}
		parsed, err := parseDecimalMinor(rawDebit, assetDecimals(sourceCurrency), roundHalfUp)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("%w: transfer debit amount is invalid", ErrInvalidResponse)
		}
		debitAmountMinor = parsed
	}
	return &TransferResult{
		ID:               id,
		Reference:        reference,
		Status:           status,
		Currency:         currency,
		DebitCurrency:    debitCurrency,
		AmountMinor:      amountMinor,
		FeeMinor:         feeMinor,
		FeeCurrency:      feeCurrency,
		DebitAmountMinor: debitAmountMinor,
	}, nil
}

// transferFeeCurrency infers the currency of the fee field. Stablecoin
// conversion fees are charged in the stablecoin leg; fiat bank fees follow the
// transfer currency (destination) as documented by Flutterwave.
func transferFeeCurrency(currency, debitCurrency string) string {
	if isStablecoinAsset(currency) {
		return currency
	}
	if isStablecoinAsset(debitCurrency) {
		return debitCurrency
	}
	return currency
}

func extractDebitAmountRaw(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		return nil
	}
	var single map[string]json.RawMessage
	if err := json.Unmarshal(raw, &single); err == nil {
		if value, ok := single["debit_currency_amount"]; ok {
			return value
		}
	}
	var list []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &list); err == nil {
		for _, item := range list {
			if value, ok := item["debit_currency_amount"]; ok {
				return value
			}
		}
	}
	return nil
}

func amountPresent(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != "null"
}

func parseTransferID(raw json.RawMessage) (int64, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return 0, fmt.Errorf("missing transfer id")
	}
	if strings.HasPrefix(trimmed, "\"") {
		var value string
		if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
			return 0, err
		}
		trimmed = strings.TrimSpace(value)
	}
	return strconv.ParseInt(trimmed, 10, 64)
}

func normalizeInitiateTransferRequest(
	input InitiateTransferInput,
) (initiateTransferRequest, error) {
	reference := strings.TrimSpace(input.Reference)
	currency := strings.ToUpper(strings.TrimSpace(input.Currency))
	debitCurrency := strings.ToUpper(strings.TrimSpace(input.DebitCurrency))
	accountBank := strings.TrimSpace(input.AccountBank)
	accountNumber := strings.TrimSpace(input.AccountNumber)
	accountName := strings.TrimSpace(input.AccountName)
	narration := strings.TrimSpace(input.Narration)

	meta, err := normalizeTransferMeta(input.Meta)
	if err != nil {
		return initiateTransferRequest{}, err
	}

	switch {
	case reference == "" || len(reference) > transferMaxIDLength:
		return initiateTransferRequest{}, fmt.Errorf("%w: transfer reference is invalid", ErrInvalidRequest)
	case input.AmountMinor <= 0:
		return initiateTransferRequest{}, fmt.Errorf("%w: transfer amount must be positive", ErrInvalidRequest)
	case !isValidAssetCurrency(currency):
		return initiateTransferRequest{}, fmt.Errorf("%w: transfer currency is invalid", ErrInvalidRequest)
	case debitCurrency != "" && !isValidAssetCurrency(debitCurrency):
		return initiateTransferRequest{}, fmt.Errorf("%w: transfer debit_currency is invalid", ErrInvalidRequest)
	case len(accountBank) > 64:
		return initiateTransferRequest{}, fmt.Errorf("%w: account_bank is invalid", ErrInvalidRequest)
	case len(accountName) > 128:
		return initiateTransferRequest{}, fmt.Errorf("%w: beneficiary_name is invalid", ErrInvalidRequest)
	case len(narration) > 256:
		return initiateTransferRequest{}, fmt.Errorf("%w: narration is invalid", ErrInvalidRequest)
	}

	isConversion := strings.EqualFold(accountBank, "flutterwave")
	isStablecoinTransfer := isStablecoinAsset(currency) &&
		(debitCurrency == "" || debitCurrency == currency)
	isCrossCurrencyFiat := debitCurrency != "" && debitCurrency != currency && !isStablecoinAsset(debitCurrency) && !isStablecoinAsset(currency)

	switch {
	case isConversion:
		if !isValidMerchantAccountNumber(accountNumber) {
			return initiateTransferRequest{}, fmt.Errorf("%w: account_number is invalid", ErrInvalidRequest)
		}
		if debitCurrency == "" || debitCurrency == currency {
			return initiateTransferRequest{}, fmt.Errorf("%w: debit_currency is required for conversions", ErrInvalidRequest)
		}
		if !isStablecoinAsset(currency) && !isStablecoinAsset(debitCurrency) {
			return initiateTransferRequest{}, fmt.Errorf("%w: conversion must include a stablecoin leg", ErrInvalidRequest)
		}
	case isStablecoinTransfer && isSupportedStablecoinNetwork(accountBank):
		network := normalizeStablecoinNetwork(accountBank)
		accountBank = network
		if !isValidStablecoinAddress(network, accountNumber) {
			return initiateTransferRequest{}, fmt.Errorf("%w: stablecoin wallet address is invalid", ErrInvalidRequest)
		}
	case isStablecoinTransfer:
		return initiateTransferRequest{}, fmt.Errorf("%w: stablecoin network is invalid", ErrInvalidRequest)
	case currency == "USD":
		if accountBank == "" {
			// International USD bank transfer requires richer beneficiary meta
			// and may use alphanumeric account numbers.
			if accountName == "" {
				return initiateTransferRequest{}, fmt.Errorf("%w: beneficiary_name is required for international USD transfers", ErrInvalidRequest)
			}
			if !isValidInternationalAccountNumber(accountNumber) {
				return initiateTransferRequest{}, fmt.Errorf("%w: account_number is invalid", ErrInvalidRequest)
			}
			if err := validateInternationalUSDMeta(meta); err != nil {
				return initiateTransferRequest{}, err
			}
		} else {
			// USD domiciliary accounts in Nigeria use a bank code and numeric
			// account number; meta is optional/bank-specific.
			if accountBank == "" || !isValidAccountNumber(accountNumber) {
				return initiateTransferRequest{}, fmt.Errorf("%w: account_number is invalid", ErrInvalidRequest)
			}
		}
	default:
		if accountBank == "" {
			return initiateTransferRequest{}, fmt.Errorf("%w: account_bank is invalid", ErrInvalidRequest)
		}
		if !isValidAccountNumber(accountNumber) {
			return initiateTransferRequest{}, fmt.Errorf("%w: account_number is invalid", ErrInvalidRequest)
		}
	}
	if isCrossCurrencyFiat && accountBank == "" {
		return initiateTransferRequest{}, fmt.Errorf("%w: account_bank is invalid", ErrInvalidRequest)
	}
	if narration == "" && !isConversion && !isStablecoinTransfer {
		return initiateTransferRequest{}, fmt.Errorf("%w: narration is invalid", ErrInvalidRequest)
	}

	amount, err := formatMinorAmount(input.AmountMinor, currency)
	if err != nil {
		return initiateTransferRequest{}, err
	}
	request := initiateTransferRequest{
		AccountBank:     accountBank,
		AccountNumber:   accountNumber,
		DebitCurrency:   debitCurrency,
		Amount:          json.Number(amount),
		Currency:        currency,
		Reference:       reference,
		Narration:       narration,
		BeneficiaryName: accountName,
	}
	if len(meta) > 0 {
		request.Meta = []map[string]string{meta}
	}
	return request, nil
}

func isValidMerchantAccountNumber(accountNumber string) bool {
	if len(accountNumber) < 1 || len(accountNumber) > 64 {
		return false
	}
	for i := 0; i < len(accountNumber); i++ {
		ch := accountNumber[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '_' || ch == '-' {
			continue
		}
		return false
	}
	return true
}

func isSupportedStablecoinNetwork(raw string) bool {
	switch normalizeStablecoinNetwork(raw) {
	case "POLYGON", "SOLANA", "ETHEREUM", "BASE":
		return true
	default:
		return false
	}
}

func normalizeStablecoinNetwork(raw string) string {
	network := strings.ToUpper(strings.TrimSpace(raw))
	network = strings.TrimSuffix(network, "_MAINNET")
	switch network {
	case "ETH", "ETHEREUM":
		return "ETHEREUM"
	case "POLYGON":
		return "POLYGON"
	case "BASE":
		return "BASE"
	case "SOLANA", "SOL":
		return "SOLANA"
	default:
		return network
	}
}

func isValidStablecoinAddress(network, address string) bool {
	switch network {
	case "POLYGON", "ETHEREUM", "BASE":
		if len(address) != 42 || !strings.HasPrefix(address, "0x") && !strings.HasPrefix(address, "0X") {
			return false
		}
		for i := 2; i < len(address); i++ {
			ch := address[i]
			if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
				continue
			}
			return false
		}
		return true
	case "SOLANA":
		if len(address) < 32 || len(address) > 64 {
			return false
		}
		for i := 0; i < len(address); i++ {
			ch := address[i]
			if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
				continue
			}
			return false
		}
		return true
	default:
		return false
	}
}

func normalizeTransferMeta(meta map[string]string) (map[string]string, error) {
	if len(meta) == 0 {
		return nil, nil
	}
	if len(meta) > 40 {
		return nil, fmt.Errorf("%w: meta has too many fields", ErrInvalidRequest)
	}
	normalized := make(map[string]string, len(meta))
	for rawKey, rawValue := range meta {
		key := strings.TrimSpace(rawKey)
		value := strings.TrimSpace(rawValue)
		if key == "" || len(key) > 64 {
			return nil, fmt.Errorf("%w: meta field name is invalid", ErrInvalidRequest)
		}
		for i := 0; i < len(key); i++ {
			ch := key[i]
			if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') &&
				(ch < '0' || ch > '9') && ch != '_' {
				return nil, fmt.Errorf("%w: meta field name is invalid", ErrInvalidRequest)
			}
		}
		if value == "" || len(value) > 512 {
			return nil, fmt.Errorf("%w: meta field %s value is invalid", ErrInvalidRequest, key)
		}
		for _, r := range value {
			if r < 32 || r == 127 {
				return nil, fmt.Errorf("%w: meta field %s value contains control characters", ErrInvalidRequest, key)
			}
		}
		normalized[key] = value
	}
	if accountType, ok := normalized["account_type"]; ok {
		normalized["account_type"] = strings.ToLower(accountType)
	}
	return normalized, nil
}

func validateInternationalUSDMeta(meta map[string]string) error {
	required := []string{
		"routing_number",
		"swift_code",
		"bank_name",
		"account_type",
		"beneficiary_address",
		"postal_code",
		"street_number",
		"street_name",
	}
	for _, key := range required {
		if strings.TrimSpace(meta[key]) == "" {
			return fmt.Errorf("%w: international USD transfers require meta.%s", ErrInvalidRequest, key)
		}
	}
	accountType := strings.ToLower(strings.TrimSpace(meta["account_type"]))
	if accountType != "checking" && accountType != "depository" {
		return fmt.Errorf("%w: meta.account_type must be checking or depository", ErrInvalidRequest)
	}
	return nil
}

func isValidInternationalAccountNumber(accountNumber string) bool {
	if len(accountNumber) < 4 || len(accountNumber) > 34 {
		return false
	}
	for i := 0; i < len(accountNumber); i++ {
		ch := accountNumber[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '-' {
			continue
		}
		return false
	}
	return true
}

func isValidAccountNumber(accountNumber string) bool {
	if len(accountNumber) < 6 || len(accountNumber) > 20 {
		return false
	}
	for i := 0; i < len(accountNumber); i++ {
		if accountNumber[i] < '0' || accountNumber[i] > '9' {
			return false
		}
	}
	return true
}
