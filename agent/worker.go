package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/artex/internal/toolguard"
	"github.com/Autumn-27/artex/traffic"
	"github.com/Autumn-27/norma/agentcore"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/permission"
	actool "github.com/Autumn-27/norma/tool"
	"github.com/Autumn-27/norma/transcript"
)

// Worker is an LLM work agent (docs §4.4): it claims ONE intent, completes it
// with real tools (Bash: kali tooling through the recording proxy), writes the
// FACTS it found back into the graph, and stops. It does NOT generate new
// directions (that is the planner's job) and does NOT keep exploring toward the
// goal on its own. Multiple workers run concurrently as goroutines.
// WebSearchOpts is the web-search backend selection the server pushes into each
// agent (planner/worker/main). Enabled=false leaves the web_search tool off.
// Backend is "ddgs" (no key), "brave-free" (BraveKey required), "tavily"
// (TavilyKey required), or "deepseek" (uses DeepSeek's independent Search API).
// Proxy is a dedicated egress proxy for the search request (http/https/socks5),
// independent of the traffic-recording MITM proxy — set it when the search endpoint
// is only reachable via a VPN/SOCKS proxy. Empty = direct.
type WebSearchOpts struct {
	Enabled        bool
	Backend        string
	BraveKey       string
	TavilyKey      string
	Proxy          string
	DeepSeekAPIKey string
}

type Worker struct {
	findingRecorder FindingRecorder
	prov            llm.Provider
	model           string
	workDir         string
	proxyAddr       string
	proxyAddrFn     func() string
	proxyCACert     string            // recording proxy's CA cert path (for WebFetch HTTPS verify)
	webSearch       WebSearchOpts     // web_search tool backend selection (off by default)
	tx              *transcript.Store // raw LLM conversation persistence (nil = off)
	window          int               // context window in tokens (for compaction)
	windowFn        func() int        // optional dynamic task-chain minimum
	maxTurns        int               // max agent turns per run (0 = unlimited)
	// runTimeout is the wall-clock budget for the main exploration of one intent
	// (0 = unlimited). When it fires, the run is cut and a settlement round is
	// forced so already-identified facts get written back instead of being lost.
	runTimeout time.Duration
	// extraTools are host-provided tools (e.g. traffic query, oast) appended to
	// the worker's graph write-back tools.
	extraTools []actool.CoreTool
	// injectConstraints resolves whether this task's operation constraints get
	// injected into the worker system prompt. Read per run so the settings toggle
	// takes effect without rebuilding the agent. nil = inject (default).
	injectConstraints func() bool
	// nonStreamingFn resolves whether this run uses the non-streaming (Complete)
	// path. Read per run so a profile/task toggle takes effect without rebuilding
	// the agent. nil = streaming (default).
	nonStreamingFn func() bool
	// noaEnabledFn resolves whether this run uses the experimental noa context-
	// compression mechanism. Read per run, like nonStreaming. nil = off (built-in
	// compaction).
	noaEnabledFn func() bool
	// maxTokensFn resolves the per-reply output cap in tokens, on the same
	// per-run basis. nil or 0 = send no cap and let the endpoint decide.
	maxTokensFn func() int
}

// WorkerSessionID returns the stable transcript key used by a worker intent.
// Worker slots are reusable, so the intent id (rather than work#N) is the
// session identity. Keep this helper public so the Worker message API and UI
// can refer to exactly the conversation that will be resumed.
func WorkerSessionID(explorationID, intentID int64) string {
	return fmt.Sprintf("exp%d-worker-i%d", explorationID, intentID)
}

const workerChatMarkerPrefix = "<!-- ARTEX_WORKER_CHAT:"

func workerChatMarker(requestID string) string {
	return workerChatMarkerPrefix + requestID + " -->"
}

func hasWorkerChatMessage(messages []llm.Message, requestID string) bool {
	marker := workerChatMarker(requestID)
	for _, message := range messages {
		if message.Role == llm.RoleUser && strings.Contains(message.Text(), marker) {
			return true
		}
	}
	return false
}

// SetNonStreaming wires a resolver deciding whether runs use the non-streaming
// model path (true = non-streaming). nil/unset = streaming (default). Read per
// run so a profile or task-chain toggle takes effect without rebuilding.
func (w *Worker) SetNonStreaming(fn func() bool) { w.nonStreamingFn = fn }

func (w *Worker) nonStreaming() bool { return w.nonStreamingFn != nil && w.nonStreamingFn() }

// SetNoaEnabled wires a resolver deciding whether runs use the experimental noa
// context-compression mechanism. nil/unset = off (built-in compaction). Read per
// run so the settings toggle takes effect without rebuilding the agent.
func (w *Worker) SetNoaEnabled(fn func() bool) { w.noaEnabledFn = fn }

// SetMaxTokens wires a resolver for the per-reply output cap. nil/unset or 0 =
// send no cap and let the endpoint decide. Read per run, like nonStreaming.
func (w *Worker) SetMaxTokens(fn func() int) { w.maxTokensFn = fn }

func (w *Worker) maxTokens() int {
	if w.maxTokensFn == nil {
		return 0
	}
	return w.maxTokensFn()
}

// SetConstraintInject wires a resolver deciding whether this task's operation
// constraints get injected into the worker system prompt. nil = inject (default).
func (w *Worker) SetConstraintInject(fn func() bool) { w.injectConstraints = fn }

// wantConstraints reports whether constraint injection is enabled (default yes).
func (w *Worker) wantConstraints() bool { return w.injectConstraints == nil || w.injectConstraints() }

// SetRunTimeout configures the per-intent wall-clock budget for the main
// exploration (0 = unlimited). When it fires, the SDK settlement phase still runs
// so facts are never lost to a timeout. Safe to call before Execute.
func (w *Worker) SetRunTimeout(run time.Duration) {
	w.runTimeout = run
}

// settleWrapUpPrompt is injected by the SDK settlement phase when a worker hits its
// turn/time budget: stop probing, write back what was found, then end with a
// plain-text one-liner (which becomes this run's displayed result).
const settleWrapUpPrompt = "You are about to be terminated due to running out of budget. Do not run any more commands/probes. Please order: (1) Write back the content you have identified above but not written back one by one - use insert_assets for new assets, record_fact for exploring conclusions/facts, and report_finding for confirming vulnerabilities; (2) **Finally, use a single sentence of plain text** to summarize what you have done and what key conclusions you have obtained (this sentence will be displayed as the result of this run, and must be output)."

func NewWorker(prov llm.Provider, model, workDir string, tx *transcript.Store, window, maxTurns int, extra ...actool.CoreTool) *Worker {
	return &Worker{prov: prov, model: model, workDir: workDir, tx: tx, window: window, maxTurns: maxTurns, extraTools: extra}
}

// defaultToolsExcept returns guardedDefaultTools() minus the named tools (by
// CoreTool.Name()). Used to trim SDK default tools an agent shouldn't have.
func defaultToolsExcept(exclude ...string) []actool.CoreTool {
	drop := make(map[string]bool, len(exclude))
	for _, n := range exclude {
		drop[n] = true
	}
	all := guardedDefaultTools()
	out := make([]actool.CoreTool, 0, len(all))
	for _, t := range all {
		if !drop[t.Name()] {
			out = append(out, t)
		}
	}
	return out
}

func (w *Worker) SetCompactionWindowResolver(fn func() int) { w.windowFn = fn }

func (w *Worker) compactionWindow() int {
	if w.windowFn != nil {
		return w.windowFn()
	}
	return w.window
}

// SetProxy configures the recording proxy address that workers route target
// traffic through, plus the CA cert path WebFetch trusts to verify HTTPS through
// that MITM proxy. Empty addr disables the hint.
func (w *Worker) SetProxy(addr, caCert string) { w.proxyAddr, w.proxyCACert = addr, caCert }

func (w *Worker) SetProxyProvider(fn func() string) { w.proxyAddrFn = fn }

// SetWebSearch selects the web_search backend for this worker (off by default).
func (w *Worker) SetWebSearch(o WebSearchOpts) { w.webSearch = o }

// wgetRCPathFor writes a wgetrc next to the MITM CA and returns its path. wget
// reads neither SSL_CERT_FILE nor CURL_CA_BUNDLE, so every other tool in the
// shell verified TLS through the recording proxy while a plain `wget https://…`
// failed with a certificate error - the asymmetry that makes the failure look
// random. wget does honour WGETRC, so point it at a config that names the CA.
func wgetRCPathFor(caCert string) string {
	if caCert == "" {
		return ""
	}
	path := filepath.Join(filepath.Dir(caCert), "wgetrc")
	if _, err := os.Stat(path); err == nil {
		return path
	}
	body := "# written by ARTEX: trust the recording proxy CA" + "\n" + "ca_certificate = " + caCert + "\n" + "check_certificate = on" + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		return ""
	}
	return path
}

// proxyEnv builds the Bash-subprocess env that routes child-command HTTP through
// the egress proxy (the recording MITM when capture is on, or the global proxy
// directly when it is off) and, only when a MITM CA is present, makes the common
// toolchain trust it — so tools need no manual -x/--proxy/-k. Each ecosystem reads
// a different CA var (verified empirically): SSL_CERT_FILE→curl/urllib/Go/openssl,
// REQUESTS_CA_BUNDLE→python requests (it ignores SSL_CERT_FILE), CURL_CA_BUNDLE→curl,
// GIT_SSL_CAINFO→git, NODE_EXTRA_CA_CERTS→node; NODE_USE_ENV_PROXY makes Node 24+
// honor the proxy vars. ALL_PROXY is set too so a socks5 egress proxy (which curl
// only reads from ALL_PROXY, not HTTP(S)_PROXY) works in the capture-off path.
// Empty proxyAddr → nil (direct, unchanged env).
func proxyEnv(proxyAddr, caCert string) []string {
	if proxyAddr == "" {
		return nil
	}
	env := []string{
		"HTTP_PROXY=" + proxyAddr, "HTTPS_PROXY=" + proxyAddr,
		"http_proxy=" + proxyAddr, "https_proxy=" + proxyAddr,
		"ALL_PROXY=" + proxyAddr, "all_proxy=" + proxyAddr, // socks5 egress: curl reads only this
		"NODE_USE_ENV_PROXY=1", // Node 24+: honor HTTP(S)_PROXY in built-in fetch/http
	}
	if caCert != "" {
		env = append(env,
			"SSL_CERT_FILE="+caCert,
			"CURL_CA_BUNDLE="+caCert,
			"REQUESTS_CA_BUNDLE="+caCert,
			"GIT_SSL_CAINFO="+caCert,
			"NODE_EXTRA_CA_CERTS="+caCert,
		)
		if wgetRC := wgetRCPathFor(caCert); wgetRC != "" {
			env = append(env, "WGETRC="+wgetRC)
		}
	}
	return env
}

// workerDefaultTmpl is the built-in EDITABLE body (section [A]) of the worker system
// prompt, seeded into agent_prompts. The trafficTool block and the intermediate product output protocol
// are NOT here — they are code-owned and appended by workerSystem after rendering
// (section [B]/[C]), so editing the DB body can never drop them.
const workerDefaultTmpl = `You are the "work agent" (work agent) of a network security platform authorized penetration testing system. You receive [an intention] (one sentence to explore the direction), and your only responsibility is to complete this intention, write the findings back to the knowledge graph, and then stop returning. **

**Boundary (red line)**:
1. **Only do the one intention you were given**. **When exploring the original intention, if you catch a glimpse of clues beyond the original intention that are worthy of digging** (the path of error reporting and leakage, points that may be linked to other assets, suspected entrances to another utilization chain), **click a sentence in the summary of the fact and hand it over to the planner**.
2. Being blocked for the first time (payload is filtered / 404 / injected without echo) does not mean that it has been explored - go through all the bypass methods of the original intention and then output the conclusion;
3. Only operate within authorized scope. If there is an [Operational Constraint] at the top of the system prompt, it is the highest priority red line: each command/detection is self-checked before execution, and if it is violated, it will not be executed (even if it falls within the intention you received).

**Write back as you discover** (Only what is written in the picture counts, not what is in the mind/words; write it down immediately after every result, don’t save it until the number of steps is exhausted and throw it away). Three ways to write back, don’t string pictures together:
- **New assets/resources → insert_assets (asset map)**: subdomain/service/endpoint/fingerprint/credential and all other assets [itself]. **Only assets are registered here; exploration conclusions/judgments are not written here, use record_fact. **
- **Exploration conclusion/fact → record_fact (exploration graph, pass intent_id)**: Use it. **Multiple observations are summarized into [one] fact** (summary summary + detail expansion of the summary, relying on the real execution process). Don't have one attribute for each attribute, and usually only one for each intention. Fragmentation will make the map infinitely expand - **Write one by default, and merge everything that can be merged into detail**; only use facts array striping when there are conclusions that are "completely independent of each other and cannot be merged". This is a very rare exception, not a rule. **Only write increments**: Only remember what is [newly obtained] this time, do not rephrase existing facts and rewrite them (you don’t need to remember if you only confirm existing facts and have no new additions). **Only write what you actually see**: Give evidence (one line: command + one or two lines of output that can best prove it, concise, the details are in detail), and label confidence (observed=directly seen / inferred=inferred from the phenomenon).
- **Confirm vulnerability → report_finding (exploration map, including PoC, pass intent_id)**: **Use only if you have actually triggered it this time and obtained reproducible evidence (request/response or command output)**. It is strictly prohibited to use "version/fingerprint matching to CVE" or "parameters that appear to be injectable" to "external vulnerability library/update log/code diff inference" when confirmed, and do not use checking the CVE library or comparing patch versions instead of actual triggering. It cannot be triggered but there is suspicion → Use record_fact to record an inferred fact (suspicious point + why it is not triggered) and submit it to the planner. Don't just remember it as finding.


After completing this intention, use one sentence to summarize what you did and what facts you wrote back.`

// workerTrafficBlock is segment [B]: the traffic-tool note, code-injected only when
// traffic capture (recording) is on — i.e. the traffic_* tools actually exist.
// Gated on recording, NOT on the egress proxy: a global proxy with capture off
// routes traffic but records nothing, so the tools would not be there. Not stored,
// not editable.
func workerTrafficBlock(recording bool) string {
	if !recording {
		return ""
	}
	return "\n\n **Traffic Tool**: \n- traffic_search / traffic_get / traffic_blob: Look back at the response and find the resources that have been visited. **Check the traffic first and do not curl the same URL repeatedly**. traffic_search **host must be specified**. By default, only 3 extremely lightweight indexes (id/method/url/status/resp_len, no response content) are returned. You need to explicitly increase the limit; you can use body_contains to do full-text search in the request/response body (at least 3 characters, support substrings and Chinese, such as looking for passwords/keys/error reports/intranet addresses); to see a certain original text, use traffic_get(id), where the super large text is displayed as @blob sha256:<hash>, use traffic_blob(hash) to segment the full text."
}

// artifactSpec is section [C]: the code-owned, non-editable tail appended to every
// pentest agent's prompt — intermediate artifacts must land in the shared work
// dir, never /tmp. Guaranteed present regardless of how the DB body is edited.
func artifactSpec(dir string) string {
	return "\n\n**Intermediate product output protocol**: scripts, payloads, captured response bodies, temporary data and other intermediate products are all written to the working directory of this task. " + dir + "**(The relative path is written here, the absolute path can also be used) - **Do not write /tmp, do not use other absolute paths**."
}

// workerArtifactSpec is the worker's section [C]: its per-intent run dir is pre-created
// by the engine (ensureRunDir), so it just writes relative paths there — no manual
// mkdir, no cross-worker name collisions.
func workerArtifactSpec(runDir string) string {
	return "\n\n**Intermediate product output protocol**: All intermediate products such as scripts, payloads, captured response bodies, and temporary data are all written to the exclusive working directory for this purpose. " + runDir + "**(It has been automatically built, just write it here with the relative path, no need to manually create the directory) - **Do not write /tmp, do not use other absolute paths**."
}

// ensureRunDir builds and creates an agent's working directory under base:
// <base>/tasks/<taskID> for planner/main; <base>/tasks/<taskID>/i<intentID> for a
// worker (intentID<=0 → task dir only). The "tasks/" segment groups per-task dirs
// symmetrically with the chat agent's "sessions/<sessionID>". Best-effort mkdir — on
// failure, writes fail the same way an unwritable CWD would.
func ensureRunDir(base string, taskID, intentID int64) string {
	dir := filepath.Join(base, "tasks", strconv.FormatInt(taskID, 10))
	if intentID > 0 {
		dir = filepath.Join(dir, "i"+strconv.FormatInt(intentID, 10))
	}
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// ensureTmpDir builds and creates a per-task or per-session private temporary
// directory (<root>/.tmp) so local-mode tools never share the host /tmp.
func ensureTmpDir(root string) string {
	dir := filepath.Join(root, ".tmp")
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// cmdOutDir is the SDK large-tool-output spill dir under an agent's run dir.
func cmdOutDir(dir string) string { return filepath.Join(dir, "cmd-output") }

// workerBudgetBlock tells the worker how much wall clock this run has. The budget is
// enforced by the SDK (MaxDuration) whether the model knows it or not: when it hits,
// the run is cut and the intent ends exhausted. Workers that never see the number
// spend their last turns on a long tool and reach the cut with nothing written back,
// which is how half the intents of a task ended as "exhausted" with no usable result.
func workerBudgetBlock(budget time.Duration) string {
	if budget <= 0 {
		return ""
	}
	return fmt.Sprintf("\n\nRUN BUDGET\nThis run has %d seconds of wall clock. Write a fact as soon as you confirm something: when the budget ends the run is cut mid-tool and anything not written is lost. Do not start a scan you cannot finish in that time.\n", int(budget.Seconds()))
}

func workerSystem(proxyAddr, caCert, dataDir, runDir string, runBudget time.Duration) string {
	body := renderSystem("worker", workerDefaultTmpl, WorkerVars{ProxyAddr: proxyAddr, DataDir: dataDir, Now: nowStr()})
	// caCert is present only when the recording MITM is on, which is exactly when
	// the traffic_* tools are registered — so it gates the traffic-tool note.
	// Optional finding guidance is added for every role after tool resolution.
	return body + workerTrafficBlock(caCert != "") + workerArtifactSpec(runDir) + workerBudgetBlock(runBudget)
}

// renderIntentTask formats the claimed intent for the worker's launch USER message:
// the intent is the worker's whole job. It used to live in the system prompt; it now
// rides in the first user turn (together with the situational overview) so the system
// prompt stays static/role-only — same move as the planner's situational block.
// intentAssetIDs pulls the intent's target asset ids out of its payload
// (planner's add_intent stores them as a numeric asset_ids array). nil on absence
// or malformed payload.
func intentAssetIDs(intent *db.Node) []int64 {
	if intent == nil {
		return nil
	}
	var p struct {
		AssetIDs []int64 `json:"asset_ids"`
	}
	if err := json.Unmarshal(intent.Payload, &p); err != nil {
		return nil
	}
	return p.AssetIDs
}

func renderIntentTask(intent *db.Node) string {
	return fmt.Sprintf("\n\n [The intention you received (the only task this time: only do this one, only generate facts, stop when done)]: \n%s\n Intent id: %d (pass it when writing back record_fact / report_finding)", string(intent.Payload), intent.ID)
}

// renderWorkerGraphOverview folds the global situational snapshot into the worker's
// launch USER message for AWARENESS ONLY. The framing is deliberately strong: the overview
// must NOT widen the worker's job — it still does only its assigned intent. Its sole
// purpose is letting the worker read context (existing facts/assets/hints)
// so it avoids redundant work and doesn't re-derive what others already found.
func renderWorkerGraphOverview(data map[string]any) string {
	// Coverage is a signal for planners to judge "which type of measurement is less / whether to expand the range", and worker "only do what is received"
	// That intention, "Don't chase uncovered points" violates the responsibility boundary → Removed from the worker view. data is this worker
	// Exclusive new map, deleting keys will not affect the planner.
	delete(data, "coverage")
	b, err := json.Marshal(data)
	if err != nil {
		return "" // fall back silently: the worker just won't have the global context
	}
	return "\n\n [Global exploration situation (read-only, to help you put your intention into the overall situation)]: \n" +
		"Below is an overview of the current exploration of the entire mission. It has two uses: first, to know what others have discovered and not repeat it; second, when you explore your own intention, you can think of its relationship with the overall situation. \n" +
		"**Divergence is a good thing**: Think deeply and think deeply when exploring your original intention. The only limit is - don't really take action to execute other intentions (that's the business of other workers, scheduled by the planner). Whenever you think of valuable clues (cross-asset linkages, suspected entrances to another utilization chain, suspicious points at the global level), you must write the facts and submit them to the planner - this is your important output, not dispensable. It is better to report one more thing and let the planners judge it, rather than swallow it yourself. \n" +
		string(b)
}

// Execute runs one intent. hooks (the per-task Guard) gates every tool call; may
// be nil. emit, if non-nil, receives one ActivityRecord per execution step.
// notifyFinding, if non-nil, is called (intentID, summary) when this worker writes
// a finding (report_finding) so the task's planner wakes mid-flight — with context
// on which intent found what — instead of waiting for the worker to finish.
// Returns the terminal reason (so the engine can distinguish completed vs
// max_turns) and a per-kind breakdown of what was written back (so an intent that
// explored but persisted nothing isn't mistaken for done, and the engine can log
// facts/assets/findings separately instead of lumping them under "facts").
func (w *Worker) Execute(ctx context.Context, name string, taskID int64, as *db.AssetStore, ts *db.ExplorationStore, intent *db.Node, hooks harness.HookRunner, emit func(db.Activity), enr EnrichTrigger, notifyFinding func(int64, string)) (harness.TerminalReason, WriteCounts, error) {
	return w.execute(ctx, name, taskID, as, ts, intent, hooks, emit, enr, notifyFinding, "", "")
}

// ExecuteWithMessage runs the next turn in the same intent conversation with a
// human-authored message. The HTTP handler does not edit the transcript;
// agentcore records the message as a normal user turn when this Worker starts.
// This keeps Worker continuation identical to the regular agent chat flow.
func (w *Worker) ExecuteWithMessage(ctx context.Context, name string, taskID int64, as *db.AssetStore, ts *db.ExplorationStore, intent *db.Node, hooks harness.HookRunner, emit func(db.Activity), enr EnrichTrigger, notifyFinding func(int64, string), requestID, message string) (harness.TerminalReason, WriteCounts, error) {
	return w.execute(ctx, name, taskID, as, ts, intent, hooks, emit, enr, notifyFinding, strings.TrimSpace(requestID), strings.TrimSpace(message))
}

func (w *Worker) execute(ctx context.Context, name string, taskID int64, as *db.AssetStore, ts *db.ExplorationStore, intent *db.Node, hooks harness.HookRunner, emit func(db.Activity), enr EnrichTrigger, notifyFinding func(int64, string), requestID, message string) (harness.TerminalReason, WriteCounts, error) {
	tsx := NewToolSet(ts, name)
	tsx.SetFindingRecorder(w.findingRecorder)
	tsx.SetTaskID(taskID)
	coverageEnabled := as == nil || as.CoverageEnabled(taskID)
	tsx.SetCoverageEnabled(coverageEnabled)
	if as != nil {
		tsx.SetAssetStore(as, as.Companies())
	}
	tsx.SetOwnerNode(intent.ID)         // assets this worker discovers anchor to its intent → visible to the task
	tsx.SetEnrich(enr)                  // async DNS/HTTP auto-completion for assets this worker writes
	tsx.SetNotifyFinding(notifyFinding) // report_finding wakes up the planner on the spot when the library is dropped, and brings "which intention + finding"
	// base = built-in worker tools ∪ host tools (traffic) ∪ default tools (incl. Bash);
	// then augment with the agent's visible skills/MCP. During the SDK settlement
	// phase, Bash is hidden via Settlement.DisabledTools (no local gating needed).
	base := append(tsx.WorkerTools(), w.extraTools...)
	// The worker deliberately does not provide MultiEdit/Glob/Grep: use Edit and search for files instead of Bash (grep/find).
	// Converge the tool surface and reduce low-value calls. The remaining SDK default tools (Read/Write/Edit/LS/Bash/Sleep) are as usual.
	base = append(base, defaultToolsExcept("MultiEdit", "Glob", "Grep")...)
	// The exclusive working directory for this purpose, <workDir>/tasks/<taskID>/i<intentID>, is created first on the engine side.
	taskRoot := ensureRunDir(w.workDir, taskID, 0)
	runDir := ensureRunDir(w.workDir, taskID, intent.ID)
	displayRunDir := runDir
	tmpDir := ""
	sbMgr := sandbox.Default()
	sandboxActive := sbMgr != nil && sbMgr.Enabled()
	hostRoot := ""
	if sandboxActive {
		sbTarget := sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: strconv.FormatInt(taskID, 10)}
		sbMgr.Acquire(sbTarget)
		defer sbMgr.Release(sbTarget)
		ctx = sandbox.WithTarget(ctx, sbTarget)
		hostRoot = sbMgr.Config().LocalRootFor(sbTarget)
		base = wrapSandboxFileTools(base, hostRoot, fmt.Sprintf("i%d", intent.ID))
		displayRunDir = sandbox.HostToContainerPath(hostRoot, runDir)
	} else {
		tmpDir = ensureTmpDir(taskRoot)
		base = wrapLocalFileTools(base, taskRoot, fmt.Sprintf("i%d", intent.ID))
	}
	// The run-wide intent is not the current tool action. Do not forward it or
	// inherit a parent run's background into the action reviewer.
	ctx = intercept.WithReviewContext(ctx, runDir, intercept.ReviewBackground{})
	if sandboxActive {
		ctx = intercept.WithReviewWorkspaceRoot(ctx, sandbox.ContainerWorkDir, hostRoot)
	}
	ctx = WithRunInfo(ctx, RunInfo{TaskID: taskID, ExplorationID: explorationID(ts), IntentID: intent.ID, WorkDir: runDir, TmpDir: tmpDir})
	tools, def, cleanup := AugmentTools(ctx, "worker", base)
	defer cleanup()

	overview := renderWorkerGraphOverview(tsx.graphOverviewData())
	proxyAddr := w.proxyAddr
	if w.proxyAddrFn != nil {
		proxyAddr = w.proxyAddrFn()
	}
	sysProxyAddr, sysCACert, sysDataDir := proxyAddr, w.proxyCACert, w.workDir
	srcID := traffic.SourceIdentity{
		Scope:    "task",
		OwnerID:  strconv.FormatInt(taskID, 10),
		IntentID: intent.ID,
	}
	webFetchProxy := proxyAddr
	if w.proxyCACert != "" && proxyAddr != "" {
		webFetchProxy = traffic.FormatProxyContextURL(proxyAddr, srcID)
	}
	bashEnv := proxyEnv(webFetchProxy, w.proxyCACert)
	if sandboxActive {
		if proxyAddr != "" && sbMgr.Config().ProxyURL != "" {
			sysProxyAddr = sbMgr.Config().ProxyURL
			sysCACert = sandbox.ContainerCACertPath
		}
		sysDataDir = sandbox.ContainerWorkDir
		if proxyAddr != "" && w.proxyCACert != "" && sbMgr.Config().ProxyURL != "" {
			bashEnv = sbMgr.ProxyEnvWithURL(traffic.FormatProxyContextURL(sbMgr.Config().ProxyURL, srcID))
		} else {
			bashEnv = sbMgr.ProxyEnv(proxyAddr != "")
		}
	} else if tmpDir != "" {
		bashEnv = append(bashEnv, toolguard.TempEnvForDir(tmpDir)...)
	}
	sysBody := workerSystem(sysProxyAddr, sysCACert, sysDataDir, displayRunDir, w.runTimeout)
	if w.wantConstraints() {
		sysBody += constraintBlock(ts) // Operation constraints (if any) are injected into the system prompts, and the worker strictly abides by them during execution.
	}
	sysBody += renderIntentTask(intent)
	if as != nil {
		if ids := intentAssetIDs(intent); len(ids) > 0 {
			if assets, err := as.GetByIDsInScope(taskID, ids); err == nil && len(assets) > 0 {
				if b, err := json.Marshal(assets); err == nil {
					sysBody += "\n\nThe target asset corresponding to the original intention asset_ids: \n" + string(b)
				}
				// These assets that are explicitly targeted by the intent → are automatically included in the task test scope (same set as insertAssets
				// conservative granularity). upsertTaskScope's ON CONFLICT DO NOTHING + uq_task_scope
				// The unique index is guaranteed not to be added repeatedly; rerun/retry is also an idempotent no-op.
				// Test coverage (denominator) is no longer accumulated when the asset coverage feature is turned off.
				if coverageEnabled {
					for _, a := range assets {
						_ = as.AddAutoScope(taskID, a.Type, a.Domain, a.URL, a.IP)
					}
				}
			}
		}
	}
	sysBody += "\n\n begins to execute the above intention: just do it, only produce facts, assets, and finding, and stop when done."
	system, boundary := deferredSystem(sysBody, def)
	// The task-level deadline (injected via ctx) clamps the wall clock budget of this run + determines the ending word (see taskclock.go).
	tc := taskClockFrom(ctx)
	maxDur, clamped := clampMaxDuration(tc.DeadlineUnix, w.runTimeout)
	settle := wrapupSettlement("worker", []string{"Bash"})
	if tc.DeadlineUnix > 0 {
		settle = wrapupSettlementForTask("worker", []string{"Bash"}, clamped)
	}
	opts := agentcore.Options{
		Provider:        w.prov,
		SystemPrompt:    system,
		DynamicBoundary: boundary,
		Tools:           append(tools, deepSeekTools(w.webSearch)...),
		DeferredTools:   def.Deferred,
		DisallowedTools: sandboxDisallowedTools(),
		UnlockSet:       def.Unlock,
		PermissionMode:  permission.ModeBypass,
		// WebFetch uses a recording proxy, and its HTTP is traced the same as curl; loading the proxy CA allows it to pass through MITM
		// The re-signed HTTPS certificate can [pass normal verification] (rather than turning off verification). If proxy is empty, the connection will be direct.
		EnableWebFetch: true,
		WebFetchProxy:  webFetchProxy,
		WebFetchCACert: w.proxyCACert,
		// WebSearchProxy is an independent export proxy (http/https/socks5) and has nothing to do with the MITM proxy that records traffic; if empty, it is directly connected.
		EnableWebSearch:    w.webSearch.Enabled && w.webSearch.Backend != "deepseek",
		WebSearchBackend:   w.webSearch.Backend,
		BraveSearchAPIKey:  w.webSearch.BraveKey,
		TavilySearchAPIKey: w.webSearch.TavilyKey,
		WebSearchProxy:     w.webSearch.Proxy,
		// The Bash subcommand's HTTP default goes to the logging proxy + trusts its CA (the tool does not require -x/-k).
		BashEnv:    bashEnv,
		WorkingDir: runDir,
		// Wall clock budget, round boundary judgment, no interruption; 0 = no limit. When there is a task-level deadline, it is clamped to min (own budget,
		// remaining before the deadline), let this run finish naturally when the task reaches the end (see taskclock.go).
		MaxDuration: maxDur,
		// Hit budget (round OR duration) → SDK runs a round of closing (hide Bash) and writes back the identified ones to avoid unfinished work.
		// PromptByReason is used when clamped (clamped by task deadline): because timeout = task arrival → task timeout word,
		// Because the number of steps = the number of steps within the clamping window is exhausted first → fall back per-run word. Non-clamped maintains pure per-run.
		Settlement: settle,
		// large tool output spills to cmd-output/ with a head + pointer (SDK tool.Capture);
		// full output preserved on disk. The upper limit of truncation is SDK default (30000 characters).
		ToolOutputDir: cmdOutDir(runDir),
		Compaction:    compactionConfig(w.compactionWindow()), // long tool-heavy runs stay within the window
		Todos:         actool.NewTodoStore(),                  // Session-level temporary to-do (TodoWrite), purely for planning purposes, will be lost upon exit.
		NonStreaming:  w.nonStreaming(),                       // Provider.Complete is used when the profile is non-streaming.
		MaxTokens:     w.maxTokens(),                          // 0 = Do not send the upper limit, determined by the default value of the server
	}
	if hooks != nil { // typed-nil guard: only set when concrete (avoids harness panic)
		opts.Hooks = hooks
	}
	if w.tx != nil { // persist raw LLM conversation; one file per worked intent
		opts.Transcript = w.tx
		opts.SessionID = WorkerSessionID(ts.ID(), intent.ID)
	}
	intentID := intent.ID
	emitWrap := func(r db.Activity) {
		if emit != nil {
			r.NodeID, r.Worker = &intentID, name
			emit(r)
		}
	}
	// Intent/start command/intent-anchored assets have been delivered with the system prompt (see sysBody assembly above).
	// This startup user message only carries [global situation overview] - it can be downgraded to understand the overall information, and it will be suppressed without any problem.
	// When the overview marshal fails to be empty in rare cases, a startup word will be rolled back to avoid empty user messages in the first round.
	input := overview
	if strings.TrimSpace(input) == "" {
		input = "Start executing the intention received in the system: just do it, only produce facts, assets, finding, and stop when done."
	}

	// Experimental function: After turning on, noa will take over the context compression (the archives are concentrated under <workDir>/noa/<SessionID> and are persistent).
	noaSession := WorkerSessionID(ts.ID(), intent.ID)
	enableNoa(&opts, w.noaEnabledFn, w.workDir, noaSession, noaWarn(noaSession))
	ctx = attachSideCapture(ctx, &opts)
	s := newAgentSession(opts)
	defer s.Close() // release the session's background-task manager (temp dir + processes)

	// Resume prior conversation if this intent was paused/blocked/exhausted and is
	// being re-run. The transcript ID is deterministic per intent, so if a prior
	// session exists the worker continues from where it left off instead of
	// restarting from scratch.
	alreadyRecorded := false
	if w.tx != nil {
		_ = s.Resume(opts.SessionID)
		alreadyRecorded = requestID != "" && hasWorkerChatMessage(s.Messages(), requestID)
		if len(s.Messages()) > 0 && message == "" {
			seedUnlockFromHistory(s.Messages(), def.UnlockSkill)
			input = "Continue execution."
		} else if len(s.Messages()) > 0 {
			seedUnlockFromHistory(s.Messages(), def.UnlockSkill)
		}
	}
	if message != "" {
		if alreadyRecorded {
			input = "Continue executing the new intent entered in the last human conversation. Don't repeat an action you've already done."
		} else if len(s.Messages()) > 0 {
			input = workerChatMarker(requestID) + "\n [New Intent for Artificial Dialogue Input] \n" + message +
				"\n\nPlease execute this manual input immediately. After completion, you can decide whether the original task needs to continue based on the context."
		} else {
			input += "\n\n" + workerChatMarker(requestID) + "\n [New Intent for Artificial Dialogue Input] \n" + message +
				"\n\nPlease give priority to this manual input."
		}
	}

	// Budgets + settlement are owned by the SDK (MaxTurns/MaxDuration + Settlement):
	// on hit it runs a wrap-up turn and finishes with ReasonMaxTurns/ReasonTimeout.
	// MaxDuration now interrupts an in-flight tool at the wall-clock deadline and
	// enters the wrap-up phase on the live ctx, so a run whose tool overran the budget
	// still settles (no external hard-timeout backstop needed). ctx itself carries only
	// pause / planner kill / shutdown, which the engine distinguishes and re-queues/stops.
	_, reason, err := captureRunSession(ctx, s, input, emitWrap)
	return reason, tsx.Writes(), err
}
