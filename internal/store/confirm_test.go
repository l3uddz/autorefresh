package store

import (
	"context"
	"reflect"
	"testing"
)

func TestSaveConfirmationReplacesOlder(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	apply(t, s, Read{Items: []Item{item("a", Mismatched)}})

	if err := s.SaveConfirmation(ctx, srv, sec, "a", Confirmation{GUID: "plex://movie/1", IDs: []string{"tmdb-5", "imdb-tt1"}}, base); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveConfirmation(ctx, srv, sec, "a", Confirmation{GUID: "plex://movie/2", IDs: []string{"imdb-tt2"}}, base); err != nil {
		t.Fatal(err)
	}

	got, err := s.Confirmation(ctx, srv, "a")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Confirmation{GUID: "plex://movie/2", IDs: []string{"imdb-tt2"}}); !reflect.DeepEqual(got, want) {
		t.Errorf("Confirmation = %+v, want %+v", got, want)
	}
	if n := countRows(t, s, "match_confirmation"); n != 1 {
		t.Errorf("rows = %d, want 1", n)
	}
}

func TestConfirmationsOfOneSection(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	apply(t, s, Read{Items: []Item{item("a", Mismatched)}})
	other := item("b", Mismatched)
	other.Section = "2"
	apply(t, s, Read{Section: "2", Items: []Item{other}})
	for _, c := range []struct{ section, key string }{{sec, "a"}, {"2", "b"}} {
		if err := s.SaveConfirmation(ctx, srv, c.section, c.key, Confirmation{GUID: "plex://movie/" + c.key, IDs: []string{"tmdb-9", "imdb-tt9"}}, base); err != nil {
			t.Fatal(err)
		}
	}

	got, err := s.Confirmations(ctx, srv, sec)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Confirmation{"a": {GUID: "plex://movie/a", IDs: []string{"imdb-tt9", "tmdb-9"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Confirmations = %+v, want %+v (sorted IDs, one section)", got, want)
	}
	if none, err := s.Confirmation(ctx, srv, "missing"); err != nil || none.GUID != "" {
		t.Errorf("Confirmation of a movie without one = %+v, %v, want zero", none, err)
	}
}

func TestConfirmationOutlivesItemRow(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	apply(t, s, Read{Items: []Item{item("a", Mismatched)}})
	c := Confirmation{GUID: "plex://movie/1", IDs: []string{"imdb-tt1"}}
	if err := s.SaveConfirmation(ctx, srv, sec, "a", c, base); err != nil {
		t.Fatal(err)
	}

	apply(t, s, Read{Items: []Item{item("a", 0)}})

	if got, err := s.Confirmation(ctx, srv, "a"); err != nil || !reflect.DeepEqual(got, c) {
		t.Errorf("Confirmation after the item row left = %+v, %v, want %+v", got, err, c)
	}
}

func TestConfirmationGoesWithLibrary(t *testing.T) {
	ctx := context.Background()
	s := openTest(t)
	apply(t, s, Read{Items: []Item{item("a", Mismatched)}})
	if err := s.SaveConfirmation(ctx, srv, sec, "a", Confirmation{GUID: "plex://movie/1", IDs: []string{"imdb-tt1"}}, base); err != nil {
		t.Fatal(err)
	}

	if _, err := s.PruneSections(srv, nil); err != nil {
		t.Fatal(err)
	}

	if n := countRows(t, s, "match_confirmation"); n != 0 {
		t.Errorf("rows after the library left = %d, want 0", n)
	}
}

func TestSaveConfirmationSkipsMissingLibrary(t *testing.T) {
	s := openTest(t)
	if err := s.SaveConfirmation(context.Background(), srv, "9", "a", Confirmation{GUID: "plex://movie/1"}, base); err != nil {
		t.Fatal(err)
	}
	if n := countRows(t, s, "match_confirmation"); n != 0 {
		t.Errorf("rows = %d, want 0", n)
	}
}

func TestConfirmationEqual(t *testing.T) {
	c := Confirmation{GUID: "plex://movie/1", IDs: []string{"imdb-tt1", "tmdb-5"}}
	tests := []struct {
		name string
		guid string
		ids  []string
		want bool
	}{
		{"same", "plex://movie/1", []string{"imdb-tt1", "tmdb-5"}, true},
		{"other guid", "plex://movie/2", []string{"imdb-tt1", "tmdb-5"}, false},
		{"other ids", "plex://movie/1", []string{"imdb-tt1"}, false},
	}
	for _, tt := range tests {
		if got := c.Equal(tt.guid, tt.ids); got != tt.want {
			t.Errorf("%s: Equal = %v, want %v", tt.name, got, tt.want)
		}
	}
	if (Confirmation{}).Equal("", nil) {
		t.Error("the zero Confirmation confirms nothing")
	}
}

func TestMigrationAddsConfirmations(t *testing.T) {
	file := openAtVersion(t, 19)
	s, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if n := countRows(t, s, "match_confirmation"); n != 0 {
		t.Errorf("rows = %d, want an empty table", n)
	}
}
