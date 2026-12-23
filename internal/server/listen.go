package server

import (
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// Listen never removes a regular file, symlink, live socket, or replaced inode.
func Listen(address string) (net.Listener, func(), error) {
	if !strings.HasPrefix(address, "unix://") {
		listener, err := net.Listen("tcp", address)
		return listener, func() {}, err
	}
	if runtime.GOOS == "windows" {
		return nil, nil, fmt.Errorf("unix sockets are unavailable on Windows; use TCP")
	}
	path := strings.TrimPrefix(address, "unix://")
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, nil, fmt.Errorf("refusing to replace non-socket")
		}
		conn, dialErr := net.DialTimeout("unix", path, 100*time.Millisecond)
		if dialErr == nil {
			conn.Close()
			return nil, nil, fmt.Errorf("socket is already active")
		}
		if !errors.Is(dialErr, syscall.ECONNREFUSED) && !os.IsNotExist(dialErr) {
			return nil, nil, fmt.Errorf("cannot establish stale socket ownership")
		}
		current, err := os.Lstat(path)
		if err != nil || !os.SameFile(info, current) {
			return nil, nil, fmt.Errorf("socket changed during startup")
		}
		if err := os.Remove(path); err != nil {
			return nil, nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, nil, err
	}
	listener.SetUnlinkOnClose(false)
	info, err := os.Lstat(path)
	if err != nil {
		listener.Close()
		return nil, nil, err
	}
	cleanup := func() {
		if current, err := os.Lstat(path); err == nil && os.SameFile(info, current) {
			_ = os.Remove(path)
		}
	}
	if err := os.Chmod(path, 0600); err != nil {
		listener.Close()
		cleanup()
		return nil, nil, err
	}
	return listener, cleanup, nil
}
