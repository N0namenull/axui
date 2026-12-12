//go:build keenproxy_micro

package model

import (
	"fmt"

	"github.com/ordo-systems/keen-proxy/internal/links"
)

// Micro reports whether this build is the keenproxy_micro variant.
const Micro = true

// microMemoryBudget limits the saved configuration so the measured daemon can
// stay inside its 128 MiB router budget. These are hard ceilings: an
// over-budget configuration is rejected, never truncated.
const (
	microMaxGroups   = 16
	microMaxEntries  = 1024 // summed across groups, including disabled markers
	microMaxNetworks = 32
	microMaxClients  = 128
)

// ValidateVariant rejects configurations the micro build cannot serve within
// its memory budget. It runs after Validate so only structurally valid input
// reaches these rules. full and lite builds keep a no-op implementation in
// variant_default.go.
//
// micro permits zero or one connection and only a standalone VLESS TCP link
// (Disabled keeps the profile without activating it). It rejects every other
// protocol, detour, fallback, subscription, filter, preset, GeoSite, Native SRS,
// FakeIP, country/category selector, NDMS and OpenWrt scope feature, and every
// enabled GeoIP database.
func (c *Config) ValidateVariant() error {
	if len(c.Connections) > 1 {
		return fmt.Errorf("connections: micro supports at most one connection, got %d", len(c.Connections))
	}
	for i := range c.Connections {
		cn := &c.Connections[i]
		where := fmt.Sprintf("connections[%d] %q", i, cn.ID)
		if cn.Type != ConnLink {
			return fmt.Errorf("%s: type %q is not supported in micro; only link is allowed", where, cn.Type)
		}
		out, err := links.Parse(cn.Link)
		if err != nil || out["type"] != "vless" || out["transport"] != nil {
			return fmt.Errorf("%s: link: only a VLESS TCP link is allowed in micro", where)
		}
		if cn.Detour != "" {
			return fmt.Errorf("%s: detour is not supported in micro", where)
		}
		if cn.Fallback != "" {
			return fmt.Errorf("%s: fallback is not supported in micro", where)
		}
		if cn.Subscription != "" {
			return fmt.Errorf("%s: subscription is not supported in micro", where)
		}
	}
	if c.OpenWrtScope != nil {
		return fmt.Errorf("openwrt_scope: is not supported in micro")
	}
	if c.NDMSPolicy != "" || len(c.NDMSProfiles) != 0 || c.NDMSInheritUnassigned {
		return fmt.Errorf("ndms_policy: is not supported in micro")
	}
	if len(c.Filters.Sources) != 0 || len(c.Filters.Exceptions) != 0 {
		return fmt.Errorf("filters: are not supported in micro")
	}
	if len(c.LocalPresets) != 0 {
		return fmt.Errorf("local_presets: are not supported in micro")
	}
	if c.GeoSiteURL != "" {
		return fmt.Errorf("geosite_url: is not supported in micro")
	}
	if len(c.NativeRuleSets) != 0 {
		return fmt.Errorf("native_rule_sets: are not supported in micro")
	}
	if len(c.Subscriptions) != 0 {
		return fmt.Errorf("subscriptions: are not supported in micro")
	}
	for i, d := range c.GeoIP.Databases {
		if d.Enabled {
			return fmt.Errorf("geoip.databases[%d] %q: must be disabled in micro", i, d.ID)
		}
	}
	if len(c.Groups) > microMaxGroups {
		return fmt.Errorf("groups: at most %d groups in micro, got %d", microMaxGroups, len(c.Groups))
	}
	entries := 0
	for i, g := range c.Groups {
		where := fmt.Sprintf("groups[%d]", i)
		if g.Preset != nil {
			return fmt.Errorf("%s: preset is not supported in micro", where)
		}
		if g.FakeIP {
			return fmt.Errorf("%s: fake_ip is not supported in micro", where)
		}
		if g.Except {
			return fmt.Errorf("%s: except is not supported in micro", where)
		}
		if len(g.Countries) != 0 || len(g.DisabledCountries) != 0 {
			return fmt.Errorf("%s: country selectors are not supported in micro", where)
		}
		if len(g.Categories) != 0 || len(g.DisabledCategories) != 0 {
			return fmt.Errorf("%s: category selectors are not supported in micro", where)
		}
		if len(g.NativeRuleSets) != 0 {
			return fmt.Errorf("%s: native_rule_sets are not supported in micro", where)
		}
		if len(g.NDMSProfiles) != 0 {
			return fmt.Errorf("%s: ndms_profiles are not supported in micro", where)
		}
		entries += len(g.Entries) + len(g.DisabledEntries)
	}
	if entries > microMaxEntries {
		return fmt.Errorf("groups: at most %d entries in micro, got %d", microMaxEntries, entries)
	}
	if len(c.Networks) > microMaxNetworks {
		return fmt.Errorf("networks: at most %d networks in micro, got %d", microMaxNetworks, len(c.Networks))
	}
	if len(c.Clients) > microMaxClients {
		return fmt.Errorf("clients: at most %d clients in micro, got %d", microMaxClients, len(c.Clients))
	}
	return nil
}
