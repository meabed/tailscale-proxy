package core

// What a running share puts online (`tsp`, or the desktop app's Start
// Sharing): ~/.tsp/online.json, rewritten after each scan and removed when it
// stops. The local HTTPS proxy, `tsp routes` and the desktop app read it to
// show each https://<name>.localhost app's Tailscale link next to it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"time"
)

func onlinePath(dir string) string { return filepath.Join(dir, "online.json") }

// onlineState is one running share.
type onlineState struct {
	PID  int         `json:"pid"`  // the process sharing (tsp, or the desktop app)
	Mode string      `json:"mode"` // "funnel" (a public link) or "serve" (the tailnet only)
	Base string      `json:"base"` // https://<machine>.<tailnet>.ts.net[:port]
	Apps []onlineApp `json:"apps"`
}

// onlineApp is one app as it is shared.
type onlineApp struct {
	Slug   string `json:"slug"`
	Port   int    `json:"port"`
	PID    int    `json:"pid"`
	URL    string `json:"url"`
	Public bool   `json:"public"` // reachable by anyone with the link (Funnel, and the project does not say "private")
}

// onlineShare is the running share, for the dashboard.
type onlineShare struct {
	Mode string `json:"mode"` // "funnel" or "serve"
	Base string `json:"base"`
	PID  int    `json:"pid"`
}

// onlineLink is an app's Tailscale link, for lists.
type onlineLink struct {
	URL    string `json:"url"`
	Public bool   `json:"public"` // anyone with the link (Funnel); false: the tailnet only
	Shared bool   `json:"shared"` // online now; false: the link tsp gives it once sharing starts
}

// publishOnline writes what store shares now. base "" (the machine's name is
// unknown) writes nothing: there is no link to show.
func publishOnline(mode Mode, base string, snap map[string]Service) {
	dir, err := stateDir()
	if err != nil || base == "" {
		return
	}
	st := onlineState{PID: os.Getpid(), Mode: "serve", Base: base, Apps: []onlineApp{}}
	if mode == ModeFunnel {
		st.Mode = "funnel"
	}
	for _, slug := range sortedSlugs(snap) {
		svc := snap[slug]
		st.Apps = append(st.Apps, onlineApp{
			Slug: slug, Port: svc.Port, PID: svc.PID, URL: base + "/" + slug + "/",
			Public: mode == ModeFunnel && svc.Share != "private",
		})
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

// appLinks are routes' Tailscale links by port: the running share's, else the
// one `tsp` gives each app once it starts (its online path on this machine's
// Tailscale name, for an app in the configured ports whose project shares).
func appLinks(dir string, routes []localRoute) (map[int]onlineLink, onlineState, bool) {
	links := map[int]onlineLink{}
	st, sharing := readOnline(dir)
	if sharing {
		apps := slices.Clone(st.Apps)
		sort.SliceStable(apps, func(i, j int) bool { return len(apps[i].Slug) < len(apps[j].Slug) }) // the shortest slug of a port wins
		for _, a := range apps {
			if _, seen := links[a.Port]; !seen {
				links[a.Port] = onlineLink{URL: a.URL, Public: a.Public, Shared: true}
			}
		}
	}
	cfg, _, _, _ := LoadConfig()
	rng, err := parsePortRange(cfg.Ports)
	base := ""
	if err == nil {
		base = tailnetBase(cfg.HTTPSPort)
	}
	if sharing {
		base = st.Base
	}
	for _, rt := range routes {
		if _, ok := links[rt.Port]; ok || base == "" || rt.Slug == "" || rt.Share == "off" || !rng.contains(rt.Port) {
			continue
		}
		public := !cfg.Private && rt.Share != "private"
		if sharing {
			public = st.Mode == "funnel" && rt.Share != "private"
		}
		links[rt.Port] = onlineLink{URL: base + "/" + rt.Slug + "/", Public: public}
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

// tailnetBase is https://<machine>.<tailnet>.ts.net[:port], "" when Tailscale
// is not up.
func tailnetBase(httpsPort int) string {
	tailnetName.Lock()
	defer tailnetName.Unlock()
	if time.Since(tailnetName.at) > time.Minute {
		tailnetName.name, _ = machineName()
		tailnetName.at = time.Now()
	}
	if tailnetName.name == "" {
		return ""
	}
	return publicBase(tailnetName.name, httpsPort)
}
