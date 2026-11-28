package core

// `dcp restart` and `dcp reload`: the local HTTPS proxy, without sudo.
//
//   dcp restart   a fresh copy of the release serving takes over, as a live update
//                 does: no request is dropped, and a copy that fails to start
//                 leaves the current one serving
//   dcp reload    read config.json again and look for dev servers now
//
// Settings apply by themselves within a second and every scan finds new dev
// servers, so reload is for "now"; restart is for a proxy that misbehaves.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// RestartLocalProxy has the boot service start a fresh copy of the release
// serving, and returns what serves now: "dcp 1.20.0 (pid 123, was 456)".
func RestartLocalProxy() (string, error) {
	dir, err := stateDir()
	if err != nil {
		return "", err
	}
	st, ok := runningProxy(dir)
	switch {
	case !ok:
		return "", errors.New("the local HTTPS proxy is not running: dcp service install starts it")
	case st.Mode == "standalone":
		return "", errors.New("this proxy runs in a terminal (dcp proxy): stop it with Ctrl-C and start it again")
	}
	resp, err := adminClient(dir, st.PID, 2*time.Minute).Post("http://dcp/restart", "", nil)
	if err != nil {
		return "", fmt.Errorf("the boot service did not answer (%v): dcp doctor", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return "", fmt.Errorf("the boot service's supervisor (dcp %s) is older than dcp restart: `dcp service install` updates it once (it asks for your password), and dcp restart needs no sudo after that", st.Launcher)
	}
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(resp.Body)
		return "", errors.New(strings.TrimSpace(string(msg)))
	}
	now, _ := readProxyState(dir)
	return fmt.Sprintf("dcp %s (pid %d, was %d)", now.Version, now.Worker, st.Worker), nil
}

// ReloadLocalProxy has the proxy read config.json again and look for dev
// servers now; it returns how many it found.
func ReloadLocalProxy() (int, error) {
	dir, err := stateDir()
	if err != nil {
		return 0, err
	}
	st, ok := runningProxy(dir)
	if !ok {
		return 0, errors.New("the local HTTPS proxy is not running: dcp service install starts it")
	}
	resp, err := adminClient(dir, st.Worker, time.Minute).Post("http://dcp/reload", "", nil)
	if err != nil {
		return 0, fmt.Errorf("the proxy did not answer (%v): dcp restart, or dcp doctor", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		return 0, errors.New(strings.TrimSpace(string(msg)))
	}
	var ws watchStatus
	if err := json.NewDecoder(resp.Body).Decode(&ws); err != nil {
		return 0, err
	}
	return len(ws.Routes), nil
}

func cmdRestart(argv []string) int {
	if len(argv) > 0 {
		fmt.Fprintln(os.Stderr, "usage: dcp restart   (restarts the local HTTPS proxy; no sudo, no dropped requests)")
		return 2
	}
	start := time.Now()
	now, err := RestartLocalProxy()
	if err != nil {
		fmt.Fprintln(os.Stderr, "✗ dcp restart:", err)
		return 1
	}
	fmt.Printf("✓ restarted the local HTTPS proxy in %s: %s now serves\n", time.Since(start).Round(10*time.Millisecond), now)
	fmt.Println("  Sharing online restarts with it.")
	if note := boardNote("  Every app with its links: %s"); note != "" {
		fmt.Println(note)
	}
	return 0
}

func cmdReload(argv []string) int {
	if len(argv) > 0 {
		fmt.Fprintln(os.Stderr, "usage: dcp reload   (re-reads config.json and looks for dev servers now)")
		return 2
	}
	n, err := ReloadLocalProxy()
	if err != nil {
		fmt.Fprintln(os.Stderr, "✗ dcp reload:", err)
		return 1
	}
	fmt.Printf("✓ reloaded: settings read again, %s found now (dcp ls lists them%s)\n", plural(n, "dev server"), boardNote(", and %s"))
	return 0
}

// plural is "1 dev server", "3 dev servers".
func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}
