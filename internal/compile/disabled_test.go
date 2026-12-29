package compile

import (
	"testing"

	"github.com/n0namenull/axui/internal/model"
)

func TestLocalRecordExcludesOnlyOwnedNamesFromRefresh(t *testing.T) {
	c := &model.Config{Groups: []model.Group{{Name: "home", Target: "direct", Entries: []string{"home.test", "a.lan.test"}}}}
	c.DNS.Records = []model.DNSRecord{{Name: "home.test", IP: "192.0.2.1"}, {Name: "*.lan.test", IP: "192.0.2.2"}}
	m := NewDomainMatcher(c)
	if len(m.Roots()) != 0 || m.Match("home.test.") || m.Match("a.lan.test") || !m.Match("child.home.test") {
		t.Fatal("local records did not preserve the upstream boundary")
	}
}

func TestLegacyLoopbackNeverArmsTProxy(t *testing.T) {
	c := &model.Config{}
	c.Defaults()
	c.LAN.Interface = "lo"
	for _, mode := range []model.InterceptMode{model.InterceptRedirect, model.InterceptTProxy} {
		c.Intercept.Mode = mode
		out, err := Compile(Input{Config: c, RuleSetDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if out.Plan.Interfaces == nil || (len(out.Plan.Interfaces) == 0) != (mode == model.InterceptTProxy) {
			t.Fatalf("%s ingress: %#v", mode, out.Plan.Interfaces)
		}
	}
}

func TestDisabledPresetHasNoDNSOrRouting(t *testing.T) {
	c := &model.Config{Groups: []model.Group{{Name: "installed but off", Target: "direct", Disabled: true, Entries: []string{"example.com"}}}}
	c.Defaults()
	if len(DomainNames(c)) != 0 || MatchesDomain(c, "example.com") || len(DNSRuleSets(c, nil)) != 0 {
		t.Fatal("disabled preset participates in DNS")
	}
	sets, block, routed, _ := groupRuleSets(c, t.TempDir(), t.TempDir(), "", nil)
	if len(sets)+len(block)+len(routed) != 0 {
		t.Fatal("disabled preset compiled")
	}
	c.Groups[0].Disabled = false
	if len(DomainNames(c)) != 1 {
		t.Fatal("enabled preset missing")
	}
}
