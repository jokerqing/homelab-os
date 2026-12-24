//go:build !linux

package gateway

import "syscall"

func wanDialerControl(_ int) func(network, address string, c syscall.RawConn) error {
	return nil
}
