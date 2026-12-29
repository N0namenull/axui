package daemon

import (
	"context"
	"runtime/debug"

	"github.com/n0namenull/axui/internal/model"
	"github.com/n0namenull/axui/internal/netfilter"
)

// shutdown removes interception before stopping the services it depends on
// and restores the process memory limit captured at initialization.
func (d *Daemon) shutdown() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.closed = true
	d.cancelGeoUpdateLocked(context.Canceled)
	if g := d.domainGeneration.Load(); g != nil {
		g.cancel()
	}
	d.stopInterceptionLocked()
	d.geo.set.Close()
	d.geo.cats.Close()
	d.geo.set, d.geo.cats = nil, nil
	debug.SetMemoryLimit(d.memoryBaseline)
	d.memoryActive = d.memoryBaseline
}

// stopInterceptionLocked detaches firewall and routing state before closing listeners.
func (d *Daemon) stopInterceptionLocked() {
	d.dnsAdmission.Suspend()
	d.dnsResumeAfterFirewall = false
	if d.planOn || d.planPending || d.planDetachPending || d.rollbackPending != nil || d.scopeMayExist {
		if err := d.removeFirewall(); err != nil {
			d.log.Warn("remove rules", "err", err)
		}
	}
	if err := d.removeRouteLocked(); err != nil {
		d.log.Warn("remove TPROXY route", "err", err)
	}
	d.closeDNSLocked()
	d.eng.Close()
	d.activeGeo, d.candidateGeo = preparedGeo{}, preparedGeo{}
	d.scopeBoundIfIndex = 0
}

func (d *Daemon) removeRouteLocked() error {
	if d.routeLease != nil {
		if err := d.routeLease.Release(); err != nil {
			return err
		}
		d.routeLease = nil
		d.route.Interfaces = nil
	}
	return nil
}

// restoreInactiveLocked tears down a failed first activation without activating
// the saved configuration that was intentionally skipped at startup.
func (d *Daemon) restoreInactiveLocked(cfg *model.Config) {
	d.stopInterceptionLocked()
	debug.SetMemoryLimit(d.memoryActive)
	d.plan = netfilter.Plan{}
	d.ndms.accepted = ndmsRouting{}
	d.cfg = cfg
	d.serverHosts = nil
	d.resetDomainGeneration()
}
