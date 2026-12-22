package services

import (
	"bytes"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
)

func testPaymentsEncryptionKeyHex() string {
	return hex.EncodeToString(bytes.Repeat([]byte{0x42}, paymentsEncryptionKeyBytes))
}

func TestParsePaymentsEncryptionKey(t *testing.T) {
	valid := testPaymentsEncryptionKeyHex()
	key, err := parsePaymentsEncryptionKey("  " + valid + "\n")
	if err != nil {
		t.Fatalf("parsePaymentsEncryptionKey(valid): %v", err)
	}
	if len(key) != paymentsEncryptionKeyBytes {
		t.Fatalf("key length = %d, want %d", len(key), paymentsEncryptionKeyBytes)
	}
	if !bytes.Equal(key, bytes.Repeat([]byte{0x42}, paymentsEncryptionKeyBytes)) {
		t.Fatal("parsed key bytes differ from decoded hex")
	}

	invalid := []string{
		"",
		"   ",
		"not-hex",
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		strings.Repeat("g", 64),
		valid[:len(valid)-1],
	}
	for _, raw := range invalid {
		key, err := parsePaymentsEncryptionKey(raw)
		if !errors.Is(err, ErrPaymentsEncryptionKeyInvalid) {
			t.Fatalf("parsePaymentsEncryptionKey(%q) error = %v, want ErrPaymentsEncryptionKeyInvalid", raw, err)
		}
		if key != nil {
			t.Fatalf("parsePaymentsEncryptionKey(%q) returned key %x", raw, key)
		}
	}
}

func TestPaymentIdentityEncryptionRoundTrip(t *testing.T) {
	key, err := parsePaymentsEncryptionKey(testPaymentsEncryptionKeyHex())
	if err != nil {
		t.Fatalf("parse key: %v", err)
	}

	const identity = "12345678901"
	first, err := encryptPaymentIdentity(identity, key)
	if err != nil {
		t.Fatalf("encrypt first: %v", err)
	}
	second, err := encryptPaymentIdentity(identity, key)
	if err != nil {
		t.Fatalf("encrypt second: %v", err)
	}

	if bytes.Contains(first, []byte(identity)) {
		t.Fatal("ciphertext contains plaintext identity")
	}
	if bytes.Equal(first, second) {
		t.Fatal("encrypting the same identity twice reused ciphertext/nonce")
	}

	plaintext, err := decryptPaymentIdentity(first, key)
	if err != nil {
		t.Fatalf("decrypt first: %v", err)
	}
	if plaintext != identity {
		t.Fatalf("decrypted identity = %q, want %q", plaintext, identity)
	}
	plaintext, err = decryptPaymentIdentity(second, key)
	if err != nil {
		t.Fatalf("decrypt second: %v", err)
	}
	if plaintext != identity {
		t.Fatalf("decrypted second identity = %q, want %q", plaintext, identity)
	}

	tampered := append([]byte(nil), first...)
	tampered[len(tampered)-1] ^= 0x01
	if _, err := decryptPaymentIdentity(tampered, key); !errors.Is(err, ErrPaymentIdentityDecryption) {
		t.Fatalf("tampered ciphertext error = %v, want ErrPaymentIdentityDecryption", err)
	}

	otherKey := bytes.Repeat([]byte{0x24}, paymentsEncryptionKeyBytes)
	if _, err := decryptPaymentIdentity(first, otherKey); !errors.Is(err, ErrPaymentIdentityDecryption) {
		t.Fatalf("wrong key error = %v, want ErrPaymentIdentityDecryption", err)
	}

	if _, err := decryptPaymentIdentity(first[:5], key); !errors.Is(err, ErrPaymentIdentityDecryption) {
		t.Fatalf("short ciphertext error = %v, want ErrPaymentIdentityDecryption", err)
	}

	if _, err := encryptPaymentIdentity("", key); err == nil {
		t.Fatal("encrypting empty identity unexpectedly succeeded")
	}
	if _, err := encryptPaymentIdentity("123", []byte("short")); !errors.Is(err, ErrPaymentsEncryptionKeyInvalid) {
		t.Fatalf("short key encryption error = %v, want ErrPaymentsEncryptionKeyInvalid", err)
	}
	if _, err := decryptPaymentIdentity(first, []byte("short")); !errors.Is(err, ErrPaymentsEncryptionKeyInvalid) {
		t.Fatalf("short key decryption error = %v, want ErrPaymentsEncryptionKeyInvalid", err)
	}
}
