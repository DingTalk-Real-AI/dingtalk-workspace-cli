//go:build !windows

package main

import (
	"golang.org/x/sys/unix"
	"os"
)

func openFDCount() int {
	if entries, err := os.ReadDir("/proc/self/fd"); err == nil {
		return len(entries)
	}
	var limit unix.Rlimit
	if unix.Getrlimit(unix.RLIMIT_NOFILE, &limit) != nil {
		return -1
	}
	count := 0
	for fd := uint64(0); fd < limit.Cur; fd++ {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err == nil {
			count++
		}
	}
	return count
}
