package daemon

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"reflect"
	"runtime/debug"
	"slices"
	"strconv"
	"time"

	"github.com/n0namenull/axui/internal/compile"
	"github.com/n0namenull/axui/internal/configstore"
	"github.com/n0namenull/axui/internal/engine"
	"github.com/n0namenull/axui/internal/journal"
	"github.com/n0namenull/axui/internal/microgeo"
	"github.com/n0namenull/axui/internal/model"
	"github.com/n0namenull/axui/internal/netfilter"
)

// ErrStaleConfig reports a PUT whose base revision no longer matches the
// applied configuration, so a draft saved over a background rotation is
// rejected instead of restoring old server credentials.
var ErrStaleConfig = errors.New("configuration revision is stale")

// ErrConfigStarting reports an Apply before the startup snapshot is installed.
var ErrConfigStarting = errors.New("daemon is still starting")

// ErrConfigNotSaved means the configuration committed and only its disk write failed.
var ErrConfigNotSaved = errors.New("configuration applied but not saved")

func (d *Daemon) nextRevisionLocked() string {
	d.revisionSeq++
	return d.revisionToken(d.revisionSeq)
}

func (d *Daemon) revisionToken(seq uint64) string {
	return d.revisionEpoch + ":" + strconv.FormatUint(seq, 36)
}

// Apply validates, applies, and persists configuration. A live commit stamps
// cfg with its new revision, even when an active daemon fails to save it.
// Recovery from blocked startup commits only after saving.
func (d *Daemon) Apply(ctx context.Context, cfg *model.Config) error {
	by, from := applyActor(ctx)
	cfg.Defaults()
	d.mu.Lock()
	defer d.mu.Unlock()
	defer func() { d.candidateGeo = preparedGeo{} }()
	if d.opt.InitialConfig != nil {
		return ErrConfigStarting
	}
	if cfg.Revision != "" && (d.cfg == nil || cfg.Revision != d.cfg.Revision) {
		d.audit(by, "Configuration rejected", "config", "error", "stale configuration revision"+from)
		return fmt.Errorf("%w: reload the panel and reapply your edits", ErrStaleConfig)
	}
	if err := CheckPanelAccess(ctx, d.cfg, cfg); err != nil {
		d.audit(by, "Configuration rejected", "config", "error", ErrPanelAccess.Error()+from)
		return err
	}
	if err := cfg.ValidateDraft(); err != nil {
		d.audit(by, "Configuration rejected", "config", "error", "validate configuration"+from)
		return err
	}
	if err := ValidateDNSRouterVPN(cfg, nil); err != nil {
		d.audit(by, "Configuration rejected", "config", "error", err.Error()+from)
		return err
	}
	// Resolve immutable inputs and compile before disturbing the active plan.
	geo, err := d.prepareGeoLocked(ctx, cfg)
	if err != nil {
		d.audit(by, "Configuration rejected", "config", "error", "load Geo snapshots"+from)
		return err
	}
	if _, err := compile.Compile(compile.Input{Config: cfg, RuleSetDir: d.opt.RuleSetDir, Micro: model.Micro, Geo: geo}); err != nil {
		d.audit(by, "Configuration rejected", "config", "error", configFailureReason(atConfigStage(err, "compile configuration"))+from)
		return err
	}
	return d.applyConfigLocked(ctx, cfg, true)
}

func applyActor(ctx context.Context) (by, from string) {
	who := actorOf(ctx)
	if who.From != "" {
		from = " (from " + who.From + ")"
	}
	return who.Who, from
}

func (d *Daemon) applyAdmissionLocked(ctx context.Context) error {
	if d.closed || (d.runCtx != nil && d.runCtx.Err() != nil) {
		return errDaemonStopping
	}
	return ctx.Err()
}

// applyConfigLocked is shared by draft Apply and saved recovery.
func (d *Daemon) applyConfigLocked(ctx context.Context, cfg *model.Config, save bool) error {
	if err := d.applyAdmissionLocked(ctx); err != nil {
		return err
	}
	if d.startupBlocked != nil {
		if err := validateSavedDNSRouterVPN(cfg); err != nil {
			return atConfigStage(err, "validate saved DNS interface")
		}
		// Do not activate a new plan over residual rules that no longer have listeners.
		if err := d.retryInactiveScopeCleanupLocked(ctx); err != nil {
			return err
		}
	}
	if cfg == d.cfg {
		// Saved recovery can reuse the current config; do not restamp an
		// already published snapshot in place.
		candidate := *cfg
		cfg = &candidate
	}
	by, from := applyActor(ctx)
	if err := d.openWrtScopePreflight(ctx, cfg); err != nil {
		d.audit(by, "Configuration rejected", "config", "error", configFailureReason(err)+from)
		return err
	}
	if err := d.tproxyPreflight(ctx, cfg, nil); err != nil {
		d.audit(by, "Configuration rejected", "config", "error", configFailureReason(err)+from)
		return err
	}
	if err := d.applyAdmissionLocked(ctx); err != nil {
		return err
	}
	topology, err := d.prepareTopologyLocked(ctx, cfg)
	if err != nil {
		d.audit(by, "Configuration rejected", "config", "error", configFailureReason(err)+from)
		return err
	}
	if cfg.Intercept.Mode == model.InterceptTProxy {
		if err := d.preflightRouteLocked(cfg, topology.Ingress.Interfaces); err != nil {
			d.audit(by, "Configuration rejected", "config", "error", configFailureReason(err)+from)
			return fmt.Errorf("%w: %w", errPolicyRouteAcquisition, err)
		}
	}
	prev := d.cfg
	changes := configChanges(prev, cfg)
	activation := d.startupBlocked
	neighbors := d.neighbors
	ingressChanged := prev != nil && lanIngressChanged(prev.LAN, cfg.LAN)
	runtimeIngressChanged := prev == nil || !slices.Equal(topology.Ingress.Interfaces, d.plan.Interfaces)
	multiLAN := len(cfg.LAN.AdditionalInterfaces) != 0
	if save && addsMACOnlyOff(prev, cfg.Clients) {
		// A new exclusion must not use a stale binding or be saved without
		// checking for one. This supersedes any other reason to refresh ARP.
		observed, err := d.observeNeighbors(topology.Ingress.Interfaces, multiLAN)
		if err != nil {
			const reason = "cannot apply MAC-only Off without a readable ARP table; retry when device discovery is available or set a static IPv4 address"
			var pathErr *fs.PathError
			if errors.As(err, &pathErr) {
				err = pathErr.Err // The system log is also exposed in the panel.
			}
			d.log.Warn("ARP read failed during device Apply", "err", err)
			d.audit(by, "Configuration rejected", "config", "error", reason+from)
			return errors.New(reason)
		}
		d.neighbors = observed
	} else if activation != nil || prev == nil || ingressChanged || runtimeIngressChanged || d.neighborUpdatePending {
		// Preserve best-effort refreshes for activation, ingress changes, and
		// pending neighbor reconciliation when no new MAC-only Off is requested.
		d.neighbors = d.readNeighbors(topology.Ingress.Interfaces, multiLAN)
	}
	routing, _ := d.ndms.candidate(cfg)
	if err := d.applyProtectedLocked(ctx, cfg, topology, routing); err != nil {
		// Rollback must compile from the previous snapshot, not from draft ingress
		// or a second ARP scan.
		d.neighbors = neighbors
		if errors.Is(err, compile.ErrIngressRuleBudget) || errors.Is(err, compile.ErrOpenWrtScopeTopology) || errors.Is(err, compile.ErrSubscriptionProfile) || errors.Is(err, microgeo.ErrSnapshot) ||
			compile.RejectedSavedConnection(err) != nil {
			d.audit(by, "Configuration rejected", "config", "error", configFailureReason(err)+from)
			return err
		}
		if errors.Is(err, engine.ErrRestartDeferred) {
			// The engine rejected the swap before dependency publication.
			return err
		}
		details := configFailureReason(err)
		restore := journalRestoreFailure(err)
		var rollbackRestore *journal.RestoreDiagnostic
		if activation != nil {
			d.log.Error("configuration failed to activate, interception remains inactive", "reason", details)
			d.restoreInactiveLocked(prev)
			details += "; interception remains inactive"
		} else if prev != nil {
			d.log.Error("new configuration failed to apply, restoring previous configuration", "reason", details)
			// The request may have been canceled after changing interception.
			parent := d.runCtx
			if parent == nil {
				parent = context.Background()
			}
			rollbackCtx, cancel := context.WithTimeout(parent, 10*time.Second)
			rbErr := d.restoreConfigurationLocked(rollbackCtx, prev)
			cancel()
			if rbErr != nil {
				reason := configFailureReason(rbErr)
				d.log.Error("rollback also failed", "reason", reason)
				details += "; rollback also failed: " + reason
				rollbackRestore = journalRestoreFailure(rbErr)
				if !errors.Is(rbErr, errInstallInterception) {
					// The previous plan is not prepared even if ingress did not
					// change. Never allow a firewall-only retry of the draft.
					if d.planOn && !d.planDetachPending {
						if detachErr := d.detachFirewallLocked(context.Background(), firewallDetachTimeout); detachErr != nil {
							reason := configFailureReason(atConfigStage(detachErr, "detach interception rules"))
							d.log.Warn("detach unready interception", "reason", reason)
							details += "; detach failed: " + reason
						}
					}
					// The draft may have opened a wider DNS listener.
					d.closeDNSLocked()
					d.plan = netfilter.Plan{Mode: d.plan.Mode} // retain only what is needed to clean up owned chains
					d.planPending = false
					d.cfg = prev
					d.live.Store(prev)
					d.rollbackPending = prev
				}
			} else {
				details += "; previous configuration restored"
			}
		}
		entry := journal.Entry{Actor: by, Action: "Configuration apply failed", Target: "config", Result: "error", Details: details + from}
		if restore != nil || rollbackRestore != nil {
			entry.FirewallApply = &journal.FirewallApplyDiagnostic{Restore: restore, RollbackRestore: rollbackRestore}
		}
		d.auditEntry(entry)
		return err
	}
	d.neighborUpdatePending = false
	var saveErr error
	if activation != nil {
		if err := d.finishRecoveryApplyLocked(ctx, cfg, save); err != nil {
			d.neighbors = neighbors
			d.restoreInactiveLocked(prev)
			reason := configFailureReason(err)
			var savedFailure *savedRecoveryActivationError
			if !errors.As(err, &savedFailure) {
				reason += "; interception remains inactive"
			}
			d.audit(by, "Configuration apply failed", "config", "error", reason+from)
			return err
		}
		d.commitMemoryLimit(cfg)
	} else if save {
		saveErr = d.persistConfig(cfg, false)
	}
	d.unsaved = nil
	if saveErr != nil {
		d.unsaved = cfg
	}
	cfg.Revision = d.nextRevisionLocked()
	d.retireConnectionHistoryLocked(prev, cfg)
	d.live.Store(cfg)
	d.dnsAdmission.Resume()
	d.recoveryConfigStale = false // The saved root and the retained configuration agree again.
	if activation != nil {
		d.startupBlocked = nil
		close(activation)
	}
	if saveErr != nil {
		d.audit(by, "Configuration applied but not saved", "config", "warn", configstore.DiagnosticReason(saveErr)+from)
		return fmt.Errorf("%w: %w", ErrConfigNotSaved, saveErr)
	}
	action := "Apply configuration"
	if save {
		d.log.Info("configuration applied and saved")
	} else {
		action = "Activate saved configuration"
		d.log.Info("saved configuration activated")
	}
	core := "core not restarted"
	if d.coreRestarted {
		core = "core restarted"
	}
	d.audit(by, action, "config", "ok", changes+"; "+core+from)
	return nil
}

// finishRecoveryApplyLocked saves a management-only recovery without advancing
// the retained snapshot on activation failure.
func (d *Daemon) finishRecoveryApplyLocked(ctx context.Context, cfg *model.Config, save bool) error {
	if err := d.applyAdmissionLocked(ctx); err != nil {
		return err
	}
	if save {
		if err := d.persistConfig(cfg, true); err != nil {
			return atConfigStage(err, "save configuration: "+configstore.DiagnosticReason(err))
		}
	}
	return nil
}

var errInstallInterception = errors.New("interception rules")
var errMemoryLimit = &configStageError{reason: "system.memory_limit_mib: value cannot be applied"}
var errDaemonStopping = &configStageError{reason: "daemon is stopping"}

// Both rollback entry points hand over to firewall-only recovery only once
// the previous core and DNS listener are ready.
func (d *Daemon) restoreConfigurationLocked(ctx context.Context, cfg *model.Config) error {
	err := d.applyLocked(ctx, cfg)
	if errors.Is(err, errInstallInterception) {
		d.dnsResumeAfterFirewall = true
	} else if err == nil {
		d.dnsAdmission.Resume()
	}
	return err
}

// addsMACOnlyOff reports whether a client now needs an ARP-derived exclusion.
func addsMACOnlyOff(prev *model.Config, after []model.Client) bool {
	var before []model.Client
	if prev != nil {
		before = prev.Clients
	}
	if slices.Equal(before, after) {
		return false
	}
	old := make(map[string]bool)
	for _, cl := range before {
		if cl.Mode == model.ModeOff && cl.IP == "" {
			if mac, err := net.ParseMAC(cl.MAC); err == nil {
				old[mac.String()] = true
			}
		}
	}
	for _, cl := range after {
		if cl.Mode == model.ModeOff && cl.IP == "" {
			if mac, err := net.ParseMAC(cl.MAC); err == nil && !old[mac.String()] {
				return true
			}
		}
	}
	return false
}

// applyLocked reconciles runtime state with cfg while d.mu is held.
func (d *Daemon) applyLocked(ctx context.Context, cfg *model.Config) error {
	topology, err := d.prepareTopologyLocked(ctx, cfg)
	if err != nil {
		return err
	}
	routing := d.ndms.acceptedFor(cfg)
	if d.startingInterception {
		routing, _ = d.ndms.candidate(cfg)
	}
	return d.applyProtectedLocked(ctx, cfg, topology, routing)
}

func (d *Daemon) applyProtectedLocked(ctx context.Context, cfg *model.Config, topology netfilter.Topology, routing ndmsRouting) error {
	prev := d.cfg
	var timing startupTiming
	if d.startingInterception {
		timing.log = d.log
	}
	phase := timing.begin("compile configuration")
	out, err := d.compileConfigLocked(cfg, topology, routing)
	timing.end("compile configuration", phase, err == nil)
	if err != nil {
		return atConfigStage(err, "compile configuration")
	}
	rebindScope := d.scopeDeviceChanged(topology)
	prepared := false
	applied := false
	defer func() {
		if prepared && !applied {
			debug.SetMemoryLimit(d.memoryActive)
		}
	}()
	var coreStarted time.Time
	prepare := func() error {
		if err := d.stageMemoryLimit(cfg); err != nil {
			return err
		}
		prepared = true
		d.dnsAdmission.Suspend()
		d.dnsResumeAfterFirewall = false
		if rebindScope {
			// Fence only the scope. Leave the ordinary entry jumps in place across
			// the shared-core restart so other clients cannot fall through to direct.
			guardCtx, cancel := context.WithTimeout(ctx, firewallDetachTimeout)
			err := d.opt.Firewall.GuardOpenWrtScope(guardCtx, d.installedScope)
			cancel()
			if err != nil {
				return atConfigStage(fmt.Errorf("guard scope before rebinding listeners: %w", err), "guard scope before rebinding listeners")
			}
		}
		// Publishing can change the old plan's dependencies before iptables.
		d.planPending = false
		d.resetDomainGeneration()
		d.cfg = cfg
		d.coreRestarted = false
		phase := timing.begin("publish rule sets")
		err := d.publishCompiledLocked(out)
		timing.end("publish rule sets", phase, err == nil)
		if err == nil {
			// The engine reads the freshly published rule sets after prepare returns.
			coreStarted = timing.begin("sing-box apply")
		}
		return atConfigStage(err, "publish rule sets")
	}
	coreCtx := ctx
	if rebindScope {
		coreCtx = engine.WithForcedRestart(coreCtx)
	}
	restarted, err := d.eng.ApplyPrepared(coreCtx, out.SingBox, prepare)
	if !coreStarted.IsZero() {
		timing.end("sing-box apply", coreStarted, err == nil)
	}
	if err != nil {
		if prepared {
			d.dependenciesPending = true
		}
		var staged *configStageError
		if errors.As(err, &staged) {
			return err
		}
		return atConfigStage(err, "sing-box apply")
	} else if restarted && prev != nil && d.startupBlocked == nil {
		d.coreRestarted = true
		d.log.Info("sing-box core restarted with new configuration")
	}
	d.dependenciesPending = false
	d.domainFallback.Store(compile.NewDNSFallbackMatcher(cfg))

	if d.dns == nil || d.rollbackPending != nil || rebindScope ||
		(restarted && cfg.DNS.Route == "connection") ||
		(cfg.OpenWrtScope != nil && d.dnsScoped == nil) ||
		!reflect.DeepEqual(d.dnsPolicy.OpenWrtScope, cfg.OpenWrtScope) ||
		(len(d.dnsPolicy.LAN.AdditionalInterfaces) != 0) != (len(cfg.LAN.AdditionalInterfaces) != 0) ||
		dnsFrontendChanged(d.dnsPolicy.DNS, cfg.DNS) || dnsGroupsChanged(d.dnsPolicy.Groups, cfg.Groups) ||
		!reflect.DeepEqual(dnsRouterVPNs(d.dnsPolicy, d.dnsPolicy.DNS), dnsRouterVPNs(cfg, cfg.DNS)) ||
		(cfg.DNS.Route == "connection" && dnsOutboundPrefix(d.dnsPolicy, cfg.DNS.Connection) != dnsOutboundPrefix(cfg, cfg.DNS.Connection)) {
		d.closeDNSLocked()
		phase = timing.begin("DNS listener")
		err := d.startDNS(topology.PrimaryIfIndex)
		timing.end("DNS listener", phase, err == nil)
		if err != nil {
			return atConfigStage(fmt.Errorf("DNS: %w", err), "DNS listener")
		}
	}

	// Detach the old mode before changing the routing it depends on.
	if d.plan.Mode != "" && d.plan.Mode != out.Plan.Mode {
		if err := d.removeLegacyFirewall(); err != nil {
			return atConfigStage(fmt.Errorf("remove previous interception: %w", err), "remove previous interception")
		}
	}

	phase = timing.begin("TPROXY policy route")
	ingress := d.transitionIngress(cfg, out.Plan.Interfaces)
	err = d.reconcileRouteLocked(cfg, ingress)
	timing.end("TPROXY policy route", phase, err == nil)
	if err != nil {
		return fmt.Errorf("%w: %w", errPolicyRouteAcquisition, err)
	}

	d.plan = out.Plan
	d.topology = topology
	d.scopeBoundIfIndex = topology.ScopeIfIndex
	d.rollbackPending = nil // The plan and dependencies are ready; firewall-only retries are safe.
	phase = timing.begin("firewall")
	err = d.installFirewall(ctx)
	timing.end("firewall", phase, err == nil)
	if err != nil {
		if d.startupBlocked == nil && d.plan.OpenWrtScope == nil && !d.scopeMayExist {
			if cleanupErr := d.removeFirewall(); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("remove failed interception: %w", cleanupErr))
			}
		}
		d.planPending = true
		return fmt.Errorf("%w: %w", errInstallInterception, err)
	}
	if len(ingress) != len(out.Plan.Interfaces) {
		if err := d.reconcileRouteLocked(cfg, out.Plan.Interfaces); err != nil {
			return fmt.Errorf("%w: %w", errPolicyRouteAcquisition, err)
		}
	}
	if d.startupBlocked == nil {
		d.commitMemoryLimit(cfg)
	}
	d.ndms.accepted = routing
	if d.candidateGeo.cfg == cfg {
		d.activeGeo = d.candidateGeo
		d.candidateGeo = preparedGeo{}
	}
	applied = true
	return nil
}

// applyCoreLocked starts or restarts the engine. The caller holds d.mu.
func (d *Daemon) applyCoreLocked(ctx context.Context, raw []byte) (bool, error) {
	return d.eng.ApplyCtx(ctx, raw)
}

// dnsFrontendChanged ignores the firewall-only source exemptions.
func dnsFrontendChanged(prev, next model.DNS) bool {
	prev.BypassSources, next.BypassSources = nil, nil
	if len(prev.Records) == 0 && len(next.Records) == 0 {
		prev.Records, next.Records = nil, nil
	}
	// The serialized config can contain an empty list for omitted upstreams.
	if len(prev.Upstreams) == 0 && len(next.Upstreams) == 0 {
		prev.Upstreams, next.Upstreams = nil, nil
	}
	return !reflect.DeepEqual(prev, next)
}

// dnsGroupsChanged ignores NDMS source routing and treats empty entries as omissions.
func dnsGroupsChanged(prev, next []model.Group) bool {
	return !slices.EqualFunc(prev, next, func(a, b model.Group) bool {
		a.NDMSProfiles, b.NDMSProfiles = nil, nil
		if len(a.Entries) == 0 && len(b.Entries) == 0 {
			a.Entries, b.Entries = nil, nil
		}
		return reflect.DeepEqual(a, b)
	})
}

// stageMemoryLimit applies cfg's recommendation, or the selected startup/default budget when unset.
// A rejected value is not forwarded to the runtime. Success is recorded only by commitMemoryLimit.
func (d *Daemon) stageMemoryLimit(cfg *model.Config) error {
	limit, ok := model.MemoryLimitBytes(cfg, d.memoryDefault)
	if !ok {
		return errMemoryLimit
	}
	debug.SetMemoryLimit(limit)
	return nil
}

// commitMemoryLimit records the recommendation after activation succeeds.
func (d *Daemon) commitMemoryLimit(cfg *model.Config) {
	if limit, ok := model.MemoryLimitBytes(cfg, d.memoryDefault); ok {
		d.memoryActive = limit
	}
}
