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

// newApp arma el router completo con las mismas rutas que la aplicación real.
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

// openLogin visita /login como un navegador: obtiene la cookie de sesión y el token CSRF de la página.
func openLogin(t *testing.T, r *gin.Engine) (*http.Cookie, string) {
	t.Helper()
	rec := send(r, http.MethodGet, "/login", nil, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /login: status %d", rec.Code)
	}
	cookie := sessionCookie(rec)
	if cookie == nil {
		t.Fatal("GET /login debe crear la cookie de sesión")
	}
	m := csrfMeta.FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatal("la página de login no incluye el token CSRF")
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
		t.Fatal("falta la cookie de sesión")
	}
	if !c.HttpOnly {
		t.Error("la cookie debe ser HttpOnly")
	}
	if c.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite = %v, quería Lax", c.SameSite)
	}
	if c.Secure {
		t.Error("sin ATLAS_COOKIE_SECURE la cookie no debe ser Secure")
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q, quería DENY", got)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("CSP = %q, falta frame-ancestors", csp)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, quería no-store", got)
	}
}

func TestSecureCookieWhenConfigured(t *testing.T) {
	hash, _ := auth.HashPassword(testPass)
	r := newApp(t, auth.Credentials{Username: testUser, PasswordHash: hash}, true)
	rec := send(r, http.MethodGet, "/login", nil, nil, nil)

	c := sessionCookie(rec)
	if c == nil || !c.Secure {
		t.Fatal("con ATLAS_COOKIE_SECURE=true la cookie debe ser Secure")
	}
}

func TestSuccessfulLoginGrantsDashboard(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)

	rec := postLogin(r, cookie, csrf, testUser, testPass, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /login: status %d, quería 200", rec.Code)
	}
	if got := rec.Header().Get("HX-Redirect"); got != "/admin" {
		t.Errorf("HX-Redirect = %q, quería /admin", got)
	}
	newCookie := sessionCookie(rec)
	if newCookie == nil || newCookie.Value == cookie.Value {
		t.Fatal("el login debe emitir una cookie nueva (session fixation)")
	}

	admin := send(r, http.MethodGet, "/admin", nil, nil, newCookie)
	if admin.Code != http.StatusOK {
		t.Fatalf("GET /admin autenticado: status %d, quería 200", admin.Code)
	}
	if !strings.Contains(admin.Body.String(), "Bienvenido, "+testUser) {
		t.Error("el dashboard debe mostrar el usuario autenticado")
	}
}

func TestLoginWithoutJavaScriptRedirects(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)

	rec := postLogin(r, cookie, csrf, testUser, testPass, false)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status %d, quería 303", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/admin" {
		t.Errorf("Location = %q, quería /admin", loc)
	}
}

func TestInvalidCredentialsAreIndistinguishable(t *testing.T) {
	r := defaultApp(t)

	cookie, csrf := openLogin(t, r)
	wrongPass := postLogin(r, cookie, csrf, testUser, "contraseña-mala", true)

	cookie, csrf = openLogin(t, r)
	unknownUser := postLogin(r, cookie, csrf, "nadie@example.com", testPass, true)

	for name, rec := range map[string]*httptest.ResponseRecorder{"contraseña mala": wrongPass, "usuario desconocido": unknownUser} {
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d, quería 401", name, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "Usuario o contraseña incorrectos.") {
			t.Errorf("%s: falta el mensaje de error", name)
		}
		if rec.Header().Get("HX-Redirect") != "" {
			t.Errorf("%s: un fallo no debe redirigir", name)
		}
	}
	if wrongPass.Body.String() != unknownUser.Body.String() {
		t.Error("las respuestas de error deben ser idénticas para no revelar si el usuario existe")
	}
}

func TestFailedLoginDoesNotAuthenticate(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)

	postLogin(r, cookie, csrf, testUser, "mal", true)

	admin := send(r, http.MethodGet, "/admin", nil, nil, cookie)
	if admin.Code != http.StatusSeeOther || admin.Header().Get("Location") != "/login" {
		t.Errorf("tras un login fallido /admin debe redirigir a /login, obtuvo %d", admin.Code)
	}
}

func TestLoginWithoutAdminConfiguredFails(t *testing.T) {
	r := newApp(t, auth.Credentials{}, false)
	cookie, csrf := openLogin(t, r)

	rec := postLogin(r, cookie, csrf, "", "", true)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("campos vacíos: status %d, quería 422", rec.Code)
	}

	rec = postLogin(r, cookie, csrf, testUser, testPass, true)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("sin administrador configurado: status %d, quería 401", rec.Code)
	}
}

func TestProtectedRouteRequiresSession(t *testing.T) {
	r := defaultApp(t)

	rec := send(r, http.MethodGet, "/admin", nil, nil, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Errorf("sin sesión: status %d, Location %q; quería 303 a /login", rec.Code, rec.Header().Get("Location"))
	}

	rec = send(r, http.MethodGet, "/admin", nil, map[string]string{"HX-Request": "true"}, nil)
	if rec.Header().Get("HX-Redirect") != "/login" {
		t.Errorf("petición HTMX sin sesión: HX-Redirect = %q, quería /login", rec.Header().Get("HX-Redirect"))
	}
}

func TestAnonymousSessionCannotAccessDashboard(t *testing.T) {
	r := defaultApp(t)
	cookie, _ := openLogin(t, r)

	rec := send(r, http.MethodGet, "/admin", nil, nil, cookie)
	if rec.Code != http.StatusSeeOther {
		t.Errorf("sesión anónima: status %d, quería 303", rec.Code)
	}
}

func TestLogoutInvalidatesSession(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)
	authCookie := sessionCookie(postLogin(r, cookie, csrf, testUser, testPass, true))

	// Obtiene el token CSRF de la sesión autenticada desde el dashboard.
	page := send(r, http.MethodGet, "/admin", nil, nil, authCookie)
	m := csrfMeta.FindStringSubmatch(page.Body.String())
	if m == nil {
		t.Fatal("el dashboard no incluye el token CSRF")
	}

	out := send(r, http.MethodPost, "/logout", url.Values{"csrf_token": {m[1]}}, nil, authCookie)
	if out.Code != http.StatusSeeOther || out.Header().Get("Location") != "/login" {
		t.Fatalf("POST /logout: status %d, quería 303 a /login", out.Code)
	}
	cleared := sessionCookie(out)
	if cleared == nil || cleared.MaxAge >= 0 {
		t.Error("el logout debe borrar la cookie de sesión")
	}

	// El token viejo ya no debe servir, aunque el cliente lo siga enviando.
	again := send(r, http.MethodGet, "/admin", nil, nil, authCookie)
	if again.Code != http.StatusSeeOther || again.Header().Get("Location") != "/login" {
		t.Errorf("tras logout /admin debe redirigir a /login, obtuvo %d", again.Code)
	}
}

func TestSessionFixationIsPrevented(t *testing.T) {
	r := defaultApp(t)
	preLogin, csrf := openLogin(t, r)

	rec := postLogin(r, preLogin, csrf, testUser, testPass, true)
	if sessionCookie(rec) == nil {
		t.Fatal("el login debe emitir una cookie nueva")
	}

	// La cookie que tenía el atacante antes del login no debe dar acceso al panel.
	admin := send(r, http.MethodGet, "/admin", nil, nil, preLogin)
	if admin.Code != http.StatusSeeOther {
		t.Errorf("la cookie previa al login no debe autenticar: status %d", admin.Code)
	}
}

func TestCSRFBlocksStateChangesWithoutValidToken(t *testing.T) {
	r := defaultApp(t)
	cookie, csrf := openLogin(t, r)
	authCookie := sessionCookie(postLogin(r, cookie, csrf, testUser, testPass, true))

	// Sin token.
	if rec := send(r, http.MethodPost, "/logout", url.Values{}, nil, authCookie); rec.Code != http.StatusForbidden {
		t.Errorf("logout sin token CSRF: status %d, quería 403", rec.Code)
	}
	// Con token incorrecto.
	if rec := send(r, http.MethodPost, "/logout", url.Values{"csrf_token": {"falso"}}, nil, authCookie); rec.Code != http.StatusForbidden {
		t.Errorf("logout con token falso: status %d, quería 403", rec.Code)
	}
	// La sesión sigue viva: los intentos fallidos no la cierran.
	if rec := send(r, http.MethodGet, "/admin", nil, nil, authCookie); rec.Code != http.StatusOK {
		t.Errorf("tras intentos CSRF fallidos la sesión debe seguir activa: status %d", rec.Code)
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
		t.Errorf("logout con cabecera X-CSRF-Token válida: status %d, quería 303", rec.Code)
	}
}

func TestLoginRequiresCSRFFromSameSession(t *testing.T) {
	r := defaultApp(t)
	cookieA, _ := openLogin(t, r)
	_, csrfB := openLogin(t, r) // token de otra sesión

	// Un sitio externo no conoce el token de la sesión de la víctima: con el token ajeno no hay login.
	rec := postLogin(r, cookieA, csrfB, testUser, testPass, true)
	if rec.Code != http.StatusForbidden {
		t.Errorf("token CSRF de otra sesión: status %d, quería 403", rec.Code)
	}
	if rec.Header().Get("HX-Redirect") == "/admin" {
		t.Error("no debe iniciar sesión con un token CSRF ajeno")
	}
}

func TestLoginWithoutSessionCookieIsRejected(t *testing.T) {
	r := defaultApp(t)
	_, csrf := openLogin(t, r)

	rec := postLogin(r, nil, csrf, testUser, testPass, true)
	if rec.Header().Get("HX-Redirect") != "/login" {
		t.Errorf("POST /login sin cookie: HX-Redirect = %q, quería /login", rec.Header().Get("HX-Redirect"))
	}
	if sessionCookie(rec) != nil {
		t.Error("sin sesión previa no debe emitirse una cookie autenticada")
	}
}

func TestPublicRoutesDoNotRequireSession(t *testing.T) {
	r := defaultApp(t)
	for _, path := range []string{"/", "/health", "/api/v1/status"} {
		if rec := send(r, http.MethodGet, path, nil, nil, nil); rec.Code != http.StatusOK {
			t.Errorf("GET %s: status %d, quería 200", path, rec.Code)
		}
	}
}
