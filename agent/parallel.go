package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Autumn-27/artex/internal/parallel"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

const (
	parallelMaxResultChars = 24000
	parallelMaxExcerptLen  = 2500
)

// parallelToolsFromEnv returns native Parallel AI tools when PARALLEL_API_KEY is
// configured in the environment. Returns nil when unconfigured so existing agent
// behavior and tests are completely unaffected.
func parallelToolsFromEnv() []actool.CoreTool {
	return ParallelTools(parallel.ConfigFromEnv())
}

// ParallelTools builds native Parallel AI tools (Search, Extract, Deep Research,
// FindAll, and Monitors) backed by Parallel's REST API. Returns nil when cfg has
// no API key or cannot initialize a valid HTTP client.
func ParallelTools(cfg parallel.Config) []actool.CoreTool {
	if !cfg.Enabled() {
		return nil
	}
	client, err := parallel.NewClient(cfg)
	if err != nil {
		return nil
	}
	return []actool.CoreTool{
		parallelSearchTool(client),
		parallelExtractTool(client),
		parallelResearchTool(client),
		parallelFindAllTool(client),
		parallelMonitorTool(client),
	}
}

func appendMissingTools(base, extra []actool.CoreTool) []actool.CoreTool {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base))
	for _, t := range base {
		seen[t.Name()] = true
	}
	out := append([]actool.CoreTool{}, base...)
	for _, t := range extra {
		if !seen[t.Name()] {
			out = append(out, t)
			seen[t.Name()] = true
		}
	}
	return out
}

func cappedJSONToolResult(v any) (actool.Result, error) {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return actool.Errorf("failed to encode Parallel response: " + err.Error()), nil
	}
	return actool.Text(parallel.TruncateText(string(raw), parallelMaxResultChars)), nil
}

func parallelSearchTool(client *parallel.Client) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "parallel_search",
		Description: "Search the web with Parallel AI (/v1/search) and return clean, LLM-ready excerpts with URLs and titles. Ideal for passive OSINT, CVE/advisory lookups, framework docs, and default configs.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"search_queries": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "One or more concise keyword search queries (required by Parallel v1 Search).",
				},
				"objective": map[string]any{
					"type":        "string",
					"description": "Optional natural-language objective guiding relevance and excerpt selection.",
				},
				"mode": map[string]any{
					"type":        "string",
					"description": "Optional Search mode (e.g. 'one-shot', 'agentic', 'fast').",
				},
				"max_results": map[string]any{
					"type":        "integer",
					"description": "Optional maximum number of results (1-20, default 8).",
				},
				"include_domains": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional domain allowlist (restricts results exclusively to these domains).",
				},
				"exclude_domains": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional domain denylist.",
				},
				"after_date": map[string]any{
					"type":        "string",
					"description": "Optional YYYY-MM-DD recency filter.",
				},
				"location": map[string]any{
					"type":        "string",
					"description": "Optional ISO 3166-1 alpha-2 country code (e.g. 'us', 'gb').",
				},
			},
			"required": []any{"search_queries"},
		},
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var args struct {
				SearchQueries  []string `json:"search_queries"`
				Objective      string   `json:"objective"`
				Mode           string   `json:"mode"`
				MaxResults     int      `json:"max_results"`
				IncludeDomains []string `json:"include_domains"`
				ExcludeDomains []string `json:"exclude_domains"`
				AfterDate      string   `json:"after_date"`
				Location       string   `json:"location"`
			}
			if err := json.Unmarshal(input, &args); err != nil {
				return actool.Errorf("invalid input: " + err.Error()), nil
			}
			if args.MaxResults <= 0 {
				args.MaxResults = 8
			} else if args.MaxResults > 20 {
				args.MaxResults = 20
			}
			adv := &parallel.SearchAdvancedSettings{
				MaxResults: args.MaxResults,
				Location:   strings.TrimSpace(args.Location),
				ExcerptSettings: &parallel.ExcerptSettings{
					MaxCharsPerResult: parallelMaxExcerptLen,
				},
			}
			if len(args.IncludeDomains) > 0 || len(args.ExcludeDomains) > 0 || strings.TrimSpace(args.AfterDate) != "" {
				adv.SourcePolicy = &parallel.SourcePolicy{
					IncludeDomains: args.IncludeDomains,
					ExcludeDomains: args.ExcludeDomains,
					AfterDate:      strings.TrimSpace(args.AfterDate),
				}
			}
			resp, err := client.Search(ctx, parallel.SearchRequest{
				Objective:        strings.TrimSpace(args.Objective),
				SearchQueries:    args.SearchQueries,
				Mode:             strings.TrimSpace(args.Mode),
				AdvancedSettings: adv,
			})
			if err != nil {
				return actool.Errorf("parallel_search failed: " + err.Error()), nil
			}
			for i := range resp.Results {
				for j := range resp.Results[i].Excerpts {
					resp.Results[i].Excerpts[j] = parallel.TruncateText(resp.Results[i].Excerpts[j], parallelMaxExcerptLen)
				}
			}
			return cappedJSONToolResult(resp)
		},
	})
}

func parallelExtractTool(client *parallel.Client) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "parallel_extract",
		Description: "Extract clean, LLM-ready markdown excerpts or full page content from one or more public URLs via Parallel AI (/v1/extract). Cleaner than raw WebFetch for docs, advisories, changelogs, and GitHub pages.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"urls": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "One or more public URLs to extract (max 10 per call).",
				},
				"objective": map[string]any{
					"type":        "string",
					"description": "Optional focus objective for relevance-ranked excerpts.",
				},
				"search_queries": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "Optional keywords to prioritize inside extracted excerpts.",
				},
				"full_content": map[string]any{
					"type":        "boolean",
					"description": "When true, also return full extracted markdown content (capped per URL).",
				},
				"max_chars_per_result": map[string]any{
					"type":        "integer",
					"description": "Optional character cap per extracted URL (default 5000).",
				},
			},
			"required": []any{"urls"},
		},
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var args struct {
				URLs              []string `json:"urls"`
				Objective         string   `json:"objective"`
				SearchQueries     []string `json:"search_queries"`
				FullContent       bool     `json:"full_content"`
				MaxCharsPerResult int      `json:"max_chars_per_result"`
			}
			if err := json.Unmarshal(input, &args); err != nil {
				return actool.Errorf("invalid input: " + err.Error()), nil
			}
			if len(args.URLs) > 10 {
				args.URLs = args.URLs[:10]
			}
			perURL := args.MaxCharsPerResult
			if perURL <= 0 {
				perURL = 5000
			} else if perURL > 20000 {
				perURL = 20000
			}
			adv := &parallel.ExtractAdvancedSettings{
				ExcerptSettings: &parallel.ExcerptSettings{
					MaxCharsPerResult: perURL,
				},
			}
			if args.FullContent {
				adv.FullContent = map[string]any{"max_chars_per_result": perURL}
			}
			resp, err := client.Extract(ctx, parallel.ExtractRequest{
				URLs:             args.URLs,
				Objective:        strings.TrimSpace(args.Objective),
				SearchQueries:    args.SearchQueries,
				MaxCharsTotal:    parallelMaxResultChars,
				AdvancedSettings: adv,
			})
			if err != nil {
				return actool.Errorf("parallel_extract failed: " + err.Error()), nil
			}
			for i := range resp.Results {
				resp.Results[i].FullContent = parallel.TruncateText(resp.Results[i].FullContent, perURL)
				for j := range resp.Results[i].Excerpts {
					resp.Results[i].Excerpts[j] = parallel.TruncateText(resp.Results[i].Excerpts[j], perURL)
				}
			}
			return cappedJSONToolResult(resp)
		},
	})
}

func parallelResearchTool(client *parallel.Client) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "parallel_research",
		Description: "Run Parallel AI Task / Deep Research (/v1/tasks/runs) to generate cited technical intelligence reports on a fingerprinted tech stack, CVE/patch history, or target organization. Can either start and wait for a run or fetch an existing run_id.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"input": map[string]any{
					"type":        "string",
					"description": "Research prompt or target description (required when starting a new run).",
				},
				"processor": map[string]any{
					"type":        "string",
					"description": "Parallel processor tier: 'lite', 'base' (default), 'core', 'pro', or 'ultra'.",
				},
				"output_schema": map[string]any{
					"type":        "string",
					"description": "Optional plain-text description of the desired output structure.",
				},
				"run_id": map[string]any{
					"type":        "string",
					"description": "Optional existing task run_id to check/retrieve instead of creating a new run.",
				},
				"wait": map[string]any{
					"type":        "boolean",
					"description": "Wait for completion before returning (default true). Set false to start asynchronously and poll later with run_id.",
				},
				"timeout_seconds": map[string]any{
					"type":        "integer",
					"description": "Maximum seconds to wait when wait=true (default 120, max 600).",
				},
			},
		},
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var args struct {
				Input          string `json:"input"`
				Processor      string `json:"processor"`
				OutputSchema   string `json:"output_schema"`
				RunID          string `json:"run_id"`
				Wait           *bool  `json:"wait"`
				TimeoutSeconds int    `json:"timeout_seconds"`
			}
			if err := json.Unmarshal(input, &args); err != nil {
				return actool.Errorf("invalid input: " + err.Error()), nil
			}
			wait := true
			if args.Wait != nil {
				wait = *args.Wait
			}
			timeoutSec := args.TimeoutSeconds
			if timeoutSec <= 0 {
				timeoutSec = 120
			} else if timeoutSec > 600 {
				timeoutSec = 600
			}

			if runID := strings.TrimSpace(args.RunID); runID != "" {
				if wait {
					wctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
					defer cancel()
					res, err := client.WaitForTaskRun(wctx, runID)
					if err != nil {
						return actool.Errorf("parallel_research wait failed: " + err.Error()), nil
					}
					return cappedJSONToolResult(res)
				}
				run, err := client.GetTaskRun(ctx, runID)
				if err != nil {
					return actool.Errorf("parallel_research status failed: " + err.Error()), nil
				}
				if strings.EqualFold(run.Status, "completed") {
					res, err := client.GetTaskRunResult(ctx, runID)
					if err != nil {
						return actool.Errorf("parallel_research result failed: " + err.Error()), nil
					}
					return cappedJSONToolResult(res)
				}
				return cappedJSONToolResult(run)
			}

			req := parallel.TaskRunRequest{
				Input:     strings.TrimSpace(args.Input),
				Processor: strings.TrimSpace(args.Processor),
			}
			if schema := strings.TrimSpace(args.OutputSchema); schema != "" {
				req.TaskSpec = &parallel.TaskSpec{OutputSchema: schema}
			}
			if !wait {
				run, err := client.CreateTaskRun(ctx, req)
				if err != nil {
					return actool.Errorf("parallel_research create failed: " + err.Error()), nil
				}
				return cappedJSONToolResult(run)
			}
			wctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
			defer cancel()
			res, err := client.RunTaskAndWait(wctx, req)
			if err != nil {
				return actool.Errorf("parallel_research failed: " + err.Error()), nil
			}
			return cappedJSONToolResult(res)
		},
	})
}

func parallelFindAllTool(client *parallel.Client) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "parallel_findall",
		Description: "Discover and verify entities (subsidiaries, related domains, acquisitions, public products) via Parallel AI FindAll (/v1beta/findall/*). Feed verified domains/orgs into insert_assets or add_company_scope.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"objective": map[string]any{
					"type":        "string",
					"description": "Natural-language discovery objective (required when starting a new run).",
				},
				"entity_type": map[string]any{
					"type":        "string",
					"description": "Optional entity type (e.g. 'companies', 'domains'). If omitted, Parallel Ingest infers it.",
				},
				"match_conditions": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"name":        map[string]any{"type": "string"},
							"description": map[string]any{"type": "string"},
						},
					},
					"description": "Optional explicit match conditions. If omitted, Parallel Ingest generates them automatically.",
				},
				"generator": map[string]any{
					"type":        "string",
					"description": "FindAll generator tier: 'preview' (default), 'base', 'core', or 'pro'.",
				},
				"match_limit": map[string]any{
					"type":        "integer",
					"description": "Maximum matched candidates to return (default 10, max 50).",
				},
				"findall_id": map[string]any{
					"type":        "string",
					"description": "Optional existing findall_id to check/retrieve instead of starting a new run.",
				},
				"wait": map[string]any{
					"type":        "boolean",
					"description": "Wait for completion before returning (default true).",
				},
				"timeout_seconds": map[string]any{
					"type":        "integer",
					"description": "Maximum seconds to wait when wait=true (default 120, max 600).",
				},
			},
		},
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var args struct {
				Objective       string                           `json:"objective"`
				EntityType      string                           `json:"entity_type"`
				MatchConditions []parallel.FindAllMatchCondition `json:"match_conditions"`
				Generator       string                           `json:"generator"`
				MatchLimit      int                              `json:"match_limit"`
				FindAllID       string                           `json:"findall_id"`
				Wait            *bool                            `json:"wait"`
				TimeoutSeconds  int                              `json:"timeout_seconds"`
			}
			if err := json.Unmarshal(input, &args); err != nil {
				return actool.Errorf("invalid input: " + err.Error()), nil
			}
			wait := true
			if args.Wait != nil {
				wait = *args.Wait
			}
			timeoutSec := args.TimeoutSeconds
			if timeoutSec <= 0 {
				timeoutSec = 120
			} else if timeoutSec > 600 {
				timeoutSec = 600
			}

			if id := strings.TrimSpace(args.FindAllID); id != "" {
				if wait {
					wctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
					defer cancel()
					res, err := client.WaitForFindAllRun(wctx, id)
					if err != nil {
						return actool.Errorf("parallel_findall wait failed: " + err.Error()), nil
					}
					return cappedJSONToolResult(res)
				}
				run, err := client.GetFindAllRun(ctx, id)
				if err != nil {
					return actool.Errorf("parallel_findall status failed: " + err.Error()), nil
				}
				if !run.Status.IsActive {
					res, err := client.GetFindAllResult(ctx, id)
					if err != nil {
						return actool.Errorf("parallel_findall result failed: " + err.Error()), nil
					}
					return cappedJSONToolResult(res)
				}
				return cappedJSONToolResult(run)
			}

			objective := strings.TrimSpace(args.Objective)
			if objective == "" {
				return actool.Errorf("objective or findall_id is required"), nil
			}
			entityType := strings.TrimSpace(args.EntityType)
			conditions := args.MatchConditions
			if entityType == "" || len(conditions) == 0 {
				schema, err := client.FindAllIngest(ctx, objective)
				if err != nil {
					return actool.Errorf("parallel_findall ingest failed: " + err.Error()), nil
				}
				if entityType == "" {
					entityType = schema.EntityType
				}
				if len(conditions) == 0 {
					conditions = schema.MatchConditions
				}
			}
			limit := args.MatchLimit
			if limit <= 0 {
				limit = 10
			} else if limit > 50 {
				limit = 50
			}
			run, err := client.CreateFindAllRun(ctx, parallel.FindAllRunRequest{
				Objective:       objective,
				EntityType:      entityType,
				MatchConditions: conditions,
				Generator:       strings.TrimSpace(args.Generator),
				MatchLimit:      limit,
			})
			if err != nil {
				return actool.Errorf("parallel_findall create failed: " + err.Error()), nil
			}
			if !wait {
				return cappedJSONToolResult(run)
			}
			wctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
			defer cancel()
			res, err := client.WaitForFindAllRun(wctx, run.FindAllID)
			if err != nil {
				return actool.Errorf("parallel_findall wait failed: " + err.Error()), nil
			}
			return cappedJSONToolResult(res)
		},
	})
}

func parallelMonitorTool(client *parallel.Client) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name:        "parallel_monitor",
		Description: "Manage Parallel AI Monitors (/v1/monitors) to continuously watch authorized scope pages, changelogs, or security advisories. Supports actions: 'create', 'list', 'events', 'delete'.",
		Schema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"action": map[string]any{
					"type":        "string",
					"enum":        []any{"create", "list", "events", "delete"},
					"description": "Operation to perform: create, list, events, or delete.",
				},
				"query": map[string]any{
					"type":        "string",
					"description": "Natural-language monitoring query (required for action='create').",
				},
				"frequency": map[string]any{
					"type":        "string",
					"description": "Polling cadence for create (e.g. '1h', '1d', '1w'; default '1d').",
				},
				"processor": map[string]any{
					"type":        "string",
					"description": "Monitor processor tier for create (default 'lite').",
				},
				"webhook_url": map[string]any{
					"type":        "string",
					"description": "Optional webhook URL for monitor.event.detected callbacks.",
				},
				"monitor_id": map[string]any{
					"type":        "string",
					"description": "Monitor ID (required for action='events' or 'delete').",
				},
				"event_group_id": map[string]any{
					"type":        "string",
					"description": "Optional event_group_id filter for action='events'.",
				},
			},
			"required": []any{"action"},
		},
		ReadOnly: func(in json.RawMessage) bool {
			var a struct {
				Action string `json:"action"`
			}
			_ = json.Unmarshal(in, &a)
			return a.Action == "list" || a.Action == "events"
		},
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, input json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			var args struct {
				Action       string `json:"action"`
				Query        string `json:"query"`
				Frequency    string `json:"frequency"`
				Processor    string `json:"processor"`
				WebhookURL   string `json:"webhook_url"`
				MonitorID    string `json:"monitor_id"`
				EventGroupID string `json:"event_group_id"`
			}
			if err := json.Unmarshal(input, &args); err != nil {
				return actool.Errorf("invalid input: " + err.Error()), nil
			}
			switch strings.ToLower(strings.TrimSpace(args.Action)) {
			case "create":
				req := parallel.CreateMonitorRequest{
					Type:      "event_stream",
					Frequency: strings.TrimSpace(args.Frequency),
					Processor: strings.TrimSpace(args.Processor),
					Settings:  parallel.MonitorSettings{Query: strings.TrimSpace(args.Query)},
				}
				if u := strings.TrimSpace(args.WebhookURL); u != "" {
					req.Webhook = &parallel.MonitorWebhook{
						URL:        u,
						EventTypes: []string{"monitor.event.detected"},
					}
				}
				mon, err := client.CreateMonitor(ctx, req)
				if err != nil {
					return actool.Errorf("parallel_monitor create failed: " + err.Error()), nil
				}
				return cappedJSONToolResult(mon)
			case "list":
				mons, err := client.ListMonitors(ctx)
				if err != nil {
					return actool.Errorf("parallel_monitor list failed: " + err.Error()), nil
				}
				return cappedJSONToolResult(map[string]any{"monitors": mons})
			case "events":
				evts, err := client.GetMonitorEvents(ctx, args.MonitorID, args.EventGroupID)
				if err != nil {
					return actool.Errorf("parallel_monitor events failed: " + err.Error()), nil
				}
				return cappedJSONToolResult(evts)
			case "delete":
				if err := client.DeleteMonitor(ctx, args.MonitorID); err != nil {
					return actool.Errorf("parallel_monitor delete failed: " + err.Error()), nil
				}
				return cappedJSONToolResult(map[string]any{"deleted": true, "monitor_id": args.MonitorID})
			default:
				return actool.Errorf(fmt.Sprintf("unsupported action %q: use create, list, events, or delete", args.Action)), nil
			}
		},
	})
}
