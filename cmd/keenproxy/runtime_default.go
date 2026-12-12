//go:build !keenproxy_micro

package main

import "github.com/ordo-systems/keen-proxy/internal/journal"

// configureRuntime applies variant-independent runtime defaults. The full and
// lite builds keep Go defaults; micro overrides this in runtime_micro.go.
func configureRuntime() {}

// microMemoryLimit is nil for the full and lite builds; daemon.New leaves
// their memory budget untouched. The micro build sets it in runtime_micro.go.
var microMemoryLimit *int64

// newJournals creates the daemon journals for this build. The default variant
// keeps the historical 5000/2000/3000-entry route/audit/system journals with
// multi-megabyte files.
func newJournals(dir string) journal.Set {
	return journal.NewSet(dir)
}
