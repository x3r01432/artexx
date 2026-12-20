package enrich

import (
	"context"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/internal/parallel"
)

// ParallelDomainContext holds passive web intelligence gathered for a domain via Parallel Search.
type ParallelDomainContext struct {
	Domain   string                 `json:"domain"`
	SearchID string                 `json:"search_id,omitempty"`
	Sources  []ParallelSourceRecord `json:"sources,omitempty"`
}

// ParallelSourceRecord is a compact, LLM-safe web reference attached to an asset.
type ParallelSourceRecord struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Excerpt string `json:"excerpt,omitempty"`
}

// EnrichDomainWithParallel performs an optional, passive Parallel Search lookup for
// public organization, technology stack, and security advisory context on a domain.
// Returns (nil, nil) if client is nil or domain is empty so callers can invoke it safely.
func EnrichDomainWithParallel(ctx context.Context, client *parallel.Client, domain string) (*ParallelDomainContext, error) {
	domain = strings.TrimSpace(strings.ToLower(domain))
	if client == nil || domain == "" {
		return nil, nil
	}
	resp, err := client.Search(ctx, parallel.SearchRequest{
		Objective: fmt.Sprintf("Identify the owning organization, public services, documentation, and any public security advisories associated with %s.", domain),
		SearchQueries: []string{
			domain,
			domain + " security advisory OR documentation",
		},
		AdvancedSettings: &parallel.SearchAdvancedSettings{
			MaxResults: 5,
			ExcerptSettings: &parallel.ExcerptSettings{
				MaxCharsPerResult: 600,
			},
		},
	})
	if err != nil {
		return nil, err
	}
	out := &ParallelDomainContext{
		Domain:   domain,
		SearchID: resp.SearchID,
		Sources:  make([]ParallelSourceRecord, 0, len(resp.Results)),
	}
	for _, r := range resp.Results {
		var excerpt string
		if len(r.Excerpts) > 0 {
			excerpt = parallel.TruncateText(strings.TrimSpace(r.Excerpts[0]), 600)
		}
		out.Sources = append(out.Sources, ParallelSourceRecord{
			Title:   r.Title,
			URL:     r.URL,
			Excerpt: excerpt,
		})
	}
	return out, nil
}
