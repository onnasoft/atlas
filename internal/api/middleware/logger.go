package middleware

import (
	"fmt"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/logger"
)

// RequestLogger logs each HTTP request with method, path, status, latency and client IP.
// 5xx are logged as errors and 4xx as warnings.
func RequestLogger() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		path := c.Request.URL.Path

		c.Next()

		status := c.Writer.Status()
		entry := logger.Default.With(
			"method", c.Request.Method,
			"path", path,
			"status", status,
			"latency", time.Since(start).String(),
			"ip", c.ClientIP(),
		)
		msg := fmt.Sprintf("%s %s", c.Request.Method, path)
		switch {
		case status >= 500:
			entry.Error(msg)
		case status >= 400:
			entry.Warning(msg)
		default:
			entry.Info(msg)
		}
	}
}
