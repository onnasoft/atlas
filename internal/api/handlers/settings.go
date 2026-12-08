package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/config"
)

// SettingsHandler muestra la configuración efectiva de Atlas. Es de solo lectura.
type SettingsHandler struct {
	Sections []config.Section
}

type settingsPage struct {
	pageData
	Sections []config.Section
}

// Page muestra los ajustes. Los cambios se hacen en atlas.yaml y en el entorno, y requieren reiniciar.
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
