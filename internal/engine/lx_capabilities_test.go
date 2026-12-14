package engine

import (
	"context"
	"strings"
	"testing"
)

func TestValidateRejectsUnsupportedVLESSEncryption(t *testing.T) {
	raw := []byte(`{"log":{"disabled":true},"outbounds":[{"type":"vless","tag":"v","server":"203.0.113.1","server_port":443,"uuid":"11111111-2222-3333-4444-555555555555","encryption":"mlkem768x25519plus.nope.0rtt.aMVnCpOnew7ZP35GkyCEsK90FCNRjSyacboJFaSlMBM"}]}`)
	err := Validate(context.Background(), raw)
	if err == nil || !strings.Contains(err.Error(), "encryption") {
		t.Fatalf("unsupported VLESS encryption: %v", err)
	}
}

func TestValidateREALITYKeyShare(t *testing.T) {
	valid := []byte(`{"log":{"disabled":true},"outbounds":[{"type":"vless","tag":"v","server":"203.0.113.1","server_port":443,"uuid":"11111111-2222-3333-4444-555555555555","tls":{"enabled":true,"server_name":"www.example.com","utls":{"enabled":true,"fingerprint":"chrome"},"reality":{"enabled":true,"public_key":"aMVnCpOnew7ZP35GkyCEsK90FCNRjSyacboJFaSlMBM","short_id":"ab","key_share":"hybrid"},"fragment":true,"record_fragment":false}}]}`)
	if err := Validate(context.Background(), valid); err != nil {
		t.Fatal(err)
	}
	invalid := []byte(`{"log":{"disabled":true},"outbounds":[{"type":"vless","tag":"v","server":"203.0.113.1","server_port":443,"uuid":"11111111-2222-3333-4444-555555555555","tls":{"enabled":true,"server_name":"www.example.com","utls":{"enabled":true,"fingerprint":"chrome"},"reality":{"enabled":true,"public_key":"aMVnCpOnew7ZP35GkyCEsK90FCNRjSyacboJFaSlMBM","short_id":"ab","key_share":"classic"}}}]}`)
	err := Validate(context.Background(), invalid)
	if err == nil || !strings.Contains(err.Error(), "key_share") {
		t.Fatalf("classic key_share: %v", err)
	}
}
