package server

import (
	"testing"

	pgdb "github.com/Autumn-27/artex/db"
)

func TestDefaultWorkersFromEnv(t *testing.T) {
	t.Setenv("ARTEX_DEFAULT_WORKERS", "")
	if got := defaultWorkersFromEnv(); got != defaultWorkers {
		t.Fatalf("empty env = %d, want %d", got, defaultWorkers)
	}

	t.Setenv("ARTEX_DEFAULT_WORKERS", "8")
	if got := defaultWorkersFromEnv(); got != 8 {
		t.Fatalf("env=8 got %d, want 8", got)
	}

	t.Setenv("ARTEX_DEFAULT_WORKERS", "999")
	if got := defaultWorkersFromEnv(); got != pgdb.MaxTaskWorkerCount {
		t.Fatalf("env=999 got %d, want MaxTaskWorkerCount (%d)", got, pgdb.MaxTaskWorkerCount)
	}

	t.Setenv("ARTEX_DEFAULT_WORKERS", "invalid")
	if got := defaultWorkersFromEnv(); got != defaultWorkers {
		t.Fatalf("invalid env got %d, want %d", got, defaultWorkers)
	}

	var nilMgr *Manager
	t.Setenv("ARTEX_DEFAULT_WORKERS", "6")
	if got := nilMgr.Workers(); got != 6 {
		t.Fatalf("nil Manager Workers() = %d, want 6", got)
	}
}

func TestDefaultConcurrencyFromEnv(t *testing.T) {
	var nilMgr *Manager

	t.Setenv("ARTEX_TASK_CONCURRENCY_ENABLED", "")
	t.Setenv("ARTEX_TASK_CONCURRENCY_LIMIT", "")
	if on, lim := nilMgr.ConcurrencyLimit(); on || lim != 0 {
		t.Fatalf("unset env = (%v, %d), want (false, 0)", on, lim)
	}

	t.Setenv("ARTEX_TASK_CONCURRENCY_ENABLED", "true")
	t.Setenv("ARTEX_TASK_CONCURRENCY_LIMIT", "12")
	if on, lim := nilMgr.ConcurrencyLimit(); !on || lim != 12 {
		t.Fatalf("enabled env = (%v, %d), want (true, 12)", on, lim)
	}

	t.Setenv("ARTEX_TASK_CONCURRENCY_ENABLED", "1")
	t.Setenv("ARTEX_TASK_CONCURRENCY_LIMIT", "0")
	if on, lim := nilMgr.ConcurrencyLimit(); !on || lim != defaultConcurrencyLimit {
		t.Fatalf("limit=0 fallback = (%v, %d), want (true, %d)", on, lim, defaultConcurrencyLimit)
	}
}
