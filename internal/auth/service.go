package auth

import (
	"crypto/subtle"
	"errors"
	"time"
)

// ErrInvalidCredentials se devuelve para cualquier fallo de login. No revela si el usuario existe.
var ErrInvalidCredentials = errors.New("auth: credenciales inválidas")

// maxIdentifierLen evita procesar entradas absurdamente largas.
const maxIdentifierLen = 254

// Credentials es el administrador de arranque, configurado por variables de entorno.
// Si PasswordHash o Username están vacíos, el login queda deshabilitado.
type Credentials struct {
	Username     string
	PasswordHash string
}

// Service valida credenciales y administra las sesiones del panel.
type Service struct {
	creds     Credentials
	dummyHash string
	store     *store
}

// NewService crea el servicio de autenticación con las credenciales dadas.
func NewService(creds Credentials) (*Service, error) {
	// Hash de referencia para igualar el tiempo de respuesta cuando el usuario no existe.
	dummy, err := HashPassword("atlas-timing-reference")
	if err != nil {
		return nil, err
	}
	return &Service{
		creds:     creds,
		dummyHash: dummy,
		store:     newStore(IdleTimeout),
	}, nil
}

// Configured indica si hay un administrador con usuario y contraseña configurados.
func (s *Service) Configured() bool {
	return s.creds.Username != "" && s.creds.PasswordHash != ""
}

// Authenticate valida el usuario y la contraseña. Siempre ejecuta la verificación de contraseña,
// así el tiempo de respuesta no revela si el usuario existe.
func (s *Service) Authenticate(identifier, password string) error {
	if len(identifier) > maxIdentifierLen {
		identifier = ""
	}

	hash := s.creds.PasswordHash
	if hash == "" {
		hash = s.dummyHash
	}
	passwordOK := VerifyPassword(hash, password)

	userOK := s.creds.Username != "" &&
		subtle.ConstantTimeCompare([]byte(identifier), []byte(s.creds.Username)) == 1

	if !s.Configured() || !userOK || !passwordOK {
		return ErrInvalidCredentials
	}
	return nil
}

// Anonymous devuelve la sesión de un visitante sin autenticar. Reutiliza el token si sigue vigente.
// El booleano indica si se creó una sesión nueva, para que el handler sepa si debe poner la cookie.
func (s *Service) Anonymous(token string) (string, *Session, bool, error) {
	if sess, ok := s.store.get(token); ok {
		return token, sess, false, nil
	}
	newToken, sess, err := s.store.create("", false)
	if err != nil {
		return "", nil, false, err
	}
	return newToken, sess, true, nil
}

// Login autentica y rota la sesión: el token anterior deja de servir.
func (s *Service) Login(oldToken, identifier, password string) (string, *Session, error) {
	if err := s.Authenticate(identifier, password); err != nil {
		return "", nil, err
	}
	return s.store.rotate(oldToken, s.creds.Username)
}

// Lookup devuelve la sesión asociada a un token, si sigue vigente.
func (s *Service) Lookup(token string) (*Session, bool) {
	return s.store.get(token)
}

// Logout invalida la sesión del token dado.
func (s *Service) Logout(token string) {
	s.store.delete(token)
}

// setClockForTest permite controlar el tiempo en las pruebas.
func (s *Service) setClockForTest(now func() time.Time) {
	s.store.now = now
}
