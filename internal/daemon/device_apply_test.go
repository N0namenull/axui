package daemon

import (
	"os"
	"strings"
	"testing"
)

// TestObserveNeighborsDistinguishesFailureFromEmpty verifies that a failed or
// truncated ARP scan never yields a partial snapshot, while a readable empty
// table does. Apply relies on this distinction before installing MAC-only Off
// exclusions.
func TestObserveNeighborsDistinguishesFailureFromEmpty(t *testing.T) {
	holdMemoryLimit(t)
	const (
		mac    = "02:00:00:00:00:01"
		header = "IP address HW type Flags HW address Mask Device\n"
		row    = "192.0.2.10 0x1 0x2 " + mac + " * lan0\n"
	)
	overlen := "192.0.2.11 0x1 0x2 " + mac + " * " + strings.Repeat("x", 128<<10) + "\n"
	d := newMemoryDaemon(t, "", nil)
	t.Cleanup(d.shutdown)
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(d.opt.ARPPath, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ingress := []string{"lan0"}

	write(header + row)
	got, err := d.observeNeighbors(ingress, false)
	if err != nil {
		t.Fatalf("readable table: %v", err)
	}
	if got.Unique[mac].IP.String() != "192.0.2.10" || len(got.Aliases) != 0 {
		t.Fatalf("snapshot = %+v", got)
	}
	if fallback := d.readNeighbors(ingress, false); len(fallback.Unique) != 1 {
		t.Fatalf("readNeighbors snapshot = %+v", fallback)
	}

	write(header + row + overlen)
	got, err = d.observeNeighbors(ingress, false)
	if err == nil {
		t.Fatal("oversized row accepted as a complete snapshot")
	}
	if len(got.Unique) != 0 {
		t.Fatalf("partial snapshot on scan failure: %+v", got)
	}
	if fallback := d.readNeighbors(ingress, false); len(fallback.Unique) != 0 {
		t.Fatalf("readNeighbors reused stale rows after scan failure: %+v", fallback)
	}

	write(header)
	got, err = d.observeNeighbors(ingress, false)
	if err != nil {
		t.Fatalf("readable empty table: %v", err)
	}
	if len(got.Unique) != 0 || len(got.Aliases) != 0 {
		t.Fatalf("empty snapshot = %+v", got)
	}
	if fallback := d.readNeighbors(ingress, false); len(fallback.Unique) != 0 {
		t.Fatalf("readNeighbors on empty table = %+v", fallback)
	}
}

// TestReadNeighborsEmptySnapshotExcludesClients keeps the historical contract:
// an unavailable ARP table excludes clients without a static IP instead of
// intercepting unverified addresses.
func TestReadNeighborsEmptySnapshotExcludesClients(t *testing.T) {
	holdMemoryLimit(t)
	d := newMemoryDaemon(t, "", nil)
	t.Cleanup(d.shutdown)
	neighbors := d.readNeighbors([]string{"lan0"}, false)
	if neighbors.Unique == nil || len(neighbors.Unique) != 0 {
		t.Fatalf("unavailable ARP = %+v, want an initialized empty snapshot", neighbors)
	}
}
