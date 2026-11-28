package core

// Sharing online is on by default (config "share"). The local HTTPS proxy runs
// what `tsp start` runs: the routing proxy on 127.0.0.1:<port> (the first path
// segment picks the dev server) and the Funnel entry (Serve with "private")
// that points at it. It looks every few seconds and keeps the entry in place: a
// reboot, a Tailscale restart or a changed setting is mended on the next look.
// Its own shutdown leaves the entry (the next worker carries on); turning
// sharing off removes tsp's entry, and so does `tsp uninstall`. What it shares,
// or why it cannot, is in ~/.tsp/online.json for the dashboard, tsp routes,
// tsp doctor and the desktop app.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	shareRunner  Runner = execRunner{} // runs tailscale for the share (a test seam)
	shareEvery          = 5 * time.Second
	startSharing        = true // tests turn it off: no test may bind the real port or touch Tailscale
)

// sharer is the share inside one local proxy process.
type sharer struct {
	disc    *discoverer
	metrics *proxyMetrics

	mu       sync.Mutex
	store    *routeStore
	storeKey string
	srv      *http.Server
	addr     string
	scanned  time.Time
	blocked  time.Time // since when the port is taken (during a swap: the worker before this one)
	exposed  bool      // this process put (or found) tsp's entry in place
	dnsSet   bool      // accept-dns was set as configured
}

func newSharer(r Runner) *sharer { return &sharer{disc: newDiscoverer(r), metrics: newProxyMetrics()} }

// loop looks now and every shareEvery until ctx ends, then stops serving (the
// Tailscale entry stays for the next worker).
func (s *sharer) loop(ctx context.Context) {
	if dir, err := stateDir(); err == nil {
		go historyLoop(ctx, dir, "start", s.metrics) // per-project requests for tsp stats
	}
	for {
		wait := s.look()
		select {
		case <-ctx.Done():
			s.mu.Lock()
			if s.srv != nil {
				shutCtx, cancel := context.WithTimeout(context.Background(), drainTimeout)
				_ = s.srv.Shutdown(shutCtx)
				cancel()
			}
			s.mu.Unlock()
			return
		case <-time.After(wait):
		}
	}
}

// look brings the share in line with the config: routes, listener, Tailscale,
// and says when to look next.
func (s *sharer) look() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _, _, _ := LoadConfig()
	if !cfg.Share {
		s.stopServing()
		if s.exposed {
			if err := removeTspEntry(shareRunner, cfg.Port); err != nil {
				appLog().Warn("sharing off: the Tailscale entry stays", "err", err)
			} else {
				appLog().Info("sharing off: tsp's Tailscale entry removed")
			}
			s.exposed = false
		}
		unpublishOnline()
		return shareEvery
	}
	mode := modeOf(cfg.Private)

	// The routes: a scan every interval (the store keeps an app through a restart).
	if key := fmt.Sprintf("%d/%v", cfg.DeregisterCycles, cfg.MatchSeparators); s.store == nil || key != s.storeKey {
		s.stopServing()
		s.store = newRouteStore(s.found, cfg.DeregisterCycles, cfg.MatchSeparators)
		s.storeKey, s.scanned = key, time.Time{}
	}
	if time.Since(s.scanned) >= time.Duration(max(cfg.Interval, 5))*time.Second {
		if _, _, _, err := s.store.refresh(); err != nil {
			appLog().Warn("sharing: discovery failed", "err", err)
		}
		s.scanned = time.Now()
	}

	// The routing proxy Tailscale forwards to.
	addr := net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.Port))
	if s.srv != nil && addr != s.addr {
		s.stopServing()
	}
	if s.srv == nil {
		// One process holds the port: during a swap the new worker waits for the old
		// one to let go (a fraction of a second). Never SO_REUSEPORT: another
		// program could then listen beside tsp and take a share of the requests.
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if s.blocked.IsZero() {
				s.blocked = time.Now()
			}
			if time.Since(s.blocked) < 15*time.Second {
				return 300 * time.Millisecond
			}
			s.problem(mode, "", fmt.Sprintf("cannot listen on %s: %v", addr, err), "something else holds the port (a tsp start in a terminal?): stop it, or tsp configure --port <free port>")
			return shareEvery
		}
		s.blocked = time.Time{}
		s.srv = newServer(addr, newHandler(s.store, false, cfg.ForwardHost, s.metrics))
		s.srv.ConnState = s.metrics.connState
		s.addr = addr
		go func(srv *http.Server, ln net.Listener) { _ = srv.Serve(ln) }(s.srv, ln)
	}

	// Tailscale: this machine's name, then tsp's entry.
	node, err := nodeDNSName(shareRunner)
	if err != nil {
		problem, fix := tailscaleProblem(err)
		s.problem(mode, "", problem, fix)
		return shareEvery
	}
	base := publicBase(node, cfg.HTTPSPort)
	if cfg.AcceptDNS != "" && !s.dnsSet {
		if on, known := acceptDNSEnabled(shareRunner); known && strconv.FormatBool(on) != cfg.AcceptDNS {
			if err := setAcceptDNS(shareRunner, cfg.AcceptDNS); err != nil {
				appLog().Warn("sharing: accept-dns", "err", err)
			}
		}
		s.dnsSet = true
	}
	if err := ensureEntry(shareRunner, mode, node, cfg.Port, cfg.HTTPSPort); err != nil {
		problem, fix := tailscaleProblem(err)
		s.problem(mode, base, problem, fix)
		return shareEvery
	}
	if !s.exposed {
		appLog().Info("sharing online", "mode", mode.subcommand(), "base", base)
	}
	s.exposed = true
	publishOnlineState(onlineStateOf(mode, base, s.store.snapshot()))
	return shareEvery
}

// found is one scan for the share: the configured ports, as `tsp start` scans.
func (s *sharer) found() ([]Service, []duplicate, error) {
	cfg, _, _, _ := LoadConfig()
	rng, err := parsePortRange(cfg.Ports)
	if err != nil {
		return nil, nil, err
	}
	return s.disc.discover(discoverConfig{rng: rng, all: cfg.All, runtimes: parseRuntimes(cfg.Runtimes), docker: cfg.Docker})
}

func (s *sharer) stopServing() {
	if s.srv != nil {
		_ = s.srv.Close()
		s.srv, s.addr = nil, ""
	}
}

// problem records why the share is not online, for every place that shows it.
func (s *sharer) problem(mode Mode, base, problem, fix string) {
	appLog().Warn("sharing: not online", "problem", problem, "fix", fix)
	st := onlineStateOf(mode, base, nil)
	st.Problem, st.Fix = problem, fix
	publishOnlineState(st)
}

// serveConfig is what `tailscale serve status --json` says, as far as tsp reads it.
type serveConfig struct {
	Web map[string]struct {
		Handlers map[string]struct {
			Proxy string `json:"Proxy"`
		} `json:"Handlers"`
	} `json:"Web"`
	AllowFunnel map[string]bool `json:"AllowFunnel"`
}

func readServeConfig(r Runner) (serveConfig, error) {
	var sc serveConfig
	out, stderr, err := r.Run("tailscale", "serve", "status", "--json")
	if err != nil {
		return sc, fmt.Errorf("tailscale serve status: %v %s", err, strings.TrimSpace(stderr))
	}
	return sc, json.Unmarshal([]byte(out), &sc)
}

// pointsAtTsp reports whether a Serve handler proxies to tsp's routing port.
func pointsAtTsp(proxy string, port int) bool {
	return strings.TrimSuffix(strings.TrimPrefix(proxy, "http://"), "/") == "127.0.0.1:"+strconv.Itoa(port)
}

// ensureEntry puts tsp's entry in place for mode, unless it already is. It
// replaces only tsp's own entry; another one on that port is left, with a problem.
func ensureEntry(r Runner, mode Mode, node string, port, httpsPort int) error {
	sc, err := readServeConfig(r)
	if err != nil {
		return err
	}
	host := node + ":" + strconv.Itoa(httpsPort)
	web, set := sc.Web[host]
	root := web.Handlers["/"].Proxy
	switch {
	case set && pointsAtTsp(root, port) && sc.AllowFunnel[host] == (mode == ModeFunnel):
		return nil // in place
	case set && root != "" && !pointsAtTsp(root, port):
		return fmt.Errorf("port %d of Tailscale Serve already forwards to %s, not to tsp: free it (tailscale serve status, tailscale serve reset) or tsp configure --https-port 8443", httpsPort, root)
	case set && pointsAtTsp(root, port):
		if err := removeTspEntry(r, port); err != nil { // the other mode: start over
			return err
		}
	}
	args := exposeArgs(mode, port, httpsPort)
	args = append(append(args[:len(args)-1:len(args)-1], "--yes"), args[len(args)-1]) // flags before the target
	out, stderr, err := r.Run("tailscale", args...)
	if err == nil && strings.Contains(out+stderr, "rror") { // some tailscale versions exit 0 on a usage error
		err = errors.New("failed")
	}
	if err != nil {
		why := strings.TrimSpace(stderr + "\n" + out)
		if why == "" {
			why = err.Error()
		}
		return fmt.Errorf("tailscale %s: %s", mode.subcommand(), why)
	}
	return nil
}

// removeTspEntry removes the Serve/Funnel configuration when tsp's entry is in
// it (tailscale has no command to remove one entry).
func removeTspEntry(r Runner, port int) error {
	sc, err := readServeConfig(r)
	if err != nil {
		return err
	}
	ours := false
	for _, web := range sc.Web {
		if pointsAtTsp(web.Handlers["/"].Proxy, port) {
			ours = true
		}
	}
	if !ours {
		return nil
	}
	if _, stderr, err := r.Run("tailscale", "serve", "reset"); err != nil {
		return fmt.Errorf("tailscale serve reset: %v %s", err, strings.TrimSpace(stderr))
	}
	return nil
}

var urlInText = regexp.MustCompile(`https://\S+`)

// tailscaleProblem turns a failed tailscale command into what is wrong and the
// one step that fixes it: a command to run, or a page to open.
func tailscaleProblem(err error) (problem, fix string) {
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "executable file not found") || strings.Contains(low, "no such file"):
		return "Tailscale is not installed", "https://tailscale.com/download"
	case strings.Contains(low, "logged out") || strings.Contains(low, "needslogin") || strings.Contains(low, "not logged in"):
		return "Tailscale is not signed in", "tailscale up"
	case strings.Contains(low, "tailscale is stopped"):
		return "Tailscale is turned off", "tailscale up"
	case strings.Contains(low, "is it running") || strings.Contains(low, "failed to connect to local tailscaled"):
		return "Tailscale is not running: open the Tailscale app", "tailscale up"
	case strings.Contains(low, "access denied") || strings.Contains(low, "permission denied") || strings.Contains(low, "operator"):
		name := "$USER"
		if u, err := user.Current(); err == nil {
			name = u.Username
		}
		return "Tailscale lets only root change Serve and Funnel", "sudo tailscale set --operator=" + name
	case strings.Contains(low, "no magicdns name"):
		return "this machine has no MagicDNS name", "https://login.tailscale.com/admin/dns"
	}
	if u := urlInText.FindString(msg); u != "" { // Funnel or HTTPS certificates are off in the tailnet: Tailscale names the page
		return firstLine(msg), strings.TrimRight(u, ".,)")
	}
	return firstLine(msg), "tsp doctor"
}
