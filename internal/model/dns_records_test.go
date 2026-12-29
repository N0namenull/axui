package model

import (
	"fmt"
	"strings"
	"testing"
)

func draftWithRecords(records ...DNSRecord) *Config {
	c := &Config{DNS: DNS{Records: records}}
	c.Defaults()
	return c
}

func TestDNSRecordsValidateAcceptsContract(t *testing.T) {
	valid := []*Config{
		draftWithRecords(),
		draftWithRecords(
			DNSRecord{Name: "router.test", IP: "192.0.2.1"},
			DNSRecord{Name: "*.apps.test", IP: "192.0.2.53"},
			DNSRecord{Name: "xn--bcher-kva.test", IP: "10.0.0.1"},
			DNSRecord{Name: "local.test", IP: "169.254.9.9"},
			DNSRecord{Name: "*.test", IP: "192.0.2.1"},
			DNSRecord{Name: "trailing.test.", IP: "192.0.2.2"},
		),
	}
	for i, c := range valid {
		if err := c.ValidateDraft(); err != nil {
			t.Errorf("valid case %d rejected: %v", i, err)
		}
	}
	// 64 records is the limit; 65 must be rejected.
	many := make([]DNSRecord, 64)
	for i := range many {
		many[i] = DNSRecord{Name: fmt.Sprintf("r%d.test", i), IP: "192.0.2.1"}
	}
	if err := draftWithRecords(many...).ValidateDraft(); err != nil {
		t.Errorf("64 records rejected: %v", err)
	}
	many = append(many, DNSRecord{Name: "extra.test", IP: "192.0.2.1"})
	err := draftWithRecords(many...).ValidateDraft()
	if err == nil || !strings.Contains(err.Error(), "dns.records") {
		t.Errorf("65 records: want dns.records error, got %v", err)
	}
}

func TestDNSRecordsValidateRejectsBadInput(t *testing.T) {
	cases := []struct {
		name    string
		records []DNSRecord
		want    string
	}{
		{"IPv6 address", []DNSRecord{{Name: "a.test", IP: "fd00::1"}}, "dns.records[0].ip"},
		{"IPv4-in-IPv6", []DNSRecord{{Name: "a.test", IP: "::ffff:192.0.2.1"}}, "dns.records[0].ip"},
		{"multicast address", []DNSRecord{{Name: "a.test", IP: "224.0.0.1"}}, "dns.records[0].ip"},
		{"broadcast address", []DNSRecord{{Name: "a.test", IP: "255.255.255.255"}}, "dns.records[0].ip"},
		{"empty IP", []DNSRecord{{Name: "a.test", IP: ""}}, "dns.records[0].ip"},
		{"bare wildcard", []DNSRecord{{Name: "*", IP: "192.0.2.1"}}, "dns.records[0].name"},
		{"nested wildcard", []DNSRecord{{Name: "*.*.test", IP: "192.0.2.1"}}, "dns.records[0].name"},
		{"IP literal", []DNSRecord{{Name: "169.254.1.1", IP: "192.0.2.1"}}, "dns.records[0].name"},
		{"empty name", []DNSRecord{{Name: "", IP: "192.0.2.1"}}, "dns.records[0].name"},
		{"trailing space", []DNSRecord{{Name: "a b.test", IP: "192.0.2.1"}}, "dns.records[0].name"},
		{"numeric last label", []DNSRecord{{Name: "42", IP: "192.0.2.1"}}, "dns.records[0].name"},
		{"numeric wildcard suffix", []DNSRecord{{Name: "*.42", IP: "192.0.2.1"}}, "dns.records[0].name"},
		{
			"exact duplicate after normalization",
			[]DNSRecord{{Name: "a.test", IP: "192.0.2.1"}, {Name: "A.test.", IP: "192.0.2.2"}},
			"dns.records[1].name",
		},
		{
			"wildcard duplicates after normalization",
			[]DNSRecord{{Name: "*.a.test", IP: "192.0.2.1"}, {Name: "*.A.test.", IP: "192.0.2.2"}},
			"dns.records[1].name",
		},
		{
			"unicode name duplicates punycode twin",
			[]DNSRecord{{Name: "b\u00fccher.test", IP: "192.0.2.1"}, {Name: "xn--bcher-kva.test", IP: "192.0.2.2"}},
			"dns.records[1].name",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := draftWithRecords(tc.records...).ValidateDraft()
			if err == nil {
				t.Fatalf("accepted invalid records")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("want error mentioning %q, got %v", tc.want, err)
			}
		})
	}
}

func TestLocalDNSLookupResolution(t *testing.T) {
	// The zero index answers nothing.
	var zero DNS
	if _, ok := zero.LocalDNS().Lookup("anything.test"); ok {
		t.Error("empty DNS matched")
	}
	// Invalid records are skipped rather than answered.
	skipped := DNS{Records: []DNSRecord{{Name: "bad..name", IP: "192.0.2.1"}}}
	if _, ok := skipped.LocalDNS().Lookup("bad..name"); ok {
		t.Error("invalid record was indexed")
	}
	d := DNS{Records: []DNSRecord{
		{Name: "router.test", IP: "192.0.2.1"},
		{Name: "a.b.apps.test", IP: "192.0.2.10"},
		{Name: "*.b.apps.test", IP: "192.0.2.20"},
		{Name: "*.apps.test", IP: "192.0.2.30"},
		{Name: "B\u00dcCHER.test", IP: "192.0.2.40"},
	}}
	cases := []struct {
		name string
		want string
	}{
		{"router.test", "192.0.2.1"},
		{"ROUTER.test.", "192.0.2.1"},
		{"sub.router.test", ""},
		{"a.b.apps.test", "192.0.2.10"},
		{"other.b.apps.test", "192.0.2.20"},
		{"deep.c.b.apps.test", "192.0.2.20"},
		{"x.apps.test", "192.0.2.30"},
		{"xn--bcher-kva.test", "192.0.2.40"},
		{`bad\.apps.test`, ""},
		{"unknown.test", ""},
		{"b.apps.test", "192.0.2.30"},
		{"apps.test", ""},
		{"test", ""},
		{"", ""},
	}
	local := d.LocalDNS()
	for _, tc := range cases {
		got, ok := local.Lookup(tc.name)
		if tc.want == "" {
			if ok {
				t.Errorf("%q: unexpected match %s", tc.name, got)
			}
			continue
		}
		if !ok || got.String() != tc.want {
			t.Errorf("%q: want %s, got %s %v", tc.name, tc.want, got, ok)
		}
	}
}
