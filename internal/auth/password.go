// Package auth implements the admin panel's authentication: password hashing,
// server-side sessions and the service that validates credentials.
package auth

import (
	"errors"

	"golang.org/x/crypto/bcrypt"
)

// bcrypt only uses the first 72 bytes of the password, so longer ones are rejected
// en lugar de truncarlas en silencio.
const maxPasswordBytes = 72

var (
	ErrEmptyPassword = errors.New("auth: the password cannot be empty")
	ErrPasswordLong  = errors.New("auth: the password exceeds 72 bytes")
)

// HashPassword returns the bcrypt hash of a password. The password is never stored in plain text.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", ErrEmptyPassword
	}
	if len(password) > maxPasswordBytes {
		return "", ErrPasswordLong
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// VerifyPassword reports whether the password matches the hash. A password that exceeds the
// limit never matches.
func VerifyPassword(hash, password string) bool {
	if len(password) > maxPasswordBytes {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
