---
name: parallel-recon
description: Use Parallel AI (native parallel_* tools or mcp__parallel__* MCP tools) for passive OSINT, organization/subsidiary/domain discovery, CVE/advisory lookup, clean documentation extraction, and deep research during authorized security assessments.
mcps:
  - parallel
---

# Parallel Recon (Passive OSINT & Intelligence Skill)

Use this skill during **authorized** security assessments to gather high-signal public intelligence before spending active probe budget. Parallel works either through ARTEX's native Go tools (`parallel_search`, `parallel_extract`, `parallel_research`, `parallel_findall`, `parallel_monitor`) when `PARALLEL_API_KEY` is set, or through Parallel's remote Streamable HTTP MCP server (`mcp__parallel__web_search`, `mcp__parallel__web_fetch`, `mcp__parallel__web_research`).

## Authorization & Scope Boundaries

- Only research organizations, domains, and software stacks explicitly within the engagement's authorized Rules of Engagement (RoE).
- Treat Parallel as a **passive intelligence and planning accelerator**, not an exploitation tool.
- Never submit secrets, internal credentials, private keys, or non-public customer data in Parallel queries.

## When to Use Each Tool

| Need | Native Tool | MCP Equivalent | Best Practice |
|---|---|---|---|
| Fast CVE, advisory, default-config, or OSINT lookup | `parallel_search` | `mcp__parallel__web_search` | Always pass concise keyword `search_queries` plus a clear `objective`. Use `exclude_domains` rather than overly narrow `include_domains` unless restricting to official vendor docs. |
| Clean markdown extraction of docs, advisories, OpenAPI specs, or public GitHub repos | `parallel_extract` | `mcp__parallel__web_fetch` | Prefer over raw `WebFetch` for public reference pages; pass an `objective` so excerpts stay compact and relevant. Keep `WebFetch` for target-under-test URLs that must traverse ARTEX's recording proxy. |
| Subsidiary, acquisition, brand, and public domain discovery | `parallel_findall` | — | Start with `generator: "preview"` and `match_limit: 10` to validate match quality before scaling up. Feed verified in-scope domains into `insert_assets` or `add_company_scope`. |
| Deep cited research on a fingerprinted stack or patch history | `parallel_research` | `mcp__parallel__web_research` | Use `processor: "base"` for quick briefs or `"core"`/`"pro"` for complex multi-component stacks. Set `wait: false` if launching multiple research runs in parallel, then collect by `run_id`. |
| Ongoing monitoring of authorized scope pages, changelogs, or advisories | `parallel_monitor` | — | Use `action: "create"` with a focused query and `frequency: "1d"` (or `"1w"`) for long-running engagements. |

## Recommended Recon Workflow

1. **Organization & Scope Expansion (Planner)**
   - Run `parallel_findall` or `parallel_search` to identify authorized subsidiaries, acquisitions, public developer portals, status pages, and documentation domains.
   - Verify each candidate against the engagement's RoE, then register confirmed scope via `add_company_scope` / `add_task_scope` and seed assets via `insert_assets`.
2. **Pre-Probe Tech Stack & CVE Intelligence (Planner / Worker)**
   - After initial fingerprinting identifies a product + version (e.g., gateway, CMS, SSO provider, framework), call `parallel_search` for vendor security advisories, default ports/paths, and known misconfigurations *before* blind active fuzzing.
   - Use `parallel_extract` on official vendor docs, release notes, or public GitHub repositories to confirm exact endpoints, headers, and version boundaries.
3. **Deep Stack Research (Planner)**
   - For unfamiliar enterprise products or complex auth flows, run `parallel_research` to get a cited summary of architecture, common deployment pitfalls, and historical CVEs, then turn concrete hypotheses into separate worker intents via `add_intent`.
4. **Parallel Fan-Out Across Workers**
   - Split independent reconnaissance tracks (e.g., one intent per root domain, API surface, or fingerprinted service) so ARTEX's concurrent worker pool executes them in parallel instead of serializing everything in one worker.
   - Keep each intent self-contained with its target `asset_ids` and concise Parallel findings so workers do not repeat the same web searches.
