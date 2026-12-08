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

// SessionCookieName is the name of the cookie that stores the session token.
const SessionCookieName = "atlas_session"

// IdleTimeout is the time without activity after which a session expires.
const IdleTimeout = 2 * time.Hour

// Session is the state the server keeps for each session. The client only has the token.
type Session struct {
	Username      string
	Authenticated bool
	CSRFToken     string
	expiresAt     time.Time
}

// store keeps the sessions in memory. It indexes by the SHA-256 of the token, so a copy of the
// memory does not allow reusing tokens.
type store struct {
	mu    sync.Mutex
	items map[string]*Session
	idle  time.Duration
	now   func() time.Time
}

func newStore(idle time.Duration) *store {
	return &store{items: map[string]*Session{}, idle: idle, now: time.Now}
}

// create opens a new session and returns its token in clear. The token is only exposed this once.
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

// get returns a copy of the session and renews its idle time.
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

// delete invalidates a token. An unknown token does nothing.
func (s *store) delete(token string) {
	if token == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, tokenKey(token))
}

// rotate invalidates the previous token and opens a new authenticated session. This way a token from before the
// login does not work afterwards (session fixation prevention).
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

// SetSessionCookie writes the session cookie with HttpOnly and SameSite=Lax. With secure=true
// it also sets Secure, which must be used in production (HTTPS).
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

// ClearSessionCookie deletes the session cookie from the browser.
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
