package auth

import "testing"

func TestHashVerifyRoundTrip(t *testing.T) {
	hash, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := VerifyPassword("correct horse battery staple", hash); err != nil {
		t.Fatalf("verify correct password: %v", err)
	}
}

func TestVerifyWrongPassword(t *testing.T) {
	hash, err := HashPassword("secret")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := VerifyPassword("wrong", hash); err == nil {
		t.Fatal("expected wrong password to fail verification")
	}
}

func TestHashIsSalted(t *testing.T) {
	a, _ := HashPassword("same")
	b, _ := HashPassword("same")
	if a == b {
		t.Fatal("hashes of same password should differ due to random salt")
	}
}

func TestVerifyMalformedHash(t *testing.T) {
	if err := VerifyPassword("x", "not-a-hash"); err != ErrInvalidPasswordHash {
		t.Fatalf("expected ErrInvalidPasswordHash, got %v", err)
	}
}
