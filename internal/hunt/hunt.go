// Package hunt runs a hunt: concurrent provider fan-out with bounded
// parallelism, per-query timeouts, retry with backoff, and a
// per-provider circuit breaker. Every fare found is stored; provider
// failures are recorded in the run status, never hidden.
package hunt

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/calelamb/flight-deal-hunter/internal/config"
	"github.com/calelamb/flight-deal-hunter/internal/plan"
	"github.com/calelamb/flight-deal-hunter/internal/providers"
	"github.com/calelamb/flight-deal-hunter/internal/store"
)

// Result is the outcome of one hunt.
type Result struct {
	RunID      int64                  `json:"run_id"`
	Queries    int                    `json:"queries"`
	Fares      []store.AnnotatedFare  `json:"fares"`
	Providers  []store.ProviderStatus `json:"providers"`
	StartedAt  string                 `json:"started_at"`
	FinishedAt string                 `json:"finished_at"`
}

// providerRuntime tracks one provider during a run.
type providerRuntime struct {
	provider providers.Provider
	breaker  *providers.CircuitBreaker

	mu        sync.Mutex
	queries   int
	successes int
	failures  int
	fares     int
	lastError string
	skipped   int
}

func (p *providerRuntime) status() store.ProviderStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := string(p.breaker.State())
	if p.skipped > 0 && p.breaker.State() == providers.BreakerOpen {
		st = "open"
	}
	return store.ProviderStatus{
		Name: p.provider.Name(), Queries: p.queries, Successes: p.successes,
		Failures: p.failures, Fares: p.fares, CircuitState: st, LastError: p.lastError,
	}
}

// Runner executes hunts. It holds no global state.
type Runner struct {
	cfg       config.Config
	store     *store.Store
	providers []providers.Provider
	log       *slog.Logger
	now       func() time.Time
}

// New builds a Runner.
func New(cfg config.Config, st *store.Store, provs []providers.Provider, log *slog.Logger) *Runner {
	if log == nil {
		log = slog.Default()
	}
	return &Runner{cfg: cfg, store: st, providers: provs, log: log, now: time.Now}
}

type queryResult struct {
	query plan.Query
	fares []providers.Fare
}

// Run executes one hunt over the planned queries.
func (r *Runner) Run(ctx context.Context) (*Result, error) {
	started := r.now()
	queries := plan.Build(started, r.cfg.Origins, r.cfg.Destinations, r.cfg.WindowDays, r.cfg.MaxQueries)
	runID, err := r.store.StartRun(started, len(queries))
	if err != nil {
		return nil, err
	}
	r.log.Info("hunt started", "run_id", runID, "queries", len(queries),
		"origins", strings.Join(r.cfg.Origins, ","), "window_days", r.cfg.WindowDays)

	runtimes := make([]*providerRuntime, 0, len(r.providers))
	for _, p := range r.providers {
		runtimes = append(runtimes, &providerRuntime{
			provider: p,
			breaker:  providers.NewCircuitBreaker(r.cfg.CircuitFailureThreshold, r.cfg.CircuitCooldown()),
		})
	}

	results := make(chan queryResult, 32)
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(1, r.cfg.Concurrency))

	for _, q := range queries {
		q := q
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			if delay := r.cfg.RequestDelay(); delay > 0 {
				select {
				case <-time.After(delay):
				case <-ctx.Done():
					return
				}
			}
			for _, rt := range runtimes {
				fares := r.fetchWithRetry(ctx, rt, q)
				if len(fares) > 0 {
					select {
					case results <- queryResult{query: q, fares: fares}:
					case <-ctx.Done():
						return
					}
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	// Single-threaded inserts keep movement annotation deterministic:
	// each fare is compared to everything stored before it.
	annotated := []store.AnnotatedFare{}
	for res := range results {
		for _, f := range providers.Dedupe(res.fares) {
			if !usableDayTrip(f) {
				continue
			}
			ann, err := r.store.InsertAnnotated(f, r.now())
			if err != nil {
				r.log.Warn("insert sighting failed", "error", err, "query", res.query.String())
				continue
			}
			annotated = append(annotated, ann)
		}
	}

	statuses := make([]store.ProviderStatus, 0, len(runtimes))
	for _, rt := range runtimes {
		statuses = append(statuses, rt.status())
	}
	finished := r.now()
	if err := r.store.FinishRun(runID, finished, len(annotated), statuses); err != nil {
		return nil, err
	}
	r.log.Info("hunt finished", "run_id", runID, "fares", len(annotated))
	return &Result{
		RunID: runID, Queries: len(queries), Fares: annotated, Providers: statuses,
		StartedAt: started.Format(time.RFC3339), FinishedAt: finished.Format(time.RFC3339),
	}, nil
}

// fetchWithRetry calls one provider for one query, honoring the
// circuit breaker, a per-query timeout, and retry with backoff.
func (r *Runner) fetchWithRetry(ctx context.Context, rt *providerRuntime, q plan.Query) []providers.Fare {
	rt.mu.Lock()
	rt.queries++
	rt.mu.Unlock()

	if !rt.breaker.Allow() {
		rt.mu.Lock()
		rt.skipped++
		rt.lastError = "circuit open: provider skipped during cooldown"
		rt.mu.Unlock()
		r.log.Debug("provider skipped, circuit open", "provider", rt.provider.Name(), "query", q.String())
		return nil
	}

	attempts := r.cfg.Retries + 1
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			backoff := time.Duration(750*(1<<uint(attempt-1))) * time.Millisecond
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return nil
			}
		}
		qctx, cancel := context.WithTimeout(ctx, r.cfg.ProviderTimeout())
		fares, err := rt.provider.Fetch(qctx, q)
		cancel()
		if err == nil {
			rt.breaker.RecordSuccess()
			rt.mu.Lock()
			rt.successes++
			rt.fares += len(fares)
			rt.mu.Unlock()
			return fares
		}
		lastErr = err
		r.log.Debug("provider query failed", "provider", rt.provider.Name(),
			"query", q.String(), "attempt", attempt+1, "error", err)
	}

	rt.breaker.RecordFailure()
	rt.mu.Lock()
	rt.failures++
	rt.lastError = lastErr.Error()
	rt.mu.Unlock()
	r.log.Warn("provider query failed after retries", "provider", rt.provider.Name(),
		"query", q.String(), "error", lastErr,
		"circuit", string(rt.breaker.State()))
	return nil
}

// MinUsableHours is the minimum usable time at the destination for
// a day trip to count as a useful day trip.
const MinUsableHours = 5 * time.Hour

// usableDayTrip applies the day-trip usable-hours rule. The sidecar
// returns depart_time as the outbound departure and return_time as
// the last leg's arrival as returned by the source, so a true
// "time at destination" (return departure minus outbound arrival)
// is not available from a round-trip search result alone. When both
// times parse as full datetimes we reject only nonsensical rows
// (arrival not after departure); otherwise the fare is accepted and
// its times are kept exactly as returned, per the product spec.
func usableDayTrip(f providers.Fare) bool {
	if f.TripType != plan.TripDay {
		return true
	}
	dep, okDep := ParseDisplayTime(f.DepartTime)
	ret, okRet := ParseDisplayTime(f.ReturnTime)
	if !okDep || !okRet {
		return true
	}
	return ret.After(dep)
}

// ParseDisplayTime parses the time strings providers return:
// "2026-01-10 08:05", "8:05 AM", "15:04", or RFC3339.
func ParseDisplayTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		"2006-01-02 15:04", "2006-01-02 15:04:05",
		"3:04 PM", "03:04 PM", "15:04", time.RFC3339,
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}
