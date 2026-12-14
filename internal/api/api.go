// Package api serves the axUI HTTP API and web interface.
//
// Authentication accepts Authorization: Bearer or a server-side panel session.
// The management token is loaded from api.token_file or created on first startup.
// A separate address guard restricts access to private, loopback, and link-local
// peers even when the listening port is exposed.
package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/n0namenull/axui/internal/daemon"
	"github.com/n0namenull/axui/internal/journal"
	"github.com/n0namenull/axui/internal/links"
	"github.com/n0namenull/axui/internal/microgeo"
	"github.com/n0namenull/axui/internal/model"
	"github.com/n0namenull/axui/internal/stats"
)

var browserOrigin = http.NewCrossOriginProtection()

// Daemon defines the daemon capabilities used by the API and its test doubles.
type Daemon interface {
	Config() *model.Config
	Apply(ctx context.Context, cfg *model.Config) error
	Status(ctx context.Context) daemon.Status
	Devices() []daemon.Device
	Stats(withSeries bool) stats.Snapshot
	Journal(kind journal.Kind) *journal.Journal
	// NoTokenFrom lists networks permitted to access the panel without a token.
	NoTokenFrom() []netip.Prefix
}

// Server binds daemon operations, authentication policy, and embedded UI assets.
type Server struct {
	D     Daemon
	Token string
	UI    fs.FS
	Log   *slog.Logger

	sessions panelSessions

	// Track the last audited trusted login per address so opening another page
	// does not produce a separate login event.
	trustedMu   sync.Mutex
	trustedSeen map[string]time.Time
}

// LoadToken reads the token file or creates it. created reports first creation
// so the caller can announce creation without logging the token.
func LoadToken(path string) (token string, created bool, err error) {
	if raw, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(raw)); t != "" {
			return t, false, nil
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", false, err
	}
	token = hex.EncodeToString(b)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", false, err
	}
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", false, err
	}
	return token, true, nil
}

// Handler builds the API routes and applies the peer-address guard to all requests.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	mux.Handle("/api/", http.NotFoundHandler())
	mux.Handle("/", s.ui())
	return s.lanOnly(mux)
}

// registerRoutes exposes the Micro panel API. Other API paths return 404.
func (s *Server) registerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/session", s.session)
	mux.Handle("GET /api/status", s.auth(s.status))
	mux.Handle("GET /api/config", s.auth(s.getConfig))
	mux.Handle("PUT /api/config", s.auth(s.putConfig))
	mux.Handle("POST /api/config/validate", s.auth(s.validateConfig))
	mux.Handle("POST /api/geo/snapshots/{kind}", s.auth(s.stageGeoSnapshot))
	mux.Handle("GET /api/devices", s.auth(s.devices))
	mux.Handle("GET /api/interfaces", s.auth(s.interfaces))
	mux.Handle("GET /api/stats", s.auth(s.stats))
	mux.Handle("POST /api/links/parse", s.auth(s.parseLink))
}

// lanOnly accepts private, loopback, and link-local peers based on RemoteAddr.
func (s *Server) lanOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		a, err := netip.ParseAddr(host)
		if err != nil || !(a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()) {
			http.Error(w, "access restricted to local networks", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// tokenOK requires management credentials rather than a trusted-network exemption.
func (s *Server) tokenOK(r *http.Request) bool {
	if got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "); got != "" {
		return subtle.ConstantTimeCompare([]byte(got), []byte(s.Token)) == 1
	}
	return s.tokenCookieOK(r)
}

func (s *Server) tokenCookieOK(r *http.Request) bool {
	return s.sessions.valid(r)
}

// trustedNet finds the configured token-exempt network containing the peer.
// It uses only RemoteAddr; client-controlled forwarding headers are untrusted.
// Requests addressed to a public name never qualify: a web page can rebind such
// a name to the router and would otherwise share the panel's origin.
func (s *Server) trustedNet(r *http.Request) (netip.Prefix, bool) {
	if !localHost(r.Host) {
		return netip.Prefix{}, false
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	a, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Prefix{}, false
	}
	a = a.Unmap()
	for _, p := range s.D.NoTokenFrom() {
		if p.Contains(a) {
			return p, true
		}
	}
	return netip.Prefix{}, false
}

// localSuffixes are special-use domains that public DNS cannot delegate to a
// web page; .lan is the conventional OpenWrt domain.
var localSuffixes = []string{".localhost", ".local", ".lan", ".home.arpa", ".internal"}

// localHost reports whether a Host header can name the router only from inside
// the LAN: an IP literal, localhost, or a name under a local suffix. Other
// names without dots are not trusted: a public DNS apex can have an address.
func localHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(strings.Trim(host, "[]")), ".")
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if host == "localhost" {
		return true
	}
	for _, suffix := range localSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

func (s *Server) panelAuthorized(r *http.Request) bool {
	_, trusted := s.trustedNet(r)
	return trusted || s.tokenOK(r)
}

// auth accepts trusted-network peers or a valid token before calling the endpoint.
func (s *Server) auth(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.panelAuthorized(r) {
			writeError(w, http.StatusUnauthorized, "token login required")
			return
		}
		h(w, r)
	})
}

// login validates the management token and issues a new panel session.
// Failed comparisons incur a fixed delay before the unauthorized response.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireSessionOrigin(w, r) || !requireJSON(w, r) {
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := decodeJSONRequest(w, r, 4<<10, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if token := strings.TrimSpace(req.Token); token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.Token)) != 1 {
		s.auditLogin(r, "error", "invalid token")
		time.Sleep(500 * time.Millisecond) // Slow repeated token guesses.
		writeError(w, http.StatusUnauthorized, "invalid token")
		return
	}
	c := newPanelCookie(r)
	c.Value, c.Expires = s.sessions.start(r)
	c.MaxAge = int(panelSessionTTL / time.Second)
	http.SetCookie(w, c)
	if c.Secure {
		if _, err := r.Cookie(httpPanelCookie); err == nil {
			// Remove the old cookie, which may contain the legacy panel token.
			expirePanelCookie(w, &http.Cookie{Name: httpPanelCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		}
	}
	s.auditLogin(r, "ok", "token login")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// session reports authentication requirements so trusted-network clients
// can enter the UI without a login prompt.
func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, trusted := s.trustedNet(r)
	out := map[string]any{"authed": trusted || s.tokenOK(r), "trusted": trusted, "ip": clientIP(r)}
	if trusted {
		out["network"] = p.String()
		if !s.tokenOK(r) && r.URL.Query().Get("open") == "1" && s.firstTrustedVisit(clientIP(r)) {
			s.auditLogin(r, "ok", "without token — address in network "+p.String())
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// firstTrustedVisit rate-limits trusted-login audit events per address.
func (s *Server) firstTrustedVisit(ip string) bool {
	s.trustedMu.Lock()
	defer s.trustedMu.Unlock()
	if s.trustedSeen == nil {
		s.trustedSeen = map[string]time.Time{}
	}
	if last, ok := s.trustedSeen[ip]; ok && time.Since(last) < time.Hour {
		return false
	}
	s.trustedSeen[ip] = time.Now()
	return true
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireSessionOrigin(w, r) {
		return
	}
	s.sessions.revoke(r)
	expirePanelCookie(w, newPanelCookie(r))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, struct {
		daemon.Status
		Build buildIdentity `json:"build"`
	}{s.D.Status(r.Context()), runningBuild})
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg := s.D.Config()
	if cfg == nil {
		writeError(w, http.StatusServiceUnavailable, "daemon is still starting")
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

// decodeConfig parses a size-bounded JSON configuration and applies model defaults.
func decodeConfig(w http.ResponseWriter, r *http.Request) (*model.Config, error) {
	var cfg *model.Config
	if err := decodeJSONRequest(w, r, daemon.MaxConfigJSONBytes, &cfg); err != nil {
		return nil, err
	}
	if cfg == nil {
		return nil, errors.New("configuration must be a JSON object")
	}
	cfg.Defaults()
	return cfg, nil
}

// validateConfig checks model and engine profile constraints without applying changes.
func (s *Server) validateConfig(w http.ResponseWriter, r *http.Request) {
	if !requireBrowserJSON(w, r) {
		return
	}
	cfg, err := decodeConfig(w, r)
	if err == nil {
		err = cfg.ValidateDraft()
	}
	if err == nil {
		err = s.validateDNSRouterVPN(cfg)
	}
	if err == nil {
		err = validateEngineProfiles(r.Context(), cfg)
	}
	if err == nil && cfg.MicroGeo != nil && *cfg.MicroGeo != (model.MicroGeo{}) {
		validator, ok := s.D.(interface {
			ValidateGeo(context.Context, *model.Config) error
		})
		if !ok {
			err = errors.New("Geo snapshot validation is unavailable")
		} else if err = validator.ValidateGeo(r.Context(), cfg); err != nil && !errors.Is(err, microgeo.ErrSnapshot) {
			err = errors.New("Geo snapshot validation failed")
		}
	}
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// stageGeoSnapshot accepts a raw GeoSite or GeoIP snapshot and stages it locally.
// The returned digest is intended for a draft; it does not apply or publish config.
func (s *Server) stageGeoSnapshot(w http.ResponseWriter, r *http.Request) {
	if !requireSessionOrigin(w, r) {
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/octet-stream" {
		writeError(w, http.StatusUnsupportedMediaType, "expected Content-Type: application/octet-stream")
		return
	}
	kind := r.PathValue("kind")
	if kind != "site" && kind != "ip" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	stager, ok := s.D.(interface {
		StageGeoSnapshot(context.Context, string, io.Reader) (string, error)
	})
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Geo snapshot import is unavailable")
		return
	}
	body := http.MaxBytesReader(w, r.Body, model.MicroGeoMaxSnapshotBytes)
	digest, err := stager.StageGeoSnapshot(r.Context(), kind, body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "Geo snapshot exceeds the 8 MiB limit")
			return
		}
		writeError(w, http.StatusUnprocessableEntity, "Geo snapshot could not be staged")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"digest": digest})
}

// putConfig validates and applies the complete configuration through the daemon.
func (s *Server) putConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !requireBrowserJSON(w, r) {
		return
	}
	cfg, err := decodeConfig(w, r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid configuration: "+err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	ctx = daemon.WithActor(ctx, daemon.Actor{Who: "user", From: clientIP(r)})
	tokenOK := s.tokenOK(r)
	if !tokenOK {
		ctx = daemon.RestrictPanelAccess(ctx)
	}
	if err := s.D.Apply(ctx, cfg); err != nil {
		if errors.Is(err, daemon.ErrConfigStarting) {
			writeError(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		if errors.Is(err, daemon.ErrStaleConfig) {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, daemon.ErrPanelAccess) {
			// The code lets the panel ask for the token only when it can help;
			// other 403 responses, such as the address guard, cannot be fixed by it.
			writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error(), "code": "panel_token_required"})
			return
		}
		if !errors.Is(err, daemon.ErrConfigNotSaved) {
			if !tokenOK && errors.Is(err, daemon.ErrEngineApply) {
				err = daemon.ErrEngineApply
			}
			writeError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		// The configuration is live; /api/status reports the pending save.
	}
	// Return the snapshot this PUT committed (Apply stamped its revision), not
	// a fresh Config() read: a background rotation committing between Apply and
	// a second read would hand the panel a newer revision over older data.
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) devices(w http.ResponseWriter, r *http.Request) {
	list := s.D.Devices()
	if list == nil {
		list = []daemon.Device{}
	}
	writeJSON(w, http.StatusOK, list)
}

// stats returns per-connection summaries, including history when series=1.
func (s *Server) stats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.D.Stats(r.URL.Query().Get("series") == "1"))
}

// parseLink returns metadata without exposing VLESS credentials.
func (s *Server) parseLink(w http.ResponseWriter, r *http.Request) {
	if !requireBrowserJSON(w, r) {
		return
	}
	var req struct {
		Link string `json:"link"`
	}
	if err := decodeJSONRequest(w, r, 64<<10, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request")
		return
	}
	link := strings.TrimSpace(req.Link)
	o, err := links.Parse(link)
	if err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if o["type"] != "vless" || o["transport"] != nil {
		writeError(w, http.StatusUnprocessableEntity, "micro supports only VLESS over TCP")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"type": model.ConnLink, "name": links.Name(link), "protocol": o["type"],
		"server": o["server"], "port": o["server_port"], "tls": o["tls"] != nil, "transport": o["transport"],
	})
}

// requireBrowserJSON rejects cross-origin browser writes and CORS-simple or
// incorrectly typed bodies before handlers consume request data.
func requireBrowserJSON(w http.ResponseWriter, r *http.Request) bool {
	return requireSessionOrigin(w, r) && requireJSON(w, r)
}

func requireJSON(w http.ResponseWriter, r *http.Request) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "expected Content-Type: application/json")
		return false
	}
	return true
}

func decodeJSONRequest(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		var limitError *http.MaxBytesError
		if errors.As(err, &limitError) {
			return err
		}
		return io.ErrUnexpectedEOF
	}
	return nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) auditLogin(r *http.Request, result, details string) {
	if j := s.D.Journal(journal.Audit); j != nil {
		j.Add(journal.Entry{Actor: "user", Action: "Panel login", Target: "auth", Result: result, Details: details + ", " + clientIP(r)})
	}
}

// ui serves embedded assets and falls back to index.html for client-side routes
// such as /connections. Unknown API paths remain 404 responses.
func (s *Server) ui() http.Handler {
	files := http.FileServerFS(s.UI)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p != "" {
			if _, err := fs.Stat(s.UI, p); errors.Is(err, fs.ErrNotExist) {
				r = r.Clone(r.Context())
				r.URL.Path = "/"
			}
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		files.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
