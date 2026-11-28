package core

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

func printHelp() {
	fmt.Print(`dev-code-proxy (dcp): real HTTPS addresses for local dev servers
  https://<name>.localhost                 on this machine: every dev server it finds, or dcp run
  https://<machine>.<tailnet>.ts.net/<app>/   online through Tailscale (on by default)
  https://<app>-<machine>.<your domain>       online through a Cloudflare Tunnel (dcp cloudflare on)

Usage:
  dcp                      # = dcp status
  dcp <command> [flags]    # every command: --json for scripts and agents, exit 0 ok, 1 a problem, 2 usage

At a glance:
  status     Everything: local HTTPS, Tailscale, Cloudflare, apps, what to fix (--json, --watch)
  ls         One line per app and link: local, tailscale, cloudflare (dcp ls web, --json)
  url        Just one URL: dcp url api --cloudflare (or --tailscale, --local)
  open       Open it in the browser
  check      Open every link from the outside: DNS, certificate, answer
  stop       Stop the app behind a name or a port (asks first; --force, --yes)

Sharing online (on by default: the local HTTPS proxy keeps it up, after reboots too):
  tailscale  Tailscale in detail; on [--tailnet|--public] | off
  cloudflare Cloudflare in detail: credentials, tunnel, connector heartbeat, DNS, API use;
             on --zone example.com --env-file .env (another zone: moves) | sync | clean | off [--purge] [--forget]
  start      Without the boot service: share through Tailscale from this terminal

Local HTTPS names (https://<name>.localhost):
             Start a dev server as usual: the local proxy finds it and serves it, named after its
             folder or by the project's config (.dcp.json, or "dcp" in package.json, deno.json,
             pyproject.toml [tool.dcp], Cargo.toml, composer.json). https://dcp.localhost lists them.
  run        Run an app at https://<name>.localhost with PORT and HOST set for it
  restart    Restart the local HTTPS proxy: a fresh copy takes over live (no sudo, no dropped requests)
  reload     Read config.json again and look for dev servers now (settings also apply by themselves)
  service    install | uninstall | status: the local HTTPS proxy from boot (install once
             per machine: it then updates itself live, no sudo)
  trust      Add the local CA to the OS trust store (browsers, curl)
  proxy      Run the local HTTPS proxy in the foreground (what the service runs)

Both:
  doctor     Check everything; each ✗ comes with the command that fixes it
  stats      Health and requests per name (--since 1h, --json)
  logs       The proxy's events: sharing steps, updates, failed or slow requests (-f)
  configure  Save defaults to ~/.dcp/config.json
  update     Update dcp now (runs brew or npm when that installed it)
  uninstall  Remove everything dcp set up (asks first)

Examples:
  dcp service install        # once per machine: https://*.localhost and sharing, then it updates itself
  echo '{"name":"api.acme"}' > .dcp.json   # name this project https://api.acme.localhost
  dcp ls                     # every app with every link
  dcp url api --tailscale    # one link, for scripts: curl $(dcp url api --tailscale)
  dcp cloudflare on --zone example.com --env-file .env   # links on your own domain too
  dcp check          # open every link from the outside: DNS, certificate, answer
  dcp stop 3000              # stop what listens on port 3000 (or a name: dcp stop api)
  dcp logs -f                # follow what the proxy does

Finding dev servers is on by default (dcp configure --discover=false: dcp run apps only).
Everything dcp keeps is in ~/.dcp. The local HTTPS proxy installs new releases itself
(daily, checksum-verified, swapped in live and rolled back if it fails); off with
dcp configure --auto-update=false or DCP_NO_UPDATE=1.

Run "dcp <command> --help" for a command's flags. Global: -h/--help, -v/--version
Docs: https://dev-code-proxy.com (for agents: /llms-full.txt)
`)
}

func startUsage() {
	fmt.Print(`dcp start — discover services, run the proxy, and expose it

Usage:
  dcp start [flags]     (also the default: plain "dcp" runs this)

Flags (defaults come from ~/.dcp/config.json if present):
  --ports <lo-hi|port>   Port range or single port to scan   (default 3000-6000)
  --all                  Include all listeners, not just web runtimes
  --runtimes <list>      Comma-separated runtimes to keep (default: all known)
  --private              Expose privately via Tailscale Serve (default: Funnel)
  --bind <addr>          Proxy listen address (default 127.0.0.1; use 0.0.0.0 to
                         reach the proxy from containers / the LAN — no MagicDNS)
  --port <n>             Local proxy HTTP port                (default 18443)
  --interval <sec>       Re-scan period in seconds            (default 20)
  --https-port <n>       Public/tailnet HTTPS port            (default 443)
  --deregister-cycles <n> Missing scans before a gone service is removed (default 5)
  --bg                   Run dcp detached in the background (logs → ./dcp.log)
  --proxy-only           Run the proxy only; print the tailscale command
  --forward-host         Forward the public host to apps (X-Forwarded-Host/Proto);
                         default presents a local request (apps behave like localhost)
  --match-separators     Treat '-' and '_' as interchangeable in the path slug, so
                         /module-api/ and /module_api/ both route (default on;
                         pass --match-separators=false for exact-dash routing)
  --accept-dns <bool>    Optionally set Tailscale MagicDNS (true|false) on start;
                         default unset = leave it alone. accept-dns=false lets a
                         tailnet host resolve the public funnel name (persists)
  --log-requests         Log each proxied request             (default on)
  --quiet                Disable per-request logging
  --docker               Also query Docker API for containers (default off)
  -h, --help             Show this help

Press Ctrl-C to stop — the Serve/Funnel entry is reset automatically on exit.
`)
}

type startOpts struct {
	portsRaw         string
	all              bool
	runtimesRaw      string
	private          bool
	bind             string
	port             int
	interval         int
	httpsPort        int
	deregisterCycles int
	bg               bool
	proxyOnly        bool
	logRequests      bool
	forwardHost      bool
	matchSeparators  bool
	quiet            bool
	acceptDNS        string
	docker           bool
}

// modeOf returns the exposure mode for the private flag.
func modeOf(private bool) Mode {
	if private {
		return ModeServe
	}
	return ModeFunnel
}

func cmdStart(argv []string) int {
	cfg, cfgPath, existed, cfgErr := LoadConfig()
	if cfgErr != nil {
		fmt.Fprintf(os.Stderr, "warning: reading %s: %v (using defaults)\n", cfgPath, cfgErr)
	}

	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.Usage = startUsage
	var o startOpts
	fs.StringVar(&o.portsRaw, "ports", cfg.Ports, "port range or single port to scan")
	fs.BoolVar(&o.all, "all", cfg.All, "include all listeners")
	fs.StringVar(&o.runtimesRaw, "runtimes", cfg.Runtimes, "comma-separated runtimes")
	fs.BoolVar(&o.private, "private", cfg.Private, "expose via Tailscale Serve (private)")
	fs.StringVar(&o.bind, "bind", cfg.Bind, "proxy listen address (0.0.0.0 to reach it from containers/LAN)")
	fs.IntVar(&o.port, "port", cfg.Port, "local proxy HTTP port")
	fs.IntVar(&o.interval, "interval", cfg.Interval, "re-scan period (seconds)")
	fs.IntVar(&o.httpsPort, "https-port", cfg.HTTPSPort, "public/tailnet HTTPS port")
	fs.IntVar(&o.deregisterCycles, "deregister-cycles", cfg.DeregisterCycles, "missing scans before removal")
	fs.BoolVar(&o.logRequests, "log-requests", cfg.LogRequests, "log each proxied request")
	fs.BoolVar(&o.forwardHost, "forward-host", cfg.ForwardHost, "forward the public host to apps (X-Forwarded-Host/Proto); default presents a local request")
	fs.BoolVar(&o.matchSeparators, "match-separators", cfg.MatchSeparators, "match slugs with '-' and '_' interchangeably (default on); use --match-separators=false for exact-dash routing")
	fs.StringVar(&o.acceptDNS, "accept-dns", cfg.AcceptDNS, "optionally set Tailscale MagicDNS (true|false) on start; default unset = leave it alone")
	fs.BoolVar(&o.quiet, "quiet", false, "disable per-request logging")
	fs.BoolVar(&o.docker, "docker", cfg.Docker, "also query Docker API for containers (default off)")
	fs.BoolVar(&o.bg, "bg", false, "run detached in background")
	fs.BoolVar(&o.proxyOnly, "proxy-only", false, "proxy only; print tailscale command")
	if err := fs.Parse(argv); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	mode := modeOf(o.private)
	if mode == ModeFunnel && o.httpsPort != 443 && o.httpsPort != 8443 && o.httpsPort != 10000 {
		fmt.Fprintf(os.Stderr, "invalid --https-port %d: Funnel allows only 443, 8443, or 10000\n", o.httpsPort)
		return 2
	}
	if o.port == o.httpsPort {
		fmt.Fprintf(os.Stderr, "--port %d is also the public --https-port: Tailscale's Serve listens there, pick another local port (default %d)\n", o.port, defaultLocalPort)
		return 2
	}
	rng, err := parsePortRange(o.portsRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 2
	}
	if o.quiet {
		o.logRequests = false
	}
	if o.bind == "" {
		o.bind = "127.0.0.1"
	}
	if !validAcceptDNS(o.acceptDNS) {
		fmt.Fprintf(os.Stderr, "invalid --accept-dns %q: use true or false\n", o.acceptDNS)
		return 2
	}

	if o.bg {
		pid, err := spawnDetached("dcp.log")
		if err != nil {
			fmt.Fprintf(os.Stderr, "failed to detach: %v\n", err)
			return 1
		}
		fmt.Printf("dev-code-proxy running in background (pid %d), logs → dcp.log\n", pid)
		return 0
	}

	if dir, err := stateDir(); err == nil && !o.proxyOnly {
		if _, ok := proxyShare(dir, 6*time.Second); ok { // sharing is on by default: the local HTTPS proxy runs it
			return cmdStatus(nil)
		}
	}

	printStartHeader(o, mode, rng, cfgPath, existed)

	runner := execRunner{}

	// Opt-in: set MagicDNS (accept-dns) before exposing. Off by default — this is a
	// global, persistent Tailscale setting, so dcp only touches it when asked, and
	// does not revert it on exit (the user chose it deliberately).
	if o.acceptDNS != "" {
		if err := setAcceptDNS(runner, o.acceptDNS); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			return 1
		}
		revert := "true"
		if o.acceptDNS == "true" {
			revert = "false"
		}
		fmt.Printf("set tailscale accept-dns=%s (persists after exit; revert with: tailscale set --accept-dns=%s)\n", o.acceptDNS, revert)
	}

	dcfg := discoverConfig{rng: rng, all: o.all, runtimes: parseRuntimes(o.runtimesRaw), docker: o.docker}
	disc := newDiscoverer(runner)

	if !printChecks(runDoctor(runner, disc, dcfg, mode)) && !o.proxyOnly {
		fmt.Fprintln(os.Stderr, "\npreflight failed — fix the items above, or use --proxy-only to run the proxy alone")
		return 1
	}

	// One discoverer + one store, refreshed on a ticker. The store debounces
	// de-registration so brief restarts don't flap routes.
	store := newRouteStore(func() ([]Service, []duplicate, error) { return disc.discover(dcfg) }, o.deregisterCycles, o.matchSeparators)
	if _, _, _, err := store.refresh(); err != nil {
		log.Printf("warn: initial discovery failed: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Resolve the public base once so discovery logs can show each service URL.
	node, _ := nodeDNSName(runner)
	base := ""
	if node != "" {
		base = publicBase(node, o.httpsPort)
	}
	var exposed atomic.Bool // online.json names the apps once they are online
	publish := func() {
		if exposed.Load() {
			publishOnline(mode, base, store.snapshot())
		}
	}
	go poll(ctx, store, time.Duration(o.interval)*time.Second, base, publish)

	if o.bind != "127.0.0.1" && o.bind != "localhost" {
		fmt.Printf("⚠ proxy bound to %s:%d — reachable beyond this host (containers/LAN). Anyone who can reach it can hit your dev servers.\n", o.bind, o.port)
	}
	metrics := newProxyMetrics()
	srv := newServer(fmt.Sprintf("%s:%d", o.bind, o.port), newHandler(store, o.logRequests, o.forwardHost, metrics))
	srv.ConnState = metrics.connState
	if dir, err := stateDir(); err == nil {
		go historyLoop(ctx, dir, "start", metrics) // per-minute request summaries for dcp stats
	}
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot listen on %s: %v\n", srv.Addr, err)
		return 1
	}
	log.Printf("listening on http://%s", srv.Addr)
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	if o.proxyOnly {
		fmt.Printf("proxy only — run this to expose it:\n  tailscale %s\n",
			strings.Join(exposeArgs(mode, o.port, o.httpsPort), " "))
	} else {
		if err := exposeStart(runner, mode, o.port, o.httpsPort); err != nil {
			fmt.Fprintf(os.Stderr, "%v\n", err)
			_ = srv.Close()
			return 1
		}
		fmt.Printf("%s → 127.0.0.1:%d (port %d)\n", mode.label(), o.port, o.httpsPort)
		exposed.Store(true)
		publish()
		defer unpublishOnline()
	}

	if node != "" {
		fmt.Println("\nServices:")
		printServiceURLs(store.snapshot(), node, o.httpsPort)
		printDuplicateNotes(store.dupes())
		fmt.Println()
	}

	select {
	case err := <-serveErr:
		if err != nil && err != http.ErrServerClosed {
			fmt.Fprintf(os.Stderr, "server error: %v\n", err)
			if !o.proxyOnly {
				_ = exposeReset(runner, mode)
			}
			return 1
		}
	case <-ctx.Done():
		fmt.Println("\nshutting down…")
	}

	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutCtx)
	if !o.proxyOnly {
		if err := exposeReset(runner, mode); err != nil {
			log.Printf("warn: %v", err)
		} else {
			fmt.Printf("%s reset.\n", mode.label())
		}
	}
	return 0
}
