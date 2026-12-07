package main

import (
	"context"
	"fmt"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go"

	"github.com/onnasoft/atlas/internal/api/handlers"
	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/config"
	"github.com/onnasoft/atlas/internal/crawler"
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

	var crawlAdmin handlers.CrawlAdmin // nil: el rastreador está desactivado
	if cfg.CrawlEnabled {
		c, err := startCrawler(cfg)
		if err != nil {
			logger.Default.Error("no se pudo iniciar el rastreador: ", err)
			os.Exit(1)
		}
		crawlAdmin = c
	}

	r := gin.New()
	routes.Register(r, routes.Deps{
		Auth:         authSvc,
		CookieSecure: cfg.CookieSecure,
		Crawl:        crawlAdmin,
	})

	logger.Default.Info("servidor iniciado en " + cfg.Addr)
	if err := r.Run(cfg.Addr); err != nil {
		logger.Default.Error("el servidor se detuvo: ", err)
		os.Exit(1)
	}
}

// startCrawler conecta con NATS y ejecuta el rastreador en segundo plano.
func startCrawler(cfg config.Config) (*crawler.Crawler, error) {
	ctx := context.Background()

	nc, err := nats.Connect(cfg.NATSURL, nats.Name("atlas"))
	if err != nil {
		return nil, fmt.Errorf("NATS en %s: %w", cfg.NATSURL, err)
	}
	c, err := crawler.New(ctx, nc, cfg.Crawl)
	if err != nil {
		nc.Close()
		return nil, err
	}

	go func() {
		if err := c.Run(ctx); err != nil {
			logger.Default.Error("el rastreador se detuvo: ", err)
		}
	}()
	logger.Default.Info(fmt.Sprintf("rastreador iniciado con %d worker(s)", cfg.Crawl.Workers))
	return c, nil
}
