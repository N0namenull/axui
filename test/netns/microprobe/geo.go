package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

const geoHost = "site.geo.test"
const geoNextHost = "updated.geo.test"

var geoTargets = [...]string{"203.0.113.83", "203.0.113.84", "203.0.113.85"}
var geoClient = http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}

func serveGeo() {
	for _, ip := range geoTargets {
		go func() {
			check(http.ListenAndServe(ip+":8080", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "geo-echo")
			})))
		}()
	}
}

func geoRequest(method, path, contentType string, raw []byte) []byte {
	token, err := os.ReadFile("/tmp/micro/token")
	check(err)
	r, err := http.NewRequest(method, "http://127.0.0.1:8086/api/"+path, bytes.NewReader(raw))
	check(err)
	r.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	if contentType != "" {
		r.Header.Set("Content-Type", contentType)
	}
	resp, err := geoClient.Do(r)
	check(err)
	body, err := io.ReadAll(resp.Body)
	check(err)
	check(resp.Body.Close())
	if resp.StatusCode != http.StatusOK {
		log.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, body)
	}
	return body
}

func geoStage(kind string, raw []byte) string {
	var result struct{ Digest string }
	check(json.Unmarshal(geoRequest("POST", "geo/snapshots/"+kind, "application/octet-stream", raw), &result))
	if result.Digest != fmt.Sprintf("%x", sha256.Sum256(raw)) {
		log.Fatal("wrong digest for staged ", kind)
	}
	return result.Digest
}

func geoApply(phase string) {
	var draft map[string]json.RawMessage
	check(json.Unmarshal(geoRequest("GET", "config", "", nil), &draft))
	var groups []json.RawMessage
	check(json.Unmarshal(draft["groups"], &groups))
	if phase == "initial" {
		groups = append(groups,
			json.RawMessage(`{"name":"GeoSite block","target":"block","geosite_tags":["test"]}`),
			json.RawMessage(`{"name":"GeoIP block","target":"block","countries":["US"]}`))
	}
	host := geoHost
	if phase == "refresh" {
		host = geoNextHost
	}
	field := func(b []byte, n protowire.Number, data string) []byte {
		return protowire.AppendString(protowire.AppendTag(b, n, protowire.BytesType), data)
	}
	// GeoSiteList -> GeoSite tag and exact Domain record (Full=3).
	domain := field([]byte{8, 3}, 2, host)
	site := field(field(nil, 1, "test"), 2, string(domain))
	ip, err := os.ReadFile("/binaries/geo-inputs/ip-small-" + phase + ".mmdb")
	check(err)
	draft["micro_geo"], err = json.Marshal(map[string]string{
		"site": geoStage("site", field(nil, 1, string(site))), "ip": geoStage("ip", ip),
	})
	check(err)
	draft["groups"], err = json.Marshal(groups)
	check(err)
	raw, err := json.Marshal(draft)
	check(err)
	geoRequest("PUT", "config", "application/json", raw)
}

func geoCheck(phase string) {
	for _, tc := range []struct {
		ip, host, blockWhen string
	}{
		{geoTargets[0], "control.geo.test", ""},
		{geoTargets[0], geoHost, "initial"},
		{geoTargets[0], geoNextHost, "refresh"},
		{geoTargets[1], "country.geo.test", "initial"},
		{geoTargets[2], "country.geo.test", "refresh"},
	} {
		r, err := http.NewRequest("GET", "http://"+tc.ip+":8080/", nil)
		check(err)
		r.Host = tc.host
		resp, err := geoClient.Do(r)
		if tc.blockWhen == phase {
			if err == nil {
				resp.Body.Close()
				log.Fatalf("%s: Geo did not block %s at %s", phase, tc.host, tc.ip)
			}
			continue
		}
		check(err)
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
		check(err)
		check(resp.Body.Close())
		if resp.StatusCode != 200 || string(body) != "geo-echo" {
			log.Fatalf("%s: unverified direct response for %s at %s", phase, tc.host, tc.ip)
		}
	}
	fmt.Println("PASS: Geo route probes", phase)
}
