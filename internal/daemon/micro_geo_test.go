package daemon

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/configstore"
	"github.com/ordo-systems/keen-proxy/internal/microgeo"
	"github.com/ordo-systems/keen-proxy/internal/model"
)

func TestMicroGeoActivationAndRefresh(t *testing.T) {
	holdMemoryLimit(t)
	cfg := quietConfig(t)
	path := writeSavedConfig(t, cfg)
	d := newMemoryDaemon(t, path, &gateRunner{})
	t.Cleanup(d.shutdown)
	stage := func(domain string) string {
		t.Helper()
		// A GeoSiteList with one category and one suffix record. Each field
		// has a one-byte length for these fixture names.
		entry := append([]byte{10, 4, 't', 'e', 's', 't', 18, byte(len(domain) + 4), 8, 2, 18, byte(len(domain))}, domain...)
		raw := append([]byte{10, byte(len(entry))}, entry...)
		digest, err := d.StageGeoSnapshot(t.Context(), "site", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	old, updated := stage("old.example"), stage("new.example")
	cfg.MicroGeo = &model.MicroGeo{Site: old}
	cfg.Groups = []model.Group{{Name: "GeoSite block", Target: model.TargetBlock, GeoSiteTags: []string{"test"}}}
	if err := configstore.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	blocked, err := d.startLocked(t.Context(), d.applyLocked)
	d.mu.Unlock()
	if err != nil || blocked != nil || !d.Status(t.Context()).Firewall {
		t.Fatalf("cold activation did not install interception: %v", err)
	}
	assertActive := func(digest, domain string) {
		t.Helper()
		saved, err := configstore.Load(path)
		if err != nil || saved.MicroGeo == nil || saved.MicroGeo.Site != digest ||
			!d.Status(t.Context()).Firewall || !slices.Equal(d.activeGeo.rules.Sites["test"].Suffix, []string{domain}) {
			t.Fatalf("snapshot %q not active and saved: %v", digest, err)
		}
	}
	assertActive(old, "old.example")
	draft := d.Config()
	draft.MicroGeo.Site = strings.Repeat("a", 64)
	if err := d.Apply(t.Context(), draft); !errors.Is(err, microgeo.ErrSnapshot) {
		t.Fatalf("missing refresh must be rejected before activation: %v", err)
	}
	assertActive(old, "old.example")
	draft.MicroGeo.Site = updated
	if err := d.Apply(t.Context(), draft); err != nil {
		t.Fatal(err)
	}
	assertActive(updated, "new.example")
	draft = d.Config()
	draft.MicroGeo, draft.Groups = nil, nil
	if err := d.Apply(t.Context(), draft); err != nil {
		t.Fatal(err)
	}
	if d.activeGeo.rules != nil || !d.Status(t.Context()).Firewall {
		t.Fatal("disabling Geo must release its expansion without stopping interception")
	}
}
