package daemon

import (
	"context"
	"io"

	"github.com/ordo-systems/keen-proxy/internal/microgeo"
	"github.com/ordo-systems/keen-proxy/internal/model"
)

// preparedGeo holds the immutable expansion used by an activation transaction.
// Keep the previous expansion until the new firewall and core both succeed.
type preparedGeo struct {
	cfg   *model.Config
	rules *microgeo.Rules
}

// StageGeoSnapshot accepts a private upload without applying any configuration.
func (d *Daemon) StageGeoSnapshot(ctx context.Context, kind string, src io.Reader) (string, error) {
	d.geoInputMu.Lock()
	defer d.geoInputMu.Unlock()
	return microgeo.Stage(ctx, d.opt.ConfigPath, kind, src)
}

// ValidateGeo checks selected revisions without changing the active rules.
// Serialize with Apply so simultaneous requests cannot multiply the import peak.
func (d *Daemon) ValidateGeo(ctx context.Context, cfg *model.Config) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := microgeo.Load(ctx, d.opt.ConfigPath, cfg)
	return err
}

func (d *Daemon) prepareGeoLocked(ctx context.Context, cfg *model.Config) (*microgeo.Rules, error) {
	if d.activeGeo.cfg == cfg {
		return d.activeGeo.rules, nil
	}
	if d.candidateGeo.cfg == cfg {
		return d.candidateGeo.rules, nil
	}
	rules, err := microgeo.Load(ctx, d.opt.ConfigPath, cfg)
	if err != nil {
		return nil, err
	}
	d.candidateGeo = preparedGeo{cfg: cfg, rules: rules}
	return rules, nil
}
