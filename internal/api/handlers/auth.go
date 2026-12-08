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
	msgInvalidCredentials = "Incorrect username or password."
	msgMissingFields      = "Enter your username and password."
	msgServerError        = "Could not sign in. Try again later."
)

// AuthHandler serves login, logout and the admin panel.
type AuthHandler struct {
	Auth         *auth.Service
	CookieSecure bool
}

// pageData is the data the templates of the panel pages receive.
type pageData struct {
	Title     string
	CSRFToken string
	Username  string
	Initial   string
	Error     string
	Active    string // active section of the sidebar; empty means Overview
}

// LoginPage shows the login form. It creates an anonymous session for the login's CSRF token,
// so that the POST can only come from this page.
func (h *AuthHandler) LoginPage(c *gin.Context) {
	current, sess, ok := currentSession(c)
	if ok && sess.Authenticated {
		middleware.Redirect(c, "/admin")
		return
	}

	token, sess, created, err := h.Auth.Anonymous(current)
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not create the login session")
		c.String(http.StatusInternalServerError, msgServerError)
		return
	}
	if created {
		auth.SetSessionCookie(c.Writer, token, h.CookieSecure)
	}

	renderPage(c, http.StatusOK, "login", pageData{
		Title:     "Sign in",
		CSRFToken: sess.CSRFToken,
	})
}

// Login validates the credentials. If they are correct, it rotates the session and redirects to /admin.
// Failures answer 401 with the same message, without revealing whether the user exists.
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
			logger.Default.With("ip", c.ClientIP()).Warning("failed login attempt")
			h.loginError(c, http.StatusUnauthorized, msgInvalidCredentials, sess.CSRFToken)
			return
		}
		logger.Default.With("error", err.Error()).Error("error signing in")
		h.loginError(c, http.StatusInternalServerError, msgServerError, sess.CSRFToken)
		return
	}

	auth.SetSessionCookie(c.Writer, newToken, h.CookieSecure)
	logger.Default.With("ip", c.ClientIP()).Info("signed in")
	middleware.Redirect(c, "/admin")
}

// Logout invalidates the session on the server and deletes the cookie.
func (h *AuthHandler) Logout(c *gin.Context) {
	if token, _, ok := currentSession(c); ok {
		h.Auth.Logout(token)
		logger.Default.Info("signed out")
	}
	auth.ClearSessionCookie(c.Writer, h.CookieSecure)
	middleware.Redirect(c, "/login")
}

// Dashboard shows the admin panel. It requires the authenticated session that RequireAuth validates.
func (h *AuthHandler) Dashboard(c *gin.Context) {
	_, sess, _ := currentSession(c)
	renderPage(c, http.StatusOK, "dashboard", pageData{
		Title:     "Overview",
		CSRFToken: sess.CSRFToken,
		Username:  sess.Username,
		Initial:   initial(sess.Username),
	})
}

// loginError answers with the error message. With HTMX it returns only the fragment; without HTMX
// (a normal form without JavaScript) it returns the full page.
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
		Title:     "Sign in",
		CSRFToken: csrfToken,
		Error:     msg,
	})
}

func currentSession(c *gin.Context) (string, *auth.Session, bool) {
	return middleware.CurrentSession(c)
}

// renderPage runs the full template before writing the response, so that no half-written HTML is sent.
func renderPage(c *gin.Context, status int, page string, data pageData) {
	body, err := web.Render(page, data)
	if err != nil {
		logger.Default.With("page", page, "error", err.Error()).Error("error rendering the page")
		c.String(http.StatusInternalServerError, msgServerError)
		return
	}
	c.Data(status, "text/html; charset=utf-8", body)
}

// initial returns the first letter of the user in uppercase, for the header avatar.
func initial(name string) string {
	r, _ := utf8.DecodeRuneInString(name)
	if r == utf8.RuneError {
		return "?"
	}
	return string(unicode.ToUpper(r))
}
