package algolia

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/algolia/algoliasearch-client-go/v3/algolia/search"
)

// pagedBrowse answers Algolia browse requests from fixed pages, following the
// cursor the way the real API does, and records what each request asked for.
type pagedBrowse struct {
	pages    [][]map[string]any
	requests []map[string]any
}

func (p *pagedBrowse) Request(req *http.Request) (*http.Response, error) {
	body := map[string]any{}
	if req.Body != nil {
		raw, _ := io.ReadAll(req.Body)
		_ = json.Unmarshal(raw, &body)
	}
	p.requests = append(p.requests, body)

	page := 0
	if c, ok := body["cursor"].(string); ok && c != "" {
		page = int(c[0] - '0')
	}
	resp := map[string]any{"hits": p.pages[page]}
	if page+1 < len(p.pages) {
		resp["cursor"] = string(rune('0' + page + 1))
	}
	out, _ := json.Marshal(resp)
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader(out)),
		Header:     http.Header{"Content-Type": []string{"application/json"}},
	}, nil
}

func TestAllRecords_WalksEveryPageAndAsksForTheAttributes(t *testing.T) {
	requester := &pagedBrowse{pages: [][]map[string]any{
		{{"objectID": "a-1", "title_en": "Frieren"}, {"objectID": "s-1"}},
		{{"objectID": "a-2", "type": "TV"}},
	}}
	client := search.NewClientWithConfig(search.Configuration{
		AppID:     "app",
		APIKey:    "key",
		Hosts:     []string{"algolia.invalid"},
		Requester: requester,
	})
	svc := &AlgoliaServiceImpl[map[string]any]{Index: client.InitIndex("anime"), IndexName: "anime"}

	records, err := svc.AllRecords(context.Background(), "title_en", "type")
	if err != nil {
		t.Fatalf("AllRecords: %v", err)
	}

	var ids []string
	for _, r := range records {
		ids = append(ids, r["objectID"].(string))
	}
	if strings.Join(ids, ",") != "a-1,s-1,a-2" {
		t.Fatalf("ids = %v", ids)
	}
	if records[0]["title_en"] != "Frieren" || records[2]["type"] != "TV" {
		t.Fatalf("attributes not decoded: %v", records)
	}
	if _, leaked := records[1]["title_en"]; leaked {
		t.Fatalf("records share a map: %v", records[1])
	}

	params, _ := requester.requests[0]["params"].(string)
	for _, want := range []string{"objectID", "title_en", "type"} {
		if !strings.Contains(params, want) {
			t.Fatalf("browse params %q do not ask for %s", params, want)
		}
	}
}
