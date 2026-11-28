package core

// What is shared online, per provider: ~/.tsp/online.json, written by whatever
// shares (the local HTTPS proxy, which shares by default; a terminal `tsp start`
// or the desktop app on a machine without it) after each look, and removed when
// it stops. The dashboard, tsp status, tsp ls, the provider commands, tsp doctor and the desktop app
// read it to show each app's links, or why a provider is not online.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

func onlinePath(dir string) string { return filepath.Join(dir, "online.json") }

// The providers an app can be shared through.
const (
	providerTailscale  = "tailscale"
	providerCloudflare = "cloudflare"
)

// onlineState is what one process shares.
type onlineState struct {
	PID        int            `json:"pid"` // the process sharing
	Tailscale  *providerState `json:"tailscale,omitempty"`
	Cloudflare *providerState `json:"cloudflare,omitempty"`
}

// providerState is one provider's share.
type providerState struct {
	Mode    string      `json:"mode,omitempty"`    // Tailscale: "funnel" (anyone with a link) or "serve" (the tailnet)
	Base    string      `json:"base,omitempty"`    // Tailscale: https://<machine>.<tailnet>.ts.net[:port]; Cloudflare: https://*-<machine>.<zone>
	Detail  string      `json:"detail,omitempty"`  // Cloudflare: the tunnel
	Apps    []onlineApp `json:"apps"`              // what is online (empty while Problem is set)
	Problem string      `json:"problem,omitempty"` // why it is not online
	Fix     string      `json:"fix,omitempty"`     // the command to run, or the page (https://…) to open
	Docs    string      `json:"docs,omitempty"`    // the docs section that explains it
}

func (p *providerState) online() bool { return p != nil && p.Problem == "" }

// onlineApp is one app as a provider shares it.
type onlineApp struct {
	Slug    string `json:"slug"`           // its path (Tailscale), or the app part of its hostname (Cloudflare)
	Name    string `json:"name,omitempty"` // its https://<name>.localhost
	Port    int    `json:"port"`
	PID     int    `json:"pid"`
	Runtime string `json:"runtime,omitempty"`
	Dir     string `json:"dir,omitempty"`
	URL     string `json:"url"`
	Public  bool   `json:"public"` // anyone with the link; false: the tailnet only
}

// onlineLink is an app's link through one provider, for lists.
type onlineLink struct {
	URL    string `json:"url"`
	Public bool   `json:"public"` // anyone with the link; false: the tailnet only
	Shared bool   `json:"shared"` // online now; false: the link it gets once its provider is online
}

// appLinkSet is an app's links online, by provider.
type appLinkSet struct {
	Tailscale  *onlineLink `json:"tailscale,omitempty"`
	Cloudflare *onlineLink `json:"cloudflare,omitempty"`
}

// tailscaleState is mode sharing snap at base, through Tailscale.
func tailscaleState(mode Mode, base string, snap map[string]Service) *providerState {
	st := &providerState{Mode: "serve", Base: base, Apps: []onlineApp{}}
	if mode == ModeFunnel {
		st.Mode = "funnel"
	}
	for _, slug := range sortedSlugs(snap) {
		svc := snap[slug]
		st.Apps = append(st.Apps, onlineApp{
			Slug: slug, Name: svc.Name, Port: svc.Port, PID: svc.PID, Runtime: svc.Runtime, Dir: svc.Dir,
			URL: base + "/" + slug + "/", Public: mode == ModeFunnel && svc.Share != "private",
		})
	}
	return st
}

// publishOnline writes the Tailscale share of a terminal `tsp start` or the
// desktop app. base "" (the machine's name is unknown) writes nothing.
func publishOnline(mode Mode, base string, snap map[string]Service) {
	if base != "" {
		publishOnlineState(onlineState{PID: os.Getpid(), Tailscale: tailscaleState(mode, base, snap)})
	}
}

func publishOnlineState(st onlineState) {
	dir, err := stateDir()
	if err != nil {
		return
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := writeFileAtomic(onlinePath(dir), append(b, '\n'), 0o644); err != nil {
		appLog().Warn("writing online.json", "err", err)
	}
}

// unpublishOnline removes this process's online.json when it stops sharing.
func unpublishOnline() {
	dir, err := stateDir()
	if err != nil {
		return
	}
	if st, ok := readOnline(dir); ok && st.PID == os.Getpid() {
		_ = os.Remove(onlinePath(dir))
	}
}

// readOnline is the running share, if one runs: a file whose process is gone
// (it crashed) counts as none.
func readOnline(dir string) (onlineState, bool) {
	b, err := os.ReadFile(onlinePath(dir))
	if err != nil {
		return onlineState{}, false
	}
	var st onlineState
	if json.Unmarshal(b, &st) != nil || st.PID <= 0 || !pidRunning(st.PID) {
		return onlineState{}, false
	}
	return st, true
}

// sharingOn reports whether the config shares through any provider.
func sharingOn(cfg Config) bool { return cfg.Tailscale || cfg.Cloudflare }

// proxyShare is the share the local HTTPS proxy runs, once it has looked
// (within wait): a provider is on and the proxy is new enough to share.
func proxyShare(dir string, wait time.Duration) (onlineState, bool) {
	if cfg, _, _, _ := LoadConfig(); !sharingOn(cfg) {
		return onlineState{}, false
	}
	for deadline := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		px, running := runningProxy(dir)
		if !running {
			return onlineState{}, false
		}
		if st, ok := readOnline(dir); ok && (st.PID == px.Worker || st.PID == px.PID) {
			return st, true
		}
		if time.Now().After(deadline) {
			return onlineState{}, false
		}
	}
}

// appLinks are routes' links online by port, per provider: what is online, else
// the link each app gets once its provider is (Tailscale: its path on this
// machine's Tailscale name; Cloudflare: its hostname in the zone).
func appLinks(dir string, routes []localRoute) (map[int]appLinkSet, onlineState, bool) {
	links := map[int]appLinkSet{}
	st, sharing := readOnline(dir)
	if sharing {
		for _, p := range []struct {
			ps  *providerState
			set func(*appLinkSet, *onlineLink)
		}{
			{st.Tailscale, func(ls *appLinkSet, l *onlineLink) { ls.Tailscale = l }},
			{st.Cloudflare, func(ls *appLinkSet, l *onlineLink) { ls.Cloudflare = l }},
		} {
			if !p.ps.online() {
				continue
			}
			apps := slices.Clone(p.ps.Apps)
			sort.SliceStable(apps, func(i, j int) bool { return len(apps[i].Slug) > len(apps[j].Slug) }) // the shortest slug of a port is set last, and wins
			for _, a := range apps {
				ls := links[a.Port]
				p.set(&ls, &onlineLink{URL: a.URL, Public: a.Public, Shared: true})
				links[a.Port] = ls
			}
		}
	}

	cfg, _, _, _ := LoadConfig()
	rng, err := parsePortRange(cfg.Ports)
	if err != nil {
		return links, st, sharing
	}
	tsBase := ""
	if sharing && st.Tailscale != nil && st.Tailscale.Base != "" {
		tsBase = st.Tailscale.Base
	} else if cfg.Tailscale {
		tsBase = tailnetBase(cfg.HTTPSPort)
	}
	machine := ""
	if cfg.Cloudflare && cfg.CloudflareZone != "" {
		machine = machineLabel()
	}
	for _, rt := range routes {
		if rt.Slug == "" || rt.Share == "off" || !rng.contains(rt.Port) {
			continue
		}
		ls := links[rt.Port]
		if ls.Tailscale == nil && tsBase != "" {
			ls.Tailscale = &onlineLink{URL: tsBase + "/" + rt.Slug + "/", Public: !cfg.Private && rt.Share != "private"}
		}
		if ls.Cloudflare == nil && machine != "" && rt.Share != "private" {
			if host, err := cloudflareHostname(cfg, rt.Name, machine); err == nil {
				ls.Cloudflare = &onlineLink{URL: "https://" + host, Public: true}
			}
		}
		if ls.Tailscale != nil || ls.Cloudflare != nil {
			links[rt.Port] = ls
		}
	}
	return links, st, sharing
}

// machineName is this machine's Tailscale name (a test seam).
var machineName = func() (string, error) { return nodeDNSName(execRunner{}) }

// tailnetName caches this machine's Tailscale name for a minute.
var tailnetName struct {
	sync.Mutex
	at   time.Time
	name string
}

func cachedMachineName() string {
	tailnetName.Lock()
	defer tailnetName.Unlock()
	if time.Since(tailnetName.at) > time.Minute {
		tailnetName.name, _ = machineName()
		tailnetName.at = time.Now()
	}
	return tailnetName.name
}

// tailnetBase is https://<machine>.<tailnet>.ts.net[:port], "" when Tailscale
// is not up.
func tailnetBase(httpsPort int) string {
	if name := cachedMachineName(); name != "" {
		return publicBase(name, httpsPort)
	}
	return ""
}

// machineLabel is this machine's short name for Cloudflare hostnames: the first
// label of its Tailscale name, else of its hostname.
func machineLabel() string {
	name := cachedMachineName()
	if name == "" {
		name, _ = os.Hostname()
	}
	label, _, _ := strings.Cut(strings.ToLower(name), ".")
	return dnsLabel(label)
}
