package main

import (
	"os"
	"runtime"
	"runtime/debug"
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
