package daemon

import (
	"strings"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/configstore"
	"github.com/ordo-systems/keen-proxy/internal/model"
	"github.com/ordo-systems/keen-proxy/internal/netfilter"
)

func TestSavedLinkWithMalformedQueryLeavesManagementAvailable(t *testing.T) {
	const malformed = "vless://11111111-2222-3333-4444-555555555555@203.0.113.10:443?security=tls&sni=secret;a"
	holdMemoryLimit(t)
	cfg := quietConfig(t)
	cfg.Connections = []model.Connection{{ID: "saved", Type: model.ConnLink, Link: malformed}}
	path := writeSavedConfig(t, cfg)
	stale := [3]string{"nat", "PREROUTING", netfilter.ChainTCP}
	runner := &recoveryFirewall{
		jumps: map[[3]string]bool{stale: true}, chains: make(map[[2]string]bool),
	}
	d := newMemoryDaemon(t, path, runner)
	t.Cleanup(d.shutdown)
	d.mu.Lock()
	blocked, err := d.startLocked(t.Context(), d.applyLocked)
	d.mu.Unlock()
	if err != nil || blocked == nil || runner.jumps[stale] || d.Status(t.Context()).Firewall {
		t.Fatalf("invalid saved link did not enter management-only mode with interception detached: %v", err)
	}
	if reason := lastAudit(t, d, "Start keenProxy without interception"); !strings.Contains(reason, "validate variant configuration") || strings.Contains(reason, "secret;a") {
		t.Fatalf("management-only audit must explain the rejection without exposing the query: %q", reason)
	}
	draft := d.Config()
	draft.Connections[0].Link = linkA
	if err := d.Apply(t.Context(), draft); err != nil {
		t.Fatalf("could not recover by correcting the link: %v", err)
	}
	select {
	case <-blocked:
	default:
		t.Fatal("successful Apply did not release management-only startup")
	}
	if !d.Status(t.Context()).Firewall {
		t.Fatal("recovery did not activate interception")
	}
	saved, err := configstore.Load(path)
	if err != nil || saved.Connections[0].Link != linkA {
		t.Fatalf("corrected configuration did not persist: %v", err)
	}
}
