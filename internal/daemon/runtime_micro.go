//go:build keenproxy_micro

package daemon

import "github.com/ordo-systems/keen-proxy/internal/domaincache"

func init() {
	// Micro halves the DNS resolution concurrency and shrinks the bounded
	// domain cache to fit the 128 MiB router budget.
	domainSlotsLimit = 2
	domaincache.MaxRecords = 512
	domaincache.MaxAddresses = 8
}