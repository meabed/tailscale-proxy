package core

// What a running share puts online (`tsp`, or the desktop app's Start
// Sharing): ~/.tsp/online.json, rewritten after each scan and removed when it
// stops. The local HTTPS proxy, `tsp routes` and the desktop app read it to
// show each https://<name>.localhost app's Tailscale link next to it.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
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
	Public bool   `json:"public"` // false: the tailnet only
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

// onlineLinks are the shared apps' links by port: the local name and the
// share find the same dev server by the port it listens on.
func onlineLinks(dir string) (map[int]onlineLink, onlineState, bool) {
	st, ok := readOnline(dir)
	if !ok {
		return nil, st, false
	}
	links := map[int]onlineLink{}
	apps := st.Apps
	sort.SliceStable(apps, func(i, j int) bool { return len(apps[i].Slug) < len(apps[j].Slug) }) // the shortest slug of a port wins
	for _, a := range apps {
		if _, seen := links[a.Port]; !seen {
			links[a.Port] = onlineLink{URL: a.URL, Public: a.Public}
		}
	}
	return links, st, true
}
