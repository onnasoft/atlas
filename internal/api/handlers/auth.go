package handlers

import (
	"errors"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/middleware"
	"github.com/onnasoft/atlas/internal/api/web"
	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/logger"
)

const (
	msgInvalidCredentials = "Usuario o contraseña incorrectos."
	msgMissingFields      = "Escribe tu usuario y tu contraseña."
	msgServerError        = "No se pudo iniciar sesión. Inténtalo de nuevo más tarde."
)

// AuthHandler atiende el login, el logout y el panel de administración.
type AuthHandler struct {
	Auth         *auth.Service
	CookieSecure bool
}

// pageData son los datos que reciben las plantillas de las páginas del panel.
type pageData struct {
	Title     string
	CSRFToken string
	Username  string
	Initial   string
	Error     string
	Active    string // sección activa de la barra lateral; vacío es Overview
}

// LoginPage muestra el formulario de acceso. Crea una sesión anónima para el token CSRF del login,
// de modo que el POST solo pueda venir de esta página.
func (h *AuthHandler) LoginPage(c *gin.Context) {
	current, sess, ok := currentSession(c)
	if ok && sess.Authenticated {
		middleware.Redirect(c, "/admin")
		return
	}

	token, sess, created, err := h.Auth.Anonymous(current)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("no se pudo crear la sesión del login")
		c.String(http.StatusInternalServerError, msgServerError)
		return
	}
	if created {
		auth.SetSessionCookie(c.Writer, token, h.CookieSecure)
	}

	renderPage(c, http.StatusOK, "login", pageData{
		Title:     "Iniciar sesión",
		CSRFToken: sess.CSRFToken,
	})
}

// Login valida las credenciales. Si son correctas, rota la sesión y redirige a /admin.
// Los fallos responden 401 con el mismo mensaje, sin revelar si el usuario existe.
func (h *AuthHandler) Login(c *gin.Context) {
	oldToken, sess, ok := currentSession(c)
	if !ok {
		middleware.Redirect(c, "/login")
		return
	}

	identifier := strings.TrimSpace(c.PostForm("identifier"))
	password := c.PostForm("password")
	if identifier == "" || password == "" {
		h.loginError(c, http.StatusUnprocessableEntity, msgMissingFields, sess.CSRFToken)
		return
	}

	newToken, _, err := h.Auth.Login(oldToken, identifier, password)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidCredentials) {
			logger.Default.With("ip", c.ClientIP()).Warning("intento de login fallido")
			h.loginError(c, http.StatusUnauthorized, msgInvalidCredentials, sess.CSRFToken)
			return
		}
		logger.Default.With("error", err.Error()).Error("error al iniciar sesión")
		h.loginError(c, http.StatusInternalServerError, msgServerError, sess.CSRFToken)
		return
	}

	auth.SetSessionCookie(c.Writer, newToken, h.CookieSecure)
	logger.Default.With("ip", c.ClientIP()).Info("inicio de sesión")
	middleware.Redirect(c, "/admin")
}

// Logout invalida la sesión en el servidor y borra la cookie.
func (h *AuthHandler) Logout(c *gin.Context) {
	if token, _, ok := currentSession(c); ok {
		h.Auth.Logout(token)
		logger.Default.Info("cierre de sesión")
	}
	auth.ClearSessionCookie(c.Writer, h.CookieSecure)
	middleware.Redirect(c, "/login")
}

// Dashboard muestra el panel de administración. Requiere la sesión autenticada que valida RequireAuth.
func (h *AuthHandler) Dashboard(c *gin.Context) {
	_, sess, _ := currentSession(c)
	renderPage(c, http.StatusOK, "dashboard", pageData{
		Title:     "Overview",
		CSRFToken: sess.CSRFToken,
		Username:  sess.Username,
		Initial:   initial(sess.Username),
	})
}

// loginError responde con el mensaje de error. Con HTMX devuelve solo el fragmento; sin HTMX
// (formulario normal sin JavaScript) devuelve la página completa.
func (h *AuthHandler) loginError(c *gin.Context, status int, msg, csrfToken string) {
	if c.GetHeader("HX-Request") == "true" {
		body, err := web.RenderPartial("login", "alert", msg)
		if err != nil {
			c.String(http.StatusInternalServerError, msgServerError)
			return
		}
		c.Data(status, "text/html; charset=utf-8", body)
		return
	}
	renderPage(c, status, "login", pageData{
		Title:     "Iniciar sesión",
		CSRFToken: csrfToken,
		Error:     msg,
	})
}

func currentSession(c *gin.Context) (string, *auth.Session, bool) {
	return middleware.CurrentSession(c)
}

// renderPage ejecuta la plantilla completa antes de escribir la respuesta, para no enviar HTML a medias.
func renderPage(c *gin.Context, status int, page string, data pageData) {
	body, err := web.Render(page, data)
	if err != nil {
		logger.Default.With("page", page, "error", err.Error()).Error("error al renderizar la página")
		c.String(http.StatusInternalServerError, msgServerError)
		return
	}
	c.Data(status, "text/html; charset=utf-8", body)
}

// initial devuelve la primera letra del usuario en mayúscula, para el avatar del header.
func initial(name string) string {
	r, _ := utf8.DecodeRuneInString(name)
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}
