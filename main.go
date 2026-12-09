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
	"github.com/onnasoft/atlas/internal/assistant"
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
		logger.Default.Error("invalid configuration: ", err)
		os.Exit(1)
	}
	if err := logger.Default.SetFormat(cfg.LogFormat); err != nil {
		logger.Default.Error(err)
		os.Exit(1)
	}

	authSvc, err := auth.NewService(cfg.Admin)
	if err != nil {
		logger.Default.Error("could not start authentication: ", err)
		os.Exit(1)
	}
	if !authSvc.Configured() {
		logger.Default.Warning("no administrator configured: define admin.username and admin.password_hash in atlas.yaml (the hash can come from ${ATLAS_ADMIN_PASSWORD_HASH}). Login will be disabled.")
	}
	if !cfg.CookieSecure {
		logger.Default.Warning("session cookies are not Secure; set server.cookie_secure: true in atlas.yaml if you serve Atlas over HTTPS")
	}

	// The database stores the crawler state and the relevance judgments.
	var pool *pgxpool.Pool
	var judgments relevance.Store
	var candidates handlers.CandidateReviewer
	var reports handlers.ReportSnapshots // nil: the report is calculated on every visit
	if cfg.DatabaseURL != "" {
		pool, err = store.Open(context.Background(), cfg.DatabaseURL)
		if err != nil {
			logger.Default.Error("could not open the database: ", err)
			os.Exit(1)
		}
		judgments = store.NewJudgments(pool)
		candidates = store.NewCandidateQueries(pool)
		reports = store.NewReports(pool)
	}

	// Destination of the processed documents: atlas-storage, if it is configured.
	var sink document.Sink
	var searcher handlers.Searcher
	var storageClient *storage.Client
	if cfg.StorageURL != "" {
		storageClient = storage.New(cfg.StorageURL, cfg.StorageToken)
		checkStorage(storageClient, cfg.StorageURL)
		sink = storageClient
		searcher = storageClient
	}

	var docIndex handlers.DocumentIndex // nil: no database
	if pool != nil {
		docIndex = store.NewDocuments(pool)
	}
	var docReader handlers.DocumentReader // nil: no storage
	if storageClient != nil {
		docReader = storageClient
	}

	var crawlAdmin handlers.CrawlAdmin // nil: the crawler is disabled
	if cfg.CrawlEnabled {
		c, err := startCrawler(cfg, pool, sink)
		if err != nil {
			logger.Default.Error("could not start the crawler: ", err)
			os.Exit(1)
		}
		crawlAdmin = c
	}

	policy, err := assistant.NewPolicy(cfg.Assistant.Review, cfg.Assistant.SensitiveTerms)
	if err != nil {
		logger.Default.Error("invalid assistant configuration: ", err)
		os.Exit(1)
	}
	var sections handlers.SectionReader // nil: the storage is not configured
	if storageClient != nil {
		sections = storageClient
	}
	var grades handlers.GradeSuggester // nil: the assistant is not configured
	if pool != nil && storageClient != nil && cfg.Assistant.Enabled {
		grades = &assistant.GradeService{
			Reranker:  storageClient,
			ModelName: "bge-reranker-base",
			Search:    storageClient,
			Judged:    store.NewJudgments(pool),
			Store:     store.NewSuggestions(pool),
			Policy:    policy,
		}
	}

	var suggest func(context.Context) (assistant.Result, error) // nil: the assistant is not configured
	if pool != nil && storageClient != nil && cfg.Assistant.Enabled {
		a := cfg.Assistant
		suggest = func(ctx context.Context) (assistant.Result, error) {
			svc := &assistant.Service{
				Model:      assistant.NewOpenAI(a.URL, a.APIKey, a.Model),
				ModelName:  a.Model,
				Documents:  store.NewDocuments(pool),
				Content:    storageClient,
				Candidates: store.NewCandidateQueries(pool),
				SampleSize: a.SampleSize,
				Queries:    a.Queries,
			}
			return svc.Generate(ctx)
		}
	}

	r := gin.New()
	routes.Register(r, routes.Deps{
		Auth:         authSvc,
		CookieSecure: cfg.CookieSecure,
		Crawl:        crawlAdmin,
		Search:       searcher,
		Judgments:    judgments,
		Candidates:   candidates,
		Sections:     sections,
		Reports:      reports,
		Languages:    docIndex,
		Suggest:      suggest,
		Grades:       grades,
		Policy:       policy,
		Fetcher:      crawler.NewFetcher(cfg.Crawl.UserAgent),
		UserAgent:    cfg.Crawl.UserAgent,
		DocIndex:     docIndex,
		DocReader:    docReader,
		Settings:     cfg.Sections(),
		MCPToken:     cfg.MCPToken,
	})

	logger.Default.Info("server started on " + cfg.Addr)
	if err := r.Run(cfg.Addr); err != nil {
		logger.Default.Error("the server stopped: ", err)
		os.Exit(1)
	}
}

// startCrawler connects to NATS and runs the crawler in the background.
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
			logger.Default.Error("the crawler stopped: ", err)
		}
	}()
	logger.Default.Info(fmt.Sprintf("crawler started with %d worker(s)", cfg.Crawl.Workers))
	return c, nil
}

// checkStorage checks at startup that atlas-storage responds. It does not stop Atlas if it fails:
// the storage can recover later.
func checkStorage(client *storage.Client, url string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Health(ctx); err != nil {
		logger.Default.Warning("atlas-storage is not responding: ", err)
		return
	}
	logger.Default.Info("atlas-storage conectado en " + url)
}
