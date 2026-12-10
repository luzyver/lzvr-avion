// Package auth handles passwords (admin and mailbox) and session tokens.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters: the same as `doveadm pw -s ARGON2ID` (t=3, m=64 MiB, p=1), so a
// hash made here costs Dovecot what the existing accounts already cost it.
const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 1
	argonKeyLen  = 32
)

// MinPasswordLen is enforced for admins and mailboxes alike.
const MinPasswordLen = 10

// MaxPasswordLen caps the characters hashed for a password.
const MaxPasswordLen = 256

// DovecotPrefix marks the scheme in virtual_users.password.
const DovecotPrefix = "{ARGON2ID}"

func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s",
		argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// HashMailPassword returns the hash as Dovecot stores it, scheme prefix included.
func HashMailPassword(pw string) (string, error) {
	h, err := HashPassword(pw)
	if err != nil {
		return "", err
	}
	return DovecotPrefix + h, nil
}

// VerifyPassword accepts a hash with or without the Dovecot scheme prefix.
func VerifyPassword(encoded, pw string) (bool, error) {
	parts := strings.Split(strings.TrimPrefix(encoded, DovecotPrefix), "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("unsupported password hash")
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false, err
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil {
		return false, err
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// NewToken returns a random session token and the hash stored in the database.
func NewToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashToken(token), nil
}

func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
