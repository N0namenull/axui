package api

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestUDPPortGroupApplyRejectsRedirectWithoutChangingLiveConfig(t *testing.T) {
	s, d := newServer()
	h := s.Handler()
	initial := d.cfg
	body := `{"intercept":{"mode":"redirect"},"groups":[{"name":"UDP","target":"direct","udp_ports":["3478"]}]}`
	if w := do(t, h, http.MethodPut, "/api/config", body, s.Token, lan); w.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(w.Body.String(), "requires TPROXY") || d.cfg != initial {
		t.Fatalf("invalid apply: %d %s; live config changed=%v", w.Code, w.Body, d.cfg != initial)
	}
	body = strings.Replace(body, `"target":"direct"`, `"target":"direct","disabled":true`, 1)
	if w := do(t, h, http.MethodPut, "/api/config", body, s.Token, lan); w.Code != http.StatusOK ||
		len(d.cfg.Groups) != 1 || !d.cfg.Groups[0].Disabled || !slices.Equal(d.cfg.Groups[0].UDPPorts, []string{"3478"}) {
		t.Fatalf("disabled apply: %d %s; groups=%+v", w.Code, w.Body, d.cfg.Groups)
	}
}
