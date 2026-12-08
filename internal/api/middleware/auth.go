package middleware

import (
	"crypto/subtle"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/auth"
)

const (
	sessionContextKey = "atlas.session"
	csrfHeader        = "X-CSRF-Token"
	csrfFormField     = "csrf_token"
)

type sessionState struct {
	token   string
	session *auth.Session
}

// Redirect redirige al cliente. Las peticiones de HTMX reciben HX-Redirect, porque un 302 llegaría
// como respuesta a la petición AJAX y no cambiaría la página.
func Redirect(c *gin.Context, location string) {
	if c.GetHeader("HX-Request") == "true" {
		c.Header("HX-Redirect", location)
		c.Status(http.StatusOK)
	} else {
		c.Redirect(http.StatusSeeOther, location)
	}
	c.Abort()
}

// LoadSession busca la sesión de la cookie y la deja en el contexto si es válida.
func LoadSession(svc *auth.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if token, err := c.Cookie(auth.SessionCookieName); err == nil {
			if sess, ok := svc.Lookup(token); ok {
				c.Set(sessionContextKey, &sessionState{token: token, session: sess})
			}
		}
		c.Next()
	}
}

// CurrentSession devuelve el token y la sesión cargados por LoadSession.
func CurrentSession(c *gin.Context) (string, *auth.Session, bool) {
	v, ok := c.Get(sessionContextKey)
	if !ok {
		return "", nil, false
	}
	st := v.(*sessionState)
	return st.token, st.session, true
}

// CSRFProtect exige el token CSRF de la sesión en cada método que cambia estado (POST, PUT, PATCH,
// DELETE). El token llega en la cabecera X-CSRF-Token (HTMX) o en el campo csrf_token (formularios).
// Si no hay sesión, redirige al login para obtener una nueva.
func CSRFProtect(svc *auth.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead || c.Request.Method == http.MethodOptions {
			c.Next()
			return
		}

		_, sess, ok := CurrentSession(c)
		if !ok {
			Redirect(c, "/login")
			return
		}

		sent := c.GetHeader(csrfHeader)
		if sent == "" {
			sent = c.PostForm(csrfFormField)
		}
		if sent == "" || subtle.ConstantTimeCompare([]byte(sent), []byte(sess.CSRFToken)) != 1 {
			c.String(http.StatusForbidden, "Token de seguridad inválido. Recarga la página e inténtalo de nuevo.")
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireAuth deja pasar solo las peticiones con una sesión autenticada. Las demás van al login.
func RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, sess, ok := CurrentSession(c); !ok || !sess.Authenticated {
			Redirect(c, "/login")
			return
		}
		c.Next()
	}
}

// SecurityHeaders añade cabeceras de seguridad a las páginas del panel: CSP estricta, sin
// framing y sin caché para contenido con sesión.
func SecurityHeaders() gin.HandlerFunc {
	const csp = "default-src 'self'; " +
		"script-src 'self' 'unsafe-eval'; " + // Alpine.js evalúa las expresiones de x-data
		"style-src 'self' 'unsafe-inline'; " + // HTMX inserta estilos para sus indicadores
		"img-src 'self' data:; " +
		"connect-src 'self'; " +
		"form-action 'self'; " +
		"base-uri 'self'; " +
		"frame-ancestors 'none'"

	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		c.Next()
	}
}

// RequireAPIAuth exige sesión en las rutas JSON de la API: responde 401 en vez de redirigir al login.
func RequireAPIAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, sess, ok := CurrentSession(c); !ok || !sess.Authenticated {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Inicia sesión para usar la búsqueda."})
			return
		}
		c.Next()
	}
}
