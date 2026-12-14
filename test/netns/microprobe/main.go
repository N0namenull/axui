// Command microprobe serves synthetic WAN traffic or verifies it from the LAN.
package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"time"

	"github.com/miekg/dns"
)

const target = "203.0.113.81"

var page = bytes.Repeat([]byte("micro-vless-test"), 65536)

func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func serve() {
	dns.HandleFunc(".", func(w dns.ResponseWriter, q *dns.Msg) {
		r := new(dns.Msg).SetReply(q)
		r.RecursionAvailable = true
		if q.Question[0].Name == "echo.test." {
			r.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: "echo.test.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 30}, A: net.ParseIP(target)}}
		} else {
			r.Rcode = dns.RcodeNameError
		}
		check(w.WriteMsg(r))
	})
	for _, network := range []string{"tcp", "udp"} {
		go func() { check(dns.ListenAndServe("198.51.100.2:53", network, nil)) }()
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(page) })
	go func() { check(http.ListenAndServe(target+":8080", handler)) }()
	// Use Go's synthetic test certificate and trust just this leaf on the LAN.
	s := httptest.NewUnstartedServer(handler)
	check(s.Listener.Close())
	ln, err := net.Listen("tcp4", target+":8443")
	check(err)
	s.Listener = ln
	s.StartTLS()
	check(os.WriteFile("/tmp/leaf.der", s.Certificate().Raw, 0600))
	conn, err := net.ListenPacket("udp4", target+":18080")
	check(err)
	buf := make([]byte, 1500)
	for {
		n, addr, err := conn.ReadFrom(buf)
		check(err)
		_, err = conn.WriteTo(buf[:n], addr)
		check(err)
	}
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "serve-geo":
			serveGeo()
			serve()
		case "serve":
			serve()
		case "geo-apply":
			if len(os.Args) != 3 || (os.Args[2] != "initial" && os.Args[2] != "refresh") {
				log.Fatal("usage: probe geo-apply initial|refresh")
			}
			geoApply(os.Args[2])
		case "geo-check":
			if len(os.Args) != 3 || (os.Args[2] != "off" && os.Args[2] != "initial" && os.Args[2] != "refresh") {
				log.Fatal("usage: probe geo-check off|initial|refresh")
			}
			geoCheck(os.Args[2])
		default:
			log.Fatal("unknown probe command")
		}
		return
	}
	for _, network := range []string{"udp", "tcp"} {
		client := dns.Client{Net: network, Timeout: 5 * time.Second}
		for _, name := range []string{"echo.test.", "negative.test."} {
			r, _, err := client.Exchange(new(dns.Msg).SetQuestion(name, dns.TypeA), "192.0.2.1:53")
			check(err)
			if name == "negative.test." {
				if r.Rcode != dns.RcodeNameError {
					log.Fatal("expected NXDOMAIN: ", r)
				}
			} else if len(r.Answer) != 1 || r.Answer[0].(*dns.A).A.String() != target {
				log.Fatal("wrong DNS answer: ", r)
			}
		}
	}
	der, err := os.ReadFile("/tmp/leaf.der")
	check(err)
	cert, err := x509.ParseCertificate(der)
	check(err)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	client := http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, ServerName: "example.com"}}}
	for _, url := range []string{"http://" + target + ":8080/", "https://" + target + ":8443/"} {
		resp, err := client.Get(url)
		check(err)
		body, err := io.ReadAll(io.LimitReader(resp.Body, int64(len(page)+1)))
		check(err)
		check(resp.Body.Close())
		if resp.StatusCode != 200 || !bytes.Equal(body, page) {
			log.Fatal("invalid transfer: ", url)
		}
	}
	conn, err := net.Dial("udp4", target+":18080")
	check(err)
	defer conn.Close()
	check(conn.SetDeadline(time.Now().Add(5 * time.Second)))
	buf := make([]byte, 1500)
	for i := range 32 {
		packet := page[i : i+1024]
		_, err := conn.Write(packet)
		check(err)
		n, err := conn.Read(buf)
		check(err)
		if !bytes.Equal(buf[:n], packet) {
			log.Fatal("UDP payload mismatch")
		}
	}
}
