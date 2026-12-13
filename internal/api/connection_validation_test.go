package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/model"
)

func TestDemoDraftValidationAndApplyRejectZeroDNSPort(t *testing.T) {
	s, fake := newServer()
	fake.cfg.DNS.Upstreams = []string{"1.1.1.1", "udp://9.9.9.9:53"}
	demo := NewDemo(fake.cfg)
	s.D = demo
	h := s.Handler()
	draft := demo.Config()
	draft.DNS.Upstreams[1] = "udp://9.9.9.9:0"
	raw, err := json.Marshal(draft)
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []struct{ method, path string }{
		{http.MethodPost, "/api/config/validate"},
		{http.MethodPut, "/api/config"},
	} {
		w := do(t, h, req.method, req.path, string(raw), "secret", lan)
		if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "dns.upstreams[1]: port must be a number from 1 to 65535") {
			t.Errorf("%s %s: %d %s", req.method, req.path, w.Code, w.Body)
		}
	}
	w := do(t, h, http.MethodGet, "/api/config", "", "secret", lan)
	var saved model.Config
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil || w.Code != http.StatusOK ||
		!slices.Equal(saved.DNS.Upstreams, []string{"1.1.1.1", "udp://9.9.9.9:53"}) {
		t.Fatalf("GET after rejected Apply: %d, upstreams %v (%v)", w.Code, saved.DNS.Upstreams, err)
	}
}

func TestConfigValidationRejectsInvalidEngineProfiles(t *testing.T) {
	for _, profile := range []model.Connection{
		{ID: "bad", Name: "bad", Type: model.ConnSingBox, Outbound: map[string]any{"type": "not-a-protocol"}},
		{ID: "bad", Name: "bad", Type: model.ConnSingBox, Outbound: map[string]any{"type": "vless", "server": "vpn.example.test", "server_port": 443, "uuid": "bad"}},
		{ID: "bad", Name: "bad", Type: model.ConnWireGuard, WireGuard: &model.WireGuard{PrivateKey: "bad", Address: []string{"10.1.0.2/32"}, Peer: model.WGPeer{Endpoint: "vpn.example.test:51820", PublicKey: "bad"}}},
	} {
		s, d := newServer()
		d.cfg.Connections = []model.Connection{profile}
		raw, _ := json.Marshal(d.cfg)
		w := do(t, s.Handler(), "POST", "/api/config/validate", string(raw), "secret", lan)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid profile accepted: %s / %s", profile.Type, w.Body.String())
		}
	}
}

func TestValidateVLESSDraftWithoutApplying(t *testing.T) {
	s, d := newServer()
	const body = `{"connections":[{"id":"one","type":"link","link":"vless://11111111-2222-3333-4444-555555555555@vpn.example.test:443?security=tls"}]}`
	w := do(t, s.Handler(), http.MethodPost, "/api/config/validate", body, s.Token, lan)
	if w.Code != http.StatusOK || d.applyCalls != 0 || len(d.cfg.Connections) != 0 {
		t.Fatalf("validation changed live configuration or rejected VLESS: %d %s", w.Code, w.Body)
	}
}
