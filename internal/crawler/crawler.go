package crawler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/onnasoft/atlas/internal/browser"
	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/logger"
)

const (
	// maxSitemapDocs limita cuántos sitemaps se leen por host, contando los hijos de un índice.
	maxSitemapDocs = 20
	// dispatchInterval es cada cuánto el planificador busca URLs vencidas.
	dispatchInterval = time.Second
)

// Config controla el rastreo.
type Config struct {
	UserAgent       string        // se envía en cada petición y se usa para robots.txt
	MaxDepth        int           // saltos máximos desde una semilla
	MaxPagesPerHost int           // páginas máximas que se descargan por host en esta ejecución
	DelayPerHost    time.Duration // espera mínima entre peticiones a un mismo host
	Workers         int           // tareas procesadas en paralelo
	RevisitInterval time.Duration // cada cuánto se vuelve a visitar una página ya procesada
	MaxAttempts     int           // intentos antes de marcar una URL como dead
	Lease           time.Duration // tiempo que un worker tiene para terminar un intento
	DispatchBatch   int           // URLs despachadas por ciclo del planificador
	SkipQueryURLs   bool          // no descubre ni descarga URLs con query string (?a=b)
}

// excludedByQuery indica si la política descarta una URL por llevar parámetros de consulta.
func (c *Crawler) excludedByQuery(u *url.URL) bool {
	return c.cfg.SkipQueryURLs && u.RawQuery != ""
}

// Crawler coordina el estado persistente, la cola, las descargas y la política de cada host.
type Crawler struct {
	cfg         Config
	state       CrawlState
	frontier    *Frontier
	fetcher     *Fetcher
	limiter     *HostLimiter
	seeds       *seedStore
	index       document.Index   // nil: no se procesa contenido
	sink        document.Sink    // nil: los documentos se procesan pero no se guardan
	browser     browser.Renderer // nil: no se renderiza con JavaScript
	hostRenders HostRenders      // decisión por host; solo se usa con browser
	probes      int              // muestras antes de decidir el modo de un host
	reviseAfter time.Duration    // tras esto, la decisión de un host se vuelve a observar
	settings    Settings         // ajustes cambiables desde el panel; nil: se usa cfg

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

// New conecta el rastreador: la cola y el almacén de semillas viven en NATS; el estado de las URLs
// lo guarda state. Carga el alcance con las semillas que ya existen de ejecuciones anteriores.
func New(ctx context.Context, nc *nats.Conn, state CrawlState, cfg Config, opts ...Option) (*Crawler, error) {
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
		state:    state,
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
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// Option configura opciones opcionales del rastreador.
type Option func(*Crawler)

// WithDocuments activa el procesamiento de contenido: cada página HTML o Markdown se convierte en un
// documento, se consulta el índice para detectar duplicados y cambios, y los documentos nuevos o
// cambiados se entregan a sink. sink puede ser nil.
func WithDocuments(index document.Index, sink document.Sink) Option {
	return func(c *Crawler) {
		c.index = index
		c.sink = sink
	}
}

// AddSeed añade un host al alcance y registra su URL como pendiente. La semilla se guarda antes de
// registrarla: si el registro falla, la semilla queda guardada y se registrará al reiniciar.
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

	if err := c.state.Discover(ctx, seed.URL, seed.Host, 0, "seed", time.Now()); err != nil {
		return seed, err
	}
	return seed, nil
}

// RemoveSeed quita un host del alcance. Sus URLs pendientes pasan a skipped.
func (c *Crawler) RemoveSeed(ctx context.Context, host string) error {
	host = strings.ToLower(host)
	if err := c.seeds.delete(ctx, host); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.scope, host)
	c.mu.Unlock()
	return c.state.SkipHost(ctx, host)
}

// Progress devuelve el estado de cada semilla, en el orden de ListSeeds. Un host sin actividad aparece
// con todos sus contadores en cero.
func (c *Crawler) Progress(ctx context.Context) ([]HostSummary, error) {
	seeds, err := c.seeds.list(ctx)
	if err != nil {
		return nil, err
	}
	all, err := c.state.Summary(ctx)
	if err != nil {
		return nil, err
	}
	byHost := make(map[string]HostSummary, len(all))
	for _, h := range all {
		byHost[h.Host] = h
	}
	out := make([]HostSummary, 0, len(seeds))
	for _, seed := range seeds {
		h, ok := byHost[seed.Host]
		if !ok {
			h = HostSummary{Host: seed.Host, States: map[string]int{}}
		}
		out = append(out, h)
	}
	return out, nil
}

// ListSeeds devuelve las semillas guardadas.
func (c *Crawler) ListSeeds(ctx context.Context) ([]Seed, error) {
	return c.seeds.list(ctx)
}

// Run registra las semillas, despacha las URLs vencidas y procesa la cola hasta que ctx termine.
func (c *Crawler) Run(ctx context.Context) error {
	seeds, err := c.seeds.list(ctx)
	if err != nil {
		return err
	}
	for _, s := range seeds {
		if err := c.state.Discover(ctx, s.URL, s.Host, 0, "seed", time.Now()); err != nil {
			return err
		}
	}

	go c.dispatchLoop(ctx)
	return c.frontier.Consume(ctx, c.cfg.Workers, c.handle)
}

// dispatchLoop es el planificador: recupera intentos abandonados y despacha las URLs vencidas.
func (c *Crawler) dispatchLoop(ctx context.Context) {
	ticker := time.NewTicker(dispatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.dispatchOnce(ctx)
		}
	}
}

func (c *Crawler) dispatchOnce(ctx context.Context) {
	now := time.Now()
	if n, err := c.state.RecoverExpired(ctx, now); err != nil {
		logger.Default.Error("recuperando intentos abandonados: ", err)
	} else if n > 0 {
		logger.Default.Warning(fmt.Sprintf("%d intento(s) abandonado(s) devueltos a la cola", n))
	}

	claimed, err := c.state.ClaimDue(ctx, now, c.cfg.Lease, c.cfg.DispatchBatch)
	if err != nil {
		logger.Default.Error("despachando URLs: ", err)
		return
	}
	for _, r := range claimed {
		t := Task{URL: r.URL, Depth: r.Depth, Source: r.Source, Attempt: r.Attempts, Dispatch: r.DispatchID}
		// Si la publicación falla, la URL queda in_flight hasta que venza el lease y se recupera sola.
		if err := c.frontier.Publish(ctx, t); err != nil && ctx.Err() == nil {
			logger.Default.With("url", r.URL).Warning(fmt.Sprint("no se pudo publicar: ", err))
		}
	}
}

// handle procesa un intento despachado. Los errores de descarga son resultados del intento (se
// reintentan con backoff desde el estado); un error devuelto aquí solo indica fallo de infraestructura.
func (c *Crawler) handle(ctx context.Context, t Task) error {
	rec, err := c.state.Get(ctx, t.URL)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if rec.State != StateInFlight || rec.DispatchID != t.Dispatch {
		return nil // despacho obsoleto: ya fue reemplazado o completado
	}

	out, err := c.process(ctx, rec)
	if err != nil {
		return err // solo ocurre si ctx termina; el lease recuperará la URL
	}
	if out.State == StateFailed && rec.Attempts >= c.cfg.MaxAttempts {
		out.State = StateDead
		out.NextRunAt = time.Time{}
	}
	if out.State == StateFailed {
		out.NextRunAt = time.Now().Add(Backoff(rec.Attempts))
	}

	err = c.state.Complete(ctx, rec.URL, rec.DispatchID, out)
	if errors.Is(err, ErrStaleAttempt) {
		return nil
	}
	return err
}

// process descarga la página de un intento y devuelve su resultado.
func (c *Crawler) process(ctx context.Context, rec Record) (Outcome, error) {
	now := time.Now()
	skip := func(reason string) (Outcome, error) {
		return Outcome{State: StateSkipped, Reason: reason}, nil
	}
	fail := func(status int, reason string) (Outcome, error) {
		return Outcome{State: StateFailed, HTTPStatus: status, Reason: reason, FetchedAt: now}, nil
	}

	u, err := Normalize(rec.URL)
	if err != nil {
		return skip("URL no válida")
	}
	if !c.inScope(u.Host) {
		return skip("fuera del alcance del rastreo")
	}
	if c.excludedByQuery(u) {
		return skip("URL con parámetros de consulta excluida por configuración")
	}

	st := c.hostStateFor(u.Host)
	robots, err := c.robotsFor(ctx, u.Scheme, u.Host, st)
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, ctx.Err()
		}
		return fail(0, "robots.txt: "+err.Error())
	}
	if !robots.Allowed(c.cfg.UserAgent, u.RequestURI()) {
		return skip("bloqueada por robots.txt")
	}
	if !c.reservePage(st) {
		return skip("límite de páginas del host en esta ejecución")
	}

	if err := c.limiter.Wait(ctx, u.Host, c.delayFor(robots)); err != nil {
		return Outcome{}, err
	}
	resp, err := c.fetcher.GetConditional(ctx, u.String(), rec.ETag, rec.LastModified)
	if err != nil {
		if ctx.Err() != nil {
			return Outcome{}, ctx.Err()
		}
		return fail(0, err.Error())
	}

	revisit := now.Add(c.revisitFor(ctx, u.Host))
	switch {
	case resp.StatusCode == 304:
		// Sin cambios desde la última visita. Solo en hosts que dependen de JavaScript se vuelve a renderizar.
		out := Outcome{State: StateDone, NextRunAt: revisit, HTTPStatus: 304, FetchedAt: now,
			ETag: rec.ETag, LastModified: rec.LastModified}
		rdoc, rlinks, ok, err := c.renderUnchanged(ctx, u, now)
		if err != nil {
			return Outcome{}, err
		}
		if !ok {
			return out, nil
		}
		return c.finish(ctx, u.String(), rec.Depth, out, rdoc, rlinks, true)
	case resp.StatusCode == 404 || resp.StatusCode == 410:
		// La página ya no existe: se borra lo que se guardó de ella.
		if c.index != nil {
			reason, err := c.forgetDocument(ctx, u.String())
			if err != nil {
				return Outcome{}, err
			}
			if reason != "" {
				return fail(0, reason)
			}
		}
		return skip(fmt.Sprintf("HTTP %d", resp.StatusCode))
	case resp.StatusCode == 429 || resp.StatusCode >= 500:
		return fail(resp.StatusCode, fmt.Sprintf("HTTP %d", resp.StatusCode))
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return skip(fmt.Sprintf("HTTP %d", resp.StatusCode))
	}

	out := Outcome{State: StateDone, NextRunAt: revisit, HTTPStatus: resp.StatusCode, FetchedAt: now,
		ETag: resp.ETag, LastModified: resp.LastModified}
	if resp.URL.Host != u.Host {
		// Una redirección a otro host se procesará como una URL nueva, con su propia política.
		return skip("redirigida a otro host: " + resp.URL.Host)
	}

	doc, links, hasDoc := extract(resp, now)
	doc, links, hasDoc, err = c.pageContent(ctx, u, resp, now, doc, links, hasDoc)
	if err != nil {
		return Outcome{}, err
	}
	return c.finish(ctx, u.String(), rec.Depth, out, doc, links, hasDoc)
}

// finish guarda el documento de una página ya descargada y registra sus enlaces. Si el almacenamiento
// no responde, devuelve un fallo recuperable: nada se confirma y el reintento lo vuelve a enviar.
func (c *Crawler) finish(ctx context.Context, pageURL string, depth int, out Outcome, doc document.Document,
	links []string, hasDoc bool) (Outcome, error) {
	if hasDoc && c.index != nil {
		reason, err := c.saveDocument(ctx, doc, pageURL)
		if err != nil {
			return Outcome{}, err // fallo de la base: la tarea se reintenta sin perder nada
		}
		if reason != "" {
			return Outcome{State: StateFailed, Reason: reason, FetchedAt: out.FetchedAt}, nil
		}
	}
	for _, link := range links {
		if err := c.discover(ctx, link, depth+1, "link"); err != nil {
			return Outcome{}, err
		}
	}
	return out, nil
}

// saveDocument consulta el índice, envía el documento si es nuevo o cambió y confirma la versión.
// El orden importa: si el envío falla, nada se confirma y el reintento vuelve a enviarlo.
// Devuelve un motivo de fallo recuperable (almacenamiento caído) o un error de infraestructura.
func (c *Crawler) saveDocument(ctx context.Context, doc document.Document, pageURL string) (string, error) {
	canonical := pageURL
	if cu, err := Normalize(doc.CanonicalURL); err == nil {
		canonical = cu.String()
	}
	doc.URL = pageURL
	doc.CanonicalURL = canonical
	doc.ID = document.IDFor(canonical)
	doc.Chunks = document.Chunks(doc, document.DefaultChunkBytes)

	rec, err := c.index.Lookup(ctx, doc)
	if err != nil {
		return "", err
	}
	doc.Version = rec.Version
	doc.DuplicateOf = rec.DuplicateOf
	// Un duplicado nuevo no se envía: el almacenamiento solo guarda el original. Pero si la URL ya
	// tenía una versión enviada (versión > 1) hay que actualizarla, o quedaría el contenido viejo.
	if rec.Changed && (rec.DuplicateOf == "" || rec.Version > 1) && c.sink != nil {
		if err := c.sink.Put(ctx, doc); err != nil {
			return "almacenamiento: " + err.Error(), nil
		}
	}
	if err := c.index.Commit(ctx, doc, rec); err != nil {
		return "", err
	}
	return "", nil
}

// forgetDocument borra de almacenamiento y del índice los documentos de una URL que ya no existe.
// El orden importa: primero se borra en el almacenamiento y después en el índice. Si algo falla a
// mitad, el índice sigue apuntando al documento y el reintento vuelve a intentar el borrado.
// Devuelve un motivo de fallo recuperable (almacenamiento caído) o un error de infraestructura.
func (c *Crawler) forgetDocument(ctx context.Context, pageURL string) (string, error) {
	ids, err := c.index.Find(ctx, pageURL)
	if err != nil {
		return "", err
	}
	for _, id := range ids {
		if c.sink != nil {
			if err := c.sink.Delete(ctx, id); err != nil {
				return "almacenamiento: " + err.Error(), nil
			}
		}
		if err := c.index.Remove(ctx, id); err != nil {
			return "", err
		}
	}
	return "", nil
}

// extract devuelve los enlaces de una respuesta HTML o Markdown y, si el contenido se pudo convertir,
// el documento. Otros tipos de contenido no devuelven nada.
func extract(resp *Response, now time.Time) (doc document.Document, links []string, hasDoc bool) {
	switch {
	case isMarkdown(resp.ContentType):
		return document.FromMarkdown(resp.URL, resp.Body, now), document.MarkdownLinks(resp.URL, resp.Body), true
	case isHTML(resp.ContentType):
		links = ExtractLinks(resp.URL, bytes.NewReader(resp.Body))
		doc, err := document.FromHTML(resp.URL, bytes.NewReader(resp.Body), now)
		return doc, links, err == nil
	}
	return document.Document{}, nil, false
}

// discover registra raw como pendiente si está dentro del alcance y de la profundidad máxima.
// Los enlaces inválidos o fuera de alcance se ignoran sin error.
func (c *Crawler) discover(ctx context.Context, raw string, depth int, source string) error {
	if depth > c.cfg.MaxDepth {
		return nil
	}
	u, err := Normalize(raw)
	if err != nil || !c.inScope(u.Host) || c.excludedByQuery(u) {
		return nil
	}
	return c.state.Discover(ctx, u.String(), u.Host, depth, source, time.Now())
}

// robotsFor devuelve el robots.txt de host. La primera vez lo descarga y, de paso, registra sus sitemaps.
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

// discoverSitemaps lee los sitemaps de robots.txt (o /sitemap.xml) y registra sus páginas en profundidad 0.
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
			if err := c.discover(ctx, p, 0, "sitemap"); err != nil {
				logger.Default.With("sitemap", raw).Warning(fmt.Sprint("no se pudo registrar: ", err))
				return
			}
		}
	}
}

// reservePage cuenta una página más para el host y dice si todavía cabe en el límite de la ejecución.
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

func (c *Crawler) hostStateFor(host string) *hostState {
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

func isMarkdown(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	return err == nil && (mt == "text/markdown" || mt == "text/x-markdown")
}
