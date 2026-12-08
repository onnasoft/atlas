package crawler

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Robots es la política de un host según su robots.txt (RFC 9309).
type Robots struct {
	groups   []robotsGroup
	Sitemaps []string
}

type robotsGroup struct {
	agents []string
	rules  []robotsRule
	delay  time.Duration
}

type robotsRule struct {
	allow   bool
	pattern string
	re      *regexp.Regexp
}

// ParseRobots interpreta el contenido de un robots.txt. Un contenido vacío permite todo.
func ParseRobots(body string) *Robots {
	r := &Robots{}
	cur := -1
	lastWasRule := false

	for _, line := range strings.Split(body, "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)

		switch key {
		case "user-agent":
			// Varias líneas User-agent seguidas forman un solo grupo; una regla lo cierra.
			if cur < 0 || lastWasRule {
				r.groups = append(r.groups, robotsGroup{})
				cur = len(r.groups) - 1
			}
			r.groups[cur].agents = append(r.groups[cur].agents, strings.ToLower(value))
			lastWasRule = false

		case "allow", "disallow":
			lastWasRule = true
			// Un Disallow vacío significa "permitir todo", así que no añade regla.
			if cur < 0 || value == "" {
				continue
			}
			r.groups[cur].rules = append(r.groups[cur].rules, robotsRule{
				allow:   key == "allow",
				pattern: value,
				re:      compilePattern(value),
			})

		case "crawl-delay":
			lastWasRule = true
			if secs, err := strconv.ParseFloat(value, 64); cur >= 0 && err == nil && secs >= 0 {
				r.groups[cur].delay = time.Duration(secs * float64(time.Second))
			}

		case "sitemap":
			if value != "" {
				r.Sitemaps = append(r.Sitemaps, value)
			}
		}
	}
	return r
}

// DisallowAll es la política de un host cuyo robots.txt no se puede leer de forma fiable (5xx).
func DisallowAll() *Robots {
	return ParseRobots("User-agent: *\nDisallow: /")
}

// Allowed indica si userAgent puede pedir target (ruta más consulta). Gana la regla más larga;
// ante empate, Allow.
func (r *Robots) Allowed(userAgent, target string) bool {
	g := r.group(userAgent)
	if g == nil {
		return true
	}
	best := -1
	allowed := true
	for _, rule := range g.rules {
		if !rule.re.MatchString(target) {
			continue
		}
		if n := len(rule.pattern); n > best || (n == best && rule.allow) {
			best = n
			allowed = rule.allow
		}
	}
	return allowed
}

// CrawlDelay devuelve el Crawl-delay que el robots.txt pide para userAgent.
func (r *Robots) CrawlDelay(userAgent string) time.Duration {
	if g := r.group(userAgent); g != nil {
		return g.delay
	}
	return 0
}

// group busca el grupo cuyo agente coincide con el product token de userAgent; si no hay,
// el grupo "*".
func (r *Robots) group(userAgent string) *robotsGroup {
	token := strings.ToLower(strings.TrimSpace(strings.SplitN(userAgent, "/", 2)[0]))
	var star *robotsGroup
	for i := range r.groups {
		g := &r.groups[i]
		for _, a := range g.agents {
			if a == token {
				return g
			}
			if a == "*" && star == nil {
				star = g
			}
		}
	}
	return star
}

// compilePattern convierte un patrón de robots.txt (con * y $) en una expresión regular anclada al inicio.
func compilePattern(p string) *regexp.Regexp {
	anchorEnd := strings.HasSuffix(p, "$")
	p = strings.TrimSuffix(p, "$")
	parts := strings.Split(p, "*")
	for i, s := range parts {
		parts[i] = regexp.QuoteMeta(s)
	}
	expr := "^" + strings.Join(parts, ".*")
	if anchorEnd {
		expr += "$"
	}
	return regexp.MustCompile(expr)
}

// Disallows cuenta las reglas Disallow que aplican a userAgent.
func (r *Robots) Disallows(userAgent string) int {
	g := r.group(userAgent)
	if g == nil {
		return 0
	}
	n := 0
	for _, rule := range g.rules {
		if !rule.allow {
			n++
		}
	}
	return n
}

// Veredictos de RobotsReport.Verdict.
const (
	VerdictAllowed  = "allowed"    // robots.txt sin restricciones para Atlas
	VerdictRestrict = "restricted" // robots.txt con rutas prohibidas para Atlas
	VerdictNoRobots = "no-robots"  // sin robots.txt (4xx): todo está permitido
	VerdictBlocked  = "blocked"    // error del servidor (5xx): el rastreador no rastrea el host
)

// RobotsReport resume el robots.txt de un host para decidir si conviene indexarlo.
type RobotsReport struct {
	URL         string        // robots.txt consultado
	Status      int           // código HTTP de la respuesta
	Verdict     string        // uno de los Verdict*
	RootAllowed bool          // si el userAgent puede pedir la raíz del sitio
	Disallows   int           // reglas Disallow que aplican al userAgent
	CrawlDelay  time.Duration // Crawl-delay que pide el sitio
	Sitemaps    []string      // sitemaps declarados en robots.txt
}

// InspectRobots descarga y resume el robots.txt de host con la misma política que usa el rastreador.
func InspectRobots(ctx context.Context, f *Fetcher, scheme, host, userAgent string) (RobotsReport, error) {
	robotsURL := scheme + "://" + host + "/robots.txt"
	resp, err := f.Get(ctx, robotsURL)
	if err != nil {
		return RobotsReport{URL: robotsURL}, err
	}

	rep := RobotsReport{URL: robotsURL, Status: resp.StatusCode}
	var r *Robots
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		r = ParseRobots(string(resp.Body))
		rep.Disallows = r.Disallows(userAgent)
		rep.Verdict = VerdictAllowed
		if rep.Disallows > 0 {
			rep.Verdict = VerdictRestrict
		}
	case resp.StatusCode >= 400 && resp.StatusCode < 500:
		r = ParseRobots("")
		rep.Verdict = VerdictNoRobots
	default:
		r = DisallowAll()
		rep.Verdict = VerdictBlocked
	}
	rep.RootAllowed = r.Allowed(userAgent, "/")
	rep.CrawlDelay = r.CrawlDelay(userAgent)
	rep.Sitemaps = r.Sitemaps
	return rep, nil
}
