package enrich

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Autumn-27/artex/internal/parallel"
)

func TestEnrichDomainWithParallel(t *testing.T) {
	if got, err := EnrichDomainWithParallel(context.Background(), nil, "example.com"); got != nil || err != nil {
		t.Fatalf("expected nil, nil when client is nil; got %+v, %v", got, err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/search" {
			t.Fatalf("unexpected path %s", r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"search_id": "search_dom_1",
			"results": []map[string]any{
				{
					"url":      "https://example.com/security",
					"title":    "Example Security",
					"excerpts": []string{"Official security policy for example.com."},
				},
			},
		})
	}))
	defer srv.Close()

	c, err := parallel.NewClient(parallel.Config{APIKey: "k", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctxData, err := EnrichDomainWithParallel(context.Background(), c, "EXAMPLE.COM")
	if err != nil {
		t.Fatalf("EnrichDomainWithParallel: %v", err)
	}
	if ctxData.Domain != "example.com" || len(ctxData.Sources) != 1 || ctxData.Sources[0].Title != "Example Security" {
		t.Fatalf("unexpected enrichment result: %+v", ctxData)
	}
}
