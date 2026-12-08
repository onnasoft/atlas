package auth

import (
	"crypto/subtle"
	"errors"
	"time"
)

// ErrInvalidCredentials is returned for any login failure. It does not reveal whether the user exists.
var ErrInvalidCredentials = errors.New("auth: invalid credentials")

// maxIdentifierLen evita procesar entradas absurdamente largas.
const maxIdentifierLen = 254

// Credentials is the startup administrator, configured through environment variables.
// If PasswordHash or Username are empty, login is disabled.
type Credentials struct {
	Username     string
	PasswordHash string
}

// Service validates credentials and manages the panel's sessions.
type Service struct {
	creds     Credentials
	dummyHash string
	store     *store
}

// NewService creates the authentication service with the given credentials.
func NewService(creds Credentials) (*Service, error) {
	// Reference hash used to match the response time when the user does not exist.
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

// Configured reports whether an administrator with a user and password is configured.
func (s *Service) Configured() bool {
	return s.creds.Username != "" && s.creds.PasswordHash != ""
}

// Authenticate validates the user and the password. It always runs the password check,
// so the response time does not reveal whether the user exists.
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

// Anonymous returns the session of an unauthenticated visitor. It reuses the token if it is still valid.
// The boolean reports whether a new session was created, so the handler knows whether to set the cookie.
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

// Login authenticates and rotates the session: the previous token stops working.
func (s *Service) Login(oldToken, identifier, password string) (string, *Session, error) {
	if err := s.Authenticate(identifier, password); err != nil {
		return "", nil, err
	}
	return s.store.rotate(oldToken, s.creds.Username)
}

// Lookup returns the session associated with a token, if it is still valid.
func (s *Service) Lookup(token string) (*Session, bool) {
	return s.store.get(token)
}

// Logout invalidates the session of the given token.
func (s *Service) Logout(token string) {
	s.store.delete(token)
}

// setClockForTest allows controlling time in tests.
func (s *Service) setClockForTest(now func() time.Time) {
	s.store.now = now
}
