// ARTEX domain model — types used across the UI.
// Derived from the functional spec (section 7: Key data shapes).

export type TaskStatus = "created" | "queued" | "running" | "paused" | "done" | "failed" | "timeout";
export type EngineMode = "exploring" | "paused" | "stalled" | "idle";

// Keep these limits aligned with db.MaxTaskRemarkRunes and db.MaxTaskWorkerCount.
export const MAX_TASK_REMARK_RUNES = 2000;
export const MAX_FINDING_REMARK_RUNES = 2000;
export const MAX_TASK_WORKER_COUNT = 50;

// Parse the optional worker-count input without silently changing invalid values.
// An empty field means 0 (use the global default); every other value must be an
// integer in the backend's accepted range.
export function parseWorkerCountInput(value: string): number | null {
  const trimmed = value.trim();
  if (trimmed === "") return 0;
  const parsed = Number(trimmed);
  if (!Number.isFinite(parsed) || !Number.isInteger(parsed)) return null;
  if (parsed < 0 || parsed > MAX_TASK_WORKER_COUNT) return null;
  return parsed;
}

export interface Task {
  numeric_id?: number; // Underlying numeric identity when demo route IDs use aliases.
  distinct_findings?: FindingDistinctStats;
  id: string;
  remark?: string;
  worker_count?: number; // Number of Workers for this task; 0/default = use global default
  worker_actual_count?: number; // Currently surviving Worker pool loops, including loops that are shrinking and exiting
  worker_target_count?: number; // Current desired number of Worker slots
  name?: string; // Optional task name; empty/default = unnamed, fallback to description when displaying
  category_id?: number;
  category_name?: string;
  pinned?: boolean;
  pinned_at?: string | null;
  description: string;
  goal: string;
  status: TaskStatus;
  no_result_seconds?: number;
  no_result_min_findings?: number;
  no_result_min_severity?: "" | "low" | "medium" | "high" | "critical";
  stop_reason?: string;
  created_at: string;
  created_unix?: number;
  completed_at?: string; // RFC3339 finish time (done/failed); "" if unfinished
  completed_unix?: number; // completed_at as unix seconds (0/undef if unfinished)
  last_activity_unix?: number; // unix seconds of the last activity (0/undef if none)
  run_seconds?: number; // backend-computed active runtime seconds
  active_run_seconds?: number; // completed running segments in seconds
  run_segment_started_unix?: number; // current running segment start; 0 when inactive
  paused?: boolean;
  pause_reason?: string;
  reconnect?: { attempt: number; max: number; next_at?: number; exhausted: boolean; last_error?: string };
  queued?: boolean;
  active?: boolean;
  in_flight?: number;
  findings?: { critical: number; high: number; medium: number; low: number }; // Number of registered vulnerabilities (classified by severity)
  last_activity?: string;
  stalled?: boolean;
  goals_total?: number;
  goals_met?: number;
  engine_mode?: EngineMode;
  tokens?: TokenTotal; // whole-task token consumption
  llm_profile_id?: number; // LLM profile used; absent = default profile
  llm_profile_ids?: number[]; // ordered task-level failover chain
  active_llm_profile_id?: number; // profile used by the next LLM call
  llm_failover_state?: "default" | "ready" | "chain_exhausted" | string;
  llm_failover_reason?: string;
  source_task_ids?: string[]; // directly related tasks inherited as read-only context
  archive_blocked_by_task_id?: string; // live direct dependent that must be archived first
  company_ids?: number[]; // associated company scopes; current company assets join the task at creation
  share_global_assets?: boolean; // opt-in global asset visibility; default false
  coverage_enabled?: boolean; // Asset coverage function switch (set at creation time, enabled by default); false=do not calculate/do not display coverage
  proxy_route?: TaskProxyRoute;
}

export interface TaskProxyRoute {
  mode: "inherit" | "direct" | "pool" | "proxy" | string;
  proxy_pool_id?: string;
  proxy_url?: string;
  effective_proxy?: string;
}

export interface TaskCategory {
  id: number;
  name: string;
  task_count: number;
  created_at: string;
  updated_at: string;
}

export interface TaskTemplate {
  id: number;
  name: string;
  description: string;
  goal: string;
  remark?: string; // Pre-equipment notes
  category_id?: number | null; // Default category; null/default=none
  intercept_rules?: AssetInterceptRuleInput[]; // Preset task-level block/allow rules
  worker_count?: number; // Default number of workers; 0/default = use global default
  created_at: string;
  updated_at: string;
}

export interface DeleteTaskOptions {
  delete_assets: boolean;
  delete_traffic: boolean;
  delete_files: boolean;
  delete_findings: boolean;
  delete_llm_records: boolean;
}

export interface DeleteTaskResult {
  deleted: string;
  assets_deleted: number;
  assets_detached: number;
  traffic_deleted: number;
  files_deleted: boolean;
  findings_deleted: number;
  llm_records_deleted: number;
  cleanup_warning?: string;
}

export type TaskArchiveState =
  | "archive_queued"
  | "archiving"
  | "archive_failed"
  | "ready"
  | "restore_queued"
  | "restoring"
  | "restore_failed"
  | "delete_queued"
  | "deleting"
  | "delete_failed";

export interface TaskArchiveTokenStats {
  calls?: number;
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
}

export interface TaskArchive {
  id: number;
  task_id: number;
  state: TaskArchiveState;
  phase: string;
  progress: number;
  error?: string;
  warnings?: string[];
  format_version: number;
  sha256?: string;
  original_size: number;
  compressed_size: number;
  task_name: string;
  task_description: string;
  task_goal: string;
  original_status: TaskStatus;
  category_id?: number;
  category_name?: string;
  source_task_ids: number[];
  remaining_timeout_seconds: number;
  data_counts: Record<string, number>;
  aggregate_stats: {
    tokens?: TaskArchiveTokenStats;
    skills?: Record<string, number>;
    tools?: Record<string, number>;
    findings?: Record<string, number>;
  };
  archived_at?: string;
  requested_at: string;
  created_at: string;
  updated_at: string;
}

export interface TaskArchivePage {
  items: TaskArchive[];
  total: number;
  page: number;
  size: number;
}

export interface ArchiveBatchItem {
  id: string;
  archive_id?: number;
  ok: boolean;
  queued: boolean;
  error?: string;
}

// ---- Asset graph (global, shared across tasks) ----
export type AssetType =
  | "company"
  | "domain"
  | "ip"
  | "port"
  | "service"
  | "site"
  | "endpoint"
  | "parameter"
  | "tech"
  | "credential"
  | "data";

export type NodeState = "observed" | "confirmed" | "tombstoned";

export interface AssetNode {
  id: string;
  type: AssetType;
  name: string;
  key: string; // nkey
  value?: string;
  company_id?: string; // Vested company asset id; empty = not vested
  state: NodeState;
  confidence: number; // 0..1
  attrs?: Record<string, unknown>;
  first_seen: string;
  last_seen: string;
}

export type AssetRel =
  | "owns"
  | "resolves"
  | "exposes"
  | "runs"
  | "serves"
  | "has_endpoint"
  | "has_param"
  | "fingerprinted"
  | "authenticates_as"
  | "reachable"
  | "has_subdomain";

export interface Edge {
  src: string;
  dst: string;
  rel: AssetRel | ExploreRel;
}

// Task asset view — server-side enriched, paginated.
export interface TaskAssetRef {
  id: string;
  name?: string;
  key: string;
  attrs?: Record<string, unknown>;
}

export interface TaskAssetItem extends AssetNode {
  techs?: TaskAssetRef[];
  auth?: TaskAssetRef[];
  params?: TaskAssetRef[];
}

export interface TaskAssetView {
  counts: Record<string, number>;
  total: number;
  items: TaskAssetItem[];
}

// ---- New unified asset model (new backend) ----
export type NewAssetType = "root_domain" | "ip" | "subdomain" | "app" | "service" | "endpoint";

export interface Asset {
  id: number;
  type: NewAssetType;
  company_id?: number;
  task_ids: number[];
  domain?: string;
  root_domain?: string;
  ip?: string;
  c_segment?: string;
  port?: number;
  icp?: string;
  bound_domains?: string[];
  open_ports?: { port: number; service?: string }[];
  record_type?: string;
  record_value?: string[] | string;
  bundle_id?: string;
  app_name?: string;
  category?: string;
  app_description?: string;
  app_icp?: string;
  url?: string;
  service_type?: string;
  service_name?: string;
  favicon_mmh3?: string;
  status_code?: number;
  content_length?: number;
  page_title?: string;
  technologies?: string[];
  auth?: Record<string, unknown>[];
  method?: string;
  params?: Record<string, unknown>[];
  extra?: Record<string, unknown>;
  last_seen: string;
  task_source?: string;
  task_source_summary?: string;
  task_source_node_id?: number;
}

export interface IntentAsset {
  intent_id: number | string;
  asset_id: number;
  type: NewAssetType;
  label: string;
  source: string;
  source_summary: string;
  source_node_id?: number;
  source_task_id: number;
  inherited: boolean;
}

export interface TaskAssetMutation {
  requested: number;
  attached: number;
  existing: number;
}

export interface TaskAssetScopeMutation {
  requested: number;
  assets_linked: number;
  assets_existing: number;
  scopes_added: number;
  scopes_existing: number;
}

// ---- Asset coverage graph (per task) ----
// Force directed to a node in the Asset Overlay. Key unique: asset="a:<id>", company="c:<id>",
// The root domain name of the non-asset row is="r:<domain>". In_scope=false is a gray context node used only for wires.
export interface CoverageGraphNode {
  key: string;
  kind: "company" | "root_domain" | "subdomain" | "ip" | "service" | "app" | "endpoint";
  label: string;
  tested: boolean;
  in_scope: boolean;
  asset_id?: number;
  company_id?: number;
  domain?: string;
  root_domain?: string;
  ip?: string;
  url?: string;
  port?: number;
  service_type?: string;
  app_name?: string;
  page_title?: string;
  status_code?: number;
  zone?: "internet" | "boundary" | "internal";
  zone_reason?: string;
}

export interface CoverageGraphEdge {
  src: string;
  dst: string;
}

export interface CoverageGraphData {
  nodes: CoverageGraphNode[];
  edges: CoverageGraphEdge[];
}

// The intent/fact/finding associated with an asset in this task exploration graph (used in the overlay graph node drawer).
export interface CoverageAssetRef {
  id: number;
  kind: string;
  state: string;
  summary: string;
  source_task_id?: string;
  inherited?: boolean;
}
export interface CoverageAssetRefs {
  intents: CoverageAssetRef[];
  facts: CoverageAssetRef[];
  findings: CoverageAssetRef[];
}

// ---- Workspace file manager (workDir) ----
export interface WorkspaceEntry {
  name: string;
  path: string; // workspace-relative, forward slashes
  dir: boolean;
  size: number;
  mtime: number; // unix millis
}
export interface WorkspaceListing {
  path: string;
  entries: WorkspaceEntry[];
}
export interface WorkspaceFile {
  path: string;
  size: number;
  binary: boolean;
  too_large?: boolean;
  content?: string;
}

// A line of task test scope (coverage denominator + authorization boundary).
export interface TaskScopeRow {
  id: number;
  task_id: number;
  kind: "company" | "root_domain" | "subdomain" | "ip" | "cidr" | "icp" | "keyword";
  company_id?: number;
  company_name?: string; // Backend JOIN companies parsing, only kind=company has value
  domain?: string;
  net?: string;
  value?: string;
  source: "auto" | "agent" | "manual";
  reason?: string;
}

export type CompanyScopeKind = "domain" | "ip" | "cidr" | "icp" | "keyword";

// Structured asset scope rules submitted when adding a new enterprise.
export interface CompanyScopeRule {
  kind: CompanyScopeKind;
  value: string;
}

// The result of asset scope writing. errors are illegal lines in this submission; warnings are irrelevant to this submission,
// However, there are existing data problems that will make the attribution results not meet expectations (such as assets with host names stored in the IP field).
export interface CompanyScopeMutation {
  added: number;
  skipped: number;
  invalid: number;
  errors?: string[];
  warnings?: string[];
}

// One of the company's asset range rules (attribution to a single source of truth).
export interface ScopeRow {
  id: number;
  company_id: number;
  kind: CompanyScopeKind;
  domain?: string; // There is a value when kind=domain
  net?: string; // kind=ip|cidr has value when
  value?: string; // When kind=icp|keyword, it may be returned directly by the backend
  raw: string; // Raw user input, used for display and backfill
  reason?: string;
}

// Enterprise: Asset node + icon + asset count + asset range rule for type=company.
export interface Company {
  id: number;
  name: string;
  logo?: string; // Remote icon URL; if empty, the front end uses the first letter of the name
  asset_count: number;
  scope?: ScopeRow[];
}

// ---- Exploration graph (per task) ----
export type ExploreKind = "task" | "begin" | "goal" | "intent" | "fact" | "finding" | "hint" | "digest";
export type GoalState = "open" | "met" | "abandoned";
export type IntentState = "open" | "running" | "paused" | "done" | "blocked" | "exhausted" | "stopped";
export type FindingState = "confirmed" | "dismissed";
export type HintState = "active" | "consumed";
export type ExploreRel = "spawns" | "derived_from" | "yields" | "proves" | "covers";

export interface TaskNode {
  id: string;
  type: ExploreKind;
  payload?: string;
  priority: number; // 0..10
  state: string; // GoalState | IntentState | FindingState | HintState
  origin: string;
  ts: string;
  source_task_id?: string;
  inherited?: boolean;
  delete_reason?: string; // Reason for deletion when false deletion is intended (state='deleted')
}

// One page of the bulletin board: nodes paginated in order of creation + the edges involved in this page + the nodes at the other end of the edges (refs, indexed by id),
// In this way, each broadcast can clearly explain "where it comes from and what it produces" without having to pull down the entire picture.
export interface ExplorationNodePage {
  items: TaskNode[];
  total: number;
  page: number;
  size: number;
  edges: Edge[];
  refs: Record<string, TaskNode>;
  // Node id → the asset anchored by the node (displayed when the bulletin board is expanded, including the node on this page and its neighbors).
  assets: Record<string, FindingAsset[]>;
}

export interface ExplorationNodeQuery {
  page?: number;
  size?: number;
  kinds?: ExploreKind[];
  states?: string[];
  q?: string;
  order?: "asc" | "desc";
}

// The target used by the target management card (the backend has split the payload into text/vulnclass).
export interface TaskGoal {
  id: string;
  text: string;
  vulnclass?: string;
  state: string; // GoalState
  origin?: string;
  ts: string;
}

// Operational constraints used by constraint management cards (allow=allow / deny=deny).
export type ConstraintKind = "allow" | "deny";
export interface TaskConstraint {
  id: string;
  kind: ConstraintKind;
  text: string;
  origin?: string;
  ts?: string;
}

// ---- Findings ----
export type Severity = "critical" | "high" | "medium" | "low";

// Vulnerability handling status: pending/processing/confirmed/handled/fixed/false positive/ignore/duplicate/risk accepted.
export type FindingStatus =
  | "pending"
  | "in_progress"
  | "confirmed"
  | "resolved"
  | "fixed"
  | "false_positive"
  | "ignored"
  | "duplicate"
  | "risk_accepted";

// FindingAsset is a vulnerability-bound asset (the label has been pre-rendered on the backend).
export interface FindingAsset {
  id: string;
  type: string;
  label: string;
}

export interface Finding {
  case_id?: string;
  traffic_count?: number;
  evidence_version?: number;
  report_evidence_version?: number;
  report_stale?: boolean;
  id: string;
  finding_id?: string; // The row id of the independent findings table, the handle of the status update (old nodes in the task may be missing)
  vulnclass: string;
  name?: string; // Vulnerability name; when empty, the display falls back to vulnclass
  severity: Severity;
  status: FindingStatus;
  summary: string;
  evidence: string;
  remark?: string; // Manual remarks
  report?: string; // Detailed report (Markdown); only the details interface is returned, the list is empty
  report_conversation_id?: number;
  intent_id?: string;
  param_id?: string;
  task_id?: string;
  task_description?: string;
  source_task_id?: string;
  inherited?: boolean;
  assets?: FindingAsset[];
  ts: string;
}

// FindingsPage is the server-side paginated response of the discovery list.
export interface FindingsPage {
  items: Finding[];
  total: number;
  page: number;
  page_size: number;
}

export interface FindingGroup {
  task_id: string | number | null;
  task_name?: string; // Optional task name; empty/default = unnamed
  task_description: string;
  task_status: string;
  task_stop_reason?: string;
  count: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  last_found_at: string;
}

export interface FindingGroupsPage {
  items: FindingGroup[];
  total: number;
  finding_total: number;
  page: number;
  page_size: number;
}

export interface FindingDeepenResponse {
  task_id: string;
  intent_id: string;
  state: IntentState;
  queued: boolean;
}

// FindingStats' counts follow list filtering and are not affected by paging; type and task options retain global scope.
export interface FindingStats {
  distinct?: FindingDistinctStats;
  total: number;
  pending: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  vulnclasses: string[];
  tasks: FindingTaskOption[];
}

// FindingTaskOption is an item from the "By Task" filter drop-down on the discovery page: tasks with vulnerabilities (an empty description indicates that the task has been deleted.
// The front-end rollback displays the ID) and the number of vulnerabilities.
export interface FindingTaskOption {
  id: string | number;
  name?: string; // Optional task name; empty/default = unnamed
  description: string;
  count: number;
}

// FindingQuery is the discovery list paging/filtering/sorting parameter.
export interface FindingQuery {
  page: number;
  pageSize: number;
  severity?: "all" | Severity;
  status?: "all" | FindingStatus;
  vulnclass?: string;
  task?: string; // Task id;"all"/empty = do not filter by task
  query?: string;
  sort?: "severity" | "time";
  timeDirection?: "asc" | "desc"; // Missing = newest first; secondary to severity when sort="severity".
  from?: string; // ISO timestamp, inclusive
  to?: string; // ISO timestamp, inclusive
  // Asset tree node key; select a node = select its entire subtree. Empty = Do not filter by assets.
  assetScope?: string;
}

// ---- Findings by asset (asset view) ----
export type FindingAssetKind = "company" | "root_domain" | "subdomain" | "ip" | "service" | "app" | "endpoint" | "none";

// FindingAssetNode is a node in the asset tree. The key is in the form of a:<id> (asset), c:<id> (enterprise),
// r:<domain> (there is no root domain name of the asset row in the library), __none__ (no assets are associated).
export interface FindingAssetNode {
  key: string;
  parent?: string;
  kind: FindingAssetKind;
  label: string;
  asset_id?: number;
  company_id?: number;
  self: number; // The number of discoveries directly linked to this asset
  total: number; // Include descendants, remove duplicates according to discovery
  critical: number;
  high: number;
  medium: number;
  low: number;
  last_found_at: string;
}

export interface FindingAssetTree {
  nodes: FindingAssetNode[];
  finding_total: number;
  truncated: boolean;
  dropped_kinds?: string[];
}

// FINDING_UNASSIGNED_ASSET corresponds to the backend db.FindingUnassignedAsset.
export const FINDING_UNASSIGNED_ASSET = "__none__";

// ---- Activity / sessions ----
export type ActivityKind =
  | "tool_use"
  | "tool_result"
  | "text"
  | "thinking"
  | "result"
  | "user"
  | "intent" // LLM-generated exploration objective leading a worker session (UI-synthesized)
  | "round" // planner round boundary marker (engine-emitted)
  | "usage" // live cumulative token usage (per model turn); not rendered
  | "llm_switch" // automatic/manual task-level LLM switch
  | "llm_failover" // task-level provider switch / chain exhaustion audit event
  | "intercept_request"; // user-approval request from the intercept layer

// ChatAttachment is an uploaded file: the path is relative to the session/task working directory (that is, the agent's CWD).
export interface ChatAttachment {
  name: string;
  path: string;
  size: number;
  abs?: string; // Absolute path (scope=staging is returned when temporarily uploading; write it into the description before creating the task)
}

export interface Activity {
  seq: number;
  intent_id?: string;
  worker: string; // session owner: planner | mainagent | work#1 ...
  ts: string;
  kind: ActivityKind;
  tool?: string;
  tool_use_id?: string;
  is_error?: boolean;
  summary: string;
  detail?: string;
  metadata?: {
    llm_transition?: LLMTransition;
  };
  source_task_id?: string;
  inherited?: boolean;
  main_seg?: number; // main-agent conversation segment (present only on worker="mainagent" rows)
  // token usage (present only on kind='result')
  input_tokens?: number;
  output_tokens?: number;
  cache_read_tokens?: number;
  cache_write_tokens?: number;
}

export interface LLMAuditProfile {
  id: number;
  name: string;
  format: string;
  model: string;
}

export interface LLMTransition {
  mode: "automatic" | "manual" | "exhausted";
  reason: string;
  previous?: LLMAuditProfile;
  next?: LLMAuditProfile;
}

export interface TaskLLMResolution {
  profile_id?: number;
  name: string;
  format: string;
  model: string;
  source: "task_chain" | "agent_binding" | "global_profile" | "environment" | "global";
  available: boolean;
  reason?: string;
}

export interface TaskLLMResolutions {
  mainagent: TaskLLMResolution;
  planner: TaskLLMResolution;
  worker: TaskLLMResolution;
}

// ---- Agent triggers (P3 scheduling, only custom agents) ----
export interface AgentTrigger {
  id: number;
  agent_key: string;
  enabled: boolean;
  interval_sec: number; // Timing: every N seconds (0=unscheduled)
  on_finding: boolean; // Triggered when any task finds finding
  on_goal_met: boolean; // Triggered when any task reaches its goal
  on_task_timeout: boolean; // Triggered when any task times out
  on_tool_call: boolean; // Triggered when the selected tool is called (execution is completed)
  on_task_create: boolean; // Triggered when any task is created
  interval_message: string; // Independent user messages for each trigger condition
  finding_message: string;
  goal_message: string;
  task_timeout_message: string;
  tool_call_message: string;
  task_create_message: string;
  tool_names: string[]; // on_tool_call selected tool key (at least one)
  last_fire?: string;
}

export interface TaskSchedule {
  id: number;
  name: string;
  remark?: string;
  enabled: boolean;
  timezone_mode: "beijing" | "system";
  timezone?: string;
  schedule_type: "once" | "weekly";
  run_date?: string;
  end_date?: string;
  weekdays: number[];
  start_time: string;
  end_time?: string;
  start_immediately: boolean;
  proxy_mode?: "inherit" | "direct" | "pool" | "proxy" | string;
  proxy_pool_id?: string;
  proxy_url?: string;
  effective_proxy?: string;
  status: "waiting" | "running" | "outside" | "completed" | "error" | "paused";
  last_window_key?: string;
  last_transition_at?: string;
  last_error?: string;
  next_start?: string;
  next_end?: string;
  run_count?: number;
  last_run_at?: string;
  task_ids: number[];
  history?: Array<{
    id: number;
    task_id?: number;
    action: string;
    success: boolean;
    message: string;
    created_at: string;
  }>;
}

// ---- Conversations (chat page) ----
export interface ActiveFindingRetest {
  id: number;
  finding_id: string;
  conversation_id: number;
  status: "pending" | "running";
}

export interface FindingRetest {
  id: number;
  finding_id: number;
  conversation_id: number | null;
  status: "pending" | "running" | "completed" | "failed" | "stopped";
  verdict: "" | "reproduced" | "fixed" | "inconclusive";
  notes: string;
  summary: string;
  evidence: string;
  error: string;
  created_at: string;
  started_at: string | null;
  finished_at: string | null;
}

export interface Conversation {
  id: number;
  running?: boolean; // live server state, returned with the conversation list
  agent_key: string;
  title: string;
  llm_profile_id?: number;
  pinned?: boolean;
  pinned_at?: string | null;
  // Sandbox the conversation's commands actually use. task → that task's container.
  sandbox_scope?: string;
  sandbox_owner_id?: string;
  created_at: string;
  updated_at: string;
}

// ---- Backend logs (/logs page) ----
export interface LogLine {
  seq: number;
  db_id?: number; // server_logs.id; present for DB-persisted lines
  ts: string;
  level: "info" | "warn" | "error";
  tag: string;
  text: string;
}

export type SessionRole = "mainagent" | "planner" | "worker" | "system" | "trigger";
export type SessionStatus = "running" | "paused" | "done" | "blocked" | "exhausted" | "pending" | "stopped" | "deleted";

// Daily token aggregate bucket (GET /api/tokens/daily).
export interface DailyTokenBucket {
  date: string; // "YYYY-MM-DD"
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// Per-worker token usage (GET /api/exploration/tokens).
export interface TokenUsage {
  worker: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

export interface SessionTokenUsage {
  session: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

export interface BatchControlItem {
  id: string;
  ok: boolean;
  status?: string;
  queued?: boolean;
  error?: string;
}

// Task-by-task results of batch reclassification. Failure is only possible if the task has been deleted, the writing of the category itself is atomic.
export interface BatchCategoryItem {
  id: string;
  ok: boolean;
  error?: string;
}

// Whole-task (all agents) token aggregate.
export interface TokenTotal {
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// Global per-profile token spend from the llm_usage ledger (GET /api/tokens/usage).
export interface ProfileUsage {
  profile_name: string;
  calls: number;
  tasks: number;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// One (profile, UTC day) token bucket for the dashboard's daily chart (new source).
export interface ProfileDayUsage {
  profile_name: string;
  date: string; // YYYY-MM-DD
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
}

// Response of GET /api/tokens/usage — the dashboard's "new" (llm_usage) token view.
export interface UsageStats {
  by_profile: ProfileUsage[];
  daily: ProfileDayUsage[];
}

// Per-model token usage for one task (GET /api/llm/records/by-model), from the
// always-on llm_usage metering ledger. calls = number of LLM calls on this model.
export interface ModelTokenStat {
  model: string;
  calls: number;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

export interface Session {
  id: string;
  role: SessionRole;
  title: string;
  status: SessionStatus;
  live: boolean;
  last_activity: string;
  intent_id?: string;
  source_task_id?: string;
  inherited?: boolean;
  seg?: number; // main-agent session: which conversation segment (0 = original)
}

// ---- Security ----
export interface AuditEntry {
  ts: string;
  tool: string;
  action: "allow" | "block";
  reason?: string;
  command?: string;
}

export interface Audit {
  entries?: AuditEntry[];
  attributions?: Record<string, number>;
}

// ---- Traffic ----
export interface TrafficExchange {
  id: string;
  ts: string;
  host: string;
  method: string;
  url: string;
  status: number;
  content_type: string;
  resp_len: number;
  sandbox_scope?: string;
  sandbox_owner_id?: string;
  container_id?: string;
  session_id?: string;
  intent_id?: number;
  src_ip?: string;
}

export interface TrafficResp {
  enabled: boolean;
  store_error_traffic?: boolean;
  proxy?: string;
  count?: number; // global total (unfiltered)
  total?: number; // rows matching the current filter (for pagination)
  page?: number;
  size?: number;
  exchanges?: TrafficExchange[];
}

// Full raw request/response of one exchange (lazy-loaded on row select).
export interface TrafficDetail {
  req: string;
  resp: string;
}

// One distinct recorded host with its exchange count (target picker).
export interface TrafficHost {
  host: string;
  count: number;
}

// ---- App settings (runtime toggles) ----
export interface Settings {
  traffic_capture: boolean;
  /** Whether to expose the browser MCP's screenshot tool to visible Agents. Enabled by default. */
  browser_screenshot_enabled?: boolean;
  /** Whether to display the screenshot saving time in the upper right corner of the report screenshot. Enabled by default. */
  browser_screenshot_timestamp_enabled?: boolean;
  /** Whether to inject unified OPSEC criteria into the Agent. Off by default. */
  opsec_enabled?: boolean;
  credential_agent_enabled: boolean;
  credential_traffic_binding: boolean;
  task_intelligence_enabled: boolean; // Enabled by default; turned off without injecting intelligence tools or prompts
  task_auto_title_enabled: boolean; // Agent automatically generates a task name when creating a task
  chat_auto_title_enabled: boolean; // Automatically generate a conversation title after the first message in the conversation
  agent_traffic_binding: boolean; // Agent automatically binds traffic evidence, which is enabled by default; does not affect manual binding.
  llm_record: boolean; // LLM recording switch (off by default); no LLM calls are recorded when off
  // Web search. brave_key_set / tavily_key_set reflect whether a key is stored
  // (the values are never returned). On PUT, send the corresponding field to set/clear.
  web_search_enabled: boolean;
  web_search_backend: string; // "ddgs" | "brave-free" | "tavily" | "deepseek"
  brave_key_set: boolean;
  tavily_key_set: boolean;
  deepseek_search_key_set: boolean;
  // write-only: only sent on PUT to store/clear the key.
  brave_search_api_key?: string;
  tavily_search_api_key?: string;
  deepseek_search_api_key?: string;
  // Standalone egress proxy (http/https/socks5) for accessing the search endpoint; independent of the MITM proxy that logs traffic. Empty = direct connection.
  web_search_proxy?: string;
  // Global export proxy (http/https/socks5, user:pass available), all target traffic goes through it. When traffic capture is turned on as
  // MITM upstream; bash/WebFetch that injects the agent directly when capture is turned off. Empty = direct connection.
  global_proxy?: string;
  proxy_pool?: ProxyPoolEntry[];
  proxy_pool_active_id?: string;
  proxy_pool_switch_log?: ProxySwitchLog[];
  proxy_rotate_timed_enabled?: boolean;
  proxy_rotate_interval_seconds?: number;
  proxy_rotate_on_failure?: boolean;
  proxy_rotate_strategy?: "sequential" | "random";
  proxy_health_fail_threshold?: number;
  proxy_health_cooldown_seconds?: number;
  proxy_health_check_interval_seconds?: number;
  proxy_reconnect_max_attempts?: number;
  proxy_reconnect_interval_seconds?: number;
  show_egress_ip?: boolean; // Display direct connection/global proxy export IP in the top bar; turned off by default
  egress_probe_url?: string; // Custom IP detection service; empty = default public echo service
  python_interpreter?: string; // Python interpreter path for custom script tools (empty = runtime detection)
  workers?: number; // Number of concurrent working agents (default 3); hot update follows globally configured tasks
  worker_pools: WorkerPool[];
  // Task concurrency upper limit: the upper limit of the number of tasks that are "running" at the same time. Off = no limit; after it is enabled, new tasks will be queued if they exceed the limit, and they will be automatically started if there is space.
  task_concurrency_enabled?: boolean; // Default false
  task_concurrency_limit?: number; // Default is 5 after opening
  // LLM polling (failover). Off by default; when turned on, agents with "unspecified models" are unavailable in the current configuration.
  // (Insufficient balance/key invalid/current limiting/service abnormality) Automatically switch to the next configuration.
  llm_pool_enabled?: boolean; // Default false
  // Whether the agent/task bound to the specified configuration will also fall back to the polling chain when it fails. Default false = bound is exclusive.
  llm_pool_bind_fallback?: boolean;
  // Operation constraint injection scope (both enabled by default): Put the allow/deny constraints of the task into the system prompt of the corresponding agent.
  constraints_inject_planner?: boolean;
  constraints_inject_worker?: boolean;
  // Experimental feature: noa model-driven context compression (off by default). The four types of agents (planner/
  // worker/main agent/conversation), noa takes over the context compression, replacing the built-in compaction; it is read once per run, and the
  // Runs started later take effect.
  noa_compaction?: boolean;
  // ---- Vulnerability IM push (the channel itself is an independent resource, see /api/notify/*, there are only three global configurations here) ----
  notify_enabled?: boolean; // Push main switch, on by default; used to stop bleeding with one click during maintenance period
  notify_public_base_url?: string; // The external access address of the vulnerability details return link; empty = the message does not return the link
  notify_digest_interval_min?: number; // Summary mode period (minutes), default 30
}

export interface ProxyPoolEntry {
  id: string;
  url: string;
  name?: string;
  remark?: string;
  enabled: boolean;
  egress_ip?: string;
  latency_ms?: number;
  last_error?: string;
  last_checked_at?: string;
  consecutive_failures: number;
  health: "healthy" | "unhealthy-cooling" | "disabled" | string;
}

export interface ProxySwitchLog {
  at: string;
  from: string;
  to: string;
  reason: string;
}

export interface WorkerPool {
  profile_id: string;
  workers: number;
}

// ---- Vulnerability IM push ----

// NotificationFilter is the filter condition of the channel, all fields are optional, and the default is no filtering.
// The backend does not verify all fields: when the configuration is malformed, it is treated as a "hit" (it is better to push more than to miss).
export interface NotificationFilter {
  min_severity?: string; // "" | low | medium | high | critical
  task_ids?: number[]; // Empty = no limit; if not empty, it requires intersection with the task to which the vulnerability belongs.
  asset_ids?: number[]; // Empty = no limit; if not empty, it requires an intersection with the vulnerability-anchored asset
  vulnclass_include?: string[]; // Empty = accept all; non-empty requires the vulnerability type to hit any keyword (case-insensitive substring)
  vulnclass_exclude?: string[]; // Hit any keyword to exclude (exclusion takes precedence over inclusion)
  on_status_change?: boolean; // Whether to also receive vulnerability handling status change events
}

// NotificationChannel is a channel instance. The fields of config vary with kind,
// And the credential field is replaced with the masked value starting with "__masked__" when reading - returning it as it is means "no change".
export interface NotificationChannel {
  id: number;
  name: string;
  kind: string;
  enabled: boolean;
  mode: "realtime" | "digest";
  config: Record<string, unknown>;
  filter: NotificationFilter;
  rate_per_min: number;
  created_at: string;
  updated_at: string;
  // secret_keys are given by the backend according to the channel type, and the frontend renders the password box and the "leave blank or do not change" prompt accordingly.
  // No channel knowledge is hard-coded.
  secret_keys: string[];
}

// NotificationKind is the channel type metadata returned by /api/notify/meta.
export interface NotificationKind {
  kind: string;
  default_rate_per_min: number;
  secret_keys: string[];
}

export interface NotificationMeta {
  kinds: NotificationKind[];
  enabled: boolean;
  public_base_url: string;
  digest_interval_min: string;
  defaults: { digest_interval_min: number };
  stats: {
    channels: number;
    channels_on: number;
    pending: number;
    failed: number;
    sent_today: number;
    backlog_age_ms: number;
  };
}

// NotificationDelivery is a delivery record used for delivery history and failed retransmission.
export interface NotificationDelivery {
  id: number;
  finding_id: string;
  event_kind: string; // finding_created | finding_status_changed
  channel_id: number;
  channel_name: string;
  channel_kind: string;
  state: "pending" | "sending" | "sent" | "failed" | "skipped";
  attempts: number;
  last_error: string;
  batch_id?: number;
  created_at: string;
  sent_at?: string;
  next_attempt_at: string;
  title: string;
  severity: string;
}

// ---- LLM config ----
export interface LLMProfile {
  id: string;
  name: string;
  format: "openai" | "anthropic" | "openai-responses" | "gemini" | "jev";
  base_url?: string;
  proxy?: string;
  model: string;
  api_key_hint?: string;
  rate_per_second: number;
  rate_per_minute: number;
  context_window_k?: number;
  // Thinking switch (thinking.type): ""=Do not send (default) | "disabled"=Close | "enabled"=Open
  thinking_type?: string;
  // Thought intensity: ""=Do not send (default) | "low"/"medium"/"high"/"xhigh"/"max"
  reasoning_effort?: string;
  is_default: boolean;
  // Polling order: The larger the value, the first to be selected. The active configuration is always the head of the chain and has nothing to do with this value.
  priority?: number;
  // true = Not used as a failover target (can still be used by explicit agent/task bindings).
  pool_exclude?: boolean;
  // true (default) = streaming (SSE) | false = true non-streaming (stream:false, returned once).
  streaming?: boolean;
  // The upper limit of output (token) for a single reply. 0 = Do not send this field, determined by the server's default value.
  // Note the difference with context_window_k: the latter is the total capacity of the model and is only used locally for compression thresholds.
  max_tokens?: number;
  // Which request field name is used for the upper limit? Only format="openai" is meaningful:
  // ""=max_tokens (default) | "max_completion_tokens" (OpenAI inference model only recognizes it)
  max_tokens_field?: string;
  // Custom session header name: This HTTP header will be included in each request when it is not empty, and the header value = the session id of the current session/intent.
  // ""=Do not send. Gateway for prompt caching/sticky routing based on session-id header.
  session_header_key?: string;
  // This configuration covers retries (connection establishment/empty response/same provider security window). Leave empty/all 0 = follow global policy.
  retry?: LLMRetryOverride;
}

// ---- LLM retry strategy ----
// One layer of two knobs to retry. Both are "0 = not configured":
//   attempts 0=use the default number of attempts | -1=turn off the layer and try again | >0=number of retries
//   interval_ms 0=use the default exponential backoff | >0=use this fixed millisecond interval instead
export interface LLMRetryRule {
  attempts: number;
  interval_ms: number;
}

// There are three layers that a single LLM configuration can cover (all are "follow the endpoint" retries).
export interface LLMRetryOverride {
  connect: LLMRetryRule; // Connection establishment retry: connection reset/timeout/429/5xx, before stream starts
  empty: LLMRetryRule; // Empty response retry: completed with no content (openai format only)
  stream: LLMRetryRule; // Same as provider safe window retry: stream replay before output is delivered
}

// Global policy = the default values of the above three layers + the two layers are only global:
//   breaker polling fuse (attempts=several consecutive instantaneous fuse failures, interval_ms=fixed cooling time)
//   intent rerun (the entire intent is rerun after the worker ends with model_error)
export interface LLMRetryPolicy extends LLMRetryOverride {
  breaker: LLMRetryRule;
  intent: LLMRetryRule;
}

// ---- LLM polling (failover)----
// A configuration's position and health status in the polling chain. state:
//   ok normal
//   degraded There are consecutive failures but the circuit breaker threshold is not reached
//   tripped has been blown and will be skipped during the cooling period (cooldown_secs is the remaining seconds)
export interface LLMPoolMember {
  profile_id: string;
  name: string;
  model: string;
  format: string;
  priority: number;
  active: boolean; // Whether it is the currently active configuration (always the head of the chain)
  excluded: boolean; // pool_exclude: do not participate in polling
  state: "ok" | "degraded" | "tripped";
  fails: number;
  trips: number;
  cooldown_secs: number;
  last_error?: string;
  last_at?: string;
}

export interface LLMPoolStatus {
  enabled: boolean;
  bind_fallback: boolean;
  chain: LLMPoolMember[];
}

// ---- Agents ----
export interface Agent {
  id: string;
  key: string; // Built-in as goals/planner/mainagent/worker; customized as user-defined key
  name: string;
  description?: string;
  role: string;
  builtin: boolean;
  enabled: boolean;
  llm_profile_id?: number | null; // Bind LLM configuration; null/absent = follow task/session/global
  max_turns?: number; // 0 = no limit
  run_seconds?: number; // The maximum wall clock limit for a single worker run (seconds); 0 = no limit
  web_search?: boolean; // Whether to enable network search (gated by the system global switch)
  interactive_shell?: boolean; // Whether to enable interactive shell (persistent PTY session tool family)
  // P3 post-trigger processing strategy (only meaningful for custom agents)
  trigger_run_mode?: "serial" | "parallel"; // Serial queuing / each trigger has a concurrent session
  trigger_merge_mode?: "by_task" | "all" | "none"; // Serial only: merge with same tasks/merge all/no merge
  trigger_max_parallel?: number; // Parallel only: the upper limit of concurrency per agent; 0=no limit
  // Number of bindings (only returned by list interface): Visible MCP / Visible Skill / Binding Tool
  mcp_count?: number;
  skill_count?: number;
  tool_count?: number;
}

export interface PromptVar {
  name: string;
  description: string;
  example: string;
  source: "exploration" | "runtime" | "distilled";
}

export interface PromptVersion {
  version: number;
  ts: string;
  note: string;
  template_text: string;
}

export interface AgentDetail {
  agent: Agent;
  prompt: string;
  variables: PromptVar[];
  versions: PromptVersion[];
  visibility: { mcp: number[]; skill: string[] };
  // Bindable LLM configuration candidates (for "Default Model" drop-down); see agent.llm_profile_id for current bindings
  llm_profiles?: { id: number; name: string; model: string; is_default: boolean }[];
  wrapup_prompt?: string; // Saved closing prompt word (empty = use built-in default)
  wrapup_default?: string; // Built-in default closing prompt word (placeholder/restore default)
  wrapup_max_turns?: number; // Number of closing rounds saved (0=use built-in default)
  wrapup_max_turns_default?: number; // Built-in default closing round number (for "0=default N" prompt)
  // Task-level timeout ending word (only worker/planner, this partition is displayed when task_timeout_wrapup_supported=true)
  task_timeout_wrapup_supported?: boolean;
  task_timeout_wrapup_prompt?: string;
  task_timeout_wrapup_default?: string;
  task_timeout_wrapup_max_turns?: number;
  task_timeout_wrapup_max_turns_default?: number;
}

// ---- MCP ----
export interface MCPServer {
  id: number;
  name: string;
  transport: "stdio" | "http" | "sse";
  command?: string;
  args: string[];
  env: Record<string, string>;
  url?: string;
  enabled: boolean;
  insecure?: boolean; // http: skip TLS cert verification (self-signed servers)
  tools?: string[]; // mcp_tools_cache (names only, for the count)
}

export interface MCPTool {
  name: string;
  description: string;
}

// ---- Skills ----
// Fields align with the agentskills.io open specification.
// description covers both "what the skill does" and "when to use it".
export interface SkillItem {
  name: string; // unique key = directory name
  description?: string; // required per spec; covers what + when to use
  license?: string; // optional: SPDX identifier or free text
  compatibility?: string; // optional: environment requirements
  mcps?: string[]; // MCP server names this skill unlocks on load
  files: string[]; // files in the skill directory
  // Call statistics (skill_usage ledger). Skills that have never been called: calls=0, last_used Default.
  calls: number;
  tasks: number; // The number of tasks it has been loaded into (chat sessions are not counted)
  usage_agents: string[]; // its agent key has been loaded
  last_used?: string;
}

// A SkillCall is a Skill() call (a list of recent calls to a single skill).
export interface SkillCall {
  ts: string;
  agent_key: string;
  task_id: number; // 0 = non-mission scenario (dialogue session)
  session_id: string;
  args_len: number;
}

// MissingSkill is a skill that is named but does not exist - the "want to use but don't have it" gap.
export interface MissingSkill {
  skill: string;
  calls: number;
  agents: string[];
  last_used?: string;
}

// ---- Tools (built-in tool directory) ----
// key + handler live in Go; only these fields are page-editable. system tools lock
// the key and the parameter *structure* (name/type/required) — the per-param
// description/default and the agent binding are what move.
export interface Tool {
  key: string;
  system: boolean;
  description: string;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  schema: Record<string, any>; // full JSON-Schema (object with properties)
  agents: string[]; // bound agent keys
  enabled: boolean;
  kind?: "builtin" | "shell" | "command" | "script" | "http"; // Custom tool type
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  exec?: Record<string, any>; // Custom tool execution specifications (kind!=builtin)
  deferred?: boolean; // schema delay (SearchExtraTools/ExecuteExtraTool)
  calls?: number; // persistent runtime invocation count (older APIs may omit it)
}

// ---- Stats ----
export interface Stats {
  assets: number;
  engine_mode: EngineMode;
  llm_configured: boolean;
  roe_enabled: boolean;
  findings_confirmed: number;
  active_task?: Partial<Task>;
}

export interface SystemMetricValue {
  used_bytes: number;
  total_bytes: number;
  percent: number;
}

export interface SystemMetrics {
  scope: "container" | "unsupported" | string;
  supported: boolean;
  timestamp: string;
  container_metrics: boolean;
  cpu: SystemMetricValue;
  memory: SystemMetricValue;
  disk: SystemMetricValue;
  data_disk: SystemMetricValue;
}

// ---- Intercept Rules ----
export type InterceptAction = "allow" | "deny" | "ask";
export type InterceptMatchTarget = "tool_name" | "tool_input";
export type InterceptMatchType = "string" | "regex";

export interface InterceptRule {
  id: number;
  name: string;
  enabled: boolean;
  priority: number;
  match_target: InterceptMatchTarget;
  match_type: InterceptMatchType;
  pattern: string;
  action: InterceptAction;
  message: string;
  timeout_enabled: boolean;
  timeout_seconds: number;
  timeout_action: "deny" | "allow";
  created_at: string;
  updated_at: string;
}

// ---- Asset Intercept Rules (Asset Intercept: Global Blacklist) ----
export type AssetInterceptKind =
  | "exact_domain"
  | "exact_ip"
  | "exact_url"
  | "fuzzy_domain"
  | "fuzzy_ip"
  | "fuzzy_url"
  | "cidr";

// action is only used for task-level rules: block=interception (forbidden testing) allow=allow (whitelist).
export type AssetInterceptAction = "block" | "allow";

// Entry items for task-level asset blocking/allowing rules (used when creating tasks and editing task details).
export interface AssetInterceptRuleInput {
  action: AssetInterceptAction;
  kind: AssetInterceptKind;
  pattern: string;
  note: string;
  enabled: boolean;
}

export interface AssetInterceptRule {
  id: number;
  enabled: boolean;
  action?: AssetInterceptAction; // Global rules do not have this field (always intercept); task-level rules distinguish block/allow
  kind: AssetInterceptKind;
  pattern: string;
  note: string;
  builtin: boolean;
  created_at: string;
  updated_at: string;
}

export interface InterceptPending {
  decision_source?: "rule" | "model" | "manual" | "unknown" | "";
  id: number;
  rule_id?: number;
  conversation_id?: number;
  task_id?: string;
  agent_name: string;
  tool_name: string;
  // eslint-disable-next-line @typescript-eslint/no-explicit-any
  tool_input: Record<string, any>;
  status: "pending" | "allowed" | "denied" | "timeout";
  reason: string; // Rule message or model judgment reason (model judgment is prefixed with [model])
  decided_at?: string;
  created_at: string;
}

export interface InterceptPendingSummary {
  count: number;
  agent_names: string[];
}

// JudgeConfig: Global configuration of model approval (only judged by the model when no interception rules are hit).
export interface JudgeConfig {
  enabled: boolean;
  profile_id: number; // 0 = follow active/default configuration
  prompt: string; // Determination prompt word; GET backend backfills the full text of the built-in template when it is not set
  timeout_seconds: number; // Timeout for each model approval call
  retry_count: number; // Number of additional retries after failed approval, 0 = no retries
  retry_interval_ms: number; // Approval retry interval (milliseconds), 0 = retry immediately
  fail_action: "allow" | "ask" | "deny"; // Fallback when model errors/times out/cannot be parsed
  ask_timeout_seconds: number; // The approval waiting timeout after model evaluation ask is transferred to manual
  ask_timeout_action: "allow" | "deny"; // Default action after approval timeout
  incomplete_script_action: "ask" | "model"; // When script snapshot is incomplete: manual review or continue model review
  confidence_threshold: number; // When the Jev confidence level is lower than this value, switch to manual
}

// JudgeUsage: The cumulative token usage of the model’s bottom-line approval (judge channel) + the daily sequence in the past N days.
export interface JudgeDayUsage {
  date: string; // YYYY-MM-DD (UTC)
  calls: number;
  input_tokens: number;
  output_tokens: number;
}
export interface JudgeUsage {
  calls: number;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
  daily: JudgeDayUsage[];
}

export interface InterceptApprovalFilter {
  status?: InterceptPending["status"];
  decision_source?: "rule" | "model" | "manual" | "unknown";
  q?: string;
  from?: string;
  to?: string;
}

// InterceptApprovalRow enriches InterceptPending with conversation/task and rule context.
export interface InterceptApprovalRow extends InterceptPending {
  conv_title: string; // "" if no linked conversation
  conv_agent_key: string; // "" if no linked conversation
  rule_name: string; // "" if rule was deleted
}

export interface InterceptApprovalPage {
  items: InterceptApprovalRow[];
  total: number;
  total_approximate?: boolean;
  total_capped?: boolean;
  has_more?: boolean;
}

// ── Asset synchronization (ScopeSentry data source) ───────────────────────────────────────────
export interface SSProject {
  id: string; // MongoDB ObjectID — used as filter.project
  name: string;
  logo?: string;
  AssetCount?: number;
  tag?: string;
}

export interface SSTask {
  id: string;
  name: string; // used as filter.task
  status?: number;
  progress?: number;
  creatTime?: string;
  endTime?: string;
}

// ConvTokenSummary — one conversation's token total (+ profile/date) for merging
// chat usage into the dashboard token stats. GET /api/tokens/conversations.
export interface ConvTokenSummary {
  llm_profile_id: number | null;
  created_at: string;
  input_tokens: number;
  output_tokens: number;
  cache_read_tokens: number;
  cache_write_tokens: number;
}

// ---- Command recording (Bash execution history) ----
export interface CommandRecord {
  id: number;
  exploration_id: number;
  worker: string;
  tool: string;
  command: string; // raw tool input (JSON)
  output: string;
  is_error: boolean;
  created_at: string;
}

// Call statistics of a single tool (/commands/stats); errors are the number of failures.
export interface ToolStat {
  tool: string;
  total: number;
  errors: number;
}

// ---- LLM recording ----
export interface LLMRecordItem {
  id: number;
  ts: string;
  model: string;
  profile_name: string;
  session_id: string;
  task_id: string;
  worker: string;
  latency_ms: number;
  input_tokens: number;
  output_tokens: number;
  cache_read: number;
  cache_write: number;
  status: string;
  error?: string;
}

export interface LLMRecordDetail extends LLMRecordItem {
  request_body: string;
  response_body: string;
  // The original HTTP text actually sent and received by the provider: The request is the complete body (including tools) sent by buildBody()
  // schema), the response is the original SSE frame. The above request_body/response_body is a normalized view,
  // The tool schema and tool_use blocks have been dropped. The old record is empty.
  raw_request?: string;
  raw_response?: string;
}

// One distinct task with its LLM-record count (task picker on the records page).
export interface LLMTask {
  task_id: string;
  count: number;
}

// The exact JSON sent to the review model, retained for all model verdicts.
export interface InterceptReviewInput {
  version: number;
  script_capture_status?: "not_applicable" | "complete" | "incomplete";
  script_files?: {
    path: string;
    source?: "file" | "command";
    sha256?: string;
    bytes?: number;
    content?: string;
    complete?: boolean;
    truncated?: boolean;
    read_error?: string;
  }[];
  background?: {
    // worker_summary is retained only for immutable v2/v3 snapshots.
    source: "user_message" | "worker_summary";
    text: string;
    truncated?: boolean;
  };
  // Version 1 snapshots are immutable and remain readable in historical audits.
  task?: {
    task_id: number;
    description: string;
    goal: string;
    constraints: { id: number; kind: string; text: string; origin: string; created_at: number }[];
    truncated?: boolean;
  };
  working_directory?: string;
  worker_intent?: string;
  turn_input?: string;
  background_truncated?: boolean;
  // Legacy v1/v2 snapshots only; v3 never sends execution history.
  history?: {
    tool_use_id: string;
    tool: string;
    arguments_preview: string;
    result: string;
    status: "succeeded" | "failed";
    truncated?: boolean;
  }[];
  history_truncated?: boolean;
  correlation?: "exact" | "ambiguous" | "unavailable";
  tool_name: string;
  arguments: Record<string, unknown>;
}

// Immutable review snapshot plus separately recorded execution outcome.
export interface InterceptAudit {
  model_input?: InterceptReviewInput;
  model_input_digest?: string;
  run_id?: string;
  tool_use_id?: string;
  correlation: "exact" | "ambiguous" | "unavailable";
  input_digest: string;
  user_message: string;
  user_truncated?: boolean;
  context:
    | { kind: string; tool?: string; tool_use_id?: string; text: string; is_error?: boolean; truncated?: boolean }[]
    | null;
  context_truncated?: boolean;
  captured_at: string;
  model_fallback?: boolean;
  initial_action: "allow" | "ask" | "deny";
  initial_reason: string;
  effective_action?: "allow" | "deny";
  decision_reason?: string;
  rule_name?: string;
  config_digest?: string;
  profile_id?: number;
  execution_status: "not_started" | "not_executed" | "awaiting_result" | "succeeded" | "failed" | "unknown";
  output?: string;
  output_truncated?: boolean;
  execution_ended_at?: string;
}
export interface InterceptDetail extends InterceptApprovalRow {
  audit: InterceptAudit | null;
}

export type TrafficEvidenceRole = "baseline" | "proof" | "verification" | "supporting";
export interface TrafficEvidenceRef {
  traffic_id: string;
  role?: TrafficEvidenceRole;
  note?: string;
}
export interface TrafficEvidenceSnapshot {
  id: string;
  source_traffic_id: string;
  captured_at: number;
  url: string;
  method: string;
  status: number;
  content_type: string;
  req_head?: string;
  resp_head?: string;
  req_hash: string;
  resp_hash: string;
  req_len: number;
  resp_len: number;
}
export interface FindingTrafficBinding {
  id: string;
  finding_id: string;
  snapshot_id: string;
  role: TrafficEvidenceRole;
  note: string;
  position: number;
  created_at: string;
  snapshot: TrafficEvidenceSnapshot;
}
export interface FindingTraffic {
  finding_id: string;
  version: number;
  report_version: number;
  bindings: FindingTrafficBinding[];
}
export interface EvidenceBodyPreview {
  content: string;
  offset: number;
  total: number;
  next_offset: number;
  truncated: boolean;
  binary: boolean;
}
export interface FindingTrafficDetail {
  binding: FindingTrafficBinding;
  request: EvidenceBodyPreview;
  response: EvidenceBodyPreview;
}

export interface RepeaterSendRequest {
  method: string;
  http_version?: string;
  url: string;
  headers?: Record<string, string>;
  body?: string;
  timeout_ms?: number;
  insecure_skip_verify?: boolean;
  use_recording_proxy?: boolean;
}

export interface RepeaterSendResponse {
  status: number;
  status_text: string;
  proto: string;
  headers: Record<string, string[]>;
  body: string;
  body_truncated: boolean;
  body_bytes: number;
  elapsed_ms: number;
  url: string;
  error?: string;
}

export interface UpdateSettings {
  proxy: string;
}

/** GET /api/update/check - Comparison between the current version and the latest official version from GitHub. */
export interface UpdateCheck {
  /** The currently running version; development builds are "dev" or the suffixed form of git describe. */
  current: string;
  /** Running form. Reinstallation under docker only affects the writable layer of the container, and rebuilding the container will return the image version. */
  mode: "docker" | "binary";
  os: string;
  /** ARTEX_TAG passed in from .env when Docker is deployed (may be empty, latest or fixed version number). */
  deploy_tag?: string;
  /** The host deployment directory derived during Docker deployment (including update.sh and docker-compose.yml). */
  deploy_dir?: string;
  arch: string;
  repo: string;
  /** Whether there is a previous version (artex.old) that can be rolled back. */
  has_backup: boolean;
  /** The conclusion of the self-updated bootstrapping during this startup (replacement failed/rolled back, etc.) will be empty when nothing happens. */
  boot_notice?: string;
  rolled_back?: boolean;
  /** Give the reason when querying GitHub fails. At this time, none of the following fields will be available. */
  error?: string;
  latest?: string;
  notes?: string;
  html_url?: string;
  published_at?: string;
  /** The release package name corresponding to the current platform, and whether this Release really comes with it. */
  asset?: string;
  asset_available?: boolean;
  size?: number;
  has_update?: boolean;
  /** Whether the version numbers of both sides are comparable; for development builds, it is false, and one-click updates are disabled at this time. */
  comparable?: boolean;
  /** Description when comparable is false. */
  reason?: string;
}

/** An update progress pushed by /api/update/stream. */
export interface UpdateProgress {
  phase: "idle" | "downloading" | "verifying" | "extracting" | "staged" | "failed";
  /** Only the download phase is meaningful (0-100); the remaining phases are -1. */
  percent: number;
  message: string;
  version?: string;
  error?: string;
}

// Original execution selected from an approval, never submitted to the reviewer.
export interface InterceptExecution {
  conversation_id: number | null;
  task_id: string | null;
  session: string;
  seq: number;
  items: Activity[];
}

export interface FindingDistinctStats {
  total: number;
  reports: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  unassessed: number;
}
export interface FindingCase {
  id: string;
  task_id: string | null;
  title: string;
  reason: string;
  severity: Severity | "";
  severity_reason: string;
  report?: string;
  version: number;
  report_version: number;
  active: boolean;
  count: number;
  critical: number;
  high: number;
  medium: number;
  low: number;
  created_at: string;
}
export interface FindingCaseListRow {
  task_name?: string;
  task_description?: string;
  assets?: FindingAsset[];
  asset_count?: number;
  last_found_at?: string;
  case?: FindingCase | null;
  finding?: Finding;
  matched_ids: number[];
}
export interface FindingCasePage {
  matching_reports?: number;
  items: FindingCaseListRow[];
  total: number;
  page: number;
  page_size: number;
  stats: FindingDistinctStats;
}
export interface FindingCaseEvent {
  id: string;
  action: string;
  actor: string;
  reason: string;
  finding_ids: number[];
  created_at: string;
}
export interface FindingCaseDetail {
  case: FindingCase;
  events: FindingCaseEvent[];
}
export interface FindingCaseReviewRun {
  conversation_id: number;
  task_id: string;
  state: "queued" | "running" | "done" | "failed";
  error: string;
}

export type IntelligenceKind = "credential" | "lead" | "sensitive_data";
export interface CredentialAccount {
  label?: string;
  username?: string;
  password?: string;
  token?: string;
  cookie?: string;
  endpoint?: string;
  protocol?: string;
}
export interface CredentialTraffic {
  id: string;
  url: string;
  method: string;
  status: number;
  side: string;
  excerpt: string;
  accounts: number[];
}
export interface CredentialAnalysis {
  state: "queued" | "processing" | "ready" | "error";
  method?: "rules" | "agent";
  accounts: CredentialAccount[] | null;
  traffic: CredentialTraffic[] | null;
  traffic_state: string;
  traffic_note?: string;
  note?: string;
  error?: string;
  model?: string;
  input_tokens: number;
  output_tokens: number;
  processed_at?: string;
}
export interface CredentialTrafficDetail {
  reference: CredentialTraffic;
  req?: string;
  resp?: string;
  unavailable: boolean;
}
export interface TaskIntelligence {
  credentials?: CredentialAnalysis;
  source_session?: string;
  id: number;
  task_id: number;
  node_id?: number;
  kind: IntelligenceKind;
  title: string;
  content: string;
  evidence: string;
  confidence: "observed" | "inferred";
  status: string;
  asset_ids: number[];
  worker: string;
  created_at: string;
  updated_at: string;
  inherited: boolean;
}
export interface IntelligencePage {
  credential_agent_enabled: boolean;
  credential_traffic_binding: boolean;
  items: TaskIntelligence[];
  total: number;
  counts: Record<IntelligenceKind, number>;
  enabled: boolean;
}

// ---- Exit proxy connectivity test (POST /api/settings/proxy/test)----
export interface EgressProbeResult {
  ok: boolean;
  exit_ip?: string;
  via?: "direct" | "http" | "https" | "socks5";
  via_label?: string;
  latency_ms: number;
  error?: string;
  // Details of each address: Distinguish between "can't connect to the proxy" and "can't connect to the proxy but can't get out of the network".
  probes: {
    url: string;
    ok: boolean;
    ip?: string;
    latency_ms: number;
    error?: string;
  }[];
}

// One line in the report: ① Direct connection / ② Via global agent.
export interface EgressCheck {
  key: "direct" | "global";
  label: string;
  path?: string;
  skipped?: boolean;
  skip_reason?: string;
  skip_code?: string;
  result: EgressProbeResult;
}

export interface EgressReport {
  ok: boolean;
  capture: boolean;
  configured: string;
  // agent_proxy is the proxy address actually used by Agent: when the capture is turned on, it is the address of the traffic capture, not the value in the input box.
  agent_proxy: string;
  checks: EgressCheck[];
  warnings?: string[];
  warning_details?: { code: string; params?: Record<string, unknown>; message: string }[];
}

// Task-relative, read-only file browser.
export interface TaskFileEntry extends WorkspaceEntry {
  symlink: boolean;
  intent_id?: number;
  intent_title?: string;
  intent_state?: string;
}
export interface TaskFileListing {
  path: string;
  entries: TaskFileEntry[];
  total: number;
  size: number;
  truncated: boolean;
  missing: boolean;
}

// ---- Sandbox Container Isolation ----
export interface SandboxContainerInfo {
  scope: "task" | "session" | "ephemeral" | string;
  owner_id: string;
  owner_title?: string;
  task_running?: boolean;
  name: string;
  container_id?: string;
  short_id?: string;
  image: string;
  state: "running" | "exited" | "created" | "missing" | "local" | "error" | string;
  status_text?: string;
  created_at?: string;
  started_at?: string;
  active_runs: number;
  cpu_percent?: number;
  mem_usage_bytes?: number;
  mem_limit_bytes?: number;
  pids_current?: number;
  work_dir_container: string;
  network?: string;
  runtime?: string;
  error?: string;
}

export interface SandboxGlobalStatus {
  mode: "local" | "docker" | string;
  enabled: boolean;
  available: boolean;
  error?: string;
  docker_proxy_needs_upgrade?: boolean;
  image: string;
  network: string;
  runtime: string;
  memory_mb: number;
  cpus: number;
  pids_limit: number;
  shm_size_mb: number;
  auto_stop_on_complete: boolean;
  session_idle_minutes: number;
  containers: SandboxContainerInfo[];
}

export interface SandboxRuntimeOverrides {
  image?: string;
  memory_mb?: number;
  cpus?: number;
  pids_limit?: number;
  shm_size_mb?: number;
  runtime?: string;
  auto_stop_on_complete?: boolean;
  session_idle_minutes?: number;
}

// ---- Proxy Egress Blacklist (#218) ----
export interface EgressBlacklistRule {
  id: string;
  enabled: boolean;
  kind: "domain" | "suffix" | "ip" | "cidr" | string;
  pattern: string;
  port?: number;
  note?: string;
  source?: "custom" | "asset_intercept" | string;
  created_at?: string;
  updated_at?: string;
}

export interface EgressBlockEvent {
  at: string;
  host: string;
  port?: string;
  method?: string;
  url?: string;
  src_ip?: string;
  scope?: string;
  owner_id?: string;
  reason: string;
  rule_kind?: string;
  rule_id?: string;
  pattern?: string;
  source?: "ssrf_guard" | "custom" | "asset_intercept" | string;
}

export interface EgressBlacklistState {
  rules: EgressBlacklistRule[];
  synced_rules: EgressBlacklistRule[];
  sync_asset_intercept: boolean;
  events: EgressBlockEvent[];
}

// ---- Non-HTTP Traffic (TCP/UDP/TLS Flows & DNS Queries, #218 Phase 3/4) ----
export interface TrafficNetFlow {
  id: string;
  ts: number;
  ended_at?: number;
  duration_ms: number;
  protocol: "tcp" | "tls" | "udp" | string;
  dst_ip: string;
  dst_port: number;
  dst_host?: string;
  sni?: string;
  action: "allow" | "block" | "error" | "passthrough" | string;
  block_reason?: string;
  upstream_proxy?: string;
  bytes_tx: number;
  bytes_rx: number;
  tx_preview_text?: string;
  tx_preview_hex?: string;
  tx_binary?: boolean;
  rx_preview_text?: string;
  rx_preview_hex?: string;
  rx_binary?: boolean;
  sandbox_scope?: string;
  sandbox_owner_id?: string;
  container_id?: string;
  session_id?: string;
  intent_id?: number;
  src_ip?: string;
  src_port?: number;
  error?: string;
}

export interface TrafficNetFlowsResp {
  enabled: boolean;
  store_error_traffic?: boolean;
  count: number;
  total: number;
  page: number;
  size: number;
  flows: TrafficNetFlow[];
}

export interface TrafficDNSQuery {
  id: string;
  ts: number;
  duration_ms: number;
  qname: string;
  qtype: string;
  rcode: string;
  answers: string[];
  action: "allow" | "block" | "error" | string;
  block_reason?: string;
  upstream?: string;
  sandbox_scope?: string;
  sandbox_owner_id?: string;
  container_id?: string;
  session_id?: string;
  intent_id?: number;
  src_ip?: string;
  error?: string;
}

export interface TrafficDNSResp {
  enabled: boolean;
  store_error_traffic?: boolean;
  count: number;
  total: number;
  page: number;
  size: number;
  queries: TrafficDNSQuery[];
}

// ---- Per-Container Proxy Routes & Transparent Gateway (#218 Phase 3/4) ----
export interface ContainerProxyRoute {
  scope: "task" | "session" | string;
  owner_id: string;
  mode: "inherit" | "direct" | "pool" | "proxy" | string;
  proxy_pool_id?: string;
  proxy_url?: string;
  note?: string;
  updated_at?: string;
}

export interface ContainerRouteStatusItem extends ContainerProxyRoute {
  container_name?: string;
  container_id?: string;
  state?: string;
  ip?: string;
  effective_proxy: string;
}

export interface TransparentGatewayStatus {
  connected: boolean;
  embedded: boolean;
  gateway_id?: string;
  last_seen?: string;
  udp_policy: "block_on_proxy" | "block" | "direct" | string;
  dns_upstream?: string;
  store_error_traffic?: boolean;
}

export interface ProxyRoutesState {
  global_proxy: string;
  routes: ContainerProxyRoute[];
  containers: ContainerRouteStatusItem[];
  gateway: TransparentGatewayStatus;
}
