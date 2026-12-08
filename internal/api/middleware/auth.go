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

// Redirect sends the client elsewhere. HTMX requests get HX-Redirect, because a 302 would arrive
// as the answer to the AJAX request and would not change the page.
func Redirect(c *gin.Context, location string) {
	if c.GetHeader("HX-Request") == "true" {
		c.Header("HX-Redirect", location)
		c.Status(http.StatusOK)
	} else {
		c.Redirect(http.StatusSeeOther, location)
	}
	c.Abort()
}

// LoadSession looks up the session of the cookie and puts it in the context if it is valid.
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

// CurrentSession returns the token and session loaded by LoadSession.
func CurrentSession(c *gin.Context) (string, *auth.Session, bool) {
	v, ok := c.Get(sessionContextKey)
	if !ok {
		return "", nil, false
	}
	st := v.(*sessionState)
	return st.token, st.session, true
}

// CSRFProtect requires the session's CSRF token on every method that changes state (POST, PUT, PATCH,
// DELETE). The token arrives in the X-CSRF-Token header (HTMX) or in the csrf_token field (forms).
// If there is no session, it redirects to login to get a new one.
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
			c.String(http.StatusForbidden, "Invalid security token. Reload the page and try again.")
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireAuth only lets through requests with an authenticated session. The others go to login.
func RequireAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, sess, ok := CurrentSession(c); !ok || !sess.Authenticated {
			Redirect(c, "/login")
			return
		}
		c.Next()
	}
}

// SecurityHeaders adds security headers to the panel pages: strict CSP, no
// framing and no caching for content with a session.
func SecurityHeaders() gin.HandlerFunc {
	const csp = "default-src 'self'; " +
		"script-src 'self' 'unsafe-eval'; " + // Alpine.js evaluates the x-data expressions
		"style-src 'self' 'unsafe-inline'; " + // HTMX inserts styles for its indicators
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

// RequireAPIAuth requires a session on the API's JSON routes: it answers 401 instead of redirecting to login.
func RequireAPIAuth() gin.HandlerFunc {
	return func(c *gin.Context) {
		if _, sess, ok := CurrentSession(c); !ok || !sess.Authenticated {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "Sign in to use search."})
			return
		}
		c.Next()
	}
}
