//go:build !darwin && !linux

package core

import "net"

// listenShared listens on addr (one process at a time here: there is no supervisor swap).
func listenShared(addr string) (net.Listener, error) { return net.Listen("tcp", addr) }
