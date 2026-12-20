// Real backend client. /api/* is proxied to the Go backend (next.config rewrites).
// Returns the domain types in lib/types.ts. Shapes match the backend handlers;
// a few fields the backend serializes differently (e.g. created_at as a unix int)
// are passed through and formatted at the call site.

import type { ChatMention } from "@/lib/chat-mentions";
import { MOCK } from "@/lib/mock/enabled";
import { mockHandle, mockTaskFileURL } from "@/lib/mock/handler";
import type {
  ActiveFindingRetest,
  Activity,
  Agent,
  AgentDetail,
  AgentTrigger,
  ArchiveBatchItem,
  Asset,
  AssetInterceptRule,
  AssetInterceptRuleInput,
  Audit,
  BatchCategoryItem,
  BatchControlItem,
  ChatAttachment,
  CommandRecord,
  Company,
  CompanyScopeMutation,
  CompanyScopeRule,
  ContainerProxyRoute,
  ContainerRouteStatusItem,
  Conversation,
  ConvTokenSummary,
  CoverageAssetRefs,
  CoverageGraphData,
  CredentialTrafficDetail,
  DailyTokenBucket,
  DeleteTaskOptions,
  DeleteTaskResult,
  Edge,
  EgressBlacklistRule,
  EgressBlacklistState,
  EgressReport,
  EvidenceBodyPreview,
  ExplorationNodePage,
  ExplorationNodeQuery,
  Finding,
  FindingAssetTree,
  FindingCaseDetail,
  FindingCasePage,
  FindingCaseReviewRun,
  FindingDeepenResponse,
  FindingGroupsPage,
  FindingQuery,
  FindingRetest,
  FindingStats,
  FindingStatus,
  FindingsPage,
  FindingTraffic,
  FindingTrafficDetail,
  IntelligencePage,
  IntentAsset,
  InterceptApprovalFilter,
  InterceptApprovalPage,
  InterceptApprovalRow,
  InterceptDetail,
  InterceptPending,
  InterceptPendingSummary,
  InterceptRule,
  JudgeConfig,
  JudgeUsage,
  LLMPoolStatus,
  LLMProfile,
  LLMRecordDetail,
  LLMRecordItem,
  LLMRetryOverride,
  LLMRetryPolicy,
  LLMTask,
  MCPServer,
  MCPTool,
  MissingSkill,
  ModelTokenStat,
  NotificationChannel,
  NotificationDelivery,
  NotificationFilter,
  NotificationMeta,
  PromptVar,
  PromptVersion,
  ProxyPoolEntry,
  ProxyRoutesState,
  ProxySwitchLog,
  RepeaterSendRequest,
  RepeaterSendResponse,
  SandboxContainerInfo,
  SandboxGlobalStatus,
  SandboxRuntimeOverrides,
  SessionTokenUsage,
  Settings,
  Severity,
  SkillCall,
  SkillItem,
  SSProject,
  SSTask,
  Stats,
  SystemMetrics,
  Task,
  TaskArchive,
  TaskArchivePage,
  TaskAssetMutation,
  TaskAssetScopeMutation,
  TaskCategory,
  TaskConstraint,
  TaskFileListing,
  TaskGoal,
  TaskIntelligence,
  TaskLLMResolutions,
  TaskNode,
  TaskSchedule,
  TaskScopeRow,
  TaskTemplate,
  TokenTotal,
  TokenUsage,
  Tool,
  ToolStat,
  TrafficDetail,
  TrafficDNSResp,
  TrafficEvidenceRef,
  TrafficEvidenceRole,
  TrafficHost,
  TrafficNetFlow,
  TrafficNetFlowsResp,
  TrafficResp,
  UpdateCheck,
  UpdateSettings,
  UsageStats,
  WorkspaceFile,
  WorkspaceListing,
} from "@/lib/types";

/**
 * Read a download name from Content-Disposition. RFC 5987's filename* is
 * preferred because it preserves UTF-8 names; older filename remains the
 * fallback for clients that do not understand it.
 */
export function downloadFilename(contentDisposition: string, fallback: string): string {
  const encoded = contentDisposition.match(/(?:^|;)\s*filename\*\s*=\s*UTF-8''([^;]+)/i)?.[1];
  if (encoded) {
    try {
      return decodeURIComponent(encoded.replace(/^"|"$/g, ""));
    } catch {
      // Fall through to the legacy token when a malformed header is received.
    }
  }
  const legacy = contentDisposition.match(/(?:^|;)\s*filename\s*=\s*(?:"([^"]*)"|([^;\s]+))/i);
  return (legacy?.[1] ?? legacy?.[2] ?? fallback).trim() || fallback;
}

function getToken(): string | null {
  if (typeof window === "undefined") return null;
  return localStorage.getItem("artex_token");
}

let basicAuthReloading = false;
let basicAuthProbe: Promise<void> | null = null;

// Renew the outer gate through a page navigation, where the browser can send
// Basic credentials without replacing an API request's Bearer authorization.
// Keep the admin token and collapse concurrent failures into one reload.
export async function apiFetch(input: string, init?: RequestInit): Promise<Response> {
  if (basicAuthReloading) throw new Error("Access verification has expired and is being revalidated");
  const response = await fetch(input, init);
  if (basicAuthReloading) throw new Error("Access verification has expired and is being revalidated");
  if (response.status === 401 && response.headers.get("X-Artex-Auth") === "basic") {
    basicAuthReloading = true;
    window.location.reload();
    throw new Error("Access verification has expired and is being revalidated");
  }
  return response;
}

export interface BackupStatus {
  // Backups that have been uploaded and are waiting to be restored upon restart.
  pending: boolean;
  // The recovery result performed during this startup; null when recovery is not performed.
  last_restore: {
    id?: string;
    applied: boolean;
    error?: string;
    at: string;
    source_version?: string;
    backup_created_at?: string;
  } | null;
}

export type McpServerScope = "read" | "task:create" | "task:control";

export interface McpServerSettings {
  enabled: boolean;
  path: string;
  basic_auth_enabled: boolean;
  allowed_ips: string[];
  trusted_proxies: string[];
  // The source address of the current administrator request is parsed by the server according to the same set of rules of /mcp.
  client_ip?: string;
}

export interface McpServerToken {
  id: number;
  name: string;
  token_prefix: string;
  scopes: McpServerScope[];
  company_ids: number[];
  max_active_tasks: number;
  max_tasks_per_hour: number;
  expires_at: string | null;
  last_used_at: string | null;
  revoked_at: string | null;
  created_at: string;
}

export interface McpServerTokenInput {
  name: string;
  scopes: McpServerScope[];
  company_ids: number[];
  max_active_tasks: number;
  max_tasks_per_hour: number;
  expires_in_days: number;
}

export interface McpServerAuditEntry {
  id: number;
  token_id: number;
  token_name: string;
  tool: string;
  args: string;
  ok: boolean;
  result: string;
  remote_addr: string;
  duration_ms: number;
  created_at: string;
}

export class ApiError extends Error {
  constructor(
    message: string,
    public readonly code?: string,
    public readonly params?: Record<string, unknown>,
  ) {
    super(message);
    this.name = "ApiError";
  }
}

export async function http<T>(path: string, init?: RequestInit): Promise<T> {
  if (MOCK) return mockHandle<T>(init?.method ?? "GET", path, init?.body ?? null);
  const token = getToken();
  const r = await apiFetch(`/api${path}`, {
    ...init,
    headers: {
      ...(init?.body ? { "Content-Type": "application/json" } : {}),
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(init?.headers as Record<string, string> | undefined),
    },
  });
  if (!r.ok) {
    const fallback = r.status === 401 ? "Unauthorized" : `${init?.method ?? "GET"} ${path}: ${r.status}`;
    let message = fallback;
    let code: string | undefined = r.status === 401 ? "unauthorized" : undefined;
    let params: Record<string, unknown> | undefined;
    try {
      const payload = (await r.json()) as { error?: unknown; code?: unknown; params?: unknown };
      if (typeof payload.error === "string" && payload.error.trim()) {
        message = payload.error.trim();
      }
      if (typeof payload.code === "string") code = payload.code;
      if (payload.params && typeof payload.params === "object" && !Array.isArray(payload.params)) {
        params = payload.params as Record<string, unknown>;
      }
    } catch {
      // Keep the status-based fallback for empty or non-JSON error responses.
    }
    if (r.status === 401 && typeof window !== "undefined") {
      localStorage.removeItem("artex_token");
      document.cookie = "artex_token=; path=/; max-age=0";
      window.location.href = "/login";
    }
    throw new ApiError(message, code, params);
  }
  if (r.status === 204) return undefined as T;
  return r.json();
}

// sseUrl builds a URL for Server-Sent Events streams.
//
// Production (static export / Docker): the Go backend serves the web UI *and* the
// SSE streams on the same port, so we default to a same-origin (relative) URL.
// This is what makes reverse-proxy deploys work: a page loaded from
// https://<domain>/ connects to https://<domain>/api/..., which the proxy forwards
// to the backend — no need to expose :8787 publicly. Hardcoding :8787 here used to
// break exactly that (https://<domain>:8787/... is unreachable when only 443 is open).
//
// Dev (next dev): SSE must NOT go through the Next.js `/api` rewrite — that proxy
// buffers the streamed response, so event frames never reach the browser (the
// EventSource opens but receives 0 messages). So in dev only we connect straight
// to the Go backend on :8787, whose CORS is open.
//
// Override either default with NEXT_PUBLIC_SSE_BASE (set it to "" to force same-origin).
// Token is appended as ?token= because SSE can't carry cookies cross-origin.
// mockReport returns a canned Markdown report for the demo.
function mockReport(_task?: string): string {
  return `#ARTEX Penetration Testing Report — Acme Corp

## Overview
- Scope: acme.com (including www/admin/api/shop/vpn subdomain)
- Confirmed findings: 6 (high risk 3 · medium risk 3 · low risk 2)
- Engine mode: exploring

## Key findings
1. **[High] Backend default password** admin.acme.com admin/admin123 → can completely take over the backend.
2. **[High] SQL Injection** www.acme.com/search?q= → Readable acme_prod library.
3. **[High] IDOR** api.acme.com/v1/orders?id= → Can read other people’s orders (including mobile phone number/address) without permission.
4. **[Medium] Reflected XSS**, **Exposed .git source code**, **No login rate limit**.

## Suggestions
- Forced password change in the background + enable MFA and block default passwords.
- search interface parameterized query, output encoding.
- API adds object-level authorization verification (IDOR) and replaces strong JWT keys.

> (demo) This report is generated from mock data and is only used for interface demonstration.`;
}

export function sseUrl(path: string): string {
  const base =
    process.env.NEXT_PUBLIC_SSE_BASE ??
    (process.env.NODE_ENV !== "production" && typeof window !== "undefined"
      ? `${window.location.protocol}//${window.location.hostname}:8787`
      : "");
  const token = getToken();
  const sep = path.includes("?") ? "&" : "?";
  return token ? `${base}${path}${sep}token=${encodeURIComponent(token)}` : `${base}${path}`;
}

export function openSSE(path: string): EventSource {
  const url = sseUrl(path);
  const target = new URL(url, window.location.href);
  // Same-origin streams already send cookies. Only opt into cross-port cookies
  // for the local Next/Go dev pair; keep custom remote SSE endpoints unchanged.
  const local = ["localhost", "127.0.0.1", "[::1]"].includes(target.hostname);
  const source = new EventSource(url, { withCredentials: local && target.hostname === window.location.hostname });
  source.addEventListener("error", () => {
    // EventSource hides the response status. Probe a same-origin auth endpoint
    // to distinguish an expired gate from an ordinary stream/network failure.
    if (basicAuthProbe !== null || basicAuthReloading) return;
    basicAuthProbe = apiFetch("/api/auth/status", { cache: "no-store" })
      .then(() => undefined)
      .catch(() => undefined)
      .finally(() => {
        basicAuthProbe = null;
      });
  });
  return source;
}

const get = <T>(p: string) => http<T>(p);
const post = <T>(p: string, body?: unknown) =>
  http<T>(p, { method: "POST", body: body ? JSON.stringify(body) : undefined });
const put = <T>(p: string, body?: unknown) =>
  http<T>(p, { method: "PUT", body: body ? JSON.stringify(body) : undefined });
const patch = <T>(p: string, body?: unknown) =>
  http<T>(p, { method: "PATCH", body: body ? JSON.stringify(body) : undefined });
const del = <T>(p: string, body?: unknown) =>
  http<T>(p, { method: "DELETE", body: body ? JSON.stringify(body) : undefined });

// Go serializes nil slices as JSON null — coerce to [].
const arr = <T>(x: T[] | null | undefined): T[] => x ?? [];

// Empty Go slices can arrive as null from older servers. Keep proxy-pool
// consumers safe across initial load, import, and health-check refreshes.
function normalizeProxyPool<T extends { entries: ProxyPoolEntry[]; switch_log: ProxySwitchLog[] }>(pool: T): T {
  return { ...pool, entries: arr(pool.entries), switch_log: arr(pool.switch_log) };
}

const tq = (task?: string, sep: "?" | "&" = "?") => (task ? `${sep}task=${encodeURIComponent(task)}` : "");

// findingFilterParams serializes the filter conditions of the discovery page into a query string. list/group/
// Asset tree/export share the same copy, new filter items are only changed here (the backend only parses this copy).
function findingFilterParams(q: Omit<FindingQuery, "page" | "pageSize">): URLSearchParams {
  const p = new URLSearchParams();
  if (q.severity && q.severity !== "all") p.set("severity", q.severity);
  if (q.status && q.status !== "all") p.set("status", q.status);
  if (q.vulnclass && q.vulnclass !== "all") p.set("vulnclass", q.vulnclass);
  if (q.task && q.task !== "all") p.set("task_id", q.task);
  if (q.query?.trim()) p.set("q", q.query.trim());
  if (q.sort) p.set("sort", q.sort);
  if (q.timeDirection) p.set("time_direction", q.timeDirection);
  if (q.from) p.set("from", q.from);
  if (q.to) p.set("to", q.to);
  if (q.assetScope) p.set("asset_scope", q.assetScope);
  return p;
}

function interceptPageQuery(page: number, size: number, filter: InterceptApprovalFilter) {
  const query = new URLSearchParams({ page: String(page), size: String(size) });
  if (filter.status) query.set("status", filter.status);
  if (filter.decision_source) query.set("decision_source", filter.decision_source);
  if (filter.q?.trim()) query.set("q", filter.q.trim());
  if (filter.from) query.set("from", filter.from);
  if (filter.to) query.set("to", filter.to);
  return query.toString();
}

export type ScheduleInput = {
  name: string;
  enabled?: boolean;
  timezone_mode?: "beijing" | "system";
  schedule_type: "once" | "weekly";
  run_date?: string;
  end_date?: string;
  weekdays?: number[];
  start_time: string;
  end_time?: string;
  start_immediately?: boolean;
  proxy_mode?: "inherit" | "direct" | "pool" | "proxy" | string;
  proxy_pool_id?: string;
  proxy_url?: string;
  task_ids: number[];
};

function schedulePayload(input: ScheduleInput) {
  return {
    name: input.name,
    enabled: input.enabled ?? true,
    timezone_mode: input.timezone_mode ?? "beijing",
    schedule_type: input.schedule_type,
    run_date: input.run_date ?? "",
    end_date: input.end_date ?? "",
    weekdays: input.weekdays ?? [],
    start_time: input.start_time,
    end_time: input.end_time ?? "",
    start_immediately: input.start_immediately ?? false,
    proxy_mode: input.proxy_mode ?? "inherit",
    proxy_pool_id: input.proxy_pool_id ?? "",
    proxy_url: input.proxy_url ?? "",
    task_ids: input.task_ids,
  };
}

export const api = {
  // The health check is protected by optional Basic Auth and does not return the app name or version; the version number is only available to logged-in administrators.
  health: () => get<{ ok: boolean }>("/health"),
  version: () => http<{ version: string }>("/version", { cache: "no-store" }),
  systemMetrics: () => get<SystemMetrics>("/system/metrics"),

  // ---- One-click backup/restore ----
  backupStatus: () => get<BackupStatus>("/system/backup/status"),
  // The backup package may be several gigabytes in size: just like the task file download, the HEAD is used to verify the login first, and then it is handed over to the browser for direct downloading (cookie authentication) without reading it into the memory.
  downloadBackup: async () => {
    if (MOCK) throw new ApiError("Demo mode does not support backup and recovery", "demo_backup_disabled");
    const token = getToken();
    const response = await apiFetch("/api/system/backup/export", {
      method: "HEAD",
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (!response.ok) {
      const code = response.headers.get("X-Artex-Error-Code") ?? (response.status === 409 ? "backup_busy" : undefined);
      throw new ApiError(`HEAD /system/backup/export: ${response.status}`, code);
    }
    const a = document.createElement("a");
    a.href = "/api/system/backup/export";
    document.body.appendChild(a);
    a.click();
    a.remove();
  },
  restoreBackup: (file: File) =>
    http<{ ok: boolean; restore_id: string; version: string; created_at: string }>("/system/backup/restore", {
      method: "POST",
      body: file,
      headers: { "Content-Type": "application/octet-stream" },
    }),

  // ---- auth ----
  authStatus: () => get<{ initialized: boolean }>("/auth/status"),
  login: (username: string, password: string) => post<{ token: string }>("/auth/login", { username, password }),
  initPassword: (password: string) => post<{ token: string }>("/auth/init", { password }),
  changePassword: (oldPassword: string, newPassword: string) =>
    post<{ ok: boolean }>("/auth/change-password", { old_password: oldPassword, new_password: newPassword }),

  // ---- tasks ----
  tasks: () =>
    get<{
      tasks: Task[];
      active: string;
      total?: number;
      all_total?: number;
      page?: number;
      page_size?: number;
      has_more?: boolean;
      status_counts?: Record<string, number>;
    }>("/tasks").then((r) => ({
      tasks: arr(r.tasks),
      active: r.active ?? "",
      total: r.total ?? arr(r.tasks).length,
      all_total: r.all_total ?? r.total ?? arr(r.tasks).length,
      page: r.page ?? 1,
      page_size: r.page_size ?? arr(r.tasks).length,
      has_more: r.has_more ?? false,
      status_counts: r.status_counts,
    })),
  tasksPage: (opts?: {
    page?: number;
    limit?: number;
    q?: string;
    status?: string;
    category?: string;
    sort?: string;
    direction?: string;
  }) => {
    const p = new URLSearchParams();
    if (opts?.page != null) p.set("page", String(opts.page));
    if (opts?.limit != null) p.set("limit", String(opts.limit));
    if (opts?.q?.trim()) p.set("q", opts.q.trim());
    if (opts?.status && opts.status !== "all") p.set("status", opts.status);
    if (opts?.category && opts.category !== "all") p.set("category", opts.category);
    if (opts?.sort) p.set("sort", opts.sort);
    if (opts?.direction) p.set("direction", opts.direction);
    const qs = p.toString();
    return get<{
      tasks: Task[];
      active: string;
      total?: number;
      all_total?: number;
      page?: number;
      page_size?: number;
      has_more?: boolean;
      status_counts?: Record<string, number>;
    }>(`/tasks${qs ? `?${qs}` : ""}`).then((r) => {
      const list = arr(r.tasks);
      return {
        tasks: list,
        active: r.active ?? "",
        total: r.total ?? list.length,
        all_total: r.all_total ?? r.total ?? list.length,
        page: r.page ?? opts?.page ?? 1,
        page_size: r.page_size ?? opts?.limit ?? list.length,
        has_more: r.has_more ?? false,
        status_counts: r.status_counts,
      };
    });
  },
  task: (id: string) => get<Task>(`/tasks/${encodeURIComponent(id)}`),
  createTask: (input: {
    name?: string;
    remark?: string;
    categoryId?: number;
    description: string;
    goal: string;
    llmProfileIds?: number[];
    sourceTaskIds?: string[];
    companyIds?: number[];
    timeoutSeconds?: number;
    noResultSeconds?: number;
    noResultMinFindings?: number;
    noResultMinSeverity?: "" | "low" | "medium" | "high" | "critical";
    seedFirstIntent?: boolean;
    planHeartbeatSeconds?: number;
    shareGlobalAssets?: boolean;
    coverageEnabled?: boolean;
    workerCount?: number;
    interceptRules?: AssetInterceptRuleInput[];
    schedule?: ScheduleInput;
    proxyRoute?: { mode: "inherit" | "direct" | "pool" | "proxy"; proxy_pool_id?: string; proxy_url?: string; note?: string };
  }) =>
    post<Task>("/tasks", {
      name: input.name ?? "",
      remark: input.remark ?? "",
      category_id: input.categoryId ?? null,
      description: input.description,
      goal: input.goal,
      llm_profile_ids: input.llmProfileIds ?? [],
      source_task_ids: input.sourceTaskIds ?? [],
      company_ids: input.companyIds ?? [],
      timeout_seconds: input.timeoutSeconds ?? 0,
      no_result_seconds: input.noResultSeconds ?? 0,
      no_result_min_findings: input.noResultMinFindings ?? 1,
      no_result_min_severity: input.noResultMinSeverity ?? "",
      seed_first_intent: input.seedFirstIntent ?? false,
      plan_heartbeat_seconds: input.planHeartbeatSeconds ?? 0, // 0 = backend normalized to default 600 (10min)
      share_global_assets: input.shareGlobalAssets ?? false,
      coverage_enabled: input.coverageEnabled ?? true, // On by default; false=turn off asset coverage function
      worker_count: input.workerCount ?? 0, // 0 = use global default workers
      intercept_rules: input.interceptRules ?? [], // Task-level asset interception rules
      schedule: input.schedule ? schedulePayload(input.schedule) : undefined,
      proxy_route: input.proxyRoute && input.proxyRoute.mode !== "inherit" ? input.proxyRoute : undefined,
    }),
  schedulesWithMeta: (opts?: { page?: number; limit?: number; q?: string }) => {
    const p = new URLSearchParams();
    if (opts?.page != null) p.set("page", String(opts.page));
    if (opts?.limit != null) p.set("limit", String(opts.limit));
    if (opts?.q?.trim()) p.set("q", opts.q.trim());
    const qs = p.toString();
    return get<{
      schedules: TaskSchedule[];
      total?: number;
      page?: number;
      page_size?: number;
      has_more?: boolean;
      server_time?: string;
      server_timezone?: string;
      server_utc_offset_minutes?: number;
    }>(`/schedules${qs ? `?${qs}` : ""}`).then((r) => {
      const list = arr(r.schedules);
      return {
        schedules: list,
        total: r.total ?? list.length,
        page: r.page ?? opts?.page ?? 1,
        page_size: r.page_size ?? opts?.limit ?? list.length,
        has_more: r.has_more ?? false,
        server_time: r.server_time,
        server_timezone: r.server_timezone,
        server_utc_offset_minutes: r.server_utc_offset_minutes,
      };
    });
  },
  schedules: () => get<{ schedules: TaskSchedule[] }>("/schedules").then((r) => arr(r.schedules)),
  renameSchedule: (id: number, name: string) => patch<TaskSchedule>(`/schedules/${id}/metadata`, { name }),
  updateScheduleRemark: (id: number, remark: string) => patch<TaskSchedule>(`/schedules/${id}/remark`, { remark }),
  schedule: (id: number) => get<TaskSchedule>(`/schedules/${id}`),
  createSchedule: (input: ScheduleInput) => post<TaskSchedule>("/schedules", schedulePayload(input)),
  updateSchedule: (id: number, input: ScheduleInput) => patch<TaskSchedule>(`/schedules/${id}`, schedulePayload(input)),
  deleteSchedule: (id: number) => del<{ ok: boolean }>(`/schedules/${id}`),
  pauseSchedule: (id: number) => post<{ ok: boolean }>(`/schedules/${id}/pause`, {}),
  resumeSchedule: (id: number) => post<{ ok: boolean }>(`/schedules/${id}/resume`, {}),
  runScheduleNow: (id: number) =>
    post<{ ok: boolean; started: number; errors?: string[] }>(`/schedules/${id}/run-now`, {}),
  taskCategories: () => get<{ categories: TaskCategory[] }>("/task-categories").then((r) => arr(r.categories)),
  updateTask: (
    id: string,
    input: { name?: string; pinned?: boolean; remark?: string; share_global_assets?: boolean; worker_count?: number },
  ) => patch<Task>(`/tasks/${id}`, input),
  renameTask: (id: string, name: string) => patch<Task>(`/tasks/${id}`, { name }),
  pinTask: (id: string, pinned: boolean) => patch<Task>(`/tasks/${id}`, { pinned }),
  createTaskCategory: (name: string) => post<TaskCategory>("/task-categories", { name }),
  renameTaskCategory: (id: number, name: string) => patch<TaskCategory>(`/task-categories/${id}`, { name }),
  deleteTaskCategory: (id: number) => del<{ deleted: number }>(`/task-categories/${id}`),
  updateTaskCategory: (taskId: string, categoryId?: number) =>
    patch<Task>(`/tasks/${taskId}/category`, { category_id: categoryId ?? null }),
  // categoryId omitted/undefined = removed from category (backend receives null)
  updateTasksCategory: (taskIds: string[], categoryId?: number) =>
    post<{ items: BatchCategoryItem[]; category: TaskCategory | null }>("/tasks/category/batch", {
      task_ids: taskIds,
      category_id: categoryId ?? null,
    }),
  taskTemplates: () => get<{ templates: TaskTemplate[] }>("/task-templates").then((r) => arr(r.templates)),
  createTaskTemplate: (
    input: Pick<
      TaskTemplate,
      "name" | "description" | "goal" | "remark" | "category_id" | "intercept_rules" | "worker_count"
    >,
  ) => post<TaskTemplate>("/task-templates", input),
  updateTaskTemplate: (
    id: number,
    input: Partial<
      Pick<
        TaskTemplate,
        "name" | "description" | "goal" | "remark" | "category_id" | "intercept_rules" | "worker_count"
      >
    >,
  ) => patch<TaskTemplate>(`/task-templates/${id}`, input),
  deleteTaskTemplate: (id: number) => del<{ deleted: number }>(`/task-templates/${id}`),
  updateTaskLLMProfiles: (id: string, llmProfileIds: number[], activeLLMProfileId?: number) =>
    put<{
      id: string;
      llm_profile_ids: number[];
      active_llm_profile_id?: number;
      llm_failover_state: string;
      reopened_intents: number;
      switch_event?: Activity;
    }>(`/tasks/${id}/llm`, {
      llm_profile_ids: llmProfileIds,
      active_llm_profile_id: activeLLMProfileId ?? null,
    }),
  deleteTask: (id: string, options: DeleteTaskOptions) => del<DeleteTaskResult>(`/tasks/${id}`, options),
  controlTask: (id: string, action: "pause" | "resume") =>
    post<{ id: string; paused: boolean; queued: boolean; status: string }>(`/tasks/${id}/control`, { action }),
  controlTasksBatch: (taskIds: string[], action: "pause" | "resume") =>
    post<{ items: BatchControlItem[] }>("/tasks/control/batch", { task_ids: taskIds, action }),
  taskArchives: (input?: { page?: number; size?: number; q?: string; state?: string }) => {
    const query = new URLSearchParams();
    query.set("page", String(input?.page ?? 1));
    query.set("size", String(input?.size ?? 20));
    if (input?.q) query.set("q", input.q);
    if (input?.state) query.set("state", input.state);
    return get<TaskArchivePage>(`/task-archives?${query.toString()}`).then((response) => ({
      ...response,
      items: arr(response.items),
    }));
  },
  taskArchive: (id: number) => get<TaskArchive>(`/task-archives/${id}`),
  archiveTask: (id: string) => post<TaskArchive>(`/tasks/${id}/archive`),
  archiveTasks: (taskIds: string[]) =>
    post<{ items: ArchiveBatchItem[] }>("/tasks/archive/batch", { task_ids: taskIds }),
  restoreTaskArchive: (id: number) => post<TaskArchive>(`/task-archives/${id}/restore`),
  restoreTaskArchives: (archiveIds: number[]) =>
    post<{ items: ArchiveBatchItem[] }>("/task-archives/restore/batch", { archive_ids: archiveIds }),
  deleteTaskArchive: (id: number) => del<TaskArchive>(`/task-archives/${id}`),
  deleteTaskArchives: (archiveIds: number[]) =>
    post<{ items: ArchiveBatchItem[] }>("/task-archives/delete/batch", { archive_ids: archiveIds }),
  controlIntent: (
    taskId: string,
    intentId: string,
    action: "pause" | "resume" | "cancel",
    reason?: string,
    // cancel Special: soft (default, false deletion, intent to set deleted + record deletion reason) | hard (true deletion, cascade removal of exclusive descendants).
    mode?: "soft" | "hard",
  ) =>
    post<{
      id: number;
      state: "paused" | "open" | "deleted" | "";
      deleted?: { intents: number; facts: number; findings: number; activities: number };
    }>(`/tasks/${taskId}/intents/${intentId}/control`, { action, reason: reason ?? "", mode: mode ?? "soft" }),
  sendWorkerMessage: (taskId: string, intentId: string, message: string, requestId: string) =>
    post<{
      id: number;
      state: "running";
      accepted: true;
      request_id: string;
    }>(`/tasks/${taskId}/intents/${intentId}/messages`, { message, request_id: requestId }),
  taskLLMResolution: (id: string) => get<TaskLLMResolutions>(`/tasks/${id}/llm/resolution`),
  // Rerun an unsuccessful intention (blocked/exhausted/stopped): Set it back to open, the worker will claim it again and run again.
  rerunIntent: (taskId: string, intentId: string) =>
    post<{ id: string; reopened: number }>(`/tasks/${taskId}/intents/${intentId}/rerun`),
  // Rerun this task in batches with all blocked intentions (retry all with one click when a network/LLM disconnection causes multiple blocked messages).
  rerunBlocked: (taskId: string) => post<{ id: string; reopened: number }>(`/tasks/${taskId}/intents/rerun-blocked`),
  setActive: (id: string) => post<{ active: string }>("/active", { id }),
  // ---- stats ----
  stats: (task?: string) => get<Stats>(`/stats${tq(task)}`),
  // Asset test coverage (rough estimate, for reference): the proportion of assets in the scope that have been touched by fact + the total number by type/tested.
  taskCoverage: (id: string) =>
    get<{
      enabled: boolean; // Whether the asset coverage function is enabled; when false, the remaining fields have zero values.
      scope_rows: number;
      denominator: number;
      tested: number;
      pct: number | null;
      by_type: { type: string; total: number; tested: number }[];
    }>(`/tasks/${id}/coverage`),
  // Asset coverage map: all assets within the scope + root domain name/company node used for connection, including tested/in_scope.
  taskCoverageGraph: (id: string) => get<CoverageGraphData>(`/tasks/${id}/coverage-graph`),
  startTopologyMapping: (id: string) =>
    post<{ status: string; agent_key: string; conversation_id: number }>(`/tasks/${id}/topology-mapping`, {}),
  topologyMappingStatus: (id: string) =>
    get<{ running: boolean; conversation_id?: number }>(`/tasks/${id}/topology-mapping/status`),
  // Global llm_usage aggregation (new version of token view on the dashboard): total amount by profile + bucket by day.
  usageStats: (days = 365) => get<UsageStats>(`/tokens/usage?days=${days}`),
  // ---- Management by Objectives (Overview)----
  // All goals of this task (text/vulnclass/state).
  taskGoals: (id: string) =>
    get<{ goals: TaskGoal[] | null }>(`/tasks/${id}/goals`).then((response) => ({ goals: arr(response.goals) })),
  // Manually add goals: write to the map and notify the planner, resurrection tasks.
  addGoal: (id: string, text: string, vulnclass?: string) =>
    post<TaskGoal>(`/tasks/${id}/goals`, { text, vulnclass: vulnclass ?? "" }),
  // Manually modify the target text (and vulnclass): notify the planner "change from old to new" and resurrect the task.
  updateGoal: (id: string, goalId: string, text: string, vulnclass?: string) =>
    patch<TaskGoal>(`/tasks/${id}/goals/${goalId}`, { text, vulnclass: vulnclass ?? "" }),
  // Manual deletion of the target (hard deletion): Notify the planner to delete the task without resurrection.
  deleteGoal: (id: string, goalId: string) => del<{ ok: boolean }>(`/tasks/${id}/goals/${goalId}`),

  // ----Operational Constraint Management (Overview)----
  // All operational constraints (allow/deny) for this task.
  taskConstraints: (id: string) =>
    get<{ constraints: TaskConstraint[] | null }>(`/tasks/${id}/constraints`).then((response) => ({
      constraints: arr(response.constraints),
    })),
  // Add new constraints (without notifying the planner, the next round of planning will read them naturally).
  addConstraint: (id: string, text: string, kind: TaskConstraint["kind"]) =>
    post<TaskConstraint>(`/tasks/${id}/constraints`, { text, kind }),
  // Modify constraints (text + allow/deny).
  updateConstraint: (id: string, constraintId: string, text: string, kind: TaskConstraint["kind"]) =>
    patch<TaskConstraint>(`/tasks/${id}/constraints/${constraintId}`, { text, kind }),
  // Remove constraints.
  deleteConstraint: (id: string, constraintId: string) =>
    del<{ ok: boolean }>(`/tasks/${id}/constraints/${constraintId}`),

  // ----Task-level asset blocking/allowing rules (overview)----
  taskInterceptRules: (id: string) =>
    get<{ rules: AssetInterceptRule[] | null }>(`/tasks/${id}/intercept-rules`).then((r) => arr(r.rules)),
  createTaskInterceptRule: (id: string, rule: AssetInterceptRuleInput) =>
    post<AssetInterceptRule>(`/tasks/${id}/intercept-rules`, rule),
  updateTaskInterceptRule: (id: string, ruleId: number, rule: AssetInterceptRuleInput) =>
    put<AssetInterceptRule>(`/tasks/${id}/intercept-rules/${ruleId}`, rule),
  deleteTaskInterceptRule: (id: string, ruleId: number) =>
    del<{ deleted: boolean }>(`/tasks/${id}/intercept-rules/${ruleId}`),
  toggleTaskInterceptRule: (id: string, ruleId: number, enabled: boolean) =>
    post<{ ok: boolean; enabled: boolean }>(`/tasks/${id}/intercept-rules/${ruleId}/toggle`, { enabled }),

  // List of test scopes for this task (including scopes inherited from the source task).
  taskScope: (id: string) => get<{ scope: TaskScopeRow[] }>(`/tasks/${id}/scope`),
  // Manually add a test range (kind=company/root_domain/subdomain/ip/cidr).
  addTaskScope: (id: string, kind: string, value: string, reason?: string) =>
    post<TaskScopeRow>(`/tasks/${id}/scope`, { kind, value, reason }),
  // Delete a test range for this task.
  deleteTaskScope: (id: string, scopeId: number) => del<{ ok: boolean }>(`/tasks/${id}/scope/${scopeId}`),
  // The intent/fact/finding associated with an asset in this task (used in the overlay node drawer).
  taskAssetRefs: (id: string, assetId: number) => get<CoverageAssetRefs>(`/tasks/${id}/asset-refs?asset_id=${assetId}`),

  taskFiles: (id: string, path = "") => get<TaskFileListing>(`/tasks/${id}/files?path=${encodeURIComponent(path)}`),
  taskFilesAll: (id: string) => get<TaskFileListing>(`/tasks/${id}/files/all`),
  taskFileRead: (id: string, path: string) =>
    get<WorkspaceFile>(`/tasks/${id}/files/read?path=${encodeURIComponent(path)}`),
  // Browser downloads stream to disk using the same auth cookie as SSE. Avoid
  // fetching ZIPs into a Blob, which would buffer the entire archive in memory.
  taskFileDownload: async (id: string, path: string, archive = false) => {
    const action = archive ? "archive" : "download";
    if (!MOCK) {
      const token = getToken();
      const response = await apiFetch(`/api/tasks/${id}/files/${action}?path=${encodeURIComponent(path)}`, {
        method: "HEAD",
        headers: token ? { Authorization: `Bearer ${token}` } : {},
      });
      if (!response.ok) throw new Error(response.status === 404 ? "taskFiles.unavailable" : "taskFiles.failed");
    }
    const a = document.createElement("a");
    a.href = MOCK ? mockTaskFileURL(path, action) : `/api/tasks/${id}/files/${action}?path=${encodeURIComponent(path)}`;
    a.download = archive ? `${path.split("/").pop() || `task-${id}`}.zip` : path.split("/").pop() || "download";
    document.body.appendChild(a);
    a.click();
    a.remove();
    if (MOCK && a.href.startsWith("blob:")) setTimeout(() => URL.revokeObjectURL(a.href), 60_000);
  },
  taskFilePreview: (id: string, path: string) =>
    MOCK ? mockTaskFileURL(path, "preview") : `/api/tasks/${id}/files/preview?path=${encodeURIComponent(path)}`,

  // ---- workspace file manager (workDir) ----
  workspaceList: (path = "") => get<WorkspaceListing>(`/workspace/list?path=${encodeURIComponent(path)}`),
  workspaceRead: (path: string) => get<WorkspaceFile>(`/workspace/read?path=${encodeURIComponent(path)}`),
  workspaceWrite: (path: string, content: string) =>
    post<{ ok: boolean; path: string }>(`/workspace/write`, { path, content }),
  workspaceMkdir: (path: string) => post<{ ok: boolean; path: string }>(`/workspace/mkdir`, { path }),
  workspaceDelete: (path: string) => del<{ ok: boolean }>(`/workspace/delete?path=${encodeURIComponent(path)}`),
  workspaceUpload: async (dir: string, files: File[]) => {
    if (MOCK) return { uploaded: files.length };
    const fd = new FormData();
    for (const f of files) fd.append("file", f);
    const token = getToken();
    const r = await apiFetch(`/api/workspace/upload?path=${encodeURIComponent(dir)}`, {
      method: "POST",
      headers: { ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      body: fd,
    });
    if (!r.ok) throw new Error(`Upload failed: ${r.status}`);
    return r.json() as Promise<{ uploaded: number }>;
  },
  workspaceDownload: async (path: string) => {
    let blob: Blob;
    let contentDisposition = "";
    if (MOCK) {
      blob = new Blob([`(demo) Example of download content for ${path}.`], { type: "text/plain" });
    } else {
      const token = getToken();
      const r = await apiFetch(`/api/workspace/download?path=${encodeURIComponent(path)}`, {
        headers: { ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      });
      if (!r.ok) throw new Error(`Download failed: ${r.status}`);
      contentDisposition = r.headers.get("Content-Disposition") ?? "";
      blob = await r.blob();
    }
    const objUrl = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = objUrl;
    a.download = downloadFilename(contentDisposition, path.split("/").pop() || "download");
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(objUrl);
  },

  // ---- assets ----
  // Server-side paginated: pass limit/offset, get back the page + full match total.
  assets: (type = "", limit = 50, offset = 0) =>
    get<{ count: number; total: number; assets: Asset[] }>(`/assets?type=${type}&limit=${limit}&offset=${offset}`).then(
      (r) => ({ assets: r?.assets ?? [], total: r?.total ?? r?.count ?? 0 }),
    ),
  searchAssets: (dsl: string, type = "", limit = 50, offset = 0) =>
    get<{ count: number; total: number; assets: Asset[] }>(
      `/assets?dsl=${encodeURIComponent(dsl)}${type ? `&type=${encodeURIComponent(type)}` : ""}&limit=${limit}&offset=${offset}`,
    ).then((r) => ({ assets: r?.assets ?? [], total: r?.total ?? r?.count ?? 0 })),
  assetCounts: (taskId = "") =>
    get<Record<string, number>>(`/assets/counts${taskId ? `?task_id=${encodeURIComponent(taskId)}` : ""}`),
  deleteAssets: (ids: number[]) =>
    http<{ deleted: number }>("/assets", { method: "DELETE", body: JSON.stringify({ ids }) }),
  // task-scoped view of the same endpoint — server-side paginated like `assets`
  taskAssets: (taskId: string, type = "", limit = 50, offset = 0) =>
    get<{ count: number; total: number; assets: Asset[] }>(
      `/assets?task_id=${encodeURIComponent(taskId)}&type=${encodeURIComponent(type)}&limit=${limit}&offset=${offset}`,
    ).then((r) => ({ assets: r?.assets ?? [], total: r?.total ?? r?.count ?? 0 })),
  // DSL search scoped to a task — the backend forces the task_id filter, so it
  // always stays within that task's assets (same DSL grammar as `searchAssets`).
  searchTaskAssets: (taskId: string, dsl: string, type = "", limit = 50, offset = 0) =>
    get<{ count: number; total: number; assets: Asset[] }>(
      `/assets?task_id=${encodeURIComponent(taskId)}&dsl=${encodeURIComponent(dsl)}&type=${encodeURIComponent(type)}&limit=${limit}&offset=${offset}`,
    ).then((r) => ({ assets: r?.assets ?? [], total: r?.total ?? r?.count ?? 0 })),
  attachTaskAssets: (taskId: string, assetIds: number[], sourceSummary: string) =>
    post<TaskAssetMutation>(`/tasks/${taskId}/assets`, {
      asset_ids: assetIds,
      source_summary: sourceSummary,
    }),
  registerTaskAssetScopes: (taskId: string, scope: CompanyScopeRule[]) =>
    post<TaskAssetScopeMutation>(`/tasks/${taskId}/assets`, { scope }),
  detachTaskAsset: (taskId: string, assetId: number) => del<{ detached: number }>(`/tasks/${taskId}/assets/${assetId}`),
  taskIntentAssets: (taskId: string) =>
    get<{ assets: IntentAsset[] }>(`/tasks/${taskId}/intent-assets`).then((r) => arr(r.assets)),

  // ---- companies (enterprise + asset scope; sole source of ownership) ----
  companies: () => get<Company[]>("/companies").then(arr),
  companiesPage: (opts?: { page?: number; limit?: number; q?: string }) => {
    const p = new URLSearchParams();
    p.set("page", String(opts?.page ?? 1));
    p.set("limit", String(opts?.limit ?? 50));
    if (opts?.q?.trim()) p.set("q", opts.q.trim());
    return get<{
      items?: Company[];
      companies?: Company[];
      total?: number;
      page?: number;
      page_size?: number;
      has_more?: boolean;
    }>(`/companies?${p.toString()}`).then((r) => {
      const list = arr(r.items ?? r.companies);
      return {
        items: list,
        companies: list,
        total: r.total ?? list.length,
        page: r.page ?? opts?.page ?? 1,
        page_size: r.page_size ?? opts?.limit ?? list.length,
        has_more: r.has_more ?? false,
      };
    });
  },
  createCompany: (name: string, scope: CompanyScopeRule[]) =>
    post<{ id: number; created: boolean; scope_added?: number; scope_invalid?: number; scope_errors?: string[] }>(
      "/companies",
      {
        name,
        scope,
      },
    ),
  addCompanyScope: (id: number, scope: CompanyScopeRule[], reason = "") =>
    post<CompanyScopeMutation>(`/companies/${id}/scope`, {
      scope,
      reason,
    }),
  updateCompanyScope: (id: number, scope: CompanyScopeRule[], reason = "") =>
    post<CompanyScopeMutation>(`/companies/${id}/scope`, {
      scope,
      reason,
      reset: true,
    }),
  deleteCompany: (id: number, deleteAssets = false) =>
    http<{ deleted: number; assets_deleted: number }>(`/companies/${id}`, {
      method: "DELETE",
      body: JSON.stringify({ delete_assets: deleteAssets }),
    }),

  // ---- exploration (per task) ----
  frontier: (task?: string) => get<TaskNode[]>(`/exploration/frontier${tq(task)}`).then(arr),
  findings: (task?: string) => get<Finding[]>(`/exploration/findings${tq(task)}`).then(arr),
  findingsPage: (q: FindingQuery) => {
    const p = findingFilterParams(q);
    p.set("page", String(q.page));
    p.set("limit", String(q.pageSize));
    return get<FindingsPage>(`/exploration/findings?${p.toString()}`);
  },
  findingGroups: (q: FindingQuery) => {
    const p = findingFilterParams(q);
    p.set("page", String(q.page));
    p.set("limit", String(q.pageSize));
    return get<FindingGroupsPage>(`/exploration/findings/groups?${p.toString()}`);
  },
  // findingAssetTree takes the left tree of the "By Asset" view: only contains the discovered assets and their ancestors.
  // Node with subtree aggregate count. No paging - the tree is a navigation structure and can be retrieved in one go.
  findingAssetTree: (q: Omit<FindingQuery, "page" | "pageSize">) =>
    get<FindingAssetTree>(`/exploration/findings/asset-tree?${findingFilterParams(q).toString()}`),

  findingCases: (q: FindingQuery, originalRows = false) => {
    const p = findingFilterParams(q);
    p.set("page", String(q.page));
    p.set("limit", String(q.pageSize));
    if (originalRows) p.set("original_rows", "1");
    return get<FindingCasePage>(`/exploration/finding-cases?${p}`);
  },
  getFindingCase: (id: string, contextTask?: string) =>
    get<FindingCaseDetail>(
      `/exploration/finding-cases/${id}${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
    ),
  findingCaseMembers: (id: string, page = 1, contextTask?: string, pageSize = 20) =>
    get<FindingsPage>(
      `/exploration/finding-cases/${id}/members?page=${page}&limit=${pageSize}${contextTask ? `&context_task=${encodeURIComponent(contextTask)}` : ""}`,
    ),
  removeFindingCaseMember: (id: string, fid: string, reason: string) =>
    http<{ ok: boolean }>(`/exploration/finding-cases/${id}/members/${fid}`, {
      method: "DELETE",
      body: JSON.stringify({ reason }),
    }),
  autoMergeFindings: (filters?: Omit<FindingQuery, "page" | "pageSize">) =>
    post<{ runs: { conversation_id: number; task_id: string }[]; skipped_busy?: number }>(
      "/exploration/finding-case-review",
      filters
        ? {
            filters: {
              severity: filters.severity && filters.severity !== "all" ? filters.severity : undefined,
              status: filters.status && filters.status !== "all" ? filters.status : undefined,
              vulnclass: filters.vulnclass && filters.vulnclass !== "all" ? filters.vulnclass : undefined,
              task_id: filters.task && filters.task !== "all" ? filters.task : undefined,
              q: filters.query || undefined,
              from: filters.from || undefined,
              to: filters.to || undefined,
              asset_scope: filters.assetScope || undefined,
            },
          }
        : {},
    ),
  regenerateFindingCase: (id: string, contextTask?: string) =>
    post<{ runs: { conversation_id: number; task_id: string }[] }>(
      `/exploration/finding-case-review${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
      { case_id: id },
    ),
  findingCaseReviewRuns: () => get<FindingCaseReviewRun[]>("/exploration/finding-case-review"),
  findingStats: (q: Omit<FindingQuery, "page" | "pageSize"> = {}) =>
    get<FindingStats>(`/exploration/findings/stats?${findingFilterParams(q).toString()}`),
  // exportFindings triggers the discovery page to export and download files. Pass ids(finding_id list) when scope=selected;
  // scope=filtered passes the current filter (inheriting the filter field of FindingQuery); scope=all ignores filtering.
  exportFindings: async (opts: {
    format: "md-single" | "md-zip" | "csv" | "json";
    scope: "filtered" | "all" | "selected";
    filters?: Omit<FindingQuery, "page" | "pageSize">;
    ids?: string[];
    includeOriginals?: boolean;
    consolidated?: boolean;
  }) => {
    const p = new URLSearchParams({ format: opts.format, scope: opts.scope });
    p.set("mode", opts.consolidated === false ? "raw" : "consolidated");
    p.set("include_originals", String(opts.includeOriginals ?? false));
    if (opts.scope === "selected") {
      p.set("ids", (opts.ids ?? []).join(","));
    } else if (opts.scope === "filtered" && opts.filters) {
      for (const [k, v] of findingFilterParams(opts.filters)) p.set(k, v);
    }
    const token = getToken();
    const r = await apiFetch(`/api/exploration/findings/export?${p.toString()}`, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (!r.ok) throw new Error(`export: ${r.status}`);
    const blob = await r.blob();
    // The file name takes priority from the backend Content-Disposition. If it cannot be obtained, the default name will be used.
    const disp = r.headers.get("Content-Disposition") ?? "";
    const filename = downloadFilename(disp, `findings-export`);
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = filename;
    document.body.appendChild(a);
    a.click();
    a.remove();
    URL.revokeObjectURL(url);
  },
  getFinding: (id: string, contextTaskId?: string) =>
    get<Finding>(
      `/exploration/findings/${id}${contextTaskId ? `?context_task=${encodeURIComponent(contextTaskId)}` : ""}`,
    ),
  generateFindingReport: (id: string) =>
    post<{ queued: boolean; agent_key: "reporter"; finding_id: number; finding_node_id: number }>(
      `/exploration/findings/${encodeURIComponent(id)}/generate-report`,
      {},
    ),
  findingTraffic: (id: string, contextTask?: string) =>
    get<FindingTraffic>(
      `/exploration/findings/${id}/traffic${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
    ),
  bindFindingTraffic: (id: string, traffic_refs: TrafficEvidenceRef[], contextTask?: string) =>
    post<FindingTraffic>(
      `/exploration/findings/${id}/traffic${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
      { traffic_refs },
    ),
  editFindingTraffic: (
    id: string,
    bindingId: string,
    version: number,
    fields: { role: TrafficEvidenceRole; note: string },
    contextTask?: string,
  ) =>
    patch<FindingTraffic>(
      `/exploration/findings/${id}/traffic/${bindingId}${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
      { version, ...fields },
    ),
  removeFindingTraffic: (id: string, bindingId: string, version: number, contextTask?: string) =>
    del<FindingTraffic>(
      `/exploration/findings/${id}/traffic/${bindingId}${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
      { version },
    ),
  orderFindingTraffic: (id: string, binding_ids: string[], version: number, contextTask?: string) =>
    http<FindingTraffic>(
      `/exploration/findings/${id}/traffic/order${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
      { method: "PUT", body: JSON.stringify({ binding_ids, version }) },
    ),
  findingTrafficDetail: (id: string, bindingId: string, contextTask?: string) =>
    get<FindingTrafficDetail>(
      `/exploration/findings/${id}/traffic/${bindingId}${contextTask ? `?context_task=${encodeURIComponent(contextTask)}` : ""}`,
    ),
  repeaterSend: (req: RepeaterSendRequest) => post<RepeaterSendResponse>("/repeater/send", req),
  findingTrafficBody: (
    id: string,
    bindingId: string,
    side: "request" | "response",
    offset: number,
    contextTask?: string,
  ) =>
    get<EvidenceBodyPreview>(
      `/exploration/findings/${id}/traffic/${bindingId}/body?side=${side}&offset=${offset}${contextTask ? `&context_task=${encodeURIComponent(contextTask)}` : ""}`,
    ),
  downloadFindingTrafficBody: async (
    id: string,
    bindingId: string,
    side: "request" | "response",
    contextTask?: string,
  ) => {
    const token = getToken();
    const response = await apiFetch(
      `/api/exploration/findings/${id}/traffic/${bindingId}/body?side=${side}&download=1${contextTask ? `&context_task=${encodeURIComponent(contextTask)}` : ""}`,
      { headers: token ? { Authorization: `Bearer ${token}` } : {} },
    );
    if (!response.ok) {
      const error = await response.json().catch(() => ({ error: "Download failed" }));
      throw new Error(error.error ?? "Download failed");
    }
    const blob = await response.blob();
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = `evidence-${bindingId}-${side}.bin`;
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  },
  // Vulnerability link: The vulnerability node traces back to the subgraph of the initial node of the task (node + relationship).
  findingLineage: (id: string) => get<{ nodes: TaskNode[]; edges: Edge[] }>(`/exploration/findings/${id}/lineage`),
  setFindingStatus: (id: string, status: FindingStatus) => patch<Finding>(`/exploration/findings/${id}`, { status }),
  setFindingSeverity: (id: string, severity: Severity) => patch<Finding>(`/exploration/findings/${id}`, { severity }),
  // Save the editable fields of the vulnerability (shared between list inline editing and detail page editing/notes), and only transmit the fields that appear.
  updateFinding: (
    id: string,
    fields: {
      name?: string;
      vulnclass?: string;
      severity?: Severity;
      status?: FindingStatus;
      summary?: string;
      evidence?: string;
      report?: string;
      remark?: string;
    },
  ) => patch<Finding>(`/exploration/findings/${id}`, fields),
  // Delete vulnerability: Remove findings record + source exploration node (disappear from discovery list/task discovery tab/exploration graph).
  deleteFinding: (id: string) => del<{ deleted: boolean; id: number }>(`/exploration/findings/${id}`),
  // Clean up vulnerabilities in batches with one click: remove findings records and source exploration nodes by scope (currently filtered/all/checked).
  cleanupFindings: (opts: {
    scope: "filtered" | "all" | "selected";
    filters?: Omit<FindingQuery, "page" | "pageSize">;
    ids?: string[];
  }) => {
    const body: Record<string, unknown> = { scope: opts.scope };
    if (opts.scope === "selected") {
      body.ids = opts.ids ?? [];
    } else if (opts.scope === "filtered" && opts.filters) {
      const f = opts.filters;
      body.filters = {
        ...(f.severity && f.severity !== "all" ? { severity: f.severity } : {}),
        ...(f.status && f.status !== "all" ? { status: f.status } : {}),
        ...(f.vulnclass && f.vulnclass !== "all" ? { vulnclass: f.vulnclass } : {}),
        ...(f.task && f.task !== "all" ? { task_id: f.task } : {}),
        ...(f.query?.trim() ? { q: f.query.trim() } : {}),
        ...(f.from ? { from: f.from } : {}),
        ...(f.to ? { to: f.to } : {}),
        ...(f.assetScope ? { asset_scope: f.assetScope } : {}),
      };
    }
    return del<{ deleted: number }>("/exploration/findings", body);
  },
  findingRetests: (id: string) =>
    get<{ retests: FindingRetest[] }>(`/exploration/findings/${encodeURIComponent(id)}/retests`).then((r) =>
      arr(r.retests),
    ),
  activeFindingRetests: () =>
    get<{ retests: ActiveFindingRetest[] }>("/exploration/findings/retests/active").then((r) => arr(r.retests)),
  startFindingRetest: (id: string, notes: string) =>
    post<{ retest: FindingRetest; created: boolean }>(`/exploration/findings/${encodeURIComponent(id)}/retests`, {
      notes,
    }),
  deepenFinding: (id: string, description: string) =>
    post<FindingDeepenResponse>(`/exploration/findings/${id}/deepen`, { description }),
  intents: (task?: string) => get<TaskNode[]>(`/exploration/intents${tq(task)}`).then(arr),
  tokenStats: (task?: string) =>
    get<{ workers: TokenUsage[]; sessions: SessionTokenUsage[]; total: TokenTotal }>(
      `/exploration/tokens${tq(task)}`,
    ).then((r) => ({
      workers: arr(r.workers),
      sessions: arr(r.sessions),
      total: r.total,
    })),
  tokenDaily: (days = 30) => get<DailyTokenBucket[]>(`/tokens/daily?days=${days}`).then(arr),
  conversationTokens: () =>
    get<ConvTokenSummary[]>("/tokens/conversations")
      .then(arr)
      .catch(() => [] as ConvTokenSummary[]),
  explorationGraph: (task?: string) => get<{ nodes: TaskNode[]; edges: Edge[] }>(`/exploration/graph${tq(task)}`),
  // Announcement board: The exploration nodes paginated by the server in the order of creation (latest first by default).
  explorationNodes: (task: string, query: ExplorationNodeQuery = {}) => {
    const q = new URLSearchParams();
    if (task) q.set("task", task);
    q.set("page", String(query.page ?? 1));
    q.set("size", String(query.size ?? 20));
    if (query.kinds?.length) q.set("kind", query.kinds.join(","));
    if (query.states?.length) q.set("state", query.states.join(","));
    if (query.q?.trim()) q.set("q", query.q.trim());
    if (query.order === "asc") q.set("order", "asc");
    return get<ExplorationNodePage>(`/exploration/nodes?${q.toString()}`).then((r) => ({
      items: arr(r.items),
      total: r.total ?? 0,
      page: r.page ?? 1,
      size: r.size ?? query.size ?? 20,
      edges: arr(r.edges),
      refs: r.refs ?? {},
      assets: r.assets ?? {},
    }));
  },
  activity: (task?: string, opts?: { intent?: string; since?: number; limit?: number }) => {
    const q = new URLSearchParams();
    if (task) q.set("task", task);
    if (opts?.intent) q.set("intent", opts.intent);
    if (opts?.since) q.set("since", String(opts.since));
    if (opts?.limit) q.set("limit", String(opts.limit));
    return get<{ items: Activity[]; cursor: number }>(`/exploration/activity?${q.toString()}`).then((r) => ({
      items: arr(r.items),
      cursor: r.cursor ?? 0,
    }));
  },
  activityDetail: (id: number, task?: string) => get<{ detail: string }>(`/exploration/activity/${id}${tq(task)}`),
  // Reverse-paginated session history. session = "main" | "plan" | "intent:<id>".
  // before=0 → latest page; before=<id> → the older page ending before that id.
  // snapshotCursor is the TASK-level max id at query time — open the task SSE at
  // since=snapshotCursor so history (id≤cursor) and the live tail (id>cursor) meet
  // gap-free. hasMore = still-older steps exist (drives scroll-up loading).
  activityHistory: (task: string, session: string, before = 0, limit = 200) => {
    const q = new URLSearchParams({ session, limit: String(limit) });
    if (task) q.set("task", task);
    if (before > 0) q.set("before", String(before));
    return get<{ items: Activity[]; snapshot_cursor: number; earliest_cursor: number; has_more: boolean }>(
      `/exploration/activity/history?${q.toString()}`,
    ).then((r) => ({
      items: arr(r.items),
      snapshotCursor: r.snapshot_cursor ?? 0,
      earliestCursor: r.earliest_cursor ?? 0,
      hasMore: !!r.has_more,
    }));
  },
  // Paged worker (intent) session list — reaches past the legacy fixed 300 cap.
  // before=0 → newest page; before=<id> → older page. has_more = older intents exist.
  intentsPage: (task: string, before = 0, limit = 300) => {
    const q = new URLSearchParams({ limit: String(limit) });
    if (task) q.set("task", task);
    q.set("before", String(before > 0 ? before : 0));
    q.set("page", "1"); // marker so the backend returns the paged {items,has_more} shape
    return get<{ items: TaskNode[]; has_more: boolean }>(`/exploration/intents?${q.toString()}`).then((r) => ({
      items: arr(r.items),
      hasMore: !!r.has_more,
    }));
  },

  // Main-agent conversation segments of a task. Each segment is a resettable session
  // (clean transcript/context) over the same task; `current` is the writable one.
  mainSessions: (task: string) =>
    get<{ sessions: { seq: number; created_at: string }[]; current: number }>(
      `/exploration/main-sessions${tq(task)}`,
    ).then((r) => ({ sessions: arr(r.sessions), current: r.current ?? 0 })),
  // Start a fresh main-agent session segment (does not touch the task's graph/assets/goal).
  newMainSession: (task: string) =>
    post<{ seq: number; created_at: string; current: number }>(`/exploration/main-session/new${tq(task)}`),

  // ---- traffic / audit / report / chat ----
  audit: (task?: string) => get<Audit>(`/audit${tq(task)}`),
  traffic: (
    page = 0,
    size = 100,
    host = "",
    method = "",
    q = "",
    opts: {
      taskId?: string;
      scope?: string;
      ownerId?: string;
      containerId?: string;
      body?: string;
      path?: string;
      status?: string;
      respMin?: string;
      respMax?: string;
      sort?: string;
      order?: string;
    } = {},
  ) =>
    get<TrafficResp>(
      `/traffic?page=${page}&size=${size}` +
        (opts.taskId ? `&task_id=${encodeURIComponent(opts.taskId)}` : "") +
        (opts.scope && opts.scope !== "all" ? `&scope=${encodeURIComponent(opts.scope)}` : "") +
        (opts.ownerId ? `&owner_id=${encodeURIComponent(opts.ownerId)}` : "") +
        (opts.containerId ? `&container_id=${encodeURIComponent(opts.containerId)}` : "") +
        (host ? `&host=${encodeURIComponent(host)}` : "") +
        (method && method !== "all" ? `&method=${encodeURIComponent(method)}` : "") +
        (q ? `&q=${encodeURIComponent(q)}` : "") +
        (opts.body ? `&body=${encodeURIComponent(opts.body)}` : "") +
        (opts.path ? `&path=${encodeURIComponent(opts.path)}` : "") +
        (opts.status && opts.status !== "all" ? `&status=${encodeURIComponent(opts.status)}` : "") +
        (opts.respMin ? `&resp_min=${encodeURIComponent(opts.respMin)}` : "") +
        (opts.respMax ? `&resp_max=${encodeURIComponent(opts.respMax)}` : "") +
        (opts.sort ? `&sort=${encodeURIComponent(opts.sort)}` : "") +
        (opts.order ? `&order=${encodeURIComponent(opts.order)}` : ""),
    ),
  trafficExchange: (id: string) => get<TrafficDetail>(`/traffic/exchange?id=${encodeURIComponent(id)}`),
  trafficHosts: (taskId?: string) =>
    get<{ hosts: TrafficHost[] }>(`/traffic/hosts${taskId ? `?task_id=${encodeURIComponent(taskId)}` : ""}`),
  trafficDeleteHost: (host: string) => del<{ deleted: number }>(`/traffic?host=${encodeURIComponent(host)}`),
  trafficDeleteHosts: (hosts: string[]) => del<{ deleted: number }>(`/traffic/hosts`, { hosts }),
  // Purges every exchange and compacts the index; `reclaimed` is the bytes of
  // index handed back to the filesystem. Evidence bound to findings is kept.
  trafficDeleteAll: () => del<{ deleted: number; reclaimed: number }>(`/traffic/all`),

  // ---- app settings (runtime toggles) ----
  intelligence: (scope: "tasks" | "assets", id: string, query: URLSearchParams) =>
    get<IntelligencePage>(`/${scope}/${id}/intelligence?${query.toString()}`).then((page) => {
      if (
        !page ||
        !Array.isArray(page.items) ||
        !page.counts ||
        typeof page.counts !== "object" ||
        Array.isArray(page.counts) ||
        !["credential", "lead", "sensitive_data"].every((kind) => {
          const count = page.counts[kind as keyof typeof page.counts];
          return Number.isSafeInteger(count) && count >= 0;
        }) ||
        !Number.isSafeInteger(page.total) ||
        page.total < 0 ||
        typeof page.enabled !== "boolean"
      ) {
        throw new ApiError("The intelligence data response is incomplete, please refresh and try again.", "intelligence_response_invalid");
      }
      return page;
    }),
  intelligenceDetail: (scope: "tasks" | "assets", id: string, intelligenceId: number) =>
    get<TaskIntelligence>(`/${scope}/${id}/intelligence/${intelligenceId}`),
  updateIntelligence: (taskId: number, intelligenceId: number, status: string) =>
    patch<{ updated: boolean }>(`/tasks/${taskId}/intelligence/${intelligenceId}`, { status }),
  retryCredentials: (taskId: number, intelligenceId: number) =>
    post<{ queued: boolean }>(`/tasks/${taskId}/intelligence/${intelligenceId}/credentials/retry`),
  credentialTraffic: (scope: "tasks" | "assets", scopeId: string, intelligenceId: number, trafficId: string) =>
    get<CredentialTrafficDetail>(
      `/${scope}/${scopeId}/intelligence/${intelligenceId}/traffic/${encodeURIComponent(trafficId)}`,
    ),
  settings: () => get<Settings>(`/settings`),
  basicAuthSettings: () => get<{ enabled: boolean; username: string; password_set: boolean }>("/settings/basic-auth"),
  setBasicAuthSettings: (settings: { enabled: boolean; username: string; password: string }) =>
    put<{ enabled: boolean; username: string; password_set: boolean }>("/settings/basic-auth", settings),
  setSettings: (patch: Partial<Settings>) => put<Settings>(`/settings`, patch),

  // ---- MCP server (/mcp exposed by ARTEX): switch, access token, call audit ----
  mcpServerSettings: () => get<McpServerSettings>("/mcp-server/settings"),
  setMcpServerEnabled: (enabled: boolean) => put<McpServerSettings>("/mcp-server/settings", { enabled }),
  setMcpServerAccess: (access: { allowed_ips: string[]; trusted_proxies: string[] }) =>
    put<McpServerSettings>("/mcp-server/settings", access),
  mcpServerTokens: () => get<{ tokens: McpServerToken[] }>("/mcp-server/tokens").then((r) => arr(r.tokens)),
  // The clear text token is returned only once in the create response.
  createMcpServerToken: (input: McpServerTokenInput) =>
    post<{ token: string; item: McpServerToken }>("/mcp-server/tokens", input),
  revokeMcpServerToken: (id: number) => post<{ ok: boolean }>(`/mcp-server/tokens/${id}/revoke`),
  deleteMcpServerToken: (id: number) => del<{ ok: boolean }>(`/mcp-server/tokens/${id}`),
  mcpServerAudit: (limit = 50) =>
    get<{ entries: McpServerAuditEntry[] }>(`/mcp-server/audit?limit=${limit}`).then((r) => arr(r.entries)),
  // Run a real "test" search with the given (or saved) config to verify it works.
  testWebSearch: (patch: {
    web_search_backend?: string;
    web_search_proxy?: string;
    brave_search_api_key?: string;
    tavily_search_api_key?: string;
    deepseek_search_api_key?: string;
  }) => post<{ ok: boolean; error?: string; count?: number; backend?: string }>(`/settings/web-search/test`, patch),

  // Global_proxy passed empty = test direct connection; probe_url omitted = saved address, empty string = default, non-empty = temporary override.
  testEgressProxy: (patch: { global_proxy?: string; probe_url?: string; resume?: boolean }) =>
    post<EgressReport>(`/settings/proxy/test`, patch),
  proxyPool: () =>
    get<{ entries: ProxyPoolEntry[]; active_id: string; active_proxy: string; switch_log: ProxySwitchLog[] }>(
      `/settings/proxy-pool`,
    ).then(normalizeProxyPool),
  importProxyPool: (payload: Record<string, unknown>) =>
    post<{
      entries: ProxyPoolEntry[];
      active_id: string;
      switch_log: ProxySwitchLog[];
      errors: Array<{ line: number; input: string; error: string }>;
    }>(`/settings/proxy-pool/import`, payload).then((r) => ({ ...normalizeProxyPool(r), errors: arr(r.errors) })),
  updateProxyPool: (id: string, payload: Partial<Pick<ProxyPoolEntry, "url" | "name" | "remark" | "enabled">>) =>
    put<{ entry: ProxyPoolEntry }>(`/settings/proxy-pool/${encodeURIComponent(id)}`, payload),
  deleteProxyPool: (id: string) => del<{ ok: boolean }>(`/settings/proxy-pool/${encodeURIComponent(id)}`),
  testProxyPoolEntry: (id: string) =>
    post<{ ok: boolean; result?: EgressReport["checks"][number]["result"] }>(
      `/settings/proxy-pool/${encodeURIComponent(id)}/test`,
      {},
    ),
  testAllProxyPool: () =>
    post<{ entries: ProxyPoolEntry[]; active_id: string; switch_log: ProxySwitchLog[] }>(
      `/settings/proxy-pool/test-all`,
      {},
    ).then(normalizeProxyPool),
  activateProxyPool: (id: string) =>
    post<{ ok: boolean; active_id: string; active_proxy: string }>(
      `/settings/proxy-pool/${encodeURIComponent(id)}/activate`,
      {},
    ),
  testTaskProxy: (taskID: string) => post<{ ok: boolean; error?: string }>(`/tasks/${taskID}/proxy/test`, {}),

  // ---- Vulnerability IM push ----
  // Channels are multi-instance resources (the same type can be equipped with multiple robots, each with its own filtering rules), so they are grouped independently.
  // Not crammed into flat settings keys.
  notifyMeta: () =>
    get<NotificationMeta>(`/notify/meta`).then((meta) => {
      // An empty demo/proxy response must enter the page's load-error path,
      // rather than crash the render when it reads kinds.find or stats.
      if (!meta || !Array.isArray(meta.kinds) || !meta.stats || !meta.defaults) {
        throw new Error("The notification configuration response is incomplete, please refresh and try again.");
      }
      return meta;
    }),
  notifyChannels: () => get<{ channels: NotificationChannel[] }>(`/notify/channels`).then((r) => arr(r.channels)),
  notifyCreateChannel: (payload: {
    name: string;
    kind: string;
    enabled?: boolean;
    mode?: string;
    config: Record<string, unknown>;
    filter?: NotificationFilter;
    rate_per_min?: number;
  }) => post<{ id: number }>(`/notify/channels`, payload),
  // PATCH semantics: Only submit the fields to be changed. Returning the mask value in config as it is means "keeping the original value".
  notifyUpdateChannel: (
    id: number,
    payload: {
      name?: string;
      kind?: string;
      enabled?: boolean;
      mode?: string;
      config?: Record<string, unknown>;
      filter?: NotificationFilter;
      rate_per_min?: number;
    },
  ) => patch<{ id: number }>(`/notify/channels/${id}`, payload),
  notifyDeleteChannel: (id: number) => del<{ ok: boolean }>(`/notify/channels/${id}`),
  // Send a test message synchronously; when it fails, the backend will return the original error of the channel for troubleshooting and configuration.
  notifyTestChannel: (id: number) => post<{ ok: boolean; latency_ms: number }>(`/notify/channels/${id}/test`),
  notifyDeliveries: (q: { channelId?: number; state?: string; page?: number; pageSize?: number } = {}) => {
    const p = new URLSearchParams();
    if (q.channelId) p.set("channel_id", String(q.channelId));
    if (q.state) p.set("state", q.state);
    p.set("page", String(q.page ?? 1));
    p.set("page_size", String(q.pageSize ?? 50));
    return get<{ deliveries: NotificationDelivery[]; total: number; page: number; page_size: number }>(
      `/notify/deliveries?${p.toString()}`,
    ).then((r) => ({ ...r, deliveries: arr(r.deliveries) }));
  },
  notifyRetryDelivery: (id: number) => post<{ ok: boolean }>(`/notify/deliveries/${id}/retry`),
  report: async (task?: string) => {
    if (MOCK) return mockReport(task);
    const token = getToken();
    const r = await apiFetch(`/api/report${tq(task)}`, {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (!r.ok) throw new Error(`report: ${r.status}`);
    return r.text();
  },
  chatMentions: (kind: string, query: string, signal?: AbortSignal, cursor = "") =>
    http<{ items: ChatMention[]; next_cursor?: string }>(
      `/chat/mentions?${new URLSearchParams({ kind, q: query, cursor })}`,
      { signal },
    ),
  chat: (message: string, task?: string, attachments?: ChatAttachment[], seg?: number) =>
    post<{ reply: string; mode: string }>(`/chat${tq(task)}`, { message, attachments, seg }),
  chatStatus: (taskId: string) => get<{ running: boolean }>(`/tasks/${taskId}/chat/status`),
  // Method 1 File upload: fall to the session/task working directory uploads/, and return the relative path that can be read by the agent.
  chatUpload: async (scope: "task" | "session" | "staging", id: string, files: File[]) => {
    if (MOCK)
      return {
        attachments: files.map((f) => ({
          name: f.name,
          path: `uploads/${f.name}`,
          size: f.size,
          abs: `/mock/${f.name}`,
        })),
      };
    const fd = new FormData();
    for (const f of files) fd.append("file", f);
    const token = getToken();
    const r = await apiFetch(`/api/chat/upload?scope=${scope}&id=${encodeURIComponent(id)}`, {
      method: "POST",
      headers: { ...(token ? { Authorization: `Bearer ${token}` } : {}) },
      body: fd,
    });
    if (!r.ok) throw new Error(`Upload failed: ${r.status} ${await r.text()}`);
    return r.json() as Promise<{ attachments: ChatAttachment[] }>;
  },
  stopChat: (taskId: string) => post<{ status: string }>(`/tasks/${taskId}/chat/stop`, {}),
  gc: (ttl = 86400) => post<{ removed: number }>(`/gc?ttl=${ttl}`, {}),

  // ---- LLM ----
  getLLM: () =>
    get<{
      configured: boolean;
      provider: string;
      model: string;
      base_url: string;
      proxy?: string;
      key_set: boolean;
      rate_per_second?: number;
      rate_per_minute?: number;
      context_window_k?: number;
      thinking_type?: string;
      reasoning_effort?: string;
    }>("/llm"),
  setLLM: (
    provider: string,
    model: string,
    base_url: string,
    api_key: string,
    rate_per_second = 0,
    rate_per_minute = 0,
    proxy = "",
    context_window_k = 0,
  ) => post("/llm", { provider, model, base_url, proxy, api_key, rate_per_second, rate_per_minute, context_window_k }),
  testLLM: (
    provider: string,
    model: string,
    base_url: string,
    api_key: string,
    proxy = "",
    thinking_type = "",
    reasoning_effort = "",
    profile_id?: number,
    streaming = true, // Use the real sending and receiving mode of this configuration to test, and don't let "streaming pass, non-streaming fail" leak into the session
    session_header_key = "", // Non-empty = the test request also carries the custom session header (the value is a one-time session id)
  ) =>
    // reply = the actual reply of the model (truncated); the configuration backend that does not reply with a single word will directly fail.
    post<{ ok: boolean; error?: string; latency_ms?: number; model?: string; reply?: string }>("/llm/test", {
      provider,
      model,
      base_url,
      proxy,
      api_key,
      thinking_type,
      reasoning_effort,
      profile_id,
      streaming,
      session_header_key,
    }),
  llmProfiles: () => get<{ profiles: LLMProfile[] }>("/llm/profiles").then((r) => arr(r.profiles)),
  saveLLMProfile: (p: {
    id?: number; // omit/0 = create; set = update that profile
    name: string;
    format: string;
    model: string;
    base_url?: string;
    proxy?: string;
    api_key?: string; // blank on update keeps the existing key
    rate_per_second?: number;
    rate_per_minute?: number;
    context_window_k?: number;
    thinking_type?: string; // ""(Do not send)|"disabled"|"enabled"
    reasoning_effort?: string; // ""(Do not send)|"low"|"medium"|"high"|"xhigh"|"max"
    priority?: number; // Polling order, the larger the value, the higher it is used first.
    pool_exclude?: boolean; // true=Do not serve as failover target
    streaming?: boolean; // true (default) = streaming | false = non-streaming
    max_tokens?: number; // The upper limit of single reply output; 0=do not send, determined by the server default value
    max_tokens_field?: string; // ""=max_tokens(default) | "max_completion_tokens" (openai format only)
    session_header_key?: string; // Non-empty = each request carries this HTTP header, header value = current session session id; "" = not sent
    retry?: LLMRetryOverride; // Retry coverage for this configuration; leave 0 for each item = follow the global retry policy
  }) => post<{ id: number }>("/llm/profiles", p),
  deleteLLMProfile: (id: string) => del<{ deleted: number }>(`/llm/profiles/${id}`),
  activateLLMProfile: (id: string) => post<{ ok: boolean }>("/llm/profiles/active", { id: Number(id) }),
  // Actual sequence of polling chain + circuit break status for each configuration.
  llmPool: () => get<LLMPoolStatus>("/llm/pool"),
  // Clear the circuit breaker so that the next call will retry the configuration immediately; do not pass the id = clear all.
  resetLLMPool: (id?: string) => post<LLMPoolStatus>("/llm/pool/reset", { id: id ? Number(id) : 0 }),
  // Global retry strategy (number of times + interval for each of the five layers). All 0 = all built-in defaults.
  llmRetryPolicy: () => get<LLMRetryPolicy>("/llm/retry-policy"),
  saveLLMRetryPolicy: (p: LLMRetryPolicy) => post<LLMRetryPolicy>("/llm/retry-policy", p),
  fetchLLMModels: (provider: string, base_url: string, api_key: string, proxy = "", profile_id?: number) =>
    post<{ ok: boolean; error?: string; models?: string[] }>("/llm/models", {
      provider,
      base_url,
      api_key,
      proxy,
      profile_id,
    }),

  // ---- agents ----
  agents: () => get<{ agents: Agent[] }>("/agents").then((r) => arr(r.agents)),
  getAgent: (key: string) => get<AgentDetail>(`/agents/${key}`),
  createAgent: (key: string, name: string, description = "") => post<Agent>("/agents", { key, name, description }),
  updateAgent: (key: string, name: string, description = "") =>
    patch<{ ok: boolean }>(`/agents/${key}`, { name, description }),
  deleteAgent: (key: string) => del<{ deleted: string }>(`/agents/${key}`),

  // ---- conversations (chat page) ----
  conversations: () => get<{ conversations: Conversation[] }>("/conversations").then((r) => arr(r.conversations)),
  // Triggered agent conversations of one task (supervisor, verifier, reporter).
  taskConversations: (taskId: number) =>
    get<{ conversations: Conversation[]; total?: number }>(
      `/conversations?task_id=${taskId}`,
    ).then((r) => arr(r.conversations)),
  conversationsPage: (opts?: { page?: number; limit?: number; q?: string; agent_key?: string }) => {
    const p = new URLSearchParams();
    if (opts?.page != null) p.set("page", String(opts.page));
    if (opts?.limit != null) p.set("limit", String(opts.limit));
    if (opts?.q?.trim()) p.set("q", opts.q.trim());
    if (opts?.agent_key?.trim()) p.set("agent_key", opts.agent_key.trim());
    const qs = p.toString();
    return get<{
      conversations: Conversation[];
      total?: number;
      page?: number;
      page_size?: number;
      has_more?: boolean;
    }>(`/conversations${qs ? `?${qs}` : ""}`).then((r) => {
      const list = arr(r.conversations);
      return {
        conversations: list,
        total: r.total ?? list.length,
        page: r.page ?? opts?.page ?? 1,
        page_size: r.page_size ?? opts?.limit ?? list.length,
        has_more: r.has_more ?? false,
      };
    });
  },
  createConversation: (agent_key: string, title = "", llm_profile_id?: number | null) =>
    post<Conversation>("/conversations", { agent_key, title, llm_profile_id: llm_profile_id ?? null }),
  updateConversation: (id: number, input: { title?: string; pinned?: boolean }) =>
    patch<Conversation>(`/conversations/${id}`, input),
  renameConversation: (id: number, title: string) => patch<Conversation>(`/conversations/${id}`, { title }),
  pinConversation: (id: number, pinned: boolean) => patch<Conversation>(`/conversations/${id}`, { pinned }),
  updateConversationProfile: (id: number, llm_profile_id: number | null) =>
    patch<{ ok: boolean }>(`/conversations/${id}/profile`, { llm_profile_id }),
  deleteConversation: (id: number) => del<{ deleted: number }>(`/conversations/${id}`),
  deleteConversations: (ids: number[]) =>
    post<{ items: { id: number; ok: boolean; error?: string }[] }>("/conversations/delete/batch", { ids }),
  // Incremental tail: steps after `since` (id ASC) — live poll + post-send fetch.
  conversationMessages: (id: number, since = 0) =>
    get<{ items: Activity[]; cursor: number; running: boolean }>(`/conversations/${id}/messages?since=${since}`).then(
      (r) => ({ items: arr(r.items), cursor: r.cursor ?? 0, running: !!r.running }),
    ),
  // Reverse pagination: the latest `limit` steps (before=0) or the page of older
  // steps ending before id `before`. hasMore = still-older steps exist.
  conversationHistory: (id: number, before = 0, limit = 200) => {
    const q = new URLSearchParams({ limit: String(limit) });
    if (before > 0) q.set("before", String(before));
    return get<{ items: Activity[]; cursor: number; running: boolean; hasMore: boolean }>(
      `/conversations/${id}/messages?${q.toString()}`,
    ).then((r) => ({ items: arr(r.items), cursor: r.cursor ?? 0, running: !!r.running, hasMore: !!r.hasMore }));
  },
  conversationMsgDetail: (id: number, seq: number) =>
    get<{ detail: string }>(`/conversations/${id}/messages/${seq}`).then((r) => r.detail ?? ""),
  sendConversationMessage: (id: number, message: string, attachments?: ChatAttachment[]) =>
    post<{ status: string }>(`/conversations/${id}/messages`, { message, attachments }),
  stopConversation: (id: number) => post<{ status: string }>(`/conversations/${id}/stop`, {}),
  saveAgentPrompt: (key: string, template: string, note = "") =>
    put<{ version: number }>(`/agents/${key}/prompt`, { template, note }),
  resetAgentPrompt: (key: string) => post<{ version: number }>(`/agents/${key}/prompt/reset`, {}),
  // Ending prompt word (settlement prompt for timeout/exhausted steps); prompt empty string = clear override, use built-in default;
  // If max_turns is omitted, it will not move and pass 0 = use the built-in default number of rounds.
  saveAgentWrapup: (key: string, prompt: string, maxTurns?: number) =>
    put<{ ok: boolean }>(`/agents/${key}/wrapup`, { prompt, max_turns: maxTurns }),
  resetAgentWrapup: (key: string) =>
    post<{ ok: boolean; wrapup_default: string; wrapup_max_turns_default: number }>(`/agents/${key}/wrapup/reset`, {}),
  // Task-level timeout ending word (worker/planner only); prompt empty = clear, use built-in default
  saveAgentTaskTimeoutWrapup: (key: string, prompt: string, maxTurns?: number) =>
    put<{ ok: boolean }>(`/agents/${key}/wrapup/task-timeout`, { prompt, max_turns: maxTurns }),
  resetAgentTaskTimeoutWrapup: (key: string) =>
    post<{ ok: boolean; task_timeout_wrapup_default: string; task_timeout_wrapup_max_turns_default: number }>(
      `/agents/${key}/wrapup/task-timeout/reset`,
      {},
    ),
  // P3 triggers (custom agents only)
  agentTriggers: (key: string) =>
    get<{ triggers: AgentTrigger[] }>(`/agents/${key}/triggers`).then((r) => arr(r.triggers)),
  createTrigger: (key: string, t: Omit<AgentTrigger, "id" | "agent_key" | "last_fire">) =>
    post<AgentTrigger>(`/agents/${key}/triggers`, t),
  updateTrigger: (id: number, t: Omit<AgentTrigger, "id" | "agent_key" | "last_fire">) =>
    patch<{ ok: boolean }>(`/triggers/${id}`, t),
  deleteTrigger: (id: number) => del<{ deleted: number }>(`/triggers/${id}`),
  saveAgentConfig: (
    key: string,
    patch: {
      llm_profile_id?: number | null; // number=bind; null=unbind (follow task/global); default=do not move
      max_turns?: number;
      run_seconds?: number;
      web_search?: boolean;
      interactive_shell?: boolean;
      trigger_run_mode?: "serial" | "parallel";
      trigger_merge_mode?: "by_task" | "all" | "none";
      trigger_max_parallel?: number;
    },
  ) => put<{ ok: boolean }>(`/agents/${key}/config`, patch),
  agentPromptVersions: (key: string) =>
    get<{ versions: PromptVersion[] }>(`/agents/${key}/prompts`).then((r) => arr(r.versions)),
  agentVariables: (key: string) =>
    get<{ variables: PromptVar[] }>(`/agents/${key}/variables`).then((r) => arr(r.variables)),
  previewAgentPrompt: (key: string, template: string, sample?: Record<string, string>) =>
    post<{ rendered: string; error?: string }>(`/agents/${key}/prompt/preview`, { template, sample }),
  getAgentVisibility: (key: string) => get<{ mcp: number[]; skill: string[] }>(`/agents/${key}/visibility`),
  setAgentVisibility: (key: string, mcp: number[], skill: string[]) =>
    put<{ ok: boolean }>(`/agents/${key}/visibility`, { mcp, skill }),

  // ---- tools (built-in tool directory) ----
  tools: () => get<{ tools: Tool[] }>("/tools").then((r) => arr(r.tools)),
  saveTool: (key: string, patch: Pick<Tool, "description" | "schema" | "agents" | "enabled">) =>
    put<{ ok: boolean }>(`/tools/${key}`, patch),
  resetTool: (key: string) => post<{ ok: boolean }>(`/tools/${key}/reset`, {}),
  // custom tools
  createCustomTool: (
    t: Pick<Tool, "key" | "description" | "schema" | "agents" | "enabled" | "kind" | "exec" | "deferred">,
  ) => post<{ key: string }>("/tools/custom", t),
  updateCustomTool: (
    key: string,
    t: Pick<Tool, "description" | "schema" | "agents" | "enabled" | "kind" | "exec" | "deferred">,
  ) => put<{ ok: boolean }>(`/tools/custom/${key}`, t),
  deleteCustomTool: (key: string) => del<{ deleted: string }>(`/tools/custom/${key}`),
  testCustomTool: (body: { kind: string; exec: Record<string, unknown>; params: Record<string, unknown> }) =>
    post<{ output: string; is_error: boolean }>("/tools/custom/test", body),
  detectPython: () => post<{ python_interpreter: string }>("/settings/python/detect", {}),

  // ---- mcp ----
  mcpServers: () => get<{ servers: MCPServer[] }>("/mcp").then((r) => arr(r.servers)),
  saveMcpServer: (m: Partial<MCPServer>) => post<{ id: number }>("/mcp", m),
  deleteMcpServer: (id: number) => del<{ deleted: number }>(`/mcp/${id}`),
  mcpTools: (id: number) => get<{ tools: MCPTool[] }>(`/mcp/${id}/tools`).then((r) => arr(r.tools)),
  refreshMcpServer: (id: number) => post<{ tools: MCPTool[] }>(`/mcp/${id}/refresh`, {}).then((r) => arr(r.tools)),

  // ---- Asset synchronization (ScopeSentry data source) ----
  ssStatus: () =>
    get<{ exists: boolean; configured: boolean; enabled: boolean; reachable: boolean; url?: string; tools: string[] }>(
      "/sync/scopesentry/status",
    ),
  ssDatasource: (body: { url?: string; api_key?: string }) =>
    post<{ id: number; enabled: boolean }>("/sync/scopesentry/datasource", body),
  ssProjects: (page = 1, size = 50, search = "") =>
    get<{ projects: SSProject[]; tag: Record<string, number> }>(
      `/sync/scopesentry/projects?page=${page}&size=${size}${search ? `&search=${encodeURIComponent(search)}` : ""}`,
    ).then((r) => ({ projects: arr(r.projects), tag: r.tag ?? {} })),
  ssTasks: (page = 1, size = 50, search = "") =>
    get<{ tasks: SSTask[] }>(
      `/sync/scopesentry/tasks?page=${page}&size=${size}${search ? `&search=${encodeURIComponent(search)}` : ""}`,
    ).then((r) => arr(r.tasks)),
  ssSync: (body: {
    dimension: "project" | "task";
    targets: string[];
    asset_types: string[];
    create_company?: boolean;
    page_size?: number;
  }) =>
    post<{
      synced: Record<string, number>;
      companies: string[] | null;
      warnings: string[] | null;
      errors: string[] | null;
    }>("/sync/scopesentry/sync", body),

  // ---- skills (file system) ----
  skills: () => get<{ skills: SkillItem[] }>("/skills").then((r) => arr(r.skills)),
  createSkill: (s: {
    name: string;
    description: string;
    license?: string;
    compatibility?: string;
    mcps?: string[];
    instructions?: string;
  }) => post<{ name: string }>("/skills", s),
  // uploadSkill installs a skill from a .zip (multipart). Surfaces the backend
  // error text (e.g. SKILL.md already exists/missing) so the UI can show a precise message.
  uploadSkill: async (file: File, overwrite = false): Promise<{ name: string; files: number }> => {
    if (MOCK) return { name: file.name.replace(/\.zip$/i, ""), files: 1 };
    const fd = new FormData();
    fd.append("file", file);
    const token = getToken();
    const r = await apiFetch(`/api/skills/upload${overwrite ? "?overwrite=true" : ""}`, {
      method: "POST",
      body: fd,
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    const body = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(body?.error || `Upload failed (${r.status})`);
    return body;
  },
  deleteSkill: (name: string) => del<{ deleted: string }>(`/skills/${name}`),
  updateSkillMeta: (
    name: string,
    meta: { mcps?: string[]; description?: string; license?: string; compatibility?: string },
  ) => put<{ ok: boolean }>(`/skills/${name}/meta`, meta),
  createSkillDir: (skill: string, path: string) => post<{ dir: string }>(`/skills/${skill}/dirs`, { path }),
  skillFiles: (name: string) => get<{ files: string[] }>(`/skills/${name}/files`).then((r) => r.files),
  readSkillFile: (name: string, file: string) =>
    get<{ content: string; file: string }>(`/skills/${name}/files/${file}`).then((r) => r.content),
  writeSkillFile: (name: string, file: string, content: string) =>
    put<{ ok: boolean }>(`/skills/${name}/files/${file}`, { content }),
  deleteSkillPath: (skill: string, path: string) => del<{ deleted: string }>(`/skills/${skill}/files/${path}`),
  skillUsage: (name: string, limit = 50) =>
    get<{ calls: SkillCall[] }>(`/skills/${name}/usage?limit=${limit}`).then((r) => arr(r.calls)),
  missingSkills: (limit = 20) =>
    get<{ missing: MissingSkill[] }>(`/skills/missing?limit=${limit}`).then((r) => arr(r.missing)),

  // ---- visibility (MCP resource side) ---- (agent ids are strings per spec)
  resourceVisibility: (kind: string, id: number) =>
    get<{ agents: string[] }>(`/visibility/${kind}/${id}`).then((r) => arr(r.agents)),
  toggleVisibility: (agentId: string, kind: string, resourceId: number, visible: boolean) =>
    post<{ ok: boolean }>("/visibility/toggle", { agent_id: agentId, kind, resource_id: resourceId, visible }),

  // ---- visibility (Skill, by name) ----
  skillVisibility: (name: string) => get<{ agents: string[] }>(`/visibility/skill/${name}`).then((r) => arr(r.agents)),
  toggleSkillVisibility: (agentId: string, skillName: string, visible: boolean) =>
    post<{ ok: boolean }>("/visibility/skill/toggle", { agent_id: agentId, skill_name: skillName, visible }),

  // ---- intercept rules ----
  interceptRules: () => get<{ rules: InterceptRule[] }>("/intercept/rules").then((r) => arr(r.rules)),
  createInterceptRule: (rule: Omit<InterceptRule, "id" | "created_at" | "updated_at">) =>
    post<InterceptRule>("/intercept/rules", rule),
  updateInterceptRule: (id: number, rule: Omit<InterceptRule, "id" | "created_at" | "updated_at">) =>
    put<InterceptRule>(`/intercept/rules/${id}`, rule),
  deleteInterceptRule: (id: number) => del<{ deleted: number }>(`/intercept/rules/${id}`),
  toggleInterceptRule: (id: number, enabled: boolean) =>
    post<{ ok: boolean; enabled: boolean }>(`/intercept/rules/${id}/toggle`, { enabled }),

  // ---- asset intercept rules (asset interception: global blacklist) ----
  assetInterceptRules: () => get<{ rules: AssetInterceptRule[] }>("/asset-intercept/rules").then((r) => arr(r.rules)),
  createAssetInterceptRule: (rule: Pick<AssetInterceptRule, "enabled" | "kind" | "pattern" | "note">) =>
    post<AssetInterceptRule>("/asset-intercept/rules", rule),
  updateAssetInterceptRule: (id: number, rule: Pick<AssetInterceptRule, "enabled" | "kind" | "pattern" | "note">) =>
    put<AssetInterceptRule>(`/asset-intercept/rules/${id}`, rule),
  deleteAssetInterceptRule: (id: number) => del<{ deleted: number }>(`/asset-intercept/rules/${id}`),
  toggleAssetInterceptRule: (id: number, enabled: boolean) =>
    post<{ ok: boolean; enabled: boolean }>(`/asset-intercept/rules/${id}/toggle`, { enabled }),

  // ---- intercept pending (ask) ----
  interceptPending: (taskId?: string) =>
    get<{ pending: InterceptPending[] }>(
      taskId ? `/intercept/pending?task_id=${encodeURIComponent(taskId)}` : "/intercept/pending",
    ).then((r) => arr(r.pending)),
  interceptPendingSummary: (taskId?: string): Promise<InterceptPendingSummary> =>
    get<{ count?: number; agent_names?: string[] }>(
      taskId ? `/intercept/pending/summary?task_id=${encodeURIComponent(taskId)}` : "/intercept/pending/summary",
    ).then((r) => ({
      count: r.count ?? 0,
      agent_names: arr(r.agent_names),
    })),
  interceptGetOne: (id: number) => get<InterceptPending>(`/intercept/pending/${id}`),
  interceptDecide: (id: number, decision: "allowed" | "denied") =>
    post<{ ok: boolean }>(`/intercept/pending/${id}/decide`, { decision }),
  interceptExecution: (id: number, conversationId?: number) =>
    get<import("@/lib/types").InterceptExecution>(
      `/intercept/history/${id}/execution${conversationId ? `?conversation=${conversationId}` : ""}`,
    ),
  interceptDetail: (id: number) => get<InterceptDetail>(`/intercept/history/${id}`),
  interceptHistory: () => get<{ items: InterceptApprovalRow[] }>("/intercept/history").then((r) => arr(r.items)),
  interceptHistoryPage: (page = 1, size = 20, filter: InterceptApprovalFilter = {}): Promise<InterceptApprovalPage> =>
    get<{
      items: InterceptApprovalRow[];
      total?: number;
      total_approximate?: boolean;
      total_capped?: boolean;
      has_more?: boolean;
    }>(`/intercept/history?${interceptPageQuery(page, size, filter)}`).then((r) => ({
      items: arr(r.items),
      total: r.total ?? r.items?.length ?? 0,
      total_approximate: Boolean(r.total_approximate),
      total_capped: Boolean(r.total_capped),
      has_more: Boolean(r.has_more),
    })),
  interceptTaskPage: (
    taskId: string,
    page = 1,
    size = 20,
    filter: InterceptApprovalFilter = {},
  ): Promise<InterceptApprovalPage> =>
    get<{
      items: InterceptApprovalRow[];
      total?: number;
      total_approximate?: boolean;
      total_capped?: boolean;
      has_more?: boolean;
    }>(`/intercept/task/${encodeURIComponent(taskId)}?${interceptPageQuery(page, size, filter)}`).then((r) => ({
      items: arr(r.items),
      total: r.total ?? r.items?.length ?? 0,
      total_approximate: Boolean(r.total_approximate),
      total_capped: Boolean(r.total_capped),
      has_more: Boolean(r.has_more),
    })),

  // ---- intercept tool-config (global tool interception scope) ----
  interceptGetToolConfig: async (): Promise<{ enabled_tools: string[] }> => {
    if (MOCK) return { enabled_tools: ["bash"] };
    const token = getToken();
    const r = await apiFetch("/api/intercept/tool-config", {
      headers: token ? { Authorization: `Bearer ${token}` } : {},
    });
    if (!r.ok) throw new Error(await r.text());
    return r.json();
  },
  interceptSetToolConfig: async (enabledTools: string[]): Promise<void> => {
    if (MOCK) return;
    const token = getToken();
    const r = await apiFetch("/api/intercept/tool-config", {
      method: "PUT",
      headers: {
        "Content-Type": "application/json",
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
      },
      body: JSON.stringify({ enabled_tools: enabledTools }),
    });
    if (!r.ok) throw new Error(await r.text());
  },

  // ---- intercept LLM judge (model approval, global configuration) ----
  interceptGetJudgeConfig: () => get<JudgeConfig>("/intercept/judge"),
  interceptSetJudgeConfig: (cfg: JudgeConfig) => put<{ ok: boolean }>("/intercept/judge", cfg),
  interceptJudgeUsage: (days = 30) => get<JudgeUsage>(`/intercept/judge/usage?days=${days}`),

  // ---- commands (tool execution history, any tool) ----
  commands: (params?: { task?: string; q?: string; page?: number; size?: number }) => {
    const sp = new URLSearchParams();
    if (params?.task) sp.set("task", params.task);
    if (params?.q) sp.set("q", params.q);
    sp.set("page", String(params?.page ?? 0));
    sp.set("size", String(params?.size ?? 50));
    return get<{ commands: CommandRecord[]; total: number }>(`/commands?${sp}`);
  },
  // The number of calls to each tool; follow the task/q filter of the list, and count the entire result set instead of the current page.
  commandStats: (params?: { task?: string; q?: string }) => {
    const sp = new URLSearchParams();
    if (params?.task) sp.set("task", params.task);
    if (params?.q) sp.set("q", params.q);
    return get<{ stats: ToolStat[] }>(`/commands/stats?${sp}`);
  },

  // ---- LLM records ----
  llmRecords: (params?: { model?: string; session?: string; task?: string; page?: number; size?: number }) => {
    const sp = new URLSearchParams();
    if (params?.model) sp.set("model", params.model);
    if (params?.session) sp.set("session", params.session);
    if (params?.task) sp.set("task", params.task);
    if (params?.page !== undefined) sp.set("page", String(params.page));
    sp.set("size", String(params?.size ?? 50));
    return get<{ records: LLMRecordItem[]; total: number }>(`/llm/records?${sp}`);
  },
  llmRecordDetail: (id: number) => get<LLMRecordDetail>(`/llm/records/${id}`),
  llmTasks: () => get<{ tasks: LLMTask[] }>(`/llm/records/tasks`),
  llmRecordsDeleteTask: (task: string) => del<{ deleted: number }>(`/llm/records?task=${encodeURIComponent(task)}`),
  // Aggregate the token usage of this task by model (from the often-open llm_usage measurement ledger, which is accurate when called successively.
  // per-agent binding/polling/interrupt consumption are all covered).
  tokensByModel: (task: string) =>
    get<{ models: ModelTokenStat[] }>(`/llm/records/by-model?task=${encodeURIComponent(task)}`),

  // ---- One-click update ----
  // Check the backend: the download is done by the backend. It is very common that the browser can connect to GitHub but the server cannot.
  // (The server is on the intranet, and the proxy is only configured on the browser). At that time, the update will inevitably fail.
  // The backend caches GitHub query results for 30 minutes (the unauthenticated GitHub API is 60 times/hour/IP,
  // The top bar will be checked every time the entire page is loaded. If it is not cached, the quota will be consumed quickly). force=true forces back to the source,
  // Reserved for when the user explicitly clicks "Check for Updates".
  getUpdateSettings: () => get<UpdateSettings>("/update/settings"),
  saveUpdateSettings: (settings: UpdateSettings) => put<UpdateSettings>("/update/settings", settings),
  checkUpdate: (force = false) => get<UpdateCheck>(`/update/check${force ? "?force=1" : ""}`),
  // 202 is returned, the actual download is running in the background, and the progress is /api/update/stream.
  applyUpdate: () => post<{ ok: boolean; target: string }>(`/update/apply`),
  rollbackUpdate: () => post<{ ok: boolean }>(`/update/rollback`),

  // ---- Sandbox container isolation ----
  sandboxStatus: (withStats = false) => get<SandboxGlobalStatus>(`/sandbox/status${withStats ? "?stats=1" : ""}`),
  updateSandboxSettings: (ov: SandboxRuntimeOverrides) => put<SandboxGlobalStatus>("/sandbox/settings", ov),
  pruneSandboxContainers: () => post<{ removed: number }>("/sandbox/prune"),
  sandboxContainer: (scope: string, ownerID: string, withStats = true) =>
    get<SandboxContainerInfo>(
      `/sandbox/containers/${encodeURIComponent(scope)}/${encodeURIComponent(ownerID)}${withStats ? "" : "?stats=0"}`,
    ),
  startSandboxContainer: (scope: string, ownerID: string) =>
    post<SandboxContainerInfo>(`/sandbox/containers/${encodeURIComponent(scope)}/${encodeURIComponent(ownerID)}/start`),
  stopSandboxContainer: (scope: string, ownerID: string) =>
    post<SandboxContainerInfo>(`/sandbox/containers/${encodeURIComponent(scope)}/${encodeURIComponent(ownerID)}/stop`),
  recreateSandboxContainer: (
    scope: string,
    ownerID: string,
    opts?: { pause_task?: boolean; clear_workspace?: boolean },
  ) =>
    post<SandboxContainerInfo>(
      `/sandbox/containers/${encodeURIComponent(scope)}/${encodeURIComponent(ownerID)}/recreate`,
      opts ?? {},
    ),
  removeSandboxContainer: (scope: string, ownerID: string) =>
    del<{ removed: string }>(`/sandbox/containers/${encodeURIComponent(scope)}/${encodeURIComponent(ownerID)}`),
  taskSandbox: (taskID: string, withStats = true) =>
    get<SandboxContainerInfo>(`/tasks/${encodeURIComponent(taskID)}/sandbox${withStats ? "" : "?stats=0"}`),
  startTaskSandbox: (taskID: string) =>
    post<SandboxContainerInfo>(`/tasks/${encodeURIComponent(taskID)}/sandbox/start`),
  stopTaskSandbox: (taskID: string, pauseTask = false) =>
    post<SandboxContainerInfo>(`/tasks/${encodeURIComponent(taskID)}/sandbox/stop`, { pause_task: pauseTask }),
  recreateTaskSandbox: (taskID: string, opts?: { pause_task?: boolean; clear_workspace?: boolean }) =>
    post<SandboxContainerInfo>(`/tasks/${encodeURIComponent(taskID)}/sandbox/recreate`, opts ?? {}),

  // ---- Proxy Egress Blacklist (#218) ----
  egressBlacklist: () => get<EgressBlacklistState>("/proxy/blacklist"),
  updateEgressBlacklistSettings: (syncAssetIntercept: boolean) =>
    put<EgressBlacklistState>("/proxy/blacklist/settings", { sync_asset_intercept: syncAssetIntercept }),
  createEgressBlacklistRule: (rule: {
    enabled?: boolean;
    kind: string;
    pattern: string;
    port?: number;
    note?: string;
  }) => post<EgressBlacklistRule>("/proxy/blacklist/rules", rule),
  updateEgressBlacklistRule: (
    id: string,
    patch: { enabled?: boolean; kind?: string; pattern?: string; port?: number; note?: string },
  ) => put<EgressBlacklistRule>(`/proxy/blacklist/rules/${encodeURIComponent(id)}`, patch),
  deleteEgressBlacklistRule: (id: string) =>
    del<{ deleted: string }>(`/proxy/blacklist/rules/${encodeURIComponent(id)}`),
  clearEgressBlockEvents: () => del<{ cleared: boolean }>("/proxy/blacklist/events"),

  // ---- Non-HTTP Traffic (TCP/UDP Flows & DNS Queries, #218 Phase 3/4) ----
  trafficFlows: (params?: {
    protocol?: string;
    action?: string;
    task_id?: string;
    scope?: string;
    owner_id?: string;
    container_id?: string;
    q?: string;
    page?: number;
    size?: number;
  }) => {
    const qs = new URLSearchParams();
    if (params?.protocol && params.protocol !== "all") qs.set("protocol", params.protocol);
    if (params?.action && params.action !== "all") qs.set("action", params.action);
    if (params?.task_id) qs.set("task_id", params.task_id);
    if (params?.scope) qs.set("scope", params.scope);
    if (params?.owner_id) qs.set("owner_id", params.owner_id);
    if (params?.container_id) qs.set("container_id", params.container_id);
    if (params?.q) qs.set("q", params.q);
    if (params?.page !== undefined) qs.set("page", String(params.page));
    if (params?.size !== undefined) qs.set("size", String(params.size));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return get<TrafficNetFlowsResp>(`/traffic/flows${suffix}`);
  },
  trafficFlowDetail: (id: string) => get<TrafficNetFlow>(`/traffic/flows/${encodeURIComponent(id)}`),
  deleteTrafficFlows: (taskId?: string) =>
    del<{ deleted: number }>(`/traffic/flows${taskId ? `?task_id=${encodeURIComponent(taskId)}` : ""}`),
  trafficDNS: (params?: {
    qtype?: string;
    rcode?: string;
    action?: string;
    task_id?: string;
    scope?: string;
    owner_id?: string;
    container_id?: string;
    q?: string;
    page?: number;
    size?: number;
  }) => {
    const qs = new URLSearchParams();
    if (params?.qtype && params.qtype !== "ALL") qs.set("qtype", params.qtype);
    if (params?.rcode && params.rcode !== "ALL") qs.set("rcode", params.rcode);
    if (params?.action && params.action !== "all") qs.set("action", params.action);
    if (params?.task_id) qs.set("task_id", params.task_id);
    if (params?.scope) qs.set("scope", params.scope);
    if (params?.owner_id) qs.set("owner_id", params.owner_id);
    if (params?.container_id) qs.set("container_id", params.container_id);
    if (params?.q) qs.set("q", params.q);
    if (params?.page !== undefined) qs.set("page", String(params.page));
    if (params?.size !== undefined) qs.set("size", String(params.size));
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return get<TrafficDNSResp>(`/traffic/dns${suffix}`);
  },
  deleteTrafficDNS: (taskId?: string) =>
    del<{ deleted: number }>(`/traffic/dns${taskId ? `?task_id=${encodeURIComponent(taskId)}` : ""}`),

  // ---- Per-Container Proxy Routes & Transparent Gateway (#218 Phase 3/4) ----
  proxyRoutes: () => get<ProxyRoutesState>("/proxy/routes"),
  proxyRoute: (scope: string, ownerId: string) =>
    get<ContainerRouteStatusItem & { global_proxy?: string }>(
      `/proxy/routes/${encodeURIComponent(scope)}/${encodeURIComponent(ownerId)}`,
    ),
  putProxyRoute: (
    scope: string,
    ownerId: string,
    body: { mode: string; proxy_pool_id?: string; proxy_url?: string; note?: string },
  ) => put<ContainerProxyRoute>(`/proxy/routes/${encodeURIComponent(scope)}/${encodeURIComponent(ownerId)}`, body),
  deleteProxyRoute: (scope: string, ownerId: string) =>
    del<{ deleted: string }>(`/proxy/routes/${encodeURIComponent(scope)}/${encodeURIComponent(ownerId)}`),
  updateGatewaySettings: (body: { udp_policy?: string; dns_upstream?: string; store_error_traffic?: boolean }) =>
    put<{ udp_policy: string; dns_upstream: string; store_error_traffic: boolean }>("/proxy/gateway/settings", body),
};
