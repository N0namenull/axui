# Troubleshooting

## I edited settings, but traffic did not change

Look for pending changes and choose **Apply**. Confirm that the network/client uses the intended Split, Full tunnel or Off mode and that the VLESS connection and group are enabled. Test a fresh connection after Apply.

## I cannot retrieve the panel token

`keenproxy --key` validates the configuration before reading `api.token_file`. Fix or restore an invalid configuration instead of rotating the token. On Entware the default file is `/opt/etc/keenproxy/token`; native OpenWrt commonly uses `/etc/keenproxy/token`.

```sh
cat /opt/etc/keenproxy/token
```

Keep token output private.

## Configuration is rejected

Read the exact field path in the error. Micro accepts one VLESS TCP link and manual domain/IP/UDP-port rules. Remove legacy protocols, subscriptions, failover, arbitrary native rule sets, remote filters and FakeIP from a private copy before applying. Unsupported values are never dropped silently.

For [experimental Geo snapshots](development.md#experimental-geosite-and-geoip), check that the selected tags or countries exist in the pinned file and fit the limits. A failed refresh keeps active rules. A missing file at cold start requires restoring the exact revision or removing its dependent selectors and digest in the panel.

A malformed VLESS query must be corrected with the provider's exact values. Encode `;` inside a value as `%3B` and use valid percent escapes. Do not invent missing TLS or Reality parameters.

## Service or installer lock remains { #configuration-migration-pending }

Wait for an active install, update, rollback or service command to finish. After an interrupted replacement, [rerun the current bootstrap from the LAN](getting-started.md#updates-and-recovery) with a known-good tag. Do not simply delete locks or staged recovery files.

With `flock`, current controllers recover their own abandoned service locks after the owning process exits. Older directory locks require positive identification of a stopped owner before removal. If ownership is unclear, leave the lock alone and investigate running processes.

## Startup fails or interception stays inactive { #entware-startup }

Entware waits about 90 seconds for readiness, then terminates a failed process and allows time for shutdown. A responding web port alone does not mean interception is active. Read the service's stderr/system log and run the same configuration with `keenproxy --dry-run --config /path/to/config.yaml` to expose validation errors.

A panel in `management-only` mode is intentional after startup cannot safely activate routing. Correct the reported interface, port, DNS, TPROXY or connection error and Apply.

## DNS fails

Test UDP and TCP separately from a participating LAN client. Check the upstream URL, port, bootstrap IP, selected route and strict/direct fallback. A DoH/DoT hostname must resolve through its configured bootstrap while TLS verifies that hostname.

A `SERVFAIL` during Apply or rollback can be temporary. Persistent failure requires correcting the selected route or resolver; do not treat an unrelated direct response as proof that the configured tunnel carried DNS.

## HTTP works but HTTPS or UDP fails

Verify HTTPS with normal certificate validation and a bounded transfer. Test UDP separately when using TPROXY. HTTP success proves neither TLS trust nor UDP routing. Check router time, the VLESS security settings and the selected client policy.

## TPROXY is unavailable { #keenetic-tproxy-apply }

Check the exact Apply or startup error. On OpenWrt the bootstrap can install `iptables-mod-tproxy` when needed. On Keenetic/Netcraze, verify the firmware's Netfilter components and Entware iptables installation. Use only kernel modules supplied by the running firmware; do not copy a module from another router or distribution.

Read-only checks:

```sh
uname -rm
cat /proc/net/ip_tables_targets
cat /proc/modules
/opt/sbin/iptables -w --version
/opt/sbin/iptables -w -t mangle -S KEENPROXY_UDP
```

`TPROXY` in `ip_tables_targets` confirms registration; absence from `/proc/modules` alone does not rule out built-in support. If transparent UDP is unnecessary, select compatible REDIRECT mode instead. Changing mode requires Apply and fresh client traffic tests.

## Firewall rules disappeared

The watchdog normally checks every 30 seconds. Compatible NDM or firewall4 notifications can request an earlier check. Wait for a verified repair, then inspect the service log for the original iptables error. Missing kernel support, occupied ports and external firewall changes still require correction; recovery is not guaranteed to be lossless.

## Update or rollback failed

Follow [Updates and recovery](getting-started.md#updates-and-recovery). Keep the previous binary, controller, configuration and token. Verify release checksums and run the current bootstrap from the LAN. Isolate client traffic after power loss or forced termination until a known-good installation passes DNS and TCP/UDP tests.

## Reporting an issue

Include the commit/build identity, router architecture, firmware, exact command or UI action, field-path error and sanitized service log lines. State which UDP/TCP DNS, HTTP, certificate-verified HTTPS and UDP tests actually ran. Never attach tokens, private keys, real connection links or unreviewed production configuration.
