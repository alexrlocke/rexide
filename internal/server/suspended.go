package server

import (
	"os/exec"
	"strconv"
	"strings"
)

// anySuspended reports whether any of the given processes is suspended, for
// example with Ctrl+Z. It returns false if ps isn't available.
func anySuspended(pids []int) bool {
	list := make([]string, len(pids))
	for i, p := range pids {
		list[i] = strconv.Itoa(p)
	}
	// Ignore the error. ps fails if one of the processes has exited, but it
	// still prints the state of the others.
	out, _ := exec.Command("ps", "-o", "stat=", "-p", strings.Join(list, ",")).Output()
	for _, stat := range strings.Fields(string(out)) {
		// The state of a stopped process starts with T.
		if strings.HasPrefix(stat, "T") {
			return true
		}
	}
	return false
}
