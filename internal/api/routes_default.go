//go:build !keenproxy_micro

package api

import (
	"net/http"

	"github.com/ordo-systems/keen-proxy/internal/resourceexchange"
)

// registerExtraRoutes registers the full feature surface for the default build.
// The micro build provides its own empty registerExtraRoutes in routes_micro.go.
func (s *Server) registerExtraRoutes(mux *http.ServeMux) {
	mux.Handle("POST /api/diagnostics/check", s.auth(s.diagnosticCheck))
	mux.Handle("GET /api/diagnostics/bundle", s.auth(s.supportBundle))
	mux.Handle("GET /api/diagnostics/kernel-modules", s.auth(s.kernelModules))
	mux.HandleFunc("POST /api/diagnostics/kernel-modules/{feature}/load", s.mutateKernelModule)
	mux.HandleFunc("PUT /api/diagnostics/kernel-modules/{feature}/autoload", s.mutateKernelModule)
	mux.Handle("GET /api/diagnostics/tproxy", s.auth(s.tproxyReadiness))
	mux.Handle("POST /api/diagnostics/tproxy/retry", s.auth(s.retryTProxy))
	mux.Handle("GET /api/catalog", s.auth(s.catalog))
	mux.Handle("GET /api/features", s.auth(s.features))
	mux.Handle("POST /api/presets/preview", s.auth(s.presetPreview))
	mux.Handle("POST /api/resources/preview", s.resourceExchange("application/octet-stream", resourceexchange.MaxFileBytes, previewResources))
	mux.Handle("POST /api/resources/export", s.resourceExchange("application/json", maxResourceExportBytes, exportResources))
	mux.Handle("GET /api/native-rule-sets", s.auth(s.nativeSRSStatuses))
	mux.HandleFunc("POST /api/native-rule-sets/stage", s.nativeSRSManagement(s.stageNativeSRS))
	mux.HandleFunc("POST /api/native-rule-sets/geosite", s.nativeSRSManagement(s.geoSite))
	mux.HandleFunc("POST /api/native-rule-sets/{id}/refresh", s.nativeSRSManagement(refreshNativeSRS))
	mux.HandleFunc("GET /api/native-rule-sets/blob/{digest}", s.nativeSRSManagement(downloadNativeSRS))
	mux.Handle("POST /api/filters/refresh", s.auth(s.refreshFilters))
	mux.Handle("POST /api/dns/check", s.auth(s.checkDNS))
	mux.Handle("GET /api/geoip", s.auth(s.geoDatabases))
	mux.Handle("POST /api/geoip/update", s.auth(s.updateGeo))
	mux.Handle("POST /api/geoip/lookup", s.auth(s.lookupGeo))
	mux.Handle("GET /api/domains", s.auth(s.domainStatus))
	mux.Handle("POST /api/domains/resolve", s.auth(s.resolveDomains))
	mux.Handle("GET /api/config/yaml", s.auth(s.yamlExport))
	mux.Handle("POST /api/config/import", s.auth(s.yamlImport))
	mux.Handle("GET /api/config/previous", s.auth(s.previousConfig))
	mux.Handle("GET /api/ndms-policy", s.auth(s.ndmsPolicy))
	mux.Handle("POST /api/links/parse", s.auth(s.parseLink))
	mux.Handle("POST /api/subscriptions/preview", s.auth(s.subscriptionPreview))
	mux.Handle("POST /api/subscriptions/refresh", s.auth(s.subscriptionRefresh))
	mux.Handle("POST /api/subscriptions/apply", s.auth(s.subscriptionApply))
	mux.Handle("GET /api/stats/hosts", s.auth(s.hosts))
	mux.Handle("GET /api/journal/{kind}", s.auth(s.journalPage))
	mux.Handle("GET /api/journal/{kind}/stream", s.auth(s.journalStream))
	mux.Handle("GET /api/journal/{kind}/export", s.auth(s.journalExport))
	s.updateRoutes(mux)
}
