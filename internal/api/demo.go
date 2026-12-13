package api

import (
	"context"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/ordo-systems/keen-proxy/internal/daemon"
	"github.com/ordo-systems/keen-proxy/internal/journal"
	"github.com/ordo-systems/keen-proxy/internal/model"
	"github.com/ordo-systems/keen-proxy/internal/stats"
)

// Demo implements the Micro daemon API for offline UI development. Configuration
// is validated and stored in memory without applying network changes.
type Demo struct {
	mu       sync.Mutex
	cfg      *model.Config
	started  time.Time
	journals journal.Set
	stats    *stats.Tracker
}

func NewDemo(cfg *model.Config) *Demo {
	return &Demo{cfg: cfg.Clone(), started: time.Now(), journals: journal.NewSet(""), stats: stats.NewTracker()}
}

func (d *Demo) Config() *model.Config {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg.Clone()
}

func (d *Demo) Apply(ctx context.Context, cfg *model.Config) error {
	cfg.Defaults()
	if err := cfg.ValidateDraft(); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := daemon.CheckPanelAccess(ctx, d.cfg, cfg); err != nil {
		return err
	}
	d.cfg = cfg.Clone()
	return nil
}

func (d *Demo) NoTokenFrom() []netip.Prefix {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg.API.NoTokenPrefixes()
}

func (d *Demo) Status(context.Context) daemon.Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	st := daemon.Status{
		Started: d.started, Mode: string(d.cfg.Intercept.Mode), Connections: len(d.cfg.Connections),
		Groups: len(d.cfg.Groups), Clients: len(d.cfg.Clients), OnlineDevices: len(d.cfg.Clients),
		DNS: d.cfg.DNS.Listen, Firewall: true, ConfigRevision: d.cfg.Revision,
	}
	for _, group := range d.cfg.Groups {
		st.Entries += len(group.Entries)
	}
	return st
}

func (d *Demo) Devices() []daemon.Device {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]daemon.Device, 0, len(d.cfg.Clients))
	for _, client := range d.cfg.Clients {
		out = append(out, daemon.Device{MAC: strings.ToLower(client.MAC), Client: client.Name, Mode: client.Mode})
	}
	return out
}

func (d *Demo) Stats(withSeries bool) stats.Snapshot { return d.stats.Snapshot(withSeries) }

func (d *Demo) Journal(kind journal.Kind) *journal.Journal { return d.journals[kind] }
