package daemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ordo-systems/keen-proxy/internal/model"
)

// pauseDomainContext holds refresh immediately after it reads the applied policy.
type pauseDomainContext struct {
	context.Context
	once    sync.Once
	paused  chan struct{}
	proceed chan struct{}
}

func (c *pauseDomainContext) Done() <-chan struct{} {
	c.once.Do(func() {
		close(c.paused)
		select {
		case <-c.proceed:
		case <-c.Context.Done():
		}
	})
	return c.Context.Done()
}

func TestDomainRefreshDoesNotDialReplacementEngine(t *testing.T) {
	var connects atomic.Int32
	proxy := httptest.NewUnstartedServer(nil)
	proxy.Config.ConnState = func(conn net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connects.Add(1)
			_ = conn.Close()
		}
	}
	proxy.Start()
	defer proxy.Close()
	d := New(Options{RuleSetDir: t.TempDir()})
	defer d.eng.Close()
	cfg := &model.Config{Groups: []model.Group{{Target: "direct", Entries: []string{"one.test"}}}}
	cfg.Defaults()
	cfg.DNS.Route, cfg.DNS.Connection, cfg.DNS.Failure = "connection", "vpn", "strict"
	cfg.DNS.Upstreams = []string{"tls://192.0.2.1"}
	d.cfg = cfg
	d.live.Store(cfg)
	startCore := func(port string) {
		t.Helper()
		if changed, err := d.eng.Apply([]byte(fmt.Sprintf(`{"outbounds":[{"type":"vless","tag":"vpn","server":"127.0.0.1","server_port":%s,"uuid":"11111111-2222-3333-4444-555555555555"}]}`, port))); err != nil || !changed {
			t.Fatalf("apply core: changed=%v err=%v", changed, err)
		}
	}
	_, port, err := net.SplitHostPort(proxy.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	oldPort := "1"
	if port == oldPort {
		oldPort = "2"
	}
	startCore(oldPort)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pause := &pauseDomainContext{Context: ctx, paused: make(chan struct{}), proceed: make(chan struct{})}
	result := make(chan error, 1)
	go func() {
		_, err := d.RefreshDomains(pause, []string{"one.test"}, true)
		result <- err
	}()
	select {
	case <-pause.paused:
	case <-ctx.Done():
		t.Fatal("refresh did not reach admission")
	}
	// A core-only restart does not cancel the configuration refresh lifetime.
	startCore(port)
	close(pause.proceed)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if got := connects.Load(); got != 0 {
		t.Fatalf("stale refresh opened %d connection(s) through the replacement core", got)
	}
	// The same policy admitted after the restart must still reach the selected
	// proxy. The fixture closes each socket rather than serving DNS.
	if _, err := d.RefreshDomains(ctx, []string{"one.test"}, false); err != nil {
		t.Fatal(err)
	}
	if got := connects.Load(); got != 1 {
		t.Fatalf("fresh refresh opened %d connections, want 1", got)
	}
}

func TestApplyGenerationCancelsDomainResolution(t *testing.T) {
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	received := make(chan struct{})
	go func() { buf := make([]byte, 1024); pc.ReadFrom(buf); close(received) }()
	d := New(Options{RuleSetDir: t.TempDir()})
	cfg := &model.Config{}
	cfg.Defaults()
	cfg.DNS.Upstreams = []string{"udp://" + pc.LocalAddr().String()}
	cfg.DNS.Fallback = ""
	cfg.Groups = []model.Group{{Target: "direct", Entries: []string{"one.test"}}}
	d.live.Store(cfg)
	done := make(chan error, 1)
	go func() { _, err := d.RefreshDomains(context.Background(), []string{"one.test"}, false); done <- err }()
	<-received
	d.resetDomainGeneration()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stale resolution succeeded")
		}
	case <-time.After(time.Second):
		t.Fatal("old DNS policy kept running")
	}
}
