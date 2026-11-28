package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/l3uddz/autorefresh/internal/plex"
	"github.com/l3uddz/autorefresh/internal/refresher"
	"github.com/l3uddz/autorefresh/internal/store"
	"github.com/l3uddz/autorefresh/internal/tmdb"
)

type refreshActions struct {
	Actions
	calls int
}

func (a *refreshActions) RefreshItem(context.Context, string, string) (refresher.RefreshResult, error) {
	a.calls++
	return refresher.RefreshResult{}, nil
}

func TestRefreshRequiresJSONAndEmptyBody(t *testing.T) {
	db := openStore(t)
	readLibrary(t, db, "home", "1", testNow.Add(-time.Hour), movie("1", "One", store.NoSummary, testNow.Add(-2*time.Hour)))
	actions := &refreshActions{}
	s := New(Options{Store: db, Actions: actions, Servers: []PlexServer{{Name: "home"}}})
	for _, tc := range []struct {
		contentType, body string
		status            int
	}{
		{"text/plain", "", 415},
		{"application/json", "{}", 400},
		{"application/json; charset=utf-8", "", 200},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/item/refresh?srv=0&key=1", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.contentType)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("content type %q body %q: got %d, want %d", tc.contentType, tc.body, w.Code, tc.status)
		}
	}
	if actions.calls != 1 {
		t.Fatalf("refresh called %d times", actions.calls)
	}
}

func TestMatchRejectsUnsafeOrInvalidRequests(t *testing.T) {
	actions := &refreshActions{}
	s := New(Options{Actions: actions, Servers: []PlexServer{{Name: "home"}}})
	for _, tc := range []struct {
		name, body, site string
		status           int
	}{
		{"cross site", `{"guid":"id"}`, "cross-site", 403},
		{"large body", `{"guid":"` + strings.Repeat("x", maxBodyBytes) + `"}`, "same-origin", 413},
		{"null", "null", "same-origin", 400},
		{"extra value", `{"guid":"id"} {}`, "same-origin", 400},
		{"unknown field", `{"guid":"id","extra":true}`, "same-origin", 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/item/match?srv=0&key=1", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Sec-Fetch-Site", tc.site)
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Errorf("status %d, want %d, body %s", w.Code, tc.status, w.Body)
			}
		})
	}
}

type successfulPlexRefresh struct{ refresher.Plex }

func (successfulPlexRefresh) Refresh(context.Context, string) (plex.Outcome, error) {
	return plex.OutcomeAccepted, nil
}

// Item ends the check after the refresh at once.
func (successfulPlexRefresh) Item(context.Context, string) (plex.Item, error) {
	return plex.Item{}, plex.ErrUnavailable
}

type pendingManualRecord struct {
	*store.Store
	entered, release, recorded chan struct{}
}

func (s pendingManualRecord) RecordManual(m store.ManualRecord) (store.Item, bool, error) {
	close(s.entered)
	<-s.release
	removed, wroteMerge, err := s.Store.RecordManual(m)
	close(s.recorded)
	return removed, wroteMerge, err
}

func TestForcedHTTPStopPreservesInFlightManualRecording(t *testing.T) {
	db := openStore(t)
	_, err := db.ApplyRead(store.Read{Server: "home", Section: "1", At: testNow, Items: []store.Item{movie("1", "One", store.NoSummary, testNow)}})
	if err != nil {
		t.Fatal(err)
	}
	st := pendingManualRecord{db, make(chan struct{}), make(chan struct{}), make(chan struct{})}
	r := refresher.New([]refresher.Server{{Name: "home", Plex: successfulPlexRefresh{}}}, st, refresher.Options{})
	jobs := refresher.NewJobs(r)
	s := New(Options{Actions: r, Jobs: jobs, Store: db, Servers: []PlexServer{{Name: "home"}}})
	s.forceWait = time.Millisecond
	base := startServer(t, s)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/item/refresh?srv=0&key=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		if response, err := http.DefaultClient.Do(req); err == nil {
			response.Body.Close()
		}
	}()
	waitEntered(t, st.entered)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stopErr := s.Stop(ctx)
	if !errors.Is(stopErr, context.Canceled) {
		t.Errorf("forced stop = %v", stopErr)
	}
	select {
	case <-st.recorded:
		t.Error("recording finished before the barrier was released")
	default:
	}
	closed := make(chan struct{})
	go func() {
		jobs.Close()
		close(closed)
	}()
	close(st.release)
	waitEntered(t, closed)
	waitEntered(t, requestDone)
	events, err := db.Timeline("home", "1")
	if err != nil || len(events) != 1 || !events[0].Accepted {
		t.Fatalf("events = %+v, %v", events, err)
	}
}

type rejectedRefresh struct {
	Actions
	err error
}

func (a rejectedRefresh) RefreshItem(context.Context, string, string) (refresher.RefreshResult, error) {
	return refresher.RefreshResult{}, a.err
}

func TestWriteActionErrorsMapToHTTP(t *testing.T) {
	for _, tc := range []struct {
		err     error
		status  int
		message string
	}{
		{refresher.ErrItemBusy, 409, "item busy"},
		{refresher.ErrNotCached, 409, "item not cached"},
		{refresher.ErrClosed, 503, "shutting down"},
		{fmt.Errorf("%w: %w", refresher.ErrTMDB, tmdb.ErrUnauthorized), 502, "TMDB rejected the token"},
		// The save of the write attempt ran out of the server timeout.
		{fmt.Errorf("%w: %w: %w", refresher.ErrNotSent, refresher.ErrStore, context.DeadlineExceeded), 504, "timed out"},
		// The write ran out of the server timeout.
		{fmt.Errorf("PUT /library/metadata/1/refresh: %w: %w", plex.ErrUnavailable, context.DeadlineExceeded), 504, "timed out"},
	} {
		s := New(Options{Actions: rejectedRefresh{err: tc.err}, Servers: []PlexServer{{Name: "home"}}})
		req := httptest.NewRequest(http.MethodPost, "/api/item/refresh?srv=0&key=1", nil)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.message) {
			t.Errorf("%v: status %d, body %s", tc.err, w.Code, w.Body)
		}
	}
}

func TestDisconnectedStoreFailureIsLoggedAndRedacted(t *testing.T) {
	const secret = "fake-private-token"
	logs := captureLog(t)
	s := New(Options{Secrets: []string{secret}})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequest(http.MethodPost, "/api/item/refresh", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	s.writeActionError(w, req, fmt.Errorf("%w: disk failure %s", refresher.ErrStore, secret))
	if w.Body.Len() != 0 || !strings.Contains(logs.String(), `"level":"error"`) ||
		!strings.Contains(logs.String(), redacted) || strings.Contains(logs.String(), secret) {
		t.Fatalf("body %q, log %q", w.Body, logs)
	}
}

type fakeMatchSearch struct {
	Actions
	result refresher.MatchResult
}

func (s fakeMatchSearch) SearchMatches(context.Context, string, string, refresher.MatchQuery) (refresher.MatchResult, error) {
	return s.result, nil
}

func TestMatchSearchOmitsCredentialFromCandidateThumb(t *testing.T) {
	const secret = "fake-private-token"
	actions := fakeMatchSearch{result: refresher.MatchResult{Searches: []store.MatchSearch{{Candidates: []store.MatchCandidate{
		{GUID: "plex://movie/1", Thumb: "https://example.invalid/1?sig=" + secret},
		{GUID: "plex://movie/2", Thumb: "https://example.invalid/2"},
	}}}}}
	server := New(Options{Actions: actions, Credentials: []string{secret}, Servers: []PlexServer{{Name: "home"}}})
	var got matchesJSON
	body := getJSON(t, server, "/api/item/matches?srv=0&key=1", &got)
	if strings.Contains(body, secret) || len(got.Searches) != 1 || len(got.Searches[0].Candidates) != 2 {
		t.Fatalf("matches response = %s", body)
	}
	candidates := got.Searches[0].Candidates
	if candidates[0].Thumb != "" || candidates[1].Thumb != "https://example.invalid/2" {
		t.Fatalf("candidate thumbs = %+v", candidates)
	}
}

func TestServerErrorLogRedactsSecrets(t *testing.T) {
	const secret = "fake-private-token"
	logs := captureLog(t)
	s := New(Options{Secrets: []string{secret}})
	s.srv.ErrorLog.Print("server failure " + secret)
	if !strings.Contains(logs.String(), "UI server error") || !strings.Contains(logs.String(), redacted) || strings.Contains(logs.String(), secret) {
		t.Fatalf("server log = %q", logs)
	}
}

// goneActions records a refresh of an item that Plex no longer has, as the
// refresher does after a 404 of its check, and reports match as applied.
type goneActions struct {
	Actions
	db    *store.Store
	match *store.MatchTarget
}

func (a goneActions) RefreshItem(_ context.Context, server, key string) (refresher.RefreshResult, error) {
	req := store.Request{Server: server, RatingKey: key, At: testNow, Source: store.SourceManual}
	return refresher.RefreshResult{Match: a.match}, manualErr(a.db.RecordManual(store.ManualRecord{Request: req, Cached: true, Gone: true}))
}

// The dashboard tells a removed item from a complete one by this answer:
// the item is no longer cached and its newest event is gone. The answer
// names the fix match that the refresh applied.
func TestRefreshAnswersTheDetailAndTheAppliedMatch(t *testing.T) {
	db := openStore(t)
	readLibrary(t, db, "home", "1", testNow.Add(-time.Hour), movie("7", "Harbor", store.NoSummary, testNow.Add(-2*time.Hour)))
	match := &store.MatchTarget{GUID: "plex://movie/7", Title: "Harbor", Year: 2020}
	s := New(Options{Store: db, Actions: goneActions{db: db, match: match}, Servers: []PlexServer{{Name: "home"}}})
	s.now = func() time.Time { return testNow }
	req := httptest.NewRequest(http.MethodPost, "/api/item/refresh?srv=0&key=7", nil)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", w.Code, w.Body)
	}
	var got struct {
		Item struct {
			Cached *bool `json:"cached"`
		} `json:"item"`
		Timeline []struct {
			Kind string `json:"kind"`
		} `json:"timeline"`
		Match *matchJSON `json:"match"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Item.Cached == nil || *got.Item.Cached {
		t.Fatalf("expected explicit cached: false, body %s", w.Body)
	}
	if len(got.Timeline) == 0 || got.Timeline[0].Kind != "gone" {
		t.Fatalf("expected newest event to be gone, timeline %+v", got.Timeline)
	}
	if want := (matchJSON{GUID: match.GUID, Title: match.Title, Year: match.Year}); got.Match == nil || *got.Match != want {
		t.Fatalf("match = %+v, want %+v", got.Match, want)
	}
}

type fakeAutoMatch struct {
	Actions
	decision store.MatchDecision
	err      error
}

func (a fakeAutoMatch) PreviewMatch(context.Context, string, string) (store.MatchDecision, error) {
	return a.decision, a.err
}

func TestAutoMatchAnswersTheDecisionRedacted(t *testing.T) {
	const secret = "fake-private-token"
	at := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	actions := fakeAutoMatch{decision: store.MatchDecision{
		At: at, Source: store.SourceAuto, Outcome: store.DecisionMatched, PathYear: 2018, ItemYear: 2016,
		MatchEvidence: store.MatchEvidence{TMDBID: "1", TMDBMissing: []string{"tvdb-5"},
			EpisodeDiff: store.EpisodeDiff{Season: 1, Plex: 2, TMDB: 3}},
		Error: "search failed at " + secret,
		Searches: []store.MatchSearch{{Query: "tmdb-1", Source: "path", Candidates: []store.MatchCandidate{
			{GUID: "plex://movie/1", Verdict: "picked", Thumb: "https://example.invalid/1?sig=" + secret},
		}}},
	}}
	server := New(Options{Actions: actions, Secrets: []string{secret}, Credentials: []string{secret}, Servers: []PlexServer{{Name: "home"}}})
	var got eventJSON
	body := getJSON(t, server, "/api/item/auto-match?srv=0&key=1", &got)
	if strings.Contains(body, secret) {
		t.Fatalf("response holds the secret: %s", body)
	}
	if got.Kind != "match-decision" || got.Source != "auto" || got.Outcome != "matched" || !got.At.Equal(at) || got.PathYear != 2018 {
		t.Errorf("decision = %+v", got)
	}
	if got.ItemYear != 2016 || got.TMDBID != "1" || !reflect.DeepEqual(got.TMDBMissing, []string{"tvdb-5"}) ||
		!reflect.DeepEqual(got.EpisodeDiff, &episodeDiffJSON{Season: 1, Plex: 2, TMDB: 3}) {
		t.Errorf("evidence = %+v", got)
	}
	if len(got.Searches) != 1 || len(got.Searches[0].Candidates) != 1 ||
		got.Searches[0].Candidates[0].Verdict != "picked" || got.Searches[0].Candidates[0].Thumb != "" {
		t.Errorf("searches = %+v", got.Searches)
	}
}

func TestAutoMatchOfGoneItemAnswers404(t *testing.T) {
	server := New(Options{Actions: fakeAutoMatch{err: plex.ErrNotFound}, Servers: []PlexServer{{Name: "home"}}})
	rec := serve(server, httptest.NewRequest(http.MethodGet, "/api/item/auto-match?srv=0&key=1", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, body %s", rec.Code, rec.Body)
	}
}

type fakeEpisodeCheck struct {
	Actions
	result refresher.EpisodeResult
}

func (a fakeEpisodeCheck) EpisodeCheck(context.Context, string, string, string) (refresher.EpisodeResult, error) {
	return a.result, nil
}

func TestEpisodeCheckAnswersTheDiff(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result refresher.EpisodeResult
		want   string
	}{
		{"match", refresher.EpisodeResult{Match: true, Episodes: 10}, `{"match":true,"episodes":10,"seasons":[]}`},
		{"match via group", refresher.EpisodeResult{Match: true, Episodes: 14, EpisodeGroup: "DVD Order", EpisodeGroups: []string{"Aired Order", "DVD Order"}},
			`{"match":true,"episodes":14,"episodeGroup":"DVD Order","seasons":[],"episodeGroups":["Aired Order","DVD Order"]}`},
		{"no episodes", refresher.EpisodeResult{}, `{"match":false,"episodes":0,"seasons":[]}`},
		{"differs", refresher.EpisodeResult{Diff: store.EpisodeDiff{Season: 3, Plex: 8, TMDB: 10, Missing: []int{9, 10}}},
			`{"match":false,"episodes":0,"diff":{"season":3,"plex":8,"tmdb":10,"missing":[9,10]},"seasons":[]}`},
		{"seasons sorted, never null", refresher.EpisodeResult{Seasons: []refresher.SeasonEpisodes{{Season: 2, Plex: []int{3, 1, 2}}}, Stopped: true},
			`{"match":false,"episodes":0,"seasons":[{"season":2,"plex":[1,2,3],"tmdb":[]}],"stopped":true}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(Options{Actions: fakeEpisodeCheck{result: tc.result}, Servers: []PlexServer{{Name: "home"}}})
			req := httptest.NewRequest(http.MethodPost, "/api/item/episode-check?srv=0&key=1&tmdb=77", nil)
			req.Header.Set("Content-Type", "application/json")
			rec := serve(s, req)
			if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != tc.want {
				t.Errorf("status %d, body %s, want %s", rec.Code, rec.Body, tc.want)
			}
		})
	}
}

// slowRefresh answers after the write timeout of the server has passed.
type slowRefresh struct {
	Actions
	delay time.Duration
}

func (a slowRefresh) RefreshItem(context.Context, string, string) (refresher.RefreshResult, error) {
	time.Sleep(a.delay)
	return refresher.RefreshResult{Checked: true}, nil
}

func (a slowRefresh) ApplyMatch(context.Context, string, string, plex.Candidate) error {
	time.Sleep(a.delay)
	return nil
}

func (a slowRefresh) SearchMatches(context.Context, string, string, refresher.MatchQuery) (refresher.MatchResult, error) {
	time.Sleep(a.delay)
	return refresher.MatchResult{}, nil
}

func TestMatchAndSearchOutlastServerWriteTimeout(t *testing.T) {
	s := New(Options{Actions: slowRefresh{delay: 200 * time.Millisecond}, Servers: []PlexServer{{Name: "home"}}})
	s.srv.WriteTimeout = 50 * time.Millisecond
	base := startServer(t, s)
	t.Cleanup(func() { _ = s.Stop(context.Background()) })

	matchReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/item/match?srv=0&key=1", strings.NewReader(`{"guid":"plex://movie/1","name":"One","year":2020}`))
	if err != nil {
		t.Fatal(err)
	}
	matchReq.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(matchReq)
	if err != nil {
		t.Fatalf("match answer lost: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("match status = %d, want 200", resp.StatusCode)
	}

	searchResp, err := http.Get(base + "/api/item/matches?srv=0&key=1")
	if err != nil {
		t.Fatalf("search answer lost: %v", err)
	}
	searchResp.Body.Close()
	if searchResp.StatusCode != http.StatusOK {
		t.Fatalf("search status = %d, want 200", searchResp.StatusCode)
	}
}

// A refresh can outlast the write timeout of the server, and its answer
// still reaches the browser, so the user does not repeat a request that
// Plex accepted.
func TestRefreshAnswerOutlastsTheServerWriteTimeout(t *testing.T) {
	db := openStore(t)
	readLibrary(t, db, "home", "1", testNow.Add(-time.Hour), movie("1", "One", store.NoSummary, testNow.Add(-2*time.Hour)))
	s := New(Options{Store: db, Actions: slowRefresh{delay: 300 * time.Millisecond}, Servers: []PlexServer{{Name: "home"}}})
	s.srv.WriteTimeout = 50 * time.Millisecond
	base := startServer(t, s)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/api/item/refresh?srv=0&key=1", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("refresh answer lost: %v", err)
	}
	defer resp.Body.Close()
	var got struct {
		Checked bool `json:"checked"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != http.StatusOK || !got.Checked {
		t.Fatalf("status %d, checked %v, decode %v", resp.StatusCode, got.Checked, err)
	}
}

// failingTimeline fails each timeline read.
type failingTimeline struct{ *store.Store }

func (failingTimeline) TimelineContext(context.Context, string, string) ([]store.Event, error) {
	return nil, errors.New("database is locked")
}

// Plex accepted the refresh, so a failed read of the detail after it only
// leaves the detail out of the answer.
func TestRefreshAnswersWithoutDetailWhenTheReadFails(t *testing.T) {
	db := openStore(t)
	readLibrary(t, db, "home", "1", testNow.Add(-time.Hour), movie("7", "Harbor", store.NoSummary, testNow.Add(-2*time.Hour)))
	match := &store.MatchTarget{GUID: "plex://movie/7", Title: "Harbor", Year: 2020}
	s := New(Options{Store: failingTimeline{db}, Actions: goneActions{db: db, match: match}, Servers: []PlexServer{{Name: "home"}}})
	req := httptest.NewRequest(http.MethodPost, "/api/item/refresh?srv=0&key=7", nil)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	var got map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d, body %s, decode %v", w.Code, w.Body, err)
	}
	if _, ok := got["item"]; ok {
		t.Errorf("answer has an item: %s", w.Body)
	}
	if _, ok := got["match"]; !ok {
		t.Errorf("answer lost the applied match: %s", w.Body)
	}
}

// manualErr returns the error of RecordManual.
func manualErr(_ store.Item, _ bool, err error) error { return err }
