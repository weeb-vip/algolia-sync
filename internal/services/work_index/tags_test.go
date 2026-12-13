package work_index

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

func TestAWorkWithoutTagsIndexesAsBefore(t *testing.T) {
	got, _ := json.Marshal((&Schema{Id: "w", Type: "MANGA"}).ToDocument())

	want := `{"objectID":"w","id":"w","type":"MANGA","rank_sort":9999999}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestAWorkCarriesItsNormalisedTags(t *testing.T) {
	doc := (&Schema{Id: "w", Tags: list("Romance", " "), TagSlugs: list("romance")}).ToDocument()

	if !reflect.DeepEqual(doc.Tags, []string{"Romance"}) || !reflect.DeepEqual(doc.TagSlugs, []string{"romance"}) {
		t.Errorf("got %v / %v", doc.Tags, doc.TagSlugs)
	}
}

type fakeIndex struct {
	added []WorkDocument
	tags  []algolia.TagsUpdate
}

func (f *fakeIndex) AddToIndex(_ context.Context, doc WorkDocument) (search.GroupBatchRes, error) {
	f.added = append(f.added, doc)
	return search.GroupBatchRes{}, nil
}
func (f *fakeIndex) DeleteFromIndex(context.Context, string) error { return nil }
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

func TestShipSendsTagChangesAsPartialUpdates(t *testing.T) {
	index := &fakeIndex{}
	ctx := logger.WithCtx(context.Background(), logger.Get())

	result := Ship(ctx, index, []QueuedItem{
		{Action: TagsAction, Data: Schema{Id: "a", Tags: list("Old")}},
		{Action: UpdateAction, Data: Schema{Id: "a", Type: "MANGA", Tags: list("New")}},
		{Action: TagsAction, Data: Schema{Id: "b", Tags: list(), TagSlugs: list()}},
	})

	if result.Failed != 0 || result.Total != 2 {
		t.Errorf("result %+v", result)
	}
	if len(index.added) != 1 || !reflect.DeepEqual(index.added[0].Tags, []string{"New"}) {
		t.Errorf("the later document should win over the earlier tags: %+v", index.added)
	}
	if len(index.tags) != 1 || index.tags[0].ObjectID != "b" || index.tags[0].Tags == nil {
		t.Errorf("want b cleared with an empty list, got %+v", index.tags)
	}
}
