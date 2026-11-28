# AGENT.md

Single source of truth for agents and contributors. **Rules, code style, patterns,
and workflow live here.** User docs live on the site (`website/content/*.mdx`), internals
in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) — don't inline them here; keep them updated
as features change.

## What this is

`dev-code-proxy` (binary **`dcp`**) — a single-binary Go CLI that discovers local
dev servers by listening **port** and shares them online through each provider the
config turns on: **one** Tailscale Serve/Funnel entry routed by URL path (on by default),
and a Cloudflare Tunnel routed by hostname (off by default):

```
https://<node>.ts.net/<project>/foo     →   strip segment → 127.0.0.1:<port>/foo
https://<app>-<machine>.<zone>/foo      →   tunnel → host router → 127.0.0.1:<port>/foo
```

Commands: `dcp status` (everything at a glance, `--json`, `--watch`), `dcp tailscale` and
`dcp cloudflare` (one provider in detail; `on|off`, Cloudflare `sync`), `dcp check` (every link
from the outside), `dcp ls` (one line per app and link),
`dcp url <app>`, `dcp open <app>`, `dcp run`, `dcp stop`, `dcp doctor`, `dcp stats`,
`dcp logs`, `dcp configure`, `dcp service`, `dcp restart`/`reload`, `dcp update`,
`dcp uninstall`; bare `dcp` / `dcp start` prints `dcp status` while the proxy runs, else
shares Tailscale from the terminal.

It also serves apps locally at stable HTTPS names (`https://<name>.localhost` behind
`dcp proxy` on 443 with its own CA): every dev server the proxy finds by itself (the same
discovery, named by the project's config or its folder), and apps started with `dcp run`;
from a boot service that updates itself live.

Self-hosted ngrok alternative. Go **stdlib only**, zero runtime dependencies,
cross-platform (macOS, Linux, Windows, WSL). Module `github.com/meabed/dev-code-proxy`.

## Spec & reference docs (keep updated; link, don't duplicate)

| Topic | File |
| --- | --- |
| User docs (the one source: install, guides, commands, troubleshooting) | `website/content/*.mdx` → https://dev-code-proxy.com · [website/README.md](website/README.md) |
| Internals: both proxies, the supervisor and live updates, logs and metrics | [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) |
| Testing approach & helpers | [docs/TESTING.md](docs/TESTING.md) |
| Release process | [docs/RELEASING.md](docs/RELEASING.md) |
| Entry point (short; links to the site) | [README.md](README.md) |

When a flag or behavior changes, update the site page that describes it, the CLI's
help, and ARCHITECTURE.md when internals change. The README is the front page on GitHub and npm: the value, the
animated pictures, a quick start, diagrams and a command table; details link to the site.

## Repo map

The engine + CLI live in **`core/`** (`package core`, importable). Root `main.go`
is a thin `package main` shell (`core.Run`). The desktop app is a **separate Go
module** under `desktop/` that imports `core` and drives it in-process.

| File | Responsibility |
| --- | --- |
| `main.go` (root) | Thin entry — `os.Exit(core.Run(os.Args[1:]))` |
| `core/dispatch.go` | Subcommand dispatch (bare `dcp` / leading flag → `start`); `Version` |
| `core/cli.go` | `start`: flags, server lifecycle, signal handling, header; the help text |
| `core/commands.go` | `configure`, `doctor` (with `shareChecks`: one check per provider), `parseFlags` |
| `core/share_cmd.go` | Switching providers (`tailscaleSet`, `cloudflareSet`: on/off/sync, `--purge`, `--forget`; saves the config, waits for the proxy, prints each step), `dcp check`, `dcp ls`, `dcp url`, `dcp open` (`linkRows`, `pickLink`), `PurgeCloudflare`, `ForgetCloudflare`, `CheckLinks` |
| `core/status_cmd.go` | `dcp status` (the overview, `--json`, `--watch`), `dcp tailscale` and `dcp cloudflare` (each provider in detail: machine, entry, credentials, tunnel, connector heartbeat, DNS, API budget, dashboard and guide links) |
| `core/share_status.go` | `shareStatus`/`providerStatus`: sharing per provider (on, online, base, problem, fix, docs, enable) from the config and `online.json`, for every surface (`dcp status`, doctor, dashboard, desktop) |
| `core/share_check.go` | `checkLink`/`waitLink`: a link from the outside — DNS via 1.1.1.1, TLS certificate (issuer, expiry), HTTP status |
| `core/cloudflare.go` | Cloudflare sharing: API client (token, or Global API Key + email), `~/.dcp/secrets.json` (0600), the tunnel `dcp-<machine>` and one proxied CNAME per app (`sync`), the host router on `port+1`, the `cloudflared` connector (downloaded checksum-verified into `~/.dcp/tools`), `purgeCloudflare`, `cloudflareProblem`, the docs anchors every fix links to |
| `core/controller.go` | **`Controller`** (Start/Stop/Status/OnChange), `Options`/`OptionsFromConfig`, `CheckTailscale` — the embedder API; export only what `desktop/` uses |
| `core/local_apps.go` | The local half for the desktop app: `LocalStatus` (apps with stats and their Tailscale and Cloudflare links), `ProcessMeter`, `PlanStop`/`StopPlan.Run` |
| `core/share.go` | Sharing online inside the local HTTPS proxy, per provider (config `tailscale`, default on; `cloudflare`, default off): the `sharer` loop; Tailscale's routing proxy on `port` (one holder: a new worker waits for the old one; never `SO_REUSEPORT`) and Funnel/Serve entry kept in place, each failure with its fix (`tailscaleProblem`); Cloudflare through `cloudflare.go` |
| `core/online.go` | `~/.dcp/online.json`: per provider (`tailscale`: mode, base, apps, problem, fix, docs; `cloudflare`: base, detail, apps, problem, fix, docs), written by whatever shares (the proxy, a terminal `dcp start`, the desktop app) after each look; `appLinks`: each app's links by port and provider (online, else the one it gets once its provider is online); `machineLabel` |
| `core/config.go` | `Config`, `defaultConfig()` overlay, `LoadConfig`/`SaveConfig`/`ConfigPath` (`~/.dcp/config.json`), `writeFileAtomic` (every state file) |
| `core/statedir.go` | `stateDir`: `~/.dcp`, everything dcp keeps for a user |
| `core/discover.go` | `Service`/`Duplicate` model, runtime classification, slug from project root, `buildServices` |
| `core/discover_unix.go` | `//go:build !windows` — `lsof`/`ps` listeners + parsers |
| `core/discover_windows.go` | `//go:build windows` — `netstat`/`tasklist` + parsers |
| `core/store.go` | `routeStore`: `refresh`, debounced de-registration |
| `core/proxy.go` | `newHandler`: reverse proxy, path routing, cookie affinity, Host rewrite |
| `core/expose.go` | `Runner` iface, `Mode` (Funnel/Serve), `tailscale serve\|funnel\|set`, `nodeDNSName`, accept-dns |
| `core/doctor.go` | `runDoctor` + `check{}` + `printChecks`; `dcp doctor` adds `localHTTPSChecks` (shared with `dcp service status`) |
| `core/output.go` | Start header, service URLs, duplicate notes |
| `core/poll.go` | Periodic re-scan loop + logging (CLI) |
| `core/update.go` | Self-update: standalone replaces itself; brew/npm run their upgrade (npm first: Homebrew's Node keeps globals under `/opt/homebrew/lib/node_modules`) |
| `core/local_routes.go` | `localRoute`, name rules, the per-route file registry (`~/.dcp/routes`), stable port pick |
| `core/local_ca.go` | Local CA (name-constrained to `localhost`), per-name leaf issuer with a bounded cache, `caTrusted` |
| `core/local_proxy.go` | `dcp proxy`: `localServer` (HTTPS by Host, metrics, `selfCheck`, graceful `shutdown`), its three modes (supervisor, worker, standalone), `proxy.json` |
| `core/supervisor_unix.go` | The boot service after the privilege drop: holds the 443 sockets, runs `~/.dcp/bin` workers, live swap on readiness, rollback, crash backoff, built-in fallback, liveness |
| `core/metrics.go` | Per-name atomic counters + latency histogram, `meteredWriter`, connection states, the admin socket (`run/<pid>.sock`), per-minute history (`logs/stats.jsonl`) |
| `core/applog.go` | slog JSON event log (`logs/proxy.jsonl`) with a multi-process rotating writer |
| `core/stats_cmd.go` | `dcp stats` and `dcp logs` |
| `core/local_run.go` | `dcp run`: the project config or an explicit command (one quoted command runs in the shell), env, registration, signal pass-through |
| `core/project_config.go` | The project config resolver (`.dcp.json`, package.json, deno.json(c), pyproject.toml, Cargo.toml, composer.json), cached per file; minimal TOML table reader |
| `core/local_watch.go` | The local proxy's watcher: discovery into an in-memory store keyed by name, adaptive interval, on-demand rescan for unknown names |
| `core/local_pages.go` | What the local proxy answers itself: the `dcp.localhost` dashboard (template `core/assets/pages.html`: a card per provider with its problem, fix and Cloudflare tunnel/heartbeat/API budget, a link row per app and provider, a filter), `/api/status` (`proxy.sharing`, per app `links`), the stop, rescan and restart APIs, the embedded Martian Mono font, 404/502 pages (HTML or text), port 80 (same pages over https) |
| `core/local_options.go` | The local proxy's settings, live from config.json: `localDashboard` (on), `localCatchAll` (off: unknown names get no certificate, port 80 closes), `discover`, `localRequestLog` |
| `core/restart.go` | `dcp restart` (the supervisor swaps in a fresh copy of the release serving, over the admin socket) and `dcp reload` (re-read settings, scan now); `RestartLocalProxy`/`ReloadLocalProxy` for the desktop app |
| `core/tool_path.go` | `toolPath`: finds tailscale and docker outside a bare PATH (the boot service, an app opened from the Finder) |
| `core/stop.go` | `dcp stop <name\|port\|--pid>` and the dashboard's Stop: verify, signal, wait, per-OS commands (`process_*.go` signals) |
| `core/local_service.go` | `dcp service install/uninstall/status` (launchd/systemd), sudo re-run, test seams |
| `core/proxy_bin.go` | The proxy's copies in `bin/` (`dcp-<release>`, `state.json`: current, previous, bad), `syncProxyBin` (newer CLIs copy themselves in), `markBad`, `versionLess` |
| `core/autoupdate.go` | Daily release check (ETag) + checksummed install into `bin/` (skips bad releases); `update.json`; the CLI's once-a-day notice |
| `core/uninstall.go` | `dcp uninstall`: Serve/Funnel entry (only dcp's), service, CA trust, state dir, how to remove the CLI |
| `core/local_trust.go` | `dcp trust`: per-OS trust-store commands |
| `core/service_*.go` / `core/process_*.go` | Build-tagged init-system paths; pid liveness, stop, privilege drop |
| `core/detach.go` (+ `detach_unix.go` / `detach_windows.go`) | `--bg` background spawn; the build-tagged files hold only `detachSysProcAttr` |
| `desktop/` | **Separate module** — Wails v3 tray app with a native menu (no web view) over `core.Controller` and `core.LocalStatus`. See [desktop/README.md](desktop/README.md) |

Tests are `*_test.go` beside each file in `core/`. The test binary doubles as dcp
(`DCP_TEST_AS_DCP=1`, `supervisor_unix_test.go`), so the supervisor tests run real workers.
See [docs/TESTING.md](docs/TESTING.md).

## Code style

- **`core` is stdlib-only.** No third-party runtime dependencies in the engine/CLI
  — keep it that way. (The `desktop/` module is separate and may use Wails.)
- One clear responsibility per file; split when a file grows.
- Concise doc comments on exported identifiers; match the surrounding density. No
  noisy inline narration.
- `gofmt`-clean and `go vet`-clean before committing.
- Wrap errors with context (`fmt.Errorf("…: %v", err)`); surface `stderr` from
  external commands in the message.

## Patterns (follow these)

- **External commands go through the `Runner` interface** (`expose.go`). Real impl
  is `execRunner`; tests inject `fakeRunner` / `scriptRunner`. Don't call
  `exec.Command` for `tailscale`/`lsof` outside Runner-backed helpers.
- **Platform differences use build tags** (`//go:build !windows` / `windows`), not
  runtime `runtime.GOOS` checks — for discovery and detach.
- **Config:** always start from `defaultConfig()` then overlay the file; zero values
  are **not** defaults. Per-run flags override config.
- **Doctor `Check`:** `Fix` prints only when the check fails; `Note` is advisory and
  prints regardless. Advisories (e.g. the MagicDNS note) keep `OK: true` so they
  never fail `doctor`.
- **Modes:** `ModeFunnel` (public) vs `ModeServe` (config `private`: `dcp tailscale on --tailnet`).
- **Providers:** every sharing surface reads `readShareStatus` (config + `online.json`); every problem carries a fix
  (a command or a page) and a docs link to an anchor on `/share` or `/installation` (`docs*` in `cloudflare.go`).
  Rename a heading on those pages only together with those constants.
- **Cloudflare:** dcp touches only its own tunnel (`dcp-<machine>`) and DNS records that point at it; it refuses a
  hostname someone else holds. Credentials never go on a command line (the connector gets its token in the env).
- **Proxy:** first path segment = slug, stripped before forwarding; dial
  `127.0.0.1:<port>`; rewrite `Host: localhost:<port>`; cookie route-affinity
  (`dcp_route`) routes prefix-less asset/HMR requests; SSE streamed, WebSocket
  upgrades proxied.
- **Slug matching:** slugs are canonically dash-separated (`slugify`). With
  `--match-separators` (default on), `routeStore.lookup` retries an exact miss
  with `_`→`-`, so `/module_api/` reaches the `module-api` route. Off = exact-dash.
- **De-registration is debounced** by `deregisterCycles` so brief restarts don't
  flap routes.
- Default presents a **local** request to apps (`X-Forwarded-*`, not PROXY
  protocol); `--forward-host` is opt-in for apps needing the public host.

## Conventions (behavior rules established across sessions)

- **Local HTTPS names:** a `dcp run` route is one file per running run, removed on exit and
  ignored once its pid is gone; never a shared mutable file. Found routes live only in the
  worker's memory; a `dcp run` route wins over a found one of the same name. One project
  config resolver serves both sides; an invalid file leaves its project out and is reported
  (`dcp ls`, doctor, dashboard), never guessed around. The CA only ever signs
  `localhost` names (name constraint + issuer check). The service binary is a root-owned
  launcher: it binds 443, drops to the user for good and supervises workers from
  `~/.dcp/bin` (root never runs a user-writable file). A new release serves only after its
  readiness check; one that fails or dies within probation is marked bad and the previous
  copy serves. Never `Shutdown` a server before closing its listeners and letting busy
  connections finish (`localServer.shutdown`). Bump `launcherRevision` only when the
  launcher itself changes (that reinstall asks sudo).
  Commands that need the terminal (sudo, the macOS trust dialog) go through `interactive`;
  tests pin `geteuid`/`interactive`/`serviceRunner` and never touch the real service paths.

- **System/global mutations are opt-in, default off, never silently reverted, and
  log how to undo.** Examples: `--accept-dns` (default unset = leave Tailscale DNS
  alone), `--bind` (default `127.0.0.1`; warn when binding beyond loopback).
- Validate user-facing flag values; reject bad input with **exit code 2** and a
  clear message.
- A terminal `dcp start` resets its Serve/Funnel entry **synchronously** on exit (Ctrl-C) and listens before exposing.
  The proxy's share (`share.go`) never resets on exit; it replaces only an entry that points at dcp. Turning
  Cloudflare off stops the connector and keeps the tunnel and DNS; only `dcp cloudflare off --purge` deletes them.
- Prefer the smallest accurate change; no legacy/back-compat shims unless asked.

## Dev workflow

- **Go** is installed via Homebrew. If `go` is stale:
  `export GOROOT=/opt/homebrew/opt/go/libexec; export PATH="$GOROOT/bin:$PATH"`.
- Format / lint: `gofmt -w .` · `go vet ./...`  (or `bun run format` / `bun run lint`).
- Test: `go test -count=1 ./...` (CI uses `-race`). Always cross-check Windows:
  `GOOS=windows GOARCH=amd64 go build -o /dev/null .`.
- Build: `go build -o dcp .` · all release targets (snapshot): `bun run build:binaries`.
- Desktop app (separate module, needs CGO; Wails links the system webview even though the app shows none):
  `cd desktop && go build -o dcp-app .` (package with `wails3 build`). See
  [desktop/README.md](desktop/README.md).
- Website (`website/`, TanStack Start + MDX, prerendered to static HTML for Vercel): `cd website && bun run build`
  (all pages + Pagefind index), then `bun run lint` · `bun run format:check` · `bun run typecheck`. Pages are
  `website/content/*.mdx`; sidebar order and titles are `website/src/lib/pages.ts`. See
  [website/README.md](website/README.md).
- Animated pictures (README, npm, the site): `bun run art` (`scripts/readme-art.mjs`) writes
  `website/public/readme/{flow,terminal}-{light,dark}.svg`, served at `https://dev-code-proxy.com/readme/`. Plain
  SVG with CSS and SMIL (GitHub shows them as `<img>`), still under reduced motion. The site's own request figure
  (`website/src/components/request-flow.tsx`) draws the same flow: change both together.
- **Branching:** work on `master` (the default branch). Pushes to `master`/`main`
  trigger semantic-release. Branch first if asked to commit on the default branch;
  push/commit only when the user asks.
- **Conventional commits drive releases:** `feat:` → minor, `fix:` → patch,
  `docs:` / `chore:` / `test:` → no release. See [docs/RELEASING.md](docs/RELEASING.md).
