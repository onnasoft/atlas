package crawler

import (
	"context"
	"errors"
	"time"

	"github.com/onnasoft/atlas/internal/logger"
)

// Settings are the settings the administrator changes at runtime. The revisit interval can be global
// (host "") or specific to a domain; if a domain has none, it uses the global one, and if there is none
// either, the one from atlas.yaml.
type Settings interface {
	// RevisitInterval returns the interval stored for host; zero if there is none.
	RevisitInterval(ctx context.Context, host string) (time.Duration, error)
	// SetRevisitInterval stores the interval for host; with d = 0 the domain goes back to the global one.
	SetRevisitInterval(ctx context.Context, host string, d time.Duration) error
	// ListHostRevisits returns the specific interval of each domain.
	ListHostRevisits(ctx context.Context) (map[string]time.Duration, error)
}

// ErrNoSettings reports that the crawler has nowhere to store the settings.
var ErrNoSettings = errors.New("the crawler has no settings store")

var errInvalidInterval = errors.New("the interval must be greater than zero")

// WithSettings connects the settings that can be changed from the admin panel.
func WithSettings(s Settings) Option {
	return func(c *Crawler) { c.settings = s }
}

// revisitFor returns the revisit interval in effect for host. If the settings cannot be read, it uses the
// configured one: a page is not left unscheduled because the settings database failed.
func (c *Crawler) revisitFor(ctx context.Context, host string) time.Duration {
	if c.settings == nil {
		return c.cfg.RevisitInterval
	}
	if d, err := c.settings.RevisitInterval(ctx, host); err == nil && d > 0 {
		return d
	} else if err != nil {
		logger.Default.Warning("could not read the revisit interval: " + err.Error())
	}
	if host != "" {
		if d, err := c.settings.RevisitInterval(ctx, ""); err == nil && d > 0 {
			return d
		}
	}
	return c.cfg.RevisitInterval
}

// RevisitInterval returns the global interval in effect.
func (c *Crawler) RevisitInterval(ctx context.Context) time.Duration {
	return c.revisitFor(ctx, "")
}

// SetRevisitInterval changes the global interval. With d = 0 nothing is done: the global one always exists.
func (c *Crawler) SetRevisitInterval(ctx context.Context, d time.Duration) error {
	return c.SetHostRevisit(ctx, "", d)
}

// SetHostRevisit changes the interval of a domain; d = 0 removes it and the domain uses the global one.
func (c *Crawler) SetHostRevisit(ctx context.Context, host string, d time.Duration) error {
	if c.settings == nil {
		return ErrNoSettings
	}
	if d < 0 {
		return errInvalidInterval
	}
	return c.settings.SetRevisitInterval(ctx, host, d)
}

// HostRevisits returns the specific interval of each domain.
func (c *Crawler) HostRevisits(ctx context.Context) (map[string]time.Duration, error) {
	if c.settings == nil {
		return map[string]time.Duration{}, nil
	}
	return c.settings.ListHostRevisits(ctx)
}

// ReindexAll schedules the revisit of all finished pages for now. It returns how many it affected.
func (c *Crawler) ReindexAll(ctx context.Context) (int64, error) {
	return c.state.ForceRevisit(ctx, time.Now())
}
