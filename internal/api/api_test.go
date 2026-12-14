package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/n0namenull/axui/internal/daemon"
	"github.com/n0namenull/axui/internal/journal"
	"github.com/n0namenull/axui/internal/model"
	"github.com/n0namenull/axui/internal/stats"
)

type fakeDaemon struct {
	cfg        *model.Config
	applied    *model.Config
	applyCalls int
	failErr    error
	afterApply func(*model.Config) error
	stageErr   error
	stageKind  string
	stageBody  []byte
	journals   journal.Set
}

func (f *fakeDaemon) Journal(k journal.Kind) *journal.Journal { return f.journals[k] }
func (f *fakeDaemon) NoTokenFrom() []netip.Prefix {
	// Mirror Daemon.NoTokenFrom, which tolerates a missing startup snapshot.
	if f.cfg == nil {
		return nil
	}
	return f.cfg.API.NoTokenPrefixes()
}

func (f *fakeDaemon) Config() *model.Config { return f.cfg }
func (f *fakeDaemon) StageGeoSnapshot(_ context.Context, kind string, src io.Reader) (string, error) {
	f.stageKind = kind
	var err error
	f.stageBody, err = io.ReadAll(src)
	if f.stageErr != nil {
		return "", f.stageErr
	}
	if err != nil {
		return "", err
	}
	return "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", nil
}
func (f *fakeDaemon) ValidateGeo(context.Context, *model.Config) error { return nil }

func (f *fakeDaemon) Apply(ctx context.Context, c *model.Config) error {
	f.applyCalls++
	if f.failErr != nil {
		return f.failErr
	}
	if err := daemon.CheckPanelAccess(ctx, f.cfg, c); err != nil {
		return err
	}
	if err := c.ValidateDraft(); err != nil {
		return err
	}
	f.applied, f.cfg = c, c
	if f.afterApply != nil {
		return f.afterApply(c)
	}
	return nil
}
func (f *fakeDaemon) Status(context.Context) daemon.Status { return daemon.Status{Mode: "redirect"} }
func (f *fakeDaemon) Devices() []daemon.Device {
	return []daemon.Device{{MAC: "aa:bb:cc:dd:ee:ff", IP: "192.168.7.10"}}
}

func (f *fakeDaemon) Stats(bool) stats.Snapshot { return stats.Snapshot{} }

func newServer() (*Server, *fakeDaemon) {
	cfg := &model.Config{}
	cfg.Defaults()
	d := &fakeDaemon{cfg: cfg, journals: journal.NewSet("")}
	ui := fstest.MapFS{"index.html": {Data: []byte("<div id=app>")}, "assets/app.js": {Data: []byte("js")}}
	return &Server{D: d, Token: "secret", UI: ui}, d
}

// routerHost is the Host a browser sends when the panel is opened by router address.
const routerHost = "192.168.7.1:8086"

// routerOrigin is the panel's own origin for same-origin request checks.
const routerOrigin = "http://" + routerHost

func do(t *testing.T, h http.Handler, method, path, body, token, remote string) *httptest.ResponseRecorder {
	t.Helper()
	return doAt(t, h, routerHost, method, path, body, token, remote)
}

// doAt sends a request with the Host header a browser derives from the panel URL.
func doAt(t *testing.T, h http.Handler, host, method, path, body, token, remote string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Host = host
	r.RemoteAddr = remote
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

const lan = "192.168.7.88:5000"

func TestAuthAndLANOnly(t *testing.T) {
	s, _ := newServer()
	h := s.Handler()
	if c := do(t, h, "GET", "/api/status", "", "", lan).Code; c != http.StatusUnauthorized {
		t.Errorf("without token: %d", c)
	}
	if c := do(t, h, "GET", "/api/status", "", "wrong", lan).Code; c != http.StatusUnauthorized {
		t.Errorf("invalid token: %d", c)
	}
	if c := do(t, h, "GET", "/api/status", "", "secret", lan).Code; c != http.StatusOK {
		t.Errorf("with token: %d", c)
	}
	if c := do(t, h, "GET", "/api/status", "", "secret", "8.8.8.8:1234").Code; c != http.StatusForbidden {
		t.Errorf("from the internet: %d", c)
	}
}

func TestGeoSnapshotStageAuthAndErrors(t *testing.T) {
	s, d := newServer()
	h := s.Handler()
	request := func(token, kind, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/geo/snapshots/"+kind, strings.NewReader(body))
		r.Host, r.RemoteAddr = routerHost, lan
		r.Header.Set("Content-Type", "application/octet-stream")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request("", "site", "snapshot"); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status: %d", w.Code)
	}
	w := request("secret", "site", "snapshot")
	var result map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != http.StatusOK ||
		result["digest"] == "" || d.stageKind != "site" || string(d.stageBody) != "snapshot" {
		t.Fatalf("stage response %d %s, kind=%s bytes=%q err=%v", w.Code, w.Body, d.stageKind, d.stageBody, err)
	}
	d.stageErr = errors.New("secret key details")
	w = request("secret", "ip", "bad")
	if w.Code != http.StatusUnprocessableEntity || strings.Contains(w.Body.String(), "secret key") {
		t.Fatalf("unsanitized stage error: %d %s", w.Code, w.Body)
	}
	d.stageErr = nil
	w = request("secret", "site", strings.Repeat("x", model.MicroGeoMaxSnapshotBytes+1))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized snapshot status: %d %s", w.Code, w.Body)
	}
}

func TestBrowserWriteHandlersRejectCrossOriginAndWrongMediaType(t *testing.T) {
	for _, tc := range []struct {
		name, path, body, origin, contentType string
		want                                  int
	}{
		{"validate foreign origin", "/api/config/validate", `{}`, "https://attacker.example", "application/json", http.StatusForbidden},
		{"apply foreign origin", "/api/config", `{}`, "https://attacker.example", "application/json", http.StatusForbidden},
		{"link parse foreign origin", "/api/links/parse", `{"link":"vless://u@example.com:443?security=none"}`, "https://attacker.example", "application/json", http.StatusForbidden},
		{"validate simple body", "/api/config/validate", `{}`, routerOrigin, "text/plain", http.StatusUnsupportedMediaType},
		{"apply simple body", "/api/config", `{}`, routerOrigin, "text/plain", http.StatusUnsupportedMediaType},
		{"link parse simple body", "/api/links/parse", `{"link":"vless://u@example.com:443?security=none"}`, routerOrigin, "text/plain", http.StatusUnsupportedMediaType},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d := newServer()
			method := http.MethodPost
			if tc.path == "/api/config" {
				method = http.MethodPut
			}
			r := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
			r.Host, r.RemoteAddr = routerHost, lan
			r.Header.Set("Authorization", "Bearer "+s.Token)
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", w.Code, tc.want, w.Body)
			}
			if d.applyCalls != 0 || d.applied != nil {
				t.Fatal("rejected browser write reached Apply")
			}
		})
	}
}

func TestEngineApplyDetailsRequireToken(t *testing.T) {
	s, d := newServer()
	d.cfg.API.NoTokenFrom = []string{"192.168.7.0/24"}
	d.failErr = errors.Join(daemon.ErrEngineApply, errors.New("private engine details"))
	for _, token := range []string{"", s.Token} {
		w := do(t, s.Handler(), http.MethodPut, "/api/config", `{}`, token, lan)
		if w.Code != http.StatusUnprocessableEntity || strings.Contains(w.Body.String(), "private engine details") != (token != "") {
			t.Fatalf("authenticated=%t: %d %s", token != "", w.Code, w.Body)
		}
	}
}

func TestNoTokenFrom(t *testing.T) {
	s, d := newServer()
	d.cfg.API.NoTokenFrom = []string{"192.168.7.0/24"}
	h := s.Handler()
	if c := do(t, h, "GET", "/api/status", "", "", lan).Code; c != http.StatusOK {
		t.Errorf("from trusted network without token: %d", c)
	}
	if c := do(t, h, "GET", "/api/status", "", "", "10.1.30.5:4000").Code; c != http.StatusUnauthorized {
		t.Errorf("from another network without token: %d", c)
	}
	// A forwarding header cannot turn an untrusted peer into a trusted address.
	r := httptest.NewRequest("GET", "/api/status", nil)
	r.RemoteAddr = "10.1.30.5:4000"
	r.Header.Set("X-Forwarded-For", "192.168.7.20")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("X-Forwarded-For: %d", rec.Code)
	}

	var sess map[string]any
	do(t, h, "GET", "/api/session?open=1", "", "", lan) // Reopening within an hour is not a new login.
	json.Unmarshal(do(t, h, "GET", "/api/session?open=1", "", "", lan).Body.Bytes(), &sess)
	if sess["authed"] != true || sess["trusted"] != true || sess["network"] != "192.168.7.0/24" {
		t.Errorf("session from trusted network: %v", sess)
	}
	json.Unmarshal(do(t, h, "GET", "/api/session", "", "", "10.1.30.5:4000").Body.Bytes(), &sess)
	if sess["authed"] != false || sess["trusted"] != false {
		t.Errorf("session from untrusted network: %v", sess)
	}
	if p := d.journals[journal.Audit].Find(journal.Query{Text: "without token"}, nil); len(p.Entries) != 1 {
		t.Errorf("tokenless login in audit: %d", len(p.Entries))
	}
}

func TestTrustedNetworkRequiresLocalHost(t *testing.T) {
	s, d := newServer()
	d.cfg.API.NoTokenFrom = []string{"192.168.7.0/24"}
	h := s.Handler()
	for _, tc := range []struct {
		host string
		want int
	}{
		{"192.168.7.1:8086", http.StatusOK},
		{"192.168.7.1", http.StatusOK},
		{"[fe80::1%br0]:8086", http.StatusOK},
		{"localhost:8086", http.StatusOK},
		{"panel.localhost:8086", http.StatusOK},
		{"Router.LAN:8086", http.StatusOK},
		{"keenetic.local", http.StatusOK},
		{"gw.home.arpa:8086", http.StatusOK},
		{"box.internal:8086", http.StatusOK},
		// Any web page can rebind a public name to the router address. A name
		// without dots can be a public DNS apex (RFC 7085), so it is not local.
		{"rebind.example:8086", http.StatusUnauthorized},
		{"router:8086", http.StatusUnauthorized},
		{"ai", http.StatusUnauthorized},
		{"rebind.example.:8086", http.StatusUnauthorized},
		{"lan.example.com", http.StatusUnauthorized},
		{"x.notlocal:8086", http.StatusUnauthorized},
		{"", http.StatusUnauthorized},
	} {
		if c := doAt(t, h, tc.host, "GET", "/api/config", "", "", lan).Code; c != tc.want {
			t.Errorf("Host %q without token: %d, want %d", tc.host, c, tc.want)
		}
	}
	if c := doAt(t, h, "rebind.example:8086", "GET", "/api/config", "", "secret", lan).Code; c != http.StatusOK {
		t.Errorf("token under a public Host: %d", c)
	}
	var sess map[string]any
	json.Unmarshal(doAt(t, h, "rebind.example:8086", "GET", "/api/session", "", "", lan).Body.Bytes(), &sess)
	if sess["authed"] != false || sess["trusted"] != false {
		t.Errorf("session under a public Host: %v", sess)
	}
}

func TestPanelAccessChangeRequiresToken(t *testing.T) {
	api := func(listen, tokenFile, fields string) string {
		return `"api":{"listen":"` + listen + `","token_file":"` + tokenFile + `"` + fields + `}`
	}
	const trusted = `,"no_token_from":["192.168.7.0/24"]`
	const cert = `,"tls_cert_file":"/etc/panel/cert.pem"`
	const key = `,"tls_key_file":"/etc/panel/key.pem"`
	for _, tc := range []struct {
		name, api, token string
		want             int
	}{
		{"unchanged without token", api("0.0.0.0:8086", "/opt/etc/axui/token", trusted), "", http.StatusOK},
		{"token file without token", api("0.0.0.0:8086", "/etc/hostname", trusted), "", http.StatusForbidden},
		{"listener without token", api("0.0.0.0:9000", "/opt/etc/axui/token", trusted), "", http.StatusForbidden},
		{"TLS without token", api("0.0.0.0:8086", "/opt/etc/axui/token", trusted+cert+key), "", http.StatusForbidden},
		{"TLS with token", api("0.0.0.0:8086", "/opt/etc/axui/token", trusted+cert+key), "secret", http.StatusOK},
		{"incomplete TLS with token", api("0.0.0.0:8086", "/opt/etc/axui/token", trusted+cert), "secret", http.StatusUnprocessableEntity},
		{"wider network without token", api("0.0.0.0:8086", "/opt/etc/axui/token", `,"no_token_from":["0.0.0.0/0"]`), "", http.StatusForbidden},
		{"removed network without token", api("0.0.0.0:8086", "/opt/etc/axui/token", ""), "", http.StatusForbidden},
		{"token file with token", api("0.0.0.0:8086", "/etc/hostname", trusted), "secret", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, d := newServer()
			d.cfg.API.NoTokenFrom = []string{"192.168.7.0/24"}
			body := "{" + tc.api + `,"groups":[{"name":"g","target":"direct","entries":["example.com"]}]}`
			w := do(t, s.Handler(), http.MethodPut, "/api/config", body, tc.token, lan)
			if w.Code != tc.want {
				t.Fatalf("PUT: %d %s", w.Code, w.Body)
			}
			var refusal struct{ Error, Code string }
			if tc.want == http.StatusForbidden && (json.Unmarshal(w.Body.Bytes(), &refusal) != nil ||
				refusal.Code != "panel_token_required" || !strings.Contains(refusal.Error, "panel token required")) {
				t.Errorf("refusal does not carry the token requirement code: %s", w.Body)
			}
			if committed := d.applied != nil; committed != (tc.want == http.StatusOK) {
				t.Errorf("committed: %v", committed)
			}
		})
	}
}

func TestDemoRefusesTokenlessPanelAccessChange(t *testing.T) {
	cfg := &model.Config{}
	cfg.Defaults()
	cfg.API.NoTokenFrom = []string{"192.168.7.0/24"}
	demo := NewDemo(cfg)
	s := &Server{D: demo, Token: "secret", UI: fstest.MapFS{"index.html": {Data: []byte("<div id=app>")}}}
	body := `{"api":{"listen":"0.0.0.0:8086","token_file":"/etc/hostname","no_token_from":["192.168.7.0/24"]}}`
	if w := do(t, s.Handler(), http.MethodPut, "/api/config", body, "", lan); w.Code != http.StatusForbidden {
		t.Fatalf("tokenless demo PUT changing panel access: %d %s", w.Code, w.Body)
	}
	if got := demo.Config().API.TokenFile; got != "/opt/etc/axui/token" {
		t.Fatalf("demo token file changed to %q", got)
	}
}

func TestStatusIncludesRunningBuild(t *testing.T) {
	s, _ := newServer()
	w := do(t, s.Handler(), "GET", "/api/status", "", "secret", lan)
	var got struct {
		Mode  string `json:"mode"`
		Build struct {
			Variant string `json:"variant"`
			Arch    string `json:"arch"`
		} `json:"build"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if w.Code != http.StatusOK || got.Mode != "redirect" || got.Build.Arch != runtime.GOARCH ||
		got.Build.Variant != "micro" {
		t.Fatalf("status did not include the running build: %d %s", w.Code, w.Body)
	}
}

func TestPutConfig(t *testing.T) {
	s, d := newServer()
	h := s.Handler()
	body := `{"groups":[{"name":"g","target":"direct","entries":["example.com"]}]}`
	w := do(t, h, "PUT", "/api/config", body, "secret", lan)
	if w.Code != http.StatusOK || d.applied == nil || d.applied.Groups[0].Entries[0] != "example.com" {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	bad := `{"groups":[{"name":"g","target":"nowhere","entries":["example.com"]}]}`
	w = do(t, h, "PUT", "/api/config", bad, "secret", lan)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "nowhere") {
		t.Errorf("invalid configuration: %d %s", w.Code, w.Body)
	}
	w = do(t, h, "PUT", "/api/config", `{"unknown":1}`, "secret", lan)
	if w.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", w.Code)
	}
	d.failErr = errors.New("sing-box rejected")
	w = do(t, h, "PUT", "/api/config", body, "secret", lan)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "sing-box") {
		t.Errorf("apply error: %d %s", w.Code, w.Body)
	}
}

func TestPutConfigOpaqueRevision(t *testing.T) {
	s, d := newServer()
	h := s.Handler()
	body := `{"revision":"boot-4:2","groups":[{"name":"g","target":"direct","entries":["example.com"]}]}`
	w := do(t, h, http.MethodPut, "/api/config", body, "secret", lan)
	if w.Code != http.StatusOK || d.applied == nil || d.applied.Revision != "boot-4:2" {
		t.Fatalf("PUT did not forward the exact revision: %d %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("PUT response contains secrets and must not be stored")
	}
	read := do(t, h, http.MethodGet, "/api/config", "", "secret", lan)
	if read.Code != http.StatusOK || read.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("config GET must not be stored: %d %q", read.Code, read.Header().Get("Cache-Control"))
	}
	var version struct {
		Revision string `json:"revision"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &version); err != nil || version.Revision != "boot-4:2" {
		t.Fatalf("PUT response did not carry the opaque revision: %s", w.Body.String())
	}
	d.failErr = daemon.ErrStaleConfig
	w = do(t, h, http.MethodPut, "/api/config", body, "secret", lan)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale PUT: %d %s", w.Code, w.Body.String())
	}
}

func TestPutConfigReturnsCommittedConfigWhileSavePending(t *testing.T) {
	s, d := newServer()
	d.cfg.Revision = "boot-4:2"
	d.afterApply = func(cfg *model.Config) error {
		cfg.Revision = "boot-4:3"
		cfg.Groups[0].Entries[0] = "canonical.example"
		return errors.Join(daemon.ErrConfigNotSaved, errors.New("read-only file system"))
	}

	body := `{"revision":"boot-4:2","groups":[{"name":"g","target":"direct","entries":["example.com"]}]}`
	w := do(t, s.Handler(), http.MethodPut, "/api/config", body, "secret", lan)
	if w.Code != http.StatusOK {
		t.Fatalf("live configuration with failed save: %d %s", w.Code, w.Body)
	}
	var cfg model.Config
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Revision != "boot-4:3" || len(cfg.Groups) != 1 || !slices.Equal(cfg.Groups[0].Entries, []string{"canonical.example"}) {
		t.Fatalf("PUT did not return the canonical committed configuration: %s", w.Body)
	}
}

func TestConfigRequestJSON(t *testing.T) {
	routes := []struct {
		method, path string
		invalidCode  int
	}{
		{http.MethodPut, "/api/config", http.StatusBadRequest},
		{http.MethodPost, "/api/config/validate", http.StatusUnprocessableEntity},
	}
	tests := []struct {
		name, body string
		valid      bool
	}{
		{"null", "null", false},
		{"array", "[]", false},
		{"unknown field", `{"unknown":1}`, false},
		{"second JSON value", "{}\n{}", false},
		{"invalid suffix", "{} x", false},
		{"oversize whitespace", "{}" + strings.Repeat(" ", daemon.MaxConfigJSONBytes-1), false},
		{"empty object", " \t{}\r\n", true},
		{"configuration", `{"groups":[{"name":"g","target":"direct","entries":["example.com"]}]}`, true},
	}
	for _, route := range routes {
		t.Run(route.method, func(t *testing.T) {
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					s, d := newServer()
					before := d.cfg
					w := do(t, s.Handler(), route.method, route.path, tt.body, s.Token, lan)
					wantCode, wantCalls := route.invalidCode, 0
					if tt.valid {
						wantCode = http.StatusOK
						if route.method == http.MethodPut {
							wantCalls = 1
						}
					}
					if w.Code != wantCode {
						t.Errorf("status = %d, want %d: %s", w.Code, wantCode, w.Body)
					}
					if d.applyCalls != wantCalls {
						t.Errorf("Apply calls = %d, want %d", d.applyCalls, wantCalls)
					}
					if wantCalls == 0 && d.cfg != before {
						t.Error("current configuration changed")
					}
				})
			}
		})
	}
}

func TestUIFallback(t *testing.T) {
	s, _ := newServer()
	h := s.Handler()
	for _, p := range []string{"/", "/connections", "/lists/whitelist"} {
		w := do(t, h, "GET", p, "", "", lan)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "id=app") {
			t.Errorf("%s: %d %q", p, w.Code, w.Body.String())
		}
	}
	if w := do(t, h, "GET", "/assets/app.js", "", "", lan); w.Body.String() != "js" || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("assets: %q %q", w.Body.String(), w.Header().Get("Cache-Control"))
	}
	if w := do(t, h, "GET", "/api/nope", "", "secret", lan); w.Code != 404 {
		t.Errorf("unknown API: %d", w.Code)
	}
}

func TestStatsEndpoints(t *testing.T) {
	s, _ := newServer()
	if w := do(t, s.Handler(), "GET", "/api/stats?series=1", "", "secret", lan); w.Code != 200 || !strings.Contains(w.Body.String(), "outbounds") {
		t.Errorf("stats: %d %s", w.Code, w.Body)
	}
}

func TestLoginAuditsOnlyResultAndPeer(t *testing.T) {
	s, d := newServer()
	h := s.Handler()
	do(t, h, http.MethodPost, "/api/login", `{"token":"wrong-token"}`, "", lan)
	do(t, h, http.MethodPost, "/api/login", `{"token":"secret"}`, "", lan)
	page := d.journals[journal.Audit].Find(journal.Query{}, nil)
	if len(page.Entries) != 2 || page.Entries[0].Result != "ok" || page.Entries[1].Result != "error" {
		t.Fatalf("unexpected login audit: %+v", page.Entries)
	}
	for _, entry := range page.Entries {
		if !strings.Contains(entry.Details, "192.168.7.88") || strings.Contains(entry.Details, s.Token) || strings.Contains(entry.Details, "wrong-token") {
			t.Errorf("unexpected login audit details: %q", entry.Details)
		}
	}
}
