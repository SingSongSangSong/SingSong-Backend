package handler

import (
	"crypto/rand"
	"crypto/rsa"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v4"
)

func signTestToken(t *testing.T, key *rsa.PrivateKey, iss, aud string) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, &Claims{Email: "a@gmail.com", StandardClaims: jwt.StandardClaims{
		Issuer: iss, Audience: aud, ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}})
	s, err := tok.SignedString(key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGoogleIdTokenRule(t *testing.T) {
	old := GOOGLE_CLIENT_IDS
	defer func() { GOOGLE_CLIENT_IDS = old }()

	GOOGLE_CLIENT_IDS = "web.apps.googleusercontent.com, ios.apps.googleusercontent.com"
	iss, aud, err := idTokenRule(GOOGLE_PROVIDER)
	if err != nil {
		t.Fatal(err)
	}
	if len(iss) != 2 || len(aud) != 2 || aud[1] != "ios.apps.googleusercontent.com" {
		t.Fatalf("iss=%v aud=%v", iss, aud)
	}

	GOOGLE_CLIENT_IDS = " , "
	if _, _, err := idTokenRule(GOOGLE_PROVIDER); err == nil {
		t.Fatal("google login must be refused when no client id is configured")
	}

	if _, _, err := idTokenRule("NAVER_KEY"); err == nil {
		t.Fatal("unknown provider must be refused")
	}
}

func TestValidateSignatureGoogle(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	issuers := []string{"https://accounts.google.com", "accounts.google.com"}
	auds := []string{"web.apps.googleusercontent.com", "ios.apps.googleusercontent.com"}

	c, err := validateSignature(signTestToken(t, key, "accounts.google.com", "ios.apps.googleusercontent.com"), &key.PublicKey, issuers, auds)
	if err != nil || c.Email != "a@gmail.com" {
		t.Fatalf("valid google token refused: %v", err)
	}
	if _, err := validateSignature(signTestToken(t, key, "https://accounts.google.com", "someone-else"), &key.PublicKey, issuers, auds); err == nil {
		t.Fatal("token for another app accepted")
	}
	if _, err := validateSignature(signTestToken(t, key, "https://evil.example", auds[0]), &key.PublicKey, issuers, auds); err == nil {
		t.Fatal("token from another issuer accepted")
	}
}
