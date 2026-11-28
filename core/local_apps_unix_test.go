//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestLocalStatusAndPlanStop_theDesktopAppsView(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	cmd, port := startListener(t, false)
	reg := newLocalRegistry(filepath.Join(home, stateDirName, "routes"))
	if err := os.MkdirAll(reg.dir, 0o755); err != nil {
		t.Fatal(err)
	}
	running(t, reg, localRoute{Name: "web", Port: port, PID: cmd.Process.Pid, Dir: "/src/web"})

	var m ProcessMeter
	st := LocalStatus(&m)
	if st.Proxy.Running || len(st.Notes) == 0 || !strings.Contains(st.Notes[0], "tsp service install") {
		t.Errorf("no proxy runs here, so the notes say how to start one: %+v", st)
	}
	if len(st.Apps) != 1 {
		t.Fatalf("apps = %+v", st.Apps)
	}
	app := st.Apps[0]
	if app.Name != "web" || app.URL != "https://web.localhost" || app.Source != sourceRun || app.Local() != "http://127.0.0.1:"+strconv.Itoa(port) || app.Exited {
		t.Errorf("app = %+v", app)
	}
	if app.Stats == nil || app.Stats.Procs < 1 || app.Stats.MemoryMB <= 0 || app.Stats.UpText() == "" {
		t.Errorf("stats = %+v", app.Stats)
	}

	if _, err := PlanStop("nope", 0); err == nil || !strings.Contains(err.Error(), "running: web") {
		t.Errorf("an unknown name names what runs: %v", err)
	}
	if _, err := PlanStop("", os.Getpid()); err == nil {
		t.Error("planned to stop the app itself")
	}
	plan, err := PlanStop(strconv.Itoa(port), 0)
	if err != nil {
		t.Fatal(err)
	}
	if plan.What != "https://web.localhost" || plan.PID != cmd.Process.Pid || plan.Graceful != "kill -TERM "+strconv.Itoa(plan.PID) || !strings.HasPrefix(plan.Force, "kill -KILL ") {
		t.Errorf("plan = %+v", plan)
	}
	if res := plan.Run(false); !res.Stopped {
		t.Fatalf("stop: %+v", res)
	}
	deadline := time.Now().Add(2 * time.Second)
	for pidRunning(cmd.Process.Pid) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if pidRunning(cmd.Process.Pid) {
		t.Error("the app still runs")
	}
}
