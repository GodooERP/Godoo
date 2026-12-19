package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	encoded, err := HashPassword("admin")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(encoded, "pbkdf2-sha512$") {
		t.Fatalf("format = %q", encoded)
	}
	if strings.Contains(encoded, "admin") {
		t.Fatal("hash must not contain the plaintext")
	}
	if !VerifyPassword("admin", encoded) {
		t.Fatal("correct password must verify")
	}
	if VerifyPassword("wrong", encoded) {
		t.Fatal("wrong password must not verify")
	}
	if VerifyPassword("admin", "garbage") {
		t.Fatal("malformed hash must not verify")
	}
	other, _ := HashPassword("admin")
	if other == encoded {
		t.Fatal("salts must differ between hashes")
	}
}
