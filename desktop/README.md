# Tailscale Proxy — desktop app

The menu-bar app for `tsp`: one native menu (an `NSMenu` on macOS, the system tray menu on Windows and Linux), no
web view. It drives [`core.Controller`](../core/controller.go) **in-process** to share dev servers online, reads the
local HTTPS names with [`core.LocalStatus`](../core/local_apps.go), and edits the shared `~/.tsp/config.json`, so
the app and the `tsp` CLI always agree.

> **Download a build:** [the desktop release](https://github.com/meabed/dev-server-proxy/releases/tag/desktop-latest) ·
> [docs page](https://tailscaleproxy.vercel.app/desktop).

Built with [Wails v3](https://v3alpha.wails.io) for its native tray menus and alerts. It is a separate Go module, so
the CLI module stays dependency-free; it imports `core` through a local `replace` directive.

## The menu

- **Sharing online:** one row per provider (Tailscale, Cloudflare) with a coloured status dot and a submenu: the base
  URL (click copies it), the detail (the Cloudflare tunnel's health), the problem with its **Fix** (open the page or
  copy the command), **Anyone with the Link (Funnel)** / **My Tailnet Only (Serve)** for Tailscale, turn the provider
  on or off, Cloudflare's **Set Up** (copies `tsp share cloudflare on --zone example.com --env-file .env`), its
  credentials, zone, DNS records and last sync with **Sync Now**, **Delete Tunnel and DNS Records…** and **Forget
  Credentials…** once it is off, **Check Links…** (DNS, certificate, status of every link), and **Help: How … Sharing
  Works** (the provider's docs section).
- **This Mac:** each `https://<name>.localhost` app (name, port, CPU, memory) with a submenu in three sections:
  **Open** (its `.localhost` name, Tailscale and Cloudflare links, `127.0.0.1:<port>`), **Copy** (Local URL, Tailscale
  Link, Cloudflare Link, All Details) and **Process** (runtime, pid, CPU, memory, processes, uptime, folder: readable
  rows, a click copies the line or opens the folder), then **Stop…**. A link whose provider is not online yet is marked
  *not online*, and clicking it offers to turn that provider on. An app whose process exited shows as such until the
  proxy drops it. Notes say why the list may be short. **Open Dashboard**, **Rescan Now** (`tsp reload`) and **Restart
  Local Proxy** (`tsp restart`).
- **Online:** only with no local HTTPS proxy on the machine: each app the app itself shares through Tailscale, the
  same way.
- **Settings:** every config key, grouped (finding dev servers, sharing online, `https://*.localhost`, the app), as
  checkboxes and choices; **Edit Config File…** for values outside the presets.
- **Check for Updates…** (the app's own `desktop-latest` release), Documentation, About, Quit.

Stop asks first in a native alert: the process, what it costs and the exact command, with **Stop** (SIGTERM),
**Force Stop** (SIGKILL to every process of it) and **Copy Command**, through `core.PlanStop` (the same checks as
`tsp stop`). A stop that times out offers Force Stop.

The menu is rebuilt only when its rows change (an app starts or stops, a setting shows more). Otherwise a refresh
every 3 seconds updates labels, ticks and enabled states in place, so an open menu never closes or jumps while CPU
and memory tick.

## Run it (dev)

Requires Go 1.27+ and a C toolchain (Xcode CLT on macOS; GTK4 + WebKitGTK 6.0 dev packages on Linux, which Wails
links). From this directory:

```bash
go build -o tsp-app . && ./tsp-app
```

Sharing online is the `tailscale` (on by default) and `cloudflare` (off) settings: the local HTTPS proxy shares, and
the menu shows each provider's state (`core` sharing status, the same as `tsp share`) and turns it on or off. With no
proxy on the machine, the app shares Tailscale by itself (`core.Controller`) while it runs, retrying a failed start
every minute; Cloudflare needs the proxy. `tsp doctor` checks both providers.

## Release builds

Installers come from the **`desktop-release`** GitHub workflow
([`.github/workflows/desktop-release.yml`](../.github/workflows/desktop-release.yml)): run it from the Actions tab
with a version (e.g. `0.2.0`). It builds on macOS (arm64 + Intel), Windows and Linux, packages each
(`make-macos-dmg.sh` → `.dmg`, windowsgui `.exe` → `.zip`, Linux `.tar.gz`) and updates the `desktop-latest` release,
whose name carries the version the app's update check compares.

Builds are **unsigned**: code-signing and notarization (macOS) and an Authenticode certificate (Windows) are next.

## Layout

| File | Responsibility |
| --- | --- |
| `main.go` | App setup, the refresh loop, sharing on/off, saving settings |
| `menu.go` | Rows as data → the native menu, updated in place when only text and state change |
| `view.go` | What the menu shows: sharing per provider, online apps, this machine's apps with every link |
| `settings.go` | The Settings submenu: every config key, presets, runtimes |
| `stop.go` | Stop confirmation and result alerts, update and About alerts |
| `update.go` | The app's update check against the `desktop-latest` release |
| `icon.go` | The tray icon and the menu's status dots (drawn at 2x) |
| `autostart_*.go` | Open at login: LaunchAgent (macOS), `.desktop` autostart (Linux), `HKCU…\Run` (Windows) |
