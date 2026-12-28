package server

import (
	"os"
	"path/filepath"
	"strconv"
)

// RuntimeDir returns the directory that holds the socket and the channels. It
// is $REXIDE_DIR if set, then $XDG_RUNTIME_DIR/rexide, then /tmp/rexide-UID.
//
// The last choice is /tmp and not $TMPDIR because every client, including the
// editor plugins, must find the socket by the same rules. On macOS, $TMPDIR is
// too long for a socket path and can differ between processes.
func RuntimeDir() string {
	if d := os.Getenv("REXIDE_DIR"); d != "" {
		return d
	}
	if x := os.Getenv("XDG_RUNTIME_DIR"); x != "" {
		return filepath.Join(x, "rexide")
	}
	return "/tmp/rexide-" + strconv.Itoa(os.Getuid())
}

// SocketPath returns the path of the server's socket in dir.
func SocketPath(dir string) string { return filepath.Join(dir, "rexide.sock") }

// StateDir returns the directory that holds saved state, such as frecency. It
// is $REXIDE_STATE_DIR if set, then $XDG_STATE_HOME/rexide, then
// ~/.local/state/rexide.
func StateDir() string {
	if d := os.Getenv("REXIDE_STATE_DIR"); d != "" {
		return d
	}
	if x := os.Getenv("XDG_STATE_HOME"); x != "" {
		return filepath.Join(x, "rexide")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "rexide")
}
