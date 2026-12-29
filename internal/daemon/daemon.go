// Package daemon coordinates configuration, compilation, sing-box, DNS, and
// firewall lifecycle. Its watchdog restores runtime state, while Apply updates
// configuration and restarts only components whose inputs changed.
package daemon

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/n0namenull/axui/internal/geoip"

	"github.com/n0namenull/axui/internal/compile"
	"github.com/n0namenull/axui/internal/configstore"
	"github.com/n0namenull/axui/internal/devices"
	"github.com/n0namenull/axui/internal/dnsfront"
	"github.com/n0namenull/axui/internal/domaincache"
	"github.com/n0namenull/axui/internal/engine"
	"github.com/n0namenull/axui/internal/journal"
	"github.com/n0namenull/axui/internal/lists"
	"github.com/n0namenull/axui/internal/model"
	"github.com/n0namenull/axui/internal/netfilter"
	"github.com/n0namenull/axui/internal/stats"
)

// MaxConfigJSONBytes bounds a complete configuration request.
const MaxConfigJSONBytes = 8 << 20

var errPolicyRouteAcquisition = errors.New("acquire TPROXY policy route")
var errProtectionPreflight = errors.New("prepare runtime topology snapshot")

// domainSlotsDefault bounds concurrent DNS domain resolutions. runtime_micro.go
// lowers this ceiling to the 128 MiB router budget.
var domainSlotsLimit = 2

// Options supplies local paths, runtime dependencies, and watchdog settings.
type Options struct {
	ConfigPath    string
	InitialConfig *model.Config // optional validated startup snapshot; ownership transfers to the daemon
	ARPPath       string        // /proc/net/arp
	RuleSetDir    string        // local sing-box client address rule-sets
	DNSRuleSetDir string        // volatile DNS fallback sets; defaults to RuleSetDir
	WatchInterval time.Duration // watchdog interval for firewall and neighbor checks
	Firewall      *netfilter.Firewall
	Log           *slog.Logger
	Journals      journal.Set                                                          // nil creates in-memory journals
	SingBoxLog    string                                                               // sing-box log destination (see engine.LogOutput)
	NativeOpenWrt bool                                                                 // native controller permits probing for an orphaned nft scope on startup
	DeviceNames   func(context.Context, map[string]netip.Addr) map[string]devices.Name // optional local name source
	// OnStartupBlocked runs under the daemon lock once management-only startup
	// is initialized and residual interception rules are confirmed removed.
	// It must return promptly without calling daemon methods.
	OnStartupBlocked func()
	// OnStartupActive runs under the daemon lock after the initial apply in Run,
	// not after a later Apply or recovery. It must return promptly without calling daemon methods.
	OnStartupActive func()
}

// Daemon owns runtime components and coordinates serialized configuration changes.
type Daemon struct {
	domainGeneration   atomic.Pointer[domainGeneration]
	featureMu          sync.Mutex
	dnsInfo            DNSInfo
	domains            *domaincache.Cache
	domainSlots        chan struct{}
	domainWake         chan struct{}
	domainUrgent       chan struct{}
	domainUrgentMu     sync.Mutex
	domainUrgentAt     time.Time     // earliest requested write deadline; zero means no deadline
	domainPublished    atomic.Uint64 // cache revision last written to the rule files
	domainMu           sync.Mutex
	domainError        string
	domainWritten      time.Time
	domainConfig       *model.Config // last published configuration, under d.mu
	domainFiles        []string      // last published ephemeral filenames, under d.mu
	domainPrunePending bool
	domainFirstQueued  atomic.Bool // one first-answer wake until the next publication attempt
	domainFallback     atomic.Pointer[compile.DNSFallbackMatcher]
	opt                Options
	log                *slog.Logger
	tproxyProbe        func(context.Context) netfilter.TProxyReadiness
	moduleDiagnostics  func(context.Context) netfilter.KernelModules
	moduleAutoload     func(context.Context, string) (bool, error)

	readTopology func(*model.Config) (netfilter.Topology, error)
	readNDMS     func(context.Context) (ndmsSnapshot, string)
	// startupTopology is the single snapshot consumed by the first activation.
	startupTopology *netfilter.Topology
	// Set only around startup activation while mu is held, even if Apply ran first.
	startingInterception bool

	// startupBlocked is protected by mu and closed on first successful activation.
	startupBlocked             chan struct{}
	startupScopeCleanupPending bool // delay initial readiness until residual scope rules are gone

	mu     sync.Mutex // serializes apply and protects runtime state below, except atomic live
	runCtx context.Context
	closed bool
	cfg    *model.Config
	// Geo upload I/O has its own lock; only immutable revisions reach Apply.
	geoInputMu              sync.Mutex
	activeGeo, candidateGeo preparedGeo
	// Legacy scheduled downloads remain dormant. Micro uses pinned local
	// snapshots instead of mutating the databases behind an applied rule.
	geoStore *geoip.Store
	geoWake  chan struct{}
	// Active GeoIP update attempt and cancellation, protected by d.mu.
	geoUpdate *geoUpdate
	// Revisions for config snapshots and staged feed updates are unique across
	// the daemon lifetime and must not repeat on restart.
	revisionEpoch string
	revisionSeq   uint64
	// unsaved keeps an applied configuration whose YAML write failed, for
	// persistence retries without another engine restart.
	unsaved *model.Config
	// A managed root is visible, but its directory sync did not confirm durability.
	saveDurabilityUncertain bool
	migrationPending        bool
	confirmManagedConfig    func(string) (bool, error)
	saveConfig              func(string, *model.Config) error // persistence transaction boundary for fault injection
	// recoveryConfigStale marks a retained blocked-startup configuration that
	// an ambiguous recovery save may have superseded on disk. Only an explicit
	// Apply may re-establish the saved configuration.
	recoveryConfigStale bool
	// retiredTags holds removed connection IDs until their last flow closes.
	retiredTags            map[string]struct{}
	eng                    engine.Engine
	dns                    *dnsfront.Server
	dnsScoped              *dnsfront.Server
	dnsScopeResolver       *dnsfront.Server
	dnsPolicy              *model.Config // bound listener policy, not the last Apply attempt
	dnsBoundIfIndex        int           // device incarnation of both ordinary FakeIP sockets
	dnsAdmission           dnsfront.Admission
	dnsResumeAfterFirewall bool // rollback restored the previous dependencies, but not its firewall
	route                  netfilter.TProxyRoute
	routeLease             *netfilter.TProxyRouteLease

	plan           netfilter.Plan
	planOn         bool           // entry jumps may be installed (also after a partial install)
	planPending    bool           // installation failed after the plan and its dependencies were prepared
	installedScope netfilter.Plan // last committed nft scope, independent of legacy plan rollback
	scopeMayExist  bool           // includes startup orphans and transactions with uncertain completion
	// dependenciesPending marks rule-set files or engine state that may be
	// partially updated. Jumps stay detached until a full republish succeeds.
	dependenciesPending bool
	// topology is the accepted runtime snapshot used by later recompiles.
	topology          netfilter.Topology
	scopeBoundIfIndex int // device bound by the scoped TCP inlet, including when guarded
	// ingressNotice deduplicates operator logs about skipped ingress.
	ingressNotice string

	planDetachPending bool // stale jumps not yet confirmed detached; never repair them

	neighbors   devices.Neighbors
	deviceNames map[string]cachedDeviceName
	ndms        ndmsState
	started     time.Time
	restored    int // number of watchdog firewall restorations
	stats       *stats.Tracker
	geo         geoState // dormant in micro until a Geo experiment opts in

	neighborUpdatePending bool // a rejected neighbor compile requires a fresh ARP read

	// rollbackPending keeps the previous configuration until its plan dependencies are ready.
	rollbackPending *model.Config

	// firewallWake coalesces external checks; the watchdog remains the sole consumer.
	firewallWake chan string
	// serverHosts maps connection IDs to server hosts from the latest compilation.
	serverHosts map[string]string
	journals    journal.Set
	// live publishes the current configuration to route logging without d.mu.
	live atomic.Pointer[model.Config]
	// coreRestarted records whether the latest applyLocked restarted the engine.
	coreRestarted bool
	// memoryBaseline is the process limit captured before configuration is applied.
	memoryBaseline int64
	// memoryDefault honors the startup limit, falling back to 768 MiB when unset.
	memoryDefault int64
	// memoryActive is the limit from the last successful activation.
	memoryActive int64
}

// New creates a daemon with default paths and in-memory journals when omitted.
// It captures the current process memory limit and does not start listeners
// or install interception rules.
func New(opt Options) *Daemon {
	baseline := debug.SetMemoryLimit(-1)
	memoryDefault := baseline
	if baseline == math.MaxInt64 && os.Getenv("GOMEMLIMIT") == "" {
		memoryDefault = 768 * 1024 * 1024
	}
	if opt.DeviceNames == nil {
		opt.DeviceNames = devices.NewNameLookup()
	}
	if opt.WatchInterval == 0 {
		opt.WatchInterval = 30 * time.Second
	}
	if opt.Log == nil {
		opt.Log = slog.Default()
	}
	if opt.RuleSetDir == "" {
		opt.RuleSetDir = "/opt/var/lib/axui/rule-sets"
	}
	if opt.Journals == nil {
		opt.Journals = journal.NewSet("")
	}
	d := &Daemon{
		domains: domaincache.New(time.Now), domainSlots: make(chan struct{}, domainSlotsLimit), domainWake: make(chan struct{}, 1), domainUrgent: make(chan struct{}, 1), opt: opt, log: opt.Log, stats: stats.NewTracker(), journals: opt.Journals,
		revisionEpoch: rand.Text(),
	}
	// Retain the legacy store for dormant loader paths and their tests.
	d.geoStore = geoip.NewStore(filepath.Join(filepath.Dir(opt.RuleSetDir), "geoip"))
	d.geoWake = make(chan struct{}, 1)
	d.confirmManagedConfig = configstore.ConfirmManaged
	d.saveConfig = configstore.Save
	d.tproxyProbe = opt.Firewall.TProxyReadiness
	d.moduleDiagnostics = opt.Firewall.KernelModuleDiagnostics
	d.moduleAutoload = opt.Firewall.AutoloadKernelModule
	d.readTopology = netfilter.ReadConfigTopology
	d.memoryBaseline = baseline
	d.memoryDefault = memoryDefault
	d.memoryActive = baseline
	d.firewallWake = make(chan string, 1)
	d.resetDomainGeneration()
	d.stats.OnRoute = d.onRoute
	d.eng.Tracker = d.stats
	d.eng.LogOutput = opt.SingBoxLog
	return d
}

// Run serves until ctx is canceled. Interception starts last and stops first
// so clients retain access to a DNS resolver during lifecycle transitions.
func (d *Daemon) Run(ctx context.Context) error {
	snapshot, reason := d.pollNDMS(ctx)
	d.mu.Lock()
	if d.runCtx != nil || d.closed {
		d.mu.Unlock()
		const reason = "daemon cannot run more than once"
		d.log.Error("axUI stopped with an error", "reason", reason)
		return errors.New(reason)
	}
	d.runCtx = ctx
	d.ndms.observe(snapshot, reason)
	defer d.shutdown()
	activated, err := func() (<-chan struct{}, error) {
		defer d.mu.Unlock()
		activated, err := d.startLocked(ctx, d.applyLocked)
		if err != nil {
			d.closed = true
		}
		return activated, err
	}()
	if err != nil {
		reason := configFailureReason(err)
		d.log.Error("axUI stopped with an error", "reason", reason)
		d.audit("system", "Start axUI", "core", "error", reason)
		return err
	}
	go d.stats.Run(ctx)
	go d.runConfigMigration(ctx, activated)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		d.runWatchdog(ctx)
	}()
	if activated != nil {
		// The API can activate interception by applying a configuration while Run waits.
		select {
		case <-activated:
		case <-ctx.Done():
		}
	}
	if ctx.Err() == nil {
		// The micro build runs no background update, failover, or subscription
		// loops; only stats, config migration, DNS domain fallback, device
		// names, and the watchdog stay alive.
		go d.runDomains(ctx)
		go d.runDeviceNames(ctx)
	}
	<-watchDone
	d.log.Info("stopping axUI")
	d.audit("system", "Stop axUI", "core", "info", "interception rules removed, network uses direct routing")
	return nil
}

// startupTiming records phase boundaries even when startup never reaches readiness.
// Its zero value leaves routine Apply calls uninstrumented.
type startupTiming struct{ log *slog.Logger }

func (s startupTiming) begin(phase string) time.Time {
	if s.log == nil {
		return time.Time{}
	}
	s.log.Info("startup phase started", "phase", phase)
	return time.Now()
}

func (s startupTiming) end(phase string, started time.Time, ok bool) {
	if s.log != nil {
		s.log.Info("startup phase finished", "phase", phase, "elapsed_ms", time.Since(started).Milliseconds(), "ok", ok)
	}
}

func (d *Daemon) startLocked(ctx context.Context, activate func(context.Context, *model.Config) error) (<-chan struct{}, error) {
	defer func() { d.candidateGeo = preparedGeo{} }()
	if ctx.Err() != nil {
		return nil, nil
	}
	started := time.Now()
	timing := startupTiming{log: d.log}
	phase := timing.begin("configuration")
	cfg := d.opt.InitialConfig
	d.opt.InitialConfig = nil
	if cfg == nil {
		var err error
		cfg, err = configstore.Load(d.opt.ConfigPath)
		if err != nil {
			timing.end("configuration", phase, false)
			return nil, atConfigStage(err, "load configuration: "+configstore.DiagnosticReason(err))
		}
	}
	d.confirmConfigStorageLocked()
	if cfg.OpenWrtScope != nil {
		if err := cfg.Validate(); err != nil {
			timing.end("configuration", phase, false)
			return nil, atConfigStage(err, "validate configuration")
		}
	}
	cfg.Revision = d.nextRevisionLocked()
	timing.end("configuration", phase, true)
	d.started = time.Now()
	phase = timing.begin("interception preflight")
	if d.opt.NativeOpenWrt {
		// Native fw4 startup can clean an orphan idempotently; do not make
		// cleanup depend on a one-off probe succeeding.
		d.scopeMayExist = true
	} else if cfg.OpenWrtScope != nil {
		d.scopeMayExist = d.opt.Firewall.HasOpenWrtScope(ctx)
	}
	blocked := d.openWrtScopePreflight(ctx, cfg)
	if blocked == nil {
		// A saved configuration that this variant cannot serve must not
		// activate interception; management stays available for correction.
		if err := cfg.ValidateVariant(); err != nil {
			blocked = atConfigStage(err, "validate variant configuration")
		}
	}
	if blocked == nil {
		blocked = atConfigStage(validateSavedDNSRouterVPN(cfg), "validate saved DNS interface")
	}
	if blocked == nil {
		_, err := d.prepareGeoLocked(ctx, cfg)
		blocked = atConfigStage(err, "load Geo snapshots")
	}
	tproxyEnrolled := false
	if blocked == nil {
		var autoloadErr error
		tproxyEnrolled, autoloadErr = d.autoloadKernelModulesLocked(ctx)
		if cfg.Intercept.Mode != model.InterceptTProxy {
			tproxyEnrolled, autoloadErr = false, nil
		}
		blocked = d.tproxyPreflight(ctx, cfg, autoloadErr)
	}
	timing.end("interception preflight", phase, blocked == nil)
	if ctx.Err() != nil {
		return nil, nil
	}
	// Apply the saved recommendation before geo databases and the embedded core start.
	if blocked == nil {
		if err := d.stageMemoryLimit(cfg); err != nil {
			return nil, err
		}
	}
	phase = timing.begin("LAN topology and neighbors")
	multiLAN := len(cfg.LAN.AdditionalInterfaces) != 0
	topology, topologyErr := d.readTopology(cfg)
	if topologyErr != nil {
		// Never substitute all configured interfaces when the snapshot that
		// decides eligibility is unavailable.
		d.neighbors = devices.Neighbors{Unique: map[string]devices.ARPBinding{}}
		if blocked == nil {
			blocked = fmt.Errorf("%w: %w", errProtectionPreflight, topologyErr)
		}
	} else {
		d.normalizeTopology(&topology, cfg)
		d.logIngress(topology.Ingress)
		d.neighbors = d.readNeighbors(topology.Ingress.Interfaces, multiLAN)
		if blocked == nil {
			// Activation consumes this exact snapshot instead of reading a
			// second topology that could disagree with the ARP set.
			d.startupTopology = &topology
		}
	}
	timing.end("LAN topology and neighbors", phase, topologyErr == nil)
	if blocked == nil && d.opt.NativeOpenWrt && cfg.Intercept.Mode == model.InterceptRedirect {
		// A previous scoped process used TPROXY. Remove stale entry jumps
		// before publishing REDIRECT, which would not overwrite mangle.
		blocked = atConfigStage(d.detachFirewallLocked(ctx, firewallStartupDetachTimeout), "detach residual interception rules")
	}
	if blocked == nil {
		d.startingInterception = true
		err := activate(ctx, cfg)
		d.startingInterception = false
		if err != nil {
			// A rejected plan must not leave old jumps in place, but
			// management remains available for recovery.
			if !errors.Is(err, errProtectionPreflight) &&
				!errors.Is(err, compile.ErrIngressRuleBudget) &&
				!errors.Is(err, compile.ErrOpenWrtScopeTopology) &&
				!errors.Is(err, compile.ErrSubscriptionProfile) &&
				!errors.Is(err, compile.ErrFakeIPPoolConflict) &&
				compile.RejectedSavedConnection(err) == nil &&
				!isScopedBindConflict(err, cfg.OpenWrtScope) &&
				!(cfg.OpenWrtScope != nil && errors.Is(err, errInstallInterception)) &&
				(!tproxyEnrolled || (!d.planPending && !errors.Is(err, errPolicyRouteAcquisition))) {
				d.startupTopology = nil
				return nil, err
			}
			blocked = err
		}
	}
	d.startupTopology = nil
	if blocked != nil {
		d.stopInterceptionLocked()
		if err := d.detachFirewallLocked(context.Background(), firewallStartupDetachTimeout); err != nil {
			return nil, atConfigStage(fmt.Errorf("detach residual interception rules: %w", err), "detach residual interception rules")
		}
		d.planPending = false
		if ctx.Err() != nil {
			return nil, nil
		}
		d.startupBlocked = make(chan struct{})
		d.cfg = cfg
		d.live.Store(cfg)
		reason := configFailureReason(blocked)
		if d.scopeMayExist {
			d.startupScopeCleanupPending = true
			d.log.Warn("management-only startup waiting for residual OpenWrt scope firewall cleanup", "reason", reason)
			d.audit("system", "Start axUI with pending firewall cleanup", "core", "warn", reason)
			// Retry promptly, then let periodic checks continue if nft is still unavailable.
			d.notifyFirewallChange("startup_cleanup")
		} else {
			d.log.Warn("axUI started without interception", "startup_elapsed_ms", time.Since(started).Milliseconds(), "reason", reason)
			d.reportManagementOnlyLocked(reason)
		}
		return d.startupBlocked, nil
	}
	d.live.Store(cfg)
	d.dnsAdmission.Resume()
	d.log.Info("axUI started", "mode", cfg.Intercept.Mode, "sources", d.plan.SourceCount(), "dns", d.dns.Addr(), "startup_elapsed_ms", time.Since(started).Milliseconds())
	d.audit("system", "Start axUI", "core", "ok",
		fmt.Sprintf("interception %s, sources %d, DNS %s", cfg.Intercept.Mode, d.plan.SourceCount(), d.dns.Addr()))
	if ctx.Err() == nil && d.opt.OnStartupActive != nil {
		d.opt.OnStartupActive()
	}
	return nil, nil
}

// startDNS installs runtime matchers and opens both DNS transports before interception.
func (d *Daemon) startDNS(primaryIfIndex int) error {
	cfg := d.dnsListenerConfig()
	if cfg.BindInterface != "" {
		cfg.BindInterfaceIndex = primaryIfIndex
	}
	s := dnsfront.New(cfg)
	if err := s.Start(); err != nil {
		s.Close()
		return err
	}
	if err := d.startScopedDNS(cfg); err != nil {
		s.Close()
		return err
	}
	d.dns, d.dnsPolicy = s, d.cfg
	d.dnsBoundIfIndex = cfg.BindInterfaceIndex
	return nil
}

func (d *Daemon) dnsListenerConfig() dnsfront.Config {
	var blocks []model.Group
	for _, g := range d.cfg.Groups {
		if !g.Disabled && g.Target == model.TargetBlock {
			blocks = append(blocks, g)
		}
	}
	m := lists.New(blocks)
	cfg := d.dnsConfig(d.cfg.DNS, d.cfg)
	if len(d.cfg.DNS.Records) != 0 {
		cfg.LocalRecord = d.cfg.DNS.LocalDNS().Lookup
	}
	cfg.Admission = &d.dnsAdmission
	if d.cfg.DNS.Route == "connection" {
		cfg.SnapshotQuery = d.snapshotDNSQuery
	}
	cfg.IPv4Only = len(d.cfg.LAN.AdditionalInterfaces) != 0
	cfg.Observe = d.observeDomainReply
	cfg.StripECH = compile.NewDomainMatcher(d.cfg).Match
	cfg.DropAAAA = true
	cfg.Blocked = func(name string) bool { return m.Domain(name) != lists.NoMatch }
	canary := d.cfg.DNS.FirefoxCanary
	cfg.BlockReason = func(name string) string {
		if canary && strings.EqualFold(strings.TrimSuffix(name, "."), "use-application-dns.net") {
			return "firefox-canary"
		}
		return ""
	}
	cfg.OnRoute = d.recordDNSRoute
	cfg.OnBlock = d.recordDNSBlock
	return cfg
}
