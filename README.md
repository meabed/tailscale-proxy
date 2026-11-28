# dev-code-proxy (`dcp`)

[![ci](https://github.com/meabed/dev-code-proxy/actions/workflows/ci.yml/badge.svg)](https://github.com/meabed/dev-code-proxy/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/dev-code-proxy)](https://www.npmjs.com/package/dev-code-proxy)
[![docs](https://img.shields.io/badge/docs-dev-code-proxy.vercel.app-blue)](https://dev-code-proxy.vercel.app)

Real HTTPS addresses for your local dev servers. On your machine, each app gets a trusted
`https://<name>.localhost`; online, each dev server gets a link through Tailscale, and through Cloudflare under
your own domain, that stays the same, for webhooks, OAuth callbacks, your phone and your teammates.

```
https://api.acme.localhost                           → your app, only from this machine   (found by itself)
https://bigfoot.tail1234.ts.net/api/webhooks/stripe  → the same app, from anywhere        (Tailscale, on by default)
https://api-acme-bigfoot.example.com/webhooks/stripe → the same app, from anywhere        (Cloudflare: dcp share)
```

**Docs: https://dev-code-proxy.vercel.app** · for coding agents: [llms-full.txt](https://dev-code-proxy.vercel.app/llms-full.txt)

## Install

```bash
brew install meabed/tap/dcp        # macOS and Linux
npm i -g dev-code-proxy           # anywhere (the command is dcp)
```

macOS, Linux, Windows and WSL, on amd64 and arm64. There is also a
[desktop app](https://dev-code-proxy.vercel.app/desktop) for the menu bar.

## Use it

```bash
dcp service install     # once per machine: https://*.localhost from boot (your password once)
dcp run                 # in an app folder: serves it at https://<name>.localhost
dcp ls                  # every app with each link: local, tailscale, cloudflare (grep-friendly, --json)
dcp url api --tailscale # just one URL: curl $(dcp url api --cloudflare)
dcp share               # each provider online, or the problem and its fix (Tailscale is on by default)
dcp share cloudflare on --zone example.com --env-file .env   # links under your own domain
dcp share --check       # open every link from the outside: DNS, certificate, status
dcp doctor              # check everything; each ✗ comes with the command that fixes it
dcp stats               # how the proxies run: health, requests per name, p50/p95
dcp uninstall           # remove everything dcp set up
```

Start your dev servers the way you always do: the local proxy finds each one and serves it at
`https://<folder>.localhost`, with no script changes and nothing for teammates to install. Name a project in
the file its stack already has (first found wins): `.dcp.json`, `"dcp"` in `package.json` / `deno.json`,
`[tool.dcp]` in `pyproject.toml`, `[package.metadata.dcp]` in `Cargo.toml`, `"extra": {"dcp"}` in `composer.json`:

```json
{ "name": "api.acme" }
```

`dcp run` is the other way, for an app that should get its port from dcp. It reads the name and dev script from
the same config, or takes any command:

```jsonc
"scripts": { "dev": "dcp run", "dev:app": "vite --port $PORT --host $HOST" },
"dcp": { "name": "web.acme", "script": "dev:app" }
```

```bash
dcp run api -- 'uvicorn main:app --reload --port $PORT --host $HOST'   # one quoted command: the shell expands $PORT
dcp run api -- node server.js                                          # an app that reads PORT itself
```

`https://dcp.localhost` lists what runs, with requests and latency per name (`/api/status` as JSON) and a Stop
button per app; `dcp stop <name|port>` does the same from a terminal. `http://*.localhost` opens the same pages over
https.

The local HTTPS proxy updates itself: a newer dcp (from brew, npm or its own daily, checksum-verified check)
takes over live once it proves it serves, and one that fails is set aside while the previous one keeps serving.
Everything dcp keeps is in `~/.dcp`.

| Guide | |
| --- | --- |
| [Install](https://dev-code-proxy.vercel.app/installation) | Set up local HTTPS and Tailscale |
| [Local HTTPS names](https://dev-code-proxy.vercel.app/local-https) | `dcp run`, certificates, the boot service |
| [Share online](https://dev-code-proxy.vercel.app/share) | Tailscale (Funnel or Serve) and Cloudflare, what gets found, what your app sees |
| [Webhooks & OAuth callbacks](https://dev-code-proxy.vercel.app/webhooks) | Stripe, GitHub, Slack, sign-in redirects |
| [Use with AI agents](https://dev-code-proxy.vercel.app/agents) | A prompt and an AGENTS.md section |
| [Commands](https://dev-code-proxy.vercel.app/commands) | Every command and flag |
| [Troubleshooting](https://dev-code-proxy.vercel.app/troubleshooting) | Symptoms and the fix for each |

## Develop

Go, standard library only. `go test -race ./...`, `go vet ./...`; the site is `website/` (`bun run build`).
[AGENT.md](AGENT.md) has the rules and repo map, [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) how it works
inside, [docs/TESTING.md](docs/TESTING.md) and [docs/RELEASING.md](docs/RELEASING.md) the rest.

## License

MIT
