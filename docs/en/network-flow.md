# How traffic flows

KeenProxy compiles the saved model into a deterministic sing-box configuration and firewall plan. Startup prepares the VLESS engine, DNS and policy routing before enabling interception. Shutdown removes interception first.

## LAN interception

![LAN interception path](network-diagrams/interception.svg)

A participating LAN client sends traffic to its original destination. Owned iptables rules capture it before normal forwarding:

- TCP uses REDIRECT in both interception modes.
- `tproxy` additionally uses UDP TPROXY, policy routing and the configured packet mark.
- LAN UDP/TCP DNS on port 53 is redirected to KeenProxy, except configured bypass sources.
- Forwarded UDP/443 is rejected for participating clients so QUIC can fall back to TCP.
- Full tunnel selects VLESS directly; Split evaluates groups; Off excludes the client from tunnel routing.

The VLESS engine opens one outbound TCP connection to the configured server. TLS and Reality settings come only from the validated VLESS link. Direct traffic never silently substitutes for a failed tunnel unless a separate DNS direct fallback explicitly concerns DNS.

## Name and address selection

![DNS observation and route selection](network-diagrams/dns.svg)

The engine reads TLS SNI or HTTP Host when present. Manual domain and IP/CIDR rules then select their target. With no readable name, the bounded DNS observation cache can associate a destination IPv4 address with a recent answer. TTL expiry and concurrent clients mean a written DNS answer does not guarantee immediate packet-level changes.

## Firewall recovery { #how-firewall-rules-recover-after-a-firmware-change }

A watchdog checks required chains and entry jumps every 30 seconds by default. A failed check schedules a serialized repair and verifies the resulting jumps. Failed checks, failed repairs and incomplete verification remain errors; KeenProxy does not report recovery until the rules are present.

Compatible Keenetic/Netcraze installations can use an NDM netfilter callback for IPv4 `nat`, `filter` and `mangle` changes. Managed native OpenWrt can instead observe read-only `inet fw4` table, chain and rule notifications. Both only schedule the same check; neither writes firmware configuration or replaces the watchdog.

A firmware reload can interrupt traffic before recovery. The watchdog does not guarantee zero packet loss, hardware fast-path behavior or DNS-leak prevention.

## Apply and rollback

Apply validates the complete draft first. The daemon then activates the engine, DNS and firewall plan as one transaction with attempted rollback. A panel reachable in `management-only` mode means configuration can be repaired while interception remains inactive. Test actual DNS and TCP/UDP transfers after recovery; an HTTP status response is not sufficient evidence.
