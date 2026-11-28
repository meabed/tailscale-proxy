//go:build !windows

package core

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeCloudflared writes a script that stands in for cloudflared.
func fakeCloudflared(t *testing.T, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "cloudflared")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func setGrace(t *testing.T, grace, shaken time.Duration) {
	t.Helper()
	oldGrace, oldShaken := connectorGrace, connectorShaken
	connectorGrace, connectorShaken = grace, shaken
	t.Cleanup(func() { connectorGrace, connectorShaken = oldGrace, oldShaken })
}

func TestConnectorGraceFor(t *testing.T) {
	cases := []struct {
		restarts int
		shaken   bool
		want     time.Duration
	}{
		{0, false, 90 * time.Second},
		{0, true, 20 * time.Second}, // just after sleep or a network change
		{1, true, 3 * time.Minute},  // a restart that did not help: back to the full grace, doubled
		{2, false, 6 * time.Minute},
		{3, false, 10 * time.Minute}, // capped
		{20, false, 10 * time.Minute},
	}
	for _, tc := range cases {
		if got := connectorGraceFor(tc.restarts, tc.shaken); got != tc.want {
			t.Errorf("connectorGraceFor(%d, %v) = %s, want %s", tc.restarts, tc.shaken, got, tc.want)
		}
	}
}

func TestWatchNetworkSeesSleepAndNewAddresses(t *testing.T) {
	addr := "192.168.1.20/24"
	old := networkKey
	networkKey = func() string { return addr }
	t.Cleanup(func() { networkKey = old })

	c := &cloudflareShare{}
	c.watchNetwork() // the first look learns the network
	if !c.shaken.IsZero() {
		t.Fatalf("the first look is no change, got %q", c.shakenBy)
	}
	c.watchNetwork()
	if !c.shaken.IsZero() {
		t.Fatalf("nothing changed, got %q", c.shakenBy)
	}

	addr = "10.0.0.7/24" // another Wi-Fi
	c.restarts = 3
	c.watchNetwork()
	if c.shakenBy != "network changed" || c.restarts != 0 {
		t.Fatalf("a new address: got %q, restarts %d; want network changed, 0", c.shakenBy, c.restarts)
	}

	c.lookedAt = time.Now().Add(-2 * wakeGap) // the last look was long ago: the machine slept
	c.watchNetwork()
	if c.shakenBy != "woke from sleep" {
		t.Fatalf("a long gap: got %q, want woke from sleep", c.shakenBy)
	}
}

func TestWatchdogRestartsConnectorWithoutConnection(t *testing.T) {
	setGrace(t, 50*time.Millisecond, 20*time.Millisecond)
	bin := fakeCloudflared(t, "exec sleep 30") // runs, never connects
	dir := t.TempDir()

	c := &cloudflareShare{}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.runConnector(dir, bin); err != nil {
		t.Fatal(err)
	}
	first := c.connector.Process.Pid
	c.watchConnector() // not connected: the grace starts
	if c.connector == nil {
		t.Fatal("restarted before its grace")
	}
	time.Sleep(80 * time.Millisecond)
	c.watchConnector()
	if c.connector != nil || c.restarts != 1 || !strings.HasPrefix(c.lastStart, "no connection for") {
		t.Fatalf("after its grace: connector %v, restarts %d, reason %q; want stopped, 1, no connection for …", c.connector, c.restarts, c.lastStart)
	}
	if err := c.runConnector(dir, bin); err != nil { // the next look starts it again
		t.Fatal(err)
	}
	if c.connector.Process.Pid == first {
		t.Fatal("the same process after a restart")
	}
	c.stopConnector()
}

func TestWatchdogLeavesConnectedConnector(t *testing.T) {
	setGrace(t, 20*time.Millisecond, 10*time.Millisecond)
	ready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":200,"readyConnections":4,"connectorId":"c1"}`))
	}))
	defer ready.Close()
	bin := fakeCloudflared(t, "exec sleep 30")

	c := &cloudflareShare{}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.runConnector(t.TempDir(), bin); err != nil {
		t.Fatal(err)
	}
	c.unready, c.restarts = time.Now().Add(-time.Hour), 2 // it had been down, then reconnected
	c.metrics = strings.TrimPrefix(ready.URL, "http://")
	time.Sleep(40 * time.Millisecond)
	c.checkHeartbeat()
	c.watchConnector()
	if c.connector == nil || !c.beat.Ready || c.beat.Connections != 4 || !c.unready.IsZero() || c.restarts != 0 {
		t.Fatalf("connected: connector %v, beat %+v, unready %v, restarts %d; want running, ready with 4, reset", c.connector, c.beat, c.unready, c.restarts)
	}
	c.stopConnector()
}

func TestConnectorThatExitsAtOnceBacksOff(t *testing.T) {
	bin := fakeCloudflared(t, "exit 1") // a bad token or no network: it exits as it starts
	dir := t.TempDir()

	c := &cloudflareShare{}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.runConnector(dir, bin); err != nil {
		t.Fatal(err)
	}
	exited := c.exited
	c.mu.Unlock()
	<-exited
	c.mu.Lock()

	err := c.runConnector(dir, bin)
	if err == nil || c.crashes != 1 || !strings.Contains(err.Error(), "next try in") {
		t.Fatalf("after a crash: err %v, crashes %d; want a wait before the next try", err, c.crashes)
	}
	if err := c.runConnector(dir, bin); err == nil || c.connector != nil {
		t.Fatalf("started again inside the backoff: err %v", err)
	}
	c.nextStart = time.Now() // the wait is over
	if err := c.runConnector(dir, bin); err != nil || c.connector == nil {
		t.Fatalf("after the backoff: err %v, connector %v; want started", err, c.connector)
	}
}
