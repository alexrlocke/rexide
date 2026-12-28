package main

import (
	"fmt"
	"os"
	"strings"
)

// procInfo returns the executable and parent of pid, read from /proc.
func procInfo(pid int) (exe string, ppid int, ok bool) {
	exe, _ = os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", 0, false
	}
	// The parent PID is the fourth field. The second field is the process name
	// in parentheses, which may contain spaces, so parse from the last ")".
	i := strings.LastIndexByte(string(stat), ')')
	if i < 0 {
		return "", 0, false
	}
	f := strings.Fields(string(stat[i+1:]))
	if len(f) < 2 {
		return "", 0, false
	}
	if _, err := fmt.Sscan(f[1], &ppid); err != nil {
		return "", 0, false
	}
	return exe, ppid, true
}
