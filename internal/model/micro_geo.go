package model

import (
	"fmt"
	"slices"
)

const (
	// MicroGeoMaxSnapshotBytes bounds each imported catalog, independent of its expansion.
	MicroGeoMaxSnapshotBytes = 8 << 20
	// MicroGeoMaxSelections bounds country codes and GeoSite tags separately.
	MicroGeoMaxSelections = 8
	// MicroGeoMaxRules bounds each snapshot's expanded routing rules.
	MicroGeoMaxRules = 4096
	// MicroGeoMaxDomainBytes also bounds the total text in expanded GeoSite rules.
	MicroGeoMaxDomainBytes = 256 << 10
)

// MicroGeo pins optional local snapshots by SHA-256. A missing digest disables
// that source; applying a replacement digest is the only refresh operation.
type MicroGeo struct {
	Site string `yaml:"site,omitempty" json:"site,omitempty"`
	IP   string `yaml:"ip,omitempty" json:"ip,omitempty"`
}

// ValidMicroGeoDigest accepts only lowercase SHA-256, never an arbitrary path.
func ValidMicroGeoDigest(digest string) bool { return nativeRuleSetDigest.MatchString(digest) }

func (c *Config) validateMicroGeo() error {
	var input MicroGeo
	if c.MicroGeo != nil {
		input = *c.MicroGeo
	}
	if input.Site != "" && !ValidMicroGeoDigest(input.Site) {
		return fmt.Errorf("micro_geo.site: expected a lowercase SHA-256 digest")
	}
	if input.IP != "" && !ValidMicroGeoDigest(input.IP) {
		return fmt.Errorf("micro_geo.ip: expected a lowercase SHA-256 digest")
	}
	siteSelections, ipSelections := 0, 0
	for i, group := range c.Groups {
		if len(group.GeoSiteTags) != 0 {
			if input.Site == "" {
				return fmt.Errorf("groups[%d].geosite_tags: requires a micro_geo.site snapshot", i)
			}
			if len(group.Entries)+len(group.UDPPorts)+len(group.Countries) != 0 {
				return fmt.Errorf("groups[%d].geosite_tags: must be in a separate group without other selectors", i)
			}
			if err := ValidateGeoSiteTags(group.GeoSiteTags); err != nil {
				return fmt.Errorf("groups[%d].geosite_tags: %w", i, err)
			}
			siteSelections += len(group.GeoSiteTags)
		}
		if len(group.Countries) != 0 {
			if input.IP == "" {
				return fmt.Errorf("groups[%d].countries: country selectors require a micro_geo.ip snapshot", i)
			}
			for j, country := range group.Countries {
				if slices.Contains(group.Countries[:j], country) {
					return fmt.Errorf("groups[%d].countries[%d]: duplicate country", i, j)
				}
			}
			ipSelections += len(group.Countries)
		}
	}
	if siteSelections > MicroGeoMaxSelections {
		return fmt.Errorf("groups.geosite_tags: at most %d selections", MicroGeoMaxSelections)
	}
	if ipSelections > MicroGeoMaxSelections {
		return fmt.Errorf("groups.countries: at most %d selections", MicroGeoMaxSelections)
	}
	return nil
}
