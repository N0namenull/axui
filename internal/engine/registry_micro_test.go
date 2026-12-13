package engine

import (
	"context"
	"testing"
)

// TestMicroRegistryVLESS checks that the registry accepts VLESS TCP only.
func TestMicroRegistryVLESS(t *testing.T) {
	if BuildVariant != "micro" {
		t.Fatalf("BuildVariant = %q, want %q", BuildVariant, "micro")
	}

	valid := []byte(`{"log":{"disabled":true},` +
		`"outbounds":[{"type":"vless","tag":"v","server":"203.0.113.1","server_port":443,"uuid":"b831381d-6324-4d53-ad4f-8cda48b30811","packet_encoding":"xudp","tls":{"enabled":true,"server_name":"edge.example"}}]}`)
	if err := Validate(context.Background(), valid); err != nil {
		t.Fatalf("valid VLESS outbound rejected: %v", err)
	}

	rejected := map[string][]byte{
		"wireguard endpoint":   []byte(`{"endpoints":[{"type":"wireguard","tag":"awg","address":["10.77.0.2/32"],"private_key":"AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=","peers":[{"address":"127.0.0.1","port":51820,"public_key":"AgICAgICAgICAgICAgICAgICAgICAgICAgICAgICAgI=","allowed_ips":["0.0.0.0/0"]}]}]}`),
		"trojan outbound":      []byte(`{"log":{"disabled":true},"outbounds":[{"type":"trojan","tag":"t","server":"203.0.113.2","server_port":443,"password":"pw"}]}`),
		"shadowsocks outbound": []byte(`{"log":{"disabled":true},"outbounds":[{"type":"shadowsocks","tag":"ss","server":"203.0.113.3","server_port":8388,"method":"aes-256-gcm","password":"pw"}]}`),
		"selector outbound":    []byte(`{"log":{"disabled":true},"outbounds":[{"type":"selector","tag":"proxy","outbounds":["direct"]}]}`),
		"fakeip dns transport": []byte(`{"log":{"disabled":true},"dns":{"servers":[{"type":"keenproxy-fakeip","tag":"mapping","names":["selected.test"]}]}}`),
		"xhttp transport":      []byte(`{"log":{"disabled":true},"outbounds":[{"type":"vless","tag":"v","server":"203.0.113.1","server_port":443,"uuid":"b831381d-6324-4d53-ad4f-8cda48b30811","transport":{"type":"xhttp","mode":"packet-up"}}]}`),
	}
	for name, config := range rejected {
		if err := Validate(context.Background(), config); err == nil {
			t.Errorf("accepted excluded feature (%s); micro registry must reject it", name)
		}
	}
}
