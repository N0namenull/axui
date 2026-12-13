---
title: KeenProxy
hide:
  - navigation
  - toc
---

<div class="kp-landing" markdown>

<section class="kp-hero" markdown>
<div class="kp-hero__text" markdown>

![KeenProxy logo](../assets/logo.png){ .kp-hero__logo width="72" }

# Your network, your routes

Selective traffic routing designed for routers with 128 MiB RAM. Choose which devices, domains, addresses and UDP ports use one VLESS tunnel, connect directly or are blocked. A Linux-container memory gate is evidence for its tested workload, not a hardware certification.

<div class="kp-actions" markdown>
[Get started](getting-started.md){ .md-button .md-button--primary }
</div>

</div>

[![KeenProxy web panel overview with synthetic traffic](../assets/screenshots/readme-overview.png){ .kp-hero__shot }](overview.md)

</section>

<section class="kp-section" markdown>

## What it does

<div class="kp-grid" markdown>

<div class="kp-card" markdown>
:material-devices:{ .kp-card__icon }

### Device and network policies

Split routing, full tunneling, or direct access per network, with per-device overrides by MAC address.
</div>

<div class="kp-card" markdown>
:material-earth:{ .kp-card__icon }

### Domain, IP and UDP-port groups

Route manual domain, CIDR and UDP-port entries through VLESS, Direct or Block.
</div>

<div class="kp-card" markdown>
:material-vpn:{ .kp-card__icon }

### One lightweight connection

One embedded VLESS connection over TCP, using no transport security, TLS or Reality. No external client is required.
</div>

<div class="kp-card" markdown>
:material-shield-sync:{ .kp-card__icon }

### Bounded by design

Configuration limits and production runtime controls target the 64 MiB daemon memory gate.
</div>

<div class="kp-card" markdown>
:material-dns:{ .kp-card__icon }

### DNS and blocklists

A local UDP/TCP DNS frontend with DoH/DoT resolvers, selectable DNS routing and block groups.
</div>

<div class="kp-card" markdown>
:material-file-document-check-outline:{ .kp-card__icon }

### Review before Apply

Every change goes into one shared draft. Apply it when ready, or discard it; validation names invalid fields.
</div>

</div>

</section>

<section class="kp-section" markdown>

## How it works

<div class="kp-steps" markdown>

<div class="kp-step" markdown>
### Add a connection

Paste one VLESS link and preview its parsed settings.
</div>

<div class="kp-step" markdown>
### Define groups

Collect domains, addresses or UDP ports and pick where they go.
</div>

<div class="kp-step" markdown>
### Choose devices and Apply

Select which networks and clients follow the rules, then apply the draft.
</div>

</div>

KeenProxy also watches its interception rules. On compatible Keenetic/Netcraze firmware, a netfilter hook requests a check after firewall changes; a periodic watchdog remains active everywhere, including OpenWrt. [How rule recovery works](network-flow.md#how-firewall-rules-recover-after-a-firmware-change).

</section>

<section class="kp-section" markdown>

## A look at the panel

<div class="kp-gallery" markdown>

<figure markdown>
[![Micro domain groups and targets](../assets/screenshots/en-rules.png)](user-guide.md)
<figcaption>Rules</figcaption>
</figure>

<figure markdown>
[![Micro VLESS connection](../assets/screenshots/en-connections.png)](user-guide.md)
<figcaption>Connection</figcaption>
</figure>

</div>

</section>

<section class="kp-cta" markdown>

## Explore the panel

The overview describes the Micro workflow and its routing policies.

<div class="kp-actions" markdown>
[Read the overview](overview.md){ .md-button .md-button--primary }
</div>

<p class="kp-note">KeenProxy is experimental. Compatibility depends on the router architecture, firmware, kernel capabilities, and build features.</p>

If KeenProxy is useful to you, you can [support the project on Boosty](https://boosty.to/ordosystems/donate).
{ .kp-note }

</section>

</div>
