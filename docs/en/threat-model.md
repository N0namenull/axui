# Threat model

KeenProxy Micro manages traffic interception on a router. It is not a sandbox, endpoint security product, anonymity guarantee or complete IPv6/DNS leak-prevention system.

## Assets and trust boundaries

| Asset | Why it matters |
| --- | --- |
| VLESS link and panel token | Credentials permit use of the tunnel or management API |
| Configuration and token files | Control routing, DNS, interception and panel access |
| Router root and service controller | Can replace the binary and alter every network rule |
| LAN clients and panel browser | Supply names, addresses and authenticated management requests |
| VLESS server, DNS upstreams and release hosting | External systems outside KeenProxy's trust domain |

The daemon runs with router privileges because iptables, policy routing and service management require them. Compromise of the router root account, firmware, kernel, VLESS server or an authorized panel client is outside the process boundary.

## Management API

Use a strong private token and HTTPS when the panel crosses an untrusted host or network. Do not expose the panel to WAN. Bearer/session authentication, same-origin checks and no-token CIDRs reduce unauthorized access but do not protect against a malicious router administrator or compromised trusted client.

The panel and API are same-origin. CSRF/origin defenses do not replace authentication. Disabled Micro routes return 404; they are not alternate privileged endpoints. Release installation is command-line only in Micro.

## Configuration and runtime

Configuration validation rejects unsupported fields and unsafe network settings before Apply. Apply has attempted rollback, not crash-safe transactions: power loss can interrupt file replacement. Installer checksums, source identity checks and optional provenance verification protect release selection only when the operator verifies the intended tag and source commit.

The daemon limits configuration sizes, DNS observations and runtime resources. These limits reduce accidental exhaustion but cannot make every router workload fit. The 128 MiB/no-swap gate is synthetic and does not certify a particular firmware or long-running workload.

## Traffic and privacy

VLESS TLS/Reality protects the configured tunnel according to its protocol and server configuration. `security=none` provides no transport confidentiality. Direct rules intentionally expose traffic to the normal network path. Block groups reject matched traffic but are not a general firewall policy for every protocol or interface.

DNS interception covers participating IPv4 LAN clients on configured interfaces. Applications with independent encrypted resolvers, IPv6, excluded sources or unsupported forwarding paths can bypass it. TLS SNI/HTTP Host and DNS observations are metadata visible to the daemon; ECH and independent DNS can hide names and change routing results.

## Reporting

Share synthetic configurations and sanitized logs. Never publish real VLESS links, tokens, private keys, production YAML or unreviewed router addresses. A successful HTTP or DNS probe is not evidence of HTTPS transfer, tunnel routing or leak prevention.
