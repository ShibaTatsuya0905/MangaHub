package auth

import (
	"testing"
	"time"
)

func TestPasswordAndTokenLifecycle(t *testing.T) {
	hashed, err := HashPassword("s3cr3t-pass")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !VerifyPassword("s3cr3t-pass", hashed) {
		t.Fatal("expected password to verify")
	}
	if VerifyPassword("wrong-pass", hashed) {
		t.Fatal("expected wrong password to fail")
	}

	mgr := NewManager("test-secret", time.Hour)
	tok, err := mgr.GenerateToken("u-1", "seira")
	if err != nil {
		t.Fatalf("GenerateToken failed: %v", err)
	}

	claims, err := mgr.ParseToken(tok)
	if err != nil {
		t.Fatalf("ParseToken failed: %v", err)
	}
	if claims.UserID != "u-1" || claims.Username != "seira" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}
