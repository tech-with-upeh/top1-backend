package services

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	// ErrPaymentsEncryptionKeyInvalid means PAYMENTS_ENCRYPTION_KEY is missing
	// or is not a 32-byte hex-encoded secret.
	ErrPaymentsEncryptionKeyInvalid = errors.New("invalid PAYMENTS_ENCRYPTION_KEY: expected 64 hexadecimal characters")
	// ErrPaymentIdentityDecryption means stored ciphertext could not be
	// authenticated/decrypted with the configured key.
	ErrPaymentIdentityDecryption = errors.New("payment identity could not be decrypted")
)

const paymentsEncryptionKeyBytes = 32

var paymentIdentityAdditionalData = []byte("top1:payment-identity:v1")

func parsePaymentsEncryptionKey(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: key is empty", ErrPaymentsEncryptionKeyInvalid)
	}

	decoded, err := hex.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("%w: key is not valid hex", ErrPaymentsEncryptionKeyInvalid)
	}
	if len(decoded) != paymentsEncryptionKeyBytes {
		return nil, fmt.Errorf("%w: key must decode to %d bytes", ErrPaymentsEncryptionKeyInvalid, paymentsEncryptionKeyBytes)
	}
	return decoded, nil
}

func encryptPaymentIdentity(plaintext string, key []byte) ([]byte, error) {
	if strings.TrimSpace(plaintext) == "" {
		return nil, errors.New("payment identity is empty")
	}
	if len(key) != paymentsEncryptionKeyBytes {
		return nil, ErrPaymentsEncryptionKeyInvalid
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create payment identity cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create payment identity GCM: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate payment identity nonce: %w", err)
	}

	sealed := gcm.Seal(nil, nonce, []byte(plaintext), paymentIdentityAdditionalData)
	result := make([]byte, 0, len(nonce)+len(sealed))
	result = append(result, nonce...)
	result = append(result, sealed...)
	return result, nil
}

func decryptPaymentIdentity(ciphertext []byte, key []byte) (string, error) {
	if len(key) != paymentsEncryptionKeyBytes {
		return "", ErrPaymentsEncryptionKeyInvalid
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrPaymentIdentityDecryption, err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrPaymentIdentityDecryption, err)
	}
	if len(ciphertext) < gcm.NonceSize()+gcm.Overhead() {
		return "", fmt.Errorf("%w: ciphertext is too short", ErrPaymentIdentityDecryption)
	}

	nonce := ciphertext[:gcm.NonceSize()]
	encrypted := ciphertext[gcm.NonceSize():]
	plaintext, err := gcm.Open(nil, nonce, encrypted, paymentIdentityAdditionalData)
	if err != nil {
		return "", fmt.Errorf("%w: authentication failed", ErrPaymentIdentityDecryption)
	}
	return string(plaintext), nil
}
