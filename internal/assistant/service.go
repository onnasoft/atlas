package assistant

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/onnasoft/atlas/internal/document"
	"github.com/onnasoft/atlas/internal/storage"
)

// DocumentLister lists the documents in Atlas's index. The PostgreSQL store implements it.
type DocumentLister interface {
	List(ctx context.Context, f document.ListFilter, limit, offset int) ([]document.Summary, int, error)
}

// ContentReader returns a stored document with its text. The storage client implements it.
type ContentReader interface {
	GetDocument(ctx context.Context, id string) (storage.Document, error)
}

// CandidateStore saves proposed queries. The PostgreSQL store implements it.
type CandidateStore interface {
	Add(ctx context.Context, model string, cands []Candidate) (int, error)
}

// Service runs one generation: sample documents, ask the model, and optionally save the proposals.
type Service struct {
	Model      Model
	ModelName  string // recorded with each candidate
	Documents  DocumentLister
	Content    ContentReader
	Candidates CandidateStore // nil: proposals are returned but not saved (dry run)
	SampleSize int
	Queries    int // queries requested for each language
	// Languages are the languages to generate queries in. Empty: every language the index has.
	Languages []string
}

// Result is what a generation produced.
type Result struct {
	Samples    []Sample
	Candidates []Candidate
	Added      int // candidates that were new; zero when Candidates is nil
}

// listLimit is how many indexed documents are considered before choosing the sample.
const listLimit = 500

// Generate runs once for each language: it samples documents in that language, asks the model for queries in
// it and saves them when a store is set. Queries are never shared between languages. It fails only if every
// language failed.
func (s *Service) Generate(ctx context.Context) (Result, error) {
	langs := s.Languages
	if len(langs) == 0 {
		var err error
		if langs, err = s.indexedLanguages(ctx); err != nil {
			return Result{}, err
		}
	}
	var res Result
	var lastErr error
	for _, lang := range langs {
		samples, err := s.sampleIn(ctx, lang)
		if err != nil {
			lastErr = err
			continue
		}
		cands, err := Propose(ctx, s.Model, samples, s.Queries, lang)
		if err != nil {
			lastErr = fmt.Errorf("%s: %w", lang, err)
			continue
		}
		res.Samples = append(res.Samples, samples...)
		res.Candidates = append(res.Candidates, cands...)
	}
	if len(res.Candidates) == 0 {
		if lastErr == nil {
			lastErr = errors.New("there are no documents to sample: crawl some sites first")
		}
		return res, lastErr
	}
	if s.Candidates != nil {
		added, err := s.Candidates.Add(ctx, s.ModelName, res.Candidates)
		res.Added = added
		if err != nil {
			return res, fmt.Errorf("saving the candidates: %w", err)
		}
	}
	return res, nil
}

// Sample chooses up to SampleSize original documents, taking one per host in turn, so the sample covers
// many sites instead of the most recent site only. The choice is deterministic: hosts are sorted and each
// host keeps the order of the index. Documents whose text can no longer be read are skipped.
func (s *Service) Sample(ctx context.Context) ([]Sample, error) {
	return s.sampleIn(ctx, "")
}

// indexedLanguages returns the languages of the indexed documents, sorted.
func (s *Service) indexedLanguages(ctx context.Context) ([]string, error) {
	docs, _, err := s.Documents.List(ctx, document.ListFilter{}, listLimit, 0)
	if err != nil {
		return nil, fmt.Errorf("listing documents: %w", err)
	}
	seen := map[string]bool{}
	var out []string
	for _, d := range docs {
		lang := document.NormalizeLanguage(d.Language)
		if lang != "" && !seen[lang] {
			seen[lang] = true
			out = append(out, lang)
		}
	}
	sort.Strings(out)
	return out, nil
}

// sampleIn is Sample restricted to the documents of one language. "" is every language.
func (s *Service) sampleIn(ctx context.Context, language string) ([]Sample, error) {
	docs, _, err := s.Documents.List(ctx, document.ListFilter{Language: language}, listLimit, 0)
	if err != nil {
		return nil, fmt.Errorf("listing documents: %w", err)
	}

	byHost := make(map[string][]document.Summary)
	for _, d := range docs {
		host := hostOf(d.URL)
		if IsPlaceholderHost(host) {
			continue
		}
		byHost[host] = append(byHost[host], d)
	}
	hosts := make([]string, 0, len(byHost))
	for h := range byHost {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)

	var samples []Sample
	for round := 0; len(samples) < s.SampleSize; round++ {
		progressed := false
		for _, h := range hosts {
			if round >= len(byHost[h]) {
				continue
			}
			progressed = true
			d := byHost[h][round]
			stored, err := s.Content.GetDocument(ctx, d.ID)
			if errors.Is(err, storage.ErrNotFound) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("reading %s: %w", d.URL, err)
			}
			samples = append(samples, Sample{
				ID: d.ID, URL: d.URL, Title: d.Title, Language: d.Language, Excerpt: stored.Content,
			})
			if len(samples) == s.SampleSize {
				break
			}
		}
		if !progressed {
			break
		}
	}
	if len(samples) == 0 {
		return nil, errors.New("there are no documents to sample: crawl some sites first")
	}
	return samples, nil
}

// IsPlaceholderHost reports whether a host is one of the names reserved for documentation and testing
// (RFC 2606): example.com, example.org, example.net, *.example, *.test, *.invalid and *.localhost. Their
// pages are filler and make poor evaluation queries.
func IsPlaceholderHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if i := strings.LastIndex(host, ":"); i >= 0 {
		host = host[:i]
	}
	for _, reserved := range []string{"example.com", "example.org", "example.net"} {
		if host == reserved || strings.HasSuffix(host, "."+reserved) {
			return true
		}
	}
	for _, tld := range []string{".example", ".test", ".invalid", ".localhost"} {
		if strings.HasSuffix(host, tld) {
			return true
		}
	}
	return false
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}
