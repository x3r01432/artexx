// Package parallel provides a native Go client for Parallel AI's web APIs:
// Search (/v1/search), Extract (/v1/extract), Task / Deep Research (/v1/tasks/runs),
// FindAll (/v1beta/findall/*), and Monitors (/v1/monitors).
package parallel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is Parallel AI's production REST API base URL.
	DefaultBaseURL = "https://api.parallel.ai"
	// DefaultMCPURL is Parallel AI's official remote Streamable HTTP MCP server URL.
	DefaultMCPURL = "https://mcp.parallel.ai/mcp"

	defaultTimeout      = 60 * time.Second
	defaultPollInterval = 2 * time.Second
	maxResponseBytes    = 4 << 20 // 4 MiB safety cap per API response
)

// Config configures a Parallel AI REST client.
type Config struct {
	APIKey       string
	BaseURL      string
	Proxy        string
	Timeout      time.Duration
	PollInterval time.Duration
	HTTPClient   *http.Client
}

// ConfigFromEnv builds a Config from PARALLEL_API_KEY, PARALLEL_BASE_URL, and PARALLEL_PROXY.
func ConfigFromEnv() Config {
	return Config{
		APIKey:  strings.TrimSpace(os.Getenv("PARALLEL_API_KEY")),
		BaseURL: strings.TrimSpace(os.Getenv("PARALLEL_BASE_URL")),
		Proxy:   strings.TrimSpace(os.Getenv("PARALLEL_PROXY")),
	}
}

// Enabled reports whether an API key is configured.
func (c Config) Enabled() bool {
	return strings.TrimSpace(c.APIKey) != ""
}

// Client calls Parallel AI's REST APIs.
type Client struct {
	apiKey       string
	baseURL      string
	httpClient   *http.Client
	pollInterval time.Duration
}

// NewClient constructs a Client. Returns an error if APIKey is empty or Proxy is invalid.
func NewClient(cfg Config) (*Client, error) {
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" {
		return nil, errors.New("parallel: API key is required")
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = DefaultBaseURL
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	poll := cfg.PollInterval
	if poll <= 0 {
		poll = defaultPollInterval
	}
	hc := cfg.HTTPClient
	if hc == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		if proxy := strings.TrimSpace(cfg.Proxy); proxy != "" {
			parsed, err := url.Parse(proxy)
			if err != nil || parsed.Scheme == "" || parsed.Host == "" {
				return nil, fmt.Errorf("parallel: invalid proxy URL %q", proxy)
			}
			tr.Proxy = http.ProxyURL(parsed)
		}
		hc = &http.Client{Timeout: timeout, Transport: tr}
	}
	return &Client{
		apiKey:       key,
		baseURL:      base,
		httpClient:   hc,
		pollInterval: poll,
	}, nil
}

// APIError represents a non-2xx HTTP response from Parallel AI.
type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	body := strings.TrimSpace(e.Body)
	if len(body) > 512 {
		body = body[:512] + "..."
	}
	return fmt.Sprintf("parallel API returned HTTP %d: %s", e.StatusCode, body)
}

func (c *Client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var bodyReader io.Reader
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("parallel: marshal request: %w", err)
		}
		bodyReader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return fmt.Errorf("parallel: build request: %w", err)
	}
	req.Header.Set("x-api-key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("parallel: request %s %s: %w", method, path, err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("parallel: read response %s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{StatusCode: resp.StatusCode, Body: string(data)}
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("parallel: decode response %s %s: %w", method, path, err)
	}
	return nil
}

// --- Search API (/v1/search) ---

// SourcePolicy controls domain allow/deny lists and recency filters.
type SourcePolicy struct {
	IncludeDomains []string `json:"include_domains,omitempty"`
	ExcludeDomains []string `json:"exclude_domains,omitempty"`
	AfterDate      string   `json:"after_date,omitempty"`
}

// ExcerptSettings controls excerpt length limits.
type ExcerptSettings struct {
	MaxCharsPerResult int `json:"max_chars_per_result,omitempty"`
	MaxCharsTotal     int `json:"max_chars_total,omitempty"`
}

// FetchPolicy controls cache freshness for Search and Extract.
type FetchPolicy struct {
	MaxAgeSeconds  int `json:"max_age_seconds,omitempty"`
	TimeoutSeconds int `json:"timeout_seconds,omitempty"`
}

// SearchAdvancedSettings nests v1 Search options under advanced_settings.
type SearchAdvancedSettings struct {
	MaxResults      int              `json:"max_results,omitempty"`
	Location        string           `json:"location,omitempty"`
	SourcePolicy    *SourcePolicy    `json:"source_policy,omitempty"`
	FetchPolicy     *FetchPolicy     `json:"fetch_policy,omitempty"`
	ExcerptSettings *ExcerptSettings `json:"excerpt_settings,omitempty"`
}

// SearchRequest is the request body for POST /v1/search.
// Per Parallel v1 docs, search_queries is required and max_results/source_policy/fetch_policy
// belong inside advanced_settings.
type SearchRequest struct {
	Objective        string                  `json:"objective,omitempty"`
	SearchQueries    []string                `json:"search_queries"`
	Mode             string                  `json:"mode,omitempty"`
	AdvancedSettings *SearchAdvancedSettings `json:"advanced_settings,omitempty"`
}

// SearchResult is a single search hit returned by /v1/search.
type SearchResult struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	PublishDate *string  `json:"publish_date,omitempty"`
	Excerpts    []string `json:"excerpts,omitempty"`
}

// SearchResponse is the response from POST /v1/search.
type SearchResponse struct {
	SearchID string         `json:"search_id"`
	Results  []SearchResult `json:"results"`
	Warnings []any          `json:"warnings,omitempty"`
}

// Search executes POST /v1/search.
func (c *Client) Search(ctx context.Context, req SearchRequest) (*SearchResponse, error) {
	queries := make([]string, 0, len(req.SearchQueries))
	for _, q := range req.SearchQueries {
		if q = strings.TrimSpace(q); q != "" {
			queries = append(queries, q)
		}
	}
	if len(queries) == 0 {
		return nil, errors.New("parallel: search_queries must contain at least one non-empty query")
	}
	req.SearchQueries = queries
	var resp SearchResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/search", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// --- Extract API (/v1/extract) ---

// ExtractAdvancedSettings nests v1 Extract options under advanced_settings.
type ExtractAdvancedSettings struct {
	ExcerptSettings *ExcerptSettings `json:"excerpt_settings,omitempty"`
	FullContent     any              `json:"full_content,omitempty"` // bool or map[string]any{"max_chars_per_result": N}
	FetchPolicy     *FetchPolicy     `json:"fetch_policy,omitempty"`
}

// ExtractRequest is the request body for POST /v1/extract.
type ExtractRequest struct {
	URLs             []string                 `json:"urls"`
	Objective        string                   `json:"objective,omitempty"`
	SearchQueries    []string                 `json:"search_queries,omitempty"`
	MaxCharsTotal    int                      `json:"max_chars_total,omitempty"`
	AdvancedSettings *ExtractAdvancedSettings `json:"advanced_settings,omitempty"`
}

// ExtractResult is one extracted URL returned by /v1/extract.
type ExtractResult struct {
	URL         string   `json:"url"`
	Title       string   `json:"title"`
	PublishDate *string  `json:"publish_date,omitempty"`
	Excerpts    []string `json:"excerpts,omitempty"`
	FullContent string   `json:"full_content,omitempty"`
}

// ExtractResponse is the response from POST /v1/extract.
type ExtractResponse struct {
	ExtractID string          `json:"extract_id"`
	Results   []ExtractResult `json:"results"`
	Errors    []any           `json:"errors,omitempty"`
	Warnings  []any           `json:"warnings,omitempty"`
}

// Extract executes POST /v1/extract.
func (c *Client) Extract(ctx context.Context, req ExtractRequest) (*ExtractResponse, error) {
	urls := make([]string, 0, len(req.URLs))
	for _, u := range req.URLs {
		if u = strings.TrimSpace(u); u != "" {
			urls = append(urls, u)
		}
	}
	if len(urls) == 0 {
		return nil, errors.New("parallel: urls must contain at least one URL")
	}
	req.URLs = urls
	var resp ExtractResponse
	if err := c.doJSON(ctx, http.MethodPost, "/v1/extract", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// --- Task / Deep Research API (/v1/tasks/runs) ---

// TaskSpec configures optional structured or text output schemas for a Task Run.
type TaskSpec struct {
	OutputSchema any `json:"output_schema,omitempty"`
	InputSchema  any `json:"input_schema,omitempty"`
}

// TaskRunRequest is the request body for POST /v1/tasks/runs.
type TaskRunRequest struct {
	Input     any            `json:"input"`
	Processor string         `json:"processor,omitempty"` // lite, base, core, pro, ultra
	TaskSpec  *TaskSpec      `json:"task_spec,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

// TaskRun represents a Task API run object.
type TaskRun struct {
	RunID      string         `json:"run_id"`
	Status     string         `json:"status"` // queued, running, completed, failed, cancelled
	IsActive   bool           `json:"is_active"`
	Processor  string         `json:"processor,omitempty"`
	ResultURL  string         `json:"result_url,omitempty"`
	Errors     any            `json:"errors,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	CreatedAt  string         `json:"created_at,omitempty"`
	ModifiedAt string         `json:"modified_at,omitempty"`
}

// TaskOutput holds the output payload and research basis citations from a completed Task Run.
type TaskOutput struct {
	Type    string `json:"type,omitempty"`
	Content any    `json:"content,omitempty"`
	Basis   []any  `json:"basis,omitempty"`
}

// TaskRunResult is returned by GET /v1/tasks/runs/{run_id}/result.
type TaskRunResult struct {
	Run    TaskRun     `json:"run"`
	Output *TaskOutput `json:"output,omitempty"`
}

// CreateTaskRun executes POST /v1/tasks/runs.
func (c *Client) CreateTaskRun(ctx context.Context, req TaskRunRequest) (*TaskRun, error) {
	if req.Input == nil {
		return nil, errors.New("parallel: task input is required")
	}
	if s, ok := req.Input.(string); ok && strings.TrimSpace(s) == "" {
		return nil, errors.New("parallel: task input is required")
	}
	if strings.TrimSpace(req.Processor) == "" {
		req.Processor = "base"
	}
	var resp TaskRun
	if err := c.doJSON(ctx, http.MethodPost, "/v1/tasks/runs", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetTaskRun executes GET /v1/tasks/runs/{run_id}.
func (c *Client) GetTaskRun(ctx context.Context, runID string) (*TaskRun, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, errors.New("parallel: run_id is required")
	}
	var resp TaskRun
	if err := c.doJSON(ctx, http.MethodGet, "/v1/tasks/runs/"+url.PathEscape(runID), nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetTaskRunResult executes GET /v1/tasks/runs/{run_id}/result.
func (c *Client) GetTaskRunResult(ctx context.Context, runID string) (*TaskRunResult, error) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return nil, errors.New("parallel: run_id is required")
	}
	var resp TaskRunResult
	if err := c.doJSON(ctx, http.MethodGet, "/v1/tasks/runs/"+url.PathEscape(runID)+"/result", nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// RunTaskAndWait creates a Task Run, polls until completion, and fetches its result.
func (c *Client) RunTaskAndWait(ctx context.Context, req TaskRunRequest) (*TaskRunResult, error) {
	run, err := c.CreateTaskRun(ctx, req)
	if err != nil {
		return nil, err
	}
	return c.WaitForTaskRun(ctx, run.RunID)
}

// WaitForTaskRun polls GET /v1/tasks/runs/{run_id} until terminal status, then retrieves its result.
func (c *Client) WaitForTaskRun(ctx context.Context, runID string) (*TaskRunResult, error) {
	ticker := time.NewTicker(c.pollInterval)
	defer ticker.Stop()

	for {
		run, err := c.GetTaskRun(ctx, runID)
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(strings.TrimSpace(run.Status)) {
		case "completed":
			return c.GetTaskRunResult(ctx, runID)
		case "failed", "cancelled", "canceled":
			return nil, fmt.Errorf("parallel: task run %s ended with status %s: %v", runID, run.Status, run.Errors)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("parallel: waiting for task run %s: %w", runID, ctx.Err())
		case <-ticker.C:
		}
	}
}

// --- FindAll API (/v1beta/findall/*) ---

// FindAllMatchCondition defines one entity matching criterion.
type FindAllMatchCondition struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// FindAllIngestRequest is the request body for POST /v1beta/findall/ingest.
type FindAllIngestRequest struct {
	Objective string `json:"objective"`
}

// FindAllSchema is returned by POST /v1beta/findall/ingest.
type FindAllSchema struct {
	Objective       string                  `json:"objective"`
	EntityType      string                  `json:"entity_type"`
	MatchConditions []FindAllMatchCondition `json:"match_conditions"`
	Generator       string                  `json:"generator,omitempty"`
}

// FindAllRunRequest is the request body for POST /v1beta/findall/runs.
type FindAllRunRequest struct {
	Objective       string                  `json:"objective"`
	EntityType      string                  `json:"entity_type"`
	MatchConditions []FindAllMatchCondition `json:"match_conditions"`
	Generator       string                  `json:"generator,omitempty"` // preview, base, core, pro
	MatchLimit      int                     `json:"match_limit,omitempty"`
	Metadata        map[string]any          `json:"metadata,omitempty"`
}

// FindAllStatus tracks run progress and termination state.
type FindAllStatus struct {
	Status            string         `json:"status"`
	IsActive          bool           `json:"is_active"`
	TerminationReason string         `json:"termination_reason,omitempty"`
	Metrics           map[string]any `json:"metrics,omitempty"`
}

// FindAllRun represents a FindAll run object.
type FindAllRun struct {
	FindAllID  string         `json:"findall_id"`
	Status     FindAllStatus  `json:"status"`
	Generator  string         `json:"generator,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
	CreatedAt  string         `json:"created_at,omitempty"`
	ModifiedAt string         `json:"modified_at,omitempty"`
}

// FindAllCandidate is a discovered entity in a FindAll result snapshot.
type FindAllCandidate struct {
	CandidateID string         `json:"candidate_id"`
	Name        string         `json:"name"`
	URL         string         `json:"url,omitempty"`
	Description string         `json:"description,omitempty"`
	MatchStatus string         `json:"match_status,omitempty"`
	Output      map[string]any `json:"output,omitempty"`
	Basis       []any          `json:"basis,omitempty"`
}

// FindAllResult is returned by GET /v1beta/findall/runs/{findall_id}/result.
type FindAllResult struct {
	Run        FindAllRun         `json:"run"`
	Candidates []FindAllCandidate `json:"candidates"`
}

// FindAllIngest executes POST /v1beta/findall/ingest.
func (c *Client) FindAllIngest(ctx context.Context, objective string) (*FindAllSchema, error) {
	objective = strings.TrimSpace(objective)
	if objective == "" {
		return nil, errors.New("parallel: findall objective is required")
	}
	var resp FindAllSchema
	if err := c.doJSON(ctx, http.MethodPost, "/v1beta/findall/ingest", FindAllIngestRequest{Objective: objective}, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// CreateFindAllRun executes POST /v1beta/findall/runs.
func (c *Client) CreateFindAllRun(ctx context.Context, req FindAllRunRequest) (*FindAllRun, error) {
	if strings.TrimSpace(req.Objective) == "" {
		return nil, errors.New("parallel: findall objective is required")
	}
	if strings.TrimSpace(req.Generator) == "" {
		req.Generator = "preview"
	}
	if req.MatchLimit <= 0 {
		req.MatchLimit = 10
	}
	var resp FindAllRun
	if err := c.doJSON(ctx, http.MethodPost, "/v1beta/findall/runs", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetFindAllRun executes GET /v1beta/findall/runs/{findall_id}.
func (c *Client) GetFindAllRun(ctx context.Context, findAllID string) (*FindAllRun, error) {
	findAllID = strings.TrimSpace(findAllID)
	if findAllID == "" {
		return nil, errors.New("parallel: findall_id is required")
	}
	var resp FindAllRun
	if err := c.doJSON(ctx, http.MethodGet, "/v1beta/findall/runs/"+url.PathEscape(findAllID), nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// GetFindAllResult executes GET /v1beta/findall/runs/{findall_id}/result.
func (c *Client) GetFindAllResult(ctx context.Context, findAllID string) (*FindAllResult, error) {
	findAllID = strings.TrimSpace(findAllID)
	if findAllID == "" {
		return nil, errors.New("parallel: findall_id is required")
	}
	var resp FindAllResult
	if err := c.doJSON(ctx, http.MethodGet, "/v1beta/findall/runs/"+url.PathEscape(findAllID)+"/result", nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// WaitForFindAllRun polls GET /v1beta/findall/runs/{findall_id} until inactive, then fetches results.
func (c *Client) WaitForFindAllRun(ctx context.Context, findAllID string) (*FindAllResult, error) {
	ticker := time.NewTicker(c.pollInterval)
	defer ticker.Stop()

	for {
		run, err := c.GetFindAllRun(ctx, findAllID)
		if err != nil {
			return nil, err
		}
		if !run.Status.IsActive {
			status := strings.ToLower(strings.TrimSpace(run.Status.Status))
			if status == "failed" || status == "cancelled" || status == "canceled" {
				return nil, fmt.Errorf("parallel: findall run %s ended with status %s (%s)", findAllID, run.Status.Status, run.Status.TerminationReason)
			}
			return c.GetFindAllResult(ctx, findAllID)
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("parallel: waiting for findall run %s: %w", findAllID, ctx.Err())
		case <-ticker.C:
		}
	}
}

// --- Monitors API (/v1/monitors) ---

// MonitorWebhook configures webhook delivery for a Monitor.
type MonitorWebhook struct {
	URL        string   `json:"url"`
	EventTypes []string `json:"event_types,omitempty"`
}

// MonitorSettings configures the query watched by a Monitor.
type MonitorSettings struct {
	Query string `json:"query"`
}

// CreateMonitorRequest is the request body for POST /v1/monitors.
type CreateMonitorRequest struct {
	Type      string          `json:"type,omitempty"`      // e.g. "event_stream"
	Frequency string          `json:"frequency,omitempty"` // e.g. "1h", "1d", "1w"
	Processor string          `json:"processor,omitempty"` // e.g. "lite", "base"
	Settings  MonitorSettings `json:"settings"`
	Webhook   *MonitorWebhook `json:"webhook,omitempty"`
	Metadata  map[string]any  `json:"metadata,omitempty"`
}

// Monitor represents a Parallel Monitor resource.
type Monitor struct {
	MonitorID string          `json:"monitor_id"`
	Type      string          `json:"type,omitempty"`
	Status    string          `json:"status,omitempty"`
	Frequency string          `json:"frequency,omitempty"`
	Processor string          `json:"processor,omitempty"`
	Settings  MonitorSettings `json:"settings,omitempty"`
	Webhook   *MonitorWebhook `json:"webhook,omitempty"`
	Metadata  map[string]any  `json:"metadata,omitempty"`
	CreatedAt string          `json:"created_at,omitempty"`
}

// MonitorEvent is a single event detected by a Monitor.
type MonitorEvent struct {
	EventID      string      `json:"event_id"`
	EventGroupID string      `json:"event_group_id,omitempty"`
	EventDate    string      `json:"event_date,omitempty"`
	EventType    string      `json:"event_type,omitempty"`
	Output       *TaskOutput `json:"output,omitempty"`
}

// MonitorEventsResponse is returned by GET /v1/monitors/{monitor_id}/events.
type MonitorEventsResponse struct {
	Events []MonitorEvent `json:"events"`
}

// CreateMonitor executes POST /v1/monitors.
func (c *Client) CreateMonitor(ctx context.Context, req CreateMonitorRequest) (*Monitor, error) {
	if strings.TrimSpace(req.Settings.Query) == "" {
		return nil, errors.New("parallel: monitor settings.query is required")
	}
	if strings.TrimSpace(req.Type) == "" {
		req.Type = "event_stream"
	}
	if strings.TrimSpace(req.Frequency) == "" {
		req.Frequency = "1d"
	}
	if strings.TrimSpace(req.Processor) == "" {
		req.Processor = "lite"
	}
	var resp Monitor
	if err := c.doJSON(ctx, http.MethodPost, "/v1/monitors", req, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// ListMonitors executes GET /v1/monitors.
func (c *Client) ListMonitors(ctx context.Context) ([]Monitor, error) {
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodGet, "/v1/monitors", nil, &raw); err != nil {
		return nil, err
	}
	var list []Monitor
	if err := json.Unmarshal(raw, &list); err == nil {
		return list, nil
	}
	var wrapped struct {
		Monitors []Monitor `json:"monitors"`
		Data     []Monitor `json:"data"`
	}
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, fmt.Errorf("parallel: decode monitors list: %w", err)
	}
	if wrapped.Monitors != nil {
		return wrapped.Monitors, nil
	}
	return wrapped.Data, nil
}

// GetMonitorEvents executes GET /v1/monitors/{monitor_id}/events.
func (c *Client) GetMonitorEvents(ctx context.Context, monitorID, eventGroupID string) (*MonitorEventsResponse, error) {
	monitorID = strings.TrimSpace(monitorID)
	if monitorID == "" {
		return nil, errors.New("parallel: monitor_id is required")
	}
	path := "/v1/monitors/" + url.PathEscape(monitorID) + "/events"
	if g := strings.TrimSpace(eventGroupID); g != "" {
		path += "?event_group_id=" + url.QueryEscape(g)
	}
	var resp MonitorEventsResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

// DeleteMonitor executes DELETE /v1/monitors/{monitor_id}.
func (c *Client) DeleteMonitor(ctx context.Context, monitorID string) error {
	monitorID = strings.TrimSpace(monitorID)
	if monitorID == "" {
		return errors.New("parallel: monitor_id is required")
	}
	return c.doJSON(ctx, http.MethodDelete, "/v1/monitors/"+url.PathEscape(monitorID), nil, nil)
}

// TruncateText caps text to maxRunes runes with a clear suffix to protect LLM context windows.
func TruncateText(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "... [truncated]"
}
