# Getting started

**Upgrading to AxUI 0.1.2.** This release adapts fixes from [KeenProxy 1.1.1](https://github.com/ordo-systems/keen-proxy/releases/tag/v1.1.1). Back up your configuration and any local Geo snapshots. An invalid GeoIP database can prevent routing from starting. Replace the snapshot or disable its rules and apply the configuration. Micro still supports one VLESS connection; do not import a full KeenProxy configuration.

On OpenWrt and Entware, pass `--no-pkg-install` to the 0.1.2 bootstrap to prevent automatic package installation. If a dependency is missing, the installer stops before replacing the running service. Install the reported packages manually and retry. Omit the flag for the usual automatic setup.

## OpenWrt support { #experimental-openwrt-support }

AxUI Micro targets OpenWrt and Keenetic/Netcraze routers with **128 MiB of total RAM** and enough storage for the binary and its data. It supports one VLESS connection; see [Memory requirements](#memory-requirements) for what the Linux gate actually tests. Micro builds target x86-64 (`amd64`, baseline v1), 32-bit x86 (`386`, requires SSE2), ARM32 (ARMv5 or later, soft float, suffix `armv5`), ARM64 (`arm64`), little-endian MIPS (`mipsle`, soft float), and big-endian MIPS (`mipsbe`, soft float).

Native OpenWrt installation and command-line updates use the system shell and procd, without Entware. Both native OpenWrt and Entware support the six release architectures listed above. The native bootstrap installs missing userspace firewall packages from the feeds configured in the firmware: `iptables-nft`, which provides `iptables` and `iptables-restore`; `iptables-mod-tproxy` when the verified candidate plan uses UDP TPROXY and support is missing; and `kmod-nft-nat` when NAT support is missing for an nft-based iptables. Package names follow the OpenWrt 24.10/25.12 family, and the installer only refreshes package indexes when a dependency is missing. It does not change firewall4 configuration, replace an existing iptables backend, or modify Entware. The interception runtime still requires kernel Netfilter support. Verify interception with a test client on your firmware, especially on systems using firewall4. This does not add a native nftables backend. [OpenWrt netfilter documentation](https://openwrt.org/docs/guide-user/firewall/netfilter_iptables/netfilter_management)

The optional NDM netfilter hook is specific to compatible Keenetic/Netcraze firmware and remains unchanged. On OpenWrt without NDM it stays disabled and creates no NDM hook or event files. On a managed native OpenWrt installation, the running daemon can instead subscribe read-only to nftables netlink events for table, chain, and rule additions and deletions in the `inet fw4` table; a firewall start, restart, or reload can produce them. The observer ignores set updates, other tables and families, and AxUI's own iptables rules. It only schedules the same serialized rule check as the watchdog. It uses the kernel interface directly, runs no external command, requires no additional package, and does not write rules or configuration, reload the firewall, or restart the engine; no UCI section, firewall include, or script file is installed. If the kernel or permissions do not provide these notifications, the daemon keeps running and the watchdog remains the only trigger. The watchdog continues checking every 30 seconds by default in every case. Even when notifications are available, AxUI still uses compatible iptables tools and does not gain a native firewall4/nftables backend. See [firewall recovery](network-flow.md#how-firewall-rules-recover-after-a-firmware-change).

### Native OpenWrt installation

These instructions require a published Micro release. Check for `axui-micro-linux-<arch>` on the release page before running the installer. A successful branch build does not publish an installable release, and an older Full/Lite release cannot substitute for Micro.

Keep SSH/LAN recovery access, back up the configuration, and stop competing DNS/traffic interceptors. The service starts LAN DNS interception on its first start. Ensure enough persistent overlay storage for the binary, a staged replacement, and a rollback copy; `/tmp` free space alone is not sufficient.

Install `curl` and CA certificates yourself if they are missing. The bootstrap needs them for its first HTTPS request and does not install them. You do not need to install iptables tools in advance: on native OpenWrt the bootstrap installs the userspace firewall packages it needs from the firmware's configured feeds. It preserves an existing iptables backend. It requests `iptables-nft` when `iptables` or `iptables-restore` is missing, but if an existing non-nft backend is incomplete it stops and asks you to repair that backend instead of replacing it. It requests `iptables-mod-tproxy` when the verified plan uses UDP TPROXY and support is missing, and `kmod-nft-nat` when NAT support is missing for an nft-based iptables. These names apply to the OpenWrt 24.10/25.12 family with `opkg` or `apk`; if your release uses different names, install the equivalent packages before running the bootstrap. Keep the native `opkg` or `apk` package manager and its standard feeds configured and reachable, because the installer cannot add a missing dependency without them. Installing a package does not prove its compatibility with your firmware.

On install or update, the bootstrap uses the system's `flock` if available. If it is missing, the bootstrap installs it from the configured package feeds before downloading a release. This happens before the firewall dependency checks.

Check the native environment before installation:

```sh
uname -m
df -h /overlay /usr
free
test -x /sbin/procd && test -f /etc/openwrt_release
command -v curl
command -v opkg || command -v apk
```

This checks the architecture, free space, available memory, procd, and the HTTPS client. The package manager must be able to reach its configured feeds. The bootstrap checks firewall tools, NAT, and TPROXY support itself and installs missing packages; you do not need working iptables before the first run.

Then run as root:

```sh
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | AXUI_PLATFORM=openwrt /bin/sh
```

The bootstrap installs `/usr/bin/axui`, enables `/etc/init.d/axui` for boot through procd, and starts the service. It verifies checksums and validates the configuration before replacing a running version. On native OpenWrt it then installs any missing firewall packages, still before it takes the service lock or stops a running service; if package installation fails, nothing is replaced. After that, it verifies TPROXY support again when the plan uses UDP interception and stops before replacing anything if the tools are still unavailable. Packages installed by a run are not rolled back: if a later step fails and the previous files and service are restored, those packages remain installed. A bootstrap shipped with an older release may not install packages; if it stops because firewall tools are missing, rerun the current command-line bootstrap. A failed startup triggers restoration of the previous files and service. Micro embeds VLESS; no external helper is needed.

The clean configuration is `/etc/axui/config.yaml`, with `api.token_file: /etc/axui/token` and `lan.interface: br-lan`. Change the bridge name if your firmware differs. Existing configurations and tokens are preserved. The CLI retains Entware defaults, so pass the native configuration explicitly:

```sh
axui --url -config /etc/axui/config.yaml
axui --key -config /etc/axui/config.yaml
/etc/init.d/axui status
```

Use the same bootstrap command to update. Append `-s -- --version vX.Y.Z` to `/bin/sh` to choose a release; append `-s -- --uninstall` to stop and disable the native service and remove its binary/init script while retaining settings. Uninstall does not remove packages installed by the bootstrap. Release installation, updates and rollback are managed from the command line; the panel does not manage releases or schedule updates.

With a local copy of the script, `AXUI_PLATFORM=openwrt /bin/sh ./bootstrap.sh --uninstall` needs no network and installs no packages.

Native release transactions require the checksummed `axui.openwrt` asset. Older releases without it are not valid native installation or rollback targets; rejection leaves the running version unchanged. Release records and update preferences live persistently under `/usr/share/axui/`; rule sets, logs, and derived state under `/var/lib/axui/` are normally volatile on OpenWrt.

Keep private copies of the configuration, token and exact installed binaries off the router for recovery.

Automatic detection preserves an existing managed Entware installation rather than migrating it on an OpenWrt host. `AXUI_PLATFORM=openwrt` explicitly selects native installation; do not run native and Entware instances simultaneously. The remaining router-preparation and Entware shell commands below describe the Entware path only.

## Prepare the router

### Hardware and firmware

- **CPU.** The installer supports the six release architectures listed above. Use a matching Linux userspace; 32-bit x86 requires SSE2. For MIPS, confirm the byte order with the package architecture or the model guide.
- **Firmware.** Use a Keenetic or Netcraze model with Open Package support (OPKG), an Entware shell, and compatible `iptables` tools. TCP interception uses REDIRECT. UDP interception in `tproxy` mode also requires kernel TPROXY support and policy routing.
- **Storage.** Use an external USB drive for Entware and AxUI. Compare the release binary size with the free space on `/opt` and leave room for Entware, the configuration and a rollback copy.
- **RAM.** Micro targets **128 MiB of total router RAM**. Check available memory with your usual router services running; reserve headroom for firmware, the engine, and connections. Monitor memory during the first test with your own configuration. See [Memory requirements](#memory-requirements).

**Recommended firmware component.** Enable **Kernel modules for Netfilter** alongside OPKG if your model offers it. It supplies kernel support for packet filtering used by `iptables`; the Entware commands are a separate prerequisite. Check the component list for your exact model. [KeeneticOS component reference](https://support.keenetic.com/hopper/kn-3810/en/16327-os-component-description.html)

If Apply fails with UDP interception enabled, see [TPROXY troubleshooting on Keenetic](troubleshooting.md#keenetic-tproxy-apply).

### Memory requirements { #memory-requirements }

Micro limits features and working data to fit its tested 128 MiB workload:

- **One VLESS connection.** The engine registers only VLESS over TCP (plain, TLS, or Reality) plus direct/block routing; subscriptions, failover, other protocols, FakeIP, remote filter lists, and presets are not available. Configuration validation rejects them with an exact field path instead of silently dropping them.
- **Bounded configuration.** At most one connection, 16 groups, 1024 total entries, 32 networks, and 128 clients. Exceeding a limit fails validation; nothing is truncated.
- **Bounded runtime memory.** Production defaults cap the Go memory limit at 48 MiB with a 20% GC trigger and cap `GOMAXPROCS` at 2 (the scheduler's parallelism); the daemon is gated under a 128 MiB router container without swap with RSS and lifetime peak at most 64 MiB. Caches, journals, and statistics are reduced accordingly.
- **Minimal panel.** The web panel keeps status, the single connection, routing groups, clients, and basic settings. Update, diagnostics, journals, and other excluded sections are not present.

The dedicated `memory` check measures the daemon under a fixed workload in a Linux container. It does not certify a particular router, firmware, or sustained workload. On a real router, firmware and its services must still leave enough free memory.

### Choose where to install Entware

| Method | How it works |
| --- | --- |
| **USB drive (recommended)** | A standard USB flash drive that your router recognizes is sufficient if it has enough space. Prepare an ext4 partition as described below, enable OPKG, then place the installer archive for your model in the partition's `install` folder. Select that partition in OPKG Package Manager. [Keenetic USB guide](https://support.keenetic.com/hopper-se/kn-3812/en/20980-installing-the-entware-repository-on-a-usb-drive.html) |
| **Internal storage (not recommended)** | Available on selected models and firmware versions. The built-in partition can leave little room for updates and a rollback copy. If you use it, check free space on `/opt` before installing AxUI. The vendor guide covers setup from OPKG Package Manager, the CLI, and an installer archive. [Keenetic internal storage guide](https://support.keenetic.com/titan/kn-1811/en/18482-installing-opkg-entware-in-the-router-s-internal-memory.html) |

**Prepare the USB drive on the router.** On supported models running KeeneticOS or NetcrazeOS 5.1 or later, enable the **Ext filesystem** component and the **EXT4 filesystem utilities** in the firmware component settings. Connect the drive and open **Management → Storage & Devices**. Choose **Format** for the partition you want to use, then select **EXT4**. Formatting erases the selected partition, so back up its files first. If the router does not offer this feature, format the drive as ext4 on a computer. [Keenetic formatting guide](https://support.keenetic.com/hero/kn-1013/en/100924-formatting-and-checking-a-file-system-on-a-usb-drive.html)

The linked manuals use specific models as examples. Use the components and installer archive listed for your own model.

### Verify the environment

After Entware setup, connect to the Entware shell from the LAN and change its initial password. Back up the router settings and keep local access for recovery. Run these read-only checks before copying AxUI:

```sh
uname -m
opkg print-architecture
df -h /opt
free
command -v iptables
command -v iptables-restore
iptables -t nat -S
```

Confirm the architecture, free disk space, available memory, and firewall tools. Start with an example configuration and replace its placeholder connection details privately.

The last command lists IPv4 NAT rules without editing them. For `tproxy` mode, also check that `iptables -t mangle -S` succeeds. Table access is a preliminary check. Verify REDIRECT or TPROXY with traffic from a test client before relying on interception.

## Install or update from GitHub

Install `curl` and the CA certificates in the Entware root shell if needed.

```sh
opkg update && opkg install curl ca-bundle ca-certificates
```

On install or update, the bootstrap uses `flock` from the shell environment, including the BusyBox applet. If it is missing, the bootstrap installs it from the configured Entware feed before downloading a release.

Stop competing traffic or DNS interception services before installation. AxUI begins intercepting LAN DNS when the daemon starts, including with the starter configuration. Run:

```sh
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | /opt/bin/sh
```

By default, the bootstrap installs GitHub's latest published stable release, not a version still being prepared on `main`. It downloads a prebuilt release binary and does not compile anything on the router; `opkg` fetches dependencies (`curl`, a CA bundle, and `iptables` tools) but never AxUI itself. It detects the CPU, selects the `axui-micro-linux-<arch>` asset, verifies the release files against `SHA256SUMS`, installs missing Entware `iptables` tools, creates a starter configuration if needed, and registers and starts `S99axui`. Older releases that only carry `axui-lite-linux-*` assets are rejected before the working installation is replaced. After installation and command-line updates, the installer prints the panel URL when the binary can determine it. Run `axui --key` in the router's Entware shell to display the current token; the installer never prints it automatically. See [panel access](user-guide.md#access-the-panel).

On a clean install, the bootstrap creates `/opt/etc/axui/config.yaml` with a starter configuration and AxUI fills in defaults when it loads the file. Starting with `v1.0.0`, the daemon manages the split configuration storage described in [back up and restore settings](user-guide.md#yaml-backups). The daemon generates the login token on first startup if the token file is missing. `axui --key` reads the existing configured `api.token_file` without generating a replacement. The default path is `/opt/etc/axui/token`. On older releases without the flag, read that file (or your custom token path) directly. `axui --url` displays the configured access URL again; if an older binary or unavailable LAN address prevents discovery, the installer reports that limitation without rolling back a successful installation.

Run the same command to update. Your configuration and token are preserved. The installer stages and validates the candidate before stopping the managed service. If the new service fails its startup check, it attempts to restore the previous files and restart the previous service. A manually started instance must be stopped before the installer can take over.

Starting with `v1.0.0`, after an upgrade from 0.x the daemon converts the configuration only once routing is active and the installer has released its lock. Until then, the new daemon reads the legacy file without converting it. Migration archives the original file and, if present and distinct, the previous saved snapshot before replacing the root. See [updates and recovery](#updates-and-recovery).

For releases from `v0.10.2`, the installer can retry once with the selected release's `bootstrap.sh` if architecture detection, candidate validation, an OpenWrt service-script compatibility check, or payload staging fails before changing the installation. It verifies the script against the same release's `SHA256SUMS` and keeps the selected version and options. It does not retry on a checksum failure or after a failed service start. A panel on an older release uses its embedded installer and does not gain this fallback until upgraded; use the current command-line bootstrap if it cannot update.

To choose a release, replace `vX.Y.Z` with a published tag. Releases without the Micro asset and saved configurations that request unsupported features are rejected before the working installation is replaced.

```sh
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | /opt/bin/sh -s -- --version vX.Y.Z
```

The tag must have installer assets and checksums attached. If publication is still in progress, wait for the assets and rerun the command. Service commands are `status`, `start`, `stop`, and `restart` on `/opt/etc/init.d/S99axui`. See the root README for manual installation. [Installation reference](https://github.com/n0namenull/axui#configuration-and-router-installation)

On Entware, the service tries to raise the daemon's open-file limit to at least 8192 at startup, keeping any higher limits. If the system does not allow the increase, the service warns and still starts. To confirm the effective limit, check `Max open files` in `/proc/<PID>/limits` for the AxUI process.

### Verify release provenance

Releases published from a new draft after build provenance was introduced carry a GitHub [artifact attestation](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds) for each file listed in `SHA256SUMS`. Signing is keyless: GitHub Actions obtains a short-lived Sigstore certificate bound to the release workflow and the commit it ran on, and the signature is recorded in the public Rekor transparency log. The router installer does not check attestations; it relies on `SHA256SUMS`.

To verify a downloaded file on a workstation with the GitHub CLI, resolve the release tag to its commit and require that exact workflow, branch, and commit:

```sh
commit=$(gh api repos/n0namenull/axui/commits/refs/tags/vX.Y.Z --jq .sha) &&
printf '%s\n' "$commit" | grep -Eqx '[0-9a-f]{40}' &&
gh attestation verify axui-micro-linux-arm64 --repo n0namenull/axui \
  --cert-identity https://github.com/n0namenull/axui/.github/workflows/release.yml@refs/heads/main \
  --source-ref refs/heads/main --source-digest "$commit"
```

Replace `vX.Y.Z` and the file name as needed. The chain stops if the tag lookup fails or returns anything other than a full commit SHA, because an empty `--source-digest` would skip the commit check. `--source-digest` rejects an attestation made from any commit other than the tagged one.

Resuming a draft from a later `main` commit creates no new attestations. Files that the original run signed before its upload failed still verify with those attestations; any other file in such a release has none. A matching `SHA256SUMS` entry then only shows that the file matches the release's checksum list, not that it was built by the release workflow.

Releases that include `axui.spdx.json` also ship an SPDX software bill of materials for all binaries and the embedded panel. Verify it with the same command, then feed it to an SBOM-aware scanner, for example `grype sbom:axui.spdx.json`. See [Software bill of materials](development.md#software-bill-of-materials).

## Updates and recovery { #updates-and-recovery }

The panel does not manage releases. Use the same command-line bootstrap for installation, update and rollback. Keep a private off-router copy of the configuration, token, exact installed binary and service controller. For native OpenWrt, retain the matching `axui.openwrt` asset.

Select the destination with `--version vX.Y.Z`. For a scripted update or rollback, also pass `--expect-current vX.Y.Z`; a missing or mismatched installation record aborts before replacement. The installer validates the configuration and target files before replacing the running version and restores the previous files and service when startup fails. It rejects incompatible legacy configurations instead of discarding unsupported settings.

The installer downloads and verifies release files while the old service is running. Before stopping it, the installer tries to block forwarded IPv4 traffic and, when IPv6 forwarding is enabled, IPv6 traffic. The router remains reachable from the LAN. Add `--require-guard` to fail before replacement if the required guard cannot be installed; without it, a missing guard is a warning and traffic in that address family can bypass AxUI during restart.

Automatic rollback handles reported installer errors; it is not a crash-safe transaction. After power loss or a forced kill during replacement, isolate client traffic, retain staged recovery files and rerun the current bootstrap from the LAN with a known-good tag. If the same installed files are already present, the bootstrap does not restart a healthy service. A panel reachable in `management-only` mode does not prove active interception.

On OpenWrt, disable software and hardware flow offloading and reload the firewall before updating. After any update or rollback, verify DNS and TCP/UDP routing from a test device before reconnecting other clients.

## First configuration

Follow the [user guide](user-guide.md): add the VLESS link, create a small domain/IP group, choose a network/client policy and Apply. Verify routing and DNS from a test device.

Before starting a manually configured installation, run `axui --dry-run --config /path/to/config.yaml` to validate it and print the firewall plan without applying it. On native OpenWrt, add `--rule-sets /var/lib/axui/rule-sets`. The plan can show local addresses. Add `--show-sensitive` only when raw engine configuration is required; its output can contain connection secrets and private routing data.

## Uninstall

Run from the Entware root shell:

```sh
curl -fsSL https://raw.githubusercontent.com/n0namenull/axui/main/tools/bootstrap.sh | /opt/bin/sh -s -- --uninstall
```

With a local copy of the script, `/opt/bin/sh ./bootstrap.sh --uninstall` needs no network and installs no packages. If `flock` is absent, offline uninstall uses the older locking method and does not reclaim any existing installer or service lock.

The command stops the managed service and removes `/opt/bin/axui` and `/opt/etc/init.d/S99axui`. It preserves `/opt/etc/axui/` (including the configuration files and token) and `/opt/var/lib/axui/` (logs and derived state). Run the regular installer again to reuse your settings.

If a retained forwarding guard cannot be removed, uninstall returns an error and attempts to restore the previous installation, including its running and autostart state. If the firewall tools also fail to restore protection, forwarded traffic may bypass AxUI until interception starts. Fix the firewall-tool error before retrying from the LAN.
