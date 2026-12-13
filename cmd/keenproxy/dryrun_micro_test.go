package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/model"
	"github.com/ordo-systems/keen-proxy/internal/netfilter"
)

// A variant switch must fail before topology discovery, not leave the router
// running a management-only daemon after replacing the working installation.
func TestMicroDryRunProfiles(t *testing.T) {
	demo, err := os.ReadFile(filepath.Join("..", "..", "examples", "micro-demo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name         string
		data         []byte
		incompatible bool
	}{
		{name: "VLESS demo", data: demo},
		{name: "legacy profile", data: []byte(`
connections:
  - {id: legacy, type: link, link: "socks5://192.0.2.10:1080"}
`), incompatible: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := dryRunOutput(path, "", dir, false, func(*model.Config) (netfilter.Topology, error) {
				if tc.incompatible {
					t.Fatal("full profile reached topology discovery")
				}
				return netfilter.Topology{}, nil
			})
			if tc.incompatible {
				if err == nil || !strings.Contains(err.Error(), "not valid for this build") {
					t.Fatalf("expected a variant rejection, got %v", err)
				}
			} else if err != nil || !bytes.Contains(out.SingBox, []byte(`"vless"`)) {
				t.Fatalf("micro demo did not compile a VLESS outbound: %v", err)
			}
		})
	}
}
