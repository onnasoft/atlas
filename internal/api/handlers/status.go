package handlers

import (
	"net/http"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
)

// Version se puede sobrescribir al compilar:
//
//	go build -ldflags "-X github.com/onnasoft/atlas/internal/api/handlers.Version=1.0.0"
var Version = "dev"

var startTime = time.Now()

// Health responde si el servicio está vivo. Pensado para health checks.
func Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Status devuelve información básica del servicio.
func Status(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"service":        "atlas",
		"status":         "ok",
		"version":        Version,
		"go_version":     runtime.Version(),
		"uptime_seconds": int64(time.Since(startTime).Seconds()),
		"server_time":    time.Now().UTC().Format(time.RFC3339),
	})
}
