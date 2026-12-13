<img src="docs/assets/logo.png" alt="KeenProxy logo" width="128" align="middle">&nbsp;&nbsp;<img src="docs/assets/ordo-systems-logo.png" alt="Ordo Systems" width="160" align="middle">

# KeenProxy

<a href="https://boosty.to/ordosystems/donate"><img src="https://img.shields.io/badge/Boosty-Support%20KeenProxy-A63D14?style=for-the-badge&amp;logo=boosty&amp;logoColor=white&amp;labelColor=272B30" alt="Support KeenProxy on Boosty" width="320"></a>

[Russian](docs/ru/readme-ru.md)

[![CI](https://github.com/ordo-systems/keen-proxy/actions/workflows/ci.yml/badge.svg)](https://github.com/ordo-systems/keen-proxy/actions/workflows/ci.yml)
[![Go coverage on main](https://codecov.io/gh/ordo-systems/keen-proxy/branch/main/graph/badge.svg)](https://app.codecov.io/gh/ordo-systems/keen-proxy)

Selective traffic routing for Keenetic/Netcraze routers running Entware and for native OpenWrt. KeenProxy embeds [sing-box-lx](https://github.com/Leadaxe/sing-box-lx) and provides a Vue web panel.

KeenProxy chooses which devices, domains, IP ranges and UDP ports use one VLESS tunnel, connect directly or are blocked. The panel shows bounded router telemetry and edits the shared configuration draft. Release installation and rollback use the command line. Router compatibility depends on firmware and kernel modules. The project is experimental.

KeenProxy runs on routers with as little as **128 MiB of total RAM** on Keenetic/Netcraze and OpenWrt. The single supported build is a VLESS-only engine limited to one connection, bounded configuration limits, and bounded runtime memory; its daemon is gated at **64 MiB RSS and lifetime peak** inside a 128 MiB router container without swap. Leave memory headroom for firmware and other services; this is not a guarantee that every workload fits. OpenWrt builds target x86-64, 32-bit x86 with SSE2, ARM32, ARM64, little-endian MIPS, and big-endian MIPS. [Router requirements](https://ordo-systems.github.io/keen-proxy/getting-started/#memory-requirements)

![KeenProxy Micro panel overview with synthetic demo data](docs/assets/screenshots/readme-overview.png)

## Documentation

- [English documentation](https://ordo-systems.github.io/keen-proxy/) · [Russian documentation](https://ordo-systems.github.io/keen-proxy/ru/)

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

- Go **1.27.4**, declared by the `go` directive in `go.mod`; Makefile commands select this compiler through `GOTOOLCHAIN`.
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

The development server proxies `/api` to `http://127.0.0.1:8086`. Set `KEENPROXY_URL` to use a different local backend.

```sh
make build               # Host binary with the embedded UI
make build-router        # Linux x86-64, x86/SSE2, ARMv5, ARM64, and both MIPS byte orders
```

The build embeds the VLESS-only engine and the minimal web panel. See the [connection guide](docs/en/user-guide.md#vless-connection) for plain TCP, TLS, and Reality links.

`build-router` runs the dedicated 128 MiB `memory` gate before producing binaries. Run `make memory` to inspect the report, or `make memory-regression-unit` for the contract tests. Docker absence, invalid evidence, or a gate failure blocks binary production; the gate is not silently skipped.

CI exposes the independent **Micro 128 MiB** memory certification and the compilation-only router check. The router job compiles the six release architectures without certifying memory. Tagged release assets run the memory gate in a separate step before the public router targets. Neither the CI-only targets nor `-o` are local shortcuts around failed checks.

## Configuration and router installation

The bilingual documentation source is in [docs/en/](docs/en/index.md) and [docs/ru/](docs/ru/index.md), including an illustrated user guide. See [documentation build instructions](docs/en/development.md).

Start with [examples/micro-demo.yaml](examples/micro-demo.yaml). Example keys, addresses, and credentials are placeholders and must be replaced. Keep real configuration files and support exports out of Git.

The managed installation paths are:

| Item | Entware | Native OpenWrt |
| --- | --- | --- |
| Binary | `/opt/bin/keenproxy` | `/usr/bin/keenproxy` |
| Configuration | `/opt/etc/keenproxy/config.yaml` | `/etc/keenproxy/config.yaml` |
| API token on a clean install | `/opt/etc/keenproxy/token` | `/etc/keenproxy/token` |
| Rule sets and derived state | `/opt/var/lib/keenproxy/` | `/var/lib/keenproxy/` |
| Service | `/opt/etc/init.d/S99keenproxy` | `/etc/init.d/keenproxy` (procd) |
| Release record and updater settings | `/opt/share/keenproxy/` and `/opt/var/lib/keenproxy/updates/` | `/usr/share/keenproxy/` |

OpenWrt `/var` is normally volatile; configuration and update preferences use persistent paths. The native starter configuration selects `br-lan`; change it if your LAN bridge has another name. Existing configuration is never rewritten to select a different bridge.

On a prepared Entware router, install `curl` and a CA bundle if needed. Run these commands from the Entware root shell. [Router preparation guide](docs/en/getting-started.md#prepare-the-router)

```sh
opkg update && opkg install curl ca-bundle ca-certificates
curl -fsSL https://raw.githubusercontent.com/ordo-systems/keen-proxy/main/tools/bootstrap.sh | /opt/bin/sh
```

The bootstrap defaults to GitHub's latest published stable release, selects the `keenproxy-micro-linux-<arch>` asset for one of the six release architectures, and verifies release files against `SHA256SUMS`. Older releases that only carry `keenproxy-lite-linux-*` assets are rejected before the working installation is replaced. On Entware it installs missing `iptables` tools and registers and starts `/opt/etc/init.d/S99keenproxy`. The first start enables LAN DNS interception even with an empty routing policy. Stop any competing interceptor first.

After successful installation or command-line update, the bootstrap prints the panel URL when available. Run `keenproxy --url` to display it again and `keenproxy --key` to print the current login token from the configured token file. These commands do not start the service or generate a token; use `--config /path/to/config.yaml` for a non-default configuration. Keep token output private. See [panel access](docs/en/user-guide.md#access-the-panel).

Run the same command again to update. Existing configuration and tokens are preserved. Select a specific published release with `--version`:

```sh
curl -fsSL https://raw.githubusercontent.com/ordo-systems/keen-proxy/main/tools/bootstrap.sh | /opt/bin/sh -s -- --version vX.Y.Z
```

Replace `vX.Y.Z` with a real release tag. The release must contain the binary, `install.sh`, `S99keenproxy`, and `SHA256SUMS`. If assets are still publishing, retry when they are available. Check or stop the service with `/opt/etc/init.d/S99keenproxy status` or `/opt/etc/init.d/S99keenproxy stop`.

For **native OpenWrt without Entware**, install `curl` and CA certificates if they are missing, then run the bootstrap with `/bin/sh`; see the [native installation guide](docs/en/getting-started.md#native-openwrt-installation). It installs `/usr/bin/keenproxy`, enables `/etc/init.d/keenproxy` under procd, and supports panel updates on all six release architectures. On install or update, a missing `flock` is installed from the configured feeds before downloading the release. On native OpenWrt the bootstrap also installs missing userspace firewall packages from the firmware's feeds: `iptables-nft`, `iptables-mod-tproxy` when the verified plan uses UDP TPROXY and support is missing, and `kmod-nft-nat` when NAT support is missing for an nft-based iptables. Package names follow the OpenWrt 24.10/25.12 family. The bootstrap preserves an existing iptables backend, does not change firewall4 configuration, and does not modify Entware. Firewall packages are added after candidate validation and before taking the service lock or stopping a running service. A package failure replaces nothing. Rollback and uninstall leave installed packages in place.

Native releases must also contain the checksummed `keenproxy.openwrt` service asset. A release predating that asset cannot be installed or selected as a native rollback target.

```sh
curl -fsSL https://raw.githubusercontent.com/ordo-systems/keen-proxy/main/tools/bootstrap.sh | KEENPROXY_PLATFORM=openwrt /bin/sh
```

Use `keenproxy --key -config /etc/keenproxy/config.yaml` and `keenproxy --url -config /etc/keenproxy/config.yaml` for native configuration; the standalone CLI's default configuration path remains the Entware path. Service commands are `/etc/init.d/keenproxy status`, `start`, `stop`, and `restart`. To uninstall, rerun the native command with `/bin/sh -s -- --uninstall`; settings, tokens, and updater preferences are retained. Existing managed Entware installations on OpenWrt are not automatically migrated.

To remove an installation managed by the bootstrap:

```sh
curl -fsSL https://raw.githubusercontent.com/ordo-systems/keen-proxy/main/tools/bootstrap.sh | /opt/bin/sh -s -- --uninstall
```

This stops KeenProxy and removes its binary and Entware init script. It keeps the configuration, API token, logs, rule sets, and any previously installed external clients. Reinstall with the regular install command to reuse the saved settings.

For offline or manual setup, `tools/install.sh` copies a supplied executable. It preserves configuration and leaves service setup to the operator. After copying the binary and installer to the router, run:

```sh
/opt/bin/sh /opt/tmp/install.sh \
  --binary /opt/tmp/keenproxy-micro-linux-arm64
```

Review the installer before using it. `--without-trusttunnel` remains accepted at the installer boundary for existing updater binaries; new commands do not need it.

Enabling interception changes live LAN traffic. Back up the router configuration, retain SSH access and a tested recovery path, and avoid running competing DNS/interception tools simultaneously. Even with no selected clients, the DNS frontend intercepts LAN port 53 when enabled. Inspect a candidate configuration before starting:

```sh
./bin/keenproxy -dry-run -config /path/to/config.yaml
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
- The supported build is VLESS-only: WireGuard/AmneziaWG files, other protocols, subscriptions, failover, FakeIP, country/category rules, and remote filter lists are not available, and configuration validation rejects them with an exact field path.
- Firewall recovery uses a periodic watchdog, an NDM callback on compatible Keenetic/Netcraze installations, and read-only firewall4 notifications on managed native OpenWrt. It does not guarantee zero packet loss or hardware fast-path acceleration.
- Validate full tunneling, kernel features, memory use, and protocol compatibility on the specific router model.

## Contribute

Contributions to router compatibility, tests, documentation, localization, and accessibility are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md), [AGENTS.md](AGENTS.md), and [SECURITY.md](SECURITY.md) before sharing code or diagnostic material. English is the working language for developer documentation and code comments; the interface supports English and Russian.

Maintainers should also read [RELEASING.md](RELEASING.md) before publishing a repository or binary.

Internal work reports and local agent memories are intentionally excluded from the public tree. Public documentation describes supported behavior rather than a private router deployment.

## License and acknowledgements

KeenProxy's original source code is licensed under the **GNU General Public License, version 3 only** (`GPL-3.0-only`). See [LICENSE](LICENSE) for the complete terms. You may use, study, modify, and redistribute it under those terms; distributions must preserve applicable notices and satisfy the license's corresponding-source requirements. The software comes without warranty.

Third-party software retains its own licenses; see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md). In particular, sing-box is GPL-3.0-or-later.
