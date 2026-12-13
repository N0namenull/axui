// Command geoip generates deterministic, synthetic country databases for the
// Micro memory experiment. It does not fetch or redistribute third-party data.
package main

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
	"github.com/ordo-systems/keen-proxy/internal/geoip"
	"github.com/ordo-systems/keen-proxy/internal/model"
)

var countries = [...]string{"US", "CA", "GB", "DE", "JP", "AU", "BR", "ZA"}

const initialIP = "203.0.113.84"
const refreshIP = "203.0.113.85"

func generate(path string, codes []string, perCountry int, matched string) error {
	tree, err := mmdbwriter.New(mmdbwriter.Options{
		BuildEpoch:   1767225600, // 2026-01-01 UTC
		DatabaseType: "KeenProxy-Synthetic-Country-v1", RecordSize: 24,
		IPVersion: 4, IncludeReservedNetworks: true,
	})
	if err != nil {
		return err
	}
	for i, code := range codes {
		value := mmdbtype.Map{"country": mmdbtype.Map{"iso_code": mmdbtype.String(code)}}
		for j := range perCountry {
			// Use nonadjacent /32s outside the test topology, so the tree cannot
			// merge adjacent equal-data prefixes. One US entry is a real probe.
			x := (i*perCountry + j) * 2
			addr := net.IPv4(198, 18, byte(x>>8), byte(x))
			if i == 0 && j == 0 {
				addr = net.ParseIP(matched)
			}
			if err := tree.Insert(&net.IPNet{IP: addr.To4(), Mask: net.CIDRMask(32, 32)}, value); err != nil {
				return err
			}
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	_, err = tree.WriteTo(f)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	db, err := geoip.Open(path)
	if err != nil {
		return err
	}
	defer db.Close()
	prefixes, err := db.PrefixesBounded(codes, model.MicroGeoMaxRules)
	if err != nil {
		return err
	}
	for _, code := range codes {
		if len(prefixes[code]) != perCountry {
			return fmt.Errorf("%s: expected %d distinct prefixes, got %d", code, perCountry, len(prefixes[code]))
		}
	}
	if db.Country(netip.MustParseAddr(matched)) != "US" {
		return fmt.Errorf("fixture control target %s is not classified as US", matched)
	}
	return nil
}

func run(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, size := range []struct {
		name       string
		codes      []string
		perCountry int
	}{
		{"small", countries[:1], 1},
		{"max", countries[:], model.MicroGeoMaxRules / len(countries)},
	} {
		if err := generate(filepath.Join(dir, "ip-"+size.name+"-initial.mmdb"), size.codes, size.perCountry, initialIP); err != nil {
			return err
		}
		if err := generate(filepath.Join(dir, "ip-"+size.name+"-refresh.mmdb"), size.codes, size.perCountry, refreshIP); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: geoip-fixture <output-dir>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
