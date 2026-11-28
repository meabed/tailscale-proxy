//go:build darwin || linux

package core

import (
	"context"
	"net"
	"runtime"
	"syscall"
)

// listenShared listens on addr with SO_REUSEPORT, so a new worker can listen
// beside the one it takes over from (both serve the same routes meanwhile).
func listenShared(addr string) (net.Listener, error) {
	reusePort := 0xf // linux
	if runtime.GOOS == "darwin" {
		reusePort = 0x200
	}
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var serr error
		if err := c.Control(func(fd uintptr) { serr = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, reusePort, 1) }); err != nil {
			return err
		}
		return serr
	}}
	return lc.Listen(context.Background(), "tcp", addr)
}
