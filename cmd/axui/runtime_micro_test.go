package main

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/n0namenull/axui/internal/journal"
)

// Read the runtime settings in a subprocess because SetGCPercent(-1) disables GC.
func memoryLimit() int64 { return debug.SetMemoryLimit(-1) }

func gcPercent() int { return debug.SetGCPercent(-1) }

func maxProcs() int { return runtime.GOMAXPROCS(0) }

// TestMicroRuntime subprocess entry: configureRuntime, then print the memory
// limit, GC percent, and GOMAXPROCS that are actually in effect. The parent
// does not set AXUI_RUNTIME_REPORT, so this is a no-op there.
func TestMicroRuntime(t *testing.T) {
	if os.Getenv("AXUI_RUNTIME_REPORT") != "1" {
		return
	}
	configureRuntime()
	fmt.Printf("%d %d %d\n", memoryLimit(), gcPercent(), maxProcs())
	os.Exit(0)
}

// runRuntimeReport launches a clean helper subprocess with the given extra
// environment and returns the "limit gc procs" line configureRuntime left in
// effect. GOMEMLIMIT, GOGC, and GOMAXPROCS are cleared from the base so the
// report reflects configureRuntime alone unless the caller overrides them.
func runRuntimeReport(t *testing.T, extraEnv ...string) (int64, int, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestMicroRuntime$")
	cmd.Env = append([]string{"AXUI_RUNTIME_REPORT=1"}, extraEnv...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("runtime helper failed: %v; output %q", err, out)
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) != 3 {
		t.Fatalf("runtime helper output %q is not three integers", out)
	}
	var limit, gc, procs int64
	if _, err := fmt.Sscanf(strings.Join(fields, " "), "%d %d %d", &limit, &gc, &procs); err != nil {
		t.Fatalf("runtime helper output %q: %v", out, err)
	}
	return limit, int(gc), int(procs)
}

// TestMicroRuntimeDefaults pins the production micro runtime defaults:
// 48 MiB soft GC budget, 20 GC percent, and at most two Ps, without any
// environment overrides.
func TestMicroRuntimeDefaults(t *testing.T) {
	limit, gc, procs := runRuntimeReport(t)
	if limit != 48<<20 {
		t.Errorf("memory limit = %d, want %d", limit, 48<<20)
	}
	if gc != 20 {
		t.Errorf("GC percent = %d, want 20", gc)
	}
	if procs > 2 {
		t.Errorf("GOMAXPROCS = %d, want at most 2", procs)
	}
}

// TestMicroRuntimeEnvironmentOverrides proves explicit environment values win
// over the production defaults.
func TestMicroRuntimeEnvironmentOverrides(t *testing.T) {
	limit, gc, procs := runRuntimeReport(t, "GOMEMLIMIT=16MiB", "GOGC=5", "GOMAXPROCS=1")
	if limit != 16<<20 {
		t.Errorf("memory limit = %d, want %d", limit, 16<<20)
	}
	if gc != 5 {
		t.Errorf("GC percent = %d, want 5", gc)
	}
	if procs != 1 {
		t.Errorf("GOMAXPROCS = %d, want 1", procs)
	}
}

// TestMicroJournals pins the bounded journal contract: 256 memory-only route
// entries, 128 audit entries with a 256 KiB file, and 256 deduplicated system
// entries with a 256 KiB file. File-backed journals batch writes so steady
// traffic does not hit flash.
func TestMicroJournals(t *testing.T) {
	set := journal.NewSet(t.TempDir())
	for kind, j := range set {
		if j.Options().MemoryBytes > 256<<10 {
			t.Errorf("%s journal exceeded Micro memory budget", kind)
		}
	}
	if got := set[journal.Routes].Options(); got.Memory != 256 || got.File != "" {
		t.Errorf("routes journal = %+v, want 256 memory-only", got)
	}
	if got := set[journal.Audit].Options(); got.Memory != 128 || got.MaxBytes != 256<<10 || got.File == "" {
		t.Errorf("audit journal = %+v, want 128 entries and a 256 KiB file", got)
	}
	if got := set[journal.Audit].Options(); got.FlushInterval <= 0 || got.FlushBytes <= 0 {
		t.Errorf("audit journal = %+v, want batched buffered writes", got)
	}
	if got := set[journal.System].Options(); got.Memory != 256 || got.MaxBytes != 256<<10 || got.File == "" || !got.Dedup {
		t.Errorf("system journal = %+v, want 256 deduplicated entries and a 256 KiB file", got)
	}
	if got := set[journal.System].Options(); got.FlushInterval <= 0 || got.FlushBytes <= 0 || !got.FlushOnError {
		t.Errorf("system journal = %+v, want batched writes with ERROR fast flush", got)
	}
}
