package refresher

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/l3uddz/autorefresh/internal/plex"
	"github.com/l3uddz/autorefresh/internal/store"
)

// currentMatch is the candidate of the current match of wrongMovie.
var currentMatch = plex.Candidate{GUID: "plex://movie/101", Name: "Current", Year: 2020}

// confirmation returns the saved confirmation of the movie key.
func (f *fixture) confirmation(key string) store.Confirmation {
	f.t.Helper()
	c, err := f.store.Confirmation(f.t.Context(), testServer, key)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func wantConfirmation(t *testing.T, got store.Confirmation, guid string, ids ...string) {
	t.Helper()
	if want := (store.Confirmation{GUID: guid, IDs: ids}); !reflect.DeepEqual(got, want) {
		t.Errorf("confirmation = %+v, want %+v", got, want)
	}
}

// Refresh now of a movie whose only reason is mismatched, when the search
// of its path ID picks the current match: it saves a confirmation, sends a
// plain refresh, and the check moves the movie to Fixed.
func TestRefreshItemConfirmsCurrentMatch(t *testing.T) {
	f, fp := mismatchFixture(t, []plex.Candidate{currentMatch}, checkAnswer{item: wrongMovie()})

	res, err := f.r.RefreshItem(t.Context(), testServer, "101")
	if err != nil || res.Match != nil || !res.Checked {
		t.Fatalf("refresh = %+v, %v; want a checked plain refresh", res, err)
	}

	wantCalls(t, sends(fp.calls), "Refresh 101")
	wantConfirmation(t, f.confirmation("101"), currentMatch.GUID, "tmdb-100")
	if _, found := f.row(testServer, "1", "101"); found {
		t.Error("confirmed movie still in the cache")
	}
	if e := f.newestEvent("101"); e.Kind != store.EventCompleted {
		t.Errorf("newest event = %+v, want a completion", e)
	}
}

// A decision without a pick saves no confirmation, so the movie keeps
// mismatched. A later hand match that a check reads confirms it, also to
// another GUID than the current match.
func TestHandMatchConfirmsAfterNoPick(t *testing.T) {
	other := plex.Candidate{GUID: "plex://movie/555", Name: "Other", Year: 2020}
	f, _ := mismatchFixture(t, nil, checkAnswer{item: wrongMovie()})

	if _, err := f.r.RefreshItem(t.Context(), testServer, "101"); err != nil {
		t.Fatal(err)
	}
	if c := f.confirmation("101"); c.GUID != "" {
		t.Fatalf("confirmation after no pick = %+v, want none", c)
	}
	if row, ok := f.row(testServer, "1", "101"); !ok || row.Reasons != store.Mismatched {
		t.Fatalf("row = %+v, %v, want it kept mismatched", row, ok)
	}

	if err := f.r.ApplyMatch(t.Context(), testServer, "101", other); err != nil {
		t.Fatal(err)
	}

	wantConfirmation(t, f.confirmation("101"), other.GUID, "tmdb-100")
	if _, found := f.row(testServer, "1", "101"); found {
		t.Error("hand matched movie still in the cache")
	}
}

// A hand match to the current match confirms it at the check that reads
// its GUID.
func TestHandMatchToCurrentMatchConfirms(t *testing.T) {
	f, _ := mismatchFixture(t, nil, checkAnswer{item: wrongMovie()})

	if err := f.r.ApplyMatch(t.Context(), testServer, "101", currentMatch); err != nil {
		t.Fatal(err)
	}

	wantConfirmation(t, f.confirmation("101"), currentMatch.GUID, "tmdb-100")
	if _, found := f.row(testServer, "1", "101"); found {
		t.Error("confirmed movie still in the cache")
	}
}

// A hand match whose check finds no source to compare, because Plex lists
// no ID of the sources in the path, confirms the match and clears the stored
// mismatched reason, which the check would otherwise keep.
func TestHandMatchConfirmsUndecidedMovie(t *testing.T) {
	f, _ := mismatchFixture(t, nil, checkAnswer{item: movie("101", "{tmdb-100}", "imdb://tt1")})

	if err := f.r.ApplyMatch(t.Context(), testServer, "101", rightMatch); err != nil {
		t.Fatal(err)
	}

	wantConfirmation(t, f.confirmation("101"), rightMatch.GUID, "tmdb-100")
	if _, found := f.row(testServer, "1", "101"); found {
		t.Error("confirmed movie still in the cache")
	}
}

// A check after a match saves no confirmation when it reads another GUID
// than the match, or a movie without files or without path IDs.
func TestCheckWithoutMatchGUIDOrFilesSavesNone(t *testing.T) {
	noFiles := wrongMovie()
	noFiles.Files = nil
	plain := wrongMovie()
	plain.Files = []string{"/movies/Plain (2020)/Plain.mkv"}
	for name, answer := range map[string]checkAnswer{
		"other GUID":  {item: wrongMovie(), keepGUID: true},
		"no files":    {item: noFiles},
		"no path IDs": {item: plain},
	} {
		t.Run(name, func(t *testing.T) {
			f, _ := mismatchFixture(t, nil, answer)

			if err := f.r.ApplyMatch(t.Context(), testServer, "101", rightMatch); err != nil {
				t.Fatal(err)
			}

			if c := f.confirmation("101"); c.GUID != "" {
				t.Errorf("confirmation = %+v, want none", c)
			}
			if _, ok := f.row(testServer, "1", "101"); !ok && name != "no path IDs" {
				t.Error("row gone, want it kept mismatched")
			}
		})
	}
}

// A check after a match that yields to a newer write of another process
// saves no confirmation, as it saves no result.
func TestYieldedCheckSavesNoConfirmation(t *testing.T) {
	f, fp := mismatchFixture(t, nil, checkAnswer{item: wrongMovie()})
	other := otherProcess(f)
	l := logAttempts(f, fp)
	l.after = func(ctx context.Context, _ store.AttemptSpec) {
		if _, err := other.BeginAttempt(ctx, store.AttemptSpec{Server: testServer, RatingKey: "101", Action: store.ActionRefresh}); err != nil {
			t.Error(err)
		}
	}

	if err := f.r.ApplyMatch(t.Context(), testServer, "101", rightMatch); err != nil {
		t.Fatal(err)
	}

	if c := f.confirmation("101"); c.GUID != "" {
		t.Errorf("confirmation = %+v, want none", c)
	}
	if !f.held(moviesLib.ID) || len(f.logLines("info", "Check yielded to another write")) == 0 {
		t.Error("no hold, want the check yielded")
	}
}

// failConfirmStore fails the confirmation reads and saves.
type failConfirmStore struct{ Store }

var errConfirm = errors.New("confirmation store failed")

func (failConfirmStore) SaveConfirmation(context.Context, string, string, string, store.Confirmation, time.Time) error {
	return errConfirm
}

func (failConfirmStore) Confirmation(context.Context, string, string) (store.Confirmation, error) {
	return store.Confirmation{}, errConfirm
}

// A failed save of the confirmation of Refresh now stops it with a store
// error before it sends the refresh.
func TestRefreshItemStopsOnFailedConfirmation(t *testing.T) {
	f, fp := mismatchFixture(t, []plex.Candidate{currentMatch}, checkAnswer{item: wrongMovie()})
	f.r.store = failConfirmStore{Store: f.store}

	_, err := f.r.RefreshItem(t.Context(), testServer, "101")

	if !errors.Is(err, ErrStore) || !errors.Is(err, errConfirm) {
		t.Errorf("err = %v, want the store error", err)
	}
	wantCalls(t, sends(fp.calls))
}

// A failed read of the confirmation of a check saves nothing, and keeps
// the row as it was.
func TestCheckStopsOnFailedConfirmation(t *testing.T) {
	f, _ := mismatchFixture(t, nil, checkAnswer{item: wrongMovie()})
	f.r.store = failConfirmStore{Store: f.store}

	res, err := f.r.RefreshItem(t.Context(), testServer, "101")

	if err != nil || res.Checked {
		t.Errorf("refresh = %+v, %v; want an accepted refresh whose check did not save", res, err)
	}
	if row, ok := f.row(testServer, "1", "101"); !ok || row.Reasons != store.Mismatched {
		t.Errorf("row = %+v, %v, want it kept mismatched", row, ok)
	}
	if lines := f.logLines("warn", "Following up a request failed"); len(lines) != 1 || lines[0]["error"] != "store: "+errConfirm.Error() {
		t.Errorf("follow-up failures = %v, want the store error", lines)
	}
}

// The check after a match of a run confirms the match, so the IDs that
// Plex lists for it no longer flag it.
func TestRunMatchConfirms(t *testing.T) {
	matched := movie("101", "{tmdb-1}", "tmdb://2")
	f, fp, _ := runMatchFixture(t, checkAnswer{item: unmatchedItem("101")}, checkAnswer{item: matched})

	f.run(t0)

	wantCalls(t, sends(fp.calls), "Match 101 plex://movie/m", "Refresh 101")
	wantConfirmation(t, f.confirmation("101"), "plex://movie/m", "tmdb-1")
	if _, found := f.row(testServer, "1", "101"); found {
		t.Error("confirmed movie still in the cache")
	}
}

// A read honours a confirmation only for the same GUID and path IDs. A
// confirmed movie that left the cache gets no new row.
func TestReadHonoursConfirmation(t *testing.T) {
	otherGUID := wrongMovie()
	otherGUID.GUID = "plex://movie/9a1c"
	for _, tc := range []struct {
		name     string
		listed   plex.Item
		wantsRow bool
	}{
		{"same match", wrongMovie(), false},
		{"match changed", otherGUID, true},
		{"path IDs changed", movie("101", "{tmdb-7}", "tmdb://200"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fp := newFakePlex(moviesLib)
			fp.lists["1?type=1"] = []plex.Item{tc.listed}
			f := newRefreshFixture(t, Server{Name: testServer, Plex: fp})
			f.saveLibrary(moviesLib)
			c := store.Confirmation{GUID: currentMatch.GUID, IDs: []string{"tmdb-100"}}
			if err := f.store.SaveConfirmation(t.Context(), testServer, moviesLib.ID, "101", c, seedAt); err != nil {
				t.Fatal(err)
			}

			f.run(t0)

			row, found := f.row(testServer, "1", "101")
			if found != tc.wantsRow || found && row.Reasons != store.Mismatched {
				t.Errorf("row = %+v, %v; want a mismatched row %v", row, found, tc.wantsRow)
			}
			if got := len(f.logLines("debug", "Wrong match")); got != map[bool]int{true: 1}[tc.wantsRow] {
				t.Errorf("Wrong match lines = %d", got)
			}
		})
	}
}

// A read clears mismatched on a cached row whose match is confirmed, and
// keeps the other reasons.
func TestReadClearsConfirmedCachedRow(t *testing.T) {
	noSummary := wrongMovie()
	noSummary.Summary = ""
	for _, tc := range []struct {
		name    string
		listed  plex.Item
		reasons store.Reasons
		want    store.Reasons // 0: the row is removed as complete
	}{
		{"only mismatched", wrongMovie(), store.Mismatched, 0},
		{"with no-summary", noSummary, store.Mismatched | store.NoSummary, store.NoSummary},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fp := newFakePlex(moviesLib)
			f := newRefreshFixture(t, Server{Name: testServer, Plex: fp})
			f.seed(testServer, moviesLib, tc.listed, tc.reasons, 0)
			c := store.Confirmation{GUID: currentMatch.GUID, IDs: []string{"tmdb-100"}}
			if err := f.store.SaveConfirmation(t.Context(), testServer, moviesLib.ID, "101", c, seedAt); err != nil {
				t.Fatal(err)
			}
			listUpdated(f, fp, tc.listed)
			f.r.opts.IgnoreReasons = store.NoSummary // the read only, no refresh

			f.run(t0)

			row, found := f.row(testServer, "1", "101")
			if found != (tc.want != 0) || found && row.Reasons != tc.want {
				t.Errorf("row = %+v, %v; want reasons %v", row, found, tc.want)
			}
		})
	}
}

func TestConfirmedMatch(t *testing.T) {
	files := []string{movieFolder + "{tmdb-100}{imdb-tt5}/Title.mkv"}
	mismatched := WrongMatch{Result: WrongMatchMismatched}
	c := store.Confirmation{GUID: "plex://movie/1", IDs: []string{"imdb-tt5", "tmdb-100"}}
	for _, tc := range []struct {
		name string
		wm   WrongMatch
		guid string
		c    store.Confirmation
		want WrongMatchResult
	}{
		{"confirmed", mismatched, "plex://movie/1", c, WrongMatchConfirmed},
		{"other guid", mismatched, "plex://movie/2", c, WrongMatchMismatched},
		{"other ids", mismatched, "plex://movie/1", store.Confirmation{GUID: "plex://movie/1", IDs: []string{"tmdb-100"}}, WrongMatchMismatched},
		{"no confirmation", mismatched, "plex://movie/1", store.Confirmation{}, WrongMatchMismatched},
		{"agrees stays", WrongMatch{Result: WrongMatchAgrees}, "plex://movie/1", c, WrongMatchAgrees},
		{"undecided confirmed", WrongMatch{Result: WrongMatchUndecided}, "plex://movie/1", c, WrongMatchConfirmed},
		{"undecided without confirmation stays", WrongMatch{Result: WrongMatchUndecided}, "plex://movie/1", store.Confirmation{}, WrongMatchUndecided},
	} {
		if got := ConfirmedMatch(tc.wm, tc.guid, files, tc.c).Result; got != tc.want {
			t.Errorf("%s: result = %q, want %q", tc.name, got, tc.want)
		}
	}
}
