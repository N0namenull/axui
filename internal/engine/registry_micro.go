//go:build keenproxy_micro

package engine

import (
	"context"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter/certificate"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/adapter/inbound"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/adapter/service"
	"github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport"
	"github.com/sagernet/sing-box/dns/transport/hosts"
	"github.com/sagernet/sing-box/dns/transport/local"
	"github.com/sagernet/sing-box/protocol/block"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/wireguard"
)

// BuildVariant identifies the protocol registry compiled into this executable.
const BuildVariant = "micro"

// Context registers only what a 128 MiB router needs: redirect/tproxy
// interception and a direct inbound, direct and block outbounds, the AmneziaWG
// endpoint, and UDP/TCP/TLS/HTTPS DNS transports with hosts/local fallbacks.
// include.*, subscription egress, FakeIP, selector/urltest groups, SOCKS,
// VLESS, Trojan, Shadowsocks, TrustTunnel, and XHTTP are deliberately absent;
// their configurations fail validation as unknown types. QUIC is not included.
func Context(ctx context.Context) context.Context {
	in := inbound.NewRegistry()
	registerGatedInbounds(in)
	direct.RegisterInbound(in)

	out := outbound.NewRegistry()
	direct.RegisterOutbound(out)
	block.RegisterOutbound(out)

	ep := endpoint.NewRegistry()
	wireguard.RegisterEndpoint(ep)

	dnsReg := dns.NewTransportRegistry()
	transport.RegisterUDP(dnsReg)
	transport.RegisterTCP(dnsReg)
	transport.RegisterTLS(dnsReg)
	transport.RegisterHTTPS(dnsReg)
	hosts.RegisterTransport(dnsReg)
	local.RegisterTransport(dnsReg)

	return box.Context(ctx, in, out, ep, dnsReg, service.NewRegistry(), certificate.NewRegistry())
}