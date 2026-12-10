package auth

import (
	"strings"
	"testing"
)

func TestHashVerify(t *testing.T) {
	h, err := HashPassword("test-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := VerifyPassword(h, "test-passphrase"); !ok {
		t.Fatal("correct password rejected")
	}
	if ok, _ := VerifyPassword(h, "wrong"); ok {
		t.Fatal("wrong password accepted")
	}
}

func TestMailHashHasDovecotPrefix(t *testing.T) {
	h, err := HashMailPassword("test-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "{ARGON2ID}$argon2id$v=19$m=65536,t=3,p=1$") {
		t.Fatalf("unexpected format: %s", h)
	}
	if ok, _ := VerifyPassword(h, "test-passphrase"); !ok {
		t.Fatal("prefixed hash not verified")
	}
}

// Only argon2id is understood; anything else is an error, never a match.
func TestVerifyRejectsOtherSchemes(t *testing.T) {
	if _, err := VerifyPassword("{SHA512-CRYPT}$6$abc$def", "x"); err == nil {
		t.Fatal("expected an error for a non-argon2id hash")
	}
}
