# Axui - awesome extended UI

<img src="docs/assets/logo.png" alt="AxUI logo" width="128" align="middle">

[Russian](docs/ru/readme-ru.md)

[![CI](https://github.com/n0namenull/axui/actions/workflows/ci.yml/badge.svg)](https://github.com/n0namenull/axui/actions/workflows/ci.yml)

AxUI lets you route traffic through a VLESS tunnel, send it directly or block it on Keenetic/Netcraze routers with Entware and on native OpenWrt. You can set rules by device, domain, IP range or UDP port.

AxUI is an independent fork of [KeenProxy](https://github.com/ordo-systems/keen-proxy). Thank you to Ordo Systems and everyone who contributed to KeenProxy for the routing logic and web panel that made AxUI possible.

**What changed in AxUI (2026-12-14):** To target routers with **128 MiB of RAM**, we simplified the Vue panel, reduced cache sizes and limited the embedded [sing-box-lx](https://github.com/Leadaxe/sing-box-lx) engine to one VLESS connection. AxUI is experimental. Compatibility depends on firmware and kernel modules.

A Linux CI gate checks the daemon against **64 MiB RSS and lifetime peak** in a 128 MiB container without swap under a fixed workload. This does not certify individual routers or firmware; leave headroom for other services. Builds target x86-64, 32-bit x86 with SSE2, ARM32, ARM64, and both MIPS byte orders. [Router requirements](docs/en/getting-started.md#memory-requirements)

## AxUI v0.1.2 memory use with GeoSite and GeoIP

The [Linux container test](docs/en/development.md#experimental-geosite-and-geoip) measured the AxUI daemon, not the whole router. Each mode ran three times with TCP and UDP traffic and 10 configuration changes per run. The table shows median RSS under load and the highest lifetime peak (VmHWM) across the three runs.

| Mode | Under load (MiB) | Peak (MiB) |
| --- | ---: | ---: |
| Geo off | 29.90 | 31.70 |
| GeoSite, small | 30.73 | 32.53 |
| GeoSite, maximum | 32.88 | 37.68 |
| GeoIP, small | 30.23 | 31.86 |
| GeoIP, maximum | 31.77 | 34.78 |
| Both, small | 30.63 | 32.22 |
| **Both, maximum** | **34.16** | **41.01** |

The synthetic selections used one rule per enabled source for the small case and 4,096 per source for the maximum. With both sources at maximum, that means 4,096 domain rules and 4,096 IP prefixes.

## Documentation

- [English documentation](docs/en/index.md) · [Russian documentation](docs/ru/index.md)

## What works today

- Device and network policies across multiple IPv4 ingress interfaces: split routing, full tunneling, direct access, and per-device overrides identified by MAC address.
- Domain, IP/CIDR, and UDP destination port (TPROXY) groups with configurable priority within each routing phase. Global block groups run first.
- Domain detection from TLS SNI or HTTP Host, with a bounded IPv4 DNS-answer cache as a fallback when the connection has no readable hostname.
- One VLESS connection over TCP, with plain, TLS, or Reality transport. Other protocols, subscriptions, and failover are not part of the supported build. [Memory requirements](docs/en/getting-started.md#memory-requirements)
- A UDP/TCP DNS frontend, DoH/DoT upstreams, selectable DNS routing, and DNS block groups.
- YAML configuration, a shared draft/Apply workflow, and a previous-configuration backup.
- Dark/light themes and a minimal web panel with status, the connection, routing groups, clients, and basic settings.
- Command-line installation, update, and rollback through `tools/bootstrap.sh`. The web panel does not manage releases.

## How routing works

The compiler combines configuration and discovered LAN addresses into sing-box rule sets and a firewall plan. The daemon starts the required services before enabling interception and removes interception first during shutdown.

TCP uses REDIRECT. The `tproxy` mode also enables UDP TPROXY. Client-specific policies take precedence over network policies. In split mode, explicit domain, address, and UDP port rules run in group order, followed by the DNS-derived IP fallback. Global blocking rules are evaluated before those policies.

Readable hostnames are the primary routing signal. DNS-derived IP rules are used only when no hostname is available. This fallback depends on observed/resolved answers and TTLs; it cannot reliably recover hidden names from ECH or a device's independent encrypted DNS cache.

## Build and try the interface

Requirements:

- Go **1.27.5**, declared by the `go` directive in `go.mod`; Makefile commands select this compiler through `GOTOOLCHAIN`.
- Node.js **22.12+** (or another Vite-compatible version) and npm.
- Docker with privileged-container support and at least 2 engine CPUs, and Python 3.12+ for the mandatory build-time memory gate and network-namespace integration suite.
- For a router: Entware or native OpenWrt/procd, supported Linux kernel facilities, and compatible iptables tools. On native OpenWrt the bootstrap installs missing userspace packages from the configured feeds.

From the repository root:

Download the pinned Go modules; no Git submodules are required:

```sh
go mod download
```

The root `go.mod` preserves upstream import paths and pins the embedded engine and dependency forks through versioned `replace` directives. Update the pins as a reviewed release snapshot, not with `@latest`.

```sh
make ui-demo
```

Open `http://127.0.0.1:8086/`. Demo mode uses synthetic traffic and keeps configuration changes in memory; it does not configure host routing or a firewall. The initial token is printed to the terminal and stored at the path specified in `examples/micro-demo.yaml`.

For frontend development, keep the demo API running and use a second terminal:

```sh
cd web
npm ci
npm run dev
```

The development server proxies `/api` to `http://127.0.0.1:8086`. Set `AXUI_URL` to use a different local backend.

```sh
make build               # Host binary with the embedded UI
make build-router        # Linux x86-64, x86/SSE2, ARMv5, ARM64, and both MIPS byte orders
```

The build embeds the VLESS-only engine and the minimal web panel. See the [connection guide](docs/en/user-guide.md#vless-connection) for plain TCP, TLS, and Reality links.

`build-router` runs the dedicated 128 MiB `memory` gate before producing binaries. Run `make memory` to inspect the report, or `make memory-regression-unit` for the contract tests. Docker absence, invalid evidence, or a gate failure blocks binary production; the gate is not silently skipped.

CI exposes the independent **Micro 128 MiB** memory certification and the compilation-only router check. The router job compiles the six release architectures without certifying memory. Tagged release assets run the memory gate in a separate step before the public router targets. Neither the CI-only targets nor `-o` are local shortcuts around failed checks.

## Configuration and router installation

From v0.2.0, choose the bootstrap below or [signed Entware and OpenWrt packages](docs/en/getting-started.md#native-packages). Do not install a package over a bootstrap installation.

**Upgrading to 0.3.0?** Reserve TCP ports 7901–7932 with the default settings. See [upgrade notes](docs/en/getting-started.md) and [local DNS records](docs/en/user-guide.md).

For manual installation, download the files for your router from [GitHub Releases](https://github.com/n0namenull/axui/releases/latest) and verify them against `SHA256SUMS` before transferring them to the router.

The bilingual documentation source is in [docs/en/](docs/en/index.md) and [docs/ru/](docs/ru/index.md), including an illustrated user guide. See [documentation build instructions](docs/en/development.md).

Start with [examples/micro-demo.yaml](examples/micro-demo.yaml). Example keys, addresses, and credentials are placeholders and must be replaced. Keep real configuration files and support exports out of Git.

The managed installation paths are:

| Item | Entware | Native OpenWrt |
| --- | --- | --- |
| Binary | `/opt/bin/axui` | `/usr/bin/axui` |
| Configuration | `/opt/etc/axui/config.yaml` | `/etc/axui/config.yaml` |
| API token on a clean install | `/opt/etc/axui/token` | `/etc/axui/token` |
| Rule sets and derived state | `/opt/var/lib/axui/` | `/var/lib/axui/` |
| Service | `/opt/etc/init.d/S99axui` | `/etc/init.d/axui` (procd) |
| Release record and updater settings | `/opt/share/axui/` and `/opt/var/lib/axui/updates/` | `/usr/share/axui/` |

OpenWrt `/var` is normally volatile; configuration and update preferences use persistent paths. The native starter configuration selects `br-lan`; change it if your LAN bridge has another name. Existing configuration is never rewritten to select a different bridge.

On a prepared Entware router, install `curl` and a CA bundle if needed. Run these commands from the Entware root shell. [Router preparation guide](docs/en/getting-started.md#prepare-the-router)

```sh
opkg update && opkg install curl ca-bundle ca-certificates
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | /opt/bin/sh
```

The bootstrap downloads the prebuilt `axui-micro-linux-<arch>` binary from the latest stable release and verifies the files against `SHA256SUMS`. Nothing is compiled on the router. `opkg` installs dependencies, not AxUI itself. On Entware the bootstrap installs missing `iptables` tools and registers and starts `/opt/etc/init.d/S99axui`. The first start enables LAN DNS interception even with an empty routing policy. Stop any competing interceptor first.

After successful installation or command-line update, the bootstrap prints the panel URL when available. Run `axui --url` to display it again and `axui --key` to print the current login token from the configured token file. These commands do not start the service or generate a token; use `--config /path/to/config.yaml` for a non-default configuration. Keep token output private. See [panel access](docs/en/user-guide.md#access-the-panel).

Run the same command again to update. Existing configuration and tokens are preserved. Select a specific published release with `--version`:

```sh
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | /opt/bin/sh -s -- --version vX.Y.Z
```

Replace `vX.Y.Z` with a real release tag. The release must contain the binary, `install.sh`, `S99axui`, and `SHA256SUMS`. If assets are still publishing, retry when they are available. Check or stop the service with `/opt/etc/init.d/S99axui status` or `/opt/etc/init.d/S99axui stop`.

For **native OpenWrt without Entware**, install `curl` and CA certificates if they are missing, then run the bootstrap with `/bin/sh`; see the [native installation guide](docs/en/getting-started.md#native-openwrt-installation). It installs `/usr/bin/axui`, enables `/etc/init.d/axui` under procd, and supports command-line updates on all six release architectures. On install or update, a missing `flock` is installed from the configured feeds before downloading the release. On native OpenWrt the bootstrap also installs missing userspace firewall packages from the firmware's feeds: `iptables-nft`, `iptables-mod-tproxy` when the verified plan uses UDP TPROXY and support is missing, and `kmod-nft-nat` when NAT support is missing for an nft-based iptables. Package names follow the OpenWrt 24.10/25.12 family. The bootstrap preserves an existing iptables backend, does not change firewall4 configuration, and does not modify Entware. Firewall packages are added after candidate validation and before taking the service lock or stopping a running service. A package failure replaces nothing. Rollback and uninstall leave installed packages in place.

Native releases must also contain the checksummed `axui.openwrt` service asset. A release predating that asset cannot be installed or selected as a native rollback target.

```sh
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | AXUI_PLATFORM=openwrt /bin/sh
```

Use `axui --key -config /etc/axui/config.yaml` and `axui --url -config /etc/axui/config.yaml` for native configuration; the standalone CLI's default configuration path remains the Entware path. Service commands are `/etc/init.d/axui status`, `start`, `stop`, and `restart`. To uninstall, rerun the native command with `/bin/sh -s -- --uninstall`; settings, tokens, and updater preferences are retained. Existing managed Entware installations on OpenWrt are not automatically migrated.

To remove an installation managed by the bootstrap:

```sh
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | /opt/bin/sh -s -- --uninstall
```

This stops AxUI and removes its binary and Entware init script. It keeps the configuration, API token, logs, rule sets, and any previously installed external clients. Reinstall with the regular install command to reuse the saved settings.

For manual or offline installation on Entware, `install.sh` copies only the binary. It preserves configuration and does not register or start the service. Copy the script and the binary for your architecture to `/opt/tmp`. For example, on ARM64:

```sh
chmod +x /opt/tmp/axui-micro-linux-arm64
/opt/bin/sh /opt/tmp/install.sh \
  --binary /opt/tmp/axui-micro-linux-arm64
```

Review the installer before using it. `--without-trusttunnel` remains accepted at the installer boundary for existing updater binaries; new commands do not need it.

Enabling interception changes live LAN traffic. Back up the router configuration, retain SSH access and a tested recovery path, and avoid running competing DNS/interception tools simultaneously. Even with no selected clients, the DNS frontend intercepts LAN port 53 when enabled. Inspect a candidate configuration before starting:

```sh
./bin/axui -dry-run -config /path/to/config.yaml
```

By default, dry run prints the firewall plan, which can include local addresses. Add `-show-sensitive` to inspect the generated engine settings and rule sets. This expanded output can contain connection secrets; do not share it.

## Validation

```sh
CGO_ENABLED=0 make test
CGO_ENABLED=0 make vet
cd web && npm test && npm run build
```

Run `make integration` separately for real DNS/firewall/tunnel tests in disposable Docker network namespaces. It uses a privileged container to create those namespaces; it does not target your router. Auxiliary Go tools under `tools/bench` and `tools/nlprobe` are separate modules.

## Known limits

- IPv4 routing is the current focus. Filtering AAAA responses is not a complete IPv6 leak-prevention policy.
- DNS protection depends on the chosen route and failure policy; configuration alone does not prove the absence of DNS leaks.
- DNS-based routing may be ambiguous on shared/CDN addresses.
- Rule-set file updates are reloaded asynchronously. A written file does not prove immediate packet-level application.
- The supported build is VLESS-only. WireGuard/AmneziaWG files, other protocols, subscriptions, failover, FakeIP and remote filter lists are unavailable. [GeoSite and GeoIP](docs/en/development.md#experimental-geosite-and-geoip) are opt-in experiments, not part of the verified 128 MiB default.
- Firewall recovery uses a periodic watchdog, an NDM callback on compatible Keenetic/Netcraze installations, and read-only firewall4 notifications on managed native OpenWrt. It does not guarantee zero packet loss or hardware fast-path acceleration.
- Validate full tunneling, kernel features, memory use, and protocol compatibility on the specific router model.

## Contribute

Contributions to router compatibility, tests, documentation, localization, and accessibility are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md), [AGENTS.md](AGENTS.md), and [SECURITY.md](SECURITY.md) before sharing code or diagnostic material. English is the working language for developer documentation and code comments; the interface supports English and Russian.

Maintainers should also read [RELEASING.md](RELEASING.md) before publishing a repository or binary.

Internal work reports and local agent memories are intentionally excluded from the public tree. Public documentation describes supported behavior rather than a private router deployment.

## License and acknowledgements

AxUI and the KeenProxy code it is based on are licensed under the [GNU General Public License, version 3 only](LICENSE) (`GPL-3.0-only`). When redistributing the software, preserve applicable copyright and license notices and meet the corresponding-source requirements. The software comes without warranty.

Third-party software retains its own licenses; see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). In particular, sing-box is GPL-3.0-or-later.
