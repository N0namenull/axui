//go:build keenproxy_micro

package api

import "net/http"

// registerExtraRoutes is empty for the micro build: only the endpoints
// registered in registerRoutes (api.go) are exposed. Everything else under
// /api/ falls through to the NotFoundHandler in Handler.
func (s *Server) registerExtraRoutes(mux *http.ServeMux) {
}
