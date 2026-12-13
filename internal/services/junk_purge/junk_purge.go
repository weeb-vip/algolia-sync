// Package junk_purge finds and removes records in the anime index that are not
// anime at all.
//
// anime-sync's season consumer used to publish every anime_seasons row onto the
// algolia-sync subject, the same one anime documents travel on. The consumer
// cannot tell the two apart -- both carry an "id" -- so a season row was queued
// as an anime and indexed as one: keyed by the season's own id, holding nothing
// but id, status and the unranked rank_sort sentinel. No title, no slug, no
// type. Such a record matches empty-query and filter-only searches and links
// to an anime that does not exist.
//
// reconcile has been removing them as a side effect, because a season id is
// never in the catalogue. This is the targeted version: it judges a record by
// its content, so it finds junk whatever its source, and it refuses to touch
// anything the catalogue knows about even if the record looks empty, because
// deleting a real anime would hide it until its next update.
package junk_purge

import (
	"context"
	"sort"
)

// AnimeFields are the attributes every real anime document carries at least
// one of. A record with none of them cannot be shown or linked to.
var AnimeFields = []string{"title_en", "title_jp", "title_romaji", "slug", "type"}

// Index is the part of the Algolia service a purge needs.
type Index interface {
	AllRecords(ctx context.Context, attributes ...string) ([]map[string]any, error)
	DeleteFromIndex(ctx context.Context, objectID string) error
}

// Flusher sends any deletes still batched. Separate from Index so a caller can
// pass the service's Flush, whose return type carries Algolia's response.
type Flusher func(ctx context.Context) error

// Options control a run.
type Options struct {
	// Apply deletes the junk. Without it a run only reports.
	Apply bool
	// MaxDelete refuses to delete more than this many records in one run.
	// Zero disables the check.
	MaxDelete int
	// Live is the set of ids the catalogue holds. A junk-looking record whose
	// id is in it is reported, never deleted. Nil means no catalogue check.
	Live map[string]struct{}
}

// Result is what a run found and did.
type Result struct {
	Scanned int
	// Junk is every record lacking all of AnimeFields that is safe to delete,
	// sorted.
	Junk []string
	// LiveButEmpty are records that look like junk but whose id the catalogue
	// knows. They want re-pushing, not deleting.
	LiveButEmpty []string
	Deleted      int
	// RefusedOverLimit is set when Junk exceeded MaxDelete and nothing was
	// deleted.
	RefusedOverLimit bool
}

// IsJunk reports whether a record carries none of the fields an anime has.
// A field holding an empty string or null counts as absent.
func IsJunk(record map[string]any) bool {
	for _, field := range AnimeFields {
		v, ok := record[field]
		if !ok || v == nil {
			continue
		}
		if s, isString := v.(string); isString && s == "" {
			continue
		}
		return false
	}
	return true
}

// Run scans the index and, with Apply, deletes the junk it finds.
func Run(ctx context.Context, index Index, flush Flusher, opts Options) (Result, error) {
	records, err := index.AllRecords(ctx, AnimeFields...)
	if err != nil {
		return Result{}, err
	}

	res := Result{Scanned: len(records), Junk: []string{}, LiveButEmpty: []string{}}
	for _, rec := range records {
		if !IsJunk(rec) {
			continue
		}
		id, _ := rec["objectID"].(string)
		if id == "" {
			continue
		}
		if _, live := opts.Live[id]; live {
			res.LiveButEmpty = append(res.LiveButEmpty, id)
			continue
		}
		res.Junk = append(res.Junk, id)
	}
	sort.Strings(res.Junk)
	sort.Strings(res.LiveButEmpty)

	if len(res.Junk) == 0 || !opts.Apply {
		return res, nil
	}

	// A run that wants to delete an implausible number of records is more
	// likely to be misreading the index than to have found that much junk.
	if opts.MaxDelete > 0 && len(res.Junk) > opts.MaxDelete {
		res.RefusedOverLimit = true
		return res, nil
	}

	for _, id := range res.Junk {
		if err := index.DeleteFromIndex(ctx, id); err != nil {
			return res, err
		}
	}
	if err := flush(ctx); err != nil {
		return res, err
	}
	res.Deleted = len(res.Junk)
	return res, nil
}
