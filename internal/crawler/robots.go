package crawler

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Robots is the policy of a host according to its robots.txt (RFC 9309).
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

// ParseRobots parses the content of a robots.txt. Empty content allows everything.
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
			// Several consecutive User-agent lines form a single group; a rule closes it.
			if cur < 0 || lastWasRule {
				r.groups = append(r.groups, robotsGroup{})
				cur = len(r.groups) - 1
			}
			r.groups[cur].agents = append(r.groups[cur].agents, strings.ToLower(value))
			lastWasRule = false

		case "allow", "disallow":
			lastWasRule = true
			// An empty Disallow means "allow everything", so it adds no rule.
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

// DisallowAll is the policy of a host whose robots.txt cannot be read reliably (5xx).
func DisallowAll() *Robots {
	return ParseRobots("User-agent: *\nDisallow: /")
}

// Allowed reports whether userAgent may request target (path plus query). The longest rule wins;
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

// CrawlDelay returns the Crawl-delay that robots.txt asks for userAgent.
func (r *Robots) CrawlDelay(userAgent string) time.Duration {
	if g := r.group(userAgent); g != nil {
		return g.delay
	}
	return 0
}

// group finds the group whose agent matches the product token of userAgent; if there is none,
// the "*" group.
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

// compilePattern turns a robots.txt pattern (with * and $) into a regular expression anchored at the start.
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

// Disallows counts the Disallow rules that apply to userAgent.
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
	VerdictAllowed  = "allowed"    // robots.txt with no restrictions for Atlas
	VerdictRestrict = "restricted" // robots.txt with paths forbidden to Atlas
	VerdictNoRobots = "no-robots"  // no robots.txt (4xx): everything is allowed
	VerdictBlocked  = "blocked"    // server error (5xx): the crawler does not crawl the host
)

// RobotsReport summarizes a host's robots.txt to decide whether it is worth indexing.
type RobotsReport struct {
	URL         string        // robots.txt consultado
	Status      int           // HTTP status code of the response
	Verdict     string        // one of the Verdict* values
	RootAllowed bool          // whether the userAgent may request the site root
	Disallows   int           // Disallow rules that apply to the userAgent
	CrawlDelay  time.Duration // Crawl-delay the site asks for
	Sitemaps    []string      // sitemaps declarados en robots.txt
}

// InspectRobots downloads and summarizes the robots.txt of host with the same policy the crawler uses.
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
