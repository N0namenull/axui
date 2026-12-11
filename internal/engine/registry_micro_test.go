//go:build keenproxy_micro

package engine

import (
	"context"
	"testing"
)

// TestMicroRegistryAWGOnly pins the keenproxy_micro contract: the AWG endpoint
// validates, while server protocols, selector groups, and FakeIP are rejected
// and QUIC is absent.
func TestMicroRegistryAWGOnly(t *testing.T) {
	if BuildVariant != "micro" {
		t.Fatalf("BuildVariant = %q, want %q", BuildVariant, "micro")
	}
	if quicIncluded {
		t.Error("quicIncluded = true, want false")
	}

	valid := []byte(`{"log":{"disabled":true},"endpoints":[{"type":"wireguard","tag":"awg","address":["10.77.0.2/32"],"private_key":"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=","peers":[{"address":"127.0.0.1","port":51820,"public_key":"AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI=","allowed_ips":["0.0.0.0/0"]}]}]}`)
	if err := Validate(context.Background(), valid); err != nil {
		t.Fatalf("valid AWG endpoint rejected: %v", err)
	}

	rejected := map[string][]byte{
		"vless outbound":        []byte(`{"log":{"disabled":true},"outbounds":[{"type":"vless","tag":"v","server":"203.0.113.1","server_port":443,"uuid":"b831381d-6324-4d53-ad4f-8cda48b30811"}]}`),
		"selector outbound":     []byte(`{"log":{"disabled":true},"outbounds":[{"type":"selector","tag":"proxy","outbounds":["direct"]}]}`),
		"fakeip dns transport":  []byte(`{"log":{"disabled":true},"dns":{"servers":[{"type":"keenproxy-fakeip","tag":"mapping","names":["selected.test"]}]}}`),
	}
	for name, config := range rejected {
		if err := Validate(context.Background(), config); err == nil {
			t.Errorf("accepted excluded feature (%s); micro registry must reject it", name)
		}
	}
}