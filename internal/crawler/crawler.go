package crawler

import (
	"bytes"
	"context"
	"fmt"
	"mime"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/onnasoft/atlas/internal/logger"
)

// maxSitemapDocs limita cuántos sitemaps se leen por host, contando los hijos de un índice.
const maxSitemapDocs = 20

// Config controla el rastreo.
type Config struct {
	UserAgent       string        // se envía en cada petición y se usa para robots.txt
	MaxDepth        int           // saltos máximos desde una semilla
	MaxPagesPerHost int           // páginas máximas que se descargan por host
	DelayPerHost    time.Duration // espera mínima entre peticiones a un mismo host
	Workers         int           // tareas procesadas en paralelo
}

// Crawler coordina la cola, las descargas y la política de cada host.
type Crawler struct {
	cfg      Config
	frontier *Frontier
	fetcher  *Fetcher
	limiter  *HostLimiter
	seeds    *seedStore

	mu    sync.RWMutex        // protege scope, hosts y los contadores de páginas
	scope map[string]struct{} // hosts permitidos: los de las semillas
	hosts map[string]*hostState
}

// hostState guarda lo que se sabe de un host durante la ejecución.
type hostState struct {
	mu     sync.Mutex // serializa la carga de robots.txt y de sitemaps
	robots *Robots
	pages  int
}

// New conecta el rastreador a NATS: crea la cola y el almacén de semillas, y carga el alcance
// con las semillas que ya existen de ejecuciones anteriores.
func New(ctx context.Context, nc *nats.Conn, cfg Config) (*Crawler, error) {
	frontier, err := NewFrontier(ctx, nc)
	if err != nil {
		return nil, err
	}
	store, err := newSeedStore(ctx, nc)
	if err != nil {
		return nil, fmt.Errorf("bucket de semillas: %w", err)
	}
	c := &Crawler{
		cfg:      cfg,
		frontier: frontier,
		fetcher:  NewFetcher(cfg.UserAgent),
		limiter:  NewHostLimiter(),
		seeds:    store,
		scope:    make(map[string]struct{}),
		hosts:    make(map[string]*hostState),
	}
	existing, err := store.list(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range existing {
		c.scope[s.Host] = struct{}{}
	}
	return c, nil
}

// AddSeed añade un host al alcance y encola su URL. Guarda la semilla antes de encolarla: si la
// publicación falla, la semilla queda guardada y se encolará al reiniciar.
func (c *Crawler) AddSeed(ctx context.Context, raw string) (Seed, error) {
	u, err := Normalize(raw)
	if err != nil {
		return Seed{}, ErrInvalidSeed
	}
	seed := Seed{Host: u.Host, URL: u.String(), AddedAt: time.Now().UTC()}
	if err := c.seeds.create(ctx, seed); err != nil {
		return Seed{}, err
	}

	c.mu.Lock()
	c.scope[seed.Host] = struct{}{}
	c.mu.Unlock()

	if _, err := c.enqueue(ctx, seed.URL, 0, "seed"); err != nil {
		return seed, err
	}
	return seed, nil
}

// RemoveSeed quita un host del alcance. Las URLs de ese host que sigan en la cola se descartan al procesarse.
func (c *Crawler) RemoveSeed(ctx context.Context, host string) error {
	host = strings.ToLower(host)
	if err := c.seeds.delete(ctx, host); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.scope, host)
	c.mu.Unlock()
	return nil
}

// ListSeeds devuelve las semillas guardadas.
func (c *Crawler) ListSeeds(ctx context.Context) ([]Seed, error) {
	return c.seeds.list(ctx)
}

// Run encola las semillas guardadas y procesa la cola hasta que ctx termine.
func (c *Crawler) Run(ctx context.Context) error {
	seeds, err := c.seeds.list(ctx)
	if err != nil {
		return err
	}
	for _, s := range seeds {
		if _, err := c.enqueue(ctx, s.URL, 0, "seed"); err != nil {
			return err
		}
	}
	return c.frontier.Consume(ctx, c.cfg.Workers, c.handle)
}

// enqueue normaliza raw y la encola si está dentro del alcance y de la profundidad máxima.
// Los enlaces inválidos o fuera de alcance se ignoran sin error.
func (c *Crawler) enqueue(ctx context.Context, raw string, depth int, source string) (bool, error) {
	if depth > c.cfg.MaxDepth {
		return false, nil
	}
	u, err := Normalize(raw)
	if err != nil || !c.inScope(u.Host) {
		return false, nil
	}
	return c.frontier.Enqueue(ctx, Task{URL: u.String(), Depth: depth, Source: source})
}

// handle procesa una tarea: comprueba alcance y robots.txt, descarga la página y encola sus enlaces.
// Un error devuelto hace que la tarea se reintente; los descartes normales devuelven nil.
func (c *Crawler) handle(ctx context.Context, t Task) error {
	u, err := Normalize(t.URL)
	if err != nil || !c.inScope(u.Host) {
		return nil
	}
	log := logger.Default.With("url", u.String())

	st := c.state(u.Host)
	robots, err := c.robotsFor(ctx, u.Scheme, u.Host, st)
	if err != nil {
		return err
	}
	if !robots.Allowed(c.cfg.UserAgent, u.RequestURI()) {
		log.Debug("bloqueada por robots.txt")
		return nil
	}
	if !c.reservePage(st) {
		log.Debug("límite de páginas del host alcanzado")
		return nil
	}

	if err := c.limiter.Wait(ctx, u.Host, c.delayFor(robots)); err != nil {
		return err
	}
	resp, err := c.fetcher.Get(ctx, u.String())
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		log.Debug(fmt.Sprintf("estado HTTP %d", resp.StatusCode))
		return nil
	}
	if !isHTML(resp.ContentType) {
		return nil
	}
	if resp.URL.Host != u.Host {
		// Una redirección a otro host se procesará como una URL nueva, con su propia política.
		log.Debug("redirigida a otro host: " + resp.URL.Host)
		return nil
	}

	for _, link := range ExtractLinks(resp.URL, bytes.NewReader(resp.Body)) {
		if _, err := c.enqueue(ctx, link, t.Depth+1, "link"); err != nil {
			return err
		}
	}
	return nil
}

// robotsFor devuelve el robots.txt de host. La primera vez lo descarga y, de paso, encola sus sitemaps.
func (c *Crawler) robotsFor(ctx context.Context, scheme, host string, st *hostState) (*Robots, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.robots != nil {
		return st.robots, nil
	}

	if err := c.limiter.Wait(ctx, host, c.cfg.DelayPerHost); err != nil {
		return nil, err
	}
	resp, err := c.fetcher.Get(ctx, scheme+"://"+host+"/robots.txt")
	if err != nil {
		return nil, err
	}

	var r *Robots
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		r = ParseRobots(string(resp.Body))
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		r = ParseRobots("") // sin robots.txt, todo está permitido
	default:
		r = DisallowAll() // error del servidor: por precaución no se rastrea el host
	}
	st.robots = r

	c.discoverSitemaps(ctx, scheme, host, r)
	return r, nil
}

// discoverSitemaps lee los sitemaps de robots.txt (o /sitemap.xml) y encola sus páginas en profundidad 0.
func (c *Crawler) discoverSitemaps(ctx context.Context, scheme, host string, r *Robots) {
	queue := r.Sitemaps
	if len(queue) == 0 {
		queue = []string{scheme + "://" + host + "/sitemap.xml"}
	}

	seen := make(map[string]bool)
	for len(queue) > 0 && len(seen) < maxSitemapDocs {
		raw := queue[0]
		queue = queue[1:]
		if seen[raw] {
			continue
		}
		seen[raw] = true

		if err := c.limiter.Wait(ctx, host, c.cfg.DelayPerHost); err != nil {
			return
		}
		resp, err := c.fetcher.Get(ctx, raw)
		if err != nil || resp.StatusCode/100 != 2 {
			continue
		}
		pages, children, err := ParseSitemap(bytes.NewReader(resp.Body))
		if err != nil {
			logger.Default.With("sitemap", raw).Warning(fmt.Sprint("sitemap inválido: ", err))
			continue
		}
		queue = append(queue, children...)
		for _, p := range pages {
			if _, err := c.enqueue(ctx, p, 0, "sitemap"); err != nil {
				logger.Default.With("sitemap", raw).Warning(fmt.Sprint("no se pudo encolar: ", err))
				return
			}
		}
	}
}

// reservePage cuenta una página más para el host y dice si todavía cabe en el límite.
func (c *Crawler) reservePage(st *hostState) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cfg.MaxPagesPerHost > 0 && st.pages >= c.cfg.MaxPagesPerHost {
		return false
	}
	st.pages++
	return true
}

// delayFor devuelve la espera entre peticiones: la configurada o el Crawl-delay de robots.txt, la que sea mayor.
func (c *Crawler) delayFor(r *Robots) time.Duration {
	d := c.cfg.DelayPerHost
	if cd := r.CrawlDelay(c.cfg.UserAgent); cd > d {
		d = cd
	}
	return d
}

func (c *Crawler) state(host string) *hostState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.hosts[host]
	if !ok {
		st = &hostState{}
		c.hosts[host] = st
	}
	return st
}

func (c *Crawler) inScope(host string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.scope[host]
	return ok
}

func isHTML(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mt == "text/html" || mt == "application/xhtml+xml")
}
