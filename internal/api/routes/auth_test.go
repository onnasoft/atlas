package routes_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/auth"
)

const (
	testUser = "admin@example.com"
	testPass = "correct-horse-42"
)

var csrfMeta = regexp.MustCompile(`<meta name="csrf-token" content="([^"]+)"`)

func TestMain(m *testing.M) {
	gin.SetMode(gin.TestMode)
	os.Exit(m.Run())
}

// newApp builds the full router with the same routes as the real application.
func newApp(t *testing.T, creds auth.Credentials, secure bool) *gin.Engine {
	t.Helper()
	svc, err := auth.NewService(creds)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	r := gin.New()
	routes.Register(r, routes.Deps{Auth: svc, CookieSecure: secure})
	return r
}

func defaultApp(t *testing.T) *gin.Engine {
	t.Helper()
	hash, err := auth.HashPassword(testPass)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	return newApp(t, auth.Credentials{Username: testUser, PasswordHash: hash}, false)
}

func send(r *gin.Engine, method, path string, form url.Values, headers map[string]string, cookie *http.Cookie) *httptest.ResponseRecorder {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == auth.SessionCookieName {
			return c
		}
	}
	return nil
}

// openLogin visits /login like a browser: it gets the session cookie and the page's CSRF token.
func openLogin(t *testing.T, r *gin.Engine) (*http.Cookie, string) {
	t.Helper()
	rec := send(r, http.MethodGet, "/login", nil, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login: status %d", rec.Code)
	}
	cookie := sessionCookie(rec)
	if cookie == nil {
		t.Fatal("GET /login must create the session cookie")
	}
	m := csrfMeta.FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatal("the login page does not include the CSRF token")
	}
	return cookie, m[1]
}

func postLogin(r *gin.Engine, cookie *http.Cookie, csrf, user, pass string, htmx bool) *httptest.ResponseRecorder {
	headers := map[string]string{}
	if htmx {
		headers["HX-Request"] = "true"
	}
	return send(r, http.MethodPost, "/login", url.Values{
		"identifier": {user},
		"password":   {pass},
		"csrf_token": {csrf},
	}, headers, cookie)
}

func TestLoginPageHasSecurityAttributes(t *testing.T) {
	r := defaultApp(t)
	rec := send(r, http.MethodGet, "/login", nil, nil, nil)

	c := sessionCookie(rec)
	if c == nil {
		t.Fatal("the session cookie is missing")
	}
	if !c.HttpOnly {
		t.Error("the cookie must be HttpOnly")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, want Lax", c.SameSite)
	}
	if c.Secure {
		t.Error("without ATLAS_COOKIE_SECURE the cookie must not be Secure")
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, want DENY", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP = %q, missing frame-ancestors", csp)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
}

func TestSecureCookieWhenConfigured(t *testing.T) {
	hash, _ := auth.HashPassword(testPass)
	r := newApp(t, auth.Credentials{Username: testUser, PasswordHash: hash}, true)
	rec := send(r, http.MethodGet, "/login", nil, nil, nil)

	c := sessionCookie(rec)
	if c == nil || !c.Secure {
		t.Fatal("with ATLAS_COOKIE_SECURE=true the cookie must be Secure")
	}
}

func TestSuccessfulLoginGrantsDashboard(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)

	rec := postLogin(r, cookie, csrf, testUser, testPass, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /login: status %d, want 200", rec.Code)
	}
	if got := rec.Header().Get("HX-Redirect"); got != "/admin" {
		t.Errorf("HX-Redirect = %q, want /admin", got)
	}
	newCookie := sessionCookie(rec)
	if newCookie == nil || newCookie.Value == cookie.Value {
		t.Fatal("login must issue a new cookie (session fixation)")
	}

	admin := send(r, http.MethodGet, "/admin", nil, nil, newCookie)
	if admin.Code != http.StatusOK {
		t.Fatalf("GET /admin autenticado: status %d, want 200", admin.Code)
	}
	if !strings.Contains(admin.Body.String(), "Welcome, "+testUser) {
		t.Error("the dashboard must show the authenticated user")
	}
}

func TestLoginWithoutJavaScriptRedirects(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)

	rec := postLogin(r, cookie, csrf, testUser, testPass, false)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, want 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin" {
		t.Errorf("Location = %q, want /admin", loc)
	}
}

func TestInvalidCredentialsAreIndistinguishable(t *testing.T) {
	r := defaultApp(t)

	cookie, csrf := openLogin(t, r)
	wrongPass := postLogin(r, cookie, csrf, testUser, "wrong-password", true)

	cookie, csrf = openLogin(t, r)
	unknownUser := postLogin(r, cookie, csrf, "nadie@example.com", testPass, true)

	for name, rec := range map[string]*httptest.ResponseRecorder{"wrong password": wrongPass, "unknown user": unknownUser} {
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, want 401", name, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Incorrect username or password.") {
			t.Errorf("%s: the error message is missing", name)
		}
		if rec.Header().Get("HX-Redirect") != "" {
			t.Errorf("%s: a failure must not redirect", name)
		}
	}
	if wrongPass.Body.String() != unknownUser.Body.String() {
		t.Error("error responses must be identical so they do not reveal whether the user exists")
	}
}

func TestFailedLoginDoesNotAuthenticate(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)

	postLogin(r, cookie, csrf, testUser, "bad", true)

	admin := send(r, http.MethodGet, "/admin", nil, nil, cookie)
	if admin.Code != http.StatusSeeOther || admin.Header().Get("Location") != "/login" {
		t.Errorf("after a failed login /admin must redirect to /login, got %d", admin.Code)
	}
}

func TestLoginWithoutAdminConfiguredFails(t *testing.T) {
	r := newApp(t, auth.Credentials{}, false)
	cookie, csrf := openLogin(t, r)

	rec := postLogin(r, cookie, csrf, "", "", true)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty fields: status %d, want 422", rec.Code)
	}

	rec = postLogin(r, cookie, csrf, testUser, testPass, true)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no administrator configured: status %d, want 401", rec.Code)
	}
}

func TestProtectedRouteRequiresSession(t *testing.T) {
	r := defaultApp(t)

	rec := send(r, http.MethodGet, "/admin", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("no session: status %d, Location %q; want 303 to /login", rec.Code, rec.Header().Get("Location"))
	}

	rec = send(r, http.MethodGet, "/admin", nil, map[string]string{"HX-Request": "true"}, nil)
	if rec.Header().Get("HX-Redirect") != "/login" {
		t.Errorf("HTMX request without session: HX-Redirect = %q, want /login", rec.Header().Get("HX-Redirect"))
	}
}

func TestAnonymousSessionCannotAccessDashboard(t *testing.T) {
	r := defaultApp(t)
	cookie, _ := openLogin(t, r)

	rec := send(r, http.MethodGet, "/admin", nil, nil, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("anonymous session: status %d, want 303", rec.Code)
	}
}

func TestLogoutInvalidatesSession(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)
	authCookie := sessionCookie(postLogin(r, cookie, csrf, testUser, testPass, true))

	// Gets the CSRF token of the authenticated session from the dashboard.
	page := send(r, http.MethodGet, "/admin", nil, nil, authCookie)
	m := csrfMeta.FindStringSubmatch(page.Body.String())
	if m == nil {
		t.Fatal("the dashboard does not include the CSRF token")
	}

	out := send(r, http.MethodPost, "/logout", url.Values{"csrf_token": {m[1]}}, nil, authCookie)
	if out.Code != http.StatusSeeOther || out.Header().Get("Location") != "/login" {
		t.Fatalf("POST /logout: status %d, want 303 a /login", out.Code)
	}
	cleared := sessionCookie(out)
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Error("logout must delete the session cookie")
	}

	// The old token must no longer work, even if the client keeps sending it.
	again := send(r, http.MethodGet, "/admin", nil, nil, authCookie)
	if again.Code != http.StatusSeeOther || again.Header().Get("Location") != "/login" {
		t.Errorf("after logout /admin must redirect to /login, got %d", again.Code)
	}
}

func TestSessionFixationIsPrevented(t *testing.T) {
	r := defaultApp(t)
	preLogin, csrf := openLogin(t, r)

	rec := postLogin(r, preLogin, csrf, testUser, testPass, true)
	if sessionCookie(rec) == nil {
		t.Fatal("login must issue a new cookie")
	}

	// The cookie the attacker had before login must not grant access to the panel.
	admin := send(r, http.MethodGet, "/admin", nil, nil, preLogin)
	if admin.Code != http.StatusSeeOther {
		t.Errorf("the cookie from before login must not authenticate: status %d", admin.Code)
	}
}

func TestCSRFBlocksStateChangesWithoutValidToken(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)
	authCookie := sessionCookie(postLogin(r, cookie, csrf, testUser, testPass, true))

	// Sin token.
	if rec := send(r, http.MethodPost, "/logout", url.Values{}, nil, authCookie); rec.Code != http.StatusForbidden {
		t.Errorf("logout without CSRF token: status %d, want 403", rec.Code)
	}
	// Con token incorrecto.
	if rec := send(r, http.MethodPost, "/logout", url.Values{"csrf_token": {"falso"}}, nil, authCookie); rec.Code != http.StatusForbidden {
		t.Errorf("logout with a fake token: status %d, want 403", rec.Code)
	}
	// The session is still alive: failed attempts do not close it.
	if rec := send(r, http.MethodGet, "/admin", nil, nil, authCookie); rec.Code != http.StatusOK {
		t.Errorf("after failed CSRF attempts the session must stay active: status %d", rec.Code)
	}
}

func TestCSRFHeaderIsAcceptedForHTMX(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)
	authCookie := sessionCookie(postLogin(r, cookie, csrf, testUser, testPass, true))

	page := send(r, http.MethodGet, "/admin", nil, nil, authCookie)
	token := csrfMeta.FindStringSubmatch(page.Body.String())[1]

	rec := send(r, http.MethodPost, "/logout", url.Values{}, map[string]string{"X-CSRF-Token": token}, authCookie)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("logout with a valid X-CSRF-Token header: status %d, want 303", rec.Code)
	}
}

func TestLoginRequiresCSRFFromSameSession(t *testing.T) {
	r := defaultApp(t)
	cookieA, _ := openLogin(t, r)
	_, csrfB := openLogin(t, r) // token from another session

	// An external site does not know the victim's session token: with someone else's token there is no login.
	rec := postLogin(r, cookieA, csrfB, testUser, testPass, true)
	if rec.Code != http.StatusForbidden {
		t.Errorf("CSRF token from another session: status %d, want 403", rec.Code)
	}
	if rec.Header().Get("HX-Redirect") == "/admin" {
		t.Error("must not sign in with a foreign CSRF token")
	}
}

func TestLoginWithoutSessionCookieIsRejected(t *testing.T) {
	r := defaultApp(t)
	_, csrf := openLogin(t, r)

	rec := postLogin(r, nil, csrf, testUser, testPass, true)
	if rec.Header().Get("HX-Redirect") != "/login" {
		t.Errorf("POST /login without cookie: HX-Redirect = %q, want /login", rec.Header().Get("HX-Redirect"))
	}
	if sessionCookie(rec) != nil {
		t.Error("without a previous session an authenticated cookie must not be issued")
	}
}

func TestPublicRoutesDoNotRequireSession(t *testing.T) {
	r := defaultApp(t)
	for _, path := range []string{"/", "/health", "/api/v1/status"} {
		if rec := send(r, http.MethodGet, path, nil, nil, nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, want 200", path, rec.Code)
		}
	}
}
