# Parallel AI & Parallel Multi-Worker Execution in ARTEX

ARTEX supports **Parallel AI** both natively in Go (zero-config beyond `PARALLEL_API_KEY`) and via Parallel's official remote Streamable HTTP MCP server, alongside configurable **parallel multi-worker execution** for concurrent task and intent processing.

---

## 1. Native Go Integration (Fastest Setup)

Set `PARALLEL_API_KEY` in your environment (or `.env`) and restart ARTEX. Every agent session (planner, worker, main agent, and chat) automatically receives five native Parallel tools backed by `internal/parallel`:

| Tool | Parallel Endpoint | Purpose |
|---|---|---|
| `parallel_search` | `POST /v1/search` | LLM-ready web search with `search_queries`, `objective`, and `advanced_settings` (domain policy, recency, result caps) |
| `parallel_extract` | `POST /v1/extract` | Clean markdown extraction from up to 10 public URLs per call with relevance-focused excerpts or capped full content |
| `parallel_research` | `POST /v1/tasks/runs` | Asynchronous Task / Deep Research (`lite`, `base`, `core`, `pro`, `ultra`) with citations and optional non-blocking `run_id` polling |
| `parallel_findall` | `POST /v1beta/findall/ingest` + `/v1beta/findall/runs` | Entity, subsidiary, acquisition, and domain discovery with automatic schema ingest and candidate verification |
| `parallel_monitor` | `POST/GET/DELETE /v1/monitors` | Continuous monitoring of authorized scope pages, changelogs, and security advisories |

### Environment Variables

```bash
# Required to enable native Parallel AI tools (create at https://platform.parallel.ai)
PARALLEL_API_KEY=your-parallel-api-key

# Optional overrides
PARALLEL_BASE_URL=https://api.parallel.ai
PARALLEL_PROXY=
```

When `PARALLEL_API_KEY` is unset, ARTEX degrades gracefully and injects no Parallel tools.

### Optional Domain Enrichment Helper

`enrich.EnrichDomainWithParallel(ctx, client, domain)` in `enrich/parallel.go` provides an opt-in helper for passive Parallel Search enrichment of a domain's owning organization, documentation, and security advisories without changing default DNS/HTTP enrichment behavior.

---

## 2. Parallel Remote Streamable HTTP MCP Preset

ARTEX's `mcphttp` client natively speaks Streamable HTTP MCP, so you can also connect Parallel's official remote MCP server in the ARTEX UI (**System -> MCP Servers -> Add**):

- **Name:** `parallel`
- **Transport:** `http` (Streamable HTTP)
- **URL:** `https://mcp.parallel.ai/mcp`
- **Headers / Env JSON:**
  ```json
  {
    "Authorization": "Bearer YOUR_PARALLEL_API_KEY"
  }
  ```
  *(Parallel also accepts `{"x-api-key": "YOUR_PARALLEL_API_KEY"}`. Connecting without a key works at lower rate limits for `web_search`, `web_fetch`, `web_decisions`, and `image_search` in `fast` mode; `web_research` requires an API key or OAuth.)*

### Paired `parallel-recon` Skill

ARTEX includes `skills/parallel-recon/SKILL.md`, which declares `mcps: [parallel]` and teaches planners and workers when to use both native `parallel_*` tools and `mcp__parallel__*` tools for authorized passive OSINT, scope expansion, CVE lookup, clean page extraction, and parallel worker fan-out. Assign the `parallel-recon` skill to your planner and worker agents in the UI to activate skill-gated MCP unlocking and workflow guidance.

---

## 3. Parallel Multi-Worker Execution Audit & Tuning

### How ARTEX Schedules Parallel Workers

ARTEX already runs a true multi-worker pool per task plus multi-task concurrency at the engine layer:

1. **Per-task worker pool (`server/engine_workers.go`, `server/manager.go`):**
   - Each task runs a `taskWorkerPool` of concurrent worker goroutines (`work#1`, `work#2`, ..., `work#N`) claiming independent planner intents in parallel.
   - **Live reconciliation (`ReconcileWorkers`):** Changing global `workers` or `worker_pools` in settings dynamically scales worker slots up or down *without restarting running tasks*. Retired slots finish their in-flight intent cleanly before exiting.
   - **Multi-profile worker pools (`worker_pools`):** You can bind groups of worker slots to different LLM profiles (e.g., 2 fast-model workers + 2 reasoning-model workers), up to `MaxTaskWorkerCount = 50` total workers per task.
   - **Per-task override:** Individual tasks and task templates can specify `worker_count` (1..50), overriding the global default.
2. **Simultaneous task concurrency (`server/manager.go`):**
   - Controlled by `task_concurrency_enabled` (default `false`, unlimited) and `task_concurrency_limit` (default `5` when enabled).
3. **Trigger parallelism (`db/config.go`):**
   - Per-agent `trigger_run_mode` (`serial` vs parallel) and `trigger_max_parallel` (default `5`).

### Deployment Environment Defaults

Persisted UI/DB settings always take precedence. When a fresh deployment has not yet saved those settings in PostgreSQL, you can set baseline defaults via environment variables:

```bash
# Default concurrent worker agents per task when DB setting 'workers' is unset (1-50, default 3)
ARTEX_DEFAULT_WORKERS=3

# Optional simultaneous running-task cap defaults when DB settings are unset
ARTEX_TASK_CONCURRENCY_ENABLED=false
ARTEX_TASK_CONCURRENCY_LIMIT=5
```

### Recommended Concurrency Profiles

| Host / Budget Profile | `ARTEX_DEFAULT_WORKERS` | `ARTEX_TASK_CONCURRENCY_ENABLED` / `LIMIT` | Notes |
|---|---|---|---|
| Small VPS (4 GB RAM) | `2`–`3` | `true` / `2` | Keeps sandbox containers + tool memory well inside `ARTEX_MEMORY_LIMIT` |
| Standard Server (8–16 GB RAM) | `4`–`6` | `true` / `4` | Good balance for parallel recon + active testing |
| High-Throughput / Multi-Profile Pool | `8`–`16` (via `worker_pools`) | `true` / `5`–`8` | Pair fast LLM slots for broad recon with stronger slots for deep analysis |
