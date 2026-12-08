package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/config"
)

// SettingsHandler shows Atlas's effective configuration. It is read-only.
type SettingsHandler struct {
	Sections []config.Section
}

type settingsPage struct {
	pageData
	Sections []config.Section
}

// Page shows the settings. Changes are made in atlas.yaml and in the environment, and require a restart.
func (h *SettingsHandler) Page(c *gin.Context) {
	_, sess, _ := currentSession(c)
	data := settingsPage{
		pageData: pageData{
			Title: "Settings", CSRFToken: sess.CSRFToken, Username: sess.Username,
			Initial: initial(sess.Username), Active: "settings",
		},
		Sections: h.Sections,
	}
	renderHTML(c, http.StatusOK, "settings", data)
}
