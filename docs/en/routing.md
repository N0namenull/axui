# Routing and DNS

For packet interception and recovery diagrams, see [How traffic flows](network-flow.md).

## Policy building blocks

| Item | Purpose |
| --- | --- |
| Connection | One VLESS TCP link with no transport security, TLS or Reality |
| Group | Manual domain, IP/CIDR or UDP-port entries with a target |
| Direct | Connect without the configured tunnel |
| Block | Reject matching traffic |
| Network | Default Split, Full tunnel or Off policy for a subnet |
| Client | Per-device override identified by MAC address |

Connection and group switches edit the shared draft; traffic changes only after **Apply**. Disabled groups and entries retain their saved values but do not match.

## Rule order

Global Block groups run first. In Split mode, explicit domain, address and UDP-port groups follow in their configured order. If no name is readable, bounded DNS-derived IPv4 observations can provide a fallback match. Client policies override network policies. Full tunnel sends participating TCP and UDP traffic to the selected connection without evaluating Split groups; Off bypasses the tunnel.

Domain routing uses TLS SNI or HTTP Host when available. DNS observations cannot reliably recover names hidden by ECH or an application's independent encrypted resolver. Shared/CDN addresses can be ambiguous; use explicit domains where possible.

UDP destination-port groups apply only with TPROXY interception. Ports 53 and 443 cannot be selected: port 53 remains DNS, and forwarded UDP/443 is rejected to encourage TCP fallback rather than silently routed as ordinary UDP.

### TCP and UDP listeners

Both modes reserve up to 32 consecutive TCP redirect ports (7901–7932 by default). Keep these internal listeners inaccessible from WAN. A remote destination using one of these ports is still routable. TPROXY restricts UDP policy rules to eligible LAN interfaces; `lo` is not eligible. A saved TPROXY configuration using `lo` stays editable but does not intercept traffic. Select a real LAN or switch to REDIRECT before applying.

On supported firmware, startup now attempts explicitly enrolled kernel modules even in REDIRECT mode. This does not enable UDP interception. A failed TPROXY module load alone does not prevent REDIRECT startup.

## DNS

Local records (`dns.records`, entries with `name` and `ip`) take precedence over DNS blocks except the enabled Firefox canary. They return A answers with TTL 60 seconds and empty successful answers for other types, without sending the query upstream. They do not create IP routing rules. A separate application traffic block still applies. The supplied services keep changing DNS fallback rules in the runtime directory (`AXUI_DNS_RULE_SETS`); standalone runs default to `-rule-sets`.

The DNS listener accepts UDP and TCP on the LAN. Upstreams can use UDP, DNS-over-HTTPS or DNS-over-TLS. A hostname in a DoH/DoT URL needs a literal address or an explicit bootstrap IP; TLS still verifies the configured hostname.

DNS can use Direct or the VLESS connection. Routing through the connection requires DoH/DoT. Strict failure policy does not silently retry through Direct. The explicit direct fallback option is separate from application routing and must be chosen deliberately.

Block groups reject matching DNS names without turning their answers into IP block rules. Other sites on the same address remain reachable unless an explicit rule blocks them. Clients using an independent resolver bypass the DNS policy even if their application traffic is intercepted.

If a trusted LAN resolver forwards queries back through this router, add its fixed source IPv4 address to `dns.bypass_sources`. Those UDP/TCP port-53 queries bypass AxUI interception and DNS blocks; other clients and ports are unchanged. Use a static address or DHCP reservation.

During Apply and rollback, DNS can temporarily return `SERVFAIL`. Verify both UDP and TCP DNS from a client after the applied state becomes ready. A successful DNS response alone does not prove application routing or DNS-leak protection.

## Configuration limits

Micro rejects unsupported protocols, subscriptions, failover, arbitrary native rule-set attachments, remote filter lists, FakeIP and extra connections. Validation reports the offending field instead of silently dropping it. Keep manual groups within the limits shown by the panel and the example configuration.

With [experimental local Geo snapshots](development.md#experimental-geosite-and-geoip), GeoSite matches readable hostnames in intercepted traffic, and GeoIP matches destination addresses. In Split mode, explicit rules and their DNS-derived fallback run before GeoSite, then GeoIP. GeoSite snapshots do not add DNS blocking or DNS-to-IP fallback. Use separate groups for manual entries, GeoSite tags and country codes.
