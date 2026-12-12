//go:build keenproxy_micro

package api

import "net/http"

// Micro exposes only link preview in addition to the shared panel routes.
func (s *Server) registerExtraRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/links/parse", s.auth(s.parseLink))
}
