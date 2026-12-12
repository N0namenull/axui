//go:build keenproxy_micro

package api

import (
	"encoding/json"
	"net/http"
	"testing"
)

// TestMicroRoutes verifies the micro API surface: the required endpoints are
// reachable with LAN/token auth, and every excluded feature path returns 404.
func TestMicroRoutes(t *testing.T) {
	s, _ := newServer()
	h := s.Handler()

	// Required endpoints respond (not 404) under valid auth.
	required := []struct {
		method, path string
		body         string
	}{
		{http.MethodGet, "/api/status", ""},
		{http.MethodGet, "/api/config", ""},
		{http.MethodGet, "/api/devices", ""},
		{http.MethodGet, "/api/interfaces", ""},
		{http.MethodGet, "/api/stats", ""},
		{http.MethodGet, "/api/session", ""},
	}
	for _, route := range required {
		t.Run(route.method+" "+route.path, func(t *testing.T) {
			w := do(t, h, route.method, route.path, route.body, s.Token, lan)
			if w.Code == http.StatusNotFound {
				t.Fatalf("%s %s returned 404; required endpoint missing", route.method, route.path)
			}
		})
	}

	// Excluded feature paths must 404, including the full-build Amnezia
	// import: micro adds only the VLESS link parser on top of the shared routes.
	excluded := []string{
		"/api/updates",
		"/api/subscriptions/preview",
		"/api/geoip",
		"/api/filters/refresh",
		"/api/presets/preview",
		"/api/native-rule-sets",
		"/api/diagnostics/check",
		"/api/journal/system",
		"/api/amnezia/import",
		"/api/ndms-policy",
		"/api/catalog",
		"/api/domains",
	}
	for _, path := range excluded {
		t.Run("404 "+path, func(t *testing.T) {
			w := do(t, h, http.MethodGet, path, "", s.Token, lan)
			if w.Code != http.StatusNotFound {
				t.Fatalf("GET %s returned %d, want 404", path, w.Code)
			}
		})
	}

	// TCP is the transport; TLS and Reality are optional security layers.
	t.Run("post links parse vless tcp", func(t *testing.T) {
		body := `{"link":"vless://11111111-2222-3333-4444-555555555555@203.0.113.10:443?security=none&type=tcp#NL"}`
		w := do(t, h, http.MethodPost, "/api/links/parse", body, s.Token, lan)
		if w.Code != http.StatusOK {
			t.Fatalf("POST /api/links/parse returned %d, want 200: %s", w.Code, w.Body)
		}
		var out struct {
			Type     string `json:"type"`
			Protocol string `json:"protocol"`
			Server   string `json:"server"`
			Port     int    `json:"port"`
			TLS      bool   `json:"tls"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("decoding response: %v", err)
		}
		if out.Type != "link" || out.Protocol != "vless" || out.Server != "203.0.113.10" || out.Port != 443 || out.TLS {
			t.Fatalf("unexpected preview: %+v", out)
		}
	})
	for _, security := range []string{"tls", "reality&pbk=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&sid=ab12"} {
		body := `{"link":"vless://11111111-2222-3333-4444-555555555555@203.0.113.10:443?type=tcp&sni=edge.example&security=` + security + `"}`
		w := do(t, h, http.MethodPost, "/api/links/parse", body, s.Token, lan)
		var preview struct{ TLS bool }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &preview) != nil || !preview.TLS {
			t.Fatalf("secure VLESS preview: %d %s", w.Code, w.Body)
		}
	}
	for name, body := range map[string]string{
		"non-vless scheme": `{"link":"trojan://pw@tr.example.com:443#x"}`,
		"ws transport":     `{"link":"vless://11111111-2222-3333-4444-555555555555@203.0.113.10:443?security=none&type=ws"}`,
		"malformed":        `{"link":"not a link"}`,
	} {
		t.Run("links parse rejects "+name, func(t *testing.T) {
			w := do(t, h, http.MethodPost, "/api/links/parse", body, s.Token, lan)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("POST /api/links/parse (%s) returned %d, want 422", name, w.Code)
			}
		})
	}
	t.Run("links parse malformed request", func(t *testing.T) {
		w := do(t, h, http.MethodPost, "/api/links/parse", `{`, s.Token, lan)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("malformed POST /api/links/parse returned %d, want 400", w.Code)
		}
	})
	t.Run("links parse requires auth", func(t *testing.T) {
		body := `{"link":"vless://11111111-2222-3333-4444-555555555555@203.0.113.10:443?security=none"}`
		w := do(t, h, http.MethodPost, "/api/links/parse", body, "", lan)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("unauthenticated POST /api/links/parse returned %d, want 401", w.Code)
		}
	})

	// fakeDaemon.Apply only runs Config.Validate, so exercise the micro variant
	// rejection through the same path the PUT handler uses: a well-formed base
	// configuration plus one feature micro rejects (subscriptions). The semantic
	// check must surface as 422, not 400.
	t.Run("put config semantic rejection", func(t *testing.T) {
		body := `{"schema_version":1,"lan":{"interface":"br0","wan":"eth0"},"dns":{"listen":"0.0.0.0:53"},"connections":[],"groups":[],"networks":[],"subscriptions":[{"id":"cmp","url":"https://example.invalid/feed","disabled":true}]}`
		w := do(t, h, http.MethodPut, "/api/config", body, s.Token, lan)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("PUT /api/config returned %d, want 422", w.Code)
		}
	})
	t.Run("put config malformed", func(t *testing.T) {
		w := do(t, h, http.MethodPut, "/api/config", `{`, s.Token, lan)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("malformed PUT /api/config returned %d, want 400", w.Code)
		}
	})
}
