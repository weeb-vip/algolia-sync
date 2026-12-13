package redis_processor

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/algolia/algoliasearch-client-go/v3/algolia/search"
	"github.com/weeb-vip/algolia-sync/internal/logger"
	"github.com/weeb-vip/algolia-sync/internal/services/algolia"
)

func list(v ...string) *[]string { return &v }

// Without normalised tags the document must be exactly what it was before
// they existed: tags from genres and no tag_slugs key at all.
func TestGenresOnlyDocumentIsUnchanged(t *testing.T) {
	s := Schema{Id: "a", TitleEn: str("X"), Genres: str(`["Action"," Drama "]`)}

	got, err := json.Marshal(s.ToDocument())
	if err != nil {
		t.Fatal(err)
	}

	want := `{"objectID":"a","id":"a","title_en":"X","tags":["Action","Drama"],"rank_sort":9999999}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestNormalisedTagsReplaceGenres(t *testing.T) {
	s := Schema{
		Id:       "a",
		Genres:   str(`["Action"]`),
		Tags:     list("Time Travel", " Isekai "),
		TagSlugs: list("time-travel", "isekai"),
	}

	doc := s.ToDocument()

	if !reflect.DeepEqual(doc.Tags, []string{"Time Travel", "Isekai"}) {
		t.Errorf("tags: %v", doc.Tags)
	}
	if !reflect.DeepEqual(doc.TagSlugs, []string{"time-travel", "isekai"}) {
		t.Errorf("tag_slugs: %v", doc.TagSlugs)
	}
}

// An empty list means the title has no tags. Falling back to genres would put
// MyAnimeList's names back on a title media_tag says has none.
func TestAnEmptyTagListDoesNotFallBackToGenres(t *testing.T) {
	s := Schema{Id: "a", Genres: str(`["Action"]`), Tags: list(), TagSlugs: list()}

	doc := s.ToDocument()

	if doc.Tags != nil || doc.TagSlugs != nil {
		t.Errorf("want no tags, got %v / %v", doc.Tags, doc.TagSlugs)
	}
}

func TestTheQueuedRecordOnlyGainsTagKeysWhenItHasTags(t *testing.T) {
	plain, _ := json.Marshal(Schema{Id: "a"})
	var keys map[string]any
	_ = json.Unmarshal(plain, &keys)
	if _, ok := keys["tags"]; ok {
		t.Errorf("a record without tags should not carry the key: %s", plain)
	}

	var s Schema
	if err := json.Unmarshal([]byte(`{"id":"a","tags":[],"tag_slugs":[]}`), &s); err != nil {
		t.Fatal(err)
	}
	if s.Tags == nil || len(*s.Tags) != 0 {
		t.Errorf("an empty list must survive the round trip as present-but-empty, got %v", s.Tags)
	}
}

func TestToTagsUpdateSendsEmptyListsNotNull(t *testing.T) {
	update := (&Schema{Id: "a", Tags: list()}).ToTagsUpdate()

	got, _ := json.Marshal(update)
	if string(got) != `{"objectID":"a","tags":[],"tag_slugs":[]}` {
		t.Errorf("got %s", got)
	}
}

type fakeIndex struct {
	added   []AnimeDocument
	deleted []string
	tags    []algolia.TagsUpdate
	failAdd bool
}

func (f *fakeIndex) AddToIndex(_ context.Context, doc AnimeDocument) (search.GroupBatchRes, error) {
	if f.failAdd {
		return search.GroupBatchRes{}, context.DeadlineExceeded
	}
	f.added = append(f.added, doc)
	return search.GroupBatchRes{}, nil
}
func (f *fakeIndex) DeleteFromIndex(_ context.Context, id string) error {
	f.deleted = append(f.deleted, id)
	return nil
}
func (f *fakeIndex) UpdateTags(_ context.Context, u algolia.TagsUpdate) error {
	f.tags = append(f.tags, u)
	return nil
}
func (f *fakeIndex) Flush(context.Context) (search.GroupBatchRes, error) {
	return search.GroupBatchRes{}, nil
}
func (f *fakeIndex) AllObjectIDs(context.Context) (map[string]struct{}, error)       { return nil, nil }
func (f *fakeIndex) AllRecords(context.Context, ...string) ([]map[string]any, error) { return nil, nil }
func (f *fakeIndex) ApplySettings(context.Context) error                             { return nil }
func (f *fakeIndex) ApplyWorkSettings(context.Context) error                         { return nil }
func (f *fakeIndex) ReplaceLiveIndex(context.Context, string) error                  { return nil }

func shipCtx() context.Context { return logger.WithCtx(context.Background(), logger.Get()) }

func TestShipFoldsATagChangeIntoTheQueuedDocument(t *testing.T) {
	index := &fakeIndex{}

	result := Ship(shipCtx(), index, []QueuedItem{
		{Action: CreateAction, Data: Schema{Id: "a", TitleEn: str("X"), Tags: list("Old")}},
		{Action: TagsAction, Data: Schema{Id: "a", Tags: list("New"), TagSlugs: list("new")}},
		{Action: TagsAction, Data: Schema{Id: "b", Tags: list("B"), TagSlugs: list("b")}},
		{Action: DeleteAction, Data: Schema{Id: "c"}},
	})

	if result.Succeeded != 3 || result.Failed != 0 || result.Total != 3 {
		t.Errorf("result %+v", result)
	}
	if len(index.added) != 1 || !reflect.DeepEqual(index.added[0].Tags, []string{"New"}) ||
		index.added[0].TitleEn == nil {
		t.Errorf("want one whole document with the newer tags, got %+v", index.added)
	}
	if len(index.tags) != 1 || index.tags[0].ObjectID != "b" {
		t.Errorf("want a partial update for b only, got %+v", index.tags)
	}
	if !reflect.DeepEqual(index.deleted, []string{"c"}) {
		t.Errorf("deleted %v", index.deleted)
	}
}

func TestShipCountsUnknownActionsAndFailuresAsFailed(t *testing.T) {
	index := &fakeIndex{failAdd: true}

	result := Ship(shipCtx(), index, []QueuedItem{
		{Action: "bogus", Data: Schema{Id: "a"}},
		{Action: UpdateAction, Data: Schema{Id: "b"}},
	})

	if result.Failed != 2 || result.Succeeded != 0 {
		t.Errorf("result %+v", result)
	}
}
