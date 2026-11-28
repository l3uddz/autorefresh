// Package refresher runs the check of each Plex server: it reads the
// libraries into the cache, finds the due items, and sends each one a
// refresh or a fix match.
package refresher

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"

	"github.com/l3uddz/autorefresh/internal/plex"
	"github.com/l3uddz/autorefresh/internal/store"
)

// Plex is the part of plex.Client that the refresher uses.
type Plex interface {
	Libraries(ctx context.Context) ([]plex.Library, error)
	List(ctx context.Context, section string, itemType int, filters ...plex.Filter) ([]plex.Item, error)
	ItemPaths(ctx context.Context, ratingKey string) (plex.Paths, error)
	ItemWithPaths(ctx context.Context, ratingKey string) (plex.Item, plex.Paths, error)
	EpisodeNumbers(ctx context.Context, ratingKey string) (map[int][]int, error)
	Refresh(ctx context.Context, ratingKey string) (plex.Outcome, error)
	Item(ctx context.Context, ratingKey string) (plex.Item, error)
	SearchMatches(ctx context.Context, ratingKey, title, agent, language string, year int) ([]plex.Candidate, error)
	Match(ctx context.Context, ratingKey string, cand plex.Candidate) (plex.Outcome, error)
	ProviderSeries(ctx context.Context, guid string) (plex.Series, error)
	FindByGUID(ctx context.Context, section string, itemType int, guid string) ([]plex.Item, error)
}

// Store is the part of store.Store that the refresher uses.
type Store interface {
	FinishJob(int64, store.RunStart, store.RunResult, []store.RunItem) (bool, error)
	SetStopped(context.Context, string, string, time.Time, bool) (bool, error)
	ApplyCheck(string, store.Item, time.Time, int64, store.Observation, store.Confirmation) (bool, error)
	ApplyCheckGone(server, key string, at time.Time, source store.Source, runID int64, obs store.Observation, merged string) (store.Item, bool, error)
	Observe(server string, chain []int64, at time.Time) (store.Observation, error)
	AddHold(ctx context.Context, server, key string) error
	LibraryInfo(string, string) (store.LibraryInfo, bool, error)
	RecordManual(store.ManualRecord) (store.Item, bool, error)
	KnownItem(server, ratingKey string) (store.Item, bool, bool, error)
	KnownItems(ctx context.Context, server string, keys []string) (map[string]store.KnownResult, error)
	ReadStart(server, section string) (store.ReadState, error)
	Held(server, key string, now time.Time) (bool, error)
	PruneAttempts(now time.Time) (int, error)
	ApplyRead(r store.Read) (store.ReadResult, error)
	Unseen(server, section string, seen []string) ([]store.Item, error)
	Due(q store.DueQuery) (items []store.Item, total int, err error)
	CountIncomplete(server string, sections []string, ignored store.Reasons) (int, error)
	RecordRequest(r store.Request) error
	RecordGone(server, ratingKey string, at time.Time, source store.Source, action store.Action, runID int64, attempt store.AttemptResult, merged string) (store.Item, bool, error)
	RecordMatchDecision(d store.MatchDecision) error
	SaveLibraries(server string, libs []store.LibraryInfo) error
	SetPath(server, ratingKey, path string) error
	TMDBID(server, ratingKey, source, externalID string) (tmdbID string, ok bool, err error)
	SaveTMDBID(server, ratingKey, source, externalID, tmdbID string) error
	SaveConfirmation(ctx context.Context, server, section, key string, c store.Confirmation, at time.Time) error
	Confirmations(ctx context.Context, server, section string) (map[string]store.Confirmation, error)
	Confirmation(ctx context.Context, server, key string) (store.Confirmation, error)
	PruneServers(servers []string) ([]store.Pruned, error)
	PruneSections(server string, sections []string) ([]store.Pruned, error)
	StartRun(r store.RunStart) (int64, error)
	FinishRun(id int64, start store.RunStart, r store.RunResult) (bool, error)
	PruneHistory(before time.Time) (events, runs int, err error)
	BeginAttempt(ctx context.Context, spec store.AttemptSpec) (int64, error)
	DropAttempt(ctx context.Context, id int64) error
	Reclaim(ctx context.Context) (store.ReclaimResult, error)
	Optimize(ctx context.Context) error
}

// Server is one Plex server to check.
type Server struct {
	Name      string
	Plex      Plex
	Libraries []string      // titles; empty means all supported libraries
	Timeout   time.Duration // the request timeout of the server; 0 or less: config.DefaultTimeout
}

// Schedule is the part of cron.Schedule that the refresher uses.
type Schedule interface{ Next(time.Time) time.Time }

// Options holds the rules of a run.
type Options struct {
	MinimumAge, RefreshInterval, Oversample, RefreshDelay time.Duration
	MaxRefreshInterval                                    time.Duration // below RefreshInterval: no backoff
	CacheRefresh                                          Schedule
	MaxRefreshesPerRun                                    int           // the most due items in each run; 0: no limit
	IgnoreReasons                                         store.Reasons // never refreshed for, and not counted
	DryRun                                                bool
	TMDB                                                  TMDB          // nil: no TMDB fallback in fix match
	HistoryRetention                                      time.Duration // events and runs older than this are removed; 0: no retention
	Progress                                              Progress      // nil: no progress
}

// Refresher checks the libraries of each server.
type Refresher struct {
	gateMu  sync.Mutex
	closed  bool
	actions sync.WaitGroup
	locks   itemLocks
	servers []Server
	store   Store
	opts    Options
	now     func() time.Time
	sleep   func(context.Context, time.Duration) error
	warnMu  sync.Mutex      // guards warned, because the servers run in parallel
	warned  map[string]bool // the keys of the warnings that log once per process
}

// New returns a Refresher for the servers.
func New(servers []Server, st Store, opts Options) *Refresher {
	return &Refresher{
		servers: servers,
		store:   st,
		opts:    opts,
		now:     time.Now,
		sleep:   sleep,
		warned:  map[string]bool{},
	}
}

// sleep waits for d or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// serverRun is the state of one server in one run.
type serverRun struct {
	id                   int64
	startInfo            store.RunStart
	source               store.Source
	server               Server
	began                time.Time
	libraries            []plex.Library        // the selected libraries
	read                 []string              // the sections whose read the run applied
	files                map[string][]string   // movie files by rating key, from the reads of this run
	prePaths             map[string]plex.Paths // pre-fetched item paths by rating key, e.g. from manual refresh pre-check
	full                 bool                  // read every library fully
	fullReadItems        int                   // items that full reads listed
	incrementalReadItems int                   // items that incremental reads listed
	fullReads            int                   // libraries read fully
	incrementalReads     int                   // libraries read incrementally
	completed            []completedItem       // rows that became complete, logged after the refresh step
	fixed                int                   // completed rows that had a request that Plex accepted
	fixedAfterMatch      int                   // completed rows that had a match request that Plex accepted
	due                  int
	refreshes            int // refresh requests sent, also failed ones
	matches              int // match requests sent, also failed ones
	skipped              int
	failures             int  // failed requests and match searches, without 404 answers
	selected             int  // due items that this run handles, after the limit
	incomplete           int  // incomplete items that the summary counted; 0 without a summary
	remaining            int  // due items that the limit or a stop kept from this run
	tmdbFailed           bool // a TMDB lookup failed, so the run asks TMDB nothing more
	preview              bool // a fix match preview, which writes nothing to the store
}

// completedItem is a row that a read of the run found complete.
type completedItem struct {
	library string // the library title
	item    store.Item
}

// logCompleted logs the rows that the reads of the run found complete. It
// logs them after the refresh step, so they stay next to the summary.
func logCompleted(run *serverRun) {
	for _, c := range run.completed {
		ev := log.Info().Str("server", run.server.Name).Str("library", c.library).Str("title", c.item.Title).
			Int("refreshes", c.item.Refreshes)
		// Rows from before actions were recorded have none.
		if c.item.LastAction != "" {
			ev.Str("last_action", string(c.item.LastAction))
		}
		if c.item.LastMatch != "" {
			ev.Str("last_match", string(c.item.LastMatch))
		}
		ev.Msg("Item complete")
	}
}

// library returns the selected library of a section.
func (run *serverRun) library(section string) plex.Library {
	for _, lib := range run.libraries {
		if lib.ID == section {
			return lib
		}
	}
	return plex.Library{}
}

// sections returns the section IDs of the selected libraries.
func (run *serverRun) sections() []string {
	sections := make([]string, 0, len(run.libraries))
	for _, lib := range run.libraries {
		sections = append(sections, lib.ID)
	}
	return sections
}

// readSections returns the sections whose read the run applied. Only their
// items get automatic writes in the run.
func (run *serverRun) readSections() []string { return run.read }

// readIn reports whether the run applied the read of section.
func (run *serverRun) readIn(section string) bool { return slices.Contains(run.read, section) }

// pruneBeforeRun removes the cache of the servers that are not configured,
// the write attempts that ended more than a day ago, and the events and
// runs that are older than the history retention. A dry run keeps all.
func (r *Refresher) pruneBeforeRun(now time.Time) error {
	if r.opts.DryRun {
		return nil
	}
	names := make([]string, 0, len(r.servers))
	for _, srv := range r.servers {
		names = append(names, srv.Name)
	}
	pruned, err := r.store.PruneServers(names)
	if err != nil {
		return err
	}
	logPruned(pruned, nil)
	attempts, err := r.store.PruneAttempts(now)
	if err != nil {
		return err
	}
	if attempts > 0 {
		log.Debug().Int("attempts", attempts).Msg("Pruned write attempts")
	}
	if r.opts.HistoryRetention <= 0 {
		return nil
	}
	events, runs, err := r.store.PruneHistory(now.Add(-r.opts.HistoryRetention))
	if err != nil {
		return err
	}
	if events > 0 || runs > 0 {
		log.Debug().Int("events", events).Int("runs", runs).Msg("Pruned history")
	}
	return nil
}

// Run removes the cache of the servers that are not configured and the
// history past its retention, unless it is a dry run. Then it
// checks each server in its own goroutine. It reads the libraries of the
// server, refreshes its due items, and logs its summary. It returns the
// store errors and the errors of the unavailable servers. A store error of
// one server also stops the other servers. An unavailable server stops only
// itself. If ctx ends, Run stops and returns nil.
func (r *Refresher) Run(ctx context.Context) error {
	err := r.scan(ctx)
	r.upkeep(ctx)
	return err
}

// scan is Run without the space upkeep, which Jobs runs after it gives the
// run lock back.
func (r *Refresher) scan(ctx context.Context) error {
	if ctx.Err() != nil {
		return nil
	}
	runs, err := r.begin(r.servers, store.RunSourceSchedule)
	if err != nil {
		return err
	}
	return r.execute(ctx, runs)
}

type startedRun struct {
	srv   Server
	id    int64
	start store.RunStart
	full  bool // read every library fully
}

func (r *Refresher) begin(servers []Server, source store.RunSource) ([]startedRun, error) {
	if err := r.pruneBeforeRun(r.now()); err != nil {
		return nil, err
	}
	runs := make([]startedRun, 0, len(servers))
	for _, srv := range servers {
		start := store.RunStart{Server: srv.Name, Kind: store.RunKindRun, Source: source, StartedAt: r.now()}
		run := startedRun{srv: srv, start: start}
		if !r.opts.DryRun {
			id, err := r.store.StartRun(start)
			if err != nil {
				return nil, errors.Join(fmt.Errorf("server %s: %w", srv.Name, err), r.cancelStarted(runs))
			}
			run.id = id
		}
		runs = append(runs, run)
	}
	return runs, nil
}

func (r *Refresher) cancelStarted(runs []startedRun) error {
	var errs []error
	for _, run := range runs {
		_, err := r.store.FinishRun(run.id, run.start, store.RunResult{FinishedAt: r.now(), Status: store.RunCanceled})
		if err != nil {
			errs = append(errs, fmt.Errorf("server %s: %w", run.srv.Name, err))
		}
	}
	return errors.Join(errs...)
}

func (r *Refresher) execute(ctx context.Context, runs []startedRun) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make([]error, len(runs))
	var wg sync.WaitGroup
	for i, run := range runs {
		wg.Go(func() {
			err := r.runServer(ctx, run)
			errs[i] = err
			if err != nil && !serverOnly(err) {
				cancel()
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// upkeep releases the free database pages, truncates the WAL, and updates
// the planner statistics once after the servers of a run end, so it covers
// every removal of the run. Jobs runs it after the run lock is free again,
// so a Run now during the upkeep is admitted. Its answer can still wait for
// the one database connection while the upkeep holds it. A failure only
// logs, because space upkeep must not stop refreshes. A run
// whose context ended skips it, and a dry run changes nothing in the file.
func (r *Refresher) upkeep(ctx context.Context) {
	if r.opts.DryRun || ctx.Err() != nil {
		return
	}
	res, err := r.store.Reclaim(ctx)
	switch {
	case err != nil:
		log.Warn().Err(err).Msg("Reclaiming database space failed")
	case res.Pages > 0:
		log.Debug().Int64("pages", res.Pages).Int64("bytes", res.Bytes).Bool("checkpoint_busy", res.CheckpointBusy).
			Msg("Reclaimed database space")
	}
	if ctx.Err() != nil {
		return
	}
	if err := r.store.Optimize(ctx); err != nil {
		log.Warn().Err(err).Msg("Updating database statistics failed")
	}
}

// serverOnly reports whether err ends only the run of its own server: an
// unavailable server or a failed library read. Other errors, such as a store
// error, stop the runs of the other servers too, also when they come with
// one of these.
func serverOnly(err error) bool {
	var readErr *libraryReadError
	return !errors.Is(err, ErrStore) && (errors.Is(err, plex.ErrUnavailable) || errors.As(err, &readErr))
}

func (r *Refresher) runServer(ctx context.Context, started startedRun) error {
	run := &serverRun{server: started.srv, began: started.start.StartedAt, id: started.id,
		startInfo: started.start, source: store.SourceAuto, full: started.full, files: map[string][]string{}}
	r.progress().RunStarted(run.id, run.startInfo)
	if err := ctx.Err(); err != nil {
		log.Debug().Str("server", run.server.Name).Msg("Run canceled")
		return r.finishRun(ctx, run, err)
	}
	return r.finishRun(ctx, run, r.checkServer(ctx, run))
}

// stopped reports whether the end of ctx stopped a run that ended with err.
func stopped(ctx context.Context, err error) bool {
	ctxErr := ctx.Err()
	return ctxErr != nil && (err == nil || errors.Is(err, ctxErr))
}

// checkServer reads the libraries of the server, refreshes its due items,
// and logs its summary. It returns the error that ended the run.
func (r *Refresher) checkServer(ctx context.Context, run *serverRun) error {
	err := r.readLibraries(ctx, run)
	readsDone := err == nil
	if readsDone {
		err = r.refreshDue(ctx, run)
	}
	// The reads removed these rows from the cache, so each run logs them,
	// also a run without a summary.
	logCompleted(run)
	// A canceled run logs no summary, also when the server finished without
	// an error. The store calls do not see ctx, so they can still succeed.
	if stopped(ctx, err) {
		log.Debug().Str("server", run.server.Name).Msg("Run canceled")
		return err
	}
	unavailable := errors.Is(err, plex.ErrUnavailable)
	if unavailable {
		// The run can take long, so the error shows at once.
		log.Error().Str("server", run.server.Name).Err(err).Msg("Plex server unavailable")
	}
	// A server that the refresh step stopped also gets its summary.
	if err == nil || unavailable && readsDone {
		if summaryErr := r.logSummary(run); summaryErr != nil {
			err = summaryErr
		}
	}
	return err
}

// recordFinish stores res as the end of the run id and returns the error of
// the run. A failed FinishRun becomes that error only if the run has none;
// otherwise it is logged, so it is not lost.
func (r *Refresher) recordFinish(run *serverRun, res store.RunResult, err error) (error, bool) {
	written, finishErr := r.store.FinishRun(run.id, run.startInfo, res)
	switch {
	case finishErr == nil:
		return err, written
	case err == nil:
		return finishErr, false
	}
	log.Error().Str("server", run.server.Name).Err(finishErr).Msg("Recording run failed")
	return err, false
}

// finishRun records the end of the run id, unless it is a dry run, reports
// it to the progress, and returns the result of runServer. The end of ctx is
// a clean exit, so a canceled run returns only a failed FinishRun. Otherwise
// a failed FinishRun is the error of the run only if the run has no error.
func (r *Refresher) finishRun(ctx context.Context, run *serverRun, err error) error {
	canceled := stopped(ctx, err)
	if canceled {
		err = nil
	}
	res := run.result(r.now(), canceled, err)
	runErr := err // the progress gets the error of res, also if FinishRun fails
	var recorded bool
	if run.id != 0 {
		err, recorded = r.recordFinish(run, res, err)
	}
	r.progress().RunFinished(run.server.Name, res, runErr, recorded)
	if err == nil {
		return nil
	}
	return fmt.Errorf("server %s: %w", run.server.Name, err)
}

// counts returns the request counts of the run so far.
func (run *serverRun) counts() Counts {
	return Counts{Refreshed: run.refreshes, Matched: run.matches, Failed: run.failures, Skipped: run.skipped}
}

// result returns the end of the run at finishedAt: canceled, failed with
// err, or else finished.
func (run *serverRun) result(finishedAt time.Time, canceled bool, err error) store.RunResult {
	res := store.RunResult{
		FinishedAt: finishedAt, Status: store.RunFinished,
		ReadItems: run.fullReadItems + run.incrementalReadItems, Refreshed: run.refreshes,
		Matched: run.matches, Failed: run.failures, Completed: len(run.completed), Fixed: run.fixed,
		Incomplete: run.incomplete, Due: run.due, Selected: run.selected, Skipped: run.skipped,
		FullReads: run.fullReads, IncrementalReads: run.incrementalReads,
	}
	switch {
	case canceled:
		res.Status = store.RunCanceled
	case err != nil:
		res.Status, res.Error = store.RunFailed, err.Error()
	}
	return res
}

// warnOnce reports whether the warning with key was not logged yet in this
// process, and marks it as logged.
func (r *Refresher) warnOnce(key string) bool {
	r.warnMu.Lock()
	defer r.warnMu.Unlock()
	if r.warned[key] {
		return false
	}
	r.warned[key] = true
	return true
}
