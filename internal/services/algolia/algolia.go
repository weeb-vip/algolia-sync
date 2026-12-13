package algolia

import (
	"context"
	"github.com/algolia/algoliasearch-client-go/v3/algolia/opt"
	"github.com/algolia/algoliasearch-client-go/v3/algolia/search"
	"github.com/weeb-vip/algolia-sync/config"
	"github.com/weeb-vip/algolia-sync/internal/logger"
	"go.uber.org/zap"
	"io"
	"time"
)

type AlgoliaService[T any] interface {
	AddToIndex(ctx context.Context, object T) (res search.GroupBatchRes, err error)
	DeleteFromIndex(ctx context.Context, objectID string) error
	// UpdateTags replaces one record's tags and tag_slugs and nothing else.
	// It never creates a record: see TagsUpdate.
	UpdateTags(ctx context.Context, update TagsUpdate) error
	Flush(ctx context.Context) (res search.GroupBatchRes, err error)
	// AllObjectIDs walks the whole index. Used by reconcile to find records
	// whose source row is gone.
	AllObjectIDs(ctx context.Context) (map[string]struct{}, error)
	// AllRecords walks the whole index returning only the named attributes
	// (objectID always included). Used by purge-junk to find records that are
	// not anime at all.
	AllRecords(ctx context.Context, attributes ...string) ([]map[string]any, error)
	ApplySettings(ctx context.Context) error
	ApplyWorkSettings(ctx context.Context) error
	ReplaceLiveIndex(ctx context.Context, sourceIndex string) error
}

type AlgoliaServiceImpl[T any] struct {
	AlgoliaSearch *search.Client
	Index         *search.Index
	// The v3 client's Index has no accessor for its own name, and both the
	// settings and swap calls need it.
	IndexName   string
	AddBatch    []T
	DeleteBatch []string
	TagsBatch   []TagsUpdate
}

// TagsUpdate is a partial update of a record's tags.
//
// Sent with createIfNotExists=false. The message behind it carries only an id
// and the tags, so a record created from it would be an anime with no title,
// slug or image -- a search hit that renders as a blank card and links
// nowhere. A title not indexed yet loses nothing by being skipped: anime-sync
// reads its tags when it publishes the full document, which is after any tag
// change that was skipped here.
//
// Both lists marshal as [] rather than null when empty, so clearing a title's
// last tag leaves the attribute an empty list -- the type it has everywhere
// else, and what the frontend's tags.slice() expects -- rather than null.
type TagsUpdate struct {
	ObjectID string   `json:"objectID"`
	Tags     []string `json:"tags"`
	TagSlugs []string `json:"tag_slugs"`
}

// NewTagsUpdate builds a TagsUpdate with non-nil lists.
func NewTagsUpdate(objectID string, tags, slugs []string) TagsUpdate {
	if tags == nil {
		tags = []string{}
	}
	if slugs == nil {
		slugs = []string{}
	}
	return TagsUpdate{ObjectID: objectID, Tags: tags, TagSlugs: slugs}
}

func AutoFlush[T any](ctx context.Context, service AlgoliaService[T]) {
	log := logger.FromCtx(ctx)
	_, err := service.Flush(ctx)
	if err != nil {
		log.Error(err.Error())
	}
}

func NewAlgoliaService[T any](ctx context.Context, algoliaCfg config.AlgoliaConfig) AlgoliaService[T] {
	client := search.NewClient(algoliaCfg.AppID, algoliaCfg.APIKey)
	service := &AlgoliaServiceImpl[T]{
		AlgoliaSearch: client,
		Index:         client.InitIndex(algoliaCfg.Index),
		IndexName:     algoliaCfg.Index,
		AddBatch:      make([]T, 0),
		DeleteBatch:   make([]string, 0),
		TagsBatch:     make([]TagsUpdate, 0),
	}
	timeout := time.Duration(algoliaCfg.FlushTimeout) * time.Second
	// start autoflush which runs ever 5 minutes
	go func() {
		for {
			AutoFlush[T](ctx, service)
			<-time.After(timeout)
		}
	}()

	return service
}

func NewAlgoliaServiceWithoutTimer[T any](ctx context.Context, algoliaCfg config.AlgoliaConfig) AlgoliaService[T] {
	client := search.NewClient(algoliaCfg.AppID, algoliaCfg.APIKey)
	service := &AlgoliaServiceImpl[T]{
		AlgoliaSearch: client,
		Index:         client.InitIndex(algoliaCfg.Index),
		IndexName:     algoliaCfg.Index,
		AddBatch:      make([]T, 0),
		DeleteBatch:   make([]string, 0),
		TagsBatch:     make([]TagsUpdate, 0),
	}
	// No timer-based auto flush for cron job usage
	return service
}

func (a *AlgoliaServiceImpl[T]) AddToIndex(ctx context.Context, object T) (res search.GroupBatchRes, err error) {
	log := logger.FromCtx(ctx)
	log.Info("adding to batch...")
	a.AddBatch = append(a.AddBatch, object)
	if len(a.AddBatch) >= 1000 {
		log.Info("Adding to algolia...")
		res, err = a.Index.SaveObjects(a.AddBatch)
		if err != nil {
			return res, err
		}
		a.AddBatch = make([]T, 0)
	}

	return res, err
}

// DeleteFromIndex removes a record. Batched like adds, because a reconcile
// run can produce thousands of deletions at once and one HTTP call each would
// be both slow and a good way to hit the rate limit.
func (a *AlgoliaServiceImpl[T]) DeleteFromIndex(ctx context.Context, objectID string) error {
	log := logger.FromCtx(ctx)
	a.DeleteBatch = append(a.DeleteBatch, objectID)
	if len(a.DeleteBatch) >= 1000 {
		log.Info("deleting batch from algolia", zap.Int("batchSize", len(a.DeleteBatch)))
		if _, err := a.Index.DeleteObjects(a.DeleteBatch); err != nil {
			return err
		}
		a.DeleteBatch = make([]string, 0)
	}
	return nil
}

// UpdateTags queues a partial tags update, batched like adds and deletes: a
// re-push after switching tag sources touches every record in the index.
func (a *AlgoliaServiceImpl[T]) UpdateTags(ctx context.Context, update TagsUpdate) error {
	log := logger.FromCtx(ctx)
	a.TagsBatch = append(a.TagsBatch, update)
	if len(a.TagsBatch) >= 1000 {
		log.Info("updating tags in algolia", zap.Int("batchSize", len(a.TagsBatch)))
		if err := a.flushTags(); err != nil {
			return err
		}
	}
	return nil
}

func (a *AlgoliaServiceImpl[T]) flushTags() error {
	if _, err := a.Index.PartialUpdateObjects(a.TagsBatch, opt.CreateIfNotExists(false)); err != nil {
		return err
	}
	a.TagsBatch = make([]TagsUpdate, 0)
	return nil
}

// AllObjectIDs pages through the entire index. Only objectID is requested, so
// walking ~30,000 records stays cheap.
func (a *AlgoliaServiceImpl[T]) AllObjectIDs(ctx context.Context) (map[string]struct{}, error) {
	ids := make(map[string]struct{})
	it, err := a.Index.BrowseObjects(opt.AttributesToRetrieve("objectID"))
	if err != nil {
		return nil, err
	}
	for {
		var rec struct {
			ObjectID string `json:"objectID"`
		}
		_, err := it.Next(&rec)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if rec.ObjectID != "" {
			ids[rec.ObjectID] = struct{}{}
		}
	}
	return ids, nil
}

// AllRecords pages through the entire index like AllObjectIDs, but returns the
// requested attributes too, so a caller can judge what a record is rather than
// only that it exists.
func (a *AlgoliaServiceImpl[T]) AllRecords(ctx context.Context, attributes ...string) ([]map[string]any, error) {
	retrieve := append([]string{"objectID"}, attributes...)
	it, err := a.Index.BrowseObjects(opt.AttributesToRetrieve(retrieve...))
	if err != nil {
		return nil, err
	}
	records := make([]map[string]any, 0)
	for {
		rec := map[string]any{}
		_, err := it.Next(&rec)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		records = append(records, rec)
	}
	return records, nil
}

// ApplySettings makes the index's behaviour explicit rather than inherited
// from whatever was clicked in the dashboard.
//
// The important line is searchableAttributes: description is deliberately NOT
// in it. A synopsis is a thousand characters of prose, and indexing it means a
// plot summary mentioning "Tokyo" competes with an anime actually called Tokyo
// something. It is still stored and returned for display, just not matched on.
//
// Ordered attributes matter: Algolia treats earlier entries as more important,
// so a title hit outranks a studio hit.
func (a *AlgoliaServiceImpl[T]) ApplySettings(ctx context.Context) error {
	log := logger.FromCtx(ctx)
	log.Info("applying index settings", zap.String("index", a.IndexName))

	_, err := a.Index.SetSettings(search.Settings{
		SearchableAttributes: opt.SearchableAttributes(
			"title_en,title_jp,title_romaji,title_synonyms",
			"studios",
			"tags",
		),
		AttributesForFaceting: opt.AttributesForFaceting(
			"searchable(tags)",
			"searchable(studios)",
			"type",
			"status",
			"year",
			// filterOnly: never shown as a facet, but usable in filters, which
			// is what the reconcile and any id-based lookup need.
			"filterOnly(id)",
			"filterOnly(slug)",
			// The stable way to filter by tag: a slug survives the tag being
			// renamed, a display name does not. Filter-only because the
			// facet a reader sees is the names in tags.
			"filterOnly(tag_slugs)",
		),
		// Ties on text relevance fall back to how well known the anime is.
		// rank_sort is MyAnimeList's position where lower is better, with
		// unranked entries carrying a sentinel so they sort last. Sorting on
		// `ranking` directly does the opposite: an omitted attribute scores
		// better than any real value, so every unranked anime won.
		CustomRanking: opt.CustomRanking("asc(rank_sort)"),
		// Returned but never matched on.
		AttributesToRetrieve: opt.AttributesToRetrieve("*"),
	})
	return err
}

// ApplyWorkSettings is ApplySettings for the works index.
//
// A second method rather than a parameter because the two indices are
// configured, not computed: each one's attributes are a decision about how that
// search should behave, and writing them out is what makes those decisions
// reviewable. Calling the anime version against the works index would set
// searchable attributes -- studios -- that no work has.
//
// The differences from the anime settings are the fields themselves. Authors
// are searchable because people look a manga up by its author far more often
// than they look an anime up by its studio. Serialization is a facet rather
// than a search field: "Shounen Jump" is a useful filter and a poor query.
// Synopsis stays out of searchableAttributes for the same reason it does on
// anime -- matching body text makes every result look plausible and ranks them
// by coincidence.
//
// Tags are here now that works carry them. Works used to have none -- the
// scraper's genres column is anime-only -- so declaring the attribute would
// have been a facet nothing populated. The normalised tags from media_tag
// cover works as well, so they are searchable and faceted the same way as on
// the anime index: after the titles and authors, because a tag hit is weaker
// evidence than a name hit.
func (a *AlgoliaServiceImpl[T]) ApplyWorkSettings(ctx context.Context) error {
	log := logger.FromCtx(ctx)
	log.Info("applying work index settings", zap.String("index", a.IndexName))

	_, err := a.Index.SetSettings(search.Settings{
		SearchableAttributes: opt.SearchableAttributes(
			"title_en,title_jp,title_synonyms",
			"authors",
			"tags",
		),
		AttributesForFaceting: opt.AttributesForFaceting(
			"searchable(authors)",
			"searchable(tags)",
			"searchable(serialization)",
			"type",
			"status",
			"demographic",
			"year",
			// filterOnly: never shown as a facet, but usable in filters, which
			// is what an id or slug lookup needs.
			"filterOnly(id)",
			"filterOnly(slug)",
			"filterOnly(tag_slugs)",
		),
		// Ties on text relevance fall back to how well known the work is.
		// rank_sort carries a sentinel for unranked entries so they sort last;
		// sorting on `ranking` directly does the reverse, because an omitted
		// attribute scores better than any real value. That matters more here
		// than on anime: most of MyAnimeList's manga have no ranking at all.
		CustomRanking: opt.CustomRanking("asc(rank_sort)"),
		// Returned but never matched on.
		AttributesToRetrieve: opt.AttributesToRetrieve("*"),
	})

	return err
}

// ReplaceLiveIndex atomically moves sourceIndex over this one.
//
// Algolia's MoveIndex is a swap, not a copy-then-delete, so searches never
// observe a half-populated index. That is what makes a breaking field rename
// safe: the new index is built and verified in full first, and only then does
// anything start reading it.
func (a *AlgoliaServiceImpl[T]) ReplaceLiveIndex(ctx context.Context, sourceIndex string) error {
	log := logger.FromCtx(ctx)
	log.Info("swapping index into place",
		zap.String("from", sourceIndex), zap.String("to", a.IndexName))

	res, err := a.AlgoliaSearch.MoveIndex(sourceIndex, a.IndexName)
	if err != nil {
		return err
	}
	return res.Wait()
}

func (a *AlgoliaServiceImpl[T]) Flush(ctx context.Context) (res search.GroupBatchRes, err error) {
	log := logger.FromCtx(ctx)
	if len(a.AddBatch) > 0 {
		log.With(zap.Int("batchSize", len(a.AddBatch))).Info("Flushing algolia...")
		res, err = a.Index.SaveObjects(a.AddBatch)
		if err != nil {
			return res, err
		}
		a.AddBatch = make([]T, 0)
	}
	if len(a.DeleteBatch) > 0 {
		log.With(zap.Int("batchSize", len(a.DeleteBatch))).Info("Flushing algolia deletes...")
		if _, err := a.Index.DeleteObjects(a.DeleteBatch); err != nil {
			return res, err
		}
		a.DeleteBatch = make([]string, 0)
	}
	if len(a.TagsBatch) > 0 {
		log.With(zap.Int("batchSize", len(a.TagsBatch))).Info("Flushing algolia tag updates...")
		if err := a.flushTags(); err != nil {
			return res, err
		}
	}
	return res, err
}
