package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnline_publishReadAndUnpublish(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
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
	links, st, ok := onlineLinks(dir)
	if !ok || st.Mode != "funnel" || st.PID != os.Getpid() || len(st.Apps) != 3 {
		t.Fatalf("online = %+v, %v", st, ok)
	}
	if l := links[3000]; l.URL != "https://box.tail.ts.net/web/" || !l.Public {
		t.Errorf("port 3000 = %+v, want the shortest slug, public", l)
	}
	if l := links[3100]; l.URL != "https://box.tail.ts.net/admin/" || l.Public {
		t.Errorf("a private project is the tailnet's only: %+v", l)
	}

	publishOnline(ModeServe, "https://box.tail.ts.net", snap)
	if links, _, _ := onlineLinks(dir); links[3000].Public {
		t.Error("Serve made a public link")
	}

	unpublishOnline()
	if _, err := os.Stat(onlinePath(dir)); !os.IsNotExist(err) {
		t.Errorf("online.json left after the share stopped: %v", err)
	}
}

func TestOnline_aCrashedShareIsNone(t *testing.T) {
	dir := t.TempDir()
	b, _ := json.Marshal(onlineState{PID: 1 << 22, Mode: "funnel", Base: "https://x", Apps: []onlineApp{{Slug: "web", Port: 3000, URL: "https://x/web/"}}})
	if err := os.WriteFile(onlinePath(dir), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := onlineLinks(dir); ok {
		t.Error("a share whose process is gone still counts")
	}
}

func TestDashboard_showsEachAppsTailscaleLink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, stateDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := testRegistry(t)
	running(t, reg, localRoute{Name: "api", Port: 4200, PID: 42, Dir: "/src/api"})
	h := newLocalHandler(dir, reg, nil, newProxyMetrics(), everyOption)
	if html := get(h, "tsp.localhost", "/", "text/html").Body.String(); !strings.Contains(html, "not shared") {
		t.Error("the dashboard does not say nothing is shared")
	}

	publishOnline(ModeFunnel, "https://box.tail.ts.net", map[string]Service{"api": {Slug: "api", Port: 4200, PID: 42}})
	html := get(h, "tsp.localhost", "/", "text/html").Body.String()
	if !strings.Contains(html, `href="https://box.tail.ts.net/api/"`) || !strings.Contains(html, "Funnel: a public link") {
		t.Errorf("no Tailscale link on the dashboard:\n%s", html)
	}
	var st dashboardStatus
	if err := json.Unmarshal(get(h, "tsp.localhost", "/api/status", "").Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Proxy.Online == nil || st.Proxy.Online.Base != "https://box.tail.ts.net" || st.Apps[0].Online == nil || !st.Apps[0].Online.Public {
		t.Errorf("status = %+v / %+v", st.Proxy.Online, st.Apps)
	}
}
