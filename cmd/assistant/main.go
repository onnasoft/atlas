// Command assistant proposes evaluation queries from the indexed documents, using the model configured in
// the assistant section of atlas.yaml. The proposals are saved as candidates for a person to approve.
//
//	go run ./cmd/assistant -dry-run -sample 5 -queries 5   # look at the proposals without saving them
//	go run ./cmd/assistant                                 # generate and save the configured number
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/onnasoft/atlas/internal/assistant"
	"github.com/onnasoft/atlas/internal/config"
	"github.com/onnasoft/atlas/internal/storage"
	"github.com/onnasoft/atlas/internal/store"
)

func main() {
	dryRun := flag.Bool("dry-run", false, "print the proposals without saving them")
	sample := flag.Int("sample", 0, "documents shown to the model (default: assistant.sample_size)")
	queries := flag.Int("queries", 0, "queries requested (default: assistant.queries)")
	flag.Parse()

	if err := run(*dryRun, *sample, *queries); err != nil {
		fmt.Fprintln(os.Stderr, "assistant:", err)
		os.Exit(1)
	}
}

func run(dryRun bool, sample, queries int) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	a := cfg.Assistant
	if !a.Enabled {
		return fmt.Errorf("the assistant is not configured: set assistant.url, api_key and model in atlas.yaml")
	}
	if cfg.DatabaseURL == "" {
		return fmt.Errorf("the assistant needs database.url: the documents are listed from PostgreSQL")
	}
	if cfg.StorageURL == "" {
		return fmt.Errorf("the assistant needs storage.url: the document text is read from atlas-storage")
	}
	if sample > 0 {
		a.SampleSize = sample
	}
	if queries > 0 {
		a.Queries = queries
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	pool, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("opening the database: %w", err)
	}
	defer pool.Close()

	svc := &assistant.Service{
		Model:      assistant.NewOpenAI(a.URL, a.APIKey, a.Model),
		ModelName:  a.Model,
		Documents:  store.NewDocuments(pool),
		Content:    storage.New(cfg.StorageURL, cfg.StorageToken),
		SampleSize: a.SampleSize,
		Queries:    a.Queries,
	}
	if !dryRun {
		svc.Candidates = store.NewCandidateQueries(pool)
	}

	res, err := svc.Generate(ctx)
	if err != nil {
		return err
	}

	fmt.Printf("Documents shown to the model (%d):\n", len(res.Samples))
	for _, s := range res.Samples {
		fmt.Printf("  - [%s] %s  %s\n", s.Language, s.URL, s.Title)
	}
	fmt.Printf("\nProposed queries (%d):\n", len(res.Candidates))
	for _, c := range res.Candidates {
		fmt.Printf("  - [%s] %q\n    why: %s\n    documents: %v\n", c.Language, c.Query, c.Rationale, c.DocumentIDs)
	}
	if dryRun {
		fmt.Println("\nDry run: nothing was saved.")
	} else {
		fmt.Printf("\nSaved %d new candidate(s); the rest already existed.\n", res.Added)
	}
	return nil
}
