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
		t.Fatal("el hash no debe contener la contraseña en texto plano")
	}
	if !VerifyPassword(hash, testPass) {
		t.Error("la contraseña correcta debe verificar")
	}
	if VerifyPassword(hash, "otra-contraseña") {
		t.Error("una contraseña incorrecta no debe verificar")
	}
}

func TestHashPasswordRejectsEmptyAndTooLong(t *testing.T) {
	if _, err := HashPassword(""); !errors.Is(err, ErrEmptyPassword) {
		t.Errorf("contraseña vacía: err = %v, quería ErrEmptyPassword", err)
	}
	if _, err := HashPassword(strings.Repeat("a", 73)); !errors.Is(err, ErrPasswordLong) {
		t.Errorf("contraseña de 73 bytes: err = %v, quería ErrPasswordLong", err)
	}
}

func TestHashesAreSalted(t *testing.T) {
	a, _ := HashPassword(testPass)
	b, _ := HashPassword(testPass)
	if a == b {
		t.Error("dos hashes de la misma contraseña deben ser distintos (salt)")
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
		{"contraseña incorrecta", testUser, "mal", true},
		{"usuario desconocido", "nadie@example.com", testPass, true},
		{"usuario vacío", "", testPass, true},
		{"contraseña vacía", testUser, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.Authenticate(tc.user, tc.pass)
			if tc.wantErr && !errors.Is(err, ErrInvalidCredentials) {
				t.Errorf("err = %v, quería ErrInvalidCredentials", err)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("err = %v, quería nil", err)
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
		t.Fatal("un servicio sin credenciales no debe estar configurado")
	}
	if err := svc.Authenticate("", ""); !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("err = %v, quería ErrInvalidCredentials", err)
	}
}

func TestLoginRotatesSessionAndInvalidatesOldToken(t *testing.T) {
	svc := newTestService(t)

	anon, anonSess, created, err := svc.Anonymous("")
	if err != nil || !created {
		t.Fatalf("Anonymous: created=%v err=%v", created, err)
	}
	if anonSess.Authenticated {
		t.Fatal("la sesión anónima no debe estar autenticada")
	}

	newToken, sess, err := svc.Login(anon, testUser, testPass)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if newToken == anon {
		t.Error("el login debe emitir un token nuevo (session fixation)")
	}
	if !sess.Authenticated || sess.Username != testUser {
		t.Errorf("sesión = %+v, quería autenticada para %s", sess, testUser)
	}
	if _, ok := svc.Lookup(anon); ok {
		t.Error("el token anterior al login debe quedar invalidado")
	}
	if _, ok := svc.Lookup(newToken); !ok {
		t.Error("el token nuevo debe ser válido")
	}
}

func TestFailedLoginDoesNotCreateSession(t *testing.T) {
	svc := newTestService(t)
	anon, _, _, _ := svc.Anonymous("")

	if _, _, err := svc.Login(anon, testUser, "mal"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("err = %v, quería ErrInvalidCredentials", err)
	}
	sess, ok := svc.Lookup(anon)
	if !ok || sess.Authenticated {
		t.Error("un login fallido no debe autenticar la sesión")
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
		t.Error("tras el logout el token debe dejar de ser válido")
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

	// Actividad dentro del límite renueva la sesión.
	now = now.Add(IdleTimeout - time.Minute)
	if _, ok := svc.Lookup(token); !ok {
		t.Fatal("la sesión debe seguir viva dentro del tiempo de inactividad")
	}

	// Después de otro intervalo completo sin actividad expira.
	now = now.Add(IdleTimeout + time.Minute)
	if _, ok := svc.Lookup(token); ok {
		t.Error("la sesión debe expirar tras el tiempo de inactividad")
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
		t.Fatal("la respuesta no incluye la cookie de sesión")
		return nil
	}

	c := cookieFor(true)
	if !c.HttpOnly {
		t.Error("la cookie debe ser HttpOnly")
	}
	if !c.Secure {
		t.Error("con secure=true la cookie debe ser Secure")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, quería Lax", c.SameSite)
	}
	if c.Path != "/" {
		t.Errorf("Path = %q, quería /", c.Path)
	}
	if cookieFor(false).Secure {
		t.Error("con secure=false la cookie no debe ser Secure (desarrollo en HTTP)")
	}
}
