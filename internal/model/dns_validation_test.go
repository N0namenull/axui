package model

import (
	"strings"
	"testing"
)

func TestValidateDraftRejectsDNSUpstreamPortZero(t *testing.T) {
	for _, tc := range []struct {
		upstreams string
		want      string
	}{
		{`["1.1.1.1", "udp://1.1.1.1:0"]`, "dns.upstreams[1]: port must be"},
		{`["tls://dns.example:0"]`, "dns.upstreams[0]: port must be"},
		{`["https://dns.example:0/dns-query"]`, "dns.upstreams[0]: port must be"},
	} {
		t.Run(tc.upstreams, func(t *testing.T) {
			cfg, err := Parse([]byte("dns: {upstreams: " + tc.upstreams + "}\n"))
			if err != nil {
				t.Fatalf("a saved configuration must still load: %v", err)
			}
			if err := cfg.ValidateDraft(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
	for _, ok := range []string{`["1.1.1.1", "udp://1.1.1.1"]`, `["tls://dns.example:853"]`} {
		cfg, err := Parse([]byte("dns: {upstreams: " + ok + "}\n"))
		if err != nil {
			t.Fatal(err)
		}
		if err := cfg.ValidateDraft(); err != nil {
			t.Fatalf("%s: %v", ok, err)
		}
	}
}
