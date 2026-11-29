//go:build !windows

package core

import (
	"strconv"
	"testing"
)

// Two processes can hold one port, one per loopback family (two Vite HMR
// servers on 4206): each app is dialled at the address it listens on.
func TestParseLsofListeners_keepsEachListenersFamily(t *testing.T) {
	out := "p10\ncnode\nn[::1]:4206\nn[::1]:4620\np20\ncnode\nn127.0.0.1:4206\nn127.0.0.1:4423\np30\ncnode\nn*:4100\np40\ncnode\nn[::1]:4300\nn127.0.0.1:4300\n"
	got := map[string]string{}
	for _, l := range parseLsofListeners(out, portRange{3000, 6000}) {
		got[l.Comm+":"+strconv.Itoa(l.PID)+":"+strconv.Itoa(l.Port)] = l.Host
	}
	want := map[string]string{
		"node:10:4206": "::1", "node:10:4620": "::1",
		"node:20:4206": "127.0.0.1", "node:20:4423": "127.0.0.1",
		"node:30:4100": "127.0.0.1",
		"node:40:4300": "127.0.0.1", // on both: IPv4
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: host %q, want %q", k, got[k], v)
		}
	}
	if h := (target{host: "::1", port: 4610}).dialHost(); h != "[::1]:4610" {
		t.Errorf("dialHost = %q", h)
	}
}
