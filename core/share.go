package core

// Sharing online is on by default: the local HTTPS proxy shares every dev server
// through each provider the config turns on, Tailscale (config "tailscale", on)
// and a Cloudflare Tunnel ("cloudflare", off; cloudflare.go). For Tailscale it
// runs what `dcp start` runs: the routing proxy on 127.0.0.1:<port> (the first
// path segment picks the dev server) and the Funnel entry (Serve with
// "private") that points at it. It looks every few seconds and keeps each
// provider in place: a reboot, a Tailscale restart or a changed setting is
// mended on the next look. Its own shutdown leaves the Tailscale entry and the
// tunnel (the next worker carries on); turning a provider off removes dcp's
// Tailscale entry, or stops the tunnel's connector. What it shares, or why it
// cannot, is in ~/.dcp/online.json for the dashboard, dcp ls, dcp status, dcp
// doctor and the desktop app.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	shareRunner  Runner = execRunner{} // runs tailscale for the share (a test seam)
	shareEvery          = 5 * time.Second
	startSharing        = true // tests turn it off: no test may bind the real ports or touch Tailscale or Cloudflare
)

// sharer is the share inside one local proxy process.
type sharer struct {
	disc    *discoverer
	metrics *proxyMetrics
	cf      cloudflareShare
	ctx     context.Context

	mu       sync.Mutex
	store    *routeStore
	storeKey string
	srv      *http.Server // Tailscale's routing proxy
	addr     string
	scanned  time.Time
	blocked  time.Time // since when the routing port is taken (during a swap: the worker before this one)
	exposed  bool      // this process put (or found) dcp's Tailscale entry in place
	dnsSet   bool      // accept-dns was set as configured
}

func newSharer(r Runner) *sharer {
	return &sharer{disc: newDiscoverer(r), metrics: newProxyMetrics(), ctx: context.Background()}
}

// loop looks now and again as each look says until ctx ends, then stops
// serving (the Tailscale entry and the tunnel stay for the next worker).
func (s *sharer) loop(ctx context.Context) {
	s.ctx = ctx
	if dir, err := stateDir(); err == nil {
		go historyLoop(ctx, dir, "start", s.metrics) // per-project requests for dcp stats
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
			s.cf.stop()
			return
		case <-time.After(wait):
		}
	}
}

// look brings every provider in line with the config, and says when to look next.
func (s *sharer) look() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, _, _, _ := LoadConfig()
	dir, err := stateDir()
	if err != nil {
		return shareEvery
	}
	if !cfg.Tailscale {
		s.tailscaleOff(cfg)
	}
	if !cfg.Cloudflare {
		s.cf.stop()
	}
	if !sharingOn(cfg) {
		unpublishOnline()
		return shareEvery
	}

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

	st := onlineState{PID: os.Getpid()}
	wait := shareEvery
	if cfg.Tailscale {
		st.Tailscale, wait = s.lookTailscale(cfg)
	}
	if cfg.Cloudflare {
		st.Cloudflare = s.cf.look(s.ctx, dir, cfg, s.store.snapshot(), s.metrics)
	}
	publishOnlineState(st)
	return wait
}

// lookTailscale keeps the routing proxy and dcp's Funnel (or Serve) entry in place.
func (s *sharer) lookTailscale(cfg Config) (*providerState, time.Duration) {
	mode := modeOf(cfg.Private)
	problem := func(base, problem, fix string) *providerState {
		appLog().Warn("tailscale: not online", "problem", problem, "fix", fix)
		ps := tailscaleState(mode, base, nil)
		ps.Problem, ps.Fix, ps.Docs = problem, fix, docsTailscaleSetup
		if strings.Contains(problem, "listen") || strings.Contains(problem, "already forwards") {
			ps.Docs = docsShareProblems
		}
		return ps
	}

	// The routing proxy Tailscale forwards to.
	addr := net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.Port))
	if s.srv != nil && addr != s.addr {
		s.stopServing()
	}
	if s.srv == nil {
		// One process holds the port: during a swap the new worker waits for the old
		// one to let go (a fraction of a second). Never SO_REUSEPORT: another
		// program could then listen beside dcp and take a share of the requests.
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			if s.blocked.IsZero() {
				s.blocked = time.Now()
			}
			if time.Since(s.blocked) < 15*time.Second {
				return tailscaleState(mode, "", nil), 300 * time.Millisecond
			}
			return problem("", fmt.Sprintf("cannot listen on %s: %v", addr, err), "something else holds the port (a dcp start in a terminal?): stop it, or dcp configure --port <free port>"), shareEvery
		}
		s.blocked = time.Time{}
		s.srv = newServer(addr, newHandler(s.store, false, cfg.ForwardHost, s.metrics))
		s.srv.ConnState = s.metrics.connState
		s.addr = addr
		go func(srv *http.Server, ln net.Listener) { _ = srv.Serve(ln) }(s.srv, ln)
	}

	// Tailscale: this machine's name, then dcp's entry.
	node, err := nodeDNSName(shareRunner)
	if err != nil {
		p, fix := tailscaleProblem(err)
		return problem("", p, fix), shareEvery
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
		p, fix := tailscaleProblem(err)
		return problem(base, p, fix), shareEvery
	}
	if !s.exposed {
		appLog().Info("tailscale: sharing online", "mode", mode.subcommand(), "base", base)
	}
	s.exposed = true
	return tailscaleState(mode, base, s.store.snapshot()), shareEvery
}

// resync makes the next look scan and sync every provider at once.
func (s *sharer) resync() {
	s.mu.Lock()
	s.scanned = time.Time{}
	s.mu.Unlock()
	s.cf.resync()
}

// tailscaleOff stops the routing proxy and removes dcp's entry.
func (s *sharer) tailscaleOff(cfg Config) {
	s.stopServing()
	if s.exposed {
		if err := removeDcpEntry(shareRunner, cfg.Port); err != nil {
			appLog().Warn("tailscale off: the entry stays", "err", err)
		} else {
			appLog().Info("tailscale off: dcp's entry removed")
		}
		s.exposed = false
	}
}

// found is one scan for the share: the configured ports, as `dcp start` scans.
func (s *sharer) found() ([]Service, []duplicate, error) {
	cfg, _, _, _ := LoadConfig()
	rng, err := parsePortRange(cfg.Ports)
	if err != nil {
		return nil, nil, err
	}
	svcs, dups, err := s.disc.discover(discoverConfig{rng: rng, all: cfg.All, runtimes: parseRuntimes(cfg.Runtimes), docker: cfg.Docker})
	if err != nil {
		return nil, nil, err
	}
	// A dcp run app keeps the name it was given (Cloudflare hostnames use it),
	// whatever folder it runs from: a git worktree of the same project included.
	if dir, err := stateDir(); err == nil {
		names := map[int]string{}
		for _, rt := range newLocalRegistry(filepath.Join(dir, "routes")).list() {
			names[rt.Port] = rt.Name
		}
		for i, svc := range svcs {
			if n, ok := names[svc.Port]; ok {
				svcs[i].Name = n
			}
		}
	}
	return svcs, dups, nil
}

func (s *sharer) stopServing() {
	if s.srv != nil {
		_ = s.srv.Close()
		s.srv, s.addr = nil, ""
	}
}

// serveConfig is what `tailscale serve status --json` says, as far as dcp reads it.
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

// pointsAtDcp reports whether a Serve handler proxies to dcp's routing port.
func pointsAtDcp(proxy string, port int) bool {
	return strings.TrimSuffix(strings.TrimPrefix(proxy, "http://"), "/") == "127.0.0.1:"+strconv.Itoa(port)
}

// ensureEntry puts dcp's entry in place for mode, unless it already is. It
// replaces only dcp's own entry; another one on that port is left, with a problem.
func ensureEntry(r Runner, mode Mode, node string, port, httpsPort int) error {
	sc, err := readServeConfig(r)
	if err != nil {
		return err
	}
	host := node + ":" + strconv.Itoa(httpsPort)
	web, set := sc.Web[host]
	root := web.Handlers["/"].Proxy
	switch {
	case set && pointsAtDcp(root, port) && sc.AllowFunnel[host] == (mode == ModeFunnel):
		return nil // in place
	case set && root != "" && !pointsAtDcp(root, port):
		return fmt.Errorf("port %d of Tailscale Serve already forwards to %s, not to dcp: free it (tailscale serve status, tailscale serve reset) or dcp tailscale on --https-port 8443", httpsPort, root)
	case set && pointsAtDcp(root, port):
		if err := removeDcpEntry(r, port); err != nil { // the other mode: start over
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

// removeDcpEntry removes the Serve/Funnel configuration when dcp's entry is in
// it (tailscale has no command to remove one entry).
func removeDcpEntry(r Runner, port int) error {
	sc, err := readServeConfig(r)
	if err != nil {
		return err
	}
	ours := false
	for _, web := range sc.Web {
		if pointsAtDcp(web.Handlers["/"].Proxy, port) {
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
	return firstLine(msg), "dcp doctor"
}
