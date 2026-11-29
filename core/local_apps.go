package core

// The local HTTPS half for the desktop app, in-process: the proxy that serves
// the names, the apps that run with what they cost, and stopping one the way
// `dcp stop` does.

import (
	"strconv"
	"time"
)

// ProcessMeter measures processes between looks: CPU is what they used since
// the last Measure (ps's own figure on the first).
type ProcessMeter struct{ cpu cpuSampler }

// Measure is each pid with the processes it started, from one ps. Pids ps does
// not show (gone, or Windows) are left out.
func (m *ProcessMeter) Measure(pids []int) map[int]ProcessStats {
	if len(pids) == 0 {
		return map[int]ProcessStats{}
	}
	return m.cpu.stats(psTable(), pids)
}

// UpText is how long the process has run: "45s", "12m", "3h5m", "2d4h".
func (s ProcessStats) UpText() string {
	return shortDuration(time.Duration(s.UpSeconds * float64(time.Second)))
}

// LocalApp is one https://<name>.localhost app.
type LocalApp struct {
	Name       string
	URL        string // https://<name>.localhost
	Source     string // "run" (dcp run) or "found" (a dev server dcp found)
	Runtime    string // found apps: node, python, …
	Port       int
	PID        int // dcp run's process (run), or the server's own (found)
	Dir        string
	Stats      *ProcessStats // nil when ps does not show it (it exited, or Windows)
	Exited     bool          // found apps stay listed a few scans after they exit
	Tailscale  *Link         // its Tailscale link (nil: none)
	Cloudflare *Link         // its Cloudflare link (nil: none)
}

// Link is an app's link through one provider.
type Link struct {
	URL    string
	Public bool // anyone with it; false: the tailnet only
	Shared bool // online now; false: once its provider is online
}

func linkOf(l *onlineLink) *Link {
	if l == nil {
		return nil
	}
	return &Link{URL: l.URL, Public: l.Public, Shared: l.Shared}
}

// Local is where the app listens: 127.0.0.1:<port>.
func (a LocalApp) Local() string { return "http://127.0.0.1:" + strconv.Itoa(a.Port) }

// LocalProxy is the local HTTPS proxy as it runs now.
type LocalProxy struct {
	Running   bool
	Version   string    // the release serving now
	Started   time.Time // when the supervisor started
	HTTPError string    // why port 80 could not be bound
}

// LocalState is the local HTTPS half: the proxy, its apps by name, notes on
// why the list may be short (the proxy is not running, discovery is off), and
// sharing online per provider (Tailscale, then Cloudflare).
type LocalState struct {
	Proxy     LocalProxy
	Apps      []LocalApp
	Notes     []string
	Providers []Provider
}

// Provider is sharing online through one provider.
type Provider struct {
	Name    string // tailscale, cloudflare
	On      bool   // the config turns it on
	Online  bool
	Public  bool   // anyone with a link; false: the tailnet only
	Base    string // https://bigfoot.tail1234.ts.net, https://*-bigfoot.example.com
	Detail  string
	Problem string // why it is not online
	Fix     string // the command to run, or the page (https://…) to open
	Docs    string // the docs section that explains it
	Enable  string // the command that turns it on
	Apps    []SharedApp

	// Cloudflare: what dcp made there.
	Credentials string // which, and where from; "missing"
	Zone        string
	Tunnel      string // dcp-<machine>: healthy, 4 connections
	Records     int
	SyncedAt    time.Time
	Colos       []string  // the Cloudflare data centres the tunnel's connections end at
	Ready       bool      // cloudflared's heartbeat: it serves
	Connections int       // the connections cloudflared holds to Cloudflare
	CheckedAt   time.Time // when the heartbeat was last read
	APICalls    int       // Cloudflare API calls in the last 5 minutes
	APILimit    int       // dcp's budget for them
	PausedUntil time.Time // Cloudflare asked dcp to slow down until then
}

// SharedApp is one dev server shared online.
type SharedApp struct {
	Slug    string
	Port    int
	PID     int
	Runtime string
	Dir     string
	URL     string
	Public  bool
}

// LocalStatus reads the local HTTPS half, measuring each app with m.
func LocalStatus(m *ProcessMeter) LocalState {
	dir, err := stateDir()
	if err != nil {
		return LocalState{Notes: []string{err.Error()}}
	}
	_, routes, notes := currentRoutes(dir)
	st, running := runningProxy(dir)
	out := LocalState{
		Proxy: LocalProxy{Running: running, Version: st.Version, Started: st.Started, HTTPError: st.HTTPError},
		Notes: notes,
	}
	online, _ := readOnline(dir)
	for _, p := range readShareStatus(dir).List() {
		pv := Provider{Name: p.Name, On: p.On, Online: p.Online, Public: p.Access != "tailnet", Base: p.Base, Detail: p.Detail, Problem: p.Problem, Fix: p.Fix, Docs: p.Docs, Enable: p.Enable,
			Credentials: p.Credentials, Zone: p.Zone, Tunnel: p.Tunnel, Records: len(p.Records), SyncedAt: p.SyncedAt,
			Colos: p.Colos, Ready: p.Heartbeat.Ready, Connections: p.Heartbeat.Connections, CheckedAt: p.Heartbeat.CheckedAt,
			APICalls: p.APICalls, APILimit: p.APILimit, PausedUntil: p.PausedUntil}
		ps := online.Tailscale
		if p.Name == providerCloudflare {
			ps = online.Cloudflare
		}
		if ps.online() {
			for _, a := range ps.Apps {
				pv.Apps = append(pv.Apps, SharedApp{Slug: a.Slug, Port: a.Port, PID: a.PID, Runtime: a.Runtime, Dir: a.Dir, URL: a.URL, Public: a.Public})
			}
		}
		out.Providers = append(out.Providers, pv)
	}
	pids := make([]int, 0, len(routes))
	for _, rt := range routes {
		pids = append(pids, rt.PID)
	}
	stats := m.Measure(pids)
	links, _, _ := appLinks(dir, routes)
	for _, rt := range routes {
		app := LocalApp{Name: rt.Name, URL: openedURL(rt.URL(), rt.Dir), Source: rt.Source, Runtime: rt.Runtime, Port: rt.Port, PID: rt.PID, Dir: rt.Dir}
		if s, ok := stats[rt.PID]; ok {
			app.Stats = &s
		} else {
			app.Exited = !pidRunning(rt.PID)
		}
		set := links[rt.Port].opened(rt.Dir)
		app.Tailscale, app.Cloudflare = linkOf(set.Tailscale), linkOf(set.Cloudflare)
		out.Apps = append(out.Apps, app)
	}
	return out
}

// StopPlan is a stop that has not run yet: what it ends, for a confirmation.
type StopPlan struct {
	What     string        // https://web.acme.localhost, port 3000 or pid 123
	PID      int           // the process a stop signals
	Procs    int           // the processes a forced stop ends: PID, those it started, the listeners
	Command  string        // PID's command line, shortened
	Stats    *ProcessStats // nil on Windows
	Graceful string        // what Run(false) runs, as the command that does it by hand
	Force    string        // what Run(true) runs

	t stopTarget
}

// PlanStop finds what a stop ends: the app at a name ("web.acme", or its URL),
// whatever listens on a port ("3000"), or one process when pid > 0. It refuses
// what dcp never stops: itself, the program that started it, the local proxy.
func PlanStop(target string, pid int) (StopPlan, error) {
	dir, err := stateDir()
	if err != nil {
		return StopPlan{}, err
	}
	var args []string
	if pid <= 0 {
		args = []string{target}
	}
	t, err := resolveStop(dir, args, pid)
	if err == nil {
		err = guardTarget(dir, t)
	}
	if err != nil {
		return StopPlan{}, err
	}
	return StopPlan{
		What: t.what(), PID: t.PID, Procs: len(t.pids()), Command: t.Command, Stats: t.Process,
		Graceful: signalCommand(t, false), Force: signalCommand(t, true), t: t,
	}, nil
}

// Run stops it: SIGTERM to PID (force: SIGKILL to every process of it), then
// waits for them to exit, up to 5 seconds.
func (p StopPlan) Run(force bool) StopResult {
	return stopProcesses(p.t, force)
}
