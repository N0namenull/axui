package compile

import (
	"encoding/json"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/model"
)

// A rule referencing a disabled link must still resolve to a block outbound.
func TestMicroProfileTransitions(t *testing.T) {
	cfg := &model.Config{
		Connections: []model.Connection{{ID: "proxy", Type: model.ConnLink, Link: "vless://11111111-2222-3333-4444-555555555555@203.0.113.10:443?security=tls&type=tcp&sni=edge.example"}},
		Groups:      []model.Group{{Name: "selected", Target: "proxy", Entries: []string{"203.0.113.81"}}},
	}
	cfg.Defaults()
	for _, want := range []string{"vless", "block", "vless"} {
		cfg.Connections[0].Disabled = want == "block"
		out, err := Compile(Input{Config: cfg, Micro: true, RuleSetDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		validation, err := ConnectionValidationConfig(cfg, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, raw := range [][]byte{out.SingBox, validation} {
			var doc map[string]any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			if got := outboundByTag(t, doc, "proxy")["type"]; got != want {
				t.Fatalf("proxy routes to %v, want %s", got, want)
			}
			for _, item := range doc["outbounds"].([]any) {
				if item.(map[string]any)["type"] == "selector" {
					t.Fatal("micro emitted an unsupported selector")
				}
			}
		}
	}
}

func outboundByTag(t *testing.T, doc map[string]any, tag string) map[string]any {
	t.Helper()
	for _, o := range doc["outbounds"].([]any) {
		out := o.(map[string]any)
		if out["tag"] == tag {
			return out
		}
	}
	t.Fatalf("outbound %q not found", tag)
	return nil
}
