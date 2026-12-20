package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
)

// jsonResult marshals v to a JSON tool result.
func jsonResult(v any) (actool.Result, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return actool.Errorf(err.Error()), nil
	}
	return actool.Text(string(b)), nil
}

// This document implements P2 "Cross-task Orchestration Toolset" (docs/Benchmark Orchestration §2 P2). These are the host tools - required
// Access the Manager (Store for any task), Engine (pause), and build task processes, so it lives in the server layer.
// Reading tools redirect "existing per-task tools" to the target task's store for running (create a temporary ToolSet
// and Call its corresponding tool), thereby reusing exactly the same logic; the control class (spawn/pause) directly calls Manager/Engine.
// They are seeded into the tools table like traffic tools and bound by agent (visible only when bound to the orchestration agent).

// hostTools is the runtime host-tool provider fed to ToolAugment: traffic tools
// (gated by capture) + cross-task orchestration tools + user-defined custom tools.
// The second return is the names of custom tools flagged `deferred` (schema
// withheld, routed via SearchExtraTools/ExecuteExtraTool). Per-agent binding still
// decides who actually sees any of them.
//
//nolint:unused // used as the hostTools provider in wireAgentAugment
func (s *Server) hostTools() ([]actool.CoreTool, map[string][]string) {
	tools := append(s.m.HostTools(), s.orchestrationTools()...)
	tools = append(tools, s.findingRetestTools()...)
	tools = append(tools, s.platformTools()...) // Platform operation tools (modify skill/tools/MCP for Auto use)
	custom, err := s.customTools()
	if err != nil {
		log.Printf("[custom-tool] Loading failed: %v", err)
		return tools, nil
	}
	tools = append(tools, custom...)
	// deferred custom tools → name -> its bound agent keys. ToolAugment turns a
	// name into a deferred entry only for agents it's actually bound to (so we don't
	// advertise a tool the per-agent binding will drop from the callable set).
	deferred := map[string][]string{}
	rows, _ := s.m.pg.ListCustomTools()
	for _, t := range rows {
		if t.Deferred && t.Enabled {
			deferred[t.Key] = t.Agents
		}
	}
	return tools, deferred
}

// orchestrationTools returns the cross-task tool set. Bound per-agent via the
// tools table (default: no binding — opt-in for orchestration agents).
func (s *Server) orchestrationTools() []actool.CoreTool {
	return append([]actool.CoreTool{
		s.toolListTasks(),
		s.toolListLLMProfiles(),
		s.toolSpawnTask(),
		s.toolPauseTask(),
		s.toolResumeTask(),
		s.toolGetTaskGraph(),
		s.toolListTaskFindings(),
		s.toolAddHint(),
		s.toolSetTaskGoals(),
		s.toolAddTaskIntent(),
		s.toolGetWorkerTrace(),
		s.toolListWorkerTraces(),
		s.toolSearchWorkerTraces(),
		s.toolGetTaskNodeDetail(),
		s.toolReadTaskFile(),
		s.toolUpdateFindingReport(),
		s.toolGetFindingTraffic(),
		s.toolBindFindingTraffic(),
		s.toolListProxyPool(),
		s.toolSetTaskProxy(),
		s.toolListTaskSchedules(),
		s.toolCreateTaskSchedule(),
		s.toolUpdateTaskSchedule(),
		s.toolDeleteTaskSchedule(),
	}, s.findingCaseTools()...)
}

// --- schema helpers ---

func strParam(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

// parseProfileID reads an LLM profile id from a tool arg that may arrive as a JSON
// number (5) or a numeric string ("5"); returns 0 when absent/unparseable.
func parseProfileID(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var n int64
	if json.Unmarshal(raw, &n) == nil {
		return n
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		v, _ := strconv.ParseInt(strings.TrimSpace(str), 10, 64)
		return v
	}
	return 0
}

func objSchema(props map[string]any, required ...string) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		req := make([]any, len(required))
		for i, r := range required {
			req[i] = r
		}
		m["required"] = req
	}
	return m
}

func roTool(name, desc string, schema map[string]any, run func(context.Context, json.RawMessage) (actool.Result, error)) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: name, Description: desc, Schema: schema,
		ReadOnly:   func(json.RawMessage) bool { return true },
		Concurrent: func(json.RawMessage) bool { return true },
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			return run(ctx, in)
		},
	})
}

func wrTool(name, desc string, schema map[string]any, run func(context.Context, json.RawMessage) (actool.Result, error)) actool.CoreTool {
	return actool.Build(actool.Spec{
		Name: name, Description: desc, Schema: schema,
		Permissions: func(context.Context, json.RawMessage, permission.Context) permission.Decision {
			return permission.Allowed()
		},
		Run: func(ctx context.Context, in json.RawMessage, _ *actool.ToolContext) (actool.Result, error) {
			return run(ctx, in)
		},
	})
}

// delegateToTask resolves the `task_id` in the input, builds a ToolSet bound to
// that task's store, strips task_id, and calls the chosen per-task tool — so the
// cross-task read reuses the exact in-task logic against another task.
func (s *Server) lookupTask(raw string) (*Task, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, false
	}
	if t, ok := s.m.Task(trimmed); ok {
		return t, true
	}
	if id, ok := canonicalTaskID(trimmed); ok {
		return s.m.Task(id)
	}
	return nil, false
}

func (s *Server) delegateToTask(ctx context.Context, in json.RawMessage, pick func(*agent.ToolSet) actool.CoreTool) (actool.Result, error) {
	var head struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(in, &head)
	if strings.TrimSpace(head.TaskID) == "" {
		return actool.Errorf("task_id is required"), nil
	}
	t, ok := s.lookupTask(head.TaskID)
	if !ok {
		return actool.Errorf("task does not exist: " + head.TaskID), nil
	}
	if s.engine != nil {
		if !s.engine.beginTaskOperation(t.ID) {
			return actool.Errorf("The task is being deleted and cannot be operated: " + t.ID), nil
		}
		defer s.engine.decInflight(t.ID)
	}
	var m map[string]json.RawMessage
	_ = json.Unmarshal(in, &m)
	delete(m, "task_id")
	inner, _ := json.Marshal(m)
	tsx := agent.NewToolSet(t.Store, "orchestrator")
	if taskIDInt, err := strconv.ParseInt(t.ID, 10, 64); err == nil && taskIDInt > 0 {
		tsx.SetTaskID(taskIDInt)
	}
	if s.m.Assets() != nil {
		tsx.SetAssetStore(s.m.Assets(), s.m.Assets().Companies())
	}
	tsx.SetNotify(t.Notify)                  // Universal wakeup (write operations without dedicated callbacks go through it; read tools are no-op)
	tsx.SetResumeTask(func() { s.reviveTask(t) }) // set_task_goals / add_task_intent → bring completed/paused tasks back to running
	tsx.SetNotifyGoal(t.NotifyGoal)          // set_task_goals → Remember a message "People have added N new goals: ..." to trigger and wake up the planner
	tsx.SetNotifyHint(t.NotifyHint)          // add_hint → Remember a "People have added N strategic hints:..." trigger and wake up the planner
	return pick(tsx).Call(ctx, inner, nil)
}

// --- tools ---

func (s *Server) toolListTasks() actool.CoreTool {
	return roTool("list_tasks",
		"List all tasks (id/description/goal/status/running time/parent task/LLM configuration), and orchestrate the agent to use it to grasp the overall situation, see which tasks are stuck for too long, and which LLM should be used for each. The running time only accumulates the actual execution time, and the time after pause, queue and final state is not included. llm_profile: Configuration name used by task planner/worker, (activation configuration) = follow global activation.",
		objSchema(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			// id -> name to resolve each task's pinned LLM profile.
			profName := map[int64]string{}
			if profs, err := s.m.pg.ListProfiles(); err == nil {
				for _, p := range profs {
					profName[p.ID] = p.Name
				}
			}
			out := make([]map[string]any, 0)
			for _, t := range s.m.List() {
				status := s.deriveTaskStatus(t)
				lifecycle := t.lifecycleSnapshot()
				dur := taskRunSeconds(lifecycle.ActiveRunSeconds, lifecycle.RunSegmentStartedAt, time.Now().Unix(), status, lifecycle.Paused, lifecycle.Queued)
				row := map[string]any{"id": t.ID, "description": t.Description, "goal": t.Goal, "status": status, "run_seconds": dur}
				if t.ParentRef != "" {
					row["parent_ref"] = t.ParentRef
				}
				llmState := t.llmStateSnapshot()
				if llmState.ProfileID == nil {
					row["llm_profile"] = "(activate configuration)"
				} else if n, ok := profName[*llmState.ProfileID]; ok {
					row["llm_profile"] = n
				} else {
					row["llm_profile"] = fmt.Sprintf("#%d(Deleted)", *llmState.ProfileID)
				}
				out = append(out, row)
			}
			return jsonResult(out)
		})
}

// toolListLLMProfiles lists the available LLM profiles (name/model/active) so an
// orchestration agent can pick one for spawn_task's llm_profile. Never leaks keys.
func (s *Server) toolListLLMProfiles() actool.CoreTool {
	return roTool("list_llm_profiles",
		"List available LLM profiles (profiles): id, name, model, format, whether it is the currently active profile. Use the id to specify the subtask-specific LLM for the llm_profile_id parameter of spawn_task (such as a cheap model for reconnaissance and a strong model for exploitation). Does not include API Key.",
		objSchema(map[string]any{}),
		func(context.Context, json.RawMessage) (actool.Result, error) {
			profs, err := s.m.pg.ListProfiles()
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			out := make([]map[string]any, 0, len(profs))
			for _, p := range profs {
				out = append(out, map[string]any{
					"id": p.ID, "name": p.Name, "model": p.Model, "format": p.Format, "is_active": p.IsDefault,
				})
			}
			return jsonResult(map[string]any{"profiles": out})
		})
}

func (s *Server) toolSpawnTask() actool.CoreTool {
	return wrTool("spawn_task",
		"Create a new subtask and start the exploration engine, returning task_id. Used to assign one thing (such as a question/a goal) into an independent task. parent_ref Optional: Fill in the parent task id of the current orchestration association to make a parent-child association.",
		objSchema(map[string]any{
			"description":            strParam("Task description (short title)"),
			"goal":                   strParam("Mission objectives (what to achieve)"),
			"parent_ref":             strParam("Optional: Parent task id (for parent-child association)"),
			"source_task_ids":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": fmt.Sprintf("Optional: Read-only inherited source task id list (up to %d). Subtasks can have read-only references to the assets/conclusions these tasks have proven as starting points; this is content inheritance unlike parent_ref's pure parent-child pointer.", db.MaxTaskSourceCount)},
			"llm_profile_id":         map[string]any{"type": "integer", "description": "Optional: Specify the LLM configuration id used by this subtask planner/worker (see list_llm_profiles); leave it blank to inherit the parent task and then roll back to the global activation configuration."},
			"no_result_seconds":      map[string]any{"type": "integer", "description": "Optional: Only check once after accumulating the actual running seconds, and stop when the number of vulnerabilities that meet the standard is insufficient. 0=off, positive number minimum 60 seconds; pause and queue are not timed"},
			"no_result_min_findings": map[string]any{"type": "integer", "description": "Minimum number of independent vulnerabilities for no-result stop loss, default 1; false positives are not counted"},
			"no_result_min_severity": map[string]any{"type": "string", "enum": []string{"", "low", "medium", "high", "critical"}, "description": "The lowest vulnerability level to be counted (including above), empty = no limit"},
			"timeout_seconds":        map[string]any{"type": "integer", "description": "Optional: Task-level timeout (seconds). After reaching the point, trigger the graceful ending and enter the timeout final state; leave it blank or 0 = no time limit"},
			"plan_heartbeat_seconds": map[string]any{"type": "integer", "description": "Optional: planner heartbeat trigger interval (seconds). This value is reached from the end of the last round of planning/the start of the task and there is no trigger during the period → trigger a round of planning (deadlock + wake up to supervise the flying worker). Leave blank or 0 = default 600(10min);"},
			"seed_first_intent":      map[string]any{"type": "boolean", "description": "Optional: It can be enabled for simple tasks. When creating, a seed intent (content = description + target) is directly sent to the worker to start running the test without waiting for the first round of planner; the default is false (follow the standard plan first and then execute)."},
			"attachments":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional: A list of file paths to append to the new task workspace (/workspace/uploads/) from the current conversation workspace, such as [\"uploads/targets.txt\"]."},
			"proxy_mode":             map[string]any{"type": "string", "enum": []string{"inherit", "direct", "pool", "proxy"}, "description": "Optional: Task container export proxy mode (inherit=inherit global, direct=direct connection, pool=automatic rotation of proxy pool, proxy=specified node or custom URL)"},
			"proxy_pool_id":          strParam("Optional (when proxy_mode=proxy): proxy pool node ID or name"),
			"proxy_url":              strParam("Optional (when proxy_mode=proxy and proxy_pool_id is not specified): Custom proxy URL"),
		}, "description", "goal"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Description          string          `json:"description"`
				Goal                 string          `json:"goal"`
				ParentRef            string          `json:"parent_ref"`
				SourceTaskIDs        []string        `json:"source_task_ids"`
				LLMProfileID         json.RawMessage `json:"llm_profile_id"`
				NoResultSeconds      int             `json:"no_result_seconds"`
				NoResultMinFindings  int             `json:"no_result_min_findings"`
				NoResultMinSeverity  string          `json:"no_result_min_severity"`
				TimeoutSeconds       int             `json:"timeout_seconds"`
				PlanHeartbeatSeconds int             `json:"plan_heartbeat_seconds"`
				SeedFirstIntent      bool            `json:"seed_first_intent"`
				Attachments          []string        `json:"attachments"`
				ProxyMode            string          `json:"proxy_mode"`
				ProxyPoolID          string          `json:"proxy_pool_id"`
				ProxyURL             string          `json:"proxy_url"`
			}
			if err := json.Unmarshal(in, &a); err != nil {
				return actool.Errorf("Invalid parameter: " + err.Error()), nil
			}
			if strings.TrimSpace(a.Description) == "" {
				a.Description = "Unnamed task"
			}
			if strings.TrimSpace(a.Goal) == "" {
				return actool.Errorf("goal is required"), nil
			}
			if a.TimeoutSeconds < 0 {
				a.TimeoutSeconds = 0
			}
			// Read-only inheritance source tasks: upper limit of number + validity/deduplication/existence of each ID, verification rules are consistent with HTTP creation tasks.
			if len(a.SourceTaskIDs) > db.MaxTaskSourceCount {
				return actool.Errorf(fmt.Sprintf("Select at most %d associated tasks", db.MaxTaskSourceCount)), nil
			}
			sourceIDs := make([]int64, 0, len(a.SourceTaskIDs))
			seenSources := map[int64]bool{}
			for _, raw := range a.SourceTaskIDs {
				id, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
				if err != nil || id <= 0 || seenSources[id] {
					return actool.Errorf("The associated task id is invalid or duplicate"), nil
				}
				if _, ok := s.m.Task(strconv.FormatInt(id, 10)); !ok {
					return actool.Errorf(fmt.Sprintf("The associated task #%d does not exist", id)), nil
				}
				seenSources[id] = true
				sourceIDs = append(sourceIDs, id)
			}
			// LLM profile resolution: explicit id > inherit parent's pin > active(nil).
			var pin *int64
			if id := parseProfileID(a.LLMProfileID); id > 0 {
				if _, ok := s.loadProfileConfig(id); !ok {
					return actool.Errorf(fmt.Sprintf("LLM configuration #%d does not exist or API Key is not set", id)), nil
				}
				pin = &id
			} else if a.ParentRef != "" {
				if pt, ok := s.m.Task(a.ParentRef); ok {
					pin = pt.LLMProfileID
				}
			}
			var llmIDs []int64
			if pin != nil {
				llmIDs = []int64{*pin}
			}
			var validatedProxy *ProxyRouteInput
			if strings.TrimSpace(a.ProxyMode) != "" || strings.TrimSpace(a.ProxyPoolID) != "" || strings.TrimSpace(a.ProxyURL) != "" {
				pm := strings.TrimSpace(a.ProxyMode)
				if pm == "" {
					pm = "proxy"
				}
				norm, perr := s.validateAndNormalizeProxyRoute(ProxyRouteInput{
					Mode:        pm,
					ProxyPoolID: a.ProxyPoolID,
					ProxyURL:    a.ProxyURL,
				}, nil)
				if perr != nil {
					return actool.Errorf("Invalid task agent configuration: " + perr.Error()), nil
				}
				if norm.Mode != "inherit" {
					validatedProxy = &ProxyRouteInput{
						Mode:        norm.Mode,
						ProxyPoolID: norm.ProxyPoolID,
						ProxyURL:    norm.ProxyURL,
					}
				}
			}
			name := ""
			autoTitleEnabled := s.m.pg.GetBool(db.SettingTaskAutoTitle, false)
			if autoTitleEnabled {
				if err := ctx.Err(); err != nil {
					return actool.Errorf(err.Error()), nil
				}
				active, activeErr := s.m.pg.ActiveProfile()
				if activeErr != nil {
					log.Printf("[auto-title] active profile lookup failed: %v", activeErr)
				} else if active == nil {
					log.Printf("[auto-title] no active profile")
				} else if prov, _, providerOK := s.providerForProfile(active.ID); providerOK {
					titleCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
					defer cancel()
					generated, titleErr := agent.GenerateAutoTitle(titleCtx, prov, a.Description+"\n"+a.Goal)
					if err := ctx.Err(); err != nil {
						return actool.Errorf(err.Error()), nil
					}
					if titleErr == nil {
						name = generated
					} else {
						log.Printf("[auto-title] task title generation failed: %v", titleErr)
					}
				} else {
					log.Printf("[auto-title] task provider unavailable for active profile %d", active.ID)
				}
			}
			if autoTitleEnabled {
				if err := ctx.Err(); err != nil {
					return actool.Errorf(err.Error()), nil
				}
			}
			t, err := s.m.CreateTaskWithOptions(a.Description, a.Goal, db.TaskCreateOptions{
				Name:            name,
				SourceTaskIDs:   sourceIDs,
				LLMProfileIDs:   llmIDs,
				NoResultSeconds: a.NoResultSeconds, NoResultMinFindings: a.NoResultMinFindings, NoResultMinSeverity: a.NoResultMinSeverity,
				TimeoutSeconds:       a.TimeoutSeconds,
				PlanHeartbeatSeconds: a.PlanHeartbeatSeconds,
			})
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if a.ParentRef != "" {
				t.ParentRef = a.ParentRef
				if id, e := strconv.ParseInt(t.ID, 10, 64); e == nil {
					_ = s.m.PG().SetParentRef(id, a.ParentRef)
				}
			}
			if sessID := agent.RunInfoFrom(ctx).SessionID; sessID != "" {
				newDesc, newGoal, copied := transferSessionAttachmentsToTask(s.m.dir, sessID, t.ID, a.Attachments, a.Description, a.Goal)
				if copied > 0 {
					a.Description, a.Goal = newDesc, newGoal
					t.Description, t.Goal = newDesc, newGoal
					if id, e := strconv.ParseInt(t.ID, 10, 64); e == nil && s.m.pg != nil {
						_, _ = s.m.pg.Exec(`UPDATE tasks SET description=$2, goal=$3 WHERE id=$1`, id, newDesc, newGoal)
					}
				}
			}
			if validatedProxy != nil {
				if _, perr := s.setContainerProxyRoute("task", t.ID, *validatedProxy); perr != nil {
					log.Printf("[spawn_task] Task #%s failed to apply proxy routing: %v", t.ID, perr)
				}
			}
			// The shared post-construction process reuses the same launchTask section as the HTTP creation task (server.go createTask):
			// seed + do goal decomposition visibly in the background (round 0/LLM step/goal one by one) + engine.Run.
			// seed_first_intent defaults to false (standard is planned first and then executed); simple tasks can be enabled to directly deliver a work test.
			s.launchTask(t, a.Description+" "+a.Goal, a.SeedFirstIntent)
			return actool.Text(fmt.Sprintf("task created: %s", t.ID)), nil
		})
}

func (s *Server) toolPauseTask() actool.CoreTool {
	return wrTool("pause_task", "Pauses the specified task (stops its planner/worker loop).",
		objSchema(map[string]any{"task_id": strParam("task id to pause")}, "task_id"),
		func(_ context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				TaskID string `json:"task_id"`
			}
			_ = json.Unmarshal(in, &a)
			t, ok := s.m.Task(a.TaskID)
			if !ok {
				return actool.Errorf("task does not exist: " + a.TaskID), nil
			}
			if _, err := s.applyTaskControlWithCause(t, "pause", agent.AbortPausedByOrchestrator); err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return actool.Text("task paused: " + a.TaskID), nil
		})
}

func (s *Server) toolResumeTask() actool.CoreTool {
	return wrTool("resume_task",
		"Resume a paused task, or reopen a task that has ended (done/failed/timeout) and still has unfinished goals or pending (open) intentions to run (retain existing exploration maps, discoveries, and frontiers, and do not create new duplicate tasks). When the user requests to continue/restart an existing task, give priority to using this tool (or set_task_goals / add_task_intent), and do not use spawn_task to start a new repeated task.",
		objSchema(map[string]any{"task_id": strParam("Task id to be restored/reopened; can be omitted in the main Agent dialog within the task (defaults to current task)")}),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				TaskID string `json:"task_id"`
			}
			_ = json.Unmarshal(in, &a)
			rawID := strings.TrimSpace(a.TaskID)
			if info := agent.RunInfoFrom(ctx); info.TaskID > 0 {
				curID := strconv.FormatInt(info.TaskID, 10)
				if rawID == "" {
					rawID = curID
				} else if canon, ok := canonicalTaskID(rawID); !ok || canon != curID {
					return actool.Errorf(fmt.Sprintf("Currently in the context of task #%s, only the current task can be resumed", curID)), nil
				}
			}
			if rawID == "" {
				return actool.Errorf("task_id is required"), nil
			}
			t, ok := s.lookupTask(rawID)
			if !ok {
				return actool.Errorf("task does not exist: " + rawID), nil
			}
			res, err := s.resumeOrReopenTask(t, agent.AbortPausedByOrchestrator)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			return jsonResult(map[string]any{"task_id": t.ID, "status": res.Status, "queued": res.Queued})
		})
}

func (s *Server) toolGetTaskGraph() actool.CoreTool {
	return roTool("get_task_graph", "Read the exploration graph overview of the specified task (same as graph_overview: asset count/frontier/discovery/coverage, etc.), specify the task with task_id.",
		objSchema(map[string]any{"task_id": strParam("task id")}, "task_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).GraphOverviewTool)
		})
}

func (s *Server) toolListTaskFindings() actool.CoreTool {
	return roTool("list_task_findings", "Read the confirmed vulnerability of the specified task (including flag/PoC; each strip has id/task_id/intent_id/vulnclass/severity/summary/status), and use task_id to specify the task.",
		objSchema(map[string]any{"task_id": strParam("task id")}, "task_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).ListFindingsTool)
		})
}

func (s *Server) toolAddHint() actool.CoreTool {
	return wrTool("add_task_hint", "Inject strategic hints into the specified task (the planner of the task will read it when generating intent in the next round). \n"+
		"★Batch priority: Put multiple hints into the hints array and submit them at once (return the ids array, in the same length and order as hints, and the failed item id=0); for a single hint, omit hints and send it directly to the top-level text.",
		objSchema(map[string]any{
			"task_id":      strParam("task id"),
			"hints":        map[string]any{"type": "array", "description": "[Use this first] Prompt array, each element field is the same as the top level (text/asset_ids/traffic_refs).", "items": objSchema(map[string]any{"text": strParam("Prompt content"), "asset_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}, "traffic_refs": agent.HintTrafficSchema()})},
			"text":         strParam("[Single item] Prompt content"),
			"traffic_refs": agent.HintTrafficSchema(),
			"asset_ids":    map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Anchored asset id (optional, 0/1/multiple; asset id within this task)"},
		}, "task_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).AddHintTool)
		})
}

func (s *Server) toolSetTaskGoals() actool.CoreTool {
	return wrTool("set_task_goals",
		"Add an exploration goal to the specified task, write the task map and automatically bring the completed/suspended task back to the running state to continue planning and execution (retaining the existing map and findings, no need to start a new task). \n"+
			"★Batch priority: Put multiple goals into the goals array and submit them at once (the ids are returned in the same length and order, and the failed item id=0, see errors for details); for a single item, goals are omitted and given directly to the top-level text.",
		objSchema(map[string]any{
			"task_id":   strParam("task id"),
			"goals":     map[string]any{"type": "array", "description": "[Use this first] The target array to be added is processed in order. Each element: text (required, an independently verifiable end goal) + vulnclass (optional).", "items": objSchema(map[string]any{"text": strParam("An independently verifiable end goal"), "vulnclass": strParam("Optional: Corresponding vulnerability class, such as SQLi/IDOR")}, "text")},
			"text":      strParam("[Single Article] An independently verifiable end goal"),
			"vulnclass": strParam("[Single entry] Corresponding vulnerability class (if clear), such as SQLi/IDOR; business logic target can be left blank"),
		}, "task_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).SetGoalsTool)
		})
}

func (s *Server) toolAddTaskIntent() actool.CoreTool {
	return wrTool("add_task_intent",
		"Directly issue exploration intentions (intent) to specified tasks and write them into the frontier, and automatically bring completed/suspended tasks back to the running state for workers to pick up and execute (retaining existing maps and discoveries, without starting new tasks). \n"+
			"★Priority batch: put multiple directions into the intents array and submit it at once (the ids are returned in the same length and order, the failed item id=0, see errors for details); for a single entry, the intents are omitted and given directly to the top-level summary.",
		objSchema(map[string]any{
			"task_id":    strParam("task id"),
			"intents":    map[string]any{"type": "array", "description": "[Use this first] The exploration direction array to be added, each element field is the same as the top level (summary/asset_ids/parent_ids/priority).", "items": objSchema(map[string]any{"summary": strParam("Summary of exploration directions"), "asset_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}, "parent_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}, "priority": map[string]any{"type": "integer"}}, "summary")},
			"summary":    strParam("[Single article] Describe this exploration direction in one sentence: what to do + why"),
			"asset_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Target asset id (optional, 0/1/multiple)"},
			"parent_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Upstream anchor point fact/finding node id (optional, 0/1/multiple; please leave blank for the top-level new direction)"},
			"priority":   map[string]any{"type": "integer", "description": "Priority 0-10, default 5; direct investment urgent intention recommendation 8-10"},
		}, "task_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).AddIntentTool)
		})
}

func (s *Server) toolGetWorkerTrace() actool.CoreTool {
	return roTool("get_task_worker_trace",
		"See the execution process of a certain work (intention) in the specified task: get_task_worker_trace(task_id, intent_id) to see the step summary; then add step_ids=[...] to get the complete content of those steps (up to 5 at a time, only the first 5 will be returned in multi-pass).",
		objSchema(map[string]any{
			"task_id":   strParam("task id"),
			"intent_id": map[string]any{"type": "integer", "description": "Intent id (work in this task)"},
			"step_ids":  map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Optional: Step ids to retrieve the complete content (up to 5 at a time, only the first 5 will be returned for multi-pass, and the rest are listed in omitted_step_ids)"},
		}, "task_id", "intent_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).GetWorkerTraceTool)
		})
}

func (s *Server) toolListWorkerTraces() actool.CoreTool {
	return roTool("list_task_worker_traces", "List the work (intent) + the number of steps that have been run in the specified task, which can be used to find out which work is worth looking at (reuse get_task_worker_trace).",
		objSchema(map[string]any{"task_id": strParam("task id")}, "task_id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).ListWorkerTracesTool)
		})
}

func (s *Server) toolSearchWorkerTraces() actool.CoreTool {
	return roTool("search_task_worker_traces", "Search the execution process of all work in the specified task by keyword (return hit step summary + intent_id).",
		objSchema(map[string]any{"task_id": strParam("task id"), "q": strParam("Search keywords")}, "task_id", "q"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).SearchWorkerTracesTool)
		})
}

func (s *Server) toolGetTaskNodeDetail() actool.CoreTool {
	return roTool("get_task_node_detail",
		"Read the complete content of an exploration graph node in the specified task (findings/facts/intentions/goals: summary + details/evidence/PoC). id is the id of the exploration node (such as the id returned by report_finding, or the id in list_task_findings). Use it to get complete evidence of the vulnerability before writing a vulnerability report.",
		objSchema(map[string]any{
			"task_id": strParam("task id"),
			"id":      map[string]any{"type": "integer", "description": "Exploration graph node id (non-asset id)"},
		}, "task_id", "id"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			return s.delegateToTask(ctx, in, (*agent.ToolSet).NodeDetailTool)
		})
}

// toolUpdateFindingReport writes/overwrites a finding's detailed Markdown report.
// finding_id is the id report_finding returned ("finding recorded: <id>", the
// finding node id). The write (SetFindingReportByNodeID) is keyed by node_id and
// task-agnostic, so this host tool needs no task_id / exploration store.
func (s *Server) toolUpdateFindingReport() actool.CoreTool {
	return wrTool("update_finding_report",
		"Write/update [detailed report] (full text in Markdown, covering the entire paragraph with the old content) for registered vulnerabilities. finding_id passes the id returned by report_finding (the number in \"finding recorded: <id>\"). The report recommendations include: vulnerability overview, impact and harm, reproduction steps, evidence/PoC, and repair suggestions.",
		objSchema(map[string]any{
			"finding_id":       map[string]any{"type": "integer", "description": "Target vulnerability id (id returned by report_finding)"},
			"report":           strParam("Full text of detailed report, Markdown format"),
			"evidence_version": map[string]any{"type": "integer", "description": "The evidence version returned by get_finding_traffic; used to prevent reports from overwriting new evidence changes"},
		}, "finding_id", "report"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				EvidenceVersion *int64          `json:"evidence_version"`
				FindingID       json.RawMessage `json:"finding_id"`
				Report          string          `json:"report"`
			}
			_ = json.Unmarshal(in, &a)
			nodeID := parseProfileID(a.FindingID) // Reuse "number or numeric string" parsing
			if nodeID <= 0 {
				return actool.Errorf("finding_id is invalid"), nil
			}
			fid, err := s.m.pg.FindingIDByNodeID(nodeID)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if fid > 0 {
				if err := s.checkCaseReviewScope(ctx, "update_finding_report", findingCaseRequest{FindingID: json.RawMessage(i64s(fid))}); err != nil {
					return actool.Errorf(err.Error()), nil
				}
				if f, err := s.m.pg.GetFinding(fid); err == nil && f != nil && f.TaskID != nil {
					if err := s.archiveFindingScreenshots(*f.TaskID, a.Report); err != nil {
						return actool.Errorf("Failed to archive report screenshot: " + err.Error()), nil
					}
				}
				if conversationID := intercept.ConvIDFromContext(ctx); conversationID > 0 {
					if err := s.m.pg.SetFindingReportConversationID(fid, conversationID); err != nil {
						return actool.Errorf("Correlation reporting dialog failed: " + err.Error()), nil
					}
				}
			}
			n, err := s.m.pg.SetFindingReportVersionByNodeID(ctx, nodeID, a.Report, a.EvidenceVersion)
			if err != nil {
				return actool.Errorf(err.Error()), nil
			}
			if n == 0 {
				return actool.Errorf(fmt.Sprintf("The vulnerability record corresponding to finding_id=%d was not found (use report_finding to register first)", nodeID)), nil
			}
			return actool.Text(fmt.Sprintf("finding %d report updated (%d chars)", nodeID, len(a.Report))), nil
		})
}

// deriveTaskStatus mirrors listTasks' status derivation for the list_tasks tool.
func (s *Server) deriveTaskStatus(t *Task) string {
	lifecycle := t.lifecycleSnapshot()
	switch {
	case isTerminalStatus(lifecycle.Status):
		return lifecycle.Status
	case lifecycle.Paused || s.engine.IsPaused(t.ID):
		return "paused"
	case s.engine.ReadyFor(t) && s.engine.Started(t.ID):
		return "running"
	}
	return "created"
}

// orchestrationToolSeeds seeds the cross-task tools into the tools table so they
// are bindable per-agent (default: bound to nobody — opt-in for orchestration
// agents). First-insert only, like the traffic seeds.
func defaultOrchestrationToolBindings(name string) json.RawMessage {
	switch {
	case name == "resume_task":
		return json.RawMessage(`["auto","mainagent"]`)
	case name == "list_proxy_pool" || name == "set_task_proxy" ||
		name == "list_task_schedules" || name == "create_task_schedule" ||
		name == "update_task_schedule" || name == "delete_task_schedule":
		return json.RawMessage(`["auto","mainagent","pentest"]`)
	case name == "bind_finding_traffic" || strings.Contains(name, "finding_case") || name == "search_finding_duplicates" || name == "get_finding_record" || name == "merge_finding_records":
		return json.RawMessage(`["reporter"]`)
	default:
		return json.RawMessage(`["auto"]`)
	}
}

func (s *Server) seedOrchestrationTools() {
	// task-op + platform tools default-bind to the built-in Auto agent
	// operating platform). The first insertion of SeedTool takes effect; rows that have been seeded in the old library are supplemented by seedAutoDefaultBindings.
	autoAgents, _ := json.Marshal([]string{"auto"})
	for _, t := range s.orchestrationTools() {
		schema, _ := json.Marshal(t.InputSchema())
		_ = s.m.PG().SeedTool(t.Name(), t.Description(), schema, defaultOrchestrationToolBindings(t.Name()))
	}
	for _, t := range s.platformTools() {
		schema, _ := json.Marshal(t.InputSchema())
		_ = s.m.PG().SeedTool(t.Name(), t.Description(), schema, autoAgents)
	}
	s.refreshBuiltinToolSchemas()
	s.seedAutoDefaultBindings()
	s.seedTaskReopenBindings()
	s.seedProxyToolBindings()
	s.seedScheduleToolBindings()
	s.seedPlannerDefaultBindings()
	s.seedPlannerListAssetsBinding()
	s.seedCompanyScopeRebind()
	s.seedWorkerReadToolsUnbind() // list_facts/list_companies/list_worker_traces Unbind from worker by default (one-time)
	s.seedWorkerReadbackRebind()  // Fix accidental deletion of old migration: bind search_all_worker_traces/get_worker_trace/node_detail back to worker (one-time)
	s.seedAutoReportFindingBinding()
	s.unbindGoalMetDefault()
	s.reseedGoalsPrompt()             // The goals prompt word is added to the "pumping operation constraint" step → a new default version is added to the old library (one-time)
	s.reseedAutoPrompt()              // auto prompt word is added to resume_task/set_task_goals/add_task_intent and the principle of continuation in place (one-time)
	s.reseedMainAgentPrompt()         // The mainagent prompt word is added to resume_task guidance (one-time)
	s.reseedPlannerPrompt()           // Planner prompt: rewrite "0 intention" justification + add quantitative acceptance check (one-time)
	s.reseedWorkerPrompt()            // worker prompt word: add negative conclusion evidence threshold (one-time)
	s.seedReporterAgent()             // Preset "report writing" agent + tool binding + finding trigger (one-time)
	s.upgradeReporterTriggerMessage() // Migration of old database: let reporter return evidence_version (one-time)
	s.migrateReporterWorkflow()       // Fix reproduction tool/prompt word binding left over from old library
	if s.m.pg.GetBool(settingBrowserScreenshot, defaultBrowserScreenshot) {
		// Re-apply the opt-in after startup seeding so an existing database gets
		// both reporter visibility and the repaired Playwright launch arguments.
		if err := s.setReporterBrowserScreenshotVisibility(true); err != nil {
			log.Printf("[reporter] Screenshot MCP startup configuration synchronization failed: %v", err)
		}
	}
	s.seedFindingTrafficTools() // Added optional evidence parameters and read-only evidence tools, retaining user configurations
	s.seedFindingWorkflowTools()
	s.seedFindingCaseTools()
	// Note: pentest's default tool bindings do not need to be migrated - BuiltToolSeeds is
	// list_assets/insert_assets/report_finding/list_findings/list_companies together with
	// Just seed pentest together (the project does not have old libraries yet and will not be migrated).
}

// migrateReporterWorkflow repairs databases created by the short-lived
// structured-reproduction reporter. That workflow referenced
// update_finding_reproduction, which is no longer a runtime tool; leaving the
// old prompt/trigger in place makes a newly reported vulnerability fail after
// all evidence has already been collected. User-authored reporter prompts are
// preserved unless they contain the removed tool contract.
func (s *Server) migrateReporterWorkflow() {
	const flag = "reporter_workflow_markdown_v2"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }()

	reporter, err := s.m.pg.GetAgentByKey("reporter")
	if err != nil || reporter == nil {
		return
	}
	if current, err := s.m.pg.CurrentPrompt(reporter.ID); err == nil &&
		(strings.Contains(current, "update_finding_reproduction") || strings.Contains(current, "Vulnerability steps to write agent")) {
		if _, err := s.m.pg.ResetPromptToDefault(reporter.ID, agent.ReporterDefaultPrompt); err != nil {
			log.Printf("[reporter] Old version prompt word migration failed: %v", err)
		} else {
			log.Printf("[reporter] The prompt words of the old version of the recurrence steps have been migrated to the Markdown reporting process")
		}
	}

	// Only the bindings required by the current reporting process are completed, and other existing configurations by the administrator are not overwritten.
	_ = s.m.pg.AddAgentToToolBinding("reporter", []string{
		"update_finding_report", "get_finding_traffic", "bind_finding_traffic",
		"get_task_node_detail", "list_task_findings", "get_task_worker_trace",
		"list_task_worker_traces", "search_task_worker_traces", "get_task_graph",
	})
	// Old lines remain in the tools directory for historical auditing, but can no longer be advertised or called by the runtime.
	if _, err := s.m.pg.Exec(`UPDATE tools SET enabled=false, updated_at=now() WHERE key='update_finding_reproduction' AND system`); err != nil {
		log.Printf("[reporter] Old reproduction tool deactivation failed: %v", err)
	}

	triggers, err := s.m.pg.ListTriggersFor("reporter")
	if err != nil {
		log.Printf("[reporter] Failed to read trigger: %v", err)
		return
	}
	for _, t := range triggers {
		if !t.OnToolCall || !strings.Contains(t.ToolCallMessage, "update_finding_reproduction") {
			continue
		}
		t.ToolCallMessage = reporterToolCallMessage
		if err := s.m.pg.UpdateTrigger(t); err != nil {
			log.Printf("[reporter] Old trigger migration failed: %v", err)
			continue
		}
		log.Printf("[reporter] Migrated old reproduction trigger to report save process")
	}
}

// refreshBuiltinToolSchemas propagates code schema/description changes on the
// orchestration + platform tools into already-seeded rows ONCE per version flag —
// SeedTool is first-insert-only, so a new param (e.g. spawn_task of llm_profile) never
// reaches an old DB otherwise. Preserves each tool's agent binding + enabled flag.
// Bump the flag whenever these tools' schemas/descriptions change in code.
func (s *Server) refreshBuiltinToolSchemas() {
	const flag = "tool_schema_refresh_v11_schedule_tools"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	tools := append(s.orchestrationTools(), s.platformTools()...)
	for _, t := range tools {
		schema, _ := json.Marshal(t.InputSchema())
		if err := s.m.pg.RefreshToolDefaults(t.Name(), t.Description(), schema); err != nil {
			log.Printf("[tools] refresh %s schema failed: %v", t.Name(), err)
		}
	}
	// At the same time, some built-in agent tools are refreshed as code defaults:
	//   - goal_met: The description of the old library seed is misleading with "end this round of planning", which will make the planner regard it as
	//     The method of "ending empty rounds" and misjudgment that the entire mission was completed as soon as the run started.
	//   - insert_assets: Add related input parameter (mark whether the asset is related to the current task and determine whether to enter coverage),
	//     SeedTool is first inserted only if the schema of the old library has been seeded, otherwise this new parameter will not be received.
	//   - list_facts: changed to paging, added limit/before/q input parameters; the old library has been seeded with an empty schema, otherwise
	//     "No parameters" is displayed on the tool management page, and the model cannot obtain these parameter descriptions.
	refreshBuiltin := map[string]bool{"goal_met": true, "insert_assets": true, "list_facts": true}
	for _, sd := range agent.BuiltinToolSeeds() {
		if !refreshBuiltin[sd.Key] {
			continue
		}
		schema, _ := json.Marshal(sd.Schema)
		if err := s.m.pg.RefreshToolDefaults(sd.Key, sd.Desc, schema); err != nil {
			log.Printf("[tools] refresh %s desc failed: %v", sd.Key, err)
		}
	}
	_ = s.m.pg.SetSetting(flag, "true")
	log.Printf("[tools] Refreshed orchestration/platform tool schema to code default (one-time)")
}

// unbindGoalMetDefault removes goal_met's default "planner" binding ONCE (guarded by
// a settings flag), so existing DBs match the new default of NO agent. goal_met bypasses
// per-goal prove_goal to declare the whole task done — powerful/risky and redundant with
// the prove_goal→auto-complete path — so it ships unbound; users can re-bind it per agent
// in the UI. A user's own binding to another agent is untouched (we only strip planner).
func (s *Server) unbindGoalMetDefault() {
	const flag = "goal_met_unbind_default_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	if err := s.m.pg.RemoveAgentFromTool("planner", "goal_met"); err != nil {
		log.Printf("[tools] goal_met failed to unbind planner: %v", err)
		return
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// reseedGoalsPrompt refreshes the prompt word of the goals goal disassembler to [current code default] - because the default text is added
// "First extract the operation constraints (set_constraints) and then remove the target" step, and SeedPromptIfEmpty is first inserted into only, the old library
// The existing version 1 cannot receive this step. Use version management here [Add a new version] and switch to it (ResetPromptToDefault),
// The old version is still retained in the history. If the user has customized it, it can be retrieved from the version record. settings flag guard → do it only once;
// In the future, the default will be to bump this flag. Brand new libraries do not need to be processed (SeedPromptIfEmpty has been seeded with the latest default).
func (s *Server) reseedGoalsPrompt() {
	const flag = "goals_prompt_constraint_step_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }() // Only try once whether successful or not
	a, err := s.m.pg.GetAgentByKey("goals")
	if err != nil || a == nil {
		return // When the new library has not yet created an agent line, seedPrompts will directly seed the latest default, without this migration.
	}
	tmpl := agent.BuiltinPromptSeeds()["goals"]
	if tmpl == "" {
		return
	}
	// The new library seedPrompts has been seeded and the latest default → the current version is equal to the code default, no need to add duplicate versions.
	if cur, err := s.m.pg.CurrentPrompt(a.ID); err == nil && cur == tmpl {
		return
	}
	if _, err := s.m.pg.ResetPromptToDefault(a.ID, tmpl); err != nil {
		log.Printf("[prompts] goals Refresh prompt word to new one. Default failure: %v", err)
		return
	}
	log.Printf("[prompts] A new default version of the goals prompt word has been added (adding the pumping operation constraint step, one-time)")
}

// reseedMainAgentPrompt Refresh the mainagent prompt word to [current code default] - the default text has added "Target All
// After achieving the add_intent direct investment intention, ask the person whether to register as an official target" this guidance, and SeedPromptIfEmpty is first inserted
// Only, existing versions of the old library cannot be received. Use version management [Add a new version] and switch to it (ResetPromptToDefault), the old version is still
// It is retained in the history. If the user has customized it, it can be retrieved from the version record. settings flag guard → Do this only once. Brand new library does not need to be processed
// (SeedPromptIfEmpty has seeded latest default). Completely isomorphic to reseedGoalsPrompt.
func (s *Server) reseedMainAgentPrompt() {
	const flag = "mainagent_prompt_task_reopen_v2"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }() // Only try once whether successful or not
	a, err := s.m.pg.GetAgentByKey("mainagent")
	if err != nil || a == nil {
		return // When the new library has not yet created an agent line, seedPrompts will directly seed the latest default, without this migration.
	}
	tmpl := agent.BuiltinPromptSeeds()["mainagent"]
	if tmpl == "" {
		return
	}
	// The new library seedPrompts has been seeded and the latest default → the current version is equal to the code default, no need to add duplicate versions.
	if cur, err := s.m.pg.CurrentPrompt(a.ID); err == nil && cur == tmpl {
		return
	}
	if _, err := s.m.pg.ResetPromptToDefault(a.ID, tmpl); err != nil {
		log.Printf("[prompts] Refreshing mainagent prompt word to new one fails by default: %v", err)
		return
	}
	log.Printf("[prompts] The mainagent prompt word has been added with a new default version (added to ask to create the goal after the goal is achieved, one-time)")
}

// reseedAutoPrompt Refresh the auto prompt word to [current code default] - add resume_task /
// set_task_goals / add_task_intent and the principle of "continuing in place takes precedence over creating new tasks".
func (s *Server) reseedAutoPrompt() {
	const flag = "auto_prompt_task_reopen_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }()
	a, err := s.m.pg.GetAgentByKey("auto")
	if err != nil || a == nil {
		return
	}
	tmpl := agent.BuiltinPromptSeeds()["auto"]
	if tmpl == "" {
		return
	}
	if cur, err := s.m.pg.CurrentPrompt(a.ID); err == nil && cur == tmpl {
		return
	}
	if _, err := s.m.pg.ResetPromptToDefault(a.ID, tmpl); err != nil {
		log.Printf("[prompts] auto Refresh prompt word to new one. Default failure: %v", err)
		return
	}
	log.Printf("[prompts] The auto prompt word has been added with a new default version (add resume_task/set_task_goals/add_task_intent, one-time)")
}

// reseedPlannerPrompt Refresh the planner prompt word to [current code default] - the default text has been streamlined and restructured, and "restraint" has been downgraded to
// Only duplicates are removed, "depth takes precedence over coverage" and "hard bottom line: the goal must be produced if the goal is not achieved and there is no intention to run", and a bound is added to the review of negative conclusions.
// Every time there is a substantial change to the default, bump the flag below (currently v2) to let the existing old library refresh again. SeedPromptIfEmpty is first inserted only. The existing version of the old library cannot be received, so version management is used.
// [Add a new version] and switch to it (ResetPromptToDefault). The old version is still retained in the history. If the user has customized it, he can record it from the version.
// retrieve. settings flag guard → Do this only once. Brand new libraries do not need to be processed (SeedPromptIfEmpty has been seeded with the latest default). with
// reseedGoalsPrompt is completely isomorphic.
func (s *Server) reseedPlannerPrompt() {
	const flag = "planner_prompt_compact_realistic_v2"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }() // Only try once whether successful or not
	a, err := s.m.pg.GetAgentByKey("planner")
	if err != nil || a == nil {
		return // When the new library has not yet created an agent line, seedPrompts will directly seed the latest default, without this migration.
	}
	tmpl := agent.BuiltinPromptSeeds()["planner"]
	if tmpl == "" {
		return
	}
	// The new library seedPrompts has been seeded and the latest default → the current version is equal to the code default, no need to add duplicate versions.
	if cur, err := s.m.pg.CurrentPrompt(a.ID); err == nil && cur == tmpl {
		return
	}
	if _, err := s.m.pg.ResetPromptToDefault(a.ID, tmpl); err != nil {
		log.Printf("[prompts] Planner prompt word reloading fails by default: %v", err)
		return
	}
	log.Printf("[prompts] A new default version has been added to the planner prompt word (simplified reconstruction + restrained downgrade and deduplication + depth priority + negative review upper bound, one-time)")
}

// reseedWorkerPrompt refreshes the worker prompt word to [current code default] - the default text record_fact section deletes the "negative conclusion"
// Write the entire sentence "observation + tentative reading", and decouple confidence (observed/inferred) from "whether the original intention and means have been exhausted" (these are easy to mislead planners),
// At the same time, the facts array is tightened into a few exceptions that are "completely independent of each other and cannot be merged". Bump flag to v3 to refresh the existing old library.
// SeedPromptIfEmpty is first inserted only. The existing version of the old library cannot be received, so use version management [Add a new version] and cut it. The old version will still be retained in the history and can be retrieved.
// settings flag guard → Do this only once. Brand new libraries require no processing. Completely isomorphic to reseedGoalsPrompt.
func (s *Server) reseedWorkerPrompt() {
	const flag = "worker_prompt_compact_v4"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }() // Only try once whether successful or not
	a, err := s.m.pg.GetAgentByKey("worker")
	if err != nil || a == nil {
		return // When the new library has not yet created an agent line, seedPrompts will directly seed the latest default, without this migration.
	}
	tmpl := agent.BuiltinPromptSeeds()["worker"]
	if tmpl == "" {
		return
	}
	// The new library seedPrompts has been seeded and the latest default → the current version is equal to the code default, no need to add duplicate versions.
	if cur, err := s.m.pg.CurrentPrompt(a.ID); err == nil && cur == tmpl {
		return
	}
	if _, err := s.m.pg.ResetPromptToDefault(a.ID, tmpl); err != nil {
		log.Printf("[prompts] Refreshing worker prompt word to new one fails by default: %v", err)
		return
	}
	log.Printf("[prompts] A new default version has been added to the worker prompt word (the context segment converges to list_assets/list_findings, and list_facts/node_detail/asset_neighbors is removed, one-time)")
}

// reporterToolCallMessage must unconditionally require get_finding_traffic to be read once before writing the report.
// This tool is read-only and "does not rely on the capture switch". The evidence of manual binding can be read whether automatic binding is turned off or off. If here
// It is written as "Read only when automatic binding is enabled". When the default configuration is turned off, the reporter will not pass evidence_version.
// SetFindingReportVersionByNodeID writes -1 according to legacy semantics, vulnerability details and Markdown export
// From now on, "Evidence has changed, report needs to be updated" is always there, and there is no entry on the UI to clear it.
const reporterToolCallMessage = "A vulnerability has just been registered by report_finding above. Please read the finding_id (independent vulnerability record ID) and finding_node_id (exploration node ID) returned in JSON," +
	"First use get_finding_traffic(finding_id) to read the current evidence list and its version (an empty list is normal, write the report as usual);" +
	"If the running guide enables automatic binding, verify and correlate the traffic of this vulnerability before reading. Node details use finding_node_id." +
	"Finally call update_finding_report(finding_id=finding_node_id, report, evidence_version=actual read version) to save," +
	"evidence_version must be passed, otherwise the report will be permanently marked as pending update. Do not mix the two numbers."

// Legacy trigger messages (0.3.8 and earlier). Only records that are still word-for-word identical to it will be overwritten by the migration, and changes made by the user will remain unchanged.
const reporterToolCallMessageV1 = "A vulnerability has just been registered by report_finding above. Please remove finding_id from trigger context" +
	"(The tool returns the number in \"finding recorded: <id>\") and the task id. Write a detailed report of the vulnerability according to your responsibilities." +
	"Finally call update_finding_report(finding_id, report) to save."

// upgradeReporterTriggerMessage refreshes the reporter trigger message that still has the default copy in the old library to a new version.
// seedReporterAgent is guarded by reporter_agent_seed_v1 and only writes triggers when creating a new agent, so
// The upgraded library cannot get new copy - the tool schema is completed by seedFindingTrafficTools
// evidence_version, but nothing tells the reporter to use it. It is a one-time operation and only covers unmodified copy.
func (s *Server) upgradeReporterTriggerMessage() {
	const flag = "reporter_trigger_evidence_version_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }() // Just try it once
	triggers, err := s.m.pg.ListTriggersFor("reporter")
	if err != nil {
		log.Printf("[reporter] Failed to read trigger: %v", err)
		return
	}
	for _, t := range triggers {
		if !t.OnToolCall || t.ToolCallMessage != reporterToolCallMessageV1 {
			continue // If the user changes it or it is not a finding trigger, it will not move.
		}
		t.ToolCallMessage = reporterToolCallMessage
		if err := s.m.pg.UpdateTrigger(t); err != nil {
			log.Printf("[reporter] Upgrade trigger message failed: %v", err)
			return
		}
		log.Printf("[reporter] The trigger message has been upgraded to read and return evidence_version")
	}
}

// seedReporterAgent presets a "report writing" custom agent (builtin=false, can be edited/delete in the UI):
// Bind update_finding_report + task query tool, and hang a "report_finding is triggered when called"
// Trigger - triggers it to write a detailed report every time a vulnerability is registered. One-time (settings flag guard): It will not be recreated after the user deletes it.
// Dependency: The orchestration tool has been stored in SeedTool above this function, so it can be bound.
func (s *Server) seedReporterAgent() {
	const flag = "reporter_agent_seed_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	defer func() { _ = s.m.pg.SetSetting(flag, "true") }() // Only try once whether successful or not

	if exist, _ := s.m.pg.GetAgentByKey("reporter"); exist != nil {
		return // The key is occupied (created manually by the user) - not overwritten
	}
	a, err := s.m.pg.CreateAgent("reporter", "report writing",
		"Writing detailed vulnerability reports: Automatically trigger when a vulnerability is discovered, write a Markdown report after checking the evidence and execution process, and write back.")
	if err != nil {
		log.Printf("[reporter] Failed to create agent: %v", err)
		return
	}
	if err := s.m.pg.SeedPromptIfEmpty(a.ID, agent.ReporterDefaultPrompt); err != nil {
		log.Printf("[reporter] seed prompt failed: %v", err)
	}
	// Trigger run strategy: parallel + none - one vulnerability report, multiple findings written in parallel.
	// merge must be none: otherwise (default all) a wave of finding will be merged into one run, and parallelization will be meaningless.
	// maxParallel=5: Maximum of 5 reporting sessions at the same time to avoid too many LLM calls at once.
	if err := s.m.pg.SetAgentTriggerBehavior("reporter", "parallel", "none", 5); err != nil {
		log.Printf("[reporter] Failed to set trigger run policy: %v", err)
	}
	// Tools needed to bind it: write reports + read evidence/execution process/situation.
	if err := s.m.pg.AddAgentToToolBinding("reporter", []string{
		"update_finding_report", "get_task_node_detail", "list_task_findings",
		"get_task_worker_trace", "list_task_worker_traces", "search_task_worker_traces",
		"get_task_graph",
	}); err != nil {
		log.Printf("[reporter] Binding tool failed: %v", err)
	}
	// Trigger: report_finding is triggered when it is called (the tool returns "finding recorded: <id>" with finding_id,
	// The task id is also in the trigger message).
	if _, err := s.m.pg.CreateTrigger(&db.AgentTrigger{
		AgentKey:        "reporter",
		Enabled:         true,
		OnToolCall:      true,
		ToolNames:       []string{"report_finding"},
		ToolCallMessage: reporterToolCallMessage,
	}); err != nil {
		log.Printf("[reporter] Failed to create trigger: %v", err)
	}
	log.Printf("[reporter] \"Report Writing\" agent + finding trigger has been preset")
}

// seedAutoReportFindingBinding adds "auto" to report_finding's binding ONCE so
// conversation-context agents can call it without requiring an intent_id.
func (s *Server) seedAutoReportFindingBinding() {
	const flag = "auto_report_finding_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	if err := s.m.pg.AddAgentToToolBinding("auto", []string{"report_finding"}); err != nil {
		log.Printf("[auto] report_finding Default binding failed: %v", err)
		return
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// seedPlannerDefaultBindings adds "planner" to report_finding's binding ONCE
// (guarded by a settings flag), so existing DBs — whose report_finding row was
// seeded as worker-only — also let the planner record findings. Fresh DBs already
// get it via PlannerTools(); this only backfills without overriding a user unbind.
func (s *Server) seedPlannerDefaultBindings() {
	const flag = "planner_report_finding_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	if err := s.m.pg.AddAgentToToolBinding("planner", []string{"report_finding"}); err != nil {
		log.Printf("[planner] report_finding Default binding failed: %v", err)
		return
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// seedPlannerListAssetsBinding adds "planner" to list_assets's binding ONCE
// (guarded by a settings flag), so existing DBs — whose list_assets row was seeded
// as auto/pentest-only — also let the planner query the asset store by DSL. Fresh
// DBs already get it via PlannerTools(); this only backfills without overriding a
// user unbind.
func (s *Server) seedPlannerListAssetsBinding() {
	const flag = "planner_list_assets_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	if err := s.m.pg.AddAgentToToolBinding("planner", []string{"list_assets"}); err != nil {
		log.Printf("[planner] list_assets default binding failed: %v", err)
		return
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// seedCompanyScopeRebind changes add_company_scope's default binding ONCE on
// existing DBs (guarded by a settings flag): the tool moves off worker and onto
// planner — defining a company's asset scope is a planning/main/auto concern, not
// something a worker does mid-exploration. Fresh DBs already get planner via
// PlannerTools() and lack worker via WorkerTools(); this only backfills old rows.
// One-shot + flag-guarded so a user who later re-binds worker isn't overridden.
func (s *Server) seedCompanyScopeRebind() {
	const flag = "company_scope_rebind_v1" // worker→planner default binding switch
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	if err := s.m.pg.AddAgentToToolBinding("planner", []string{"add_company_scope"}); err != nil {
		log.Printf("[planner] add_company_scope default binding failed: %v", err)
		return
	}
	if err := s.m.pg.RemoveAgentFromTool("worker", "add_company_scope"); err != nil {
		log.Printf("[worker] add_company_scope unbinding failed: %v", err)
		return
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// seedWorkerReadToolsUnbind strips the read-context tools off worker's default
// binding ONCE on existing DBs (guarded by a settings flag): a worker executes one
// intent and writes back — reading facts/companies and listing all workers' traces is
// a planning/main concern, not the executor's. Fresh DBs already lack these via
// WorkerTools(); this only backfills old rows without overriding a user who
// deliberately re-binds worker. Each RemoveAgentFromTool is per-tool +
// membership-guarded, so planner/mainagent bindings of the same tool are untouched.
//
// NOTE: search_all_worker_traces / get_worker_trace / node_detail are intentionally NOT
// unbound — worker owns them for cross-work look-back + node drill-down (see WorkerTools).
// They used to be in this list back when worker lacked them; seedWorkerReadbackRebind
// repairs DBs whose old run stripped them.
func (s *Server) seedWorkerReadToolsUnbind() {
	const flag = "worker_readtools_unbind_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	for _, k := range []string{
		"list_facts", "list_companies", "list_worker_traces",
	} {
		if err := s.m.pg.RemoveAgentFromTool("worker", k); err != nil {
			log.Printf("[worker] %s failed to unbind from worker: %v", k, err)
			return // If an error occurs, the flag will not be dropped and will be tried again next time.
		}
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// seedWorkerReadbackRebind re-binds the cross-work look-back / drill-down tools onto
// worker ONCE (guarded by a settings flag): an earlier seedWorkerReadToolsUnbind wrongly
// stripped search_all_worker_traces / get_worker_trace / node_detail from worker after
// they had been added to WorkerTools(), so any DB that ran that migration lost them.
// Fresh DBs already have them via WorkerTools() and this is a harmless no-op there.
// One-shot + flag-guarded so a user who later deliberately unbinds them isn't overridden.
func (s *Server) seedWorkerReadbackRebind() {
	const flag = "worker_readback_rebind_v2" // v2: append node_detail
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	if err := s.m.pg.AddAgentToToolBinding("worker", []string{
		"search_all_worker_traces", "get_worker_trace", "node_detail",
	}); err != nil {
		log.Printf("[worker] Review/detail tool rebinding failed: %v", err)
		return // If an error occurs, the flag will not be dropped and will be tried again next time.
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// seedAutoDefaultBindings adds "auto" to the task-op + platform tools' bindings
// ONCE (guarded by a settings flag), so existing DBs whose tool rows were seeded
// before Auto existed still give Auto its default toolset — without re-adding it
// after a user deliberately unbinds.
func (s *Server) seedAutoDefaultBindings() {
	const flag = "auto_default_bindings_v4" // v4: Added read_task_file read-only cross-container product viewing tool
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	keys := make([]string, 0, len(platformToolKeys)+13)
	for _, t := range s.orchestrationTools() {
		keys = append(keys, t.Name())
	}
	keys = append(keys, platformToolKeys...)
	// Asset tools: Auto operating platform often needs to view/register assets and manage company scope.
	keys = append(keys, "insert_assets", "add_company_scope", "list_assets")
	if err := s.m.pg.AddAgentToToolBinding("auto", keys); err != nil {
		log.Printf("[auto] Default binding failed: %v", err)
		return
	}
	_ = s.m.pg.SetSetting(flag, "true")
}

// seedTaskReopenBindings adds the task reopen/steering orchestration tools to
// existing DBs ONCE (guarded by a settings flag), without re-adding unrelated
// tools a user may have deliberately unbound.
func (s *Server) seedTaskReopenBindings() {
	const flag = "task_reopen_bindings_v1"
	if v, _, _ := s.m.pg.GetSetting(flag); v == "true" {
		return
	}
	if err := s.m.pg.AddAgentToToolBinding("auto", []string{"resume_task", "set_task_goals", "add_task_intent"}); err != nil {
		log.Printf("[auto] Mission restart/steering tool default binding failed: %v", err)
		return
	}
	if err := s.m.pg.AddAgentToToolBinding("mainagent", []string{"resume_task"}); err != nil {
		log.Printf("[mainagent] resume_task default binding failed: %v", err)
		return
	}
	_ = s.m.pg.SetSetting(flag, "true")
}
