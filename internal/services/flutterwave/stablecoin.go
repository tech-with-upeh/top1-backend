package flutterwave

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// StablecoinCapabilities is the subset of Flutterwave's
// GET /v3/stablecoin/capabilities response Top1 uses.
type StablecoinCapabilities struct {
	OutboundNetworksPerCurrency map[string][]string
	CryptoCurrencies            []string
	AllowedPairs                []StablecoinCurrencyPair
	InboundAddresses            []StablecoinInboundAddress
}

type StablecoinCurrencyPair struct {
	DebitCurrency  string `json:"debit_currency"`
	CreditCurrency string `json:"credit_currency"`
}

type StablecoinInboundAddress struct {
	Network  string `json:"network"`
	Currency string `json:"currency"`
	Address  string `json:"address"`
}

type rawStablecoinCapabilities struct {
	OutboundNetworksPerCurrency map[string][]string        `json:"outbound_networks_per_currency"`
	CryptoCurrencies            []string                   `json:"crypto_currencies"`
	AllowedPairs                []StablecoinCurrencyPair   `json:"stable_coin_allowed_currency_pairs"`
	InboundAddresses            []StablecoinInboundAddress `json:"inbound_networks_and_wallet_address_per_currency"`
}

// GetStablecoinCapabilities retrieves current stablecoin networks, pairs and
// merchant-level inbound deposit addresses from Flutterwave.
func (c *Client) GetStablecoinCapabilities(
	ctx context.Context,
) (*StablecoinCapabilities, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		c.baseURL+"/stablecoin/capabilities",
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build stablecoin capabilities request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Accept", "application/json")
	body, err := c.doTransferRequest(req)
	if err != nil {
		return nil, err
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode stablecoin capabilities envelope", ErrInvalidResponse)
	}
	if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") ||
		len(bytes.TrimSpace(envelope.Data)) == 0 {
		return nil, fmt.Errorf("%w: stablecoin capabilities request was not successful", ErrInvalidResponse)
	}
	var raw rawStablecoinCapabilities
	if err := json.Unmarshal(envelope.Data, &raw); err != nil {
		return nil, fmt.Errorf("%w: decode stablecoin capabilities", ErrInvalidResponse)
	}
	capabilities := &StablecoinCapabilities{
		OutboundNetworksPerCurrency: make(map[string][]string, len(raw.OutboundNetworksPerCurrency)),
		CryptoCurrencies:            make([]string, 0, len(raw.CryptoCurrencies)),
		AllowedPairs:                make([]StablecoinCurrencyPair, 0, len(raw.AllowedPairs)),
		InboundAddresses:            make([]StablecoinInboundAddress, 0, len(raw.InboundAddresses)),
	}
	for network, currencies := range raw.OutboundNetworksPerCurrency {
		normalized := normalizeStablecoinNetwork(network)
		capabilities.OutboundNetworksPerCurrency[normalized] = currencies
	}
	for _, currency := range raw.CryptoCurrencies {
		code := strings.ToUpper(strings.TrimSpace(currency))
		if code != "" {
			capabilities.CryptoCurrencies = append(capabilities.CryptoCurrencies, code)
		}
	}
	for _, pair := range raw.AllowedPairs {
		debit := strings.ToUpper(strings.TrimSpace(pair.DebitCurrency))
		credit := strings.ToUpper(strings.TrimSpace(pair.CreditCurrency))
		if debit != "" && credit != "" {
			capabilities.AllowedPairs = append(capabilities.AllowedPairs, StablecoinCurrencyPair{
				DebitCurrency:  debit,
				CreditCurrency: credit,
			})
		}
	}
	for _, inbound := range raw.InboundAddresses {
		network := normalizeStablecoinNetwork(inbound.Network)
		currency := strings.ToUpper(strings.TrimSpace(inbound.Currency))
		address := strings.TrimSpace(inbound.Address)
		if network == "" || currency == "" || address == "" {
			continue
		}
		capabilities.InboundAddresses = append(capabilities.InboundAddresses, StablecoinInboundAddress{
			Network:  network,
			Currency: currency,
			Address:  address,
		})
	}
	return capabilities, nil
}

type WalletStatementQuery struct {
	From     string
	To       string
	Currency string
	Type     string
}

type WalletStatementTransaction struct {
	Type            string
	Currency        string
	Reference       string
	Remarks         string
	Date            string
	TransactionType string
	StatementType   string
	AmountMinor     int64
}

type rawWalletStatementData struct {
	PageInfo struct {
		TotalPages  int `json:"total_pages"`
		CurrentPage int `json:"current_page"`
	} `json:"page_info"`
	Transactions []struct {
		Type            string          `json:"type"`
		Amount          json.RawMessage `json:"amount"`
		Currency        string          `json:"currency"`
		Reference       string          `json:"reference"`
		Date            string          `json:"date"`
		Remarks         string          `json:"remarks"`
		TransactionType string          `json:"transaction_type"`
		StatementType   string          `json:"statement_type"`
	} `json:"transactions"`
}

// ListWalletStatement fetches all pages of Flutterwave's merchant wallet
// statement for the requested currency and date range.
func (c *Client) ListWalletStatement(
	ctx context.Context,
	query WalletStatementQuery,
) ([]WalletStatementTransaction, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}
	from := strings.TrimSpace(query.From)
	to := strings.TrimSpace(query.To)
	currency := strings.ToUpper(strings.TrimSpace(query.Currency))
	if from == "" || to == "" || !isValidAssetCurrency(currency) {
		return nil, fmt.Errorf("%w: invalid wallet statement query", ErrInvalidRequest)
	}
	transactionType := strings.ToUpper(strings.TrimSpace(query.Type))

	const maxStatementPages = 50
	var all []WalletStatementTransaction
	for page := 1; page <= maxStatementPages; page++ {
		params := url.Values{}
		params.Set("from", from)
		params.Set("to", to)
		params.Set("currency", currency)
		if transactionType != "" {
			params.Set("type", transactionType)
		}
		params.Set("page", strconv.Itoa(page))
		params.Set("include_transaction_type", "true")
		params.Set("include_payout_id", "true")
		req, err := http.NewRequestWithContext(
			ctx,
			http.MethodGet,
			c.baseURL+"/wallet/statement?"+params.Encode(),
			nil,
		)
		if err != nil {
			return nil, fmt.Errorf("flutterwave: build wallet statement request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+c.secretKey)
		req.Header.Set("Accept", "application/json")
		body, err := c.doTransferRequest(req)
		if err != nil {
			return nil, err
		}
		var envelope apiEnvelope
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, fmt.Errorf("%w: decode wallet statement envelope", ErrInvalidResponse)
		}
		if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") {
			return nil, fmt.Errorf("%w: wallet statement request was not successful", ErrInvalidResponse)
		}
		if len(bytes.TrimSpace(envelope.Data)) == 0 ||
			string(bytes.TrimSpace(envelope.Data)) == "null" {
			break
		}
		var data rawWalletStatementData
		if err := json.Unmarshal(envelope.Data, &data); err != nil {
			return nil, fmt.Errorf("%w: decode wallet statement data", ErrInvalidResponse)
		}
		for _, txn := range data.Transactions {
			txnCurrency := strings.ToUpper(strings.TrimSpace(txn.Currency))
			if txnCurrency == "" {
				txnCurrency = currency
			}
			if !isValidAssetCurrency(txnCurrency) {
				return nil, fmt.Errorf("%w: wallet statement currency is invalid", ErrInvalidResponse)
			}
			amountMinor, err := parseDecimalMinor(txn.Amount, assetDecimals(txnCurrency), roundHalfUp)
			if err != nil || amountMinor < 0 {
				return nil, fmt.Errorf("%w: wallet statement amount is invalid", ErrInvalidResponse)
			}
			all = append(all, WalletStatementTransaction{
				Type:            strings.ToUpper(strings.TrimSpace(txn.Type)),
				Currency:        txnCurrency,
				Reference:       strings.TrimSpace(txn.Reference),
				Remarks:         strings.TrimSpace(txn.Remarks),
				Date:            strings.TrimSpace(txn.Date),
				TransactionType: strings.ToLower(strings.TrimSpace(txn.TransactionType)),
				StatementType:   strings.ToLower(strings.TrimSpace(txn.StatementType)),
				AmountMinor:     amountMinor,
			})
		}
		totalPages := data.PageInfo.TotalPages
		if totalPages <= 0 || len(data.Transactions) == 0 || page >= totalPages {
			break
		}
	}
	return all, nil
}

type TransferFeeResult struct {
	FeeMinor            int64
	Currency            string
	FeeType             string
	AmountMinusFeeMinor int64
	FeePercentage       string
}

// GetTransferFee queries the fee for a transfer, payout, or conversion.
// transferType is one of account, mobilemoney, crypto, or wallet.
func (c *Client) GetTransferFee(
	ctx context.Context,
	amountMinor int64,
	currency string,
	debitCurrency string,
	transferType string,
) (*TransferFeeResult, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}
	currency = strings.ToUpper(strings.TrimSpace(currency))
	debitCurrency = strings.ToUpper(strings.TrimSpace(debitCurrency))
	if amountMinor <= 0 || !isValidAssetCurrency(currency) {
		return nil, fmt.Errorf("%w: invalid transfer fee query", ErrInvalidRequest)
	}
	amount, err := formatMinorAmount(amountMinor, currency)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	params.Set("amount", amount)
	params.Set("currency", currency)
	if strings.TrimSpace(transferType) != "" {
		params.Set("type", strings.ToLower(strings.TrimSpace(transferType)))
	}
	if debitCurrency != "" {
		if !isValidAssetCurrency(debitCurrency) {
			return nil, fmt.Errorf("%w: invalid debit_currency", ErrInvalidRequest)
		}
		params.Set("debit_currency", debitCurrency)
	}
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		c.baseURL+"/transfers/fee?"+params.Encode(),
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build transfer fee request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Accept", "application/json")
	body, err := c.doTransferRequest(req)
	if err != nil {
		return nil, err
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode transfer fee envelope", ErrInvalidResponse)
	}
	if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") {
		return nil, fmt.Errorf("%w: transfer fee request was not successful", ErrInvalidResponse)
	}
	entries, err := parseFeeEntries(envelope.Data)
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("%w: transfer fee response is empty", ErrInvalidResponse)
	}
	// Prefer an entry matching the requested currency; otherwise use the first.
	entry := entries[0]
	for _, candidate := range entries {
		if strings.EqualFold(strings.TrimSpace(candidate.Currency), currency) {
			entry = candidate
			break
		}
	}
	feeCurrency := strings.ToUpper(strings.TrimSpace(entry.Currency))
	if feeCurrency == "" {
		feeCurrency = transferFeeCurrency(currency, debitCurrency)
	}
	if !isValidAssetCurrency(feeCurrency) {
		return nil, fmt.Errorf("%w: transfer fee currency is invalid", ErrInvalidResponse)
	}
	feeMinor, err := parseDecimalMinor(entry.Fee, assetDecimals(feeCurrency), roundHalfUp)
	if err != nil || feeMinor < 0 {
		return nil, fmt.Errorf("%w: transfer fee is invalid", ErrInvalidResponse)
	}
	minusFeeMinor := int64(0)
	if amountPresent(entry.AmountMinusFee) {
		minusFeeMinor, err = parseDecimalMinor(entry.AmountMinusFee, assetDecimals(feeCurrency), roundHalfUp)
		if err != nil || minusFeeMinor < 0 {
			return nil, fmt.Errorf("%w: transfer fee amount_minus_fee is invalid", ErrInvalidResponse)
		}
	}
	return &TransferFeeResult{
		FeeMinor:            feeMinor,
		Currency:            feeCurrency,
		FeeType:             strings.TrimSpace(entry.FeeType),
		AmountMinusFeeMinor: minusFeeMinor,
		FeePercentage:       strings.TrimSpace(entry.FeePercentage),
	}, nil
}

type rawFeeEntry struct {
	Currency       string          `json:"currency"`
	FeeType        string          `json:"fee_type"`
	Fee            json.RawMessage `json:"fee"`
	AmountMinusFee json.RawMessage `json:"amount_minus_fee"`
	FeePercentage  string          `json:"fee_percentage"`
}

func parseFeeEntries(raw json.RawMessage) ([]rawFeeEntry, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, fmt.Errorf("%w: transfer fee data is empty", ErrInvalidResponse)
	}
	if trimmed[0] == '[' {
		var entries []rawFeeEntry
		if err := json.Unmarshal(trimmed, &entries); err != nil {
			return nil, fmt.Errorf("%w: decode transfer fee data", ErrInvalidResponse)
		}
		return entries, nil
	}
	var entry rawFeeEntry
	if err := json.Unmarshal(trimmed, &entry); err != nil {
		return nil, fmt.Errorf("%w: decode transfer fee data", ErrInvalidResponse)
	}
	return []rawFeeEntry{entry}, nil
}

type TransferRateResult struct {
	SourceCurrency         string
	SourceAmountMinor      int64
	DestinationCurrency    string
	DestinationAmountMinor int64
	Rate                   string
}

// GetTransferRate queries Flutterwave's FX rate for a destination amount and
// returns the required source wallet debit amount in integer minor units. The
// source amount is rounded up (ceil) so the merchant debits enough to cover the
// destination transfer.
func (c *Client) GetTransferRate(
	ctx context.Context,
	destinationAmountMinor int64,
	destinationCurrency string,
	sourceCurrency string,
) (*TransferRateResult, error) {
	if c == nil || strings.TrimSpace(c.secretKey) == "" {
		return nil, ErrNotConfigured
	}
	dest := strings.ToUpper(strings.TrimSpace(destinationCurrency))
	source := strings.ToUpper(strings.TrimSpace(sourceCurrency))
	if destinationAmountMinor <= 0 || !isValidAssetCurrency(dest) || !isValidAssetCurrency(source) {
		return nil, fmt.Errorf("%w: invalid transfer rate query", ErrInvalidRequest)
	}
	amount, err := formatMinorAmount(destinationAmountMinor, dest)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	params.Set("amount", amount)
	params.Set("destination_currency", dest)
	params.Set("source_currency", source)
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		c.baseURL+"/transfers/rates?"+params.Encode(),
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("flutterwave: build transfer rate request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.secretKey)
	req.Header.Set("Accept", "application/json")
	body, err := c.doTransferRequest(req)
	if err != nil {
		return nil, err
	}
	var envelope apiEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return nil, fmt.Errorf("%w: decode transfer rate envelope", ErrInvalidResponse)
	}
	if !strings.EqualFold(strings.TrimSpace(envelope.Status), "success") ||
		len(bytes.TrimSpace(envelope.Data)) == 0 {
		return nil, fmt.Errorf("%w: transfer rate request was not successful", ErrInvalidResponse)
	}
	var data struct {
		Rate   json.RawMessage `json:"rate"`
		Source struct {
			Currency string          `json:"currency"`
			Amount   json.RawMessage `json:"amount"`
		} `json:"source"`
		Destination struct {
			Currency string          `json:"currency"`
			Amount   json.RawMessage `json:"amount"`
		} `json:"destination"`
	}
	if err := json.Unmarshal(envelope.Data, &data); err != nil {
		return nil, fmt.Errorf("%w: decode transfer rate data", ErrInvalidResponse)
	}
	sourceCur := strings.ToUpper(strings.TrimSpace(data.Source.Currency))
	if sourceCur == "" {
		sourceCur = source
	}
	destCur := strings.ToUpper(strings.TrimSpace(data.Destination.Currency))
	if destCur == "" {
		destCur = dest
	}
	if sourceCur != source || destCur != dest {
		return nil, fmt.Errorf("%w: transfer rate currencies do not match request", ErrInvalidResponse)
	}
	sourceAmount, err := parseDecimalMinor(data.Source.Amount, assetDecimals(sourceCur), roundCeil)
	if err != nil || sourceAmount <= 0 {
		return nil, fmt.Errorf("%w: transfer rate source amount is invalid", ErrInvalidResponse)
	}
	destAmount, err := parseDecimalMinor(data.Destination.Amount, assetDecimals(destCur), roundHalfUp)
	if err != nil || destAmount <= 0 {
		return nil, fmt.Errorf("%w: transfer rate destination amount is invalid", ErrInvalidResponse)
	}
	rate := strings.TrimSpace(string(data.Rate))
	if strings.HasPrefix(rate, "\"") {
		var parsed string
		if err := json.Unmarshal(data.Rate, &parsed); err == nil {
			rate = strings.TrimSpace(parsed)
		}
	}
	if rate == "" || rate == "null" {
		return nil, fmt.Errorf("%w: transfer rate is missing", ErrInvalidResponse)
	}
	if _, err := strconv.ParseFloat(rate, 64); err != nil {
		return nil, fmt.Errorf("%w: transfer rate is invalid", ErrInvalidResponse)
	}
	return &TransferRateResult{
		SourceCurrency:         sourceCur,
		SourceAmountMinor:      sourceAmount,
		DestinationCurrency:    destCur,
		DestinationAmountMinor: destAmount,
		Rate:                   rate,
	}, nil
}
