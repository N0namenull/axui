//go:build keenproxy_micro

package main

import (
	"os"
	"runtime"
	"runtime/debug"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/journal"
)

// memoryLimit, gcPercent, and maxProcs read back the runtime state installed
// by configureRuntime; the test binary uses the same process.
func memoryLimit() int64 { return debug.SetMemoryLimit(-1) }

func gcPercent() int { return debug.SetGCPercent(-1) }

func maxProcs() int { return runtime.GOMAXPROCS(0) }

// TestMicroRuntimeDefaults pins the production micro runtime defaults:
// 48 MiB soft GC budget, 20 GC percent, and at most two Ps, without any
// environment overrides.
func TestMicroRuntimeDefaults(t *testing.T) {
	for _, key := range []string{"GOMEMLIMIT", "GOGC", "GOMAXPROCS"} {
		if value, ok := os.LookupEnv(key); ok {
			t.Skipf("%s=%s overrides the production defaults", key, value)
		}
	}
	prevLimit, prevGC, prevProcs := memoryLimit(), gcPercent(), maxProcs()
	t.Cleanup(func() {
		debug.SetMemoryLimit(prevLimit)
		debug.SetGCPercent(prevGC)
		runtime.GOMAXPROCS(prevProcs)
	})
	configureRuntime()
	if got := memoryLimit(); got != 48<<20 {
		t.Errorf("memory limit = %d, want %d", got, 48<<20)
	}
	if got := gcPercent(); got != 20 {
		t.Errorf("GC percent = %d, want 20", got)
	}
	if got := maxProcs(); got > 2 {
		t.Errorf("GOMAXPROCS = %d, want at most 2", got)
	}
}

// TestMicroRuntimeEnvironmentOverrides proves explicit environment values win
// over the production defaults.
func TestMicroRuntimeEnvironmentOverrides(t *testing.T) {
	prevLimit, prevGC, prevProcs := memoryLimit(), gcPercent(), maxProcs()
	t.Cleanup(func() {
		debug.SetMemoryLimit(prevLimit)
		debug.SetGCPercent(prevGC)
		runtime.GOMAXPROCS(prevProcs)
	})
	t.Setenv("GOMEMLIMIT", "16MiB")
	t.Setenv("GOGC", "5")
	t.Setenv("GOMAXPROCS", "1")
	configureRuntime()
	if got := memoryLimit(); got != 16<<20 {
		t.Errorf("memory limit = %d, want 16MiB", got)
	}
	if got := gcPercent(); got != 5 {
		t.Errorf("GC percent = %d, want 5", got)
	}
	if got := maxProcs(); got != 1 {
		t.Errorf("GOMAXPROCS = %d, want 1", got)
	}
}

// TestMicroJournals pins the bounded journal contract: 256 memory-only route
// entries, 128 audit entries with a 256 KiB file, and 256 deduplicated system
// entries with a 256 KiB file.
func TestMicroJournals(t *testing.T) {
	set := newJournals(t.TempDir())
	if set[journal.Routes].Options().Memory != 256 || set[journal.Routes].Options().File != "" {
		t.Errorf("routes journal = %+v, want 256 memory-only", set[journal.Routes].Options())
	}
	if got := set[journal.Audit].Options(); got.Memory != 128 || got.MaxBytes != 256<<10 || got.File == "" {
		t.Errorf("audit journal = %+v, want 128 entries and a 256 KiB file", got)
	}
	if got := set[journal.System].Options(); got.Memory != 256 || got.MaxBytes != 256<<10 || got.File == "" || !got.Dedup {
		t.Errorf("system journal = %+v, want 256 deduplicated entries and a 256 KiB file", got)
	}
}