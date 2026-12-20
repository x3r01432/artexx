package parallel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSearchV1Contract(t *testing.T) {
	var gotKey string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/search" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		gotKey = r.Header.Get("x-api-key")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"search_id": "search_123",
			"results": []map[string]any{
				{
					"url":      "https://example.com/advisory",
					"title":    "Example Advisory",
					"excerpts": []string{"CVE-2026-0001 affects ExampleApp < 2.1"},
				},
			},
		})
	}))
	defer srv.Close()

	c, err := NewClient(Config{APIKey: "test-key", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	resp, err := c.Search(context.Background(), SearchRequest{
		Objective:     "Find advisories for ExampleApp",
		SearchQueries: []string{"ExampleApp CVE"},
		AdvancedSettings: &SearchAdvancedSettings{
			MaxResults: 5,
			SourcePolicy: &SourcePolicy{
				IncludeDomains: []string{"example.com"},
			},
		},
	})
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if gotKey != "test-key" {
		t.Fatalf("x-api-key = %q, want test-key", gotKey)
	}
	if _, hasTopLevel := gotBody["max_results"]; hasTopLevel {
		t.Fatalf("max_results must be nested in advanced_settings, got top-level")
	}
	adv, ok := gotBody["advanced_settings"].(map[string]any)
	if !ok || adv["max_results"].(float64) != 5 {
		t.Fatalf("advanced_settings = %#v, want max_results=5", gotBody["advanced_settings"])
	}
	if resp.SearchID != "search_123" || len(resp.Results) != 1 || resp.Results[0].Title != "Example Advisory" {
		t.Fatalf("unexpected response: %+v", resp)
	}
}

func TestExtractV1Contract(t *testing.T) {
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/extract" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"extract_id": "extract_456",
			"results": []map[string]any{
				{
					"url":          "https://docs.example.com/security",
					"title":        "Security Docs",
					"excerpts":     []string{"Default admin port is 8443."},
					"full_content": "# Security Docs\nDefault admin port is 8443.",
				},
			},
		})
	}))
	defer srv.Close()

	c, err := NewClient(Config{APIKey: "test-key", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	resp, err := c.Extract(context.Background(), ExtractRequest{
		URLs:      []string{"https://docs.example.com/security"},
		Objective: "Default ports",
		AdvancedSettings: &ExtractAdvancedSettings{
			FullContent: true,
			ExcerptSettings: &ExcerptSettings{
				MaxCharsPerResult: 4000,
			},
		},
	})
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if _, hasTopLevel := gotBody["full_content"]; hasTopLevel {
		t.Fatalf("full_content must be nested in advanced_settings")
	}
	if resp.ExtractID != "extract_456" || len(resp.Results) != 1 || !strings.Contains(resp.Results[0].FullContent, "8443") {
		t.Fatalf("unexpected extract response: %+v", resp)
	}
}

func TestTaskRunPollLifecycle(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run_id":    "run_abc",
				"status":    "queued",
				"processor": "base",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/runs/run_abc":
			n := polls.Add(1)
			status := "running"
			if n >= 2 {
				status = "completed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run_id": "run_abc",
				"status": status,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/runs/run_abc/result":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run": map[string]any{"run_id": "run_abc", "status": "completed"},
				"output": map[string]any{
					"type":    "text",
					"content": "Report: ExampleApp 2.0 has known SSRF in /proxy.",
				},
			})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{APIKey: "test-key", BaseURL: srv.URL, PollInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	res, err := c.RunTaskAndWait(context.Background(), TaskRunRequest{
		Input:     "Analyze ExampleApp 2.0 security history",
		Processor: "base",
	})
	if err != nil {
		t.Fatalf("RunTaskAndWait: %v", err)
	}
	if res.Output == nil || !strings.Contains(res.Output.Content.(string), "SSRF") {
		t.Fatalf("unexpected task result: %+v", res)
	}
}

func TestFindAllV1BetaFlow(t *testing.T) {
	var polls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/findall/ingest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"objective":   "Subsidiaries of Example Corp",
				"entity_type": "companies",
				"match_conditions": []map[string]any{
					{"name": "subsidiary", "description": "Must be owned by Example Corp"},
				},
				"generator": "core",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1beta/findall/runs":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"findall_id": "findall_999",
				"status":     map[string]any{"status": "queued", "is_active": true},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/findall/runs/findall_999":
			n := polls.Add(1)
			active := n < 2
			st := "running"
			if !active {
				st = "completed"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"findall_id": "findall_999",
				"status":     map[string]any{"status": st, "is_active": active},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/findall/runs/findall_999/result":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"run": map[string]any{
					"findall_id": "findall_999",
					"status":     map[string]any{"status": "completed", "is_active": false},
				},
				"candidates": []map[string]any{
					{
						"candidate_id": "cand_1",
						"name":         "Example Cloud Inc.",
						"url":          "https://cloud.example.com",
						"match_status": "matched",
					},
				},
			})
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{APIKey: "test-key", BaseURL: srv.URL, PollInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	schema, err := c.FindAllIngest(context.Background(), "Subsidiaries of Example Corp")
	if err != nil {
		t.Fatalf("FindAllIngest: %v", err)
	}
	run, err := c.CreateFindAllRun(context.Background(), FindAllRunRequest{
		Objective:       schema.Objective,
		EntityType:      schema.EntityType,
		MatchConditions: schema.MatchConditions,
		Generator:       "preview",
		MatchLimit:      5,
	})
	if err != nil {
		t.Fatalf("CreateFindAllRun: %v", err)
	}
	res, err := c.WaitForFindAllRun(context.Background(), run.FindAllID)
	if err != nil {
		t.Fatalf("WaitForFindAllRun: %v", err)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].URL != "https://cloud.example.com" {
		t.Fatalf("unexpected candidates: %+v", res.Candidates)
	}
}

func TestMonitorsCRUD(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"monitor_id": "monitor_01",
				"type":       "event_stream",
				"status":     "active",
				"frequency":  "1d",
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/monitors":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"monitors": []map[string]any{{"monitor_id": "monitor_01", "status": "active"}},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/monitors/monitor_01/events":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"events": []map[string]any{
					{
						"event_id":   "mevt_1",
						"event_type": "event_stream",
						"output":     map[string]any{"type": "text", "content": "New CVE published"},
					},
				},
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/monitors/monitor_01":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	c, err := NewClient(Config{APIKey: "test-key", BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	mon, err := c.CreateMonitor(context.Background(), CreateMonitorRequest{
		Settings: MonitorSettings{Query: "ExampleApp security advisories"},
	})
	if err != nil || mon.MonitorID != "monitor_01" {
		t.Fatalf("CreateMonitor: %+v, %v", mon, err)
	}
	list, err := c.ListMonitors(context.Background())
	if err != nil || len(list) != 1 {
		t.Fatalf("ListMonitors: %+v, %v", list, err)
	}
	evts, err := c.GetMonitorEvents(context.Background(), mon.MonitorID, "")
	if err != nil || len(evts.Events) != 1 {
		t.Fatalf("GetMonitorEvents: %+v, %v", evts, err)
	}
	if err := c.DeleteMonitor(context.Background(), mon.MonitorID); err != nil {
		t.Fatalf("DeleteMonitor: %v", err)
	}
}

func TestValidationAndErrors(t *testing.T) {
	if _, err := NewClient(Config{}); err == nil {
		t.Fatal("expected error for missing API key")
	}
	if _, err := NewClient(Config{APIKey: "k", Proxy: "://bad"}); err == nil {
		t.Fatal("expected error for invalid proxy")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	c, _ := NewClient(Config{APIKey: "k", BaseURL: srv.URL})
	if _, err := c.Search(context.Background(), SearchRequest{}); err == nil {
		t.Fatal("expected error for empty search_queries")
	}
	if _, err := c.Search(context.Background(), SearchRequest{SearchQueries: []string{"test"}}); err == nil {
		t.Fatal("expected APIError for 429")
	}
	if got := TruncateText("abcdef", 4); got != "abcd... [truncated]" {
		t.Fatalf("TruncateText = %q", got)
	}
}
