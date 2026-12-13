package daemon

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/ordo-systems/keen-proxy/internal/dnsfront"
	"github.com/ordo-systems/keen-proxy/internal/model"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

func TestGeoDownloadChangedIgnoresConnectionName(t *testing.T) {
	route := func(name, key string) *model.Config {
		return &model.Config{
			GeoIP: model.GeoIP{DownloadVia: "download"},
			Connections: []model.Connection{{ID: "download", Name: name, Type: model.ConnWireGuard,
				WireGuard: &model.WireGuard{PrivateKey: key, Address: []string{"10.0.0.2/32"},
					Peer: model.WGPeer{Endpoint: "192.0.2.1:51820", PublicKey: "peer"}}}},
		}
	}
	prev, next := route("Primary", "secret"), route("Renamed", "secret")
	if geoDownloadChanged(prev, next) {
		t.Fatal("display name change canceled the download")
	}
	if prev.Connections[0].Name != "Primary" || next.Connections[0].Name != "Renamed" {
		t.Fatal("route comparison mutated the applied configuration")
	}
	if !geoDownloadChanged(route("Primary", "secret"), route("Primary", "rotated")) {
		t.Fatal("credential rotation kept the old download route")
	}
}

type blockedGeoOutbound struct {
	adapter.Outbound
	started, stopped chan struct{}
}

func (o blockedGeoOutbound) DialContext(ctx context.Context, _ string, _ M.Socksaddr) (net.Conn, error) {
	close(o.started)
	<-ctx.Done()
	close(o.stopped)
	return nil, ctx.Err()
}

func TestGeoDownloadCancelsDetachedHTTPDial(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	lifetime, invalidate := context.WithCancel(ctx)
	defer invalidate()
	out := blockedGeoOutbound{started: make(chan struct{}), stopped: make(chan struct{})}
	client, closeClient := newGeoClient(lifetime, t.Context(), out, false, dnsfront.Config{}, 0)
	defer closeClient()
	done := make(chan error, 1)
	go func() {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://192.0.2.2/file", nil)
		_, err := client.Do(req)
		done <- err
	}()
	select {
	case <-out.started:
	case <-ctx.Done():
		t.Fatal("HTTP dial never started")
	}
	invalidate()
	select {
	case <-out.stopped:
	case <-ctx.Done():
		t.Fatal("detached dial did not stop with the update lifetime")
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected canceled dial, got %v", err)
	}
}

func TestGeoDownloadResolverUsesOnlyPinnedEncryptedUpstreams(t *testing.T) {
	cfg := geoDNSConfig(model.DNS{
		Route: "connection", Connection: "other", Failure: model.TargetDirect,
		Fallback: "127.0.0.1:53", ClientIPUpstream: "https://pinned.example/dns-query",
		Upstreams: []string{
			"192.0.2.1", "tls://unpinned.example", "https://pinned.example/dns-query",
			"tls://[2001:db8::1]", "https://void.example/dns-query",
		},
		Bootstrap: map[string]string{"pinned.example": "192.0.2.2", "void.example": "0.0.0.0"},
	}, false)
	if len(cfg.Upstreams) != 2 || cfg.Upstreams[0].Host != "pinned.example" || cfg.Upstreams[1].Host != "2001:db8::1" ||
		cfg.Fallback != "" || cfg.DirectFallback || cfg.ClientIPUpstream != nil || !cfg.RequireBootstrap {
		t.Fatalf("routed GeoIP resolver inherited unsafe DNS policy: %+v", cfg)
	}
}
