//go:build keenproxy_micro

package model

import "testing"

// TestMicroValidateVariant pins the micro configuration contract: one standalone
// VLESS TCP link plus bounded domain/IP rules pass; every excluded feature and
// every memory-budget ceiling is rejected with a field path.
func TestMicroValidateVariant(t *testing.T) {
	valid := func() *Config {
		cfg := &Config{
			Connections: []Connection{{
				ID: "proxy", Type: ConnLink,
				Link: "vless://b831381d-6324-4d53-ad4f-8cda48b30811@203.0.113.10:443?security=reality&sni=www.microsoft.com&pbk=tvZ2YiYXOGqFTXOZAqXFFaMhL1ABrjt1ggskfbbPVDU&sid=6ba85179&fp=chrome&type=tcp#micro",
			}},
			Groups: []Group{{Name: "tunnel", Target: "proxy", Entries: []string{"example.com", "198.51.100.0/24"}}},
			// Fresh configs create enabled built-ins; the installer YAML for
			// micro explicitly disables them.
			GeoIP: GeoIP{Databases: []GeoIPDatabase{{ID: "dbip", Enabled: false}}},
		}
		cfg.Defaults()
		if err := cfg.Validate(); err != nil {
			t.Fatalf("base config invalid: %v", err)
		}
		return cfg
	}
	if err := valid().ValidateVariant(); err != nil {
		t.Fatalf("valid micro config rejected: %v", err)
	}
	empty := &Config{GeoIP: GeoIP{Databases: []GeoIPDatabase{{ID: "dbip", Enabled: false}}}}
	empty.Defaults()
	if err := empty.Validate(); err != nil {
		t.Fatalf("empty config invalid: %v", err)
	}
	if err := empty.ValidateVariant(); err != nil {
		t.Fatalf("empty config rejected: %v", err)
	}

	cases := []struct {
		name string
		mut  func(*Config)
		want string
	}{
		{"second connection", func(c *Config) {
			c.Connections = append(c.Connections, Connection{ID: "second", Type: ConnLink, Link: "vless://11111111-2222-3333-4444-555555555555@203.0.113.11:443?security=none"})
		}, "connections"},
		{"wireguard type", func(c *Config) {
			c.Connections[0].Type = ConnWireGuard
		}, "connections[0]"},
		{"amneziawg type", func(c *Config) {
			c.Connections[0] = Connection{ID: "proxy", Type: ConnAmneziaWG, AmneziaWG: "[Interface]\nPrivateKey = yAnPBz8MfwAAcP/TeWzYt7qo0JfOgOEh2t8Qn7QzpU0=\nAddress = 10.77.0.2/32\nMTU = 1280\n\n[Peer]\nPublicKey = wMjIyiHEwH6BmG3jZ0hR8YyY4JzP4b0YcJ0Y0b0YpU0=\nEndpoint = 203.0.113.10:51820\nAllowedIPs = 0.0.0.0/0\n"}
		}, "connections[0]"},
		{"non-VLESS link", func(c *Config) {
			c.Connections[0].Link = "trojan://pw@203.0.113.10:443#x"
		}, "connections[0]"},
		{"disabled VLESS WebSocket", func(c *Config) {
			c.Connections[0].Disabled = true
			c.Connections[0].Link = "vless://11111111-2222-3333-4444-555555555555@203.0.113.10:443?type=ws"
		}, "connections[0]"},
		{"raw singbox type", func(c *Config) { c.Connections[0].Type = ConnSingBox }, "connections[0]"},
		{"detour", func(c *Config) { c.Connections[0].Detour = "x" }, "detour"},
		{"fallback", func(c *Config) { c.Connections[0].Fallback = "x" }, "fallback"},
		{"subscription", func(c *Config) { c.Connections[0].Subscription = "feed" }, "subscription"},
		{"subscriptions", func(c *Config) {
			c.Subscriptions = []Subscription{{ID: "feed", URL: "https://example.invalid/feed"}}
		}, "subscriptions"},
		{"filters", func(c *Config) { c.Filters.Sources = []FilterSource{{ID: "f"}} }, "filters"},
		{"local presets", func(c *Config) { c.LocalPresets = []LocalPreset{{ID: "p"}} }, "local_presets"},
		{"geosite", func(c *Config) { c.GeoSiteURL = "https://example.invalid/geosite.srs" }, "geosite_url"},
		{"native rule sets", func(c *Config) { c.NativeRuleSets = []NativeRuleSet{{ID: "n"}} }, "native_rule_sets"},
		{"enabled geoip", func(c *Config) { c.GeoIP.Databases = []GeoIPDatabase{{ID: "dbip", Enabled: true}} }, "geoip.databases[0]"},
		{"openwrt scope", func(c *Config) { c.OpenWrtScope = &OpenWrtScope{} }, "openwrt_scope"},
		{"ndms profiles", func(c *Config) { c.NDMSProfiles = []NDMSProfile{{ID: "p"}} }, "ndms_policy"},
		{"group preset", func(c *Config) { c.Groups[0].Preset = &Preset{ID: "p"} }, "groups[0]"},
		{"group fakeip", func(c *Config) { c.Groups[0].FakeIP = true }, "fake_ip"},
		{"group except", func(c *Config) { c.Groups[0].Except = true }, "except"},
		{"group countries", func(c *Config) { c.Groups[0].Countries = []string{"RU"} }, "country"},
		{"group categories", func(c *Config) { c.Groups[0].Categories = []string{"RU-BLOCKED"} }, "category"},
		{"group native rule sets", func(c *Config) { c.Groups[0].NativeRuleSets = []string{"n"} }, "native_rule_sets"},
		{"group ndms profiles", func(c *Config) { c.Groups[0].NDMSProfiles = []string{"p"} }, "ndms_profiles"},
		{"group limit", func(c *Config) {
			for i := 0; i <= microMaxGroups; i++ {
				c.Groups = append(c.Groups, Group{Name: "g", Target: TargetBlock})
			}
		}, "groups"},
		{"entries limit", func(c *Config) {
			c.Groups[0].Entries = make([]string, microMaxEntries+1)
		}, "entries"},
		{"network limit", func(c *Config) {
			for i := 0; i <= microMaxNetworks; i++ {
				c.Networks = append(c.Networks, Network{Name: "n", CIDR: "192.0.2.0/24"})
			}
		}, "networks"},
		{"clients limit", func(c *Config) {
			for i := 0; i <= microMaxClients; i++ {
				c.Clients = append(c.Clients, Client{Name: "c", MAC: "02:00:00:00:00:01"})
			}
		}, "clients"},
	}
	for _, tc := range cases {
		cfg := valid()
		tc.mut(cfg)
		err := cfg.ValidateVariant()
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
			continue
		}
		if !contains(err.Error(), tc.want) {
			t.Errorf("%s: error %q does not name %q", tc.name, err, tc.want)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
