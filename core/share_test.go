package core

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// tailscaleSim is a tailscale CLI with a Serve config, for the share tests.
type tailscaleSim struct {
	mu      sync.Mutex
	node    string            // "" : logged out
	web     map[string]string // host:port → proxy
	funnel  map[string]bool
	failFor string // a subcommand that fails, with this message after "|"
	calls   []string
}

func newTailscaleSim(node string) *tailscaleSim {
	return &tailscaleSim{node: node, web: map[string]string{}, funnel: map[string]bool{}}
}

func (s *tailscaleSim) Run(name string, args ...string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cmd := strings.Join(args, " ")
	s.calls = append(s.calls, cmd)
	if sub, msg, ok := strings.Cut(s.failFor, "|"); ok && strings.HasPrefix(cmd, sub) {
		return "", msg, errors.New("exit status 1")
	}
	switch {
	case cmd == "status --json":
		if s.node == "" {
			return `{"BackendState":"NeedsLogin","Self":{"DNSName":""}}`, "", nil
		}
		return `{"Self":{"DNSName":"` + s.node + `."}}`, "", nil
	case cmd == "serve status --json":
		sc := map[string]any{}
		web := map[string]any{}
		for host, proxy := range s.web {
			web[host] = map[string]any{"Handlers": map[string]any{"/": map[string]string{"Proxy": proxy}}}
		}
		if len(web) > 0 {
			sc["Web"], sc["AllowFunnel"] = web, s.funnel
		}
		b, _ := json.Marshal(sc)
		return string(b), "", nil
	case cmd == "serve reset":
		s.web, s.funnel = map[string]string{}, map[string]bool{}
		return "", "", nil
	case strings.HasPrefix(cmd, "funnel --bg") || strings.HasPrefix(cmd, "serve --bg"):
		port, httpsPort := args[len(args)-1], "443"
		for i, a := range args {
			if a == "--https" {
				httpsPort = args[i+1]
			}
		}
		host := s.node + ":" + httpsPort
		s.web[host] = "http://127.0.0.1:" + port
		s.funnel[host] = args[0] == "funnel"
		return "", "", nil
	}
	return "", "", nil
}

func (s *tailscaleSim) entry() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.node + ":443"
	return s.web[h], s.funnel[h]
}

// sharing gives a test a sharer on a free port with sim as tailscale.
func sharing(t *testing.T, sim *tailscaleSim, change func(*Config)) (*sharer, string) {
	t.Helper()
	home, _ := isolate(t)
	saved := shareRunner
	shareRunner = sim
	t.Cleanup(func() { shareRunner = saved })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	cfg := defaultConfig()
	cfg.Port, cfg.Ports = port, "1-2" // nothing to find: the routes are not what these tests check
	if change != nil {
		change(&cfg)
	}
	if _, err := SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	s := newSharer(&fakeRunner{})
	t.Cleanup(func() { s.mu.Lock(); s.stopServing(); s.mu.Unlock() })
	return s, filepath.Join(home, stateDirName)
}

func TestSharer_onByDefaultKeepsTheEntryInPlace(t *testing.T) {
	sim := newTailscaleSim("box.tail.ts.net")
	s, dir := sharing(t, sim, nil)
	s.look()
	proxy, funnel := sim.entry()
	if !pointsAtTsp(proxy, s.store.snapshotPort(t, s)) || !funnel {
		t.Fatalf("entry = %q funnel %v, want tsp's Funnel", proxy, funnel)
	}
	st, ok := tsState(dir)
	if !ok || st.Problem != "" || st.Base != "https://box.tail.ts.net" || st.Mode != "funnel" {
		t.Fatalf("online.json = %+v, %v", st, ok)
	}
	if resp, err := http.Get("http://" + s.addr + "/nothing/"); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("the routing proxy does not answer: %v %v", resp, err)
	}

	sim.mu.Lock()
	sim.web, sim.funnel = map[string]string{}, map[string]bool{} // Tailscale restarted with no config
	sim.mu.Unlock()
	s.look()
	if proxy, _ := sim.entry(); proxy == "" {
		t.Error("the entry was not put back")
	}

	cfg, _, _, _ := LoadConfig()
	cfg.Private = true
	_, _ = SaveConfig(cfg)
	s.look()
	if proxy, funnel := sim.entry(); proxy == "" || funnel {
		t.Errorf("private: entry %q funnel %v, want tsp's Serve", proxy, funnel)
	}

	cfg.Tailscale = false
	_, _ = SaveConfig(cfg)
	s.look()
	if proxy, _ := sim.entry(); proxy != "" {
		t.Errorf("sharing off left the entry: %q", proxy)
	}
	if _, err := os.Stat(onlinePath(dir)); !os.IsNotExist(err) {
		t.Error("sharing off left online.json")
	}
	if s.srv != nil {
		t.Error("sharing off left the routing proxy")
	}
}

func TestSharer_leavesAnotherEntryAndSaysWhy(t *testing.T) {
	sim := newTailscaleSim("box.tail.ts.net")
	sim.web["box.tail.ts.net:443"] = "http://127.0.0.1:9999"
	s, dir := sharing(t, sim, nil)
	s.look()
	if proxy, _ := sim.entry(); proxy != "http://127.0.0.1:9999" {
		t.Errorf("tsp replaced someone else's entry: %q", proxy)
	}
	st, ok := tsState(dir)
	if !ok || !strings.Contains(st.Problem, "already forwards to http://127.0.0.1:9999") {
		t.Errorf("online.json = %+v", st)
	}
	cfg, _, _, _ := LoadConfig()
	cfg.Tailscale = false
	_, _ = SaveConfig(cfg)
	s.look()
	if proxy, _ := sim.entry(); proxy == "" {
		t.Error("sharing off removed someone else's entry")
	}
}

func TestSharer_problemsComeWithTheirFix(t *testing.T) {
	sim := newTailscaleSim("")
	s, dir := sharing(t, sim, nil)
	s.look()
	if st, _ := tsState(dir); st.Problem != "Tailscale is not signed in" || st.Fix != "tailscale up" {
		t.Errorf("logged out: %+v", st)
	}
	sim.node = "box.tail.ts.net"
	sim.failFor = "funnel --bg|Funnel is not enabled on your tailnet.\nTo enable, visit:\n\n         https://login.tailscale.com/f/funnel?node=abc\n"
	s.look()
	if st, _ := tsState(dir); st.Fix != "https://login.tailscale.com/f/funnel?node=abc" {
		t.Errorf("funnel off in the tailnet: %+v", st)
	}
	sim.failFor = "funnel --bg|Access denied: serve config denied"
	s.look()
	if st, _ := tsState(dir); !strings.HasPrefix(st.Fix, "sudo tailscale set --operator=") {
		t.Errorf("not the operator: %+v", st)
	}
}

// snapshotPort is the port s routes on (a test helper).
func (r *routeStore) snapshotPort(t *testing.T, s *sharer) int {
	t.Helper()
	_, p, _ := net.SplitHostPort(s.addr)
	n, _ := strconv.Atoi(p)
	return n
}

func TestEnsureEntry_flagsBeforeTheTarget(t *testing.T) {
	sim := newTailscaleSim("box.tail.ts.net")
	if err := ensureEntry(sim, ModeFunnel, "box.tail.ts.net", 18443, 8443); err != nil {
		t.Fatal(err)
	}
	last := sim.calls[len(sim.calls)-1]
	if last != "funnel --bg --https 8443 --yes 18443" {
		t.Errorf("ran tailscale %q, want the target last", last)
	}
	sim.failFor = "funnel --bg|"
	sim.web, sim.funnel = map[string]string{}, map[string]bool{}
	if err := ensureEntry(sim, ModeFunnel, "box.tail.ts.net", 18443, 443); err == nil {
		t.Error("a failed tailscale funnel passed")
	}
}

// tsState is the Tailscale part of online.json.
func tsState(dir string) (providerState, bool) {
	st, ok := readOnline(dir)
	if !ok || st.Tailscale == nil {
		return providerState{}, false
	}
	return *st.Tailscale, true
}
