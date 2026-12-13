package pending

import (
	"reflect"
	"testing"
)

type item struct {
	id, action string
	tags       []string
}

var fold = Fold[item]{
	ID:     func(i item) string { return i.id },
	Action: func(i item) string { return i.action },
	WithTags: func(doc, tags item) item {
		doc.tags = tags.tags
		return doc
	},
}

func TestTagsAfterADocumentAreMergedIntoIt(t *testing.T) {
	got := fold.Collapse([]item{
		{id: "a", action: "create", tags: []string{"old"}},
		{id: "a", action: "tags", tags: []string{"new"}},
	})

	want := []item{{id: "a", action: "create", tags: []string{"new"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// The document was read after the tag change, so it already holds the newer
// tags; applying the older update over it would regress them.
func TestADocumentAfterTagsReplacesThem(t *testing.T) {
	got := fold.Collapse([]item{
		{id: "a", action: "tags", tags: []string{"older"}},
		{id: "a", action: "update", tags: []string{"newer"}},
	})

	want := []item{{id: "a", action: "update", tags: []string{"newer"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestTagsAfterADeleteAreDropped(t *testing.T) {
	got := fold.Collapse([]item{
		{id: "a", action: "delete"},
		{id: "a", action: "tags", tags: []string{"x"}},
	})

	want := []item{{id: "a", action: "delete"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A retag is several link events in a row, each publishing the title's tags
// as they stand: only the last matters.
func TestABurstOfTagUpdatesIsOneWrite(t *testing.T) {
	got := fold.Collapse([]item{
		{id: "a", action: "tags", tags: []string{"1"}},
		{id: "b", action: "tags", tags: []string{"b"}},
		{id: "a", action: "tags", tags: []string{"1", "2"}},
		{id: "a", action: "tags", tags: []string{"2"}},
	})

	want := []item{
		{id: "a", action: "tags", tags: []string{"2"}},
		{id: "b", action: "tags", tags: []string{"b"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// Previously both went out, adds before deletes, so a title deleted and then
// re-created inside one sync window ended up deleted.
func TestTheLastWholeOperationWins(t *testing.T) {
	got := fold.Collapse([]item{
		{id: "a", action: "create", tags: []string{"1"}},
		{id: "a", action: "delete"},
		{id: "a", action: "create", tags: []string{"2"}},
	})

	want := []item{{id: "a", action: "create", tags: []string{"2"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestUnknownActionsPassThroughUnmerged(t *testing.T) {
	got := fold.Collapse([]item{
		{id: "a", action: "bogus"},
		{id: "a", action: "create"},
		{id: "a", action: "bogus"},
	})

	want := []item{{id: "a", action: "bogus"}, {id: "a", action: "create"}, {id: "a", action: "bogus"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestRecordsKeepTheirFirstPosition(t *testing.T) {
	got := fold.Collapse([]item{
		{id: "b", action: "create"},
		{id: "a", action: "create"},
		{id: "b", action: "update"},
	})

	if len(got) != 2 || got[0].id != "b" || got[0].action != "update" || got[1].id != "a" {
		t.Errorf("got %+v", got)
	}
}
