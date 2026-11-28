package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOnline_publishReadAndUnpublish(t *testing.T) {
	home, _ := isolate(t)
	dir := filepath.Join(home, stateDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	snap := map[string]Service{
		"web":     {Slug: "web", Port: 3000, PID: 11},
		"web-alt": {Slug: "web-alt", Port: 3000, PID: 11},
		"admin":   {Slug: "admin", Port: 3100, PID: 12, Share: "private"},
	}
	publishOnline(ModeFunnel, "", snap) // the machine's name is unknown: no links
	if _, ok := readOnline(dir); ok {
		t.Fatal("published without a base")
	}
	publishOnline(ModeFunnel, "https://box.tail.ts.net", snap)
	links, st, ok := appLinks(dir, nil)
	if !ok || st.Tailscale == nil || st.Tailscale.Mode != "funnel" || st.PID != os.Getpid() || len(st.Tailscale.Apps) != 3 {
		t.Fatalf("online = %+v, %v", st, ok)
	}
	if l := links[3000].Tailscale; l == nil || l.URL != "https://box.tail.ts.net/web/" || !l.Public {
		t.Errorf("port 3000 = %+v, want the shortest slug, public", l)
	}
	if l := links[3100].Tailscale; l == nil || l.URL != "https://box.tail.ts.net/admin/" || l.Public {
		t.Errorf("a private project is the tailnet's only: %+v", l)
	}

	publishOnline(ModeServe, "https://box.tail.ts.net", snap)
	if l := mustLinks(t, dir)[3000].Tailscale; l.Public || !l.Shared {
		t.Error("Serve made a public link")
	}

	unpublishOnline()
	if _, err := os.Stat(onlinePath(dir)); !os.IsNotExist(err) {
		t.Errorf("online.json left after the share stopped: %v", err)
	}
}

func TestOnline_aCrashedShareIsNone(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(onlineState{PID: 1 << 22, Tailscale: &providerState{Mode: "funnel", Base: "https://x", Apps: []onlineApp{{Slug: "web", Port: 3000, URL: "https://x/web/"}}}})
	if err := os.WriteFile(onlinePath(dir), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := appLinks(dir, nil); ok {
		t.Error("a share whose process is gone still counts")
	}
}

func TestDashboard_showsEachAppsTailscaleLink(t *testing.T) {
	home, _ := isolate(t)
	dir := filepath.Join(home, stateDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := testRegistry(t)
	running(t, reg, localRoute{Name: "api", Port: 4200, PID: 42, Dir: "/src/api"})
	h := newLocalHandler(dir, reg, nil, newProxyMetrics(), everyOption)
	if html := get(h, "tsp.localhost", "/", "text/html").Body.String(); !strings.Contains(html, "not online") {
		t.Error("the dashboard does not say nothing is shared")
	}
	withMachine(t, "box.tail.ts.net")
	w, _ := fakeWatcher(t, reg, func() []Service { return nil })
	w.slugs = map[int]portSlug{4200: {Slug: "api"}}
	later := get(newLocalHandler(dir, reg, w, newProxyMetrics(), everyOption), "tsp.localhost", "/", "text/html").Body.String()
	if !strings.Contains(later, "https://box.tail.ts.net/api/") || strings.Contains(later, `href="https://box.tail.ts.net/`) {
		t.Errorf("a link nothing shares yet should show, not be clickable:\n%s", later)
	}

	publishOnline(ModeFunnel, "https://box.tail.ts.net", map[string]Service{"api": {Slug: "api", Port: 4200, PID: 42}})
	html := get(h, "tsp.localhost", "/", "text/html").Body.String()
	if !strings.Contains(html, `href="https://box.tail.ts.net/api/"`) || !strings.Contains(html, "anyone with a link") {
		t.Errorf("no Tailscale link on the dashboard:\n%s", html)
	}
	var st dashboardStatus
	if err := json.Unmarshal(get(h, "tsp.localhost", "/api/status", "").Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if ts := st.Proxy.Sharing.Tailscale; !ts.Online || ts.Base != "https://box.tail.ts.net" || st.Apps[0].Links.Tailscale == nil || !st.Apps[0].Links.Tailscale.Public {
		t.Errorf("status = %+v / %+v", st.Proxy.Sharing, st.Apps)
	}
}

// withMachine makes this machine's Tailscale name name for a test.
func withMachine(t *testing.T, name string) {
	t.Helper()
	saved := machineName
	machineName = func() (string, error) { return name, nil }
	tailnetName.at = time.Time{}
	t.Cleanup(func() { machineName = saved; tailnetName.at = time.Time{} })
}

func TestAppLinks_theLinkTspGivesBeforeItShares(t *testing.T) {
	home, _ := isolate(t)
	dir := filepath.Join(home, stateDirName)
	withMachine(t, "box.tail.ts.net")
	routes := []localRoute{
		{Name: "web", Port: 3000, Slug: "web"},
		{Name: "admin", Port: 3100, Slug: "admin", Share: "private"},
		{Name: "secret", Port: 3200, Slug: "secret", Share: "off"},
		{Name: "far", Port: 9000, Slug: "far"},
		{Name: "unscanned", Port: 3300},
	}
	links, _, sharing := appLinks(dir, routes)
	if sharing {
		t.Fatal("sharing with no share running")
	}
	if l := links[3000].Tailscale; l == nil || l.URL != "https://box.tail.ts.net/web/" || !l.Public || l.Shared {
		t.Errorf("web = %+v, want its future public link", l)
	}
	if l := links[3100].Tailscale; l == nil || l.Public {
		t.Errorf("a private project's link is the tailnet's: %+v", l)
	}
	for _, port := range []int{3200, 9000, 3300} {
		if l, ok := links[port]; ok {
			t.Errorf("port %d has a link it would not get: %+v", port, l)
		}
	}

	withMachine(t, "")
	if links, _, _ := appLinks(dir, routes); len(links) != 0 {
		t.Errorf("no Tailscale, yet links: %+v", links)
	}
}

func mustLinks(t *testing.T, dir string) map[int]appLinkSet {
	t.Helper()
	links, _, _ := appLinks(dir, nil)
	return links
}
