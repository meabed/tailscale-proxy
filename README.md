# dev-code-proxy (`dcp`)

[![ci](https://github.com/meabed/dev-code-proxy/actions/workflows/ci.yml/badge.svg)](https://github.com/meabed/dev-code-proxy/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/dev-code-proxy)](https://www.npmjs.com/package/dev-code-proxy)
[![docs](https://img.shields.io/badge/docs-dev--code--proxy.com-3e63dd)](https://dev-code-proxy.com)
[![license](https://img.shields.io/badge/license-MIT-lightgrey)](LICENSE)

**Real HTTPS addresses for your local dev servers.** Start your app the way you always do. dcp finds it, gives it a
trusted `https://<name>.localhost` on your machine, and a link online that stays the same: through Tailscale, through
a Cloudflare Tunnel under your own domain, or both. Use it for webhooks, OAuth callbacks, your phone and your
teammates.

```
https://api.acme.localhost                     → only this machine          found by itself, trusted certificate
https://bigfoot.tail1234.ts.net/api/           → anyone with the link       Tailscale Funnel, on by default
https://api-acme-bigfoot.example.com           → anyone with the link       Cloudflare Tunnel, your domain
```

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://dev-code-proxy.com/readme/flow-dark.svg">
  <img alt="A browser on the Mac reaches the app through the local dcp proxy on port 443. A phone and a teammate reach it through Tailscale Funnel, a Stripe webhook through Cloudflare and the cloudflared tunnel; dcp routes both to the same app." src="https://dev-code-proxy.com/readme/flow-light.svg" width="100%">
</picture>

**Docs: [dev-code-proxy.com](https://dev-code-proxy.com)** · for coding agents:
[llms-full.txt](https://dev-code-proxy.com/llms-full.txt)

## Why dcp

- **No ports to remember.** Every dev server gets a name from its folder or its project config, with a certificate
  your OS trusts. Secure cookies, service workers, passkeys and OAuth behave like production.
- **One URL that doesn't change.** Register a webhook or a callback once. It works tomorrow, after a reboot, on another
  network.
- **Your choice of how it goes online.** Tailscale (public Funnel or tailnet-only Serve), Cloudflare under your own
  domain, both, or neither. Turn each on or off with one command.
- **It fixes itself.** The local HTTPS proxy runs from boot and keeps every link in place: it puts the Funnel entry
  back after a Tailscale restart, makes a deleted tunnel again, restarts the connector, and updates itself live.
- **Built for scripts and agents.** Every command has `--json`, exit codes that mean something (0 ok, 1 a problem,
  2 usage), and a problem always comes with the command or page that fixes it.
- **A menu-bar app** for when you'd rather click: every app with its links, CPU and memory, Copy, Stop and every
  setting.

## See it run

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://dev-code-proxy.com/readme/terminal-dark.svg">
  <img alt="A terminal: dcp status shows local HTTPS and Tailscale online and Cloudflare off. dcp cloudflare on --zone example.com --env-file .env checks the token, sets up the tunnel and DNS, and checks each link. dcp ls api lists the app's three links, and curl reaches it through Cloudflare." src="https://dev-code-proxy.com/readme/terminal-light.svg" width="100%">
</picture>

## Quick start

```bash
brew install meabed/tap/dcp        # macOS and Linux
npm i -g dev-code-proxy            # anywhere: the command is dcp

dcp service install                # once per machine: local HTTPS and sharing from boot (your password once)
npm run dev                        # start your app as usual, in its folder
dcp                                # = dcp status: what runs, every provider, what to fix
dcp ls                             # one line per app and link
```

macOS, Linux, Windows and WSL, on amd64 and arm64. Online links through Tailscale need Tailscale signed in on this
machine ([Install](https://dev-code-proxy.com/installation)).

Name a project in the file its stack already has (first found wins): `.dcp.json`, `"dcp"` in `package.json` or
`deno.json`, `[tool.dcp]` in `pyproject.toml`, `[package.metadata.dcp]` in `Cargo.toml`, `"extra": {"dcp"}` in
`composer.json`:

```json
{ "name": "api.acme" }
```

Or let dcp pick the port and run the command for you:

```bash
dcp run api -- 'uvicorn main:app --reload --port $PORT --host $HOST'
```

## Choose how it goes online

```mermaid
flowchart LR
    app(["your dev server<br/>found by its port"])
    app --> local["https://api.acme.localhost<br/>this machine only<br/><i>always on</i>"]
    app --> ts{"Tailscale<br/><i>on by default</i>"}
    app --> cf{"Cloudflare<br/><i>off until you set it up</i>"}
    ts -->|"dcp tailscale on --public"| funnel["Funnel: anyone with the link<br/>bigfoot.tail1234.ts.net/api/"]
    ts -->|"dcp tailscale on --tailnet"| serve["Serve: your tailnet only"]
    ts -->|"dcp tailscale off"| tsoff["no Tailscale link"]
    cf -->|"dcp cloudflare on --zone example.com"| tunnel["Tunnel: anyone with the link<br/>api-acme-bigfoot.example.com"]
    cf -->|"dcp cloudflare off [--purge]"| cfoff["no Cloudflare link"]
```

| | Tailscale Funnel | Tailscale Serve | Cloudflare Tunnel |
| --- | --- | --- | --- |
| Who can open it | anyone with the link | your tailnet | anyone with the link |
| Webhooks from Stripe, GitHub, Slack | yes | no | yes |
| Address | `https://<machine>.<tailnet>.ts.net/<project>/` | the same | `https://<app>-<machine>.<your domain>` |
| Path your app sees | the same as on localhost (the prefix is stripped) | the same | the same |
| Setup | Tailscale signed in, Funnel allowed | Tailscale signed in | a Cloudflare API token, once |

Tailscale and Cloudflare run side by side: an app can have both links at once. `dcp ls` shows each one, and
`dcp url <app> --tailscale` or `--cloudflare` prints just that URL for a script:

```bash
curl $(dcp url api --cloudflare)/health
```

### Cloudflare in one command

```bash
echo 'CLOUDFLARE_API_TOKEN=…' > .env
dcp cloudflare on --zone example.com --env-file .env
```

dcp checks the credentials and saves what works to `~/.dcp/secrets.json` (readable only by you). The local HTTPS proxy
then creates the tunnel `dcp-<machine>`, adds one DNS record per app, starts `cloudflared` (downloaded and
checksum-verified when it is missing), and `dcp` checks each link from the outside.

```mermaid
sequenceDiagram
    autonumber
    actor You
    participant D as dcp
    participant P as local HTTPS proxy
    participant CF as Cloudflare API
    participant C as cloudflared
    You->>D: dcp cloudflare on --zone example.com --env-file .env
    D->>CF: verify the token, find the zone
    D->>D: save ~/.dcp/secrets.json (0600) and config.json
    D->>P: settings changed
    P->>CF: tunnel dcp-bigfoot, one CNAME per app
    P->>C: start the connector with the tunnel's token
    C-->>P: heartbeat: ready, 4 connections
    D->>D: open each link from outside: DNS, certificate, HTTP status
    D-->>You: ✓ https://api-acme-bigfoot.example.com 200
```

Both kinds of Cloudflare credentials work, and dcp says which one it uses:

| Credentials | Env variables | Notes |
| --- | --- | --- |
| API token, account-owned (`cfat_…`) or user (`cfut_…`) | `CLOUDFLARE_API_TOKEN` | recommended. Needs Account › Cloudflare Tunnel › Edit and Zone › DNS › Edit ([create one](https://dash.cloudflare.com/profile/api-tokens)) |
| Global API Key (`cfk_…`) with your email | `CLOUDFLARE_API_KEY`, `CLOUDFLARE_EMAIL` | legacy, full access. Used when no token works |

Pass them with `--env-file <file>` or `--token-stdin`; variables in the environment override what is saved.
dcp keeps well inside Cloudflare's API limit (at most 300 of the 1,200 calls per 5 minutes, about two a sync when
nothing changes), and waits out a 429 for as long as Cloudflare asks. The tunnel's health comes from `cloudflared`'s own
heartbeat on this machine, not the API. [More on Cloudflare](https://dev-code-proxy.com/share#cloudflare).

## It keeps itself running

```mermaid
flowchart TD
    boot(["boot: the local HTTPS proxy starts"]) --> look
    look["find the dev servers (every 20 s)"] --> ts["Tailscale, every 5 s: is dcp's Funnel or Serve entry there?<br/>put it back if not"]
    ts --> net["new network or woke from sleep?<br/>shorten the connector's grace to 20 s"]
    net --> cf["Cloudflare: is the connector's heartbeat ready?<br/>restart it if it exited, or if it has had no connection past its grace"]
    cf --> sync{"apps changed,<br/>or 5 minutes passed?"}
    sync -->|yes| api["sync the tunnel and DNS<br/>(a deleted tunnel is made again)"]
    sync -->|no| state
    api --> state["write the state: online, or the problem, its fix and a docs link"]
    state --> show["dcp status · dcp ls · https://dcp.localhost · the menu-bar app"]
    state --> look
    state -.->|"a problem: try again in 30 s"| cf
```

Nothing to reload when the network changes. No DNS record or setting holds this machine's IP address, both
connections are dialled out (no port forwarding), Tailscale reconnects by itself, and a `cloudflared` that stays without
a connection is restarted: 20 seconds after a new Wi-Fi, a VPN or waking from sleep, else 90 seconds, backing off to
10 minutes while you are offline. [Every scenario](https://dev-code-proxy.com/share#when-the-network-changes-or-the-machine-sleeps).

The same proxy installs new dcp releases by itself: daily, checksum-verified, swapped in live once the new one
proves it serves, and rolled back if it fails. `dcp restart` and `dcp reload` do the same by hand, without sudo and
without dropping a request.

## Commands

| Command | What it does |
| --- | --- |
| `dcp` / `dcp status [--json] [--watch]` | Everything at a glance: local HTTPS, each provider, each app, what to fix |
| `dcp ls [pattern] [--json]` | One line per app and link: `NAME PORT PROVIDER STATE URL` |
| `dcp url <app> [--local\|--tailscale\|--cloudflare]` | Just the URL, for scripts; exit 1 when it is not online yet |
| `dcp open <app> [--local\|--tailscale\|--cloudflare]` | Open it in the browser |
| `dcp check [--json]` | Open every link from the outside: DNS via 1.1.1.1, the certificate, the HTTP status |
| `dcp tailscale [on --public\|--tailnet \| off]` | Tailscale in detail, or turn it on or off |
| `dcp cloudflare [on --zone … \| sync \| off [--purge] [--forget]]` | Cloudflare in detail: credentials, tunnel, heartbeat, DNS, API use; or change it. `on --zone <another>` moves every link to another domain and removes the old records |
| `dcp cloudflare clean [--zone …]` | Remove this machine's leftover records from a zone, found by their `dcp <machine>` comment |
| `dcp run [name] [-- command]` | Run an app at `https://<name>.localhost` with `PORT` and `HOST` set |
| `dcp stop <name\|port>` | Stop the app behind a name or a port (asks first; `--yes`, `--force`) |
| `dcp restart` / `dcp reload` | Restart the local HTTPS proxy live / read the settings and rescan now |
| `dcp service install\|status\|uninstall` | The local HTTPS proxy from boot, with its CA trusted |
| `dcp doctor` | Check everything; each ✗ comes with the command that fixes it |
| `dcp stats` / `dcp logs [-f]` | Requests, failures and p50/p95 per name / the proxy's events |
| `dcp configure [flags]` | Save defaults to `~/.dcp/config.json` |
| `dcp start [--bg]` | Without the boot service: share through Tailscale from this terminal |
| `dcp update` / `dcp uninstall` | Update now / remove everything dcp set up |

Every command: `dcp <command> --help`. [All commands and flags](https://dev-code-proxy.com/commands).

## Settings and files

Everything dcp keeps is in `~/.dcp`:

| File | What |
| --- | --- |
| `config.json` | Your machine's settings: `tailscale`, `private`, `httpsPort`, `cloudflare`, `cloudflareZone`, `cloudflareHost` (default `{app}-{machine}`), `ports`, `discover`, `autoUpdate` and more. `dcp configure` writes it; a change applies by itself |
| `secrets.json` | The Cloudflare credentials that worked, readable only by you |
| `cloudflare.json` | What dcp made in Cloudflare and how it last saw it: zone, tunnel, DNS records, last sync, last error |
| `online.json` | Each provider's links, or the problem and its fix: what `dcp status`, the dashboard and the app read |

`https://dcp.localhost` lists what runs with each link, requests and latency per name, and a Stop button per app
(JSON at `/api/status`). [Configuration](https://dev-code-proxy.com/configuration).

## With coding agents

Paste this into your repo's `AGENTS.md` so an agent uses names instead of ports and hands you links that work:

```markdown
## Local URLs (dev-code-proxy)

- Start apps as usual: dcp serves each dev server at https://<name>.localhost. Never hard-code ports.
- Running apps and every link: `dcp ls --json`; stop one: `dcp stop <name|port> --yes`.
- One URL for a webhook or callback: `dcp url <app> --tailscale` or `--cloudflare`.
- Sharing online: `dcp status --json` (each provider, or the problem and its fix); `dcp check` (each link from outside).
- Docs: https://dev-code-proxy.com/llms-full.txt
```

The full prompt and section: [Use with AI agents](https://dev-code-proxy.com/agents).

## Desktop app

A native menu-bar app (system tray on Windows and Linux) with the same features: a row per provider with its status
dot and fix, every app with Open, Copy and Process sections, Stop, Rescan Now, Restart Local Proxy, and every setting.
[Download for macOS, Windows or Linux](https://dev-code-proxy.com/desktop).

## Guides

| Guide | |
| --- | --- |
| [Install](https://dev-code-proxy.com/installation) | Local HTTPS once per machine, Tailscale for online links |
| [Local HTTPS names](https://dev-code-proxy.com/local-https) | Names, `dcp run`, certificates, the dashboard |
| [Share online](https://dev-code-proxy.com/share) | Tailscale and Cloudflare: turn on, check, fix |
| [Webhooks & OAuth callbacks](https://dev-code-proxy.com/webhooks) | Stripe, GitHub, Slack, sign-in redirects |
| [Use with AI agents](https://dev-code-proxy.com/agents) | A prompt and an AGENTS.md section |
| [How it works](https://dev-code-proxy.com/how-it-works) | Discovery, routing, the proxies, the tunnel |
| [Troubleshooting](https://dev-code-proxy.com/troubleshooting) | Symptoms and the fix for each |

## Develop

Go, standard library only: `go test -race ./...`, `go vet ./...`. The site is `website/` (`bun run build`); the
animated pictures above come from `bun run art`. [AGENT.md](AGENT.md) has the rules and repo map,
[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) how it works inside, [docs/TESTING.md](docs/TESTING.md) and
[docs/RELEASING.md](docs/RELEASING.md) the rest.

## License

MIT
