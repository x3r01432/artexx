package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/artex/internal/parallel"
	actool "github.com/Autumn-27/norma/tool"
)

func TestParallelToolsDisabledWhenUnconfigured(t *testing.T) {
	t.Setenv("PARALLEL_API_KEY", "")
	if got := parallelToolsFromEnv(); len(got) != 0 {
		t.Fatalf("expected 0 tools when PARALLEL_API_KEY is unset, got %d", len(got))
	}
}

func TestParallelToolsExecution(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") != "secret-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"search_id": "s1",
				"results":   []map[string]any{{"url": "https://nvd.nist.gov/vuln", "title": "NVD", "excerpts": []string{"CVE-2026-1111"}}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/extract":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"extract_id": "e1",
				"results":    []map[string]any{{"url": "https://example.com/docs", "title": "Docs", "excerpts": []string{"Admin API"}}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "r1", "status": "completed"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/runs/r1":
			_ = json.NewEncoder(w).Encode(map[string]any{"run_id": "r1", "status": "completed"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/runs/r1/result":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run":    map[string]any{"run_id": "r1", "status": "completed"},
				"output": map[string]any{"type": "text", "content": "Deep research summary"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/findall/ingest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"objective":        "Find subsidiaries",
				"entity_type":      "companies",
				"match_conditions": []map[string]any{{"name": "sub", "description": "Subsidiary"}},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/findall/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{"findall_id": "f1", "status": map[string]any{"status": "completed", "is_active": false}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/findall/runs/f1":
			_ = json.NewEncoder(w).Encode(map[string]any{"findall_id": "f1", "status": map[string]any{"status": "completed", "is_active": false}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/findall/runs/f1/result":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run":        map[string]any{"findall_id": "f1", "status": map[string]any{"status": "completed", "is_active": false}},
				"candidates": []map[string]any{{"candidate_id": "c1", "name": "SubCo", "url": "https://sub.example.com"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/monitors":
			_ = json.NewEncoder(w).Encode(map[string]any{"monitors": []map[string]any{{"monitor_id": "m1", "status": "active"}}})
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	tools := ParallelTools(parallel.Config{
		APIKey:       "secret-key",
		BaseURL:      srv.URL,
		PollInterval: 5 * time.Millisecond,
	})
	if len(tools) != 5 {
		t.Fatalf("expected 5 parallel tools, got %d", len(tools))
	}
	byName := make(map[string]actool.CoreTool, len(tools))
	for _, tl := range tools {
		byName[tl.Name()] = tl
	}

	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"parallel_search", `{"search_queries":["CVE-2026-1111"]}`, "CVE-2026-1111"},
		{"parallel_extract", `{"urls":["https://example.com/docs"]}`, "Admin API"},
		{"parallel_research", `{"input":"Research target stack","processor":"lite"}`, "Deep research summary"},
		{"parallel_findall", `{"objective":"Find subsidiaries"}`, "https://sub.example.com"},
		{"parallel_monitor", `{"action":"list"}`, "m1"},
	}
	for _, tc := range cases {
		res, err := byName[tc.name].Call(context.Background(), json.RawMessage(tc.input), nil)
		if err != nil {
			t.Fatalf("%s Call error: %v", tc.name, err)
		}
		var text strings.Builder
		for _, b := range res.Content {
			text.WriteString(b.Text)
		}
		if res.IsError || !strings.Contains(text.String(), tc.want) {
			t.Fatalf("%s result = (err=%v) %s, want substring %q", tc.name, res.IsError, text.String(), tc.want)
		}
	}
}
