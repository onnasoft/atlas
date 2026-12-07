package main

import (
	"os"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/config"
	"github.com/onnasoft/atlas/internal/logger"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		logger.Default.Error("configuración inválida: ", err)
		os.Exit(1)
	}
	if err := logger.Default.SetFormat(cfg.LogFormat); err != nil {
		logger.Default.Error(err)
		os.Exit(1)
	}

	authSvc, err := auth.NewService(cfg.Admin)
	if err != nil {
		logger.Default.Error("no se pudo iniciar la autenticación: ", err)
		os.Exit(1)
	}
	if !authSvc.Configured() {
		logger.Default.Warning("no hay administrador configurado: define ATLAS_ADMIN_USERNAME y ATLAS_ADMIN_PASSWORD_HASH (o ATLAS_ADMIN_PASSWORD). El login estará deshabilitado.")
	}
	if !cfg.CookieSecure {
		logger.Default.Warning("las cookies de sesión no son Secure; actívalo con ATLAS_COOKIE_SECURE=true si sirves Atlas por HTTPS")
	}

	r := gin.New()
	routes.Register(r, routes.Deps{
		Auth:         authSvc,
		CookieSecure: cfg.CookieSecure,
	})

	logger.Default.Info("servidor iniciado en " + cfg.Addr)
	if err := r.Run(cfg.Addr); err != nil {
		logger.Default.Error("el servidor se detuvo: ", err)
		os.Exit(1)
	}
}
