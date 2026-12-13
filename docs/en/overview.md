# Overview

![KeenProxy logo](../assets/logo.png){ width="128" style="vertical-align: middle" } &nbsp; ![Ordo Systems](../assets/ordo-systems-logo.png){ width="160" style="vertical-align: middle" }

KeenProxy Micro is an experimental routing application for Keenetic/Netcraze routers with Entware and native OpenWrt with procd. It sends selected domains, addresses, UDP ports, networks or devices through one VLESS connection, directly, or to a block rule. The panel edits configuration; the router daemon owns all network effects.

## Start here

- **Prepare a router:** read [Getting started](getting-started.md).
- **Learn the workflow:** follow the [user guide](user-guide.md).
- **Understand policy:** read [Routing and DNS](routing.md).
- **Diagnose a failure:** see [Troubleshooting](troubleshooting.md).
- **Manage releases:** use [command-line updates and recovery](getting-started.md#updates-and-recovery).

## The core idea

Micro supports one VLESS link over TCP, with no transport security, TLS or Reality. A **group** maps manual domain, IP/CIDR or UDP-port entries to that connection, Direct or Block. **Networks and clients** select Split, Full tunnel or Off. DNS has its own route and failure policy.

All routing settings share one draft. **Apply** validates and activates the complete configuration; **Discard** restores the last saved draft. The panel does not install releases, export diagnostic archives or provide routing journals.

!!! warning "Experimental software"
    Compatibility depends on architecture, firmware, kernel capabilities and available memory. Synthetic tests do not prove connectivity, DNS protection or compatibility with a particular router.
