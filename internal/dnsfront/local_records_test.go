package dnsfront

import (
	"net/netip"
	"testing"

	"github.com/miekg/dns"
)

func recordResolver(ip string) *Server {
	addr := netip.MustParseAddr(ip)
	return New(Config{
		LocalRecord: func(string) (netip.Addr, bool) { return addr, true },
		Blocked:     func(string) bool { return true },
	})
}

func recordQuestion(name string, qtype uint16) *dns.Msg {
	m := new(dns.Msg)
	m.SetQuestion(dns.Fqdn(name), qtype)
	return m
}

func TestResolveLocalRecordAnswersA(t *testing.T) {
	s := recordResolver("192.0.2.53")
	resp := s.Resolve(t.Context(), recordQuestion("router.test", dns.TypeA))
	if resp.Rcode != dns.RcodeSuccess {
		t.Fatalf("rcode = %s", dns.RcodeToString[resp.Rcode])
	}
	if len(resp.Answer) != 1 {
		t.Fatalf("answers = %d, want 1", len(resp.Answer))
	}
	a, ok := resp.Answer[0].(*dns.A)
	if !ok {
		t.Fatalf("answer type %T", resp.Answer[0])
	}
	if a.Hdr.Rrtype != dns.TypeA || a.Hdr.Class != dns.ClassINET {
		t.Errorf("header = %d/%d, want A/INET", a.Hdr.Rrtype, a.Hdr.Class)
	}
	if a.Hdr.Ttl != 60 {
		t.Errorf("ttl = %d, want 60", a.Hdr.Ttl)
	}
	if a.A.String() != "192.0.2.53" {
		t.Errorf("address = %s", a.A)
	}
}

func TestResolveLocalRecordOwnsOtherQtypes(t *testing.T) {
	// A matching local record owns all query types: non-A answers are
	// empty NOERROR, never an upstream or block response.
	for _, qtype := range []uint16{dns.TypeAAAA, dns.TypeHTTPS, dns.TypeCNAME, dns.TypeTXT} {
		s := recordResolver("192.0.2.53")
		resp := s.Resolve(t.Context(), recordQuestion("router.test", qtype))
		if resp.Rcode != dns.RcodeSuccess {
			t.Errorf("qtype %d: rcode = %s", qtype, dns.RcodeToString[resp.Rcode])
		}
		if len(resp.Answer) != 0 {
			t.Errorf("qtype %d: answers = %d, want none", qtype, len(resp.Answer))
		}
	}
}

func TestResolveCanaryBeatsLocalRecord(t *testing.T) {
	// The enabled Firefox canary stays NXDOMAIN even when the name also has
	// a local record; other local names answer normally.
	s := recordResolver("192.0.2.53")
	s.cfg.BlockReason = func(name string) string {
		if name == "use-application-dns.net." {
			return "firefox-canary"
		}
		return ""
	}
	resp := s.Resolve(t.Context(), recordQuestion("use-application-dns.net", dns.TypeA))
	if resp.Rcode != dns.RcodeNameError {
		t.Errorf("canary name: rcode = %s, want NXDOMAIN", dns.RcodeToString[resp.Rcode])
	}
	resp = s.Resolve(t.Context(), recordQuestion("router.test", dns.TypeA))
	if resp.Rcode != dns.RcodeSuccess || len(resp.Answer) != 1 {
		t.Errorf("local record: rcode=%s answers=%d", dns.RcodeToString[resp.Rcode], len(resp.Answer))
	}
}
