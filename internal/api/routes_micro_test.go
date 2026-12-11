//go:build keenproxy_micro

package api

import (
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

	// Excluded feature paths must 404.
	excluded := []string{
		"/api/updates",
		"/api/subscriptions/preview",
		"/api/geoip",
		"/api/filters/refresh",
		"/api/presets/preview",
		"/api/native-rule-sets",
		"/api/diagnostics/check",
		"/api/journal/system",
		"/api/links/parse",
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
