package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/intercept"
	"github.com/Autumn-27/artex/internal/sandbox"
	"github.com/Autumn-27/norma/harness"
	"github.com/Autumn-27/norma/llm"
	"github.com/jackc/pgx/v5/pgconn"
)

// isFKViolation reports whether err is a Postgres foreign-key violation (SQLSTATE
// 23503) — e.g. an activity insert whose exploration_id has no parent row.
func isFKViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// dropReason classifies why an activity write was dropped, so the log can be
// grouped/analysed by cause rather than by raw error text.
func dropReason(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503":
			return "fk_violation(23503, parent exploration does not exist)"
		case "23505":
			return "unique_violation(23505)"
		default:
			return "pg_error(" + pgErr.Code + ")"
		}
	}
	return "write_error"
}

// bumpDrop increments and returns the running count of dropped (unpersistable)
// activity records for a task. Concurrent planner + worker emits race here, so the
// counter is an atomic behind sync.Map. The count in the log shows loss scale at a
// glance instead of forcing a grep-and-count.
func (e *Engine) bumpDrop(taskID string) int64 {
	v, _ := e.dropCnt.LoadOrStore(taskID, new(int64))
	return atomic.AddInt64(v.(*int64), 1)
}

// preview collapses newlines and trims s to a short rune-safe snippet for one-line
// log output (avoids dumping a multi-KB summary/detail into the log).
func preview(s string, n int) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return string(r)
}

// model_error (provider/API failure: LLM layer instantaneous retries are exhausted, or the flow is interrupted after it has started)
// The final work is not "tried but not finished" nor a real failure, but external jitter. Treat it as permanent by default
// blocked will lose an intention in vain, so here we rerun the final state a few times, retreating a little between each time, giving
// The time when the provider resumes; if it is suspended/terminated/cancelled during the retry period, it will immediately give way to the corresponding branch for processing.
const (
	modelErrorRetries      = 2               // model_error Number of additional retries after closing
	modelErrorRetryBackoff = 3 * time.Second // Backoff before each retry
	workControlWaitTimeout = 30 * time.Second
)

var errWorkControlConflict = errors.New("work control conflict")

// retryableWorkerModelError excludes errors already handled by the task router.
// In particular, a quota error after partial streaming advances the task cursor
// for the next LLM call but must not replay this whole intent on the backup.
func retryableWorkerModelError(reason harness.TerminalReason, err error) bool {
	return reason == harness.ReasonModelError && !isTaskLLMRuntimeError(err)
}

// Engine drives the event-driven exploration loop with real LLM agents
// (docs §4.3/§4.4): on asset/exploration-graph change (debounced) it wakes the
// planner, which reads the route, queries assets, judges goals and emits intents;
// N concurrent work agents claim intents and execute them. There is no
// simulation mode — an LLM provider is required. The planner/worker can be
// (re)installed at runtime (LLM configured from the UI); the loops always run
// but idle until an LLM is set.
type Engine struct {
	m        *Manager
	debounce time.Duration

	bc *Broadcaster // live activity pub/sub (SSE)

	started  sync.Map // taskID -> bool, so Run is idempotent per task
	lastAct  sync.Map // taskID -> int64 unix, last planner/worker activity (heartbeat)
	llmCalls sync.Map // taskID -> *int64, actual planner/worker/main-agent LLM calls
	paused   sync.Map // taskID -> bool, user-paused (planner + workers idle but loops alive)
	deleting sync.Map // taskID -> bool, delete barrier (no new task-owned writes)
	dropCnt  sync.Map // taskID -> *int64, running count of dropped (unpersistable) activity records

	// deleteMu makes installing the delete barrier atomic with registering a new
	// task operation. Once BeginDelete returns, every admitted writer is reflected
	// in inflight and every later writer is rejected.
	deleteMu sync.RWMutex

	// Every long-lived task goroutine (planner, workers and deadline coordinator)
	// runs under one task-scoped context. Successful deletion cancels that context,
	// waits for all goroutines, then releases every task-level Engine reference.
	runtimeMu   sync.Mutex
	runtimes    map[string]*taskRuntime
	draining    map[string][]*taskRuntime
	workerPools sync.Map // taskID -> *taskWorkerPool; each pool serializes claims with resizing

	// per-task execution context: each planner.Plan / worker.Execute runs under it,
	// so pausing can CANCEL an in-flight run (not just skip the next one). Recreated
	// on resume since cancelling is one-shot. Every cancellation carries a named
	// cause so the activity trace can identify the initiating control path.
	execMu     sync.Mutex
	execCancel map[string]context.CancelCauseFunc
	execCtx    map[string]context.Context

	// Per-work control lets the planner kill a worker and lets the UI pause/cancel
	// one intent without pausing the whole task. The done channel closes only after
	// runWorkerStep has stopped writing and committed its final state.
	workMu sync.Mutex
	work   map[int64]*workExecution

	// steerBox queues planner course-corrections for a running work (keyed by intent
	// id). The worker's PreToolUse hook drains it before its next tool call and hands
	// the message to the model (blocking that call) so it re-plans — no kill needed.
	steerMu  sync.Mutex
	steerBox map[int64][]string

	plannerRound sync.Map // taskID -> int, planner round counter (for UI round separators)

	// Task-level timeout (see docs/task-level timeout and closing design.md):
	settling     sync.Map // taskID -> bool, the task has entered the final sequence (stop dispatching/receiving new intentions)
	deadline     sync.Map // taskID -> int64 unix, absolute deadline (stamped on first run; 0/default = no limit)
	stamped      sync.Map // taskID -> bool, first_run_at Whether it has been stamped (only stamped once in this process)
	inflight     sync.Map // taskID -> *int64, running planner.Plan + worker.Execute count (used for drain)
	coordStarted sync.Map // taskID -> bool, deadline coordinator has been started (Run/reload deduplication)

	// resolve returns a task's dedicated planner/worker (wired by the server as the
	// authoritative task-router). nil,nil means this task is deliberately unavailable
	// (for example an exhausted failover chain) — there is no global-pair fallback.
	resolve              func(t *Task) (*agent.Planner, *agent.Worker)
	resolveAuthoritative bool
	workerResolve        func(t *Task, slot WorkerSlot) (*agent.Worker, error)
	slotState            sync.Map // task/slot -> slotAvailability
	slotPlans            sync.Map // task -> immutable snapshot of slot name/profile routing
	// readiness reports whether a global LLM provider is configured — the signal behind
	// Ready()/the llm_configured indicator. Wired once at startup; nil → not ready.
	readiness    func() bool
	proxyFailure func(taskID string, err error)
}

func (e *Engine) SetProxyFailureHandler(fn func(string, error)) { e.proxyFailure = fn }

type slotAvailability struct {
	available bool
	lastEmit  time.Time
}

type taskRuntime struct {
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	active atomic.Int64
}

func (rt *taskRuntime) add(count int) {
	rt.active.Add(int64(count))
	rt.wg.Add(count)
}

type workExecution struct {
	cancel context.CancelCauseFunc
	done   chan error
	action string // user action: pause | cancel
}

// nextPlannerRound returns the next planner round number for a task (1-based).
func (e *Engine) nextPlannerRound(taskID string) int {
	v, _ := e.plannerRound.LoadOrStore(taskID, 0)
	n := v.(int) + 1
	e.plannerRound.Store(taskID, n)
	return n
}

// Pause stops a task: marks it paused AND cancels any in-flight planner/worker run
// for it (a long worker.Execute would otherwise keep going until it finishes).
func (e *Engine) Pause(taskID string, cause error) {
	e.paused.Store(taskID, true)
	e.cancelExec(taskID, cause)
	if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
		mgr.RequestIdleStop(sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: taskID})
	}
}

// BeginDelete installs an execution barrier before task data/files are removed.
// The temporary pause is not a user pause. The server serializes this transition
// with lifecycle admission and tells AbortDelete whether the persisted task is
// paused/queued if cleanup fails.
func (e *Engine) BeginDelete(taskID string) bool {
	e.deleteMu.Lock()
	if _, loaded := e.deleting.LoadOrStore(taskID, true); loaded {
		e.deleteMu.Unlock()
		return false
	}
	e.paused.Store(taskID, true)
	e.deleteMu.Unlock()
	e.cancelExec(taskID, agent.AbortTaskDeleted)
	if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
		sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = mgr.Stop(sctx, sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: taskID})
		cancel()
	}
	return true
}
func (e *Engine) AbortDelete(taskID string, keepPaused bool) {
	e.deleteMu.Lock()
	if !e.IsDeleting(taskID) {
		e.deleteMu.Unlock()
		return
	}
	e.deleting.Delete(taskID)
	if !keepPaused {
		e.paused.Delete(taskID)
	}
	e.deleteMu.Unlock()
	if !keepPaused && e.m != nil {
		if t, ok := e.m.Task(taskID); ok {
			t.Notify()
		}
	}
}

func (e *Engine) IsDeleting(taskID string) bool {
	_, ok := e.deleting.Load(taskID)
	return ok
}

// registerTaskRoutines reserves count goroutines in the task runtime. Callers
// hold deleteMu for reading so StopTask cannot race WaitGroup.Add with Wait.
func (e *Engine) registerTaskRoutines(parent context.Context, taskID string, count int) *taskRuntime {
	e.runtimeMu.Lock()
	defer e.runtimeMu.Unlock()
	return e.registerTaskRoutinesLocked(parent, taskID, count)
}

func (e *Engine) registerTaskRoutinesLocked(parent context.Context, taskID string, count int) *taskRuntime {
	if e.runtimes == nil {
		e.runtimes = map[string]*taskRuntime{}
	}
	rt := e.runtimes[taskID]
	if rt == nil || rt.ctx.Err() != nil {
		if rt != nil {
			e.trackDrainingLocked(taskID, rt)
		}
		ctx, cancel := context.WithCancel(parent)
		rt = &taskRuntime{ctx: ctx, cancel: cancel}
		e.runtimes[taskID] = rt
	}
	rt.add(count)
	return rt
}

func (e *Engine) trackDrainingLocked(taskID string, rt *taskRuntime) {
	if rt == nil || rt.active.Load() == 0 {
		return
	}
	if e.draining == nil {
		e.draining = map[string][]*taskRuntime{}
	}
	e.draining[taskID] = append(e.draining[taskID], rt)
}

func (e *Engine) pruneDrainingLocked(taskID string, rt *taskRuntime) {
	list := e.draining[taskID]
	if len(list) == 0 {
		return
	}
	kept := list[:0]
	for _, item := range list {
		if item != rt {
			kept = append(kept, item)
		}
	}
	if len(kept) == 0 {
		delete(e.draining, taskID)
		return
	}
	e.draining[taskID] = kept
}

func (e *Engine) runTaskRoutine(taskID string, rt *taskRuntime, fn func(context.Context)) {
	go func() {
		defer func() {
			e.runtimeMu.Lock()
			if rt.active.Add(-1) == 0 {
				e.pruneDrainingLocked(taskID, rt)
			}
			rt.wg.Done()
			e.runtimeMu.Unlock()
		}()
		fn(rt.ctx)
	}()
}

func (e *Engine) taskStatus(t *Task) string {
	if t == nil {
		return ""
	}
	if e.m != nil {
		if st := e.m.TaskStatus(t.ID); st != "" {
			return st
		}
	}
	return t.lifecycleSnapshot().Status
}

// onTaskTerminal stops long-lived runtime loops after a task commits a terminal
// status (done/failed/timeout) without installing the delete barrier or removing
// sandbox state. Reviving/reopening the task later via Run creates a fresh runtime.
func (e *Engine) onTaskTerminal(taskID, status string) {
	e.stopTerminalTaskLoops(taskID, status)
}

// StopTaskLoops stops planner/worker/coordinator loops for a terminal task so no
// idle goroutines remain alive after completion. It does not block on wg.Wait
// because it may be invoked from inside one of those loops.
func (e *Engine) StopTaskLoops(taskID string) {
	e.stopTerminalTaskLoops(taskID, "")
}

func (e *Engine) stopTerminalTaskLoops(taskID, status string) {
	e.deleteMu.RLock()
	defer e.deleteMu.RUnlock()

	e.runtimeMu.Lock()
	if e.m != nil {
		if current := e.m.TaskStatus(taskID); current != "" && !isTerminalStatus(current) {
			e.runtimeMu.Unlock()
			return
		}
	}
	e.started.Delete(taskID)
	val, hasPool := e.workerPools.LoadAndDelete(taskID)
	if status == "done" {
		e.cancelExec(taskID, agent.AbortGoalMet)
	}
	rt := e.runtimes[taskID]
	if rt != nil {
		rt.cancel()
	}
	e.runtimeMu.Unlock()

	if hasPool {
		pool := val.(*taskWorkerPool)
		pool.mu.Lock()
		pool.desired = nil
		for _, loop := range pool.loops {
			loop.retire()
		}
		pool.mu.Unlock()
	}
}

// StopTask permanently stops every long-lived goroutine and removes all Engine
// state for a successfully deleted task. The delete barrier remains installed
// until cleanup finishes, so no new task operation can race the teardown.
func (e *Engine) StopTask(taskID string) {
	e.deleteMu.Lock()
	e.deleting.Store(taskID, true)
	e.deleteMu.Unlock()

	e.cancelExec(taskID, agent.AbortTaskDeleted)
	e.runtimeMu.Lock()
	rt := e.runtimes[taskID]
	var waitList []*taskRuntime
	if rt != nil {
		rt.cancel()
		waitList = append(waitList, rt)
	}
	for _, old := range e.draining[taskID] {
		old.cancel()
		waitList = append(waitList, old)
	}
	e.runtimeMu.Unlock()
	for _, item := range waitList {
		item.wg.Wait()
	}

	e.execMu.Lock()
	if cancel := e.execCancel[taskID]; cancel != nil {
		cancel(agent.AbortTaskDeleted)
	}
	delete(e.execCancel, taskID)
	delete(e.execCtx, taskID)
	e.execMu.Unlock()

	e.runtimeMu.Lock()
	if e.runtimes[taskID] == rt {
		delete(e.runtimes, taskID)
	}
	delete(e.draining, taskID)
	e.runtimeMu.Unlock()

	e.started.Delete(taskID)
	e.lastAct.Delete(taskID)
	e.llmCalls.Delete(taskID)
	e.paused.Delete(taskID)
	e.dropCnt.Delete(taskID)
	e.plannerRound.Delete(taskID)
	e.settling.Delete(taskID)
	e.deadline.Delete(taskID)
	e.stamped.Delete(taskID)
	e.inflight.Delete(taskID)
	e.coordStarted.Delete(taskID)
	e.slotPlans.Delete(taskID)
	e.workerPools.Delete(taskID)
	e.slotState.Range(func(key, _ any) bool {
		keyText, ok := key.(string)
		if ok && strings.HasPrefix(keyText, taskID+"/") {
			e.slotState.Delete(key)
		}
		return true
	})
	if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
		rctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_ = mgr.Remove(rctx, sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: taskID})
		cancel()
	}
	e.deleteMu.Lock()
	e.deleting.Delete(taskID)
	e.deleteMu.Unlock()
}
// cancelExec cancels a task's current per-task exec context (any in-flight
// planner.Plan / worker.Execute), if present. Shared by Pause and the settle
// sequence's hard-drain backstop.
func (e *Engine) cancelExec(taskID string, cause error) {
	e.execMu.Lock()
	if cancel := e.execCancel[taskID]; cancel != nil {
		cancel(cause)
	}
	e.execMu.Unlock()
}

// Resume un-pauses a task and nudges a fresh planning round. The next exec under
// it gets a fresh (uncancelled) context.
func (e *Engine) Resume(t *Task) {
	// BeginDelete owns the pause barrier once deletion starts. A concurrent
	// resume must never clear it and let a planner/worker re-enter while cleanup
	// is waiting for task operations to drain.
	if t == nil {
		return
	}
	e.deleteMu.RLock()
	defer e.deleteMu.RUnlock()
	if e.IsDeleting(t.ID) {
		return
	}
	if mgr := sandbox.Default(); mgr != nil && mgr.Enabled() {
		mgr.ClearIdleStop(sandbox.Target{Scope: sandbox.ScopeTask, OwnerID: t.ID})
	}
	e.paused.Delete(t.ID)
	t.Notify()
}
// execContextFor returns a live per-task context derived from parent, recreating
// it if a prior pause cancelled it.
func (e *Engine) execContextFor(parent context.Context, taskID string) context.Context {
	e.execMu.Lock()
	defer e.execMu.Unlock()
	if e.IsPaused(taskID) {
		// never hand out a live context while paused (guards the claim→Execute race)
		c, cancel := context.WithCancelCause(parent)
		cancel(agent.AbortPausedRaceGuard)
		return c
	}
	if c := e.execCtx[taskID]; c != nil && c.Err() == nil {
		return c
	}
	c, cancel := context.WithCancelCause(parent)
	e.execCtx[taskID] = c
	e.execCancel[taskID] = cancel
	return c
}

// IsPaused reports whether a task is user-paused.
func (e *Engine) IsPaused(taskID string) bool {
	v, ok := e.paused.Load(taskID)
	return ok && v.(bool)
}

// Started reports whether the engine loops are running for a task.
func (e *Engine) Started(taskID string) bool {
	_, ok := e.started.Load(taskID)
	return ok
}

// LastActivity returns the unix time of the last planner/worker activity for a
// task (0 if none yet).
func (e *Engine) LastActivity(taskID string) int64 {
	if v, ok := e.lastAct.Load(taskID); ok {
		return v.(int64)
	}
	return 0
}

// BeginLLMCall/EndLLMCall track actual provider calls separately from the
// scheduler's task-operation counter. A task can have live loops while all of
// them are waiting for a trigger; that state must remain idle in the UI.
func (e *Engine) BeginLLMCall(taskID string) {
	v, _ := e.llmCalls.LoadOrStore(taskID, new(int64))
	atomic.AddInt64(v.(*int64), 1)
}

func (e *Engine) EndLLMCall(taskID string) {
	if v, ok := e.llmCalls.Load(taskID); ok {
		p := v.(*int64)
		if atomic.AddInt64(p, -1) <= 0 {
			atomic.StoreInt64(p, 0)
		}
	}
}

func (e *Engine) ActiveLLMCalls(taskID string) int64 {
	if v, ok := e.llmCalls.Load(taskID); ok {
		return atomic.LoadInt64(v.(*int64))
	}
	return 0
}

func (e *Engine) touch(taskID string) { e.lastAct.Store(taskID, time.Now().Unix()) }

func NewEngine(m *Manager) *Engine {
	e := &Engine{m: m, debounce: 800 * time.Millisecond, bc: NewBroadcaster(),
		execCancel: map[string]context.CancelCauseFunc{}, execCtx: map[string]context.Context{},
		work: map[int64]*workExecution{}, steerBox: map[int64][]string{},
		runtimes: map[string]*taskRuntime{}, draining: map[string][]*taskRuntime{}}
	if m != nil {
		m.SetWorkerConfigChangedCallback(e.ReconcileDefaultWorkers)
		m.SetTaskTerminalCallback(e.onTaskTerminal)
	}
	return e
}

// registerWork records the cancel for the work currently running intentID.
func (e *Engine) registerWork(intentID int64, cancel context.CancelCauseFunc) {
	e.workMu.Lock()
	e.work[intentID] = &workExecution{cancel: cancel, done: make(chan error, 1)}
	e.workMu.Unlock()
}

// detachWork removes the live control handle once Execute has returned. complete
// must be called after the final intent state write so a waiting cancel handler can
// safely delete the worker's blackboard output without racing a late write.
func (e *Engine) detachWork(intentID int64) (action string, complete func(error)) {
	e.workMu.Lock()
	run := e.work[intentID]
	if run != nil {
		delete(e.work, intentID)
		action = run.action
		run.cancel(agent.AbortWorkFinished) // release resources (no-op if already cancelled)
	}
	e.workMu.Unlock()
	e.steerMu.Lock()
	delete(e.steerBox, intentID) // drop any undelivered steering for a finished work
	e.steerMu.Unlock()
	if run == nil {
		return action, func(error) {}
	}
	return action, func(err error) { run.done <- err }
}

// ControlWork requests a user-visible pause or cancellation and waits until the
// worker has fully stopped writing. Cancellation cleanup is performed by the API
// handler after this returns; pause state is committed by runWorkerStep itself.
func (e *Engine) ControlWork(ctx context.Context, intentID int64, action string) error {
	if action != "pause" && action != "cancel" {
		return fmt.Errorf("unsupported work action %q", action)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.workMu.Lock()
	run := e.work[intentID]
	if run == nil {
		e.workMu.Unlock()
		return fmt.Errorf("%w: There is currently no running work for intent %d (it may have ended or not been claimed)", errWorkControlConflict, intentID)
	}
	if run.action != "" {
		e.workMu.Unlock()
		return fmt.Errorf("%w: Intent %d is performing operation %s", errWorkControlConflict, intentID, run.action)
	}
	run.action = action
	done := run.done
	cause := error(agent.AbortWorkPausedByUser)
	if action == "cancel" {
		cause = agent.AbortWorkCancelledByUser
	}
	run.cancel(cause)
	e.workMu.Unlock()

	timer := time.NewTimer(workControlWaitTimeout)
	defer timer.Stop()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		e.releaseWorkControl(intentID, run, action)
		return fmt.Errorf("Waiting for intent %d %s Ending: %w", intentID, action, ctx.Err())
	case <-timer.C:
		e.releaseWorkControl(intentID, run, action)
		return fmt.Errorf("Waiting for intent %d %s Ending: %w", intentID, action, context.DeadlineExceeded)
	}
}

// releaseWorkControl drops only this caller's reservation after its wait is
// cancelled. The work context stays cancelled; runWorkerStep recognizes the
// named cancellation cause and settles the intent into the recoverable paused
// state even if the HTTP caller has gone away.
func (e *Engine) releaseWorkControl(intentID int64, run *workExecution, action string) {
	e.workMu.Lock()
	if current := e.work[intentID]; current == run && current.action == action {
		current.action = ""
	}
	e.workMu.Unlock()
}

func transitionIntentState(store *db.ExplorationStore, intentID int64, expected, state string) error {
	changed, err := store.CompareAndSetIntentState(intentID, expected, state)
	if err != nil {
		return err
	}
	if !changed {
		return fmt.Errorf("%w: Intent %d is no longer in the %s state", db.ErrIntentStateConflict, intentID, expected)
	}
	return nil
}

// SteerWork queues a mid-run course-correction for the work running intentID (the
// planner's steer_work tool). The worker delivers it before its next tool call and
// re-plans — no kill. Errors if no work is currently running that intent.
func (e *Engine) SteerWork(intentID int64, msg string) error {
	if strings.TrimSpace(msg) == "" {
		return fmt.Errorf("Correction message cannot be empty")
	}
	e.workMu.Lock()
	running := e.work[intentID] != nil
	e.workMu.Unlock()
	if !running {
		return fmt.Errorf("Intent %d currently has no running work (may have ended or not been claimed)", intentID)
	}
	e.steerMu.Lock()
	e.steerBox[intentID] = append(e.steerBox[intentID], msg)
	e.steerMu.Unlock()
	return nil
}

// drainSteer pops the oldest queued steering message for intentID (FIFO), if any.
func (e *Engine) drainSteer(intentID int64) (string, bool) {
	e.steerMu.Lock()
	defer e.steerMu.Unlock()
	q := e.steerBox[intentID]
	if len(q) == 0 {
		return "", false
	}
	msg := q[0]
	if len(q) == 1 {
		delete(e.steerBox, intentID)
	} else {
		e.steerBox[intentID] = q[1:]
	}
	return msg, true
}

// steerHooks wraps the guard's hook runner so the planner can steer a running work:
// before each tool call it drains a queued course-correction (if any) and blocks the
// call, handing the message back to the model — which re-plans its next step instead
// of running the tool. No queued message → the guard behaves exactly as before.
// It is also responsible for the continuation of the "idle round", see Stop.
type steerHooks struct {
	inner harness.HookRunner
	drain func() (string, bool)
	// nudges is the number of idling continuations injected into this intention, with an upper limit of limit. Pointer:harness holds
	// A copy of the value of steerHooks, the count must share the same copy.
	nudges *atomic.Int64
	// limit is the upper limit of the number of idle continuations, which is determined by Engine.emptyTurnNudgeLimit() from "empty response retry"
	// "Numbers" is analyzed. <=0 = No intervention (the user explicitly turned off this layer).
	limit int
	// The label is in the form of "worker-1 · #42" and is only used for logs.
	label string
}

// The default value of the number of continuation runs for idle rounds (only thinking, no text or tool calls), and the SDK empty response retries
// The built-in default (emptyResponseRetries of norma/llm/openai.go) remains consistent - the two layers share the same
// The behavior of knobs when not configured should also be aligned. See Engine.emptyTurnNudgeLimit for analysis.
//
// Note that this number is "the total amount of an intention", not "how many consecutive times": harness's own stopHookActive
// It has been restricted to only push once for continuous idling - if it is still idling after the push, the Stop hook will not be adjusted again, and run directly
// Closing; the quota is refreshed only if a tool turn actually occurs (norma/harness/query.go:534). So this
// What's blocking the path is the pathological cycle of "Tool → Idle → Push → Tool → Idle". Don't let it drain your intention budget.
const defaultEmptyTurnNudges = 2

// emptyTurnNudge is the continuation instruction injected during the empty turn.
//
// This round is a natural end in the eyes of the harness (stop_reason=end_turn and no tool_use), level 5
// LLM retries do not apply to one layer - it is not an error, it is the model that "finished thinking but did not take action". SDK's empty response retry also
// Out of reach: It is judged based on "whether there has been a yield event", and thinking about the increment itself is an event (norma/llm/openai.go
// SEThinkingDelta), so thinking-only does not count as empty. What's more, that layer resends the entire prompt as it is.
// For this kind of idling that is determined by the shape of the context, resending just makes the model think again. Instead, add an instruction here to make it
// Continue with the thinking that has been produced. Only when the input changes will there be a reason to give different behaviors.
const emptyTurnNudge = "[Idle reminder] In the last round, you only output your thinking process. You neither gave a text reply nor used any tools." +
	"This round is equivalent to no output. Please just go to the next step you just thought of: either call the tool or give the conclusion text. Don't double think."

// isThinkingOnlyTurn reports whether the latest assistant turn produced neither
// text nor a tool call — i.e. the model spent the whole round thinking.
func isThinkingOnlyTurn(messages []llm.Message) bool {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if m.Role != llm.RoleAssistant {
			continue
		}
		return strings.TrimSpace(m.Text()) == "" && len(m.ToolUses()) == 0
	}
	return false
}

func (h steerHooks) PreToolUse(ctx context.Context, name string, input []byte) (bool, string, []byte) {
	if msg, ok := h.drain(); ok {
		return true, "[Planners correct deviations in real time]" + msg +
			"\n (This is the planner’s immediate instruction for this intention; this tool call has not been executed, please adjust the next step accordingly. If it conflicts with your current plan, this shall prevail.)", nil
	}
	if h.inner != nil {
		return h.inner.PreToolUse(ctx, name, input)
	}
	return false, "", nil
}

func (h steerHooks) PostToolUse(ctx context.Context, name string, input, result []byte, isErr bool) {
	if h.inner != nil {
		h.inner.PostToolUse(ctx, name, input, result, isErr)
	}
}

// Stop adds a layer of "idle round" on top of the original semantics of guard to continue running: the model only outputs thoughts and no text.
// Without adjusting the tool, the harness will treat it as a natural end and end up with an empty summary (query.go's
// ReasonCompleted + asst.Text()), an intention that was not completed was cut off halfway. Inject at this time
// A continue command allows the model to continue running with its existing thoughts.
func (h steerHooks) Stop(ctx context.Context, messages []llm.Message) (bool, []string, string) {
	var (
		prevent  bool
		blocking []string
		msg      string
	)
	if h.inner != nil {
		prevent, blocking, msg = h.inner.Stop(ctx, messages)
	}
	// inner has decided to hard stop, or has already injected its own continuation message → respect it and no longer superimpose it.
	// limit<=0 = The user has set the "number of empty response retries" to -1, which means explicitly turning off this layer.
	if prevent || len(blocking) > 0 || h.nudges == nil || h.limit <= 0 || !isThinkingOnlyTurn(messages) {
		return prevent, blocking, msg
	}
	n := h.nudges.Add(1)
	if n > int64(h.limit) {
		log.Printf("[work %s] The idle round (only thinking, no text and no tools) has reached the continuation limit %d and is released.", h.label, h.limit)
		return prevent, blocking, msg
	}
	log.Printf("[work %s] Idle round (only thinking, no text and no tools), inject continue command (%d/%d)", h.label, n, h.limit)
	return false, []string{emptyTurnNudge}, ""
}

// KillWork cancels the in-flight work running intentID (planner's kill_work tool).
// The work's agent-core session honors ctx cancellation and aborts promptly.
func (e *Engine) KillWork(intentID int64) error {
	e.workMu.Lock()
	run := e.work[intentID]
	e.workMu.Unlock()
	if run == nil {
		return fmt.Errorf("Intent %d currently has no running work (may have ended or not been claimed)", intentID)
	}
	run.cancel(agent.AbortKilledByPlanner)
	return nil
}

// Broadcaster exposes the engine's live activity pub/sub (used by the SSE handler).
func (e *Engine) Broadcaster() *Broadcaster { return e.bc }

// emitActivity persists one captured step AND fans it out to live subscribers,
// from a single point so storage and the SSE stream never diverge.
func (e *Engine) emitActivity(t *Task, r db.Activity) db.Activity {
	id, err := e.appendActivity(t, r)
	if err != nil {
		// NO LONGER SILENT: dropping a record breaks command↔result pairing in the
		// trace — a tool_use whose tool_result was lost shows as "executing" forever, and
		// a lost 'result'/'round' record leaves the session with no summary.
		// Everything needed to analyze root causes goes into ONE error-level line: reason class,
		// summary preview, running drop count for this task, and — on the FK case — a
		// live probe of WHY the parent exploration is unreachable.
		n := e.bumpDrop(t.ID)
		diag := ""
		// On the FK-parent failure (23503) probe the live DB so the log records WHY the
		// exploration is unreachable (row gone / wrong expID) instead of just that it is.
		if isFKViolation(err) {
			storeID := t.Store.ID()
			if exists, refs, maxID, dErr := e.m.pg.ExplorationDiag(storeID); dErr != nil {
				diag = fmt.Sprintf(" | FK diagnostic query failed (store.expID=%d task.ExpID=%d): %v", storeID, t.ExpID, dErr)
			} else {
				diag = fmt.Sprintf(" | FK diagnosis: store.expID=%d task.ExpID=%d exploration exists=%v Number of tasks referencing it=%d MAX(exploration.id)=%d",
					storeID, t.ExpID, exists, refs, maxID)
			}
		}
		log.Printf("[activity] task %s discards activity records (accumulated %d records for this task) worker=%s kind=%s tool=%s tuid=%s reason=%s summary=%q: %v%s",
			t.ID, n, r.Worker, r.Kind, r.Tool, r.ToolUseID, dropReason(err), preview(r.Summary, 80), err, diag)
		e.touch(t.ID)
		return r
	}
	r.ID = id
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	e.bc.Publish(t.ID, r)
	e.touch(t.ID)
	return r
}

// appendActivity persists one activity row, retrying briefly on write failure.
// Concurrent planner + worker inserts into the same exploration's activity log
// occasionally fail; a couple of quick retries recover most. Crucially, every
// failure is now LOGGED (it used to be swallowed by an `if err == nil`), so the
// underlying DB error is finally visible for diagnosis.
func (e *Engine) appendActivity(t *Task, r db.Activity) (int64, error) {
	var id int64
	var err error
	for attempt := 1; attempt <= 3; attempt++ {
		if id, err = t.Store.AppendActivity(r); err == nil {
			if attempt > 1 {
				log.Printf("[activity] task %s writes the %dth retry successfully (worker=%s kind=%s tool=%s)",
					t.ID, attempt, r.Worker, r.Kind, r.Tool)
			}
			return id, nil
		}
		log.Printf("[activity] task %s failed to write (%d/3rd time, worker=%s kind=%s tool=%s expID=%d): %v",
			t.ID, attempt, r.Worker, r.Kind, r.Tool, t.Store.ID(), err)
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
	return 0, err
}

// SetReadiness wires the global "an LLM provider is configured" predicate (read by
// Ready() / the llm_configured indicator). Called once at startup.
func (e *Engine) SetReadiness(fn func() bool) { e.readiness = fn }

// SetAgentResolver installs a per-task planner/worker resolver (wired by the server).
// Called once at startup before any task loop runs, so no lock is needed on reads.
func (e *Engine) SetAgentResolver(fn func(t *Task) (*agent.Planner, *agent.Worker)) {
	e.resolve = fn
	e.resolveAuthoritative = false
}

// SetAuthoritativeAgentResolver installs a resolver whose nil result must not
// fall through to the global provider. Task-level failover chains use this so a
// fully exhausted chain cannot silently bypass its configured boundary.
func (e *Engine) SetAuthoritativeAgentResolver(fn func(t *Task) (*agent.Planner, *agent.Worker)) {
	e.resolve = fn
	e.resolveAuthoritative = true
}

func (e *Engine) SetWorkerResolver(fn func(t *Task, slot WorkerSlot) (*agent.Worker, error)) {
	e.workerResolve = fn
}

func (e *Engine) reportSlotAvailability(t *Task, slot WorkerSlot, err error) {
	key := t.ID + "/" + slot.Name
	now := time.Now()
	value, loaded := e.slotState.LoadOrStore(key, slotAvailability{available: err == nil, lastEmit: now})
	state := value.(slotAvailability)
	if err == nil {
		if loaded && !state.available {
			e.slotState.Store(key, slotAvailability{available: true, lastEmit: now})
			e.emitActivity(t, db.Activity{Worker: "system", Kind: "text", Summary: fmt.Sprintf("%s: bound LLM profile #%d has been restored and can resume taking tasks.", slot.Name, slot.ProfileID)})
		}
		return
	}
	if loaded && state.available {
		state.available = false
		state.lastEmit = now
		e.slotState.Store(key, state)
	} else if loaded && now.Sub(state.lastEmit) < 5*time.Minute {
		return
	} else {
		state = slotAvailability{available: false, lastEmit: now}
		e.slotState.Store(key, state)
	}
	summary := fmt.Sprintf("%s: bound LLM profile #%d is unavailable (deleted or invalid config). This session is paused from taking tasks and will not fall back to the default model.", slot.Name, slot.ProfileID)
	e.emitActivity(t, db.Activity{Worker: "system", Kind: "text", IsError: true, Summary: summary, Detail: err.Error()})
	log.Printf("[worker %s] task %s pinned profile #%d unavailable: %v", slot.Name, t.ID, slot.ProfileID, err)
}

// snapshotFor returns the planner/worker a task should run on, from the task-router
// resolver. nil,nil means the task is deliberately unavailable (e.g. an exhausted
// failover chain); there is no global-pair fallback.
func (e *Engine) snapshotFor(t *Task) (*agent.Planner, *agent.Worker) {
	if e.resolve != nil {
		p, w := e.resolve(t)
		if (p != nil && w != nil) || e.resolveAuthoritative {
			return p, w
		}
	}
	return nil, nil
}

// Ready reports whether a global LLM provider is configured (via the readiness
// predicate wired at startup).
func (e *Engine) Ready() bool {
	return e.readiness != nil && e.readiness()
}

// ReadyFor reports whether a specific task can resolve a planner/worker pair.
// An explicit task profile chain can be runnable even when no global default
// provider is configured, so task status must not rely on Ready alone.
func (e *Engine) ReadyFor(t *Task) bool {
	p, w := e.snapshotFor(t)
	return p != nil && w != nil
}

// Run starts the planner loop + N worker loops for a task. The loops always run
// but no-op until an LLM is configured (so a task created while idle picks up
// automatically once LLM is set from the UI). Terminal tasks are never started;
// reopen/revive paths must transition status out of terminal before calling Run.
func (e *Engine) Run(ctx context.Context, t *Task) {
	if t == nil {
		return
	}
	e.deleteMu.RLock()
	if e.IsDeleting(t.ID) {
		e.deleteMu.RUnlock()
		return
	}
	e.runtimeMu.Lock()
	if isTerminalStatus(e.taskStatus(t)) {
		e.runtimeMu.Unlock()
		e.deleteMu.RUnlock()
		return
	}
	if _, loaded := e.started.LoadOrStore(t.ID, true); loaded {
		e.runtimeMu.Unlock()
		e.deleteMu.RUnlock()
		t.Notify() // already running — just nudge a planning round
		return
	}
	rt := e.registerTaskRoutinesLocked(ctx, t.ID, 1)
	pool := &taskWorkerPool{runtime: rt, task: t, loops: make(map[string]*workerSlotRuntime)}
	e.workerPools.Store(t.ID, pool)
	e.runtimeMu.Unlock()
	e.deleteMu.RUnlock()
	e.touch(t.ID)
	e.runTaskRoutine(t.ID, rt, func(loopCtx context.Context) { e.plannerLoop(loopCtx, t) })
	e.ReconcileWorkers(t)
	e.startDeadlineCoordinator(ctx, t) // Task-level timeout timer (only timeout>0; deduplication)
	// Only kick the first round of planning when there is "no activity intention at all (open+running)". Tasks with seed intent: Seed has
	// It is open, or it has been preempted by the newly-launched worker to claim running - both are considered "there is work to do" and will be skipped.
	// In the first round of planners, workers directly receive seeds and intend to start running. After running, NotifyDone/heartbeat wakes up planners.
	// ⚠️ Frontier (only open) cannot be used: worker collection (open→running) has a race condition with this check, and will kick incorrectly.
	// When restarting automatic recovery, there may be only the running intention left, which should also be skipped.
	if t.Store == nil {
		t.Notify()
	} else if has, _ := t.Store.HasActiveIntent(); !has {
		t.Notify() // kick the first planning round (acted on once LLM is ready)
	}
}

// workerSlotsForTask preserves an explicit task concurrency override. Tasks
// using the global default inherit its model pools and their pinned profiles.
func workerSlotsForTask(t *Task, pools []WorkerPool, global int) ([]WorkerSlot, error) {
	if t != nil && t.lifecycleSnapshot().WorkerCount > 0 {
		return ExpandWorkerSlots(nil, workerCountForTask(t, global))
	}
	return ExpandWorkerSlots(pools, global)
}

func workerCountForTask(t *Task, global int) int {
	if t != nil {
		if count := t.lifecycleSnapshot().WorkerCount; count > 0 {
			if count > db.MaxTaskWorkerCount {
				return db.MaxTaskWorkerCount
			}
			return count
		}
	}
	return global
}

// plannerHeartbeatInterval parses the planner heartbeat interval of the task. db.CreateTask has been normalized
// (If it is lower than 600, it will be raised to 600); here is another step to avoid abnormal values ​​in the memory state.
func plannerHeartbeatInterval(t *Task) time.Duration {
	sec := t.PlanHeartbeatSeconds
	if sec < db.MinPlanHeartbeatSeconds { // Lower limit=default=600(10min)
		sec = db.MinPlanHeartbeatSeconds
	}
	return time.Duration(sec) * time.Second
}

// resetPlannerTimer A Timer that may have been triggered by the safety boom (standard Stop→drain→Reset mode).
func resetPlannerTimer(timer *time.Timer, d time.Duration) {
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(d)
}

func (e *Engine) plannerLoop(ctx context.Context, t *Task) {
	interval := plannerHeartbeatInterval(t)
	// The heartbeat timer in the loop entry arm = timing from task start: even skipping the first round of planner's seed task
	// (If frontier in Run is not empty, it will not kick in the first round). It is always blocked here, and the heartbeat will also be at "task start + interval"
	// Trigger the first round of planning. Each subsequent wake-up (edge/heartbeat) will be equal to the length of time since the last arbitrary planned trigger.
	heartbeat := time.NewTimer(interval)
	defer heartbeat.Stop()

	// runRound runs a round of planning (including debounce merging + each guard). src is only used in logs to distinguish trigger sources.
	runRound := func(src string) {
		// debounce: coalesce a burst of changes into one planning round
		timer := time.NewTimer(e.debounce)
	drain:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-t.notify:
			case <-timer.C:
				break drain
			}
		}
		if e.IsDeleting(t.ID) {
			return
		}
		// terminal task (goals all met → done, or failed): stop runtime loops cleanly.
		if isTerminalStatus(e.taskStatus(t)) {
			e.StopTaskLoops(t.ID)
			return
		}
		if e.IsPaused(t.ID) {
			return // user-paused: don't plan
		}
		// Task-level timeout closing: discarding ordinary wake-up - worker closing write-back and Resume's Notify are no longer available
		// Trigger the regular planning round; the final round is directly driven by the coordinator (settleTask) and does not go here.
		if e.isSettling(t.ID) {
			return
		}
		planner, _ := e.snapshotFor(t)
		if planner == nil {
			return // idle until LLM configured
		}
		if t.Store == nil {
			return
		}
		// goalless (manual direct investment) branch: when the task has no open goal, the planner will not run - if it runs, it will be severely punished
		// met→cancelExec kills the user's intention to invest directly through the main agent. Whether to end or not is decided by frontier:
		// There are also open/running intentions → keep running and wait silently; all intentions have been run → done.
		// The entire section is pure Go, does not trigger any LLM calls, and does not use planning round markers.
		if open, err := t.Store.HasOpenGoal(); err == nil && !open {
			t.drainTriggers() // Discard accumulated done/finding triggers to avoid unbounded growth in goalless long sessions
			if active, err := t.Store.HasActiveIntent(); err == nil && !active {
				// frontier is drained and has no intention of running → ending. Use Guarded version for CAS to avoid stepping on concurrency issues
				// pause/delete/timeout ending state transition.
				if won, err := e.m.SetTaskStatusGuarded(t.ID, "done"); err != nil {
					log.Printf("[goalless] task %s done failed: %v", t.ID, err)
				} else if won {
					e.emitActivity(t, db.Activity{Worker: "system", Kind: "text",
						Summary: "All goals have been achieved, direct investment intentions have been implemented, and the mission is over."})
				}
			}
			return // goalless branches never enter planner.Plan
		}
		if !e.beginTaskOperation(t.ID) {
			return
		}
		defer e.decInflight(t.ID)
		if err := e.m.StartTaskRunSegment(t.ID); err != nil {
			log.Printf("[runtime] task %s start segment failed: %v", t.ID, err)
		}
		e.stampFirstRun(t) // First real planning → cover first_run_at + calculate deadline (only tasks with timeout)
		e.touch(t.ID)
		// Tool stdout/stderr is not transport-layer evidence of a dead global
		// proxy (e.g. bash syntax EOF, target-side connection refused/reset, or
		// scanner output mentioning "socks"). Proxy faults are reported only from
		// structured transport hooks (MITM upstream, HTTP tools, LLM dial errors).
		emit := func(r db.Activity) {
			e.emitActivity(t, r)
		}
		ectx := e.clockCtx(e.execContextFor(ctx, t.ID), t, false) // cancelable by Pause; with task deadline
		if ectx.Err() != nil || e.IsDeleting(t.ID) {
			return
		}
		log.Printf("[planner] task %s is planning...(%s trigger)", t.ID, src)
		// round marker: each Plan() is one planner round; emit a boundary so the
		// UI can separate rounds in the transcript (kind='round').
		e.emitActivity(t, db.Activity{Worker: "planner", Kind: "round",
			Summary: fmt.Sprintf("Round %d planning", e.nextPlannerRound(t.ID))})
		// what fired this round (worker done / finding; may be several — debounce
		// coalesces a burst; empty for time/heartbeat wakes).
		triggers := t.drainTriggers()
		taskIDInt, _ := strconv.ParseInt(t.ID, 10, 64)
		e.BeginLLMCall(t.ID)
		met, reason, err := planner.Plan(ectx, taskIDInt, e.m.assets, t.Store, t.Goal, triggers, emit)
		e.EndLLMCall(t.ID)
		switch {
		case err != nil && ectx.Err() == nil:
			log.Printf("[planner] task %s Planning error: %v", t.ID, err)
			if e.proxyFailure != nil && isProxyFailure(err) {
				e.proxyFailure(t.ID, err)
			}
		case met:
			log.Printf("[planner] task %s determines goal achievement: %s", t.ID, reason)
			// All goals achieved → The persistent task status is done (the front-end DTO will display this final status first).
			if err := e.m.SetTaskStatus(t.ID, "done"); err != nil {
				log.Printf("[planner] task %s mark completion failed to drop into the library: %v", t.ID, err)
			}
			// The task is judged to be completed → Cancel the running workers immediately: there is no point in running out of their intention at hand.
			// When the next round of worker cycles hits the final state gate, new intentions will no longer be received; the canceled batch will go to the "Task Completed" branch below.
			// Classified as stopped (rather than blocked).
			e.cancelExec(t.ID, agent.AbortGoalMet)
		default:
			log.Printf("[planner] task %s planning completed", t.ID)
		}
		e.touch(t.ID)
	}

	for {
		if ctx.Err() != nil {
			return
		}
		if isTerminalStatus(e.taskStatus(t)) {
			e.StopTaskLoops(t.ID)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.notify:
			runRound("edge") // worker end / finding / kill / resume / seed first round
		case <-heartbeat.C:
			// Periodic bottom-up: deadlock bottom-up + wake-up to supervise flying workers (steer/kill) + periodic review.
			runRound("heartbeat")
		}
		if ctx.Err() != nil {
			return
		}
		if isTerminalStatus(e.taskStatus(t)) {
			e.StopTaskLoops(t.ID)
			return
		}
		// The heavy arm heartbeat after each wake-up (edge or heartbeat): any planned trigger will recalculate this rest time.
		resetPlannerTimer(heartbeat, interval)
	}
}

func (e *Engine) workerLoop(ctx context.Context, t *Task, slot WorkerSlot, control *workerSlotRuntime) {
	name := slot.Name
	idleCtx := control.idleCtx
	for {
		select {
		case <-idleCtx.Done():
			return
		default:
		}
		if e.IsDeleting(t.ID) {
			return
		}
		if isTerminalStatus(e.taskStatus(t)) {
			e.StopTaskLoops(t.ID)
			return
		}
		if e.IsPaused(t.ID) {
			if sleepCtx(idleCtx, 1000*time.Millisecond) {
				return
			}
			continue // user-paused: don't resolve LLM or claim/execute intents
		}
		if e.isSettling(t.ID) {
			if sleepCtx(idleCtx, 1000*time.Millisecond) {
				return
			}
			continue // The task has timed out and is ending: it will no longer receive new intentions (it will end on its own while it is running, and the coordinator will wait for it to drain)
		}
		var worker *agent.Worker
		var resolveErr error
		if slot.ProfileID > 0 {
			if e.workerResolve == nil {
				resolveErr = errors.New("pinned worker resolver unavailable")
			} else {
				worker, resolveErr = e.workerResolve(t, slot)
				if worker == nil && resolveErr == nil {
					resolveErr = errors.New("pinned worker resolver returned no worker")
				}
			}
			e.reportSlotAvailability(t, slot, resolveErr)
			if resolveErr != nil {
				worker = nil
			}
		} else {
			_, worker = e.snapshotFor(t)
		}
		if worker == nil {
			if sleepCtx(idleCtx, 1500*time.Millisecond) {
				return
			}
			continue
		}
		if !e.beginTaskOperation(t.ID) {
			return
		}
		// A resize and the next claim share the pool lock. Once retirement is
		// requested this loop cannot claim again; execution keeps the task context.
		control.pool.mu.Lock()
		var intent *db.Node
		if idleCtx.Err() == nil && !e.IsPaused(t.ID) && !e.isSettling(t.ID) && !isTerminalStatus(e.taskStatus(t)) {
			intent = e.claimNext(t, name)
		}
		control.pool.mu.Unlock()
		if intent != nil {
			log.Printf("[worker %s] task %s receive intention #%d", name, t.ID, intent.ID)
			e.runIntent(ctx, t, name, worker, intent, "", "")
		}
		e.decInflight(t.ID)
		if intent == nil && sleepCtx(idleCtx, 800*time.Millisecond) {
			return
		}
	}
}

// runIntent executes and fully settles one already-claimed (state=running) intent.
// Both the pool worker loop and the human-message handler (via
// runDetachedIntent, a dedicated goroutine outside the worker pool) call it, so the
// execute/retry/state-write logic lives in exactly one place. A non-empty message
// is injected as this turn's input through ExecuteWithMessage; requestID keys the
// transcript marker that dedups re-injection across model_error retries. The caller
// must already hold one task-operation admission for the whole sequence so a delete
// cannot observe quiescence between the LLM return and the final DB writes.
func (e *Engine) runIntent(ctx context.Context, t *Task, name string, worker *agent.Worker, intent *db.Node, requestID, message string) bool {
	hasChatMessage := message != ""
	e.stampFirstRun(t) // The first real execution → cover first_run_at + calculate deadline (only tasks with timeout)
	e.touch(t.ID)
	// See plannerLoop's emit comment: tool_result text is not transport evidence
	// and must not synchronously trigger proxy probing or task pause.
	emit := func(r db.Activity) {
		e.emitActivity(t, r)
	}
	ectx := e.clockCtx(e.execContextFor(ctx, t.ID), t, false) // cancelable by Pause; with task deadline
	if ectx.Err() != nil || e.IsDeleting(t.ID) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "open"); err != nil {
			log.Printf("[worker %s] task %s intent #%d failed to roll back after receiving: %v", name, t.ID, intent.ID, err)
		}
		return true
	}
	if err := e.m.StartTaskRunSegment(t.ID); err != nil {
		log.Printf("[runtime] task %s start segment failed: %v", t.ID, err)
	}
	// per-work child context so the planner's kill_work can stop just this work.
	workCtx, workCancel := context.WithCancelCause(ectx)
	e.registerWork(intent.ID, workCancel)
	// wrap the guard hooks so steer_work can inject a mid-run course-correction
	// for THIS intent (drained before the worker's next tool call).
	iid := intent.ID
	taskEmit := func(a db.Activity) {
		nid := iid
		a.NodeID, a.Worker = &nid, name
		emit(a)
	}
	label := fmt.Sprintf("%s · #%d", name, iid)
	workCtx = intercept.WithTaskContext(workCtx, t.ID, label, taskEmit)
	// nudges is intentionally built outside the model_error rerun loop: the upper limit of idling continuation is the total amount of "this intention".
	// You should not clear the quota and start over again when you rerun a round.
	hooks := steerHooks{
		inner:  t.Guard.Hooks(),
		drain:  func() (string, bool) { return e.drainSteer(iid) },
		nudges: &atomic.Int64{},
		limit:  e.emptyTurnNudgeLimit(),
		label:  label,
	}
	wTaskID, _ := strconv.ParseInt(t.ID, 10, 64)
	e.BeginLLMCall(t.ID)
	var reason harness.TerminalReason
	var wrote agent.WriteCounts
	var err error
	if hasChatMessage {
		reason, wrote, err = worker.ExecuteWithMessage(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding, requestID, message)
	} else {
		reason, wrote, err = worker.Execute(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding)
	}
	if err != nil && e.proxyFailure != nil && isProxyFailure(err) {
		e.proxyFailure(t.ID, err)
	}
	e.EndLLMCall(t.ID)
	// model_error end → rerun a few extra times (retry after backing off). Only if the intention is still the work, the task
	// Retry when it is not paused/terminated/cancelled [and has not entered the closing period]; otherwise, it will be processed by the corresponding branch (the closing period does not
	// Try again to avoid backing out and crowding out other workers' graceful closing windows).
	maxRetries, retryBackoff := e.modelErrorRetryPolicy()
	for attempt := 1; attempt <= maxRetries &&
		retryableWorkerModelError(reason, err) &&
		workCtx.Err() == nil && ectx.Err() == nil && !e.IsPaused(t.ID) && !e.isSettling(t.ID); attempt++ {
		log.Printf("[worker %s] task %s intent #%d model_error ends, retry after %v (%d/%d)",
			name, t.ID, intent.ID, retryBackoff, attempt, maxRetries)
		if sleepCtx(workCtx, retryBackoff) {
			break // Canceled (terminated/paused) during the retreat period → handed over to the branch below for processing
		}
		e.BeginLLMCall(t.ID)
		if hasChatMessage {
			reason, wrote, err = worker.ExecuteWithMessage(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding, requestID, message)
		} else {
			reason, wrote, err = worker.Execute(workCtx, name, wTaskID, e.m.assets, t.Store, intent, hooks, emit, e.m.enrich, t.NotifyFinding)
		}
		e.EndLLMCall(t.ID)
	}
	// Capture kill state before detachWork cancels workCtx. kill = this work's
	// ctx was cancelled (planner kill_work) while the TASK ctx kept running; a
	// pause cancels the task ctx (ectx) instead. Checking workCtx.Err() AFTER
	// unregister would always be true (unregister cancels it) → every completed
	// work would be wrongly marked stopped.
	workCause := context.Cause(workCtx)
	killed := workCtx.Err() != nil && ectx.Err() == nil
	action, completeWork := e.detachWork(intent.ID)
	// A caller may stop waiting and release its in-memory reservation before the
	// agent honors cancellation. The named context cause remains authoritative and
	// still settles the stopped run into a recoverable state.
	if action == "" {
		switch {
		case errors.Is(workCause, agent.AbortWorkPausedByUser):
			action = "pause"
		case errors.Is(workCause, agent.AbortWorkCancelledByUser):
			action = "cancel"
		}
	}
	var controlErr error
	defer func() { completeWork(controlErr) }()
	if action == "pause" {
		controlErr = transitionIntentState(t.Store, intent.ID, "running", "paused")
		if controlErr != nil {
			log.Printf("[worker %s] task %s Intent #%d Failed to drop the suspended state to the library: %v", name, t.ID, intent.ID, controlErr)
			return true
		}
		log.Printf("[worker %s] task %s intent #%d is paused", name, t.ID, intent.ID)
		e.touch(t.ID)
		return true
	}
	if action == "cancel" {
		// Park the stopped run in paused before handing cleanup to the API. If the
		// request disconnects after cancellation, the intent remains recoverable and
		// a later cancel can finish cleanup instead of leaving a phantom running row.
		controlErr = transitionIntentState(t.Store, intent.ID, "running", "paused")
		if controlErr != nil {
			log.Printf("[worker %s] task %s intent #%d failed to cancel fence drop: %v", name, t.ID, intent.ID, controlErr)
			return true
		}
		log.Printf("[worker %s] task %s intent #%d has been stopped, waiting to be cancelled.", name, t.ID, intent.ID)
		e.touch(t.ID)
		return true
	}
	// if a pause cancelled this run mid-flight, return the intent to the frontier
	// so it is re-claimed on resume — the worker will resume the prior LLM
	// conversation from its transcript instead of restarting from scratch.
	if ectx.Err() != nil && taskExecutionPaused(context.Cause(ectx)) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "open"); err != nil {
			log.Printf("[worker %s] task %s intent #%d task pause rollback failed: %v", name, t.ID, intent.ID, err)
		}
		return true
	}
	// The hard way to end the task after timeout is cancel (non-pause, non-kill) to cancel this run → classified as exhausted (finished),
	// Don't mislabel blocked. At this point the worker has usually written the results back during the settlement phase.
	if ectx.Err() != nil && e.isSettling(t.ID) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "exhausted"); err != nil {
			log.Printf("[worker %s] task %s Intent #%d Timeout ending status failed to be dropped: %v", name, t.ID, intent.ID, err)
		} else {
			_ = t.Store.SetIntentExhaustedReason(intent.ID, "task_settling")
		}
		log.Printf("[worker %s] task %s intention #%d is exhausted due to task timeout and writes back to %s", name, t.ID, intent.ID, wrote)
		e.touch(t.ID)
		return true
	}
	// The task has been completed (done via regular path) → cancelExec above canceled this run. The intended result is meaningless,
	// Mark stopped (not blocked), do not pollute the intent state of the completed task.
	if ectx.Err() != nil && isTerminalStatus(e.m.TaskStatus(t.ID)) {
		if err := transitionIntentState(t.Store, intent.ID, "running", "stopped"); err != nil {
			log.Printf("[worker %s] task %s Intent #%d Final state stop failed: %v", name, t.ID, intent.ID, err)
		}
		log.Printf("[worker %s] task %s intent #%d was canceled (stopped) because the task was completed", name, t.ID, intent.ID)
		e.touch(t.ID)
		return true
	}
	// killed by the planner: mark stopped (don't write back results, don't auto-reclaim).
	if killed {
		if err := transitionIntentState(t.Store, intent.ID, "running", "stopped"); err != nil {
			log.Printf("[worker %s] task %s intention #%d planner failed to stop the library: %v", name, t.ID, intent.ID, err)
		}
		log.Printf("[worker %s] task %s intent #%d was stopped (stopped)", name, t.ID, intent.ID)
		e.touch(t.ID)
		t.Notify()
		return true
	}
	if err != nil {
		log.Printf("[worker %s] intent %d: %v", name, intent.ID, err)
	}
	// Terminal diversion: hit the upper limit of steps ≠ completed. max_turns→exhausted (the planner knows this direction accordingly
	// Tried but not really finished, need to change the angle, rather than treating it as covered and skipping forever); error → blocked; normal → done.
	state := "done"
	exhaustReason := ""
	switch {
	case err != nil:
		state = "blocked"
	case reason == harness.ReasonMaxTurns:
		state = "exhausted"
		log.Printf("[worker %s] intent %d hits the upper limit of steps (exhausted), and writes back %s this time", name, intent.ID, wrote)
		exhaustReason = "max_turns"
	case reason == harness.ReasonTimeout:
		state = "exhausted"
		log.Printf("[worker %s] intent %d runs timed out (exhausted) and writes back %s after completion.", name, intent.ID, wrote)
		exhaustReason = "timeout"
	}
	if state == "blocked" && isTaskLLMChainExhausted(err) {
		_ = t.Store.SetIntentBlockedReason(intent.ID, db.IntentBlockedLLMQuota)
	} else {
		if stateErr := transitionIntentState(t.Store, intent.ID, "running", state); stateErr != nil {
			log.Printf("[worker %s] task %s Intent #%d Final state %s Failed to drop into library: %v", name, t.ID, intent.ID, state, stateErr)
		} else if exhaustReason != "" {
			_ = t.Store.SetIntentExhaustedReason(intent.ID, exhaustReason)
		}
	}
	log.Printf("[worker %s] task %s intent #%d ended: %s (write back %s)", name, t.ID, intent.ID, state, wrote)
	e.touch(t.ID)
	t.NotifyDone(intent.ID) // results changed the graph -> wake the planner (with the just-finished intent id)
	return true
}

// runDetachedIntent runs one paused intent OUTSIDE the worker pool in its own
// goroutine — the human-message path. It transitions the intent paused->running
// itself (never through 'open'), so the pool, which only claims 'open', can never
// race it; the "at most one run per intent" invariant still holds because winning
// the CAS is the sole entry and work[intentID] was cleared when the pause settled.
// Because it does not compete for a frontier slot, a user message continues the
// worker immediately even when all pool slots are busy (mirroring how the
// main-agent chat handler starts its run directly). The spawned goroutine owns one
// task-operation admission for the whole run and roots its context at ctx (pass the
// server root, never the HTTP request, so a disconnect cannot strand the run while
// task pause/delete/shutdown still stops it). Returns an error if the run could not
// be started; the intent is left untouched in that case.
func (e *Engine) runDetachedIntent(ctx context.Context, t *Task, intentID int64, requestID, message, agentMessage string) error {
	if !e.beginTaskOperation(t.ID) {
		return fmt.Errorf("task is being deleted")
	}
	release := true
	defer func() {
		if release {
			e.decInflight(t.ID)
		}
	}()
	node, err := t.Store.GetNode(intentID)
	if err != nil {
		return err
	}
	if node == nil || node.Kind != db.KindIntent {
		return fmt.Errorf("intent not found")
	}
	owner := node.Owner
	var worker *agent.Worker
	if value, ok := e.slotPlans.Load(t.ID); ok {
		if plan, ok := value.(map[string]int64); ok {
			if profileID, pinned := plan[owner]; pinned && profileID > 0 {
				if e.workerResolve == nil {
					return fmt.Errorf("The LLM configuration #%d to which the intent belongs is unavailable: pinned worker resolver unavailable", profileID)
				}
				worker, err = e.workerResolve(t, WorkerSlot{Name: owner, ProfileID: profileID})
				if err != nil || worker == nil {
					if err == nil {
						err = errors.New("worker resolver returned no worker")
					}
					return fmt.Errorf("The LLM configuration #%d to which the intent belongs is not available: %w", profileID, err)
				}
			}
		}
	}
	if worker == nil {
		_, worker = e.snapshotFor(t)
		if worker == nil {
			return fmt.Errorf("worker is not ready yet")
		}
	}
	changed, err := t.Store.CompareAndSetIntentState(intentID, "paused", "running")
	if err != nil {
		return err
	}
	if !changed {
		return fmt.Errorf("%w: Intent is no longer in paused state", db.ErrIntentStateConflict)
	}
	node.State, node.Owner = "running", "chat"
	// Record the human turn as a visible activity BEFORE the run starts, so it is
	// ordered ahead of any worker step and never appears without the run happening.
	// Keep the UI copy concise; ExecuteWithMessage writes the server-resolved
	// reference snapshot into the intent transcript as the LLM input.
	uid := intentID
	e.emitActivity(t, db.Activity{NodeID: &uid, Worker: "user", Kind: "user", Summary: message, Detail: message})
	release = false // ownership of the admission passes to the goroutine
	go func() {
		defer e.decInflight(t.ID)
		e.runIntent(ctx, t, "chat", worker, node, requestID, agentMessage)
	}()
	return nil
}

func taskExecutionPaused(cause error) bool {
	var abort *agent.AbortCause
	if !errors.As(cause, &abort) {
		return false
	}
	switch abort.Code {
	case "paused_by_schedule", "paused_by_user", "paused_by_orchestrator", "paused_by_proxy", "paused_on_reload", "paused_race_guard",
		"queued_for_admission", "llm_unavailable_queued", "task_deleted":
		return true
	default:
		return false
	}
}

func sleepCtx(ctx context.Context, d time.Duration) (done bool) {
	select {
	case <-ctx.Done():
		return true
	case <-time.After(d):
		return false
	}
}

func (e *Engine) claimNext(t *Task, name string) *db.Node {
	if t == nil || t.Store == nil {
		return nil
	}
	fr, _ := t.Store.Frontier(20)
	for _, in := range fr {
		if ok, _ := t.Store.ClaimIntent(in.ID, name); ok {
			return in
		}
	}
	return nil
}
