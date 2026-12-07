package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// SessionCookieName es el nombre de la cookie que guarda el token de sesión.
const SessionCookieName = "atlas_session"

// IdleTimeout es el tiempo sin actividad tras el cual una sesión expira.
const IdleTimeout = 2 * time.Hour

// Session es el estado que el servidor guarda por cada sesión. El cliente solo tiene el token.
type Session struct {
	Username      string
	Authenticated bool
	CSRFToken     string
	expiresAt     time.Time
}

// store guarda las sesiones en memoria. Indexa por el SHA-256 del token, así que una copia de la
// memoria no permite reutilizar tokens.
type store struct {
	mu    sync.Mutex
	items map[string]*Session
	idle  time.Duration
	now   func() time.Time
}

func newStore(idle time.Duration) *store {
	return &store{items: map[string]*Session{}, idle: idle, now: time.Now}
}

// create abre una sesión nueva y devuelve su token en claro. Solo esta vez se expone el token.
func (s *store) create(username string, authenticated bool) (string, *Session, error) {
	token, err := randomToken()
	if err != nil {
		return "", nil, err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", nil, err
	}

	sess := &Session{
		Username:      username,
		Authenticated: authenticated,
		CSRFToken:     csrf,
		expiresAt:     s.now().Add(s.idle),
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.sweepLocked()
	s.items[tokenKey(token)] = sess

	out := *sess
	return token, &out, nil
}

// get devuelve una copia de la sesión y renueva su tiempo de inactividad.
func (s *store) get(token string) (*Session, bool) {
	if token == "" {
		return nil, false
	}
	key := tokenKey(token)

	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.items[key]
	if !ok {
		return nil, false
	}
	now := s.now()
	if now.After(sess.expiresAt) {
		delete(s.items, key)
		return nil, false
	}
	sess.expiresAt = now.Add(s.idle)

	out := *sess
	return &out, true
}

// delete invalida un token. Un token desconocido no hace nada.
func (s *store) delete(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, tokenKey(token))
}

// rotate invalida el token anterior y abre una sesión autenticada nueva. Así un token de antes del
// login no sirve después (prevención de session fixation).
func (s *store) rotate(oldToken, username string) (string, *Session, error) {
	s.delete(oldToken)
	return s.create(username, true)
}

func (s *store) sweepLocked() {
	now := s.now()
	for k, sess := range s.items {
		if now.After(sess.expiresAt) {
			delete(s.items, k)
		}
	}
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func tokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SetSessionCookie escribe la cookie de sesión con HttpOnly y SameSite=Lax. Con secure=true
// también marca Secure, que debe usarse en producción (HTTPS).
func SetSessionCookie(w http.ResponseWriter, token string, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie borra la cookie de sesión del navegador.
func ClearSessionCookie(w http.ResponseWriter, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}
