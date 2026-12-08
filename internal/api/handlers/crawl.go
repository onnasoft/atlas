package handlers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/onnasoft/atlas/internal/crawler"
	"github.com/onnasoft/atlas/internal/logger"
)

// CrawlAdmin is what the panel needs from the crawler. *crawler.Crawler fulfills it.
type CrawlAdmin interface {
	AddSeed(ctx context.Context, raw string) (crawler.Seed, error)
	RemoveSeed(ctx context.Context, host string) error
	ListSeeds(ctx context.Context) ([]crawler.Seed, error)
	Progress(ctx context.Context) ([]crawler.HostSummary, error)
	RevisitInterval(ctx context.Context) time.Duration
	SetRevisitInterval(ctx context.Context, d time.Duration) error
	SetHostRevisit(ctx context.Context, host string, d time.Duration) error
	HostRevisits(ctx context.Context) (map[string]time.Duration, error)
	ReindexAll(ctx context.Context) (int64, error)
}

const msgCrawlDisabled = "The crawler is disabled. Set crawler.enabled in atlas.yaml."

// CrawlHandler serves the administration of the crawler's seeds.
type CrawlHandler struct {
	Crawler CrawlAdmin // nil if the crawler is not enabled
}

type addSeedRequest struct {
	URL string `json:"url" form:"url"`
}

// ListSeeds returns the stored seeds.
func (h *CrawlHandler) ListSeeds(c *gin.Context) {
	if h.Crawler == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": msgCrawlDisabled})
		return
	}
	seeds, err := h.Crawler.ListSeeds(c.Request.Context())
	if err != nil {
		logger.Default.With("error", err.Error()).Error("could not read the seeds")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read the seeds."})
		return
	}
	if seeds == nil {
		seeds = []crawler.Seed{}
	}
	c.JSON(http.StatusOK, gin.H{"seeds": seeds})
}

// AddSeed adds a starting URL. Its host is placed within the crawl scope.
func (h *CrawlHandler) AddSeed(c *gin.Context) {
	if h.Crawler == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": msgCrawlDisabled})
		return
	}
	var req addSeedRequest
	if err := c.ShouldBind(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Send a body with the url field."})
		return
	}

	seed, err := h.Crawler.AddSeed(c.Request.Context(), req.URL)
	switch {
	case errors.Is(err, crawler.ErrInvalidSeed):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, crawler.ErrSeedExists):
		c.JSON(http.StatusConflict, gin.H{"error": err.Error()})
	case err != nil:
		logger.Default.With("url", req.URL).With("error", err.Error()).Error("could not add the seed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "The seed was saved but could not be queued. It will be queued when Atlas restarts."})
	default:
		c.JSON(http.StatusCreated, seed)
	}
}

// RemoveSeed removes a host from the crawl scope. The host goes in the path.
func (h *CrawlHandler) RemoveSeed(c *gin.Context) {
	if h.Crawler == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": msgCrawlDisabled})
		return
	}
	err := h.Crawler.RemoveSeed(c.Request.Context(), c.Param("host"))
	switch {
	case errors.Is(err, crawler.ErrSeedNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case err != nil:
		logger.Default.With("host", c.Param("host")).With("error", err.Error()).Error("could not remove the seed")
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not remove the seed."})
	default:
		c.Status(http.StatusNoContent)
	}
}
