package auth

import (
	"strings"
	"testing"
	"time"

	jwt "github.com/dgrijalva/jwt-go"
)

func TestConfiguredJWTIssuerAndAlgorithm(t *testing.T) {
	key := strings.Repeat("k", 32)
	wrapper := NewJwtWrapper(Config{SecretKey: key, Issuer: "expected", ExpirationHours: 4})
	valid, err := wrapper.GenerateToken("synthetic", "VIEWER")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = wrapper.ValidateToken(valid); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method jwt.SigningMethod
		issuer string
	}{{jwt.SigningMethodHS384, "expected"}, {jwt.SigningMethodHS256, "wrong"}} {
		token := jwt.NewWithClaims(tc.method, JwtClaim{Username: "synthetic", StandardClaims: jwt.StandardClaims{Issuer: tc.issuer, ExpiresAt: time.Now().Add(time.Hour).Unix()}})
		encoded, err := token.SignedString([]byte(key))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = wrapper.ValidateToken(encoded); err == nil {
			t.Fatal("wrong issuer/algorithm accepted")
		}
	}
}
