//go:build keenproxy_micro

package stats

func init() {
	// Micro keeps five minutes of traffic history and a small host table so
	// the tracker cannot grow without bound on a 128 MiB router.
	seriesLen = 150
	MaxHosts = 256
}