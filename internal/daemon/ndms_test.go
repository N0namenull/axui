package daemon

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/devices"
	"github.com/ordo-systems/keen-proxy/internal/model"
)

func TestNDMSValidCatalogWithoutAcceptedOverlay(t *testing.T) {
	cfg := quietConfig(t)
	cfg.NDMSPolicy = "Gone"
	d := newMemoryDaemon(t, "", nil)
	t.Cleanup(d.shutdown)
	d.cfg = cfg
	d.ndms.observe(ndmsSnapshot{
		policies: []NDMSPolicy{{ID: "Policy1", Name: "Other"}},
		hosts:    map[string]string{"02:00:00:00:00:01": "Policy1"},
	}, "")
	status := d.NDMSPolicy()
	if status.State != "stale" || status.Reason != ndmsMissing {
		t.Fatalf("status = %+v, want stale/%s", status, ndmsMissing)
	}
	if !slices.Equal(status.Policies, []NDMSPolicy{{ID: "Policy1", Name: "Other"}}) {
		t.Fatalf("catalog = %+v", status.Policies)
	}
	if got, changed := d.ndms.candidate(cfg); len(got.profiles) != 0 || changed {
		t.Fatalf("a missing selection must not inherit another overlay: %+v", got)
	}
}

// TestDevicesPinnedIdentityKeepsNDMSPolicyOnAmbiguousBindings checks that
// Devices reports the same learned-MAC safety the compiler applies: a pinned
// identity row keeps the NDMS policy, an unpinned learned one falls back.
func TestDevicesPinnedIdentityKeepsNDMSPolicyOnAmbiguousBindings(t *testing.T) {
	const arp = `IP address HW type Flags HW address Mask Device
192.0.2.10 0x1 0x2 02:00:00:00:00:01 * br0
192.0.2.10 0x1 0x2 02:00:00:00:00:02 * br1
192.0.2.20 0x1 0x2 02:00:00:00:00:03 * br0
192.0.2.20 0x1 0x2 02:00:00:00:00:03 * br1
`
	cfg := &model.Config{
		LAN:        model.LAN{Interface: "br0", AdditionalInterfaces: []string{"br1"}},
		NDMSPolicy: "Policy0",
		Clients: []model.Client{
			{Name: "Pinned", MAC: "02:00:00:00:00:01", IP: "192.0.2.10"},
			{Name: "Named", MAC: "02:00:00:00:00:03"},
		},
	}
	cfg.Defaults()
	d := newMemoryDaemon(t, "", nil)
	t.Cleanup(d.shutdown)
	d.cfg = cfg
	d.neighbors = devices.ParseARP(strings.NewReader(arp), cfg.LAN.IngressInterfaces(), true)
	d.ndms.accepted = ndmsRouting{profiles: map[string]bool{"Policy0": true}, members: map[string]string{
		"02:00:00:00:00:01": "Policy0",
		"02:00:00:00:00:02": "Policy0",
		"02:00:00:00:00:03": "Policy0",
	}}
	got := map[string]Device{}
	for _, dev := range d.Devices() {
		got[dev.MAC] = dev
	}
	if dev := got["02:00:00:00:00:01"]; dev.RoutingSource != "ndms" || dev.Mode != model.ModeSplit || dev.Client != "Pinned" {
		t.Fatalf("pinned identity should keep NDMS Split despite the conflict: %+v", dev)
	}
	if dev := got["02:00:00:00:00:02"]; dev.RoutingSource != "network" || dev.Mode != model.ModeInherit {
		t.Fatalf("learned NDMS Split must stay suppressed on a conflict: %+v", dev)
	}
	if dev := got["02:00:00:00:00:03"]; dev.RoutingSource != "ndms" || dev.Mode != model.ModeSplit || dev.Client != "Named" {
		t.Fatalf("named identity should follow NDMS: %+v", dev)
	}
}

// TestDevicesProjectPinnedNDMSPolicyWithoutNeighbor guards the panel contract:
// the compiler applies the accepted overlay to a pinned address without ARP, so
// Devices must report that policy too. The projection is explicitly offline and
// must not duplicate an observed row or invent a discovered hostname.
func TestDevicesProjectPinnedNDMSPolicyWithoutNeighbor(t *testing.T) {
	const (
		splitMAC   = "02:00:00:00:00:01"
		offMAC     = "02:00:00:00:00:02"
		seenMAC    = "02:00:00:00:00:03"
		manualMAC  = "02:00:00:00:00:04"
		unknownMAC = "02:00:00:00:00:05"
		seenIP     = "192.0.2.30"
	)
	arp := "IP address HW type Flags HW address Mask Device\n" +
		seenIP + " 0x1 0x2 " + seenMAC + " * br0\n"
	cfg := &model.Config{
		LAN:        model.LAN{Interface: "br0"},
		NDMSPolicy: "Policy0",
		Clients: []model.Client{
			{Name: "Split", MAC: splitMAC, IP: "192.0.2.10"},
			{Name: "Off", MAC: offMAC, IP: "192.0.2.11"},
			{Name: "Seen", MAC: seenMAC, IP: seenIP},
			{Name: "Manual", MAC: manualMAC, IP: "192.0.2.12", Mode: model.ModeFull, Target: model.TargetDirect},
			{Name: "Unknown", MAC: unknownMAC, IP: "192.0.2.13"},
		},
	}
	cfg.Defaults()
	d := newMemoryDaemon(t, "", nil)
	t.Cleanup(d.shutdown)
	d.cfg = cfg
	d.neighbors = devices.ParseARP(strings.NewReader(arp), cfg.LAN.IngressInterfaces(), false)
	d.ndms.accepted = ndmsRouting{profiles: map[string]bool{"Policy0": true}, members: map[string]string{
		splitMAC:  "Policy0",
		offMAC:    "",
		seenMAC:   "Policy0",
		manualMAC: "Policy0",
	}}

	got := map[string][]Device{}
	for _, dev := range d.Devices() {
		got[dev.MAC] = append(got[dev.MAC], dev)
	}
	for _, mac := range []string{splitMAC, offMAC, seenMAC} {
		if len(got[mac]) != 1 {
			t.Fatalf("%s rows = %+v, want exactly one", mac, got[mac])
		}
	}
	split := got[splitMAC][0]
	if split.IP != "192.0.2.10" || split.Client != "Split" || split.Mode != model.ModeSplit || split.RoutingSource != "ndms" ||
		split.Online == nil || *split.Online || split.Hostname != "" {
		t.Fatalf("pinned Split projection = %+v", split)
	}
	raw, err := json.Marshal(split)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"online":false`)) || !bytes.Contains(raw, []byte(`"ip":"192.0.2.10"`)) {
		t.Fatalf("pinned projection JSON = %s", raw)
	}
	off := got[offMAC][0]
	if off.IP != "192.0.2.11" || off.Mode != model.ModeOff || off.RoutingSource != "ndms" || off.Online == nil || *off.Online {
		t.Fatalf("pinned Off projection = %+v", off)
	}
	seen := got[seenMAC][0]
	if seen.Online != nil || seen.IP != seenIP || seen.Mode != model.ModeSplit || seen.RoutingSource != "ndms" {
		t.Fatalf("observed row must keep discovery semantics: %+v", seen)
	}
	raw, err = json.Marshal(seen)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(`"online"`)) {
		t.Fatalf("observed row must omit online: %s", raw)
	}
	if _, ok := got[manualMAC]; ok {
		t.Fatalf("explicit override must not gain a synthetic row: %+v", got[manualMAC])
	}
	if _, ok := got[unknownMAC]; ok {
		t.Fatalf("MAC outside the accepted overlay must not gain a synthetic row: %+v", got[unknownMAC])
	}
}
