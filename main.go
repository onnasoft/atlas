package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/nats-io/nats.go"

	"github.com/onnasoft/atlas/internal/api/handlers"
	"github.com/onnasoft/atlas/internal/api/routes"
	"github.com/onnasoft/atlas/internal/auth"
	"github.com/onnasoft/atlas/internal/browser"
	"github.com/onnasoft/atlas/internal/config"
	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
	"github.com/onnasoft/atlas/internal/relevance"
	"github.com/onnasoft/atlas/internal/storage"
	"github.com/onnasoft/atlas/internal/store"

	"github.com/jackc/pgx/v5/pgxpool"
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
		logger.Default.Warning("no hay administrador configurado: define admin.username y admin.password_hash en atlas.yaml (el hash puede venir de ${ATLAS_ADMIN_PASSWORD_HASH}). El login estará deshabilitado.")
	}
	if !cfg.CookieSecure {
		logger.Default.Warning("las cookies de sesión no son Secure; pon server.cookie_secure: true en atlas.yaml si sirves Atlas por HTTPS")
	}

	// La base de datos guarda el estado del rastreador y the relevance judgments.
	var pool *pgxpool.Pool
	var judgments relevance.Store
	if cfg.DatabaseURL != "" {
		pool, err = store.Open(context.Background(), cfg.DatabaseURL)
		if err != nil {
			logger.Default.Error("no se pudo abrir la base de datos: ", err)
			os.Exit(1)
		}
		judgments = store.NewJudgments(pool)
	}

	// Destino de los documentos procesados: atlas-storage, si está configurado.
	var sink document.Sink
	var searcher handlers.Searcher
	var storageClient *storage.Client
	if cfg.StorageURL != "" {
		storageClient = storage.New(cfg.StorageURL, cfg.StorageToken)
		checkStorage(storageClient, cfg.StorageURL)
		sink = storageClient
		searcher = storageClient
	}

	var docIndex handlers.DocumentIndex // nil: sin base de datos
	if pool != nil {
		docIndex = store.NewDocuments(pool)
	}
	var docReader handlers.DocumentReader // nil: sin almacenamiento
	if storageClient != nil {
		docReader = storageClient
	}

	var crawlAdmin handlers.CrawlAdmin // nil: el rastreador está desactivado
	if cfg.CrawlEnabled {
		c, err := startCrawler(cfg, pool, sink)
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
		Search:       searcher,
		Judgments:    judgments,
		Fetcher:      crawler.NewFetcher(cfg.Crawl.UserAgent),
		UserAgent:    cfg.Crawl.UserAgent,
		DocIndex:     docIndex,
		DocReader:    docReader,
		Settings:     cfg.Sections(),
		MCPToken:     cfg.MCPToken,
	})

	logger.Default.Info("servidor iniciado en " + cfg.Addr)
	if err := r.Run(cfg.Addr); err != nil {
		logger.Default.Error("el servidor se detuvo: ", err)
		os.Exit(1)
	}
}

// startCrawler conecta con NATS y ejecuta el rastreador en segundo plano.
func startCrawler(cfg config.Config, pool *pgxpool.Pool, sink document.Sink) (*crawler.Crawler, error) {
	ctx := context.Background()

	nc, err := nats.Connect(cfg.NATSURL, nats.Name("atlas"))
	if err != nil {
		return nil, fmt.Errorf("NATS en %s: %w", cfg.NATSURL, err)
	}
	opts := []crawler.Option{
		crawler.WithDocuments(store.NewDocuments(pool), sink),
		crawler.WithSettings(store.NewCrawlSettings(pool)),
	}
	if b := cfg.CrawlBrowser; b.Enabled {
		opts = append(opts, crawler.WithBrowser(browser.NewClient(nc, b.Subject, b.Timeout),
			store.NewHostRenders(pool), b.Probes, b.ReviseAfter))
	}
	c, err := crawler.New(ctx, nc, store.NewCrawlState(pool), cfg.Crawl, opts...)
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

// checkStorage comprueba al arrancar que atlas-storage responde. No detiene Atlas si falla:
// el almacenamiento se puede recuperar más tarde.
func checkStorage(client *storage.Client, url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Health(ctx); err != nil {
		logger.Default.Warning("atlas-storage no responde: ", err)
		return
	}
	logger.Default.Info("atlas-storage conectado en " + url)
}
