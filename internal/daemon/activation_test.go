package daemon

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/ordo-systems/keen-proxy/internal/domaincache"
	"github.com/ordo-systems/keen-proxy/internal/model"
)

func TestDisabledDomainsLeaveCacheRefreshAndConflicts(t *testing.T) {
	now := time.Now()
	cfg := &model.Config{Groups: []model.Group{
		{Name: "off", Target: "direct", Entries: []string{"off.example"}, DisabledEntries: []string{"OFF.EXAMPLE"}},
		{Name: "active", Target: "direct", Entries: []string{"active.example"}},
	}}
	records := []domaincache.Record{{Name: "off.example", ObservedAt: now}, {Name: "www.off.example", ObservedAt: now}, {Name: "www.active.example", ObservedAt: now}}
	if got := refreshDomainNames(cfg, records, now); !slices.Equal(got, []string{"active.example", "www.active.example"}) {
		t.Fatalf("refresh = %v", got)
	}
	d := New(Options{})
	d.live.Store(cfg)
	if _, err := d.RefreshDomains(context.Background(), []string{"off.example"}, false); err == nil {
		t.Fatal("inactive domain accepted for live refresh")
	}
	if got := domainConflicts(cfg, records); len(got) != 0 {
		t.Fatalf("inactive conflicts = %v", got)
	}
}
