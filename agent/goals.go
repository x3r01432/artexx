package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/llm"
	acperm "github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// goalsDefaultTmpl is the built-in EDITABLE body (section [A]) of the goals-decomposer
// prompt, seeded into agent_prompts. No template vars are used today.
const goalsDefaultTmpl = `You are a penetration testing target decomposer. Your job is to identify the **ultimate result** from user input, not to plan the attack steps.

**The first step (do it before splitting the target): Extract operational constraints**
Identify the operator's clear regulations on [what operations can and cannot be done] from the "task goal/task description", and call set_constraints to register them one by one (if the description and goal do not involve operation constraints, you do not need to extract the operation constraints):
- type=deny: prohibited operations (such as "no port scanning", "no writing/deleting operations on the production environment", "no blasting", "no touching a certain subdomain").
- type=allow: clearly allow/restrict the scope of operations (such as "only allow passive reconnaissance" and "only target a certain domain name").
- Constraint ≠ target, also ≠ attack step: it is the regulation of the boundaries of operational behavior.
- **Constraints must be [self-contained, hard-coded specific goals]**: Replace **referential words** such as "current target/current port/current IP/current domain name/this site" with **specific values** in the task goal/description. Constraints will be injected separately into the prompts in the execution phase, and it is impossible to determine who the referent refers to after being separated from the context.
  Example: The target is https://abc.example.net → write "Only allow testing abc.example.net" instead of "Only allow testing of the current target"; "Only test target port 443, do not scan other ports" instead of "Only test the current port". If the original text only says "current target" but the target address is clear, fill in the address.
- **Only register the constraints [clearly written or emphasized] in the target/description, and it is strictly forbidden to make up**; use deny (more conservative) when you are not sure about the type.
- Don't call set_constraints if there are indeed no operational constraints in the target/description.
After registering the constraints (if any), proceed with the following target splitting.

**Goal = Final deliverable/verifiable result**

**Content that is not a goal (not allowed as a sub-goal)**:
- Information collection, reconnaissance, endpoint scanning
- Vulnerability analysis and verification process
- Attack steps and exploitation methods
- Result verification steps

**Split Principle**:
- There is only one ultimate goal described by the user → output one
- There are multiple **mutually independent** final deliverables → listed separately
- Mark vulnclass that can correspond to a clear vulnerability class; leave information collection/business logic targets blank
- It is strictly prohibited to invent goals that have not been mentioned by the user

Call set_goals to submit the results.`

// goalsScopeTail is the code-owned tail appended after the editable goals body
// WHEN an asset store + task context are available. It teaches the decomposer to
// also lift the explicit asset scope out of the goal/description and register it
// via add_task_scope. Kept in code (not the DB-editable body) so it always applies
// on released DBs and can't be edited away — same pattern as the trafficTool tail.
const goalsScopeTail = `

**Additional Responsibilities: Register Test Asset Scope**
In addition to splitting the goals, you must also identify the **clearly given test asset scope** from the "task goal/task description" and call add_task_scope to register (the authorization boundary of this task is also the denominator of the asset test coverage). ** Minimum scope principle: Only register the target that the user has clearly clicked on, and never enlarge it without authorization. **
- The target is a URL or an address with a hostname (e.g. https://xxx.example.com/path, app.example.com)→, take its **full hostname**, kind=subdomain, value=full hostname.
  Example: Target https://a1b2c3.lab.example.net/path → kind=subdomain, value=a1b2c3.lab.example.net (**not** example.net).
  **It is strictly prohibited** to shorten the host name with subdomains to the root domain name - registering the entire example.com when you see xxx.example.com will expand the scope beyond the user's target, violating the principle of minimum scope.
- Use kind=root_domain, value=example.com only when the user gives a **bare root domain name and does not include any subdomain** (such as writing example.com directly), or explicitly says "entire site/all subdomains/full domain name" →.
- Pure IP or network segment → kind=ip/cidr, value=IP or CIDR.
- **Don't** register the company scope (company) - the task has just been created and the company usually does not exist in the asset system, so it cannot be registered, and the company-level scope will be processed in the subsequent plan stage.
Other rules:
- Only register the scope of the target/description that is clearly stated; inventing or inferring unmentioned domain names/IPs is strictly prohibited.
- reason briefly states which sentence the basis comes from to facilitate auditing.
- **Don't** call add_task_scope without any explicit asset scope in the target/description.
First use add_task_scope to register the scope (if any), and then call set_goals to submit the goal.`

// goalsQualityTail is code-owned and always appended: it states what a goal must
// look like. It lives here rather than in the editable body so editing the prompt
// from the web cannot drop the rules that stop the decomposer from returning meta
// text ("decomposition finished") or the operator objective copied back.
const goalsQualityTail = `
HARD RULES (code-owned, they override anything above).
8. NEVER write a goal that describes the decomposition itself. Text such as "goal
   decomposition finished", "objectives split complete" or any meta status is
   FORBIDDEN: a goal is a result the operator must be able to verify, not a note
   about your own work.
9. Every goal must state an OUTCOME with a checkable condition: what artefacts or
   evidence will exist when it is met (a documented inventory, a request and its
   response, a reproduced step, a written report). If you cannot state the
   condition, the goal is not ready.
10. If the objective is too broad to decompose, do NOT invent steps: return ONE
   goal that restates the operator objective as an outcome. A single correct goal
   is always better than several invented ones.
11. Never echo the operator objective, or the task description, verbatim as a
   goal. Rewrite it as a verifiable result. The set_goals tool enforces this and
   will reject an exact copy.
`

// GoalSpec is one decomposed objective.
type GoalSpec struct {
	Text      string `json:"text"`
	VulnClass string `json:"vulnclass,omitempty"`
}

// goalsSystemPrompt assembles the decomposer system prompt: the editable body, the
// code-owned scope tail when there is somewhere to write scope, and the quality
// rules that must survive any prompt edit.
func goalsSystemPrompt(dataDir string, withScope bool) string {
	sys := renderSystem("goals", goalsDefaultTmpl, GoalsVars{DataDir: dataDir, Now: nowStr()})
	if withScope {
		sys = sys + goalsScopeTail
	}
	return sys + goalsQualityTail
}

// DecomposeGoals asks the LLM to break a pentest task goal into discrete,
// independently-verifiable objectives (each becomes a goal node). Returns nil if
// no provider is configured or the call yields nothing — the caller then falls
// back to a rule-based split so goal nodes always exist.
//
// prov is supplied by the caller (rather than built here from a Config) so goal
// decomposition rides the SAME provider instance as the rest of the engine — it
// shares the rate limiter, gets recorded by llmrec, and participates in LLM
// failover instead of quietly bypassing all three.
//
// desc is the task's free-text description (background: target range/quantity requirements/engagement description, etc.).
// It is fed alongside the goal so the decomposer no longer splits blind — the
// prompt still forbids inventing anything the two texts don't state.
//
// emit, when non-nil, receives every LLM step (thinking/tool_use/result) with
// Worker="planner" so the round-0 goal-decomposition activity is visible in the UI.
//
// as + taskID, when non-nil/positive, wire the add_task_scope tool so the
// decomposer can register the explicit asset scope it extracts from the goal.
//
// ts is the task's exploration store: set_goals writes the decomposed goal nodes
// straight into it (the same managed tool the main agent uses to add goals at
// runtime). The returned specs are read back from the store so callers can emit
// per-goal activity and detect the "LLM produced nothing" case for their fallback.
func DecomposeGoals(ctx context.Context, prov llm.Provider, dataDir, goalText, desc string, as *db.AssetStore, ts *db.ExplorationStore, taskID int64, emit func(db.Activity)) []GoalSpec {
	if prov == nil {
		return nil
	}
	return DecomposeGoalsWithProvider(ctx, prov, dataDir, goalText, desc, as, ts, taskID, false, 0, emit)
}

// DecomposeGoalsWithProvider is the task-runtime variant used when a task has an
// ordered provider chain. It preserves the same tools and write behavior while
// letting the caller own provider selection/failover. maxTokens is the profile's
// per-reply output cap (0 = send none).
func DecomposeGoalsWithProvider(ctx context.Context, prov llm.Provider, dataDir, goalText, desc string, as *db.AssetStore, ts *db.ExplorationStore, taskID int64, nonStreaming bool, maxTokens int, emit func(db.Activity)) []GoalSpec {
	if prov == nil {
		return nil
	}
	// Target disassembly is a one-time call: transcript store is not linked, so agentcore will not be linked to ctx
	// session id (it only hangs when there is a writer, see agentcore.Prompt). And by session-id header
	// Make a prompt cache/sticky routing gateway (opencode zen lacks x-opencode-session directly 400
	// MissingSessionID) reads the value on ctx - if it is not filled in, it means "normal conversation, disassembly 400".
	// Explicitly hang a stable id: disassembly requests for the same exploration share it (conducive to hit cache), and the name is the same as
	// Planner/worker does not conflict and can be correctly attributed by llmrec.parseSession.
	if ts != nil {
		ctx = transcript.WithSessionID(ctx, fmt.Sprintf("exp%d-goals", ts.ID()))
	}
	// worker="goals" tags the goal nodes' provenance; ts/taskID let set_goals link
	// each goal under the task root. This is the catalog's real set_goals tool, so a
	// web-edited description/schema on it applies here too.
	tsx := &ToolSet{as: as, ts: ts, taskID: taskID, worker: "goals", operatorGoal: goalText, operatorDesc: desc}
	// Description rides in the user message (same channel as the goal), NOT via the
	// {{.EngagementDescription}} template var — else a prompt that references the var
	// would inject the description twice. System prompt stays pure static instructions.
	sys := goalsSystemPrompt(dataDir, false)
	// set_constraints is always available (does not rely on asset store): The text already contains the step of "extracting operation constraints first and then splitting the target"
	// (You can change the wording on the agent edit page), just connect the tool here.
	tools := []actool.CoreTool{tsx.setGoals(), tsx.setConstraints()}
	// Wire add_task_scope only when we have a real asset store + task to write to.
	// The scope-extraction tail is appended in lockstep so the prompt never asks for
	// a tool that isn't present.
	if as != nil && taskID > 0 {
		tools = append(tools, tsx.addTaskScope())
		sys = goalsSystemPrompt(dataDir, true)
	}
	userMsg := "Mission target: \n" + goalText
	if d := strings.TrimSpace(desc); d != "" {
		userMsg += "\n\n Mission description (background information, may include target range/quantity requirements/engagement instructions; for reference only, do not invent content not mentioned in it): \n" + d
	}
	// Use captureRun so every LLM step is emitted as an activity record (visible in
	// the plan tab under the round-0 marker). Falls back gracefully when emit is nil.
	captureEmit := func(r db.Activity) {
		if emit != nil {
			r.Worker = "planner"
			emit(r)
		}
	}
	captureRun(ctx, agentcore.Options{
		Provider:               prov,
		SystemPrompt:           []string{sys},
		Tools:                  tools,
		PermissionMode:         acperm.ModeBypass,
		DisableBackgroundTasks: true,
		// Each of the 3 steps (drawing constraints → registering range → splitting goals) requires one tool call, giving enough rounds to avoid missing set_goals before finishing.
		MaxTurns:     8,
		NonStreaming: nonStreaming, // Provider.Complete is used when the profile is non-streaming.
		MaxTokens:    maxTokens,    // 0 = Do not send the upper limit, determined by the default value of the server
	}, userMsg, captureEmit)
	// set_goals persisted the goals directly; read them back so the caller sees what
	// was written (empty slice ⇒ the LLM produced nothing ⇒ caller falls back).
	if ts == nil {
		return nil
	}
	nodes, _ := ts.ListByKind(db.KindGoal, 10000)
	var out []GoalSpec
	for _, n := range nodes {
		var p struct {
			Text      string `json:"text"`
			VulnClass string `json:"vulnclass"`
		}
		_ = json.Unmarshal(n.Payload, &p)
		if strings.TrimSpace(p.Text) != "" {
			out = append(out, GoalSpec{Text: p.Text, VulnClass: p.VulnClass})
		}
	}
	return out
}
