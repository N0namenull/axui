package daemon

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"syscall"

	"github.com/n0namenull/axui/internal/compile"
	"github.com/n0namenull/axui/internal/engine"
	"github.com/n0namenull/axui/internal/model"
	"github.com/n0namenull/axui/internal/netfilter"
	"github.com/sagernet/sing-box/common/redir"
	"github.com/sagernet/sing/common/control"
)

// prepareTopologyLocked reads one runtime snapshot before replacing the active
// or pending plan. A failed snapshot must not be papered over with a stale view.
func (d *Daemon) prepareTopologyLocked(ctx context.Context, cfg *model.Config) (netfilter.Topology, error) {
	if err := ctx.Err(); err != nil {
		return netfilter.Topology{}, fmt.Errorf("%w: %w", errProtectionPreflight, err)
	}
	if d.planDetachPending {
		if err := d.detachFirewallLocked(ctx, firewallDetachTimeout); err != nil {
			return netfilter.Topology{}, fmt.Errorf("%w: %w", errProtectionPreflight, err)
		}
	}
	var topology netfilter.Topology
	if d.startupTopology != nil {
		topology = *d.startupTopology
		d.startupTopology = nil
	} else {
		var err error
		topology, err = d.readTopology(cfg)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return netfilter.Topology{}, fmt.Errorf("%w: %w", errProtectionPreflight, err)
		}
		d.normalizeTopology(&topology, cfg)
		d.logIngress(topology.Ingress)
	}
	if topology.ScopeUnavailable != "" {
		return netfilter.Topology{}, fmt.Errorf("%w: %s", compile.ErrOpenWrtScopeTopology, topology.ScopeUnavailable)
	}
	if topology.PrimaryIfIndex == 0 && len(cfg.FakeIPNames()) != 0 {
		return netfilter.Topology{}, fmt.Errorf("%w: FakeIP primary LAN interface %q is missing", errProtectionPreflight, cfg.LAN.Interface)
	}
	return topology, nil
}

// normalizeTopology keeps compile-only stubs on the configured interface list
// while preserving an explicitly empty eligible set from the real snapshot.
func (d *Daemon) normalizeTopology(topology *netfilter.Topology, cfg *model.Config) {
	if topology.Ingress.Interfaces == nil {
		topology.Ingress.Interfaces = cfg.LAN.IngressInterfaces()
	}
	if cfg.Intercept.Mode == model.InterceptTProxy && slices.Contains(topology.Ingress.Interfaces, "lo") {
		topology.Ingress.Interfaces = slices.DeleteFunc(slices.Clone(topology.Ingress.Interfaces), func(name string) bool { return name == "lo" })
		topology.Ingress.Skipped = append(topology.Ingress.Skipped, netfilter.IngressSkip{Interface: "lo", Reason: "loopback cannot receive TPROXY traffic"})
	}
}

// logIngress reports why configured interfaces are not intercepted and warns
// when no eligible interface remains. Repeated snapshots stay quiet.
func (d *Daemon) logIngress(selection netfilter.IngressSelection) {
	var skipped []string
	for _, item := range selection.Skipped {
		skipped = append(skipped, item.Interface+": "+item.Reason)
	}
	notice := strings.Join(skipped, "; ")
	if notice == d.ingressNotice {
		return
	}
	d.ingressNotice = notice
	if notice != "" {
		d.log.Warn("configured LAN ingress not intercepted", "skipped", notice)
	}
	if len(selection.Interfaces) == 0 {
		d.log.Warn("no eligible LAN ingress; interception rules will not match traffic")
	}
}

func (d *Daemon) scopeDeviceChanged(topology netfilter.Topology) bool {
	return d.scopeBoundIfIndex != 0 && topology.ScopeIfIndex != 0 && d.scopeBoundIfIndex != topology.ScopeIfIndex
}

// refreshTopologyLocked reads one runtime snapshot and reconciles protected
// destinations, eligible ingress interfaces, and pending detaches. An ingress
// change recompiles rules even when no source policy or protected prefix moved,
// because DNS interception is enabled independently of source count.
func (d *Daemon) refreshTopologyLocked(ctx context.Context) (netfilter.Topology, bool) {
	if ctx.Err() != nil {
		return netfilter.Topology{}, false
	}
	if d.planDetachPending {
		if err := d.detachFirewallLocked(ctx, firewallDetachTimeout); err != nil {
			d.log.Warn("retry stale interception detach", "err", err)
			return netfilter.Topology{}, false
		}
	}
	if !d.ensureDetachedScopeGuard(ctx) {
		return netfilter.Topology{}, false
	}
	if d.rollbackPending != nil || d.cfg == nil || (!d.planOn && !d.planPending && !d.dependenciesPending) {
		return netfilter.Topology{}, false
	}
	topology, err := d.readTopology(d.cfg)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		d.log.Warn("refresh LAN topology", "err", err)
		d.discardUnsafePlanLocked(ctx)
		return netfilter.Topology{}, false
	}
	return d.reconcileTopologyLocked(ctx, topology, probeScopedTCP, func() error {
		return d.startScopedDNS(d.dnsListenerConfig())
	})
}

func (d *Daemon) reconcileTopologyLocked(ctx context.Context, topology netfilter.Topology, probeTCP scopeTCPProbe, startDNS func() error) (netfilter.Topology, bool) {
	d.normalizeTopology(&topology, d.cfg)
	protectedChanged := !slices.Equal(topology.ProtectedPrefixes, d.plan.ProtectedPrefixes)
	scope, err := d.prepareScopeRefreshLocked(ctx, topology, protectedChanged, probeTCP, startDNS)
	if err != nil {
		d.log.Warn("guard OpenWrt scope", "err", err)
		d.discardUnsafePlanLocked(ctx)
		return netfilter.Topology{}, false
	}
	d.logIngress(topology.Ingress)
	if topology.ScopeUnavailable != "" && topology.ScopeUnavailable != d.topology.ScopeUnavailable {
		d.log.Warn("OpenWrt scoped DNS unavailable", "reason", topology.ScopeUnavailable)
	}
	ingress := d.transitionIngress(d.cfg, topology.Ingress.Interfaces)
	if d.cfg.Intercept.Mode == model.InterceptTProxy {
		// Recreate lost policy objects even when the firewall plan did not change.
		if err := d.reconcileRouteLocked(d.cfg, ingress); err != nil {
			d.log.Error("refresh TPROXY policy route", "reason", routeFailureReason(err))
			d.discardUnsafePlanLocked(ctx)
			return netfilter.Topology{}, false
		}
	}
	multiLAN := len(d.cfg.LAN.AdditionalInterfaces) != 0
	ingressChanged := (multiLAN || d.cfg.OpenWrtScope != nil || d.cfg.Intercept.Mode == model.InterceptTProxy) && !slices.Equal(topology.Ingress.Interfaces, d.plan.Interfaces)
	guardChanged := (scope.guard != compile.ScopeGuardNone) != d.plan.ScopeGuardOnly ||
		(scope.guard == compile.ScopeGuardDropTCP && d.scopeBoundIfIndex != 0)
	if !d.dependenciesPending && !protectedChanged && !ingressChanged && !guardChanged && !scope.dnsReopened {
		d.topology = topology
		return topology, true
	}
	previousNeighbors := d.neighbors
	d.neighbors = d.readNeighbors(topology.Ingress.Interfaces, multiLAN)
	routing := d.ndms.acceptedFor(d.cfg)
	out, err := d.compileRuntimeConfigLocked(d.cfg, topology, routing, scope.guard)
	if err != nil {
		d.neighbors = previousNeighbors
		d.log.Error("recompile topology change", "err", err)
		d.discardUnsafePlanLocked(ctx)
		return netfilter.Topology{}, false
	}
	if err := d.publishCompiledLocked(out); err != nil {
		d.neighbors = previousNeighbors
		d.dependenciesPending = true
		d.log.Error("publish topology change", "err", err)
		d.discardUnsafePlanLocked(ctx)
		return netfilter.Topology{}, false
	}
	out, err = d.applyTopologyCoreLocked(ctx, topology, routing, scope, out)
	if err != nil {
		d.neighbors = previousNeighbors
		d.dependenciesPending = true
		d.log.Error("restart sing-box after topology change", "err", err)
		d.discardUnsafePlanLocked(ctx)
		return netfilter.Topology{}, false
	}
	if scope.guard == compile.ScopeGuardDropTCP {
		d.scopeBoundIfIndex = 0
	} else if !out.Plan.ScopeGuardOnly {
		d.scopeBoundIfIndex = topology.ScopeIfIndex
	}
	d.dependenciesPending = false
	d.plan = out.Plan
	d.topology = topology
	if err := d.installFirewall(ctx); err != nil {
		if ctx.Err() == nil {
			d.log.Error("rule update", "err", err)
		}
		d.discardUnsafePlanLocked(ctx)
		return netfilter.Topology{}, false
	}
	if len(ingress) != len(topology.Ingress.Interfaces) {
		if err := d.reconcileRouteLocked(d.cfg, out.Plan.Interfaces); err != nil {
			d.log.Error("retire TPROXY ingress", "reason", routeFailureReason(err))
			d.discardUnsafePlanLocked(ctx)
			return netfilter.Topology{}, false
		}
	}
	if out.Plan.ScopeGuardOnly {
		// A prior failed publication may have left a candidate DNS socket.
		// Release it only after confirming the guard.
		d.closeScopedDNSLocked()
	}
	d.resumeDNSAfterFirewallLocked()
	return topology, true
}

type scopeTCPProbe func(context.Context, *netfilter.OpenWrtScopePlan, int) error

type scopeRefresh struct {
	guard       compile.ScopeGuard
	tcpRebind   bool
	dnsReopened bool
}

func (d *Daemon) currentScopeGuard() compile.ScopeGuard {
	if !d.plan.ScopeGuardOnly {
		return compile.ScopeGuardNone
	}
	return d.guardKeepingBoundTCP()
}

func (d *Daemon) guardKeepingBoundTCP() compile.ScopeGuard {
	if d.scopeBoundIfIndex == 0 {
		return compile.ScopeGuardDropTCP
	}
	return compile.ScopeGuardKeepTCP
}

// prepareScopeRefreshLocked fences only the installed scope before touching
// its listeners. Socket availability does not change ordinary ingress eligibility.
func (d *Daemon) prepareScopeRefreshLocked(ctx context.Context, topology netfilter.Topology, protectedChanged bool, probeTCP scopeTCPProbe, startDNS func() error) (scopeRefresh, error) {
	scope := d.installedScope.OpenWrtScope
	if d.cfg.OpenWrtScope == nil || scope == nil {
		return scopeRefresh{}, nil
	}
	guard := compile.ScopeGuardNone
	if topology.ScopeIfIndex == 0 {
		guard = d.guardKeepingBoundTCP()
	}
	if protectedChanged || (d.plan.ScopeGuardOnly && d.scopeBoundIfIndex == 0) {
		if dst, local := compile.OpenWrtScopeOverlap(scope.Destinations, topology.ProtectedPrefixes); local.IsValid() {
			guard = compile.ScopeGuardDropTCP
			if protectedChanged {
				d.log.Warn("OpenWrt scope overlaps protected destination", "destination", dst, "protected", local)
			}
		}
	}
	tcpRebind := guard == compile.ScopeGuardNone && d.scopeBoundIfIndex != topology.ScopeIfIndex
	dnsRebind := guard == compile.ScopeGuardNone && (d.dnsScoped == nil || tcpRebind)
	if (!d.plan.ScopeGuardOnly && (guard != compile.ScopeGuardNone || dnsRebind)) ||
		(guard != compile.ScopeGuardNone && d.dnsScoped != nil) {
		if err := d.opt.Firewall.GuardOpenWrtScope(ctx, d.installedScope); err != nil {
			return scopeRefresh{}, err
		}
		d.closeScopedDNSLocked()
	}
	if !dnsRebind {
		return scopeRefresh{guard: guard}, nil
	}
	if tcpRebind {
		// Avoid stopping a healthy ordinary core for a known conflict. A
		// successful probe is advisory: another listener can still win the bind.
		if err := probeTCP(ctx, scope, topology.ScopeIfIndex); err != nil {
			if !d.plan.ScopeGuardOnly || d.scopeBoundIfIndex != 0 || d.topology.ScopeIfIndex != topology.ScopeIfIndex {
				d.log.Warn("OpenWrt scoped TCP bind preflight", "err", err)
			}
			return scopeRefresh{guard: compile.ScopeGuardDropTCP}, nil
		}
	}
	if d.plan.ScopeGuardOnly {
		// The guarded table could have been removed since the last watchdog
		// pass. Put the guard back before opening any candidate listener.
		if err := d.opt.Firewall.GuardOpenWrtScope(ctx, d.installedScope); err != nil {
			return scopeRefresh{}, err
		}
		d.closeScopedDNSLocked()
	}
	if err := startDNS(); err != nil {
		if !d.plan.ScopeGuardOnly || d.topology.ScopeIfIndex != topology.ScopeIfIndex {
			d.log.Warn("rebind OpenWrt scoped DNS", "err", err)
		}
		return scopeRefresh{guard: d.guardKeepingBoundTCP()}, nil
	}
	return scopeRefresh{tcpRebind: tcpRebind, dnsReopened: true}, nil
}

func probeScopedTCP(ctx context.Context, scope *netfilter.OpenWrtScopePlan, ifIndex int) error {
	// Match sing-box's IPv4 wildcard, bound device, mark and TCP TPROXY
	// options. In particular a wildcard probe without the device could
	// mistake a listener on another interface for a conflict.
	socket := net.ListenConfig{Control: control.Append(
		control.Append(control.BindToInterface(nil, scope.Ingress, ifIndex), control.RoutingMark(scope.ReplyMark)),
		func(_, _ string, conn syscall.RawConn) error {
			return control.Raw(conn, func(fd uintptr) error { return redir.TProxy(fd, false, false) })
		},
	)}
	ln, err := socket.Listen(ctx, "tcp4", netip.AddrPortFrom(netip.IPv4Unspecified(), scope.TCPPort).String())
	if err != nil {
		return err
	}
	return ln.Close()
}

func (d *Daemon) applyTopologyCoreLocked(ctx context.Context, topology netfilter.Topology, routing ndmsRouting, scope scopeRefresh, out compile.Output) (compile.Output, error) {
	coreCtx := ctx
	if scope.tcpRebind {
		// Keep ordinary entry jumps installed across the brief shared-core
		// restart rather than allowing a direct path.
		d.dnsAdmission.Suspend()
		d.dnsResumeAfterFirewall = true
		if d.scopeBoundIfIndex != 0 {
			coreCtx = engine.WithForcedRestart(ctx)
		}
	}
	restarted, err := d.applyCoreLocked(coreCtx, out.SingBox)
	if err != nil && out.Plan.OpenWrtScope != nil && scope.guard != compile.ScopeGuardDropTCP && ctx.Err() == nil {
		d.log.Warn("scoped core unavailable, restoring ordinary interception", "err", err)
		if !d.plan.ScopeGuardOnly && !scope.dnsReopened && scope.guard == compile.ScopeGuardNone {
			if err := d.opt.Firewall.GuardOpenWrtScope(ctx, d.installedScope); err != nil {
				return out, err
			}
		}
		d.closeScopedDNSLocked()
		out, err = d.compileRuntimeConfigLocked(d.cfg, topology, routing, compile.ScopeGuardDropTCP)
		if err == nil {
			// The guarded variant changes no ordinary rule-set files.
			// Do not carry the forced restart into the fallback.
			restarted, err = d.applyCoreLocked(ctx, out.SingBox)
			if err == nil {
				d.scopeBoundIfIndex = 0
			}
		}
	}
	if restarted {
		d.log.Warn("sing-box configuration changed after topology update, core restarted")
	}
	return out, err
}

func lanIngressChanged(prev, next model.LAN) bool {
	return prev.Interface != next.Interface || !slices.Equal(prev.AdditionalInterfaces, next.AdditionalInterfaces)
}

// transitionIngress keeps retiring interfaces routed until their firewall
// rules are gone. Never mutate the caller's topology snapshot.
func (d *Daemon) transitionIngress(cfg *model.Config, next []string) []string {
	if cfg.Intercept.Mode != model.InterceptTProxy || d.plan.Mode != model.InterceptTProxy {
		return next
	}
	original := len(next)
	for _, name := range d.plan.Interfaces {
		if !slices.Contains(next, name) {
			if len(next) == original {
				union := make([]string, original, original+len(d.plan.Interfaces))
				copy(union, next)
				next = union
			}
			next = append(next, name)
		}
	}
	return next
}

// Inspect conflicts before replacing the running engine or DNS listener.
func (d *Daemon) preflightRouteLocked(cfg *model.Config, interfaces []string) error {
	next := netfilter.TProxyRoute{Mark: cfg.Intercept.FWMark, Table: cfg.Intercept.RouteTable, Interfaces: d.transitionIngress(cfg, interfaces)}
	if len(next.Interfaces) == 0 {
		return next.PreflightLegacyRetirement(d.routeLease)
	}
	if next.Mark == d.route.Mark && next.Table == d.route.Table {
		return next.Preflight(nil)
	}
	return next.Preflight(d.routeLease)
}

// reconcileRouteLocked leases only LAN-scoped rules. Keep failed cleanup owned
// so rollback or the next watchdog tick can finish it without deleting borrowed rules.
func (d *Daemon) reconcileRouteLocked(cfg *model.Config, interfaces []string) error {
	if cfg.Intercept.Mode != model.InterceptTProxy {
		return d.removeRouteLocked()
	}
	next := netfilter.TProxyRoute{Mark: cfg.Intercept.FWMark, Table: cfg.Intercept.RouteTable, Interfaces: interfaces}
	if d.routeLease != nil && len(interfaces) != 0 && next.Mark == d.route.Mark && next.Table == d.route.Table {
		if err := d.routeLease.Reconcile(next); err != nil {
			return err
		}
		d.route = next
		return nil
	}
	if err := d.removeRouteLocked(); err != nil {
		return err
	}
	if len(interfaces) == 0 {
		return next.RetireLegacyUnscoped()
	}
	lease, err := next.AcquireLease()
	d.route, d.routeLease = next, lease
	return err
}
