package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/web"
)

// Home serves the landing page.
func Home(c *gin.Context) {
	c.Data(http.StatusOK, "text/html; charset=utf-8", web.Index)
}
