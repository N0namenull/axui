# User guide

AxUI Micro keeps five working sections: Overview, Connection, Rules, Clients and Settings. Changes share one draft until **Apply**.

## Access the panel { #access-the-panel }

Open the URL printed by the installer or `axui --url`. Read the token with `axui --key`; these commands accept `--config` for a non-default configuration. Keep the token private.

### Panel HTTPS { #panel-https }

Use HTTPS whenever the panel is reachable beyond a trusted local machine. Configure the panel certificate and key in YAML and open the HTTPS URL. Do not expose the management port to WAN or untrusted networks. Same-origin authentication and configured no-token CIDRs do not make an untrusted network safe.

## 1. Inspect Overview

Overview shows interception and DNS state, connection/group/device counts, and live traffic rates. A reachable panel or process does not prove interception. In `management-only` mode, interception is inactive until configuration is corrected and applied.

## 2. Add the VLESS connection { #vless-connection }

1. Open **Connection** and paste exactly one `vless://` link.
2. Preview the parsed result. Micro accepts TCP with `security=none`, TLS or Reality. Other transports and protocols are rejected.
3. Optionally enter a display name, then add or replace the connection.
4. Use the switch to disable/enable it in the draft. Replacing the link retains its ID so group, client and DNS references remain valid.

Do not share real links: they contain credentials and server details. There is one connection only; subscriptions, failover and WireGuard imports are not supported.

## 3. Create manual rules

Open **Rules** and create a group:

- **Domain:** plain names and supported domain suffix forms; a domain rule can also match subdomains.
- **IP/CIDR:** explicit IPv4 addresses or prefixes.
- **UDP ports:** individual destination ports or ranges, excluding 53 and 443; requires TPROXY.

Choose VLESS, **Direct** or **Block**. Global Block groups run before client or network policies. Disabled groups and entries remain saved but inactive. Micro does not download native rule sets, presets or remote filter lists. [Experimental GeoSite and GeoIP](development.md#experimental-geosite-and-geoip) are optional, local snapshots; the default uses manual rules without Geo.

Domain matching uses TLS SNI/HTTP Host where available. Without a readable name, recent bounded DNS observations can supply an IPv4 fallback. Test shared/CDN destinations carefully.

## 4. Assign networks and clients

Open **Clients**:

- **Split:** evaluate manual groups, then the default direct behavior.
- **Full tunnel:** send participating TCP and UDP through VLESS without Split groups.
- **Off:** do not route the client through VLESS.

A client override is identified by MAC address and takes precedence over its network policy. Keep at least one known management client able to reach the panel while testing.

On a single LAN, a MAC-only **Off** override covers additional IPv4 addresses learned for the same device, except conflicting or reserved addresses. Apply checks the ARP table before adding such an override. If the table cannot be read, retry after discovery recovers or assign a fixed address.

VLESS TCP links with REALITY can include `spx`. The engine ignores the SpiderX path; it does not emulate Xray's path behavior.

## 5. Configure DNS and interception

In **Settings → DNS**, add up to 64 local IPv4 records. Enter `printer.home.test` or `*.home.test` and a unicast address such as `192.0.2.10`, then **Apply**. Editing these records requires the panel token even on trusted networks. Exact names win, then the longest matching wildcard. A wildcard covers all descendants, not the suffix itself. Names must be unique after case and IDNA normalization.

Under **Settings**, configure:

- DNS upstream addresses, including UDP, TCP, DoH and DoT;
- a Direct or VLESS DNS route;
- compatible REDIRECT or TPROXY interception;
- panel authentication/listen settings and other available basic fields.

Routing DNS through VLESS requires DoH or DoT. Configure bootstrap addresses for named resolvers and any explicit Direct fallback in YAML. Without Direct fallback, a tunnel DNS failure does not retry through Direct. A Direct fallback concerns DNS only.

Choose **Apply** once after reviewing the complete draft. Validation errors identify the affected field. **Discard** restores the saved draft; a failed Apply leaves the draft available for correction.

## 6. Verify from a client

Use a participating test device:

1. Resolve a test name over UDP and TCP.
2. Open an HTTP test endpoint.
3. Download a bounded HTTPS response with normal certificate validation.
4. When TPROXY is enabled, verify UDP separately.
5. Confirm a Direct group bypasses VLESS and a Block group rejects its test destination.

A successful panel response, DNS lookup or HTTP probe alone is not proof of the other paths.

## Backup, update and recovery { #yaml-backups }

The daemon preserves the previous configuration snapshot. Keep additional private off-router copies of the configuration, token, binary and service controller. The panel does not provide YAML import/export, release installation or diagnostic archives.

Use `tools/bootstrap.sh` from the command line for installation, update and rollback. See [Updates and recovery](getting-started.md#updates-and-recovery) and [Troubleshooting](troubleshooting.md).
