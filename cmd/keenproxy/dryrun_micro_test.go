//go:build keenproxy_micro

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
	for _, name := range []string{"micro-demo.yaml", "demo.yaml"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join("..", "..", "examples", name))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "config.yaml")
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := dryRunOutput(path, "", dir, false, func(*model.Config) (netfilter.Topology, error) {
				if name == "demo.yaml" {
					t.Fatal("full profile reached topology discovery")
				}
				return netfilter.Topology{}, nil
			})
			if name == "demo.yaml" {
				if err == nil || !strings.Contains(err.Error(), "not valid for this build") {
					t.Fatalf("expected a variant rejection, got %v", err)
				}
			} else if err != nil || !bytes.Contains(out.SingBox, []byte(`"vless"`)) {
				t.Fatalf("micro demo did not compile a VLESS outbound: %v", err)
			}
		})
	}
}
