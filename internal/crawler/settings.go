package crawler

import (
	"context"
	"errors"
	"time"

	"github.com/onnasoft/atlas/internal/logger"
)

// Settings son los ajustes que el administrador cambia en caliente. El intervalo de revisita puede ser
// global (host "") o propio de un dominio; si un dominio no tiene uno, usa el global, y si no hay
// ninguno, el de atlas.yaml.
type Settings interface {
	// RevisitInterval devuelve el intervalo guardado para host; cero si no hay ninguno.
	RevisitInterval(ctx context.Context, host string) (time.Duration, error)
	// SetRevisitInterval guarda el intervalo de host; con d = 0 el dominio vuelve al global.
	SetRevisitInterval(ctx context.Context, host string, d time.Duration) error
	// ListHostRevisits devuelve los intervalos propios de cada dominio.
	ListHostRevisits(ctx context.Context) (map[string]time.Duration, error)
}

// ErrNoSettings indica que el rastreador no tiene dónde guardar los ajustes.
var ErrNoSettings = errors.New("el rastreador no tiene almacén de ajustes")

var errInvalidInterval = errors.New("el intervalo debe ser mayor que cero")

// WithSettings conecta los ajustes que se pueden cambiar desde el panel.
func WithSettings(s Settings) Option {
	return func(c *Crawler) { c.settings = s }
}

// revisitFor devuelve el intervalo de revisita vigente para host. Si los ajustes no se pueden leer, usa
// el de la configuración: una página no deja de programarse por un fallo de la base de ajustes.
func (c *Crawler) revisitFor(ctx context.Context, host string) time.Duration {
	if c.settings == nil {
		return c.cfg.RevisitInterval
	}
	if d, err := c.settings.RevisitInterval(ctx, host); err == nil && d > 0 {
		return d
	} else if err != nil {
		logger.Default.Warning("no se pudo leer el intervalo de revisita: " + err.Error())
	}
	if host != "" {
		if d, err := c.settings.RevisitInterval(ctx, ""); err == nil && d > 0 {
			return d
		}
	}
	return c.cfg.RevisitInterval
}

// RevisitInterval devuelve el intervalo global vigente.
func (c *Crawler) RevisitInterval(ctx context.Context) time.Duration {
	return c.revisitFor(ctx, "")
}

// SetRevisitInterval cambia el intervalo global. Con d = 0 no se hace nada: el global siempre existe.
func (c *Crawler) SetRevisitInterval(ctx context.Context, d time.Duration) error {
	return c.SetHostRevisit(ctx, "", d)
}

// SetHostRevisit cambia el intervalo de un dominio; d = 0 lo quita y el dominio usa el global.
func (c *Crawler) SetHostRevisit(ctx context.Context, host string, d time.Duration) error {
	if c.settings == nil {
		return ErrNoSettings
	}
	if d < 0 {
		return errInvalidInterval
	}
	return c.settings.SetRevisitInterval(ctx, host, d)
}

// HostRevisits devuelve los intervalos propios de cada dominio.
func (c *Crawler) HostRevisits(ctx context.Context) (map[string]time.Duration, error) {
	if c.settings == nil {
		return map[string]time.Duration{}, nil
	}
	return c.settings.ListHostRevisits(ctx)
}

// ReindexAll programa para ya la revisita de todas las páginas terminadas. Devuelve cuántas afectó.
func (c *Crawler) ReindexAll(ctx context.Context) (int64, error) {
	return c.state.ForceRevisit(ctx, time.Now())
}
