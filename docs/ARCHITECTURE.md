# Architecture

How tsp works inside, for contributors. What it does and how to use it is on the site,
https://tailscaleproxy.vercel.app (its pages are `website/content/*.mdx`); rules and code style are in
[AGENT.md](../AGENT.md).

tsp is two independent proxies that end at the same dev servers:

| | Online: Tailscale (on by default) | Online: Cloudflare (off by default) | Local HTTPS names (`tsp run`, found) |
| --- | --- | --- | --- |
| Address | `https://<node>.<tailnet>.ts.net/<project>/…` | `https://<app>-<machine>.<zone>/…` | `https://<name>.localhost/…` |
| Who reaches it | anyone (Funnel) or the tailnet (Serve) | anyone | this machine |
| TLS ends at | Tailscale | Cloudflare's edge | tsp, with its own CA |
| Routes by | first path segment = the project folder of a dev server found by port | Host = the app's hostname under the zone | Host = a name found or registered by `tsp run` |
| Runs | from boot, in the local HTTPS proxy (`share.go`); a terminal `tsp start` without it | from boot, in the local HTTPS proxy only (`cloudflare.go`) | from boot, as a service |

Everything tsp keeps for a user is in `~/.tsp` (`statedir.go`).

```
~/.tsp/
  config.json        defaults for every command (configure, tsp share)
  secrets.json       Cloudflare credentials that work: cloudflareToken, or cloudflareKey + cloudflareEmail (0600)
  tools/             cloudflared, when it is not on PATH (downloaded, SHA-256 checked)
  ca/                the local CA: ca.pem, ca-key.pem (0600)
  routes/            one <name>.json per running tsp run, plus its <name>.lock
  bin/               the proxy's own copies of tsp: tsp-<release>, state.json
  proxy.json         which proxy serves now (written by the supervisor)
  update.json        the daily release check
  logs/              proxy.jsonl (events), stats.jsonl (per-minute requests), cloudflared.log
  run/<pid>.sock     each running proxy's admin socket (tsp stats)
  online.json        what is shared online now per provider, or why not (the proxy, a terminal tsp start, the desktop app)
```

## Online links

The local HTTPS proxy shares every dev server it finds through each provider the config turns on (`share.go`, the
`sharer` loop, every 5 seconds): Tailscale (`tailscale`, on by default) and Cloudflare (`cloudflare`, off). `tsp share`
(`share_cmd.go`) saves a change to `config.json`, waits until `online.json` shows the proxy applied it, and prints the
result. Every surface (`tsp share`, `tsp doctor`, `tsp ls`, the dashboard, the desktop app) reads one view of it,
`readShareStatus` (`share_status.go`): per provider on, online, base, and otherwise the problem, its fix (a command or
a page) and a docs anchor (`/share#tailscale`, `#cloudflare`, `#the-cloudflare-token`, `#when-a-link-does-not-open`,
`/installation#3-tailscale-for-online-links`).

**Tailscale.** `tailscale funnel|serve --bg <port>` sends plain HTTP to tsp's routing proxy on `127.0.0.1:18443`. One
process holds the port (never `SO_REUSEPORT`, which would let another program listen beside it; a new worker retries
every 300ms until the one it replaces lets go). Each look reads `tailscale serve status --json` and puts tsp's entry
back if it is missing or in the other mode (a reboot, a Tailscale restart, `private` changed). It replaces only an
entry that points at tsp; a worker's exit leaves the entry for the next one, and `tsp share tailscale off` removes it.
Each failure becomes a problem with its one fix (signed out → `tailscale up`; Funnel off in the tailnet → the admin
page Tailscale names; no operator → `sudo tailscale set --operator=$USER`; another Serve entry on the port). A terminal
`tsp start` (no boot service) and the desktop app (`controller.go`, no proxy on the machine) run the same pieces in
their own process.

**Cloudflare** (`cloudflare.go`, the proxy only). `tsp share cloudflare on --zone <zone>` checks the credentials
(API token first, then Global API Key + email) against the zone, its tunnels and DNS, saves what works to
`secrets.json` (0600; `CLOUDFLARE_API_TOKEN`, or `CLOUDFLARE_API_KEY` + `CLOUDFLARE_EMAIL`, in the environment
overrides it) and the settings to `config.json`, waits for the proxy, then checks each link (`share_check.go`: DNS via
1.1.1.1, the certificate, the answer). The proxy then keeps in place:

- the tunnel `tsp-<machine>` (`machineLabel`: the first label of the Tailscale name, else the host name), remotely
  managed; its single ingress rule sends everything to the host router on `127.0.0.1:<port+1>` (18444 by default),
  which picks the app by hostname and presents the request as a local one, like the Tailscale path router;
- one proxied CNAME per app, `cloudflareHost` (default `{app}-{machine}`, `{app}` the local name with dots as dashes)
  under the zone → `<tunnel-id>.cfargotunnel.com`, comment `tsp <machine>`. It deletes only records pointing at its own
  tunnel, and refuses a hostname that already has a record it did not make (a problem naming them). Projects with
  `"share": "private"` or `false` get none;
- the `cloudflared` connector (on `PATH`, else downloaded checksum-verified into `tools/`), run with the tunnel token
  in its environment, restarted when it exits, its output in `logs/cloudflared.log`.

The tunnel, ingress and DNS are synced every 5 minutes and whenever the set of hostnames or the settings change; the
tunnel's health is read every 30 seconds. Steps go to `tsp logs` (`cloudflare: tunnel created`, `DNS record added`,
`cloudflared installed`, `connector started`, `tunnel healthy`). Off stops the connector and the router and keeps the
tunnel and DNS; `tsp share cloudflare off --purge` deletes them (`purgeCloudflare`).

**`online.json`** (`online.go`) is written by whatever shares after each look, and ignored once its process is gone:

```json
{
  "pid": 5120,
  "tailscale": { "mode": "funnel", "base": "https://bigfoot.tail1234.ts.net", "apps": [{ "slug": "web", "name": "web", "port": 5173, "url": "https://bigfoot.tail1234.ts.net/web/", "public": true }] },
  "cloudflare": { "base": "https://*-bigfoot.example.com", "detail": "tunnel tsp-bigfoot: healthy, 4 connections", "apps": [{ "slug": "web-bigfoot", "name": "web", "port": 5173, "url": "https://web-bigfoot.example.com", "public": true }] }
}
```

A provider that is not online has `problem`, `fix` and `docs` instead of apps. `appLinks` turns it into each app's
links by port and provider (`{url, public, shared}`: `shared` false for the link it gets once its provider is online),
for `tsp ls`, `/api/status` (`proxy.sharing`, per app `links`) and the desktop app.

The Tailscale path, step by step:

1. **Discovery** (`discover*.go`, every `--interval`): listening sockets in the port range with their pid
   (`lsof`/`ps` on macOS and Linux, cached per pid; `netstat`/`tasklist` on Windows); the runtime from the
   executable name; the slug from the nearest project-root folder (`package.json`, `.git`, `go.mod`, …). Within one
   project folder the lowest port gets the clean slug and the others `-<port>`.
2. **Route store** (`store.go`): the slug → service map; a service that disappears stays for `deregisterCycles`
   scans, so a restart does not flap its link.
3. **Routing** (`proxy.go`): the first segment picks the service and is stripped; `Host` becomes
   `localhost:<port>`; `X-Forwarded-*` describe a local request unless `--forward-host`. A `tsp_route` cookie sends a
   page's prefix-less asset and HMR requests to the project the browser last opened. `-` and `_` match alike unless
   `--match-separators=false`. SSE flushes immediately; WebSocket upgrades are relayed.
4. **Exit**: a terminal `tsp start` drains its server, then resets the Funnel/Serve entry synchronously. The
   proxy's share keeps its entry (the next worker carries on).

## Local HTTPS names

- **Routes** (`local_routes.go`): `tsp run` claims `routes/<name>.lock` (a flock held while it runs) and writes
  `<name>.json` atomically. A route whose lock is free is dead: ignored and deleted. The proxy re-reads the folder
  only when it changes.
- **Certificates** (`local_ca.go`): an ECDSA P-256 CA name-constrained to `localhost`; one leaf per exact name on
  first use, cached and renewed in memory. Names outside `.localhost` get no certificate.
- **Trust** (`local_trust.go`): the login keychain on macOS, the system bundle on Debian/Fedora, the user's Root
  store on Windows.

### The boot service and live updates

`tsp service install` (`local_service.go`) installs a launchd daemon or systemd unit (label/unit keep the project's
name, `com.meabed.tailscale-proxy` / `tailscale-proxy.service`) that runs a root-owned copy of tsp, the launcher:

```
launchd/systemd ── tsp proxy --uid --gid --home  (root)
                     │ bind 127.0.0.1:443 and [::1]:443, and :80 when free (http → https)
                     │ drop to the user for good (setgroups, setgid, setuid)
                     ▼
                   supervisor (the user)            holds the sockets, proxy.lock, proxy.json
                     ├─ worker: ~/.tsp/bin/tsp-1.14.0 proxy   inherits the sockets (TSP_LISTEN_FDS, TSP_HTTP_FDS)
                     └─ worker: ~/.tsp/bin/tsp-1.15.0 proxy   during a swap, both accept
```

Root never runs a file the user can write: everything after the bind runs as the user. `launcherRevision` (in the
unit's environment) changes only when the launcher must change; that reinstall is the only update that asks for
sudo.

`supervisor_unix.go`:

- **Workers** get the listening sockets, a ready pipe and a parent pipe as inherited files. A worker proves itself
  before it takes traffic (`selfCheck`: a real HTTPS request to `tsp-health.localhost` through a private listener,
  verified against the CA), writes `ready`, then serves. It stops on SIGTERM or when the parent pipe reaches EOF
  (the supervisor died; Linux also sets `Pdeathsig`).
- **A new release** lands in `bin/` (`proxy_bin.go`: any newer CLI copies itself in, `autoupdate.go` downloads one
  daily and verifies it against the release's `checksums.txt`; `bin/state.json` names the current and previous
  copies and the bad ones). The supervisor polls `bin/state.json`, starts the new worker beside the serving one, and
  only once it is ready tells the old one to drain.
- **Draining** (`localServer.shutdown`): close the listeners but keep serving, wait until no connection is new or
  mid-request, then `http.Server.Shutdown` closes the idle keep-alives. (Calling `Shutdown` first would drop a
  connection accepted a moment before: a shutting-down server closes one whose first request arrives after.)
- **Rollback**: a release that fails readiness or exits within `probation` (60 s) of taking over is marked bad
  (never tried again, `syncProxyBin` and the auto-update skip it) and the previous copy becomes current.
- **Crashes** restart the worker with backoff (1 s doubling to 30 s); three in five minutes set the release aside.
  While no worker serves, the supervisor serves the names itself (`serveBuiltin`), so `*.localhost` never goes dark.
  A copy older than the launcher is never run: the launcher serves instead.
- **Liveness**: the supervisor asks the worker's admin socket `/health` every 30 s; three misses kill it (then the
  crash path).

## Logs and metrics

- **Events** (`applog.go`): `log/slog` JSON lines in `logs/proxy.jsonl`, tagged with role (`supervisor`, `worker`,
  `proxy`), pid and release; 5 MB × 3 files, rotated under `logs/rotate.lock`, each writer reopening the file when
  another rotated it. Requests are logged per `localRequestLog`: failed upstreams, 5xx and slow (> 2 s to first byte)
  by default. `tsp logs` reads them.
- **Metrics** (`metrics.go`): per name, atomic counters (status classes, upstream failures, bytes) and a fixed-bucket
  histogram of time to first byte; open and busy connections from `ConnState`; certificates issued. No lock on the
  request path beyond a `sync.Map` read. Each proxy answers `/stats` and `/health` on `run/<pid>.sock`, and appends a
  per-minute delta to `logs/stats.jsonl` (2 MB × 3; a quiet proxy writes a heartbeat every 10 minutes). The online
  proxy writes the same lines with `"proxy":"start"`. `tsp stats` (`stats_cmd.go`) adds them up over a window.

### What the proxy answers itself

`local_options.go`: what the proxy answers besides the names it serves, re-read from config.json within a second:
`localDashboard` (default on) and `localCatchAll` (default off). With the catch-all off, a name nothing serves gets no
certificate (the TLS handshake fails, as if nothing listened) after one rescan, and port 80 closes the connection.

`local_pages.go`: `tsp.localhost` (reserved) is the dashboard and `/api/status`, plus `GET /api/apps/{name}` (what a
stop would end) and `POST /api/apps/{name}/stop`, behind `http.CrossOriginProtection`, a JSON body and (unix) `requestFromOwner`: lsof must show the
client's end of this exact connection (client->proxy) as a process of this uid; Windows refuses, and the page shows
the commands instead; with the catch-all on, an unknown name gets a 404
with the running names and a way to run an app there per stack; a registered name whose app does not answer gets a
502 with its port, pid and folder. Browsers (`Accept: text/html`) get HTML via `html/template`, other clients plain
text. Port 80 answers every `http://*.localhost` (reserved names too) with a 308 to the same URL over https, the bare
localhost and loopback addresses with the dashboard, any other host with a bare 404 (nothing listed: DNS rebinding). `stop.go` is `tsp
stop` and the dashboard's Stop: it re-checks the pid against the registry or `lsof` before it signals, never touches
tsp's own processes or Docker's forwarder, sends SIGTERM (`taskkill /T`) and waits 5s for the process and its descendants, and SIGKILLs the whole tree
and the port's listeners with `--force`. `proc_stats.go` reads one `ps -A` per dashboard refresh: CPU (CPU-time
delta between looks) and memory of each app's process tree, and the tree a forced stop ends; Windows shows none. `tsp run <name> -- '<one
command>'` runs it with `/bin/sh -c` (`exec` for a simple command, so signals and exit codes pass straight through).

### Finding dev servers for local names

`local_watch.go`: the worker runs the same discovery as `tsp start` (`discover.go`, per-PID cache, ports from the
config plus 4000-4999) into a `routeStore` keyed by local name, every 10s while names get requests and every 60s
when idle, and once (at most once a second, shared by every waiting request) when a request asks for a name it does
not know. Ports held by `tsp run` apps are left out; a `tsp run` route wins on a name clash. `project_config.go`
resolves each project root's config (first of `.tsp.json`, package.json `tsp`, deno.json(c) `tsp`, pyproject.toml
`[tool.tsp]`, Cargo.toml `[package.metadata.tsp]`, composer.json `extra.tsp`), cached by path, mtime and size:
`name`, `path` (Tailscale slug), `port` (the main listener), `share` (`false` leaves `tsp start` out; `"private"`
refuses requests Tailscale marks `Tailscale-Funnel-Request`), `enabled`, `script` (`tsp run`). The CLI reads found
names from the worker's admin socket (`/routes`).
