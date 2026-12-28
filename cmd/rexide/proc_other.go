//go:build !linux

package main

import (
	"os/exec"
	"strconv"
	"strings"
)

// procInfo returns the executable and parent of pid, as reported by ps. On
// macOS, the comm column of ps is the full path of the executable.
func procInfo(pid int) (exe string, ppid int, ok bool) {
	out, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return "", 0, false
	}
	return parsePS(string(out))
}

// parsePS parses a "PPID COMM" line from ps. The path may contain spaces.
func parsePS(line string) (exe string, ppid int, ok bool) {
	line = strings.TrimSpace(line)
	num, rest, _ := strings.Cut(line, " ")
	ppid, err := strconv.Atoi(num)
	if err != nil {
		return "", 0, false
	}
	return strings.TrimSpace(rest), ppid, true
}
