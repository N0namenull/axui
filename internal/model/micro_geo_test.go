package model

import (
	"fmt"
	"strings"
	"testing"
)

func TestMicroGeoDraftSelectors(t *testing.T) {
	digest := strings.Repeat("a", 64)
	base := &Config{}
	base.Defaults()
	if base.MicroGeo != nil {
		t.Fatal("fresh Micro config enabled a Geo snapshot")
	}
	base.MicroGeo = &MicroGeo{Site: digest, IP: digest}
	base.Groups = []Group{
		{Name: "Domain categories", Target: TargetDirect, GeoSiteTags: []string{"test"}},
		{Name: "Countries", Target: TargetBlock, Countries: []string{"US"}},
	}
	if err := base.ValidateDraft(); err != nil {
		t.Fatalf("independent Geo selectors rejected: %v", err)
	}
	for _, tc := range []struct {
		name, field string
		edit        func(*Config)
	}{
		{"missing site", "groups[0].geosite_tags", func(c *Config) { c.MicroGeo.Site = "" }},
		{"missing ip", "groups[1].countries", func(c *Config) { c.MicroGeo.IP = "" }},
		{"wrong digest", "micro_geo.site", func(c *Config) { c.MicroGeo.Site = "../catalog" }},
		{"mixed group", "groups[0].geosite_tags", func(c *Config) { c.Groups[0].Entries = []string{"example.com"} }},
		{"too many tags", "groups.geosite_tags", func(c *Config) {
			c.Groups[0].GeoSiteTags = nil
			for i := 0; i <= MicroGeoMaxSelections; i++ {
				c.Groups[0].GeoSiteTags = append(c.Groups[0].GeoSiteTags, fmt.Sprintf("cat-%d", i))
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base.Clone()
			tc.edit(cfg)
			if err := cfg.ValidateDraft(); err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("expected rejection naming %s: %v", tc.field, err)
			}
		})
	}
}
