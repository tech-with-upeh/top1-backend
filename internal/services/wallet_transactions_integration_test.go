package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"
)

func TestIntegrationWalletTransactionDetailReceiptAndSettlementProjection(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	h := newFlutterwaveHarness(t)
	h.ledgerService.SetAuthRepository(repo.NewAuthRepository(pool))
	userID := createLedgerTestUser(t, pool)
	otherUserID := createLedgerTestUser(t, pool)

	const amount int64 = 12500
	intent := createFlutterwaveTestIntent(t, ctx, h, userID, models.CurrencyNGN, amount)
	transactionID := flutterwaveTestTransactionID()
	h.provider.setVerify(func(ctx context.Context, id int64) (*flutterwave.TransactionVerification, error) {
		return &flutterwave.TransactionVerification{
			ID:          transactionID,
			TxRef:       intent.TxRef,
			FlwRef:      fmt.Sprintf("FLW-DETAIL-%d", transactionID),
			Status:      "successful",
			Currency:    models.CurrencyNGN,
			AmountMinor: amount,
			PaymentType: "card",
		}, nil
	})
	payload := flutterwaveChargePayload(
		t, transactionID, intent.TxRef, "successful", "NGN", "detail-receipt",
	)
	if _, err := h.service.HandleWebhook(ctx, payload, "test-webhook-hash"); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	eventID := h.enqueuer.queued()[0].eventID
	if err := h.service.ProcessWebhook(ctx, eventID); err != nil {
		t.Fatalf("ProcessWebhook: %v", err)
	}

	assertWalletBalance(t, ctx, h.ledgerService, userID, models.CurrencyNGN, 0, amount)
	if got := countLedgerTransactionsForKey(t, pool, "flutterwave:settle:intent:"+intent.ID.String()); got != 1 {
		t.Fatalf("settlement ledger transactions = %d, want 1", got)
	}

	list, err := h.ledgerService.WalletTransactions(ctx, userID.String(), models.CurrencyNGN, 20, 0)
	if err != nil {
		t.Fatalf("WalletTransactions: %v", err)
	}
	if len(list.Transactions) != 1 {
		t.Fatalf("wallet transactions = %d, want 1 logical top-up entry: %+v", len(list.Transactions), list.Transactions)
	}
	entry := list.Transactions[0]
	if entry.Status != "settled" ||
		entry.WalletBucket != models.WalletBucketAvailable ||
		entry.Type != "wallet_topup" ||
		entry.PaymentMethod != "card" ||
		entry.Provider != models.PaymentProviderFlutterwave ||
		entry.ProviderTransactionID != fmt.Sprintf("%d", transactionID) ||
		entry.TxRef != intent.TxRef ||
		entry.ProviderReference != fmt.Sprintf("FLW-DETAIL-%d", transactionID) ||
		entry.AmountMinor != amount ||
		entry.SettlementTransactionID == nil ||
		entry.SettledAt == nil {
		t.Fatalf("settled wallet entry = %+v", entry)
	}

	detail, err := h.ledgerService.WalletTransaction(
		ctx,
		userID.String(),
		entry.TransactionID.String(),
	)
	if err != nil {
		t.Fatalf("WalletTransaction: %v", err)
	}
	if detail.Status != "settled" ||
		detail.WalletBucket != models.WalletBucketAvailable ||
		detail.Type != "wallet_topup" ||
		detail.PaymentMethod != "card" ||
		detail.Provider != models.PaymentProviderFlutterwave ||
		detail.ProviderTransactionID != fmt.Sprintf("%d", transactionID) ||
		detail.ProviderReference != fmt.Sprintf("FLW-DETAIL-%d", transactionID) ||
		detail.TxRef != intent.TxRef ||
		detail.AmountMinor != amount ||
		detail.Direction != models.LedgerDirectionCredit ||
		detail.SettlementTransactionID == nil ||
		detail.SettledAt == nil ||
		len(detail.Entries) != 1 ||
		detail.Entries[0].WalletBucket != models.WalletBucketPending ||
		detail.Entries[0].Direction != models.LedgerDirectionCredit ||
		detail.Entries[0].AmountMinor != amount ||
		detail.Metadata["source"] != "wallet_topup" ||
		detail.Metadata["payment_method"] != "card" {
		t.Fatalf("wallet transaction detail = %+v", detail)
	}
	if detail.CreatedAt.IsZero() || detail.Entries[0].CreatedAt.IsZero() {
		t.Fatalf("detail timestamps missing: %+v", detail)
	}

	if _, err := h.ledgerService.WalletTransaction(
		ctx,
		otherUserID.String(),
		entry.TransactionID.String(),
	); !errors.Is(err, ErrLedgerTransactionNotFound) {
		t.Fatalf("other user detail error = %v, want ErrLedgerTransactionNotFound", err)
	}
	if _, err := h.ledgerService.WalletReceipt(
		ctx,
		otherUserID.String(),
		entry.TransactionID.String(),
	); !errors.Is(err, ErrLedgerTransactionNotFound) {
		t.Fatalf("other user receipt error = %v, want ErrLedgerTransactionNotFound", err)
	}
	if _, err := h.ledgerService.WalletTransaction(ctx, userID.String(), "bad-id"); !errors.Is(err, ErrLedgerInvalidTransactionID) {
		t.Fatalf("bad transaction id error = %v, want ErrLedgerInvalidTransactionID", err)
	}

	receipt, err := h.ledgerService.WalletReceipt(ctx, userID.String(), entry.TransactionID.String())
	if err != nil {
		t.Fatalf("WalletReceipt: %v", err)
	}
	if receipt.ReceiptNumber != "RCPT-"+strings.ToUpper(entry.TransactionID.String()) ||
		receipt.AmountMinor != amount ||
		receipt.AmountDisplay != "NGN 125.00" ||
		receipt.Currency != models.CurrencyNGN ||
		receipt.Status != "settled" ||
		receipt.Type != "wallet_topup" ||
		receipt.PaymentMethod != "card" ||
		receipt.ProviderTransactionID != fmt.Sprintf("%d", transactionID) ||
		receipt.ProviderReference != fmt.Sprintf("FLW-DETAIL-%d", transactionID) ||
		receipt.User.ID != userID ||
		receipt.User.Email == "" ||
		receipt.User.FirstName == "" ||
		receipt.IssuedAt.IsZero() {
		t.Fatalf("receipt = %+v", receipt)
	}

	pdf, filename, err := h.ledgerService.WalletReceiptPDF(ctx, userID.String(), entry.TransactionID.String())
	if err != nil {
		t.Fatalf("WalletReceiptPDF: %v", err)
	}
	if filename != "receipt-"+entry.TransactionID.String()+".pdf" {
		t.Fatalf("pdf filename = %q", filename)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4")) ||
		!bytes.Contains(pdf, []byte("Top1 Wallet Receipt")) ||
		!bytes.Contains(pdf, []byte("NGN 125.00")) ||
		!bytes.HasSuffix(bytes.TrimSpace(pdf), []byte("%%EOF")) {
		t.Fatalf("unexpected PDF payload: %q", pdf[:minIntForTest(len(pdf), 200)])
	}
}

func TestIntegrationWalletTransactionPendingFundingWithoutSettlement(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	ledgerRepo := repo.NewLedgerRepository(pool)
	ledgerService := NewLedgerService(ledgerRepo)
	userID := createLedgerTestUser(t, pool)
	if _, err := ledgerRepo.EnsureUserWallets(ctx, userID); err != nil {
		t.Fatalf("ensure wallets: %v", err)
	}
	pendingAccountID, _, err := ledgerRepo.GetWalletAccountIDs(ctx, userID, models.CurrencyNGN)
	if err != nil {
		t.Fatalf("get wallet accounts: %v", err)
	}
	clearingAccount, err := ledgerService.EnsureAccount(
		ctx,
		repo.ProviderClearingAccountKey(models.PaymentProviderFlutterwave, models.CurrencyNGN),
		models.LedgerAccountTypeProviderClearing,
		models.CurrencyNGN,
		nil,
		nil,
	)
	if err != nil {
		t.Fatalf("ensure clearing: %v", err)
	}
	intentID := uuid.New().String()
	posted, _, err := ledgerService.Post(ctx, PostingRequest{
		IdempotencyKey: "flutterwave:charge:intent:" + intentID,
		Description:    "Pending funding without settlement",
		Currency:       models.CurrencyNGN,
		Metadata: map[string]any{
			"provider":       models.PaymentProviderFlutterwave,
			"source":         "wallet_topup",
			"payment_method": "bank_transfer",
			"intent_id":      intentID,
			"tx_ref":         "top1-pending-test",
		},
		Entries: []PostingEntry{
			{AccountID: clearingAccount.ID, Direction: models.LedgerDirectionDebit, AmountMinor: 4500},
			{AccountID: pendingAccountID, Direction: models.LedgerDirectionCredit, AmountMinor: 4500},
		},
	})
	if err != nil {
		t.Fatalf("post pending funding: %v", err)
	}
	list, err := ledgerService.WalletTransactions(ctx, userID.String(), models.CurrencyNGN, 20, 0)
	if err != nil {
		t.Fatalf("WalletTransactions: %v", err)
	}
	if len(list.Transactions) != 1 || list.Transactions[0].Status != "pending" ||
		list.Transactions[0].WalletBucket != models.WalletBucketPending ||
		list.Transactions[0].PaymentMethod != "bank_transfer" {
		t.Fatalf("pending transaction list = %+v", list.Transactions)
	}
	detail, err := ledgerService.WalletTransaction(ctx, userID.String(), posted.ID.String())
	if err != nil {
		t.Fatalf("WalletTransaction pending: %v", err)
	}
	if detail.Status != "pending" ||
		detail.WalletBucket != models.WalletBucketPending ||
		detail.SettlementTransactionID != nil ||
		detail.SettledAt != nil {
		t.Fatalf("pending detail = %+v", detail)
	}
}

func minIntForTest(a, b int) int {
	if a < b {
		return a
	}
	return b
}
