package core

import (
	"context"
	"net"
	"strconv"
	"testing"
)

// A dev server bound to "localhost" can listen on [::1] only (Vite --host
// localhost): the proxies reach it although they ask for 127.0.0.1.
func TestDialLoopback_fallsBackToIPv6(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip("no IPv6 loopback here:", err)
	}
	defer ln.Close()
	go func() {
		if c, err := ln.Accept(); err == nil {
			_ = c.Close()
		}
	}()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	c, err := dialLoopback(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		t.Fatalf("127.0.0.1:%s with the app on [::1]: %v", port, err)
	}
	_ = c.Close()
	if got := (target{host: "::1", port: 4610}).dialHost(); got != "[::1]:4610" {
		t.Errorf("dialHost = %q", got)
	}
}
