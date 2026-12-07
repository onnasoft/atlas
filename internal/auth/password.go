// Package auth implementa la autenticación del panel: hashing de contraseñas,
// sesiones del lado del servidor y el servicio que valida las credenciales.
package auth

import (
	"errors"

	"golang.org/x/crypto/bcrypt"
)

// bcrypt solo usa los primeros 72 bytes de la contraseña, así que se rechazan las más largas
// en lugar de truncarlas en silencio.
const maxPasswordBytes = 72

var (
	ErrEmptyPassword = errors.New("auth: la contraseña no puede estar vacía")
	ErrPasswordLong  = errors.New("auth: la contraseña supera los 72 bytes")
)

// HashPassword devuelve el hash bcrypt de una contraseña. Nunca se guarda la contraseña en texto plano.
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

// VerifyPassword indica si la contraseña coincide con el hash. Una contraseña que excede el
// límite nunca coincide.
func VerifyPassword(hash, password string) bool {
	if len(password) > maxPasswordBytes {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}
