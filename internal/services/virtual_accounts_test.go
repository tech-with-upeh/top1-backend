package services

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"top1/internal/models"
	"top1/internal/repo"
	"top1/internal/services/flutterwave"

	"github.com/jackc/pgx/v5/pgxpool"
)

type fakeVirtualAccountProvider struct {
	enabled  bool
	mu       sync.Mutex
	calls    int
	inputs   []flutterwave.CreateStaticVirtualAccountInput
	createFn func(context.Context, flutterwave.CreateStaticVirtualAccountInput) (*flutterwave.StaticVirtualAccount, error)
}

func (f *fakeVirtualAccountProvider) Enabled() bool {
	return f != nil && f.enabled
}

func (f *fakeVirtualAccountProvider) CreateStaticVirtualAccount(
	ctx context.Context,
	input flutterwave.CreateStaticVirtualAccountInput,
) (*flutterwave.StaticVirtualAccount, error) {
	f.mu.Lock()
	f.calls++
	f.inputs = append(f.inputs, input)
	fn := f.createFn
	f.mu.Unlock()

	if fn != nil {
		return fn(ctx, input)
	}
	return successfulStaticVirtualAccount(), nil
}

func (f *fakeVirtualAccountProvider) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeVirtualAccountProvider) recordedInputs() []flutterwave.CreateStaticVirtualAccountInput {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]flutterwave.CreateStaticVirtualAccountInput(nil), f.inputs...)
}

func successfulStaticVirtualAccount() *flutterwave.StaticVirtualAccount {
	return &flutterwave.StaticVirtualAccount{
		AccountNumber:   "0123456789",
		BankName:        "WEMA BANK",
		OrderRef:        "ORD-" + uuid.New().String(),
		FLWRef:          "FLW-" + uuid.New().String(),
		ResponseCode:    "02",
		ResponseMessage: "Account created successfully",
	}
}

func createVirtualAccountTestUser(
	t *testing.T,
	pool *pgxpool.Pool,
	firstName string,
	lastName string,
	phone string,
) uuid.UUID {
	t.Helper()

	id := uuid.New()
	email := fmt.Sprintf("va-test-%s@example.com", id.String())
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := pool.Exec(ctx, `
		INSERT INTO users (id, first_name, last_name, email, phone_number, password_hash, active, verified)
		VALUES ($1, $2, $3, $4, NULLIF($5, ''), 'not-a-real-hash', TRUE, TRUE)
	`, ledgerTestPGUUID(id), firstName, lastName, email, phone)
	if err != nil {
		t.Fatalf("create virtual account test user: %v", err)
	}
	return id
}

func newVirtualAccountTestDeps(
	pool *pgxpool.Pool,
	provider *fakeVirtualAccountProvider,
	key string,
) (*FlutterwaveVirtualAccountService, *repo.FlutterwaveRepository) {
	payments := repo.NewFlutterwaveRepository(pool)
	authRepo := repo.NewAuthRepository(pool)
	return NewFlutterwaveVirtualAccountService(payments, authRepo, provider, key), payments
}

func TestIntegrationVirtualAccountProvisionReuseAndStorage(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	keyHex := testPaymentsEncryptionKeyHex()
	key, err := parsePaymentsEncryptionKey(keyHex)
	if err != nil {
		t.Fatalf("parse test key: %v", err)
	}

	provider := &fakeVirtualAccountProvider{enabled: true}
	service, payments := newVirtualAccountTestDeps(pool, provider, keyHex)

	userID := createVirtualAccountTestUser(t, pool, "Ada", "Lovelace", "+2348012345678")
	const bvn = "12345678901"
	const nextNIN = "98765432109"

	if _, err := service.GetVirtualAccount(ctx, userID.String()); !errors.Is(err, ErrVirtualAccountNotFound) {
		t.Fatalf("GetVirtualAccount before provisioning error = %v, want ErrVirtualAccountNotFound", err)
	}

	// Skipping bank-transfer setup leaves the user with the normal ledger and
	// no virtual-account row. First-time provisioning without identity fails
	// before any provider call or database write.
	if _, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), "", ""); !errors.Is(err, ErrVirtualAccountInvalidIdentity) {
		t.Fatalf("empty opt-in error = %v, want ErrVirtualAccountInvalidIdentity", err)
	}
	if provider.callCount() != 0 {
		t.Fatalf("provider calls without identity = %d, want 0", provider.callCount())
	}
	if _, err := service.GetVirtualAccount(ctx, userID.String()); !errors.Is(err, ErrVirtualAccountNotFound) {
		t.Fatalf("GetVirtualAccount after empty opt-in error = %v, want ErrVirtualAccountNotFound", err)
	}

	account, created, err := service.ProvisionVirtualAccount(ctx, userID.String(), bvn, "")
	if err != nil {
		t.Fatalf("ProvisionVirtualAccount: %v", err)
	}
	if !created {
		t.Fatal("created = false, want true")
	}
	if account.ID == uuid.Nil() ||
		account.UserID != userID ||
		account.Provider != models.PaymentProviderFlutterwave ||
		account.Currency != models.CurrencyNGN ||
		account.Status != models.FlutterwaveVirtualAccountStatusActive ||
		account.AccountNumber == nil || *account.AccountNumber != "0123456789" ||
		account.BankName == nil || *account.BankName != "WEMA BANK" ||
		account.OrderRef == nil || *account.OrderRef == "" ||
		account.ProviderReference == nil || *account.ProviderReference == "" ||
		account.ProvisionedAt == nil {
		t.Fatalf("provisioned account = %+v", account)
	}
	wantTxRef := "top1-va-" + userID.String()
	if account.TxRef != wantTxRef {
		t.Fatalf("tx_ref = %q, want %q", account.TxRef, wantTxRef)
	}

	inputs := provider.recordedInputs()
	if len(inputs) != 1 {
		t.Fatalf("provider calls = %d, want 1", len(inputs))
	}
	input := inputs[0]
	if input.Email != fmt.Sprintf("va-test-%s@example.com", userID.String()) ||
		input.FirstName != "Ada" ||
		input.LastName != "Lovelace" ||
		input.PhoneNumber != "+2348012345678" ||
		input.TxRef != wantTxRef ||
		input.Narration != "Top1 wallet funding" ||
		input.BVN != bvn ||
		input.NIN != "" {
		t.Fatalf("provider input = %+v", input)
	}

	// The stored identity is encrypted at rest and decrypts with the configured
	// key.
	stored, err := payments.GetVirtualAccountByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("reload virtual account: %v", err)
	}
	if stored.IdentityType != models.FlutterwaveVirtualAccountIdentityBVN {
		t.Fatalf("stored identity_type = %q", stored.IdentityType)
	}
	if bytes.Contains(stored.IdentityEncrypted, []byte(bvn)) {
		t.Fatal("stored identity ciphertext contains the plaintext BVN")
	}
	if len(stored.IdentityEncrypted) < 12+16 {
		t.Fatalf("encoded identity ciphertext length = %d, want GCM nonce+tag", len(stored.IdentityEncrypted))
	}
	decrypted, err := decryptPaymentIdentity(stored.IdentityEncrypted, key)
	if err != nil {
		t.Fatalf("decrypt stored identity: %v", err)
	}
	if decrypted != bvn {
		t.Fatalf("decrypted identity = %q, want %q", decrypted, bvn)
	}

	// Client-facing JSON never contains identity type, ciphertext, or errors.
	encoded, err := json.Marshal(account)
	if err != nil {
		t.Fatalf("marshal account: %v", err)
	}
	for _, forbidden := range []string{
		bvn,
		"identity_type",
		"identity_encrypted",
		"last_error",
		keyHex,
	} {
		if bytes.Contains(encoded, []byte(forbidden)) {
			t.Fatalf("account JSON leaked %q: %s", forbidden, encoded)
		}
	}

	// Calling again returns the active account without another provider call
	// and without resubmitting identity.
	reused, created, err := service.ProvisionVirtualAccount(
		ctx,
		userID.String(),
		"",
		"",
	)
	if err != nil {
		t.Fatalf("reuse ProvisionVirtualAccount: %v", err)
	}
	if created {
		t.Fatal("reuse created = true, want false")
	}
	if reused.ID != account.ID ||
		reused.AccountNumber == nil || *reused.AccountNumber != *account.AccountNumber ||
		reused.TxRef != account.TxRef {
		t.Fatalf("reused account = %+v, want existing %+v", reused, account)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls after reuse = %d, want 1", provider.callCount())
	}
	stored, err = payments.GetVirtualAccountByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("reload virtual account after reuse: %v", err)
	}
	if stored.IdentityType != models.FlutterwaveVirtualAccountIdentityBVN {
		t.Fatalf("stored identity_type after reuse = %q, want bvn", stored.IdentityType)
	}
	decrypted, err = decryptPaymentIdentity(stored.IdentityEncrypted, key)
	if err != nil || decrypted != bvn {
		t.Fatalf("stored identity after reuse = %q, %v; want original BVN", decrypted, err)
	}

	got, err := service.GetVirtualAccount(ctx, userID.String())
	if err != nil {
		t.Fatalf("GetVirtualAccount: %v", err)
	}
	if got.ID != account.ID {
		t.Fatalf("GetVirtualAccount id = %s, want %s", got.ID, account.ID)
	}

	// A second user can provision with NIN; only NIN is sent and stored.
	ninUserID := createVirtualAccountTestUser(t, pool, "Grace", "Hopper", "")
	ninAccount, created, err := service.ProvisionVirtualAccount(
		ctx,
		ninUserID.String(),
		"",
		nextNIN,
	)
	if err != nil {
		t.Fatalf("NIN ProvisionVirtualAccount: %v", err)
	}
	if !created || ninAccount.Status != models.FlutterwaveVirtualAccountStatusActive {
		t.Fatalf("NIN account = %+v, created %v", ninAccount, created)
	}
	inputs = provider.recordedInputs()
	if len(inputs) != 2 {
		t.Fatalf("provider calls = %d, want 2", len(inputs))
	}
	ninInput := inputs[1]
	if ninInput.NIN != nextNIN || ninInput.BVN != "" || ninInput.TxRef != "top1-va-"+ninUserID.String() {
		t.Fatalf("NIN provider input = %+v", ninInput)
	}
	ninStored, err := payments.GetVirtualAccountByUserID(ctx, ninUserID)
	if err != nil {
		t.Fatalf("reload NIN virtual account: %v", err)
	}
	if ninStored.IdentityType != models.FlutterwaveVirtualAccountIdentityNIN {
		t.Fatalf("NIN identity_type = %q", ninStored.IdentityType)
	}
	ninPlain, err := decryptPaymentIdentity(ninStored.IdentityEncrypted, key)
	if err != nil || ninPlain != nextNIN {
		t.Fatalf("decrypted NIN identity = %q, %v", ninPlain, err)
	}
}

func TestIntegrationVirtualAccountValidationAndConfiguration(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	keyHex := testPaymentsEncryptionKeyHex()
	userID := createVirtualAccountTestUser(t, pool, "Alan", "Turing", "")

	t.Run("invalid user id", func(t *testing.T) {
		provider := &fakeVirtualAccountProvider{enabled: true}
		service, _ := newVirtualAccountTestDeps(pool, provider, keyHex)
		if _, _, err := service.ProvisionVirtualAccount(ctx, "not-a-uuid", "12345678901", ""); !errors.Is(err, ErrVirtualAccountInvalidUserID) {
			t.Fatalf("error = %v, want ErrVirtualAccountInvalidUserID", err)
		}
		if provider.callCount() != 0 {
			t.Fatal("provider called for invalid user id")
		}
	})

	t.Run("invalid identity combinations", func(t *testing.T) {
		provider := &fakeVirtualAccountProvider{enabled: true}
		service, _ := newVirtualAccountTestDeps(pool, provider, keyHex)
		cases := []struct{ bvn, nin string }{
			{"", ""},
			{"12345678901", "12345678901"},
			{"1234567890", ""},
			{"123456789012", ""},
			{"1234567890a", ""},
			{"", "1234567890"},
			{"", "abcdefghijk"},
		}
		for _, tc := range cases {
			if _, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), tc.bvn, tc.nin); !errors.Is(err, ErrVirtualAccountInvalidIdentity) {
				t.Fatalf("identity (%q,%q) error = %v, want ErrVirtualAccountInvalidIdentity", tc.bvn, tc.nin, err)
			}
		}
		if provider.callCount() != 0 {
			t.Fatal("provider called for invalid identity")
		}
	})

	t.Run("provider disabled", func(t *testing.T) {
		provider := &fakeVirtualAccountProvider{enabled: false}
		service, paymentRepo := newVirtualAccountTestDeps(pool, provider, keyHex)
		if _, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), "12345678901", ""); !errors.Is(err, ErrVirtualAccountNotConfigured) {
			t.Fatalf("error = %v, want ErrVirtualAccountNotConfigured", err)
		}
		if _, err := paymentRepo.GetVirtualAccountByUserID(ctx, userID); !errors.Is(err, repo.ErrVirtualAccountNotFound) {
			t.Fatalf("row created while provider disabled: %v", err)
		}
	})

	t.Run("missing nil provider", func(t *testing.T) {
		payments := repo.NewFlutterwaveRepository(pool)
		service := NewFlutterwaveVirtualAccountService(
			payments,
			repo.NewAuthRepository(pool),
			nil,
			keyHex,
		)
		if _, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), "12345678901", ""); !errors.Is(err, ErrVirtualAccountNotConfigured) {
			t.Fatalf("error = %v, want ErrVirtualAccountNotConfigured", err)
		}
	})

	t.Run("missing encryption key", func(t *testing.T) {
		provider := &fakeVirtualAccountProvider{enabled: true}
		service, paymentRepo := newVirtualAccountTestDeps(pool, provider, "")
		_, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), "12345678901", "")
		if !errors.Is(err, ErrVirtualAccountNotConfigured) {
			t.Fatalf("error = %v, want ErrVirtualAccountNotConfigured", err)
		}
		if provider.callCount() != 0 {
			t.Fatal("provider called without encryption key")
		}
		if _, err := paymentRepo.GetVirtualAccountByUserID(ctx, userID); !errors.Is(err, repo.ErrVirtualAccountNotFound) {
			t.Fatalf("row created without encryption key: %v", err)
		}
	})

	t.Run("invalid encryption key does not leak secret", func(t *testing.T) {
		provider := &fakeVirtualAccountProvider{enabled: true}
		const badKey = "deadbeef-not-a-valid-key"
		service, _ := newVirtualAccountTestDeps(pool, provider, badKey)
		_, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), "12345678901", "")
		if !errors.Is(err, ErrVirtualAccountNotConfigured) {
			t.Fatalf("error = %v, want ErrVirtualAccountNotConfigured", err)
		}
		if strings.Contains(err.Error(), badKey) {
			t.Fatalf("error leaked encryption key: %v", err)
		}
		if provider.callCount() != 0 {
			t.Fatal("provider called with invalid encryption key")
		}
	})

	t.Run("unknown user fails before provider call", func(t *testing.T) {
		missingUserID := uuid.New()
		provider := &fakeVirtualAccountProvider{enabled: true}
		service, paymentRepo := newVirtualAccountTestDeps(pool, provider, keyHex)
		const bvn = "12345678901"
		_, _, err := service.ProvisionVirtualAccount(ctx, missingUserID.String(), bvn, "")
		if err == nil {
			t.Fatal("missing user provisioning unexpectedly succeeded")
		}
		if strings.Contains(err.Error(), bvn) {
			t.Fatalf("missing user error leaked identity: %v", err)
		}
		if provider.callCount() != 0 {
			t.Fatal("provider called for missing user")
		}
		if _, err := paymentRepo.GetVirtualAccountByUserID(ctx, missingUserID); !errors.Is(err, repo.ErrVirtualAccountNotFound) {
			t.Fatalf("virtual account created for missing user: %v", err)
		}
	})

	t.Run("get rejects invalid user id", func(t *testing.T) {
		provider := &fakeVirtualAccountProvider{enabled: true}
		service, _ := newVirtualAccountTestDeps(pool, provider, keyHex)
		if _, err := service.GetVirtualAccount(ctx, "bad-id"); !errors.Is(err, ErrVirtualAccountInvalidUserID) {
			t.Fatalf("GetVirtualAccount error = %v, want ErrVirtualAccountInvalidUserID", err)
		}
	})

}

func TestIntegrationVirtualAccountProviderFailureSanitizedAndRetry(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	keyHex := testPaymentsEncryptionKeyHex()
	key, err := parsePaymentsEncryptionKey(keyHex)
	if err != nil {
		t.Fatalf("parse test key: %v", err)
	}

	userID := createVirtualAccountTestUser(t, pool, "Katherine", "Johnson", "")
	const bvn = "12345678901"
	provider := &fakeVirtualAccountProvider{enabled: true}
	service, payments := newVirtualAccountTestDeps(pool, provider, keyHex)

	provider.createFn = func(ctx context.Context, input flutterwave.CreateStaticVirtualAccountInput) (*flutterwave.StaticVirtualAccount, error) {
		return nil, fmt.Errorf("provider rejected BVN %s with raw upstream detail", bvn)
	}

	_, _, err = service.ProvisionVirtualAccount(ctx, userID.String(), bvn, "")
	if !errors.Is(err, ErrVirtualAccountProviderFailed) {
		t.Fatalf("provider failure error = %v, want ErrVirtualAccountProviderFailed", err)
	}
	if strings.Contains(err.Error(), bvn) {
		t.Fatalf("returned error leaked identity: %v", err)
	}

	failed, err := payments.GetVirtualAccountByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("reload failed virtual account: %v", err)
	}
	if failed.Status != models.FlutterwaveVirtualAccountStatusFailed {
		t.Fatalf("status = %q, want failed", failed.Status)
	}
	if failed.LastError == nil {
		t.Fatal("last_error is nil")
	}
	if strings.Contains(*failed.LastError, bvn) {
		t.Fatalf("last_error leaked identity: %q", *failed.LastError)
	}
	if !strings.Contains(*failed.LastError, "[redacted]") {
		t.Fatalf("last_error was not redacted: %q", *failed.LastError)
	}
	if failed.IdentityType != models.FlutterwaveVirtualAccountIdentityBVN {
		t.Fatalf("identity_type = %q, want bvn", failed.IdentityType)
	}
	storedPlain, err := decryptPaymentIdentity(failed.IdentityEncrypted, key)
	if err != nil || storedPlain != bvn {
		t.Fatalf("stored identity = %q, %v; want %q", storedPlain, err, bvn)
	}
	failedID := failed.ID

	// Invalid provider result marks the attempt failed too and can be retried.
	provider.createFn = func(ctx context.Context, input flutterwave.CreateStaticVirtualAccountInput) (*flutterwave.StaticVirtualAccount, error) {
		return nil, nil
	}
	if _, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), bvn, ""); !errors.Is(err, ErrVirtualAccountProviderFailed) {
		t.Fatalf("nil provider account error = %v, want ErrVirtualAccountProviderFailed", err)
	}
	if provider.callCount() != 2 {
		t.Fatalf("provider calls = %d, want 2", provider.callCount())
	}

	// Retry succeeds using the same row/tx_ref.
	provider.createFn = nil
	active, created, err := service.ProvisionVirtualAccount(ctx, userID.String(), bvn, "")
	if err != nil {
		t.Fatalf("retry ProvisionVirtualAccount: %v", err)
	}
	if !created {
		t.Fatal("retry created = false, want true")
	}
	if active.ID != failedID {
		t.Fatalf("retry row id = %s, want original %s", active.ID, failedID)
	}
	if active.Status != models.FlutterwaveVirtualAccountStatusActive ||
		active.LastError != nil ||
		active.TxRef != "top1-va-"+userID.String() {
		t.Fatalf("retry account = %+v", active)
	}
	if provider.callCount() != 3 {
		t.Fatalf("provider calls after retry = %d, want 3", provider.callCount())
	}
	inputs := provider.recordedInputs()
	if inputs[len(inputs)-1].TxRef != inputs[0].TxRef {
		t.Fatalf("retry tx_ref changed: %q -> %q", inputs[0].TxRef, inputs[len(inputs)-1].TxRef)
	}

	// Provider not-configured error is mapped to the not-configured sentinel.
	otherUserID := createVirtualAccountTestUser(t, pool, "Margaret", "Hamilton", "")
	provider.createFn = func(ctx context.Context, input flutterwave.CreateStaticVirtualAccountInput) (*flutterwave.StaticVirtualAccount, error) {
		return nil, flutterwave.ErrNotConfigured
	}
	if _, _, err := service.ProvisionVirtualAccount(ctx, otherUserID.String(), "12345678901", ""); !errors.Is(err, ErrVirtualAccountNotConfigured) {
		t.Fatalf("not-configured provider error = %v, want ErrVirtualAccountNotConfigured", err)
	}
}

func TestIntegrationVirtualAccountConcurrentProvisioning(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	keyHex := testPaymentsEncryptionKeyHex()
	userID := createVirtualAccountTestUser(t, pool, "Barbara", "Liskov", "")

	started := make(chan struct{})
	release := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()

	provider := &fakeVirtualAccountProvider{enabled: true}
	provider.createFn = func(ctx context.Context, input flutterwave.CreateStaticVirtualAccountInput) (*flutterwave.StaticVirtualAccount, error) {
		close(started)
		select {
		case <-release:
			return successfulStaticVirtualAccount(), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	service, payments := newVirtualAccountTestDeps(pool, provider, keyHex)

	type result struct {
		account *models.FlutterwaveVirtualAccount
		created bool
		err     error
	}
	firstDone := make(chan result, 1)
	go func() {
		account, created, err := service.ProvisionVirtualAccount(
			ctx,
			userID.String(),
			"12345678901",
			"",
		)
		firstDone <- result{account: account, created: created, err: err}
	}()

	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("first provisioning did not reach provider")
	}

	// While the first provider call is in flight, another request gets a clear
	// conflict and never calls the provider.
	if _, _, err := service.ProvisionVirtualAccount(
		ctx,
		userID.String(),
		"",
		"98765432109",
	); !errors.Is(err, ErrVirtualAccountProvisioning) {
		t.Fatalf("concurrent provisioning error = %v, want ErrVirtualAccountProvisioning", err)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls while first in flight = %d, want 1", provider.callCount())
	}
	inProgress, err := payments.GetVirtualAccountByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("reload provisioning account: %v", err)
	}
	if inProgress.Status != models.FlutterwaveVirtualAccountStatusProvisioning ||
		inProgress.IdentityType != models.FlutterwaveVirtualAccountIdentityBVN {
		t.Fatalf("in-progress account = %+v", inProgress)
	}

	close(release)
	released = true

	var first result
	select {
	case first = <-firstDone:
	case <-time.After(5 * time.Second):
		t.Fatal("first provisioning did not finish")
	}
	if first.err != nil {
		t.Fatalf("first provisioning error: %v", first.err)
	}
	if !first.created || first.account.Status != models.FlutterwaveVirtualAccountStatusActive {
		t.Fatalf("first provisioning = %+v, created %v", first.account, first.created)
	}

	// Afterwards the account is reused without another provider call.
	again, created, err := service.ProvisionVirtualAccount(
		ctx,
		userID.String(),
		"12345678901",
		"",
	)
	if err != nil {
		t.Fatalf("post-concurrency reuse error: %v", err)
	}
	if created || again.ID != first.account.ID {
		t.Fatalf("post-concurrency account = %+v, created %v", again, created)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls after reuse = %d, want 1", provider.callCount())
	}

	// The second request's identity did not overwrite the first request's.
	stored, err := payments.GetVirtualAccountByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("reload stored account: %v", err)
	}
	key, err := parsePaymentsEncryptionKey(keyHex)
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}
	plain, err := decryptPaymentIdentity(stored.IdentityEncrypted, key)
	if err != nil || plain != "12345678901" {
		t.Fatalf("stored identity = %q, %v; want first request's BVN", plain, err)
	}
}

func TestIntegrationVirtualAccountReclaimsStaleProvisioning(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	keyHex := testPaymentsEncryptionKeyHex()
	key, err := parsePaymentsEncryptionKey(keyHex)
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}

	userID := createVirtualAccountTestUser(t, pool, "Donald", "Knuth", "")
	provider := &fakeVirtualAccountProvider{enabled: true}
	service, payments := newVirtualAccountTestDeps(pool, provider, keyHex)

	const staleBVN = "11111111111"
	const freshNIN = "22222222222"
	staleCiphertext, err := encryptPaymentIdentity(staleBVN, key)
	if err != nil {
		t.Fatalf("encrypt stale identity: %v", err)
	}
	claimed, ok, err := payments.ClaimVirtualAccountProvisioning(
		ctx,
		repo.ClaimVirtualAccountProvisioningParams{
			UserID:            userID,
			TxRef:             "top1-va-" + userID.String(),
			IdentityType:      models.FlutterwaveVirtualAccountIdentityBVN,
			IdentityEncrypted: staleCiphertext,
		},
	)
	if err != nil || !ok {
		t.Fatalf("claim stale row = %+v, %v, %v", claimed, ok, err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE flutterwave_virtual_accounts
		SET updated_at = CURRENT_TIMESTAMP - INTERVAL '5 minutes'
		WHERE id = $1
	`, ledgerTestPGUUID(claimed.ID)); err != nil {
		t.Fatalf("age provisioning row: %v", err)
	}

	active, created, err := service.ProvisionVirtualAccount(
		ctx,
		userID.String(),
		"",
		freshNIN,
	)
	if err != nil {
		t.Fatalf("reclaim stale provisioning: %v", err)
	}
	if !created || active.ID != claimed.ID || active.Status != models.FlutterwaveVirtualAccountStatusActive {
		t.Fatalf("reclaimed account = %+v, created %v", active, created)
	}
	if provider.callCount() != 1 {
		t.Fatalf("provider calls = %d, want 1", provider.callCount())
	}
	inputs := provider.recordedInputs()
	if inputs[0].NIN != freshNIN || inputs[0].BVN != "" || inputs[0].TxRef != claimed.TxRef {
		t.Fatalf("reclaim provider input = %+v", inputs[0])
	}
	stored, err := payments.GetVirtualAccountByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("reload reclaimed account: %v", err)
	}
	if stored.IdentityType != models.FlutterwaveVirtualAccountIdentityNIN {
		t.Fatalf("identity_type = %q, want nin", stored.IdentityType)
	}
	plain, err := decryptPaymentIdentity(stored.IdentityEncrypted, key)
	if err != nil || plain != freshNIN {
		t.Fatalf("reclaimed identity = %q, %v; want fresh NIN", plain, err)
	}
	if bytes.Contains(stored.IdentityEncrypted, []byte(staleBVN)) {
		t.Fatal("reclaimed ciphertext contains stale BVN")
	}
}

func TestPaymentIdentityCiphertextIsHexEncodedInDatabase(t *testing.T) {
	pool := ledgerTestPool(t)
	ctx := context.Background()
	keyHex := testPaymentsEncryptionKeyHex()
	userID := createVirtualAccountTestUser(t, pool, "Linus", "Torvalds", "")
	provider := &fakeVirtualAccountProvider{enabled: true}
	service, payments := newVirtualAccountTestDeps(pool, provider, keyHex)

	const identity = "33333333333"
	if _, _, err := service.ProvisionVirtualAccount(ctx, userID.String(), identity, ""); err != nil {
		t.Fatalf("provision: %v", err)
	}
	stored, err := payments.GetVirtualAccountByUserID(ctx, userID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if strings.Contains(hex.EncodeToString(stored.IdentityEncrypted), hex.EncodeToString([]byte(identity))) {
		t.Fatal("hex ciphertext contains hex-encoded identity")
	}
}
