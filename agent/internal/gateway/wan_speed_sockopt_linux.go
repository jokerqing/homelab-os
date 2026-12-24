//go:build linux

package gateway

import "syscall"

func wanDialerControl(dscp int) func(network, address string, c syscall.RawConn) error {
	if dscp <= 0 {
		return nil
	}
	tos := (dscp & 0x3f) << 2
	return func(network, _ string, c syscall.RawConn) error {
		var sockErr error
		if err := c.Control(func(fd uintptr) {
			if network == "tcp6" || network == "udp6" {
				return
			}
			sockErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS, tos)
		}); err != nil {
			return err
		}
		return sockErr
	}
}
