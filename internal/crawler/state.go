package crawler

import (
	"context"
	"errors"
	"time"
)

// State is the state of a URL within the crawl.
type State string

const (
	StatePending  State = "pending"   // ready to be dispatched
	StateInFlight State = "in_flight" // dispatched; the current attempt holds a lease
	StateDone     State = "done"      // processed; will be revisited
	StateFailed   State = "failed"    // transient error; retried with backoff
	StateDead     State = "dead"      // attempts exhausted
	StateSkipped  State = "skipped"   // dropped by policy
)

var (
	// ErrNotFound reports that the URL is not registered.
	ErrNotFound = errors.New("URL not registered")
	// ErrStaleAttempt reports that the attempt is no longer current (the lease expired or another dispatch happened).
	ErrStaleAttempt = errors.New("intento obsoleto")
)

// Record is the persistent state of a URL.
type Record struct {
	URL           string
	Host          string
	Depth         int
	Source        string
	State         State
	DispatchID    string    // identifier of the current dispatch; changes on every dispatch
	Attempts      int       // attempts dispatched since the last success
	NextRunAt     time.Time // when it can be dispatched (retry or revisit)
	LastStatus    int       // last HTTP status code; 0 if there was no response
	LastError     string
	ETag          string
	LastModified  string
	LastFetchedAt time.Time // zero if it was never downloaded
}

// Outcome is the result of an attempt, which the worker stores when it finishes.
type Outcome struct {
	State        State
	NextRunAt    time.Time // only for done (revisit) and failed (retry)
	HTTPStatus   int
	Reason       string
	ETag         string
	LastModified string
	FetchedAt    time.Time // zero if the attempt did not get to download the page
}

// HostSummary summarizes the crawl state of a host.
type HostSummary struct {
	Host         string
	States       map[string]int // URLs per state: pending, in_flight, done, failed, dead, skipped
	Documents    int            // stored documents whose URL belongs to the host
	LastActivity time.Time      // last time a URL of the host changed; zero if it has no URLs
}

// CrawlState is the persistence contract for crawl state. Every implementation must satisfy the
// invariants documented here; internal/contract.CrawlState verifies them and must pass.
// The work queue does not live here: NATS JetStream carries it.
//
// Invariants:
//   - Safe for concurrent use.
//   - Discover is idempotent. A new URL becomes pending with its depth and source. A known URL does not
//     change, except a seed (source "seed") on a skipped URL, which becomes pending again.
//   - ClaimDue takes only pending, failed or done URLs with NextRunAt <= now. Each one moves to in_flight
//     with a new DispatchID, lease now+lease and Attempts incremented. Two concurrent calls never claim the
//     same URL.
//   - Complete applies only if the URL is still in_flight with that DispatchID. Otherwise it returns
//     ErrStaleAttempt and changes nothing. A done result sets Attempts to zero.
//   - RecoverExpired returns to pending only the in_flight URLs whose lease has expired.
//   - SkipHost moves pending, failed and done to skipped. It does not touch in_flight or dead.
//   - ForceRevisit affects only done URLs: NextRunAt becomes now and ETag and LastModified are cleared.
//   - Get returns ErrNotFound for a URL that is not registered.
type CrawlState interface {
	// Discover registers a new URL as pending. A known URL does not change; the exception is a seed
	// whose host was dropped, which becomes pending again.
	Discover(ctx context.Context, url, host string, depth int, source string, now time.Time) error

	// ClaimDue moves up to limit due URLs to in_flight, with a lease until now+lease, assigns a new
	// DispatchID to each one and increments its attempt number. It returns the claimed records.
	ClaimDue(ctx context.Context, now time.Time, lease time.Duration, limit int) ([]Record, error)

	// Get returns the record of a URL, or ErrNotFound.
	Get(ctx context.Context, url string) (Record, error)

	// Complete stores the result of the dispatchID dispatch. It applies only if that dispatch is still
	// current (the URL is still in_flight with that DispatchID); otherwise it returns ErrStaleAttempt and
	// changes nothing.
	Complete(ctx context.Context, url, dispatchID string, out Outcome) error

	// RecoverExpired returns to pending the in_flight URLs whose lease expired, and returns how many.
	RecoverExpired(ctx context.Context, now time.Time) (int64, error)

	// Summary returns the summary of each host that has URLs or documents.
	Summary(ctx context.Context) ([]HostSummary, error)

	// SkipHost marks as skipped the URLs of a host that have not been processed yet.
	SkipHost(ctx context.Context, host string) error

	// ForceRevisit schedules the finished URLs for now and clears their ETag, for a full download.
	ForceRevisit(ctx context.Context, now time.Time) (int64, error)
}

// Backoff returns the wait before the next attempt after a transient failure: 30 s, doubling on each
// attempt, capped at 1 h. attempt starts at 1.
func Backoff(attempt int) time.Duration {
	const base = 30 * time.Second
	const max = time.Hour
	if attempt < 1 {
		attempt = 1
	}
	d := base
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= max {
			return max
		}
	}
	return d
}
