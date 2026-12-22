package flutterwave

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInitiateTransferConversionAndStablecoinRequests(t *testing.T) {
	t.Run("fiat to stablecoin conversion includes debit_currency and 6-decimal amount", func(t *testing.T) {
		var captured map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := json.Marshal(map[string]any{"": ""})
			_ = body
			var decoded map[string]any
			dec := json.NewDecoder(r.Body)
			dec.UseNumber()
			if err := dec.Decode(&decoded); err != nil {
				t.Errorf("decode: %v", err)
			}
			captured = decoded
			fmt.Fprint(w, `{
				"status":"success",
				"data":{
					"id": 777,
					"reference":"top1-convert-1",
					"status":"NEW",
					"currency":"USDC",
					"debit_currency":"NGN",
					"amount": 100,
					"fee": 1.5,
					"meta": {"debit_currency_amount": 154000}
				}
			}`)
		}))
		defer server.Close()
		client := NewClient("secret", "", "", "", server.URL)
		result, err := client.InitiateTransfer(context.Background(), InitiateTransferInput{
			Reference:     "top1-convert-1",
			AmountMinor:   100_000_000, // 100 USDC
			Currency:      "USDC",
			DebitCurrency: "NGN",
			AccountBank:   "flutterwave",
			AccountNumber: "6940672",
			Narration:     "Top1 conversion",
		})
		if err != nil {
			t.Fatalf("InitiateTransfer conversion: %v", err)
		}
		if captured["account_bank"] != "flutterwave" || captured["account_number"] != "6940672" {
			t.Fatalf("captured = %#v", captured)
		}
		if captured["debit_currency"] != "NGN" || captured["currency"] != "USDC" {
			t.Fatalf("currencies = %#v", captured)
		}
		if amount, ok := captured["amount"].(json.Number); !ok || amount.String() != "100" {
			t.Fatalf("amount = %#v", captured["amount"])
		}
		if result.Currency != "USDC" || result.DebitCurrency != "NGN" ||
			result.AmountMinor != 100_000_000 || result.FeeMinor != 1_500_000 ||
			result.FeeCurrency != "USDC" || result.DebitAmountMinor != 15_400_000 {
			t.Fatalf("result = %+v", result)
		}
	})

	t.Run("stablecoin payout to external wallet", func(t *testing.T) {
		var captured map[string]any
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var decoded map[string]any
			dec := json.NewDecoder(r.Body)
			dec.UseNumber()
			_ = dec.Decode(&decoded)
			captured = decoded
			fmt.Fprint(w, `{"status":"success","data":{"id":888,"reference":"top1-payout-1","status":"NEW","currency":"USDT","amount":50,"fee":1.5}}`)
		}))
		defer server.Close()
		client := NewClient("secret", "", "", "", server.URL)
		result, err := client.InitiateTransfer(context.Background(), InitiateTransferInput{
			Reference:     "top1-payout-1",
			AmountMinor:   50_000_000,
			Currency:      "USDT",
			AccountBank:   "POLYGON",
			AccountNumber: "0x742d35Cc6634C0532925a3b844Bc454e4438f44e",
			Narration:     "Top1 payout",
		})
		if err != nil {
			t.Fatalf("InitiateTransfer stablecoin payout: %v", err)
		}
		if captured["account_bank"] != "POLYGON" || captured["currency"] != "USDT" {
			t.Fatalf("captured = %#v", captured)
		}
		if amount, ok := captured["amount"].(json.Number); !ok || amount.String() != "50" {
			t.Fatalf("amount = %#v", captured["amount"])
		}
		if _, exists := captured["debit_currency"]; exists {
			t.Fatalf("stablecoin payout unexpectedly sent debit_currency: %#v", captured)
		}
		if result.AmountMinor != 50_000_000 || result.FeeMinor != 1_500_000 || result.FeeCurrency != "USDT" {
			t.Fatalf("result = %+v", result)
		}
	})

	t.Run("stablecoin payout rejects invalid address and unsupported network", func(t *testing.T) {
		base := InitiateTransferInput{
			Reference:     "top1-payout-2",
			AmountMinor:   10_000_000,
			Currency:      "USDC",
			AccountBank:   "POLYGON",
			AccountNumber: "not-an-address",
			Narration:     "Top1 payout",
		}
		client := NewClient("secret", "", "", "", "http://127.0.0.1:1")
		if _, err := client.InitiateTransfer(context.Background(), base); err == nil || !strings.Contains(err.Error(), "wallet address") {
			t.Fatalf("invalid address error = %v", err)
		}
		base.AccountBank = "TRON"
		base.AccountNumber = "0x742d35Cc6634C0532925a3b844Bc454e4438f44e"
		if _, err := client.InitiateTransfer(context.Background(), base); err == nil || !strings.Contains(err.Error(), "network") {
			t.Fatalf("unsupported network error = %v", err)
		}
	})
}

func TestStablecoinCapabilitiesAndFeeAndRate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/stablecoin/capabilities":
			fmt.Fprint(w, `{
				"status":"success",
				"data":{
					"outbound_networks_per_currency":{
						"solana":["USDT","USDC"],
						"ethereum":["USDT","USDC","RLUSD"],
						"base":["USDC"],
						"polygon":["USDT","USDC"]
					},
					"crypto_currencies":["USDT","USDC","RLUSD"],
					"stable_coin_allowed_currency_pairs":[
						{"debit_currency":"NGN","credit_currency":"USDC"},
						{"debit_currency":"USDC","credit_currency":"NGN"}
					],
					"inbound_networks_and_wallet_address_per_currency":[
						{"network":"eth_mainnet","currency":"RLUSD","address":"0xRL"},
						{"network":"polygon_mainnet","currency":"USDC","address":"0xUSDC"},
						{"network":"polygon_mainnet","currency":"USDT","address":"0xUSDT"}
					]
				}
			}`)
		case "/transfers/fee":
			if r.URL.Query().Get("amount") != "100" || r.URL.Query().Get("currency") != "USDC" ||
				r.URL.Query().Get("debit_currency") != "NGN" || r.URL.Query().Get("type") != "wallet" {
				t.Errorf("fee query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{
				"status":"success",
				"data":[{"currency":"USDC","fee_type":"percentage","fee":1.5,"amount_minus_fee":98.5,"fee_percentage":"1.50%"}]
			}`)
		case "/transfers/rates":
			if r.URL.Query().Get("amount") != "100" || r.URL.Query().Get("destination_currency") != "USDC" ||
				r.URL.Query().Get("source_currency") != "NGN" {
				t.Errorf("rate query = %s", r.URL.RawQuery)
			}
			fmt.Fprint(w, `{
				"status":"success",
				"data":{
					"rate": 0.000694329,
					"source":{"currency":"NGN","amount":144023.925},
					"destination":{"currency":"USDC","amount":100}
				}
			}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := NewClient("secret", "", "", "", server.URL)
	ctx := context.Background()
	caps, err := client.GetStablecoinCapabilities(ctx)
	if err != nil {
		t.Fatalf("GetStablecoinCapabilities: %v", err)
	}
	if len(caps.InboundAddresses) != 3 {
		t.Fatalf("inbound addresses = %+v", caps.InboundAddresses)
	}
	if caps.InboundAddresses[1].Network != "POLYGON" || caps.InboundAddresses[1].Currency != "USDC" {
		t.Fatalf("inbound address = %+v", caps.InboundAddresses[1])
	}
	if _, ok := caps.OutboundNetworksPerCurrency["ETHEREUM"]; !ok {
		t.Fatalf("outbound networks = %+v", caps.OutboundNetworksPerCurrency)
	}
	fee, err := client.GetTransferFee(ctx, 100_000_000, "USDC", "NGN", "wallet")
	if err != nil {
		t.Fatalf("GetTransferFee: %v", err)
	}
	if fee.Currency != "USDC" || fee.FeeMinor != 1_500_000 || fee.AmountMinusFeeMinor != 98_500_000 || fee.FeePercentage != "1.50%" {
		t.Fatalf("fee = %+v", fee)
	}
	rate, err := client.GetTransferRate(ctx, 100_000_000, "USDC", "NGN")
	if err != nil {
		t.Fatalf("GetTransferRate: %v", err)
	}
	if rate.SourceCurrency != "NGN" || rate.DestinationCurrency != "USDC" ||
		rate.SourceAmountMinor != 14_402_393 || rate.DestinationAmountMinor != 100_000_000 ||
		rate.Rate != "0.000694329" {
		t.Fatalf("rate = %+v", rate)
	}
}

func TestListWalletStatementPaginates(t *testing.T) {
	pages := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wallet/statement" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.URL.Query().Get("currency") != "USDT" || r.URL.Query().Get("type") != "C" {
			t.Errorf("query = %s", r.URL.RawQuery)
		}
		pages++
		if pages == 1 {
			fmt.Fprint(w, `{
				"status":"success",
				"data":{
					"page_info":{"total_pages":2,"current_page":1},
					"transactions":[
						{"type":"C","amount":"7.00","currency":"USDT","reference":"0xabc12345","transaction_type":"funding"}
					]
				}
			}`)
			return
		}
		fmt.Fprint(w, `{
			"status":"success",
			"data":{
				"page_info":{"total_pages":2,"current_page":2},
				"transactions":[
					{"type":"C","amount":3.5,"currency":"USDT","reference":"0xdef67890","transaction_type":"funding"}
				]
			}
		}`)
	}))
	defer server.Close()
	client := NewClient("secret", "", "", "", server.URL)
	transactions, err := client.ListWalletStatement(context.Background(), WalletStatementQuery{
		From: "2026-12-01", To: "2026-12-18", Currency: "USDT", Type: "C",
	})
	if err != nil {
		t.Fatalf("ListWalletStatement: %v", err)
	}
	if pages != 2 || len(transactions) != 2 {
		t.Fatalf("pages=%d transactions=%+v", pages, transactions)
	}
	if transactions[0].AmountMinor != 7_000_000 || transactions[1].AmountMinor != 3_500_000 {
		t.Fatalf("transactions = %+v", transactions)
	}
}
