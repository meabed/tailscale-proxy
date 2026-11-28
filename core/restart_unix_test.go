//go:build !windows

package core

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRestartAndReload_noSudoNoGap(t *testing.T) {
	unixOnly(t)
	isolate(t)
	home := shortHome(t)
	fastSupervision(t)
	withVersion(t, "1.14.0")
	dir := filepath.Join(home, ".tsp")
	if err := os.MkdirAll(binDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := RestartLocalProxy(); err == nil || !strings.Contains(err.Error(), "tsp service install") {
		t.Errorf("nothing runs: %v", err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	installSelf(t, dir, "1.14.0")
	runSupervisorFor(t, dir, ln)
	first := waitState(t, dir, "the worker", func(st proxyState) bool { return st.Mode == "worker" })

	now, err := RestartLocalProxy()
	if err != nil {
		t.Fatal(err)
	}
	st, _ := runningProxy(dir)
	if st.Worker == first.Worker || st.Mode != "worker" || st.Version != "1.14.0" || st.Rollbacks != 0 || !strings.Contains(now, "was "+strconv.Itoa(first.Worker)) {
		t.Errorf("after restart: %q, proxy.json = %+v (first worker %d)", now, st, first.Worker)
	}
	if code := cmdRestart([]string{"x"}); code != 2 {
		t.Errorf("restart with an argument = %d, want 2", code)
	}

	if _, err := ReloadLocalProxy(); err != nil {
		t.Errorf("reload: %v", err)
	}
}
