package daemon

import (
	"net"
	"testing"

	"github.com/ordo-systems/keen-proxy/internal/model"
	"github.com/sagernet/sing-box/adapter"
)

type trackedOutbound struct {
	adapter.Outbound
	id string
}

func (o trackedOutbound) Tag() string { return o.id }

func TestRetireRemovedConnectionAfterLastFlowCloses(t *testing.T) {
	d := New(Options{RuleSetDir: t.TempDir()})
	const id = "old-vless"
	peer, raw := net.Pipe()
	defer peer.Close()
	flow := d.stats.RoutedConnection(t.Context(), raw, adapter.InboundContext{}, nil, trackedOutbound{id: id})
	defer flow.Close()
	previous := &model.Config{Connections: []model.Connection{{ID: id}}}
	d.retireConnectionHistoryLocked(previous, &model.Config{})
	if got := d.Stats(false).Outbounds; len(got) != 1 || got[0].Tag != id || got[0].Active != 1 {
		t.Fatalf("removed profile lost its live flow: %+v", got)
	}
	if err := flow.Close(); err != nil {
		t.Fatal(err)
	}
	d.pruneRetiredHistoryLocked()
	if got := d.Stats(false).Outbounds; len(got) != 0 {
		t.Fatalf("removed profile still holds history after drain: %+v", got)
	}
}
