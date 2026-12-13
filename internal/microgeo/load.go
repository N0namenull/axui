package microgeo

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/ordo-systems/keen-proxy/internal/geoip"
	"github.com/ordo-systems/keen-proxy/internal/model"
	"github.com/ordo-systems/keen-proxy/internal/resourceexchange"
)

// Rules is an immutable selection from the two validated snapshots. Shared
// tags are expanded once, irrespective of how many routing groups use them.
type Rules struct {
	Sites     map[string]Domains
	Countries map[string][]netip.Prefix
}

// Domains retains the source catalog's exact and suffix match semantics.
type Domains struct{ Exact, Suffix []string }

// Load prepares all active selectors before the routing transaction. Errors
// leave the previous rules untouched. Database readers do not survive loading.
func Load(ctx context.Context, configPath string, cfg *model.Config) (*Rules, error) {
	if cfg.MicroGeo == nil || *cfg.MicroGeo == (model.MicroGeo{}) {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var tags, countries []string
	for _, g := range cfg.Groups {
		if g.Disabled {
			continue
		}
		for _, tag := range g.GeoSiteTags {
			if !slices.Contains(tags, tag) {
				tags = append(tags, tag)
			}
		}
		for cc := range g.ActiveCountries() {
			if !slices.Contains(countries, cc) {
				countries = append(countries, cc)
			}
		}
	}
	rules := new(Rules)
	if cfg.MicroGeo.Site != "" {
		sites, err := siteRules(configPath, cfg.MicroGeo.Site, tags)
		if err != nil {
			return nil, err
		}
		rules.Sites = sites
	}
	if cfg.MicroGeo.IP != "" {
		prefixes, err := countryRules(configPath, cfg.MicroGeo.IP, countries)
		if err != nil {
			return nil, err
		}
		rules.Countries = prefixes
	}
	return rules, ctx.Err()
}

func siteRules(configPath, digest string, tags []string) (map[string]Domains, error) {
	f, size, err := open(configPath, "site", digest)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	catalog, err := resourceexchange.ReadGeoSite(f, size)
	if err != nil {
		return nil, fmt.Errorf("%w: micro_geo.site: invalid catalog", ErrSnapshot)
	}
	out := make(map[string]Domains, len(tags))
	count, bytes := model.MicroGeoMaxRules, model.MicroGeoMaxDomainBytes
	for _, tag := range tags {
		if count == 0 || bytes == 0 {
			return nil, fmt.Errorf("%w: micro_geo.site: expanded domain budget exceeded", ErrSnapshot)
		}
		rule, err := catalog.CompileBounded([]string{tag}, count, bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: micro_geo.site: %w", ErrSnapshot, err)
		}
		for _, group := range [][]string{rule.Domain, rule.DomainSuffix} {
			count -= len(group)
			for _, value := range group {
				bytes -= len(value) + 1
			}
		}
		out[tag] = Domains{Exact: rule.Domain, Suffix: rule.DomainSuffix}
	}
	return out, nil
}

func countryRules(configPath, digest string, countries []string) (map[string][]netip.Prefix, error) {
	f, _, err := open(configPath, "ip", digest)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	db, err := geoip.Open(f.Name())
	if err != nil {
		return nil, fmt.Errorf("%w: micro_geo.ip: invalid country MMDB", ErrSnapshot)
	}
	defer db.Close()
	if len(countries) == 0 {
		return nil, nil
	}
	prefixes, err := db.PrefixesBounded(countries, model.MicroGeoMaxRules)
	if err != nil {
		return nil, fmt.Errorf("%w: micro_geo.ip: could not expand countries %s within the prefix budget: %w", ErrSnapshot, strings.Join(countries, ", "), err)
	}
	return prefixes, nil
}
