package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCmdRoutes(t *testing.T) {
	home, _ := isolate(t)
	if code := cmdRoutes(nil); code != 0 {
		t.Errorf("empty = %d", code)
	}
	if code := cmdRoutes([]string{"--json"}); code != 0 {
		t.Errorf("empty --json = %d", code)
	}
	reg := newLocalRegistry(filepath.Join(home, ".tsp", "routes"))
	if err := os.MkdirAll(reg.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	running(t, reg, localRoute{Name: "api", Port: 4001, PID: os.Getpid(), Dir: "/src/api"})
	if code := cmdRoutes(nil); code != 0 {
		t.Errorf("text = %d", code)
	}
	if code := cmdRoutes([]string{"--json"}); code != 0 {
		t.Errorf("--json = %d", code)
	}
	if out := captureStdout(t, func() { cmdRoutes(nil) }); !strings.Contains(out, "Not shared online") {
		t.Errorf("text without a share:\n%s", out)
	}
	publishOnline(ModeServe, "https://box.tail.ts.net", map[string]Service{"api": {Slug: "api", Port: 4001}})
	if out := captureStdout(t, func() { cmdRoutes(nil) }); !strings.Contains(out, "online: https://box.tail.ts.net/api/ (tailnet only)") {
		t.Errorf("text has no Tailscale link:\n%s", out)
	}
	if out := captureStdout(t, func() { cmdRoutes([]string{"--json"}) }); !strings.Contains(out, `"url": "https://box.tail.ts.net/api/"`) {
		t.Errorf("--json has no Tailscale link:\n%s", out)
	}
	if code := cmdRoutes([]string{"--bogus"}); code != 2 {
		t.Errorf("bad flag = %d, want 2", code)
	}
}
