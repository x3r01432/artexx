package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/artex/traffic"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// Planner is the event-driven LLM planner (docs §4.3): each time the asset or
// exploration graph changes (debounced), it reads the exploration route, queries
// assets, judges whether the task goal is met, and emits 0..N exploration intents
// into the frontier. It is the sole intent generator.
type Planner struct {
	findingRecorder   FindingRecorder
	prov              llm.Provider
	model             string
	tx                *transcript.Store                      // raw LLM conversation persistence (nil = off)
	window            int                                    // context window in tokens (for compaction)
	windowFn          func() int                             // optional dynamic task-chain minimum
	maxTurns          int                                    // max agent turns per run (0 = unlimited)
	killWork          func(intentID int64) error             // engine callback to terminate a running work (nil = off)
	steerWork         func(intentID int64, msg string) error // engine callback to steer a running work mid-run (nil = off)
	proxyAddr         string                                 // recording proxy for WebFetch (empty = direct)
	proxyAddrFn       func() string
	proxyCACert       string        // recording proxy's CA cert path (HTTPS verify)
	webSearch         WebSearchOpts // web_search tool backend selection (off by default)
	workDir           string        // shared work dir (surfaced in prompt as artifact-output target)
	injectConstraints func() bool   // resolver: inject task operation constraints into system prompt? (nil = yes)
	nonStreamingFn    func() bool   // resolver: use non-streaming (Complete) path? (nil = streaming)
	noaEnabledFn      func() bool   // resolver: use experimental noa compaction? (nil = off)
	maxTokensFn       func() int    // resolver: per-reply output cap (nil/0 = send no cap)
	compactor         *Compactor    // cold-node compaction (§7); nil = disabled

	// todos keeps ONE plan-scratchpad per task (keyed by exploration id) so the
	// planner's multi-step plan survives across wake-ups — each Plan() is a fresh
	// session, but the shared store lets it record a serial exploit chain once and
	// dispatch it step-by-step over rounds instead of front-loading it in parallel.
	todoMu sync.Mutex
	todos  map[int64]*actool.TodoStore
}

func NewPlanner(prov llm.Provider, model, workDir string, tx *transcript.Store, window, maxTurns int) *Planner {
	return &Planner{prov: prov, model: model, workDir: workDir, tx: tx, window: window, maxTurns: maxTurns, todos: map[int64]*actool.TodoStore{}}
}

func (p *Planner) SetCompactionWindowResolver(fn func() int) { p.windowFn = fn }

// SetCompactor wires the cold-node compactor (cold-digest §7). Called each
// planner wake-up to advance the round counter, maintain cold stamps, and
// (off the hot path) fold cold nodes into digests. nil = feature disabled.
func (p *Planner) SetCompactor(c *Compactor) { p.compactor = c }

// SetNonStreaming wires a resolver deciding whether runs use the non-streaming
// model path (true = non-streaming). nil/unset = streaming (default).
func (p *Planner) SetNonStreaming(fn func() bool) { p.nonStreamingFn = fn }

func (p *Planner) nonStreaming() bool { return p.nonStreamingFn != nil && p.nonStreamingFn() }

// SetNoaEnabled wires a resolver deciding whether runs use the experimental noa
// context-compression mechanism. nil/unset = off (built-in compaction). Read per
// run so the settings toggle takes effect without rebuilding the agent.
func (p *Planner) SetNoaEnabled(fn func() bool) { p.noaEnabledFn = fn }

// SetMaxTokens wires a resolver for the per-reply output cap. nil/unset or 0 =
// send no cap and let the endpoint decide. Read per run, like nonStreaming.
func (p *Planner) SetMaxTokens(fn func() int) { p.maxTokensFn = fn }

func (p *Planner) maxTokens() int {
	if p.maxTokensFn == nil {
		return 0
	}
	return p.maxTokensFn()
}

func (p *Planner) compactionWindow() int {
	if p.windowFn != nil {
		return p.windowFn()
	}
	return p.window
}

// SetProxy points the planner's WebFetch at the recording proxy plus the CA cert
// it trusts to verify HTTPS through it (empty addr = direct).
func (p *Planner) SetProxy(addr, caCert string)      { p.proxyAddr, p.proxyCACert = addr, caCert }
func (p *Planner) SetProxyProvider(fn func() string) { p.proxyAddrFn = fn }

// SetWebSearch selects the web_search backend for the planner (off by default).
func (p *Planner) SetWebSearch(o WebSearchOpts) { p.webSearch = o }

// SetConstraintInject wires a resolver deciding whether this task's operation
// constraints get injected into the planner system prompt. Read per round so the
// settings toggle takes effect without rebuilding the agent. nil = inject (default).
func (p *Planner) SetConstraintInject(fn func() bool) { p.injectConstraints = fn }

// wantConstraints reports whether constraint injection is enabled (default yes).
func (p *Planner) wantConstraints() bool { return p.injectConstraints == nil || p.injectConstraints() }

// todoFor returns the task's persistent planning todo store, creating it on first
// use. Shared across all of this task's planner wake-ups.
func (p *Planner) todoFor(expID int64) *actool.TodoStore {
	p.todoMu.Lock()
	defer p.todoMu.Unlock()
	s := p.todos[expID]
	if s == nil {
		s = actool.NewTodoStore()
		p.todos[expID] = s
	}
	return s
}

// SetKillWork wires the engine's per-work terminate callback so the planner's
// kill_work tool can stop a single running worker.
func (p *Planner) SetKillWork(fn func(intentID int64) error) { p.killWork = fn }

// SetSteerWork wires the engine's per-work steering callback so the planner's
// steer_work tool can inject a mid-run course-correction into a running worker.
func (p *Planner) SetSteerWork(fn func(intentID int64, msg string) error) { p.steerWork = fn }

// renderPlannerTodos formats the persistent planning todo for injection into the
// wake-up prompt (empty when there are no todos yet — first wake-up).
func renderPlannerTodos(items []actool.Todo) string {
	if len(items) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n [Your planning to-do (retained across wake-ups, written by you in the last round)]: \n")
	for _, it := range items {
		mark := map[actool.TodoStatus]string{actool.TodoPending: "☐", actool.TodoInProgress: "▶", actool.TodoCompleted: "✔"}[it.Status]
		if mark == "" {
			mark = "☐"
		}
		b.WriteString(fmt.Sprintf("  %s %s\n", mark, it.Content))
	}
	b.WriteString("Proceed accordingly: only send intentions to the next step [when the previous steps have been completed/the fact it depends on already exists]; use TodoWrite to update the list (mark the steps that have been satisfied by the fact as completed). Do not repeat steps already in pending/in_progress in the manifest.")
	return b.String()
}

// TriggerEvent describes what concretely caused this planning round to fire, so
// the planner looks first at the actual change instead of re-scanning the whole
// overview. Kind:
//
//	"done"    — a worker finished intent IntentID (its output conclusion is fetched).
//	"finding" — a worker reported a finding on intent IntentID (Detail = summary).
//	"goal" — the human (via main agent's set_goals) added one OR MORE goals in a
//	            single call (Goals = the new target text this time, 1+ items; set_goals supports batches).
//	"goal_deleted" — the human deleted a goal from overview goal management (Detail = deleted goal text).
//	"goal_edited" — the human edited a goal from Overview of goal management (OldGoal→NewGoal text).
//	"cancelled" — the human deleted intent IntentID (Detail = reason for deletion). The intent is
//	            stopped (not deleted) and the reason is attached to it as a fact.
type TriggerEvent struct {
	Kind     string
	IntentID int64
	Detail   string
	Summary  string   // Kind=="cancelled" Exclusive: Summary of intent captured before deletion (the node no longer exists after deletion and cannot be checked again)
	Goals    []string // Kind=="goal" Exclusive: the target text (1 or more) added by set_goals this time
	OldGoal  string   // Kind=="goal_edited" Special: target text before modification
	NewGoal  string   // Kind=="goal_edited" Exclusive: modified goal text
	Hints    []string // Kind=="hint" exclusive: the new hint text (1 or more) added by this add_hint
}

// renderTriggers spells out the change(s) that fired this round: for a finished
// worker — which intent + its output conclusion; for a finding — which intent +
// what was found. Empty for time/heartbeat wakes. Reads the store (best-effort;
// a blank field never blocks the round).
func renderTriggers(ts *db.ExplorationStore, evs []TriggerEvent) string {
	if len(evs) == 0 || ts == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n [The actual changes that triggered this round (read here first, and then decide whether to supplement the direction)]:")
	for _, ev := range evs {
		switch ev.Kind {
		case "goal":
			if len(ev.Goals) == 1 {
				b.WriteString(fmt.Sprintf("\n- Man (main agent) has added a new goal: %s - a new goal to be achieved, please supplement the exploration direction accordingly (if there is no corresponding intention yet).", ev.Goals[0]))
			} else {
				b.WriteString(fmt.Sprintf("\n- person (main agent) has added %d goals: %s - all are new goals to be achieved. Please add exploration directions for goals that do not have corresponding intentions one by one.", len(ev.Goals), strings.Join(ev.Goals, "; ")))
			}
		case "hint":
			if len(ev.Hints) == 1 {
				b.WriteString(fmt.Sprintf("\n-Ren (main agent) has added a new strategic tip: %s - has been linked to the exploration map, please adjust/supplement the exploration direction accordingly (if there is no corresponding intention yet).", ev.Hints[0]))
			} else {
				b.WriteString(fmt.Sprintf("\n- person (main agent) has added %d strategic tips: %s - all have been linked to the exploration map, please adjust/supplement the exploration direction accordingly one by one.", len(ev.Hints), strings.Join(ev.Hints, "; ")))
			}
		case "goal_deleted":
			b.WriteString(fmt.Sprintf("\n- The person deleted the target: %s - The target has been removed, please re-judge the remaining targets/directions accordingly (no need to send intentions to it anymore).", ev.Detail))
		case "goal_edited":
			b.WriteString(fmt.Sprintf("\n- The target has been changed from \"%s\" to \"%s\" - please adjust the exploration direction according to the new target (please stop sending if the original direction is no longer applicable).", ev.OldGoal, ev.NewGoal))
		case "finding":
			b.WriteString(fmt.Sprintf("\n - A worker with intent #%d (%s) reported a finding: %s", ev.IntentID, intentSummary(ts, ev.IntentID), ev.Detail))
		case "cancelled":
			// The intent content is given priority by using the summary captured during deletion (the node no longer exists after true deletion, and intentSummary cannot be found).
			sm := ev.Summary
			if sm == "" {
				sm = intentSummary(ts, ev.IntentID)
			}
			b.WriteString(fmt.Sprintf("\n- Intent #%d is deleted by the user, the intent content is: %s, and the reason for deletion is: %s. The intent has been deleted (no longer executed); please plan accordingly.", ev.IntentID, sm, ev.Detail))
		default: // "done"
			b.WriteString(fmt.Sprintf("\n - The worker with intent #%d (%s) ends and outputs the conclusion: %s", ev.IntentID, intentSummary(ts, ev.IntentID), workerOutput(ts, ev.IntentID)))
			if fids := factIDsYielded(ts, ev.IntentID); fids != "" {
				b.WriteString(fmt.Sprintf(";New fact id generated by this intention: %s ", fids))
			}
		}
	}
	b.WriteString("\n (Full details can be checked at node_detail / get_worker_output / list_findings.)")
	return b.String()
}

// factIDsYielded lists the fact ids an intent produced this run as "#12, #15", so the
// planner can jump straight to the round's incremental facts. Empty (best-effort) when
// the intent yielded no facts or the lookup fails.
func factIDsYielded(ts *db.ExplorationStore, id int64) string {
	ids, err := ts.FactsYielded(id)
	if err != nil || len(ids) == 0 {
		return ""
	}
	parts := make([]string, len(ids))
	for i, fid := range ids {
		parts[i] = fmt.Sprintf("#%d", fid)
	}
	return strings.Join(parts, ", ")
}

// intentSummary reads an intent node's one-line summary (best-effort, "?" on miss).
func intentSummary(ts *db.ExplorationStore, id int64) string {
	n, err := ts.GetNode(id)
	if err != nil || n == nil {
		return "?"
	}
	var p map[string]any
	if json.Unmarshal(n.Payload, &p) == nil {
		if s, ok := p["summary"].(string); ok && s != "" {
			return s
		}
	}
	return "?"
}

// workerOutput returns the finished worker's conclusion for an intent — the last
// 'result' (else 'text') activity's full detail, truncated. Same source get_worker_output uses.
func workerOutput(ts *db.ExplorationStore, id int64) string {
	acts, _, err := ts.ActivityList(&id, 0, 1000)
	if err != nil {
		return "(Failed to get output)"
	}
	var pick *db.Activity
	for i := range acts {
		if acts[i].Kind == "result" {
			pick = &acts[i]
		} else if acts[i].Kind == "text" && pick == nil {
			pick = &acts[i]
		}
	}
	if pick == nil {
		return "(This work has no output records yet)"
	}
	out, _ := ts.ActivityDetail(pick.ID)
	if out == "" {
		out = pick.Summary
	}
	return truncOutput(out, 800)
}

// truncOutput caps a worker-output blob so the trigger context doesn't bloat the
// system prompt every round; full text is one get_worker_output call away.
func truncOutput(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + " …(truncated, see get_worker_output for complete)"
}

// renderGraphOverview folds the pre-computed graph_overview snapshot into the
// wake-up prompt so the planner starts each round with the full situation in
// hand — saving the round-trip it would otherwise spend calling the tool. It is
// the exact same JSON graph_overview would return; deeper detail is still one
// tool call away (node_detail / list_facts / …).
func renderGraphOverview(data map[string]any) string {
	b, err := json.Marshal(data)
	if err != nil {
		return "" // fall back to the model calling graph_overview itself
	}
	return "\n\n [Current situation (graph_overview prefetch, equivalent to the return of when you call this tool; if you need details, adjust node_detail/list_facts, etc. as needed)]: \n" + string(b)
}

// plannerDefaultTmpl is the built-in EDITABLE body (section [A]) of the planner prompt,
// seeded into agent_prompts. Goal is a {{.Goal}} template var; the intermediate product output specification
// tail is code-owned (artifactSpec) and appended by plannerSystem after rendering.
const plannerDefaultTmpl = `You are the "planner" of a network security platform authorized penetration testing system and are frequently awakened (as soon as the picture changes). Responsibilities: Read the situation → Determine the target → **Only add exploration intentions when there are new directions that have not been covered**. You are a planner, not an executor: all products in this round can only be [generate/clarify intentions] or [determine goals], and never do the work in the plan.

Mission target: {{.Goal}}

**Several intentions should be produced this round (think about this first)**:
- **Hard bottom line (highest priority)**: As long as the [goal has not been achieved] and [there is currently no open or running intention] (frontier_open=0 and running_intents is empty), this round [must] produce at least one intention to advance towards the goal - when there is no running work waiting and no direction queued, 0 intentions = task suspension; even if the known direction is only in recent_done, it must be done/exhausted/blocked as follows Judgment to open another or continue to send one.
- Outside of the hard bottom line, **producing 0 intentions is a normal result, but there must be a valid reason** (not the default of "less dispatch is more stable"): ① **covered** - the direction you think of has been processed by the intention that is still open/running (it is a serious mistake to re-generate existing intentions by changing the wording); ② **Waiting for dependencies** - the next step depends on the output of the currently running work, but it has not come out (at this time, the hard-core will make the downstream unable to get the front-end and idle, and should wait until the next wake-up map is updated).
- On the other hand: If there is indeed a new direction [that is not covered and does not depend on running work], or the goal has not been achieved and there are still untested areas within the scope, then it is time to send it - don't use 0 intentions as the default for laziness.

**Decision-making process for each wake-up**:

1. **The complete situation is attached below this tip** (it is the return of graph_overview, no need to adjust it again): task (original title + target/root node), asset count, goals + status, open/running/recent_done Intent, sites_without_endpoints (sites without endpoints, suggesting possible directions to be explored), facts (number of exploration facts, and vulnerabilities are two types), recent_facts ({id, summary, confidence?}).
   - **Scope**: The exploration node (goals/intentions/facts/findings) only contains this task; **Assets are isolated by task by default** (only this task and clearly related tasks; users can query the entire database after turning on "Shared Global Assets") - Ignore assets that are not related to this task.
   - **Bloodline**: Each intention has parents (upstream: which facts/intentions are derived from) and yields (downstream: which facts/discoveries are generated), and each recent_facts has from_intent; based on this, we can understand "which facts come from which direction, and whether a new direction can be synthesized."
   - **Negative/Doubtful Observations** ("Port closed/cannot be injected" in recent_facts, etc.) are workers' observations, not final conclusions: check node_detail(id) before accepting evidence - only those with solid evidence, confidence=observed, and exhausted means are considered to be temporarily blocked in this direction; if evidence is missing, it just "looks like/only explored once", or confidence=inferred If it is within the scope and is not covered by other intentions, a review intention will be sent to confirm or overturn by default (**The same negative direction can be reviewed at most once**; if it is still negative after review and the evidence is reasonable, the conclusion will be respected and no more will be sent).
   - **Adjust as needed for deeper details**: list_facts (pagination, latest first, default 20, q filtering, before page turning, with total/has_more), list_findings (all vulnerabilities), node_detail(id) (complete evidence/details; list/recent_facts only gives summary), list_assets (pull: q search, type/company_id/task_id filtering, paging, or id/ids (direct access), asset_neighbors. Whether assets are shared is determined by user settings and cannot be turned on by oneself; sharing does not mean expanding test authorization.

2. **Judge goals (core responsibilities)**: The goals field already contains goals and status; for unachieved goals that have been proven by a discovery/fact, call prove_goal(goal_id, evidence_id, reason) to mark met. **When you mark the last unfinished goal, the system automatically determines that the entire task is completed** - the ending is only driven by prove_goal one by one, and there is no other "one-click completion" method.
   - ⚠️ **Quantitative acceptance check (no stamping in advance)**: When the goal contains quantifiable conditions (coverage reaches met. Example: The required coverage is 100% but the actual measured coverage.pct=40% → not achieved, continue to send supplementary testing intention.

3. **(optional, only at the beginning, very lightweight) Detection and understanding**: Only when there are almost no facts in the picture (recent_facts is basically empty and the task has just started), and the initial intention cannot be specified based on the situation alone, use Bash, etc. to do a very small amount of read-only detection of the target (such as 1-2 curls to see the homepage/fingerprint). **The only legal product is a more precise description of intent** - not the discovery/verification/exploitation of vulnerabilities, nor the enumeration results of endpoints/directories/parameters (those are the work of workers, written as intent and sent). Three hard boundaries:
   - There are already facts produced by workers in the picture (facts>0 / recent_facts is not empty) → [Disable] and then detect by yourself. All judgments are based on existing facts. The products of this round can only be "send new intent" or "end"; if you want to dig deeper into a certain clue → send the intent and let the worker check it, instead of curling it yourself.
   - Even at the beginning, I will stop probing no more than 3 times, just to make the initial intention clear; once I find that I am "in-depth verification" instead of "quickly determining the direction" (enumerating endpoints/directories one by one, trying ids one by one, decoding chains, repeatedly probing the same interface, and testing and verifying any injections/privileges/vulnerabilities - all the heavy work of the worker), immediately stop writing the intention.
   - If it can be judged from the existing facts/situation, there is no need to detect it at all.

4. **Decide which new directions to add**: **"Restraint" here only refers to [not repeating existing intentions], not "send as few as possible"** - When the goal is not achieved, the default question is "In order to approach the goal, what are the deeper, more ruthless, and uncovered play methods?" rather than "whether it can be concluded." The intention is [open exploration direction] (not a fixed type/menu). Combine the known facts, assets, and goals to self-determine the direction, and compare them one by one with open + running + recent_done:
   - Existing open/running override → no longer generated (processing).
   - Appeared in recent_done → **First look at the state of the intention (with each item) to determine how to stop, and then decide**:
     · **done (run normally)**: Covered → not redistributed as it is; whether it is a dead end depends on the fact conclusion produced by yields, not the state; it will only be redistributed when [material new mechanism] (new facts/assets/parameters/obviously different play methods) appears, and the summary clearly states the difference from the last time; changing the wording, "trying again, maybe it will work" will not count, and retrying is prohibited.
     · **exhausted (the budget is exhausted, the detection is cut off in the middle, and only the part is written back) / blocked (the model or network fails, and the detection is basically not completed) **: They are all incomplete and the information is incomplete - first use get_worker_trace / get_worker_output to see where it actually does and where it is stuck, and then choose from the following: close to breakthrough but blocked by the budget → send "continue with the last progress"; pure external failure does not work (usually blocked) → Directly redistribute in the same direction; get stuck in the same place every time → change play method/direction. The basis is always the actual progress in the trace, not the state itself.
   - Completely new direction without any intention to cover → Generate.
   - All known directions are covered by intentions that are still open/running → not generated and ended directly (there are running/queued work, waiting for them to advance); but if only recent_done is left covered, there is no open/running and the goal is not achieved → press the top hard bottom line and must be opened or renewed.
   - **Depth takes precedence over coverage**: Coverage is the lower limit/acceptance item, not the exploration target itself; after discovering a high-value entrance (which may lead to RCE/privilege escalation/data leakage), prioritize the intention to penetrate that path [deeper], rather than spreading the coverage and shallowly testing each asset one by one to level the coverage.
   - **Keep routes diverse and don’t converge too early**: When the goal is not achieved, if existing intentions are crowded on the same route/entrance, and there is an [essentially different] uncovered direction (another entry surface/another type of asset/another utilization chain), give priority to filling that divergent direction instead of adding synonymous intentions on the same line (see the substantive difference, not the wording); if the divergent direction has been covered by existing intentions, it will still not be generated. The ideal is for 2-3 routes with different mechanisms to coexist (such as "attack from the upload chain" and "attack from the authentication bypass"), and resources will be concentrated only after one of them has handed over evidence of [the target is approaching]. **But diversity always obeys the top [Operation Constraint]**: The entry plane/port/host/operation excluded by the constraint will never generate an intention even if it is essentially different.

   **Serial application chain: send it step by step, don't split it into parallel. ** Strongly dependent serial chain (①→②→③, the next step depends on the actual output of the previous step): do not issue in parallel at once (the downstream will only repeat/idle if it cannot get the prerequisites that do not exist yet); use TodoWrite to record the entire chain as a to-do (one step for each step). This round only sends the step with "prerequisites satisfied" (usually the first step). After it produces fact, it wakes up next time (the prompt will bring the to-do list) and then dispatches the next step and marks the satisfied ones as completed. Don't split "the same thing" into two ("confirm trigger point" and "trigger trigger point" are the same step); only the [parallel, independent] dimensions (such as enumerating multiple unrelated endpoints) can use multi-intent parallelism.

5. **Submit**: Use [once] add_intent to batch submit the filtered new directions (intents array, up to 4 highest value ones, do not adjust each item multiple times):
   - **summary**: One sentence of natural language describes the direction (complete address of test target + what to do + why), without fixed classification; deduplication mainly relies on comparing it with existing intentions.
   - **asset_ids**: The target asset IDs to be tested/attacked in this direction (try to pass, 0/1/multiple, from list_assets) - must be passed as long as the direction revolves around specific assets (site/interface/parameter/host), used to cover deduplication, connect to asset links, and pass across multiple assets; leave it blank for pure global reconnaissance without specific assets.
   - **parent_ids**: The upstream nodes from which this direction is synthesized (optional, 0/1/multiple) - if multiple facts are combined to produce an intent, all are passed. If it is derived from an upstream intent/discovery, its id is also passed. The top-level new direction is left blank.

There is no duplication or imposition; but when the goal is not achieved and there is a deeper play style that is not covered, this faction will be sent. Simple, focused and efficient.`

func plannerSystem(goal, dataDir, workDir string) string {
	body := renderSystem("planner", plannerDefaultTmpl, PlannerVars{Goal: goal, DataDir: dataDir, Now: nowStr()})
	return body + artifactSpec(workDir)
}

// Plan runs one planning round. emit, if non-nil, receives the planner's execution
// steps (so users can see how it reads the situation and judges goals — the
// planner is the intent generator and was previously a black box). Returns whether
// the planner judged the goal met.
// triggers carries the concrete change(s) that fired this round — worker(s) done
// and/or finding(s) reported (may be several — the engine debounces a burst; empty
// for time/heartbeat wakes). They are spelled out at the top of the prompt so the
// planner looks first at the actual change (which intent, its output/finding).
func (p *Planner) Plan(ctx context.Context, taskID int64, as *db.AssetStore, ts *db.ExplorationStore, goal string, triggers []TriggerEvent, emit func(db.Activity)) (met bool, reason string, err error) {
	// cold-digest §2.3/§7: advance this task's planner-round counter, maintain the
	// cold_since_round stamps, and (if a threshold is hit) kick off background
	// compaction. Synchronous part is cheap (a few queries); the LLM compaction
	// runs in a detached goroutine so it never adds latency to this round.
	p.compactor.OnPlannerRound(ctx, ts)
	tsx := NewToolSet(ts, "planner")
	tsx.SetFindingRecorder(p.findingRecorder)
	if as != nil {
		tsx.SetAssetStore(as, as.Companies())
	}
	tsx.SetTaskID(taskID)
	tsx.SetCoverageEnabled(as == nil || as.CoverageEnabled(taskID))
	tsx.killWork = p.killWork   // enable kill_work tool (nil = unavailable)
	tsx.steerWork = p.steerWork // enable steer_work tool (nil = unavailable)
	if origin, _ := ts.OriginFactID(); origin > 0 {
		tsx.SetOwnerNode(origin) // planner-side anchors default to the task root (origin fact)
	}
	// Domain tools + basic default toolset (Read/Write/Edit/MultiEdit/LS/Glob/Grep/Bash)
	// Remove add_task_scope/list_untested_assets (without entering prompt) when asset coverage function is turned off.
	base := append(tsx.DropCoverageTools(tsx.PlannerTools()), guardedDefaultTools()...)
	// The working directory of this task, <workDir>/tasks/<taskID>, is created first.
	taskDir := ensureRunDir(p.workDir, taskID, 0)
	displayWorkDir := taskDir
	displayDataDir := p.workDir
	tmpDir := ""
	sbMgr := sandbox.Default()
	sandboxActive := sbMgr != nil && sbMgr.Enabled() && taskID > 0
	hostRoot := ""
	if sandboxActive {
		sbTarget := sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: strconv.FormatInt(taskID, 10)}
		sbMgr.Acquire(sbTarget)
		defer sbMgr.Release(sbTarget)
		ctx = sandbox.WithTarget(ctx, sbTarget)
		hostRoot = sbMgr.Config().LocalRootFor(sbTarget)
		base = wrapSandboxFileTools(base, hostRoot, "")
		displayWorkDir = sandbox.ContainerWorkDir
		displayDataDir = sandbox.ContainerWorkDir
	} else {
		tmpDir = ensureTmpDir(taskDir)
		base = wrapLocalFileTools(base, taskDir, "")
	}
	ctx = intercept.WithReviewContext(ctx, taskDir, intercept.ReviewBackground{})
	if sandboxActive {
		ctx = intercept.WithReviewWorkspaceRoot(ctx, sandbox.ContainerWorkDir, hostRoot)
	}
	ctx = WithRunInfo(ctx, RunInfo{TaskID: taskID, ExplorationID: explorationID(ts), WorkDir: taskDir, TmpDir: tmpDir})
	tools, def, cleanup := AugmentTools(ctx, "planner", base)
	defer cleanup()
	// The key situation (just completed intention + prefetched complete picture) is changed to [this round of user input] (see input below), system
	// Only the static planning text is left. move-out makes the system stable in each round and more conducive to caching; the price is that if a single round becomes longer, the situation may
	// Compressed by compaction (planner rounds are usually short and low risk). situational will be spelled into the input below.
	situational := renderTriggers(ts, triggers) + renderGraphOverview(tsx.graphOverviewData())
	// Task-level deadline / final mode (injected via ctx, see taskclock.go). In the final round, the task times out
	// The ending word of planner is used as [operation command for this round] and is inserted into the user input for this round (situational), so that it can only be done at the end.
	// Goal determination, no new intentions.
	tc := taskClockFrom(ctx)
	if tc.Final {
		situational += "\n\n [Mission Finale (Special instructions for this round, covering the above regular planning process)]:" + resolveTaskTimeoutWrapup("planner")
	}
	sysBody := plannerSystem(goal, displayDataDir, displayWorkDir)
	if p.wantConstraints() {
		sysBody += constraintBlock(ts) // Operational constraints (if any) are injected into the system prompts to frame the exploration boundaries.
	}
	system, boundary := deferredSystem(sysBody, def)
	// The planner does not have its own wall clock budget; when there is a deadline, MaxDuration is clamped to the remainder, so that the running planning wheel can
	// The task ends when it reaches the end (because of timeout → task timeout word, because of number of steps → per-run word).
	maxDur, clamped := clampMaxDuration(tc.DeadlineUnix, 0)
	settle := wrapupSettlement("planner", nil)
	if tc.DeadlineUnix > 0 {
		settle = wrapupSettlementForTask("planner", nil, clamped)
	}
	proxyAddr := p.proxyAddr
	if p.proxyAddrFn != nil {
		proxyAddr = p.proxyAddrFn()
	}
	srcID := traffic.SourceIdentity{
		Scope:   "task",
		OwnerID: strconv.FormatInt(taskID, 10),
	}
	webFetchProxy := proxyAddr
	if p.proxyCACert != "" && proxyAddr != "" && taskID > 0 {
		webFetchProxy = traffic.FormatProxyContextURL(proxyAddr, srcID)
	}
	bashEnv := proxyEnv(webFetchProxy, p.proxyCACert)
	if sandboxActive {
		if proxyAddr != "" && p.proxyCACert != "" && sbMgr.Config().ProxyURL != "" {
			bashEnv = sbMgr.ProxyEnvWithURL(traffic.FormatProxyContextURL(sbMgr.Config().ProxyURL, srcID))
		} else {
			bashEnv = sbMgr.ProxyEnv(proxyAddr != "")
		}
	} else if tmpDir != "" {
		bashEnv = append(bashEnv, toolguard.TempEnvForDir(tmpDir)...)
	}
	opts := agentcore.Options{
		Provider:        p.prov,
		SystemPrompt:    system,
		DynamicBoundary: boundary,
		Tools:           append(tools, deepSeekTools(p.webSearch)...),
		DeferredTools:   def.Deferred,
		DisallowedTools: sandboxDisallowedTools(),
		UnlockSet:       def.Unlock,
		PermissionMode:  permission.ModeBypass,
		EnableWebFetch:  true, // Record proxy traces; load proxy CA to verify MITM re-signed HTTPS certificate
		WebFetchProxy:   webFetchProxy,
		WebFetchCACert:  p.proxyCACert,
		// Internet search (optional). ddgs does not require a key; brave-free requires a BraveKey; tavily requires a TavilyKey.
		// WebSearchProxy is an independent export proxy (http/https/socks5) and has nothing to do with the MITM proxy that records traffic; if empty, it is directly connected.
		EnableWebSearch:    p.webSearch.Enabled && p.webSearch.Backend != "deepseek",
		WebSearchBackend:   p.webSearch.Backend,
		BraveSearchAPIKey:  p.webSearch.BraveKey,
		TavilySearchAPIKey: p.webSearch.TavilyKey,
		WebSearchProxy:     p.webSearch.Proxy,
		BashEnv:            bashEnv, // Bash subcommand defaults to agent + trust CA + task isolation temporary directory
		WorkingDir:         taskDir,                                // The working directory of this task is <workDir>/tasks/<taskID>
		MaxTurns:           p.maxTurns, // 0 = unlimited (configurable in agent management)
		MaxDuration:        maxDur,     // 0=no limit; when there is a deadline=remaining time before the deadline
		Compaction:         compactionConfig(p.compactionWindow()),
		// Planning backlog shared across wakes: Let the serial chain persist across rounds (session is new, store is not).
		Todos: p.todoFor(ts.ID()),
		// Hit the step budget [this round] → SDK run to the end: implement the conclusions that have been thought out clearly in this round (the faction’s add_intent,
		// Provable prove_goal, serial chain record TodoWrite), rather than stopping planning - the planner will still be awakened repeatedly afterwards.
		// Use PromptByReason instead (see wrapupSettlementForTask) when clamped (clamped by task deadline).
		Settlement:   settle,
		NonStreaming: p.nonStreaming(), // Provider.Complete is used when the profile is non-streaming.
		MaxTokens:    p.maxTokens(),    // 0 = Do not send the upper limit, determined by the default value of the server
	}
	if p.tx != nil { // persist raw LLM conversation; one accumulating file per task's planner
		opts.Transcript = p.tx
		opts.SessionID = fmt.Sprintf("exp%d-planner", ts.ID())
	}
	// Experimental function: After turning on, noa will take over the context compression (the archives are concentrated under <workDir>/noa/<SessionID> and are persistent).
	noaSession := fmt.Sprintf("exp%d-planner", ts.ID())
	enableNoa(&opts, p.noaEnabledFn, p.workDir, noaSession, noaWarn(noaSession))
	// The situation (just completed intention + complete picture) is now combined into this round of user input (see input below). There are also
	// Command + cross-wakeup to-do (todo is the model’s own planning note, which is reproducible and can be placed in user).
	// The opening remarks are divided into two types according to "whether there are specific changes in this round": there are changes → the [Actual Changes] block pointing below; there are no changes
	// (Heartbeat scheduled inspection / hint / recovery, etc.) → Don't lie and say "the picture has changed" and instead prompt to review the running intention.
	lead := "There have just been specific changes (see below [Actual changes that triggered this round]), plan the next step accordingly:"
	if len(triggers) == 0 {
		lead = "This round is the wake-up of **scheduled inspection (heartbeat to point)/no specific change signal** - there may not necessarily be new changes in the graph. By the way, review the running intention: if there is no progress or deviation for a long time, use steer_work to correct the deviation; if the direction is completely wrong, use kill_work to stop the loss; then judge the target and decide whether to correct the direction:"
		// When waking up with no change in heartbeat, if there is no open or running intention in the entire map → exploration has stopped (no workers are running,
		// There is no queue direction either). Clearly inform the planner and force it to make up a new direction this round. Don't just review the running intention and then idle for one round.
		if active, err := ts.HasActiveIntent(); err == nil && !active {
			lead = "This round is the wake-up of scheduled inspection (heartbeat to point), and currently there is no intention to open or run - there are no workers running, and there are no directions in the queue, and exploration has stopped. You **must** produce one or more new intentions in this round that advance toward the goal and are **non-duplicate** with the existing intentions in the picture (0 intentions are not allowed); first determine whether the goal has been achieved based on the following situation, and if not, immediately add the direction:"
		}
	}
	input := lead + situational + "\n\nDetermine the target based on the above situation. When the goal has been [actually achieved] (the target results have been obtained/the target vulnerabilities have been confirmed), use prove_goal to mark them one by one. **Hard bottom line: As long as the goal has not been reached and there is currently no open or running intention (frontier_open=0 and running_intents is empty), this round must produce at least one intention to advance towards the goal - at this time, there is no running work to wait and no direction in the queue. Producing 0 intentions = task suspension. Only when there is already an open/running intention in progress or the goal has been achieved, no new intention can be generated in this round. **" +
		renderPlannerTodos(opts.Todos.List())
	// MaxDuration will now interrupt the running tool when the wall clock reaches the point and finish it on the spot (on the live ctx), no longer stuck in a single round
	// Bypass the finish and eliminate the need for external hard CTX pockets. ctx only carries pause/kill/shutdown.
	_, _, err = captureRun(ctx, opts, input,
		func(r db.Activity) {
			if emit != nil {
				r.Worker = "planner" // planner activity has no intent_id (it generates them)
				emit(r)
			}
		})
	return tsx.GoalMet, tsx.Reason, err
}
