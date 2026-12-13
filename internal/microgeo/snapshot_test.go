package microgeo

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/maxmind/mmdbwriter"
	"github.com/maxmind/mmdbwriter/mmdbtype"
	"github.com/ordo-systems/keen-proxy/internal/model"
	"google.golang.org/protobuf/encoding/protowire"
)

func field(b []byte, n protowire.Number, value []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(b, n, protowire.BytesType), value)
}

func testSite(tag, value string, kind uint64) []byte {
	domain := protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), kind)
	return field(nil, 1, field(field(nil, 1, []byte(tag)), 2, field(domain, 2, []byte(value))))
}

func testCountryDB(t *testing.T) []byte {
	t.Helper()
	db, err := mmdbwriter.New(mmdbwriter.Options{DatabaseType: "test-country", IPVersion: 4, IncludeReservedNetworks: true})
	if err != nil {
		t.Fatal(err)
	}
	_, block, err := net.ParseCIDR("192.0.2.0/24")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Insert(block, mmdbtype.Map{"country": mmdbtype.Map{"iso_code": mmdbtype.String("US")}}); err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if _, err := db.WriteTo(&raw); err != nil {
		t.Fatal(err)
	}
	return raw.Bytes()
}

func TestSnapshotSelectionsAndCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	siteBytes := testSite("sample", "routed.example", 2)
	site, err := Stage(t.Context(), path, "site", bytes.NewReader(siteBytes))
	if err != nil || site != fmt.Sprintf("%x", sha256.Sum256(siteBytes)) {
		t.Fatalf("site staging: %q, %v", site, err)
	}
	ip, err := Stage(t.Context(), path, "ip", bytes.NewReader(testCountryDB(t)))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &model.Config{MicroGeo: &model.MicroGeo{Site: site, IP: ip}, Groups: []model.Group{
		{GeoSiteTags: []string{"sample"}},
		{Countries: []string{"US"}},
	}}
	rules, err := Load(t.Context(), path, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rules.Sites["sample"].Suffix, []string{"routed.example"}) ||
		!slices.Equal(rules.Countries["US"], []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}) {
		t.Fatalf("selected rules: %+v", rules)
	}
	cfg.Groups[1].Countries = []string{"CA"}
	if _, err := Load(t.Context(), path, cfg); !errors.Is(err, ErrSnapshot) {
		t.Fatalf("missing country must reject activation: %v", err)
	}
	cfg.Groups[1].Countries = []string{"US"}
	cfg.Groups[0].GeoSiteTags = []string{"other"}
	if _, err := Load(t.Context(), path, cfg); !errors.Is(err, ErrSnapshot) {
		t.Fatalf("missing category must reject activation: %v", err)
	}
	cfg.Groups[0].GeoSiteTags = []string{"sample"}
	if err := os.WriteFile(filepath.Join(snapshotDir(path, "site"), site), testSite("sample", "changed.example", 3), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(t.Context(), path, cfg); !errors.Is(err, ErrSnapshot) {
		t.Fatalf("changed snapshot under old digest must reject activation: %v", err)
	}
	cfg.MicroGeo = nil
	cfg.Groups = nil
	if rules, err := Load(t.Context(), path, cfg); rules != nil || err != nil {
		t.Fatalf("disabled sources must not require snapshots: %+v, %v", rules, err)
	}
}
