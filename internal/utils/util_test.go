package utils

import (
	"testing"
	"time"

	"top1/internal/config"

	"github.com/golang-jwt/jwt/v5"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func newTestUtil(t *testing.T) *UtilService {
	t.Helper()

	return NewUtilService(&config.Config{
		JWTSecret: testSecret,
		OTPSecret: "abcdef0123456789abcdef0123456789",
	})
}

func TestTokenExpiryWithExpiryMatchesClaims(t *testing.T) {
	util := newTestUtil(t)

	access, accessExpiry, err := util.GenerateAccessTokenWithExpiry("user-1", 2*time.Hour)
	if err != nil {
		t.Fatalf("generate access with expiry: %v", err)
	}
	claims, err := util.ValidateAccessToken(access)
	if err != nil {
		t.Fatalf("validate access: %v", err)
	}
	if claims.ExpiresAt == nil || !claims.ExpiresAt.Time.Equal(accessExpiry) {
		t.Fatalf("access expiry claim = %v, returned %v", claims.ExpiresAt, accessExpiry)
	}

	refresh, refreshExpiry, err := util.GenerateRefreshTokenWithExpiry("user-1", 48*time.Hour, true)
	if err != nil {
		t.Fatalf("generate refresh with expiry: %v", err)
	}
	refreshClaims, err := util.ValidateRefreshToken(refresh)
	if err != nil {
		t.Fatalf("validate refresh: %v", err)
	}
	if refreshClaims.ExpiresAt == nil || !refreshClaims.ExpiresAt.Time.Equal(refreshExpiry) {
		t.Fatalf("refresh expiry claim = %v, returned %v", refreshClaims.ExpiresAt, refreshExpiry)
	}
	if !refreshClaims.RememberMe {
		t.Fatal("refresh token remember_me claim should be true")
	}
}

func TestAccessAndRefreshTokensAreNotInterchangeable(t *testing.T) {
	util := newTestUtil(t)

	access, err := util.GenerateAccessToken("user-1", time.Minute)
	if err != nil {
		t.Fatalf("generate access: %v", err)
	}

	refresh, err := util.GenerateRefreshToken("user-1", time.Hour, false)
	if err != nil {
		t.Fatalf("generate refresh: %v", err)
	}

	if _, err := util.ValidateAccessToken(access); err != nil {
		t.Fatalf("access token should validate as access: %v", err)
	}

	if _, err := util.ValidateAccessToken(refresh); err == nil {
		t.Fatal("refresh token must not validate as an access token")
	}

	if _, err := util.ValidateRefreshToken(refresh); err != nil {
		t.Fatalf("refresh token should validate as refresh: %v", err)
	}

	if _, err := util.ValidateRefreshToken(access); err == nil {
		t.Fatal("access token must not validate as a refresh token")
	}
}

func TestTokenRequiresUserID(t *testing.T) {
	util := newTestUtil(t)

	access, err := util.GenerateAccessToken("", time.Minute)
	if err != nil {
		t.Fatalf("generate access: %v", err)
	}

	if _, err := util.ValidateAccessToken(access); err == nil {
		t.Fatal("token with empty user id must be rejected")
	}
}

func TestExpiredTokenIsRejected(t *testing.T) {
	util := newTestUtil(t)

	access, err := util.GenerateAccessToken("user-1", -time.Minute)
	if err != nil {
		t.Fatalf("generate access: %v", err)
	}

	if _, err := util.ValidateAccessToken(access); err == nil {
		t.Fatal("expired access token must be rejected")
	}
}

func TestWrongSigningAlgorithmIsRejected(t *testing.T) {
	util := newTestUtil(t)

	claims := AccessClaims{
		UserID:    "user-1",
		TokenType: TokenTypeAccess,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "top1",
			Subject:   "user-1",
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Minute)),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS512, claims)

	signed, err := token.SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("sign token: %v", err)
	}

	if _, err := util.ValidateAccessToken(signed); err == nil {
		t.Fatal("HS512 token must be rejected")
	}
}

func TestOTPHashAndVerify(t *testing.T) {
	util := newTestUtil(t)

	hash, err := util.HashOTP("123456")
	if err != nil {
		t.Fatalf("hash otp: %v", err)
	}

	ok, err := util.VerifyOTP("123456", hash)
	if err != nil {
		t.Fatalf("verify otp: %v", err)
	}
	if !ok {
		t.Fatal("correct OTP should verify")
	}

	ok, err = util.VerifyOTP("654321", hash)
	if err != nil {
		t.Fatalf("verify wrong otp: %v", err)
	}
	if ok {
		t.Fatal("wrong OTP must not verify")
	}

	other := NewUtilService(&config.Config{
		JWTSecret: testSecret,
		OTPSecret: "ffffffffffffffffffffffffffffffff",
	})

	ok, err = other.VerifyOTP("123456", hash)
	if err != nil {
		t.Fatalf("verify with other secret: %v", err)
	}
	if ok {
		t.Fatal("OTP must not verify with a different secret")
	}
}

func TestTokenHash(t *testing.T) {
	util := newTestUtil(t)

	raw := "some-raw-token"
	hash := util.HashToken(raw)

	if !util.VerifyToken(raw, hash) {
		t.Fatal("matching token should verify")
	}

	if util.VerifyToken("other-token", hash) {
		t.Fatal("different token must not verify")
	}
}
