<p align="center">
  <a href="https://j000k3r.github.io/probeglass-website/">
    <img src="docs/images/banner.svg" alt="ProbeGlass: Probe everything. Miss nothing. Know when something in your homelab breaks. Self-hosted, one container, open source." width="100%">
  </a>
</p>

<p align="center">
  <a href="https://github.com/j000k3r/probeglass/actions/workflows/ci.yml"><img src="https://github.com/j000k3r/probeglass/actions/workflows/ci.yml/badge.svg" alt="CI" height="20"></a>
  <a href="https://scorecard.dev/viewer/?uri=github.com/J000K3R/probeglass"><img src="https://api.scorecard.dev/projects/github.com/J000K3R/probeglass/badge" alt="OpenSSF Scorecard" height="20"></a>
  <a href="https://github.com/j000k3r/probeglass/releases"><img src="https://img.shields.io/github/v/release/j000k3r/probeglass?sort=semver" alt="Release" height="20"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="License: MIT" height="20"></a>
  <a href="Dockerfile"><img src="https://img.shields.io/badge/image-~27%20MB%20(~6%20MB%20compressed)-informational" alt="Image size" height="20"></a>
  <a href="https://j000k3r.github.io/probeglass-docs/about"><img src="https://img.shields.io/badge/hobby%20project-no%20support%2C%20no%20warranty-orange" alt="Hobby project" height="20"></a>
</p>

<p align="center">
  <a href="https://j000k3r.github.io/probeglass-website/"><b>Website</b></a> ·
  <a href="https://j000k3r.github.io/probeglass-website/demo.html"><b>Live demo</b></a> ·
  <a href="https://j000k3r.github.io/probeglass-docs/"><b>Documentation</b></a> ·
  <a href="https://mos-official.net/de/apps.html?search=probeglass"><b>MOS Hub</b></a> ·
  <a href="https://github.com/J000K3R/probeglass-homeassistant"><b>Home Assistant</b></a>
</p>

**ProbeGlass** watches your servers, services and network, and tells you the
moment one of them stops answering. One container, one SQLite file, a few
megabytes of memory — and a dashboard that answers what you ask during an
outage: *what is down, since when, and how often has it happened?*

<p align="center">
  <a href="https://j000k3r.github.io/probeglass-website/demo.html"><img src="docs/images/headings/live-demo.svg" alt="Open the live demo: the real dashboard in your browser, one sensor of every type" width="49%"></a>
  <a href="https://mos-official.net/de/apps.html?search=probeglass"><img src="docs/images/headings/mos-hub-card.svg" alt="Install it from the MOS Hub: one click on MOS, nothing to prepare by hand" width="49%"></a>
</p>

> **0.7.0: knows your network, guards itself.** A network scan that says what
> each device is and what is worth watching; encrypted backups; an audit log and
> a security check under Settings; and a container that drops root and every
> capability it does not need.

<a name="what-it-looks-like"></a>
<p><img src="docs/images/headings/looks.svg" alt="What it looks like" width="100%"></p>

<a href="docs/images/dashboard.png"><img src="docs/images/dashboard.png" alt="The dashboard: a sentence at the top saying two sensors are down, the uptime, latency and probe figures beside it, every sensor drawn as a lamp in a rack by site, and below them the sensor cards in groups." width="100%"></a>

| | |
|---|---|
| <a href="docs/images/detail.png"><img src="docs/images/detail.png" alt="One sensor in its own window: the latency of the last 24 hours as a chart, a strip of the checks, and the individual probes below." width="100%"></a> | <a href="docs/images/dashboard-map.png"><img src="docs/images/dashboard-map.png" alt="The map on a world view with the two sites marked, drawn by ProbeGlass itself from embedded data." width="100%"></a> |
| <sub><b>One sensor</b> — charts, uptime and incidents for the window you pick.</sub> | <sub><b>The map</b> — drawn from data inside the binary, no tile server needed.</sub> |

Five views of the same sensors — **cards, list, tree, wall and map** — and
**eight themes**. Click through it yourself in the
[live demo](https://j000k3r.github.io/probeglass-website/demo.html).

<a name="what-it-does"></a>
<p><img src="docs/images/headings/features.svg" alt="What it does" width="100%"></p>

- **Eighteen sensor types** with device and app templates, configured in the web UI
  or declared in YAML.
- **A network scan** that finds what is on your network, says what each device is
  and suggests the checks worth having.
- **Alerts** over nine channels, with retries, reminders and a recovery message
  that names the real downtime.
- **History that stays** — raw for 7 days, hourly for 90, daily forever — and
  **incidents** you can acknowledge.
- **A public status page** for the people who use your homelab.
- **Accounts** with viewer, operator and admin roles, optional two-factor sign-in
  and read-only API keys.
- **Home Assistant**: every sensor as an entity, through the
  [ProbeGlass integration](https://github.com/J000K3R/probeglass-homeassistant) in HACS.
- **Backups** on a schedule, optionally encrypted, restored in one step.
- **English and German**, a simple and an advanced interface, and search across
  everything.

<a name="sensors"></a>
<p><img src="docs/images/headings/sensors.svg" alt="Sensors" width="100%"></p>

| Type | Checks |
|---|---|
| `http` | A URL answers with the expected status, optionally with matching content |
| `tcp` | A port accepts a connection, optionally over TLS or with send/expect |
| `tls` | A certificate's days left, name and chain |
| `ping` | ICMP round trip |
| `speedtest` | Download, upload and ping of your connection, over Cloudflare or your own LibreSpeed |
| `dns` | A name resolves against the resolver you name |
| `ssh`, `smtp`, `imap` | The server answers with its greeting line |
| `udp` | A datagram gets the expected reply |
| `redirect` | A URL redirects where it should |
| `hop` | The router at a given hop on the path still answers |
| `docker` | A container runs, is healthy and does not keep restarting |
| `docker_updates` | Which containers have a newer image, with versions |
| `snmp` | One OID from a switch, NAS or UPS, over v1, v2c or v3 |
| `nut` | A UPS through Network UPS Tools: mains, battery, runtime, load |
| `mos` | A NAS running MOS: disk temperatures, SMART, pools, mapped temperature and power sensors |
| `duplicati` | Every backup job on a Duplicati server ran, on time and without errors |
| `syslog` | Errors and matching messages a device sends, or silence |

Templates add the right set of checks for QNAP, Synology, UniFi, APC, MOS and
common homelab apps in one step. Every option is in the
[sensor reference](https://j000k3r.github.io/probeglass-docs/concepts/sensors).

<a name="alerts"></a>
<p><img src="docs/images/headings/alerts.svg" alt="Alerts" width="100%"></p>

**E-mail, Home Assistant, Telegram, Discord, Matrix, ntfy, Gotify, Slack** and
**webhooks** with an HMAC signature — picked per sensor, with your own message
templates and a weekly report. Credentials are never sent back by the API.
Details in [Alerts](https://j000k3r.github.io/probeglass-docs/concepts/alerts).

<a name="install"></a>
<p><img src="docs/images/headings/install.svg" alt="Install" width="100%"></p>

**On MOS**, install ProbeGlass from the
[MOS Hub](https://mos-official.net/de/apps.html?search=probeglass) — nothing to
prepare by hand.

**With Docker Compose**, the [compose file](docker-compose.yml) comes hardened:

```bash
git clone https://github.com/j000k3r/probeglass.git
cd probeglass
docker compose up -d
```

**With plain Docker:**

```bash
docker run -d --name probeglass --restart unless-stopped \
  -p 8080:8080 -v probeglass-data:/data \
  --cap-drop ALL --cap-add CHOWN --cap-add DAC_READ_SEARCH \
  --cap-add SETUID --cap-add SETGID --cap-add NET_RAW \
  --read-only --tmpfs /tmp:rw,noexec,nosuid,size=256m \
  --security-opt no-new-privileges:true \
  ghcr.io/j000k3r/probeglass:0.7.0
```

Then open <http://localhost:8080> and create the first account. Tags: `0.7.0`
is exact, `0.7` follows patch releases, `latest` the newest release. More in
[Installation](https://j000k3r.github.io/probeglass-docs/getting-started/install).

<a name="why-another-monitor"></a>
<p><img src="docs/images/headings/why.svg" alt="Why another monitor?" width="100%"></p>

| | ProbeGlass | Typical container-based monitor |
|---|---|---|
| Memory at idle | ~3 MB | 200–400 MB |
| Runtime dependencies | none — one static Go binary | Node.js, a JVM or a full stack |
| Frontend build | none — plain ES modules, embedded | npm, a bundler, a CDN |
| Data | one SQLite file you can copy | a database server or a volume of JSON |

<a name="documentation"></a>
<p><img src="docs/images/headings/docs.svg" alt="Documentation" width="100%"></p>

| | |
|---|---|
| **Getting started** | [Install](https://j000k3r.github.io/probeglass-docs/getting-started/install) · [First sensor](https://j000k3r.github.io/probeglass-docs/getting-started/first-sensor) · [Demo data](https://j000k3r.github.io/probeglass-docs/getting-started/demo-data) |
| **Concepts** | [Sensors](https://j000k3r.github.io/probeglass-docs/concepts/sensors) · [Alerts](https://j000k3r.github.io/probeglass-docs/concepts/alerts) · [History](https://j000k3r.github.io/probeglass-docs/concepts/history) · [Security](https://j000k3r.github.io/probeglass-docs/concepts/security) |
| **Configuration** | [Overview](https://j000k3r.github.io/probeglass-docs/configuration/) · [YAML file](https://j000k3r.github.io/probeglass-docs/configuration/file) · [Environment](https://j000k3r.github.io/probeglass-docs/configuration/environment) |
| **Operations** | [Backup](https://j000k3r.github.io/probeglass-docs/operations/backup) · [Upgrading](https://j000k3r.github.io/probeglass-docs/operations/upgrading) · [Reverse proxy](https://j000k3r.github.io/probeglass-docs/operations/reverse-proxy) · [Network scan](https://j000k3r.github.io/probeglass-docs/operations/network-scan) · [Home Assistant](https://j000k3r.github.io/probeglass-docs/operations/home-assistant) · [Troubleshooting](https://j000k3r.github.io/probeglass-docs/operations/troubleshooting) |
| **Reference** | [HTTP API](https://j000k3r.github.io/probeglass-docs/reference/api) · [CLI](https://j000k3r.github.io/probeglass-docs/reference/cli) · [FAQ](https://j000k3r.github.io/probeglass-docs/reference/faq) |

<a name="security"></a>
<p><img src="docs/images/headings/security.svg" alt="Security" width="100%"></p>

The container drops root right after the start and keeps only the one capability
ping needs; the image is distroless, signed and scanned on every push. Sign-ins
are throttled, two-factor is optional per account, and **Settings → Security**
shows an audit log and checks the installation for what to fix. How to report a
vulnerability and what is checked: [SECURITY.md](SECURITY.md).

<a name="status"></a>
<p><img src="docs/images/headings/status.svg" alt="Status" width="100%"></p>

Version 0.7.0 — the foundation works and is in daily use; the feature set is
still growing. Next up in 0.8.0: the MOS sensor, already
in the `dev` image, and a speed test, see the
[roadmap](docs/ROADMAP.md) and the [changelog](CHANGELOG.md).

> **A hobby project, written with an AI coding agent, without warranty.** There is
> no company, no support contract and no security audit behind it. Do not make it
> your only line of defence: if a missed alert would cost you money, keep a second,
> independent check. [Who makes this, and how](https://j000k3r.github.io/probeglass-docs/about).

<a name="development"></a>
<p><img src="docs/images/headings/development.svg" alt="Development" width="100%"></p>

`make` lists every task; `make run`, `make test` and `make lint` are the ones you
need. There is no frontend build step. See
[ARCHITECTURE.md](docs/ARCHITECTURE.md) and [CONTRIBUTING.md](CONTRIBUTING.md).

<a name="license"></a>
<p><img src="docs/images/headings/license.svg" alt="License" width="100%"></p>

MIT — see [LICENSE](LICENSE). Use it, change it, ship it, keep the notice; it
comes with no warranty of any kind. The map's Austrian district borders come from
Statistik Austria and its town names from GeoNames, both under CC BY 4.0.

<p align="center">
<a href="https://www.star-history.com/?repos=j000k3r%2Fprobeglass&type=date&legend=top-left">
 <picture>
   <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/chart?repos=j000k3r/probeglass&type=date&theme=dark&legend=top-left" />
   <source media="(prefers-color-scheme: light)" srcset="https://api.star-history.com/chart?repos=j000k3r/probeglass&type=date&legend=top-left" />
   <img alt="Star History Chart" src="https://api.star-history.com/chart?repos=j000k3r/probeglass&type=date&legend=top-left" />
 </picture>
</a>
</p>
