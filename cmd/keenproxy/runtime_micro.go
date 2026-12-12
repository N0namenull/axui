//go:build keenproxy_micro

package main

import (
	"os"
	"runtime"
	"runtime/debug"

	"github.com/ordo-systems/keen-proxy/internal/journal"
)

// configureRuntime installs the micro runtime defaults for a 128 MiB router.
// Explicit GOMEMLIMIT, GOGC, and GOMAXPROCS environment values are respected;
// the production defaults are a 48 MiB soft GC budget, 20 GC percent, and at
// most two Ps. The hard 64 MiB RSS/VmHWM gate is certified separately.
func configureRuntime() {
	if _, ok := os.LookupEnv("GOMEMLIMIT"); !ok {
		debug.SetMemoryLimit(48 << 20)
	}
	if _, ok := os.LookupEnv("GOGC"); !ok {
		debug.SetGCPercent(20)
	}
	if _, ok := os.LookupEnv("GOMAXPROCS"); !ok {
		runtime.GOMAXPROCS(min(2, runtime.GOMAXPROCS(0)))
	}
}

// newJournals creates bounded journals for micro. Routes stay memory-only with
// 256 entries; Audit and System keep small 256 KiB files so Entware retains
// diagnostics when stderr is redirected, without multi-megabyte route logs.
func newJournals(dir string) journal.Set {
	file := func(name string) string {
		if dir == "" {
			return ""
		}
		return dir + "/" + name + ".jsonl"
	}
	set := journal.Set{
		journal.Routes: journal.New(journal.Options{Memory: 256}),
		journal.Audit:  journal.New(journal.Options{Memory: 128, File: file("audit"), MaxBytes: 256 << 10}),
		journal.System: journal.New(journal.Options{Memory: 256, File: file("system"), MaxBytes: 256 << 10, Dedup: true}),
	}
	journal.LinkSystem(set)
	return set
}
