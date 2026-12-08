package auth

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	testUser = "admin@example.com"
	testPass = "correct-horse-42"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	hash, err := HashPassword(testPass)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	svc, err := NewService(Credentials{Username: testUser, PasswordHash: hash})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	return svc
}

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := HashPassword(testPass)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if strings.Contains(hash, testPass) {
		t.Fatal("the hash must not contain the password in plain text")
	}
	if !VerifyPassword(hash, testPass) {
		t.Error("the correct password must verify")
	}
	if VerifyPassword(hash, "another-password") {
		t.Error("an incorrect password must not verify")
	}
}

func TestHashPasswordRejectsEmptyAndTooLong(t *testing.T) {
	if _, err := HashPassword(""); !errors.Is(err, ErrEmptyPassword) {
		t.Errorf("empty password: err = %v, want ErrEmptyPassword", err)
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); !errors.Is(err, ErrPasswordLong) {
		t.Errorf("73-byte password: err = %v, want ErrPasswordLong", err)
	}
}

func TestHashesAreSalted(t *testing.T) {
	a, _ := HashPassword(testPass)
	b, _ := HashPassword(testPass)
	if a == b {
		t.Error("two hashes of the same password must differ (salt)")
	}
}

func TestAuthenticate(t *testing.T) {
	svc := newTestService(t)

	cases := []struct {
		name    string
		user    string
		pass    string
		wantErr bool
	}{
		{"credenciales correctas", testUser, testPass, false},
		{"wrong password", testUser, "bad", true},
		{"usuario desconocido", "nadie@example.com", testPass, true},
		{"empty user", "", testPass, true},
		{"empty password", testUser, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.Authenticate(tc.user, tc.pass)
			if tc.wantErr && !errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("err = %v, want ErrInvalidCredentials", err)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("err = %v, want nil", err)
			}
		})
	}
}

func TestAuthenticateWithoutConfiguredAdminAlwaysFails(t *testing.T) {
	svc, err := NewService(Credentials{})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	if svc.Configured() {
		t.Fatal("a service without credentials must not be configured")
	}
	if err := svc.Authenticate("", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("err = %v, want ErrInvalidCredentials", err)
	}
}

func TestLoginRotatesSessionAndInvalidatesOldToken(t *testing.T) {
	svc := newTestService(t)

	anon, anonSess, created, err := svc.Anonymous("")
	if err != nil || !created {
		t.Fatalf("Anonymous: created=%v err=%v", created, err)
	}
	if anonSess.Authenticated {
		t.Fatal("the anonymous session must not be authenticated")
	}

	newToken, sess, err := svc.Login(anon, testUser, testPass)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if newToken == anon {
		t.Error("login must issue a new token (session fixation)")
	}
	if !sess.Authenticated || sess.Username != testUser {
		t.Errorf("session = %+v, want authenticated for %s", sess, testUser)
	}
	if _, ok := svc.Lookup(anon); ok {
		t.Error("the token from before login must be invalidated")
	}
	if _, ok := svc.Lookup(newToken); !ok {
		t.Error("the new token must be valid")
	}
}

func TestFailedLoginDoesNotCreateSession(t *testing.T) {
	svc := newTestService(t)
	anon, _, _, _ := svc.Anonymous("")

	if _, _, err := svc.Login(anon, testUser, "mal"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("err = %v, want ErrInvalidCredentials", err)
	}
	sess, ok := svc.Lookup(anon)
	if !ok || sess.Authenticated {
		t.Error("a failed login must not authenticate the session")
	}
}

func TestLogoutInvalidatesSession(t *testing.T) {
	svc := newTestService(t)
	token, _, err := svc.Login("", testUser, testPass)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	svc.Logout(token)
	if _, ok := svc.Lookup(token); ok {
		t.Error("after logout the token must stop being valid")
	}
}

func TestSessionExpiresAfterIdleTimeout(t *testing.T) {
	svc := newTestService(t)
	now := time.Now()
	svc.setClockForTest(func() time.Time { return now })

	token, _, err := svc.Login("", testUser, testPass)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}

	// Activity within the limit renews the session.
	now = now.Add(IdleTimeout - time.Minute)
	if _, ok := svc.Lookup(token); !ok {
		t.Fatal("the session must stay alive within the idle time")
	}

	// After another full interval without activity it expires.
	now = now.Add(IdleTimeout + time.Minute)
	if _, ok := svc.Lookup(token); ok {
		t.Error("the session must expire after the idle time")
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	cookieFor := func(secure bool) *http.Cookie {
		rec := httptest.NewRecorder()
		SetSessionCookie(rec, "token-de-prueba", secure)
		for _, c := range rec.Result().Cookies() {
			if c.Name == SessionCookieName {
				return c
			}
		}
		t.Fatal("the response does not include the session cookie")
		return nil
	}

	c := cookieFor(true)
	if !c.HttpOnly {
		t.Error("the cookie must be HttpOnly")
	}
	if !c.Secure {
		t.Error("with secure=true the cookie must be Secure")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, want Lax", c.SameSite)
	}
	if c.Path != "/" {
		t.Errorf("Path = %q, want /", c.Path)
	}
	if cookieFor(false).Secure {
		t.Error("with secure=false the cookie must not be Secure (development over HTTP)")
	}
}
