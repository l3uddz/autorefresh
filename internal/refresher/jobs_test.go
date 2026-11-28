package refresher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/l3uddz/autorefresh/internal/plex"
	"github.com/l3uddz/autorefresh/internal/store"
)

func TestJobsBulkRefreshesIgnoredItem(t *testing.T) {
	lib := plex.Library{ID: "1", Type: "movie"}
	f := newRefreshFixture(t, Server{Name: "home", Plex: newFakePlex(lib)})
	f.r.opts.IgnoreReasons = store.NoSummary
	f.seed("home", lib, incompleteItem("1"), store.NoSummary, 0)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	id, err := jobs.BulkRefresh("home", []string{"1"})
	if err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	items, err := f.store.RunItems(t.Context(), id)
	if err != nil || len(items) != 1 || items[0].Outcome != store.ItemAccepted {
		t.Fatalf("results = %+v, %v", items, err)
	}
}

// A bulk refresh handles each item as Refresh now does: it applies the
// automatic fix match of an unmatched item and checks it until the check
// completes the item.
func TestJobsBulkAppliesTheAutomaticMatch(t *testing.T) {
	f, fp := refreshNowFixture(t)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)

	id, err := jobs.BulkRefresh(testServer, []string{"101"})
	if err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	items, err := f.store.RunItems(t.Context(), id)
	if err != nil || len(items) != 1 || items[0].Outcome != store.ItemAccepted {
		t.Fatalf("results = %+v, %v", items, err)
	}
	wantCalls(t, sends(fp.calls), "Match 101 plex://movie/m", "Refresh 101")
	if _, found := f.row(testServer, "1", "101"); found {
		t.Error("complete item still in the cache")
	}
	if run := f.onlyRun(); run.Matched != 1 || run.Refreshed != 1 || run.Completed != 1 || run.Fixed != 1 {
		t.Errorf("run = %+v, want 1 match, 1 refresh, 1 completed, and 1 fixed", run)
	}
}

// An unavailable server in the follow-up of an accepted match ends the job
// as failed: the matched item stays accepted, and the next item is not
// reached.
func TestJobsBulkUnavailableFollowUpEndsTheJob(t *testing.T) {
	f, fp := refreshNowFixture(t)
	fp.refreshErrs["101"] = plex.ErrUnavailable
	f.seed(testServer, moviesLib, incompleteItem("102"), store.NoSummary, 0)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)

	id, err := jobs.BulkRefresh(testServer, []string{"101", "102"})
	if err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	items, err := f.store.RunItems(t.Context(), id)
	if err != nil || len(items) != 2 || items[0].Outcome != store.ItemAccepted || items[1].Outcome != store.ItemNotReached {
		t.Fatalf("results = %+v, %v", items, err)
	}
	wantCalls(t, sends(fp.calls), "Match 101 plex://movie/m", "Refresh 101")
	if run := f.onlyRun(); run.Status != store.RunFailed || run.Matched != 1 || run.Refreshed != 1 || run.Failed != 1 {
		t.Errorf("run = %+v, want failed with 1 match, 1 refresh, and 1 failure", run)
	}
}

// failRefreshRecord fails the record of each manual refresh.
type failRefreshRecord struct{ Store }

func (s failRefreshRecord) RecordManual(m store.ManualRecord) (store.Item, bool, error) {
	if m.Action == store.ActionRefresh {
		return store.Item{}, false, errRun
	}
	return s.Store.RecordManual(m)
}

// A follow-up refresh that Plex rejected counts as a failure also when its
// record fails, and the store failure ends the job.
func TestJobsBulkCountsRejectedRefreshWhoseRecordFailed(t *testing.T) {
	f, fp := refreshNowFixture(t)
	fp.refreshErrs["101"] = errors.New("internal server error")
	f.r.store = failRefreshRecord{Store: f.store}
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)

	id, err := jobs.BulkRefresh(testServer, []string{"101"})
	if err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	items, err := f.store.RunItems(t.Context(), id)
	if err != nil || len(items) != 1 || items[0].Outcome != store.ItemAccepted {
		t.Fatalf("results = %+v, %v", items, err)
	}
	if run := f.onlyRun(); run.Status != store.RunFailed || run.Refreshed != 1 || run.Failed != 1 {
		t.Errorf("run = %+v, want failed with 1 refresh and 1 failure", run)
	}
}

// A follow-up refresh that found the item gone is no failure, also when its
// record fails; the store failure ends the job.
func TestJobsBulkGoneRefreshWhoseRecordFailedIsNoFailure(t *testing.T) {
	f, fp := refreshNowFixture(t)
	fp.refreshErrs["101"] = plex.ErrNotFound
	f.r.store = failRefreshRecord{Store: f.store}
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)

	if _, err := jobs.BulkRefresh(testServer, []string{"101"}); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if run := f.onlyRun(); run.Status != store.RunFailed || run.Refreshed != 1 || run.Failed != 0 {
		t.Errorf("run = %+v, want failed with 1 refresh and no failure", run)
	}
}

// An item that Plex no longer has when the fix match search reads it gets
// the plain refresh, which records it gone, and the job goes on with the
// next item.
func TestJobsBulkGoneDuringSearchContinues(t *testing.T) {
	f, fp := refreshNowFixture(t)
	fp.pathErrs["101"] = plex.ErrNotFound
	fp.refreshErrs["101"] = plex.ErrNotFound
	f.seed(testServer, moviesLib, incompleteItem("102"), store.NoSummary, 0)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)

	id, err := jobs.BulkRefresh(testServer, []string{"101", "102"})
	if err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	items, err := f.store.RunItems(t.Context(), id)
	if err != nil || len(items) != 2 || items[0].Outcome != store.ItemGone || items[1].Outcome != store.ItemAccepted {
		t.Fatalf("results = %+v, %v", items, err)
	}
	wantCalls(t, sends(fp.calls), "Refresh 101", "Refresh 102")
	if !slices.Contains(fp.calls, "ItemWithPaths 101") {
		t.Errorf("calls = %v, want the read of the fix match search of 101", fp.calls)
	}
}

// The end of the job during the fix match search of an item sends nothing,
// and the item keeps not-reached.
func TestJobsBulkCanceledDuringSearch(t *testing.T) {
	f, fp := refreshNowFixture(t)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	ids := make(chan int64, 1)
	fp.onCall = func(call string) {
		if call == "ItemWithPaths 101" {
			if err := jobs.Cancel(<-ids); err != nil {
				t.Error(err)
			}
		}
	}

	runID, err := jobs.BulkRefresh(testServer, []string{"101"})
	if err != nil {
		t.Fatal(err)
	}
	ids <- runID
	jobs.wg.Wait()
	items, err := f.store.RunItems(t.Context(), runID)
	if err != nil || len(items) != 1 || items[0].Outcome != store.ItemNotReached {
		t.Fatalf("results = %+v, %v", items, err)
	}
	wantCalls(t, sends(fp.calls))
	if run := f.onlyRun(); run.Status != store.RunCanceled {
		t.Errorf("run status = %q, want canceled", run.Status)
	}
}

func TestJobsScheduledSkipsOverlappingStart(t *testing.T) {
	buf := captureJobsLog(t)

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	r := &Jobs{upkeep: func(context.Context) {}, run: func(context.Context) error {
		calls.Add(1)
		close(started)
		<-release
		return nil
	}}

	first := make(chan struct{})
	go func() {
		r.Scheduled(context.Background())
		close(first)
	}()
	<-started

	// The first run blocks, so this start must return at once.
	r.Scheduled(context.Background())
	close(release)
	<-first

	if got := calls.Load(); got != 1 {
		t.Fatalf("expected 1 call of run, got %d", got)
	}
	if got := buf.String(); !strings.Contains(got, `"level":"warn"`) {
		t.Fatalf("expected a warning for the skipped start, got %q", got)
	}
}

func TestJobsScheduledLogsRunError(t *testing.T) {
	buf := captureJobsLog(t)

	r := &Jobs{upkeep: func(context.Context) {}, run: func(context.Context) error {
		return errors.New("database is locked")
	}}
	r.Scheduled(context.Background())

	got := buf.String()
	if !strings.Contains(got, `"level":"error"`) || !strings.Contains(got, `"error":"database is locked"`) {
		t.Fatalf("expected an error line with the run error, got %q", got)
	}
}

func TestJobsScheduledUnlocksAfterPanic(t *testing.T) {
	captureJobsLog(t)

	var calls atomic.Int32
	r := &Jobs{upkeep: func(context.Context) {}, run: func(context.Context) error {
		if calls.Add(1) == 1 {
			panic("run failed")
		}
		return nil
	}}

	func() {
		defer func() { _ = recover() }()
		r.Scheduled(context.Background())
	}()
	r.Scheduled(context.Background())

	if got := calls.Load(); got != 2 {
		t.Fatalf("expected 2 calls of run after a panic, got %d", got)
	}
}

func captureJobsLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := log.Logger
	log.Logger = zerolog.New(&buf)
	t.Cleanup(func() { log.Logger = prev })
	return &buf
}

type blockingRefresh struct {
	*fakePlex
	entered chan struct{}
}

func (p blockingRefresh) Refresh(ctx context.Context, _ string) (plex.Outcome, error) {
	close(p.entered)
	<-ctx.Done()
	return plex.OutcomeUnknown, fmt.Errorf("%w: %w", plex.ErrUnavailable, ctx.Err())
}

func TestCancelBulkRecordsInFlightAttemptAndRemainingKey(t *testing.T) {
	lib := plex.Library{ID: "1", Type: "movie"}
	p := blockingRefresh{newFakePlex(lib), make(chan struct{})}
	f := newRefreshFixture(t, Server{Name: "home", Plex: p})
	f.seed("home", lib, incompleteItem("1"), store.NoSummary, 0)
	f.seed("home", lib, incompleteItem("2"), store.NoSummary, 0)
	progress := withProgress(f)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	id, err := jobs.BulkRefresh("home", []string{"1", "2"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("bulk refresh did not reach Plex")
	}
	if _, err := jobs.RunNow(nil, false); !errors.Is(err, ErrBusy) {
		t.Fatalf("overlapping run error = %v", err)
	}
	if err := jobs.Cancel(id); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if len(progress.errs) != 1 || progress.errs[0] != nil || len(progress.counts) != 1 {
		t.Fatalf("progress errors = %v, item completions = %v", progress.errs, progress.counts)
	}
	if got := f.onlyRun(); got.Status != store.RunCanceled || got.Refreshed != 1 || got.Failed != 1 {
		t.Errorf("canceled job = %+v", got)
	}
	results, err := f.store.RunItems(t.Context(), id)
	if err != nil || len(results) != 2 || results[0].Outcome != store.ItemFailed || results[1].Outcome != store.ItemNotReached {
		t.Fatalf("results = %+v, %v", results, err)
	}
	if row, ok := f.row("home", lib.ID, "1"); !ok || row.Attempts != 1 {
		t.Errorf("row = %+v, found = %v", row, ok)
	}
}

func TestRunNowStartFailureReleasesAdmission(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: "home", Plex: newFakePlex()})
	f.now = t0
	st := &runStore{Store: f.store, failStart: true}
	f.r.store = st
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if _, err := jobs.RunNow(nil, false); !errors.Is(err, errRun) {
		t.Fatalf("first admission error = %v", err)
	}
	st.failStart = false
	ids, err := jobs.RunNow(nil, false)
	if err != nil || len(ids) != 1 {
		t.Fatalf("second admission = %v, %v", ids, err)
	}
	jobs.wg.Wait()
	if got := f.onlyRun(); got.ID != ids[0] || got.Source != store.RunSourceManual || got.Status != store.RunFinished {
		t.Fatalf("manual run = %+v", got)
	}
}

func TestRunNowSubsetKeepsOtherConfiguredServer(t *testing.T) {
	lib := plex.Library{ID: "1", Type: "movie"}
	f := newRefreshFixture(t,
		Server{Name: "home", Plex: newFakePlex(lib)},
		Server{Name: "away", Plex: newFakePlex(lib)},
	)
	f.now = t0
	f.seed("away", lib, incompleteItem("1"), store.NoSummary, 0)
	if _, err := f.store.SetStopped(t.Context(), "away", "1", t0, true); err != nil {
		t.Fatal(err)
	}
	awayRun, err := f.store.StartRun(store.RunStart{Server: "away", Kind: store.RunKindRun, Source: store.RunSourceSchedule, StartedAt: t0})
	if err != nil {
		t.Fatal(err)
	}
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if ids, err := jobs.RunNow([]string{"home"}, false); err != nil || len(ids) != 1 {
		t.Fatalf("start = %v, %v", ids, err)
	}
	jobs.wg.Wait()
	row, found := f.row("away", "1", "1")
	if !found || row.StoppedAt.IsZero() {
		t.Fatalf("away row = %+v, found %v", row, found)
	}
	events, err := f.store.Timeline("away", "1")
	if err != nil || len(events) != 1 || events[0].Kind != store.EventStopped {
		t.Fatalf("away events = %+v, %v", events, err)
	}
	runs, err := f.store.Runs(t.Context(), store.RunQuery{Servers: []string{"away"}})
	if err != nil || len(runs) != 1 || runs[0].ID != awayRun {
		t.Fatalf("away runs = %+v, %v", runs, err)
	}
}

// A full run reads a library fully, although its last full read is not
// due, and records the full read.
func TestRunNowFullReadsEveryLibrary(t *testing.T) {
	lib := moviesLib
	fp := newFakePlex(lib)
	f := newRefreshFixture(t, Server{Name: "home", Plex: fp})
	f.now = t0
	f.seed("home", lib, incompleteItem("1"), store.NoSummary, 0)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if _, err := jobs.RunNow(nil, true); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if !slices.Contains(fp.calls, "List 1?type=1") {
		t.Errorf("calls = %v, want the full listing", fp.calls)
	}
	if run := f.onlyRun(); run.FullReads != 1 || run.IncrementalReads != 0 {
		t.Errorf("run reads = %d full, %d incremental; want 1 and 0", run.FullReads, run.IncrementalReads)
	}
}

// A full run that cannot read a library fails and refreshes no item,
// because it promises a full read of every library first. Another run
// skips that library and refreshes the due items.
func TestRunNowReadFailure(t *testing.T) {
	tests := []struct {
		name       string
		full       bool
		wantStatus store.RunStatus
		wantSent   bool
	}{
		{"full run fails", true, store.RunFailed, false},
		{"other run continues", false, store.RunFinished, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fp := newFakePlex(moviesLib, showsLib)
			fp.lists["1?type=1"] = []plex.Item{incompleteItem("101")}
			fp.listErrs["2?type=2"] = errors.New("listing section 2: decoding response: unexpected token")
			f := newRefreshFixture(t, Server{Name: "home", Plex: fp})
			f.now = t0
			// TV has no full read yet, so each run reads it fully and gets
			// the error.
			f.seed("home", moviesLib, incompleteItem("101"), store.NoSummary, 0)
			jobs := NewJobs(f.r)
			t.Cleanup(jobs.Close)
			if _, err := jobs.RunNow(nil, tt.full); err != nil {
				t.Fatal(err)
			}
			jobs.wg.Wait()
			if !slices.Contains(fp.calls, "List 2?type=2") {
				t.Fatalf("calls = %v, want the failing TV listing", fp.calls)
			}
			if got := slices.Contains(fp.calls, "Refresh 101"); got != tt.wantSent {
				t.Errorf("refresh sent = %v, want %v; calls %v", got, tt.wantSent, fp.calls)
			}
			run := f.onlyRun()
			if run.Status != tt.wantStatus {
				t.Errorf("run status = %q, want %q", run.Status, tt.wantStatus)
			}
			if tt.full && !strings.Contains(run.Error, "TV") {
				t.Errorf("run error = %q, want one that names the library", run.Error)
			}
		})
	}
}

// A failed library read ends the full run of its own server only. Another
// server of the same full run still reads and refreshes its due items.
func TestRunNowFullReadFailureKeepsOtherServers(t *testing.T) {
	home := newFakePlex(showsLib)
	home.listErrs["2?type=2"] = errors.New("listing section 2: decoding response: unexpected token")
	away := newFakePlex(moviesLib)
	away.lists["1?type=1"] = []plex.Item{incompleteItem("101")}
	f := newRefreshFixture(t, Server{Name: "home", Plex: home}, Server{Name: "away", Plex: away})
	f.now = t0
	f.seed("away", moviesLib, incompleteItem("101"), store.NoSummary, 0)
	// The away server reads its library only after the home run has ended,
	// so a cancellation by the home failure reaches its refresh.
	away.onCall = func(call string) {
		if call == "List 1?type=1" {
			waitForRunEnd(t, f.store, "home")
		}
	}
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if _, err := jobs.RunNow(nil, true); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if !slices.Contains(away.calls, "Refresh 101") {
		t.Errorf("away calls = %v, want the refresh of its due item", away.calls)
	}
	for server, want := range map[string]store.RunStatus{"home": store.RunFailed, "away": store.RunFinished} {
		runs, err := f.store.Runs(t.Context(), store.RunQuery{Servers: []string{server}})
		if err != nil || len(runs) != 1 {
			t.Fatalf("%s runs = %+v, %v", server, runs, err)
		}
		if runs[0].Status != want {
			t.Errorf("%s run status = %q, want %q", server, runs[0].Status, want)
		}
	}
}

// waitForRunEnd waits until the run of server has ended, and a little more,
// so the work that follows the end of its run has happened.
func waitForRunEnd(t *testing.T, st *store.Store, server string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		runs, err := st.Runs(context.Background(), store.RunQuery{Servers: []string{server}})
		if err == nil && len(runs) == 1 && runs[0].Status != store.RunRunning {
			time.Sleep(50 * time.Millisecond)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Errorf("the run of %s did not end", server)
}

// Without full, a library whose full read is not due gets an incremental read.
func TestRunNowReadsIncrementally(t *testing.T) {
	lib := moviesLib
	f := newRefreshFixture(t, Server{Name: "home", Plex: newFakePlex(lib)})
	f.now = t0
	f.seed("home", lib, incompleteItem("1"), store.NoSummary, 0)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if _, err := jobs.RunNow(nil, false); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if run := f.onlyRun(); run.FullReads != 0 || run.IncrementalReads != 1 {
		t.Errorf("run reads = %d full, %d incremental; want 0 and 1", run.FullReads, run.IncrementalReads)
	}
}

// A run that reads one library fully and another incrementally counts
// each read once.
func TestRunNowCountsMixedReads(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: "home", Plex: newFakePlex(moviesLib, showsLib)})
	f.now = t0
	f.seed("home", moviesLib, incompleteItem("1"), store.NoSummary, 0)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if _, err := jobs.RunNow(nil, false); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if run := f.onlyRun(); run.FullReads != 1 || run.IncrementalReads != 1 {
		t.Errorf("run reads = %d full, %d incremental; want 1 and 1", run.FullReads, run.IncrementalReads)
	}
}

type failedBulkRecheck struct{ Store }

func (failedBulkRecheck) KnownItem(string, string) (store.Item, bool, bool, error) {
	return store.Item{}, false, false, errRun
}

func TestBulkRecheckFailureDoesNotReportItemDone(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: "home", Plex: newFakePlex()})
	p := withProgress(f)
	f.r.store = failedBulkRecheck{Store: f.store}
	run := &serverRun{server: f.r.servers[0]}
	item := store.RunItem{RatingKey: "1", Outcome: store.ItemNotReached}
	results := []store.RunItem{item}
	err := f.r.bulkBatch(t.Context(), run, []bulkAdmission{{item: item, cached: true}}, results)
	if !errors.Is(err, ErrStore) || results[0].Outcome != store.ItemNotReached {
		t.Fatalf("results = %+v, error = %v", results, err)
	}
	if len(p.counts) != 0 {
		t.Fatalf("reported %d item completions", len(p.counts))
	}
}

// A bulk refresh reports each item with the title of its library, and the
// next cached item before its pace wait.
func TestBulkReportsLibraryOfItem(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: testServer, Plex: newFakePlex(moviesLib)})
	f.saveLibrary(moviesLib)
	f.seed(testServer, moviesLib, incompleteItem("1"), store.NoSummary, 0)
	f.seed(testServer, moviesLib, incompleteItem("2"), store.NoSummary, 0)
	p := withProgress(f)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if _, err := jobs.BulkRefresh(testServer, []string{"1", "2"}); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	items := p.startedItems()
	if len(items) != 2 || items[0].Library != "Movies" || items[1].Library != "Movies" || items[0].Title != "Title 1" {
		t.Errorf("started items = %+v, want 2 in Movies", items)
	}
	if items[0].Reasons != 0 || items[1].Reasons != 0 {
		t.Errorf("started items = %+v, want no reasons in a bulk refresh", items)
	}
	if got := p.nextCalls(); len(got) != 1 || !strings.HasPrefix(got[0], "ItemNext home 2 ") {
		t.Errorf("next calls = %q, want one for item 2", got)
	}
}

func TestBulkReportsKeyOfUnknownItem(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: testServer, Plex: newFakePlex(moviesLib)})
	p := withProgress(f)
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	if _, err := jobs.BulkRefresh(testServer, []string{"9"}); err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if items := p.startedItems(); len(items) != 1 || items[0].RatingKey != "9" {
		t.Errorf("started items = %+v, want item 9", items)
	}
}

func TestRunNowDeduplicatesServers(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: "home", Plex: newFakePlex(moviesLib)})
	f.now = t0
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)
	ids, err := jobs.RunNow([]string{"home", "home"}, false)
	if err != nil {
		t.Fatal(err)
	}
	jobs.wg.Wait()
	if len(ids) != 1 {
		t.Fatalf("ids = %v, want 1 deduplicated run", ids)
	}
}

type failFinishJobStore struct{ Store }

func (failFinishJobStore) FinishJob(int64, store.RunStart, store.RunResult, []store.RunItem) (bool, error) {
	return false, errRun
}

func TestFinishBulkLogsRunAndSaveErrors(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: testServer, Plex: newFakePlex(moviesLib)})
	f.r.store = failFinishJobStore{Store: f.store}
	run := &serverRun{id: 42, server: Server{Name: testServer}, began: t0}

	f.r.finishBulk(t.Context(), run, nil, fmt.Errorf("plex: %w", plex.ErrUnavailable))

	got := f.logs.String()
	if !strings.Contains(got, `"message":"Bulk refresh failed"`) || !strings.Contains(got, `"reason":"plex unavailable"`) || !strings.Contains(got, `"error":"plex: `) {
		t.Errorf("missing bulk failure log with error: %s", got)
	}
	if !strings.Contains(got, `"message":"Recording bulk refresh failed"`) || !strings.Contains(got, errRun.Error()) {
		t.Errorf("missing save error log: %s", got)
	}
}

type countKnownStore struct {
	Store
	single atomic.Int32
	batch  atomic.Int32
}

func (s *countKnownStore) KnownItem(server, key string) (store.Item, bool, bool, error) {
	s.single.Add(1)
	return s.Store.KnownItem(server, key)
}

func (s *countKnownStore) KnownItems(ctx context.Context, server string, keys []string) (map[string]store.KnownResult, error) {
	s.batch.Add(1)
	return s.Store.KnownItems(ctx, server, keys)
}

func TestPrepareBulkUsesBatchKnownItems(t *testing.T) {
	f := newRefreshFixture(t, Server{Name: testServer, Plex: newFakePlex(moviesLib)})
	f.seed(testServer, moviesLib, incompleteItem("1"), store.NoSummary, 0)
	f.seed(testServer, moviesLib, incompleteItem("2"), store.NoSummary, 0)
	cs := &countKnownStore{Store: f.store}
	f.r.store = cs
	jobs := NewJobs(f.r)
	t.Cleanup(jobs.Close)

	if _, _, err := jobs.prepareBulk(testServer, []string{"1", "2", "999"}); err != nil {
		t.Fatal(err)
	}
	if cs.batch.Load() != 1 || cs.single.Load() != 0 {
		t.Errorf("KnownItems calls = %d, KnownItem calls = %d; want 1 and 0", cs.batch.Load(), cs.single.Load())
	}
}

// The space upkeep of a scheduled run comes after the run lock is free, so
// Run now is admitted while it runs.
func TestJobsScheduledUpkeepRunsWithoutTheRunLock(t *testing.T) {
	captureJobsLog(t)
	ran := false
	var j *Jobs
	j = &Jobs{run: func(context.Context) error { return nil }, upkeep: func(context.Context) {
		ran = true
		if !j.mu.TryLock() {
			t.Error("the upkeep holds the run lock")
			return
		}
		j.mu.Unlock()
	}}
	j.Scheduled(context.Background())
	if !ran {
		t.Error("Scheduled did no upkeep")
	}
}
