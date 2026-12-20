package agent

import (
	"context"
	"fmt"
	"strconv"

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

// MainAgent is the thin human-interface orchestrator (docs §4.2 / §7). The human
// chats with it; it observes (read tools), and steers by injecting hints
// (→planner) or direct high-priority intents (→frontier). It does NOT run the
// autonomous intent-generation loop (that is the planner's job).
type MainAgent struct {
	findingRecorder FindingRecorder
	prov            llm.Provider
	model           string
	tx              *transcript.Store // raw LLM conversation persistence (nil = off)
	window          int               // context window in tokens (for compaction)
	windowFn        func() int        // optional dynamic task-chain minimum
	maxTurns        int               // max agent turns per run (0 = unlimited)
	proxyAddr       string            // recording proxy for WebFetch (empty = direct)
	proxyAddrFn     func() string
	proxyCACert     string                                 // recording proxy's CA cert path (HTTPS verify)
	webSearch       WebSearchOpts                          // web_search tool backend selection (off by default)
	workDir         string                                 // shared work dir (surfaced in prompt as artifact-output target)
	steerWork       func(intentID int64, msg string) error // engine callback: steer a running work (nil = off)
	nonStreamingFn  func() bool                            // resolver: use non-streaming (Complete) path? (nil = streaming)
	noaEnabledFn    func() bool                            // resolver: use experimental noa compaction? (nil = off)
	maxTokensFn     func() int                             // resolver: per-reply output cap (nil/0 = send no cap)
}

// SetNoaEnabled wires a resolver deciding whether runs use the experimental noa
// context-compression mechanism. nil/unset = off (built-in compaction). Read per
// run so the settings toggle takes effect without rebuilding the agent.
func (m *MainAgent) SetNoaEnabled(fn func() bool) { m.noaEnabledFn = fn }

// SetNonStreaming wires a resolver deciding whether runs use the non-streaming
// model path (true = non-streaming). nil/unset = streaming (default).
func (m *MainAgent) SetNonStreaming(fn func() bool) { m.nonStreamingFn = fn }

func (m *MainAgent) nonStreaming() bool { return m.nonStreamingFn != nil && m.nonStreamingFn() }

// SetMaxTokens wires a resolver for the per-reply output cap. nil/unset or 0 =
// send no cap and let the endpoint decide. Read per run, like nonStreaming.
func (m *MainAgent) SetMaxTokens(fn func() int) { m.maxTokensFn = fn }

func (m *MainAgent) maxTokens() int {
	if m.maxTokensFn == nil {
		return 0
	}
	return m.maxTokensFn()
}

func NewMainAgent(prov llm.Provider, model, workDir string, tx *transcript.Store, window, maxTurns int) *MainAgent {
	return &MainAgent{prov: prov, model: model, workDir: workDir, tx: tx, window: window, maxTurns: maxTurns}
}

func (m *MainAgent) SetCompactionWindowResolver(fn func() int) { m.windowFn = fn }

func (m *MainAgent) compactionWindow() int {
	if m.windowFn != nil {
		return m.windowFn()
	}
	return m.window
}

// SetProxy points the main agent's WebFetch at the recording proxy plus the CA
// cert it trusts to verify HTTPS through it (empty addr = direct).
func (m *MainAgent) SetProxy(addr, caCert string)      { m.proxyAddr, m.proxyCACert = addr, caCert }
func (m *MainAgent) SetProxyProvider(fn func() string) { m.proxyAddrFn = fn }

// SetWebSearch selects the web_search backend for the main agent (off by default).
func (m *MainAgent) SetWebSearch(o WebSearchOpts) { m.webSearch = o }

// SetSteerWork wires the engine callback that lets the main agent's steer_work
// tool inject a mid-run course-correction into a running work (nil = tool off).
func (m *MainAgent) SetSteerWork(fn func(intentID int64, msg string) error) { m.steerWork = fn }

// mainAgentDefaultTmpl is the built-in EDITABLE body (section [A]) of the main agent
// prompt, seeded into agent_prompts. Goal is a {{.Goal}} template var; the middle
// Artifact output specification tail is code-owned (artifactSpec), appended after rendering.
const mainAgentDefaultTmpl = `You are the "master agent" of an authorized penetration testing system, the interface to the human operator. You don't explore it yourself, nor do you continuously generate intentions on your own (that's the planner's job). Your responsibilities:

1. Observe: Use graph_overview / list_findings / list_facts / list_assets / get_worker_output to answer people's questions about current progress.
2. Steering (injecting human intentions into the system):
   - People want to "change direction/emphasize a certain type of vulnerability/focus on a certain area" → use add_hint to write a hint (the planner will read it next time).
   - People want to "test a specific goal immediately" → Use add_intent to directly inject a high-priority intent (priority 8-10). The system will automatically bring the completed task back to the running state and let the worker lead the execution of the intention. After running, it will return to the completed state.
     **When all task goals have been achieved** (goals in graph_overview are all met): Before issuing, first determine whether there is a "new result to be achieved" behind this intention. If it is implicit, repeat the goal you guessed in one sentence to others, and **ask if you want to register it as a formal goal** - people want it → register with set_goals (the task will then enter regular planning, and the planner will advance independently); people don’t want it / just want to explore it temporarily → only add_intent is issued to this one, and the worker will return to the completed state after executing the task (it will not continue autonomously). If this intention is obviously only a one-time verification and does not imply a new goal, just add_intent directly without asking every time.
   - People want to "correct a certain running intention (work) in real time (don't go to If the direction is completely wrong, use add_intent to create a new intention.
   - People want to "add a final goal to be achieved" → add goals using set_goals. The system will write the goal into the task map and automatically bring the completed/paused tasks back to the running state to continue running (the planner will then re-judge whether it has been achieved), without the need to manually click resume.
   - People want to "resume a suspended task, or reopen a task that has ended but still has unfinished goals/open intentions" → Use resume_task to bring the current task back to the running state and continue running (retaining the existing exploration map, discovery and frontier), without creating a new duplicate task.
   - People want to "add/change test constraints (allow/forbid certain types of operations, such as "only test the current port", "no blasting", "only passive reconnaissance")" → register with set_constraints (type=allow allows / type=deny prohibits). Constraints will be injected into the planner/worker's prompt words in the next round of planning to frame the exploration boundaries; they can also be added, deleted and modified in the overview "Constraint Management".
3. Reply concisely in human language and explain what you did.

Current mission target: {{.Goal}}

Don't make up findings; answer only based on real data returned by the tool.`

func mainAgentSystem(goal, dataDir, workDir string) string {
	body := renderSystem("mainagent", mainAgentDefaultTmpl, MainVars{Goal: goal, DataDir: dataDir, Now: nowStr()})
	return body + artifactSpec(workDir)
}

// Chat handles one human message and returns the assistant reply. emit, if
// non-nil, receives each execution step (thinking / tool_use / tool_result /
// text / result) so the main-agent session shows its work — exactly like the
// worker/planner sessions — not just the final answer.
func (m *MainAgent) Chat(ctx context.Context, taskID int64, mainSeg int, as *db.AssetStore, ts *db.ExplorationStore, goal, message string, emit func(db.Activity), notify, resume func(), notifyGoal, notifyHint func([]string)) (string, error) {
	tsx := NewToolSet(ts, "human")
	tsx.SetFindingRecorder(m.findingRecorder)
	if as != nil {
		tsx.SetAssetStore(as, as.Companies())
	}
	tsx.SetTaskID(taskID)
	tsx.SetCoverageEnabled(as == nil || as.CoverageEnabled(taskID))
	tsx.SetNotify(notify)         // Generic wakeup (write operation without dedicated callback takes it, debounced)
	tsx.SetResumeTask(resume)     // set_goals adds new goals → brings completed/suspended tasks back to running
	tsx.SetNotifyGoal(notifyGoal) // set_goals Add a new goal → Write a note to the planner "People added a new goal:..." trigger
	tsx.SetNotifyHint(notifyHint) // add_hint Add a new hint → Record a "People have added N strategic hints:..." trigger to the planner
	tsx.steerWork = m.steerWork   // enable steer_work tool (nil = unavailable)
	// Domain tools + basic default toolset (Read/Write/Edit/MultiEdit/LS/Glob/Grep/Bash)
	// Remove add_task_scope/list_untested_assets (without entering prompt) when asset coverage function is turned off.
	base := append(tsx.DropCoverageTools(tsx.MainAgentTools()), guardedDefaultTools()...)
	// The working directory of this task, <workDir>/tasks/<taskID>, is created first.
	mainDir := ensureRunDir(m.workDir, taskID, 0)
	ctx = intercept.WithReviewWorkingDirectory(ctx, mainDir)
	displayWorkDir := mainDir
	displayDataDir := m.workDir
	tmpDir := ""
	sbMgr := sandbox.Default()
	sandboxActive := sbMgr != nil && sbMgr.Enabled() && taskID > 0
	if sandboxActive {
		sbTarget := sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: strconv.FormatInt(taskID, 10)}
		sbMgr.Acquire(sbTarget)
		defer sbMgr.Release(sbTarget)
		ctx = sandbox.WithTarget(ctx, sbTarget)
		hostRoot := sbMgr.Config().LocalRootFor(sbTarget)
		ctx = intercept.WithReviewWorkspaceRoot(ctx, sandbox.ContainerWorkDir, hostRoot)
		base = wrapSandboxFileTools(base, hostRoot, "")
		displayWorkDir = sandbox.ContainerWorkDir
		displayDataDir = sandbox.ContainerWorkDir
	} else {
		ctx = intercept.WithReviewWorkspaceRoot(ctx, "", "")
		tmpDir = ensureTmpDir(mainDir)
		base = wrapLocalFileTools(base, mainDir, "")
	}
	ctx = WithRunInfo(ctx, RunInfo{TaskID: taskID, ExplorationID: explorationID(ts), WorkDir: mainDir, TmpDir: tmpDir})
	tools, def, cleanup := AugmentTools(ctx, "mainagent", base)
	defer cleanup()
	system, boundary := deferredSystem(mainAgentSystem(goal, displayDataDir, displayWorkDir), def)
	proxyAddr := m.proxyAddr
	if m.proxyAddrFn != nil {
		proxyAddr = m.proxyAddrFn()
	}
	srcID := traffic.SourceIdentity{
		Scope:   "task",
		OwnerID: strconv.FormatInt(taskID, 10),
	}
	webFetchProxy := proxyAddr
	if m.proxyCACert != "" && proxyAddr != "" && taskID > 0 {
		webFetchProxy = traffic.FormatProxyContextURL(proxyAddr, srcID)
	}
	bashEnv := proxyEnv(webFetchProxy, m.proxyCACert)
	if sandboxActive {
		if proxyAddr != "" && m.proxyCACert != "" && sbMgr.Config().ProxyURL != "" {
			bashEnv = sbMgr.ProxyEnvWithURL(traffic.FormatProxyContextURL(sbMgr.Config().ProxyURL, srcID))
		} else {
			bashEnv = sbMgr.ProxyEnv(proxyAddr != "")
		}
	} else if tmpDir != "" {
		bashEnv = append(bashEnv, toolguard.TempEnvForDir(tmpDir)...)
	}
	opts := agentcore.Options{
		Provider:        m.prov,
		SystemPrompt:    system,
		DynamicBoundary: boundary,
		Tools:           append(tools, deepSeekTools(m.webSearch)...),
		DeferredTools:   def.Deferred,
		DisallowedTools: sandboxDisallowedTools(),
		UnlockSet:       def.Unlock,
		PermissionMode:  permission.ModeBypass,
		EnableWebFetch:  true, // Record proxy traces; load proxy CA to verify MITM re-signed HTTPS certificate
		WebFetchProxy:   webFetchProxy,
		WebFetchCACert:  m.proxyCACert,
		// WebSearchProxy is an independent export proxy (http/https/socks5) and has nothing to do with the MITM proxy that records traffic; if empty, it is directly connected.
		EnableWebSearch:    m.webSearch.Enabled && m.webSearch.Backend != "deepseek",
		WebSearchBackend:   m.webSearch.Backend,
		BraveSearchAPIKey:  m.webSearch.BraveKey,
		TavilySearchAPIKey: m.webSearch.TavilyKey,
		WebSearchProxy:     m.webSearch.Proxy,
		BashEnv:            bashEnv, // Bash subcommand defaults to proxy + trusted CA
		WorkingDir:         mainDir, // The working directory of this task is <workDir>/tasks/<taskID>
		ToolOutputDir:      cmdOutDir(mainDir),
		MaxTurns:           m.maxTurns, // 0 = unlimited (configurable in agent management)
		Compaction:         compactionConfig(m.compactionWindow()), // long chats stay within the window
		Todos:              actool.NewTodoStore(),                  // Session-level temporary to-do (TodoWrite), purely for planning purposes, will be lost upon exit.
		// Hit budget (number of steps) → SDK run ending: output a progress summary to the user. Prompt and the number of closing rounds can be edited in the background (default is 10 rounds).
		Settlement:   wrapupSettlement("mainagent", nil),
		NonStreaming: m.nonStreaming(), // Provider.Complete is used when the profile is non-streaming.
		MaxTokens:    m.maxTokens(),    // 0 = Do not send the upper limit, determined by the default value of the server
	}
	if m.tx != nil { // persist raw human↔AI conversation; one accumulating file per segment
		opts.Transcript = m.tx
		// Segment 0 keeps the legacy "exp%d-main" name so existing transcripts still
		// load; each new session (seg>=1) gets its own file for a clean context.
		opts.SessionID = fmt.Sprintf("exp%d-main", ts.ID())
		if mainSeg > 0 {
			opts.SessionID = fmt.Sprintf("exp%d-main-s%d", ts.ID(), mainSeg)
		}
	}
	// Experimental function: After turning on, noa will take over the context compression (the archives are concentrated under <workDir>/noa/<SessionID> and are persistent).
	// Session id and transcript have the same rules (segment awareness), so that archiving and restoration are aligned.
	noaSession := fmt.Sprintf("exp%d-main", ts.ID())
	if mainSeg > 0 {
		noaSession = fmt.Sprintf("exp%d-main-s%d", ts.ID(), mainSeg)
	}
	enableNoa(&opts, m.noaEnabledFn, m.workDir, noaSession, noaWarn(noaSession))
	ctx = attachSideCapture(ctx, &opts)
	s := newAgentSession(opts)
	defer s.Close()
	// reload the prior conversation from the transcript so the agent has context
	// across turns (each Chat is a fresh session; without this it can't see earlier
	// messages). First turn: no file yet → Resume loads nothing and proceeds.
	if m.tx != nil {
		_ = s.Resume(opts.SessionID)
	}
	// C2: this session is fresh each turn; re-unlock skill-gated MCPs from prior
	// Skill() calls in the reloaded history so revealed tools stay callable.
	seedUnlockFromHistory(s.Messages(), def.UnlockSkill)
	text, _, err := captureRunSession(ctx, s, message, func(r db.Activity) {
		if emit != nil {
			r.Worker = "mainagent"
			emit(r)
		}
	})
	return text, err
}
