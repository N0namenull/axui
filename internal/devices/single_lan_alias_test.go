package devices

import (
	"errors"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

const arpTestHeader = "IP address HW type Flags HW address Mask Device\n"
const arpTestRow = "192.0.2.10 0x1 0x2 02:00:00:00:00:01 * br0\n"

func TestReadARPRejectsFailedScan(t *testing.T) {
	overlong := strings.Repeat("x", 128<<10) + "\n"
	for _, tt := range []struct {
		name, arp string
		wantErr   bool
	}{
		{name: "empty table", arp: arpTestHeader},
		{name: "overlong header", arp: overlong + arpTestRow, wantErr: true},
		{name: "overlong after valid row", arp: arpTestHeader + arpTestRow + overlong, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "arp")
			if err := os.WriteFile(path, []byte(tt.arp), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadARP(path, []string{"br0"}, false)
			if (err != nil) != tt.wantErr || len(got.Unique)+len(got.Multiple) != 0 {
				t.Errorf("ReadARP = %+v, %v; want no neighbors, scan error=%t", got, err, tt.wantErr)
			}
		})
	}
}

func TestParseARPDiscardsPartialRead(t *testing.T) {
	readErr := errors.New("synthetic read failure")
	for _, contents := range []string{"", arpTestHeader + arpTestRow} {
		arp := io.MultiReader(strings.NewReader(contents), iotest.ErrReader(readErr))
		got, err := parseARP(arp, []string{"br0"}, false)
		if !errors.Is(err, readErr) || !reflect.DeepEqual(got, Neighbors{}) {
			t.Errorf("parseARP after %d bytes = %+v, %v; want no snapshot and the reader error", len(contents), got, err)
		}
	}
	arp := io.MultiReader(strings.NewReader(arpTestHeader+arpTestRow), iotest.ErrReader(readErr))
	if got := ParseARP(arp, []string{"br0"}, false); !reflect.DeepEqual(got, Neighbors{}) {
		t.Errorf("failed read returned partial ARP snapshot: %+v", got)
	}
}

func TestParseARPSingleLANKeepsOnlyDistinctNonPrimaryAliases(t *testing.T) {
	const mac = "02:00:00:00:00:01"
	rows := []string{
		"192.0.2.13 0x1 0x2 " + mac + " * br0\n",
		"192.0.2.11 0x1 0x2 " + mac + " * br0\n",
		arpTestRow,
		"192.0.2.13 0x1 0x2 " + mac + " * br0\n",
		"192.0.2.15 0x1 0x0 " + mac + " * br0\n",
		"192.0.2.16 0x1 0x2 " + mac + " * wan0\n",
		"192.0.2.20 0x1 0x2 02:00:00:00:00:02 * br0\n",
		"192.0.2.20 0x1 0x2 02:00:00:00:00:02 * br0\n",
	}
	primary := ARPBinding{IP: netip.MustParseAddr("192.0.2.10"), Interface: "br0"}
	wantAliases := map[string][]ARPBinding{mac: {
		{IP: netip.MustParseAddr("192.0.2.11"), Interface: "br0"},
		{IP: netip.MustParseAddr("192.0.2.13"), Interface: "br0"},
	}}
	for range 2 {
		got := ParseARP(strings.NewReader(arpTestHeader+strings.Join(rows, "")+arpTestRow), []string{"br0"}, false)
		if got.Unique[mac] != primary || len(got.Multiple) != 0 || !reflect.DeepEqual(got.Aliases, wantAliases) {
			t.Errorf("single-LAN snapshot = %+v; want primary %v, aliases %v, no Multiple", got, primary, wantAliases)
		}
		slices.Reverse(rows)
	}
}

func TestIPv4OwnersWithAliasesDistinguishesClaims(t *testing.T) {
	const (
		mac1 = "02:00:00:00:00:01"
		mac2 = "02:00:00:00:00:02"
		arp  = `IP address HW type Flags HW address Mask Device
192.0.2.10 0x1 0x2 02:00:00:00:00:01 * br0
192.0.2.11 0x1 0x2 02:00:00:00:00:01 * br0
192.0.2.12 0x1 0x2 02:00:00:00:00:01 * br0
192.0.2.10 0x1 0x2 02:00:00:00:00:02 * br0
192.0.2.13 0x1 0x2 02:00:00:00:00:02 * br0
`
	)
	neighbors := ParseARP(strings.NewReader(arp), []string{"br0"}, false)
	base := IPv4Owners(neighbors)
	with := IPv4OwnersWithAliases(neighbors)
	shared := netip.MustParseAddr("192.0.2.10")
	alias := netip.MustParseAddr("192.0.2.11")
	if len(base) != 2 || base[netip.MustParseAddr("192.0.2.12")] != mac1 || base[netip.MustParseAddr("192.0.2.13")] != mac2 {
		t.Fatalf("single-address consumers should see only primary addresses: %+v", base)
	}
	if owner, found := with[shared]; !found || owner != "" || with[alias] != mac1 {
		t.Fatalf("expected a conflicting and an unambiguous alias: %+v", with)
	}
}
