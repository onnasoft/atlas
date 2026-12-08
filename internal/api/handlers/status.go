package handlers

import (
	"net/http"
	"runtime"
	"time"

	"github.com/gin-gonic/gin"
)

// Version can be overridden at build time:
//
//	go build -ldflags "-X github.com/onnasoft/atlas/internal/api/handlers.Version=1.0.0"
var Version = "dev"

var startTime = time.Now()

// Health reports whether the service is alive. Meant for health checks.
func Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// Status returns basic information about the service.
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
