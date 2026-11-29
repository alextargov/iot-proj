package auth

import (
	"context"
	"testing"
	"time"
)

func TestSubscriptionSessionExpiry(t *testing.T) {
	if SessionExpired(context.Background()) {
		t.Fatal("context without validated expiry was expired")
	}
	ctx := context.WithValue(context.Background(), sessionExpiryKey{}, time.Now().Add(-time.Second).Unix())
	if !SessionExpired(ctx) {
		t.Fatal("expired token allowed a long-lived session")
	}
	ctx = context.WithValue(context.Background(), sessionExpiryKey{}, time.Now().Add(time.Hour).Unix())
	if SessionExpired(ctx) {
		t.Fatal("current token rejected")
	}
}
