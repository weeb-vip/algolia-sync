package junk_purge_test

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"

	"github.com/weeb-vip/algolia-sync/internal/services/junk_purge"
)

func noErr(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func isErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

type fakeIndex struct {
	records    []map[string]any
	browseErr  error
	deleteErr  error
	attributes []string
	deleted    []string
	flushes    int
	flushErr   error
}

func (f *fakeIndex) AllRecords(_ context.Context, attributes ...string) ([]map[string]any, error) {
	f.attributes = attributes
	return f.records, f.browseErr
}

func (f *fakeIndex) DeleteFromIndex(_ context.Context, objectID string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, objectID)
	return nil
}

func (f *fakeIndex) flush(context.Context) error {
	f.flushes++
	return f.flushErr
}

// seasonRecord is what a season row became once indexed: id, status and the
// unranked sort sentinel, nothing else.
func seasonRecord(id string) map[string]any {
	return map[string]any{"objectID": id, "id": id, "status": "confirmed", "rank_sort": float64(9999999)}
}

func animeRecord(id string) map[string]any {
	return map[string]any{"objectID": id, "title_en": "Frieren", "slug": "frieren", "type": "TV"}
}

func TestIsJunk(t *testing.T) {
	cases := []struct {
		name   string
		record map[string]any
		want   bool
	}{
		{"season row", seasonRecord("s-1"), true},
		{"full anime", animeRecord("a-1"), false},
		{"only an english title", map[string]any{"objectID": "a", "title_en": "X"}, false},
		{"only a japanese title", map[string]any{"objectID": "a", "title_jp": "X"}, false},
		{"only a romaji title", map[string]any{"objectID": "a", "title_romaji": "X"}, false},
		{"only a slug", map[string]any{"objectID": "a", "slug": "x"}, false},
		{"only a type", map[string]any{"objectID": "a", "type": "TV"}, false},
		{"empty strings count as absent", map[string]any{"objectID": "a", "title_en": "", "slug": "", "type": ""}, true},
		{"nulls count as absent", map[string]any{"objectID": "a", "title_en": nil, "type": nil}, true},
		{"bare objectID", map[string]any{"objectID": "a"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			equal(t, junk_purge.IsJunk(tc.record), tc.want)
		})
	}
}

func TestRun_AsksForTheAnimeFields(t *testing.T) {
	idx := &fakeIndex{}
	_, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{})
	noErr(t, err)
	got := append([]string(nil), idx.attributes...)
	want := append([]string(nil), junk_purge.AnimeFields...)
	sort.Strings(got)
	sort.Strings(want)
	equal(t, got, want)
}

func TestRun_DryRunReportsWithoutDeleting(t *testing.T) {
	idx := &fakeIndex{records: []map[string]any{animeRecord("a-1"), seasonRecord("s-2"), seasonRecord("s-1")}}

	res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{})

	noErr(t, err)
	equal(t, res.Scanned, 3)
	equal(t, res.Junk, []string{"s-1", "s-2"})
	equal(t, res.Deleted, 0)
	equal(t, len(idx.deleted), 0)
	equal(t, idx.flushes, 0)
}

func TestRun_ApplyDeletesOnlyJunkAndFlushes(t *testing.T) {
	idx := &fakeIndex{records: []map[string]any{animeRecord("a-1"), seasonRecord("s-1"), seasonRecord("s-2")}}

	res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true})

	noErr(t, err)
	equal(t, idx.deleted, []string{"s-1", "s-2"})
	equal(t, res.Deleted, 2)
	equal(t, idx.flushes, 1)
}

func TestRun_KeepsEmptyRecordsTheCatalogueKnows(t *testing.T) {
	idx := &fakeIndex{records: []map[string]any{seasonRecord("s-1"), seasonRecord("a-live")}}

	res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{
		Apply: true,
		Live:  map[string]struct{}{"a-live": {}},
	})

	noErr(t, err)
	equal(t, res.Junk, []string{"s-1"})
	equal(t, res.LiveButEmpty, []string{"a-live"})
	equal(t, idx.deleted, []string{"s-1"})
}

func TestRun_RefusesOverTheLimit(t *testing.T) {
	idx := &fakeIndex{records: []map[string]any{seasonRecord("s-1"), seasonRecord("s-2"), seasonRecord("s-3")}}

	res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true, MaxDelete: 2})

	noErr(t, err)
	equal(t, res.RefusedOverLimit, true)
	equal(t, len(res.Junk), 3)
	equal(t, len(idx.deleted), 0)
	equal(t, idx.flushes, 0)
}

func TestRun_ZeroLimitDisablesTheCheck(t *testing.T) {
	idx := &fakeIndex{records: []map[string]any{seasonRecord("s-1"), seasonRecord("s-2"), seasonRecord("s-3")}}

	res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true, MaxDelete: 0})

	noErr(t, err)
	equal(t, res.RefusedOverLimit, false)
	equal(t, res.Deleted, 3)
}

func TestRun_NothingToDoSkipsFlush(t *testing.T) {
	idx := &fakeIndex{records: []map[string]any{animeRecord("a-1")}}

	res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true})

	noErr(t, err)
	equal(t, len(res.Junk), 0)
	equal(t, idx.flushes, 0)
}

func TestRun_SkipsRecordsWithoutAnObjectID(t *testing.T) {
	idx := &fakeIndex{records: []map[string]any{{"status": "confirmed"}}}

	res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true})

	noErr(t, err)
	equal(t, len(res.Junk), 0)
	equal(t, len(idx.deleted), 0)
}

func TestRun_Errors(t *testing.T) {
	boom := errors.New("boom")

	t.Run("browse", func(t *testing.T) {
		idx := &fakeIndex{browseErr: boom}
		_, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true})
		isErr(t, err, boom)
	})
	t.Run("delete", func(t *testing.T) {
		idx := &fakeIndex{records: []map[string]any{seasonRecord("s-1")}, deleteErr: boom}
		res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true})
		isErr(t, err, boom)
		equal(t, res.Deleted, 0)
		equal(t, idx.flushes, 0)
	})
	t.Run("flush", func(t *testing.T) {
		idx := &fakeIndex{records: []map[string]any{seasonRecord("s-1")}, flushErr: boom}
		res, err := junk_purge.Run(context.Background(), idx, idx.flush, junk_purge.Options{Apply: true})
		isErr(t, err, boom)
		equal(t, res.Deleted, 0)
	})
}
