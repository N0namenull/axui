package daemon

import (
	"slices"
	"strings"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/configstore"
	"github.com/ordo-systems/keen-proxy/internal/model"
)

// startRecoveryDaemon saves cfg as an earlier release would have and starts
// the daemon from it.
func startRecoveryDaemon(t *testing.T, cfg *model.Config) (*Daemon, <-chan struct{}, string) {
	t.Helper()
	holdMemoryLimit(t)
	path := writeSavedConfig(t, cfg)
	d := newMemoryDaemon(t, path, &recoveryFirewall{jumps: make(map[[3]string]bool), chains: make(map[[2]string]bool)})
	t.Cleanup(d.shutdown)
	d.mu.Lock()
	blocked, err := d.startLocked(t.Context(), d.applyLocked)
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("startup failed: %v", err)
	}
	return d, blocked, path
}

func TestLegacyWireGuardRequiresExplicitRecovery(t *testing.T) {
	cfg := quietConfig(t)
	const key = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="
	cfg.Connections = []model.Connection{{
		ID: "old-vpn", Type: model.ConnWireGuard, WireGuard: &model.WireGuard{
			PrivateKey: key, Address: []string{"192.0.2.3/32"},
			Peer: model.WGPeer{Endpoint: "192.0.2.10:51820", PublicKey: key},
		},
	}}
	d, blocked, _ := startRecoveryDaemon(t, cfg)
	if blocked == nil || d.Status(t.Context()).Firewall {
		t.Fatal("legacy profile activated interception")
	}
	if err := d.RetrySavedTProxy(t.Context()); err == nil || d.Status(t.Context()).Firewall {
		t.Fatalf("retry activated an incompatible saved profile: %v", err)
	}
	corrected := d.Config()
	corrected.Connections[0] = model.Connection{ID: "old-vpn", Type: model.ConnLink, Link: linkA}
	if err := d.Apply(t.Context(), corrected); err != nil {
		t.Fatalf("could not recover using a VLESS draft: %v", err)
	}
	if !d.Status(t.Context()).Firewall {
		t.Fatal("validated VLESS draft left interception inactive")
	}
}

// A secondary DNS upstream saved with port 0 must keep loading without being
// dropped or replaced, so DNS is not silently rerouted. Apply names the field
// until the user removes or corrects it.
func TestSavedDNSUpstreamPortZeroKeepsRoutingAndRejectsApply(t *testing.T) {
	cfg := quietConfig(t)
	cfg.DNS.Upstreams = []string{"1.1.1.1", "udp://192.0.2.53:0"}
	d, blocked, path := startRecoveryDaemon(t, cfg)
	if blocked != nil || !d.Status(t.Context()).Firewall {
		t.Fatal("an unused port-0 DNS upstream blocked startup")
	}
	if got := d.Config().DNS.Upstreams; !slices.Equal(got, cfg.DNS.Upstreams) {
		t.Fatalf("saved DNS upstreams changed at startup: %v", got)
	}
	if err := d.Apply(t.Context(), d.Config()); err == nil || !strings.Contains(err.Error(), "dns.upstreams[1]: port must be") {
		t.Fatalf("Apply accepted the port-0 upstream: %v", err)
	}
	corrected := d.Config()
	corrected.DNS.Upstreams = []string{"1.1.1.1", "udp://192.0.2.53:53"}
	if err := d.Apply(t.Context(), corrected); err != nil {
		t.Fatalf("could not apply the corrected upstream: %v", err)
	}
	saved, err := configstore.Load(path)
	if err != nil || !slices.Equal(saved.DNS.Upstreams, corrected.DNS.Upstreams) {
		t.Fatalf("corrected upstreams did not persist: %v %v", saved, err)
	}
}
