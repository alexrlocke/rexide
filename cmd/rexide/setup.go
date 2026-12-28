package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// These markers surround the block that setup writes in Rex's init.lua. Setup
// replaces the text between them and leaves the rest of the file alone.
const (
	beginMarker = "-- >>> rexide"
	endMarker   = "-- <<< rexide"
)

// configPath returns the path of Rex's config file.
func configPath() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "rex", "init.lua")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "rex", "init.lua")
}

// install finds this binary and the Lua files that belong to it. A Nix build
// has them in ../share/rexide/lua, and a checkout has them in ./lua next to
// the binary.
func install() (bin, lua string, err error) {
	bin = invokedPath()
	if bin == "" {
		if bin, err = os.Executable(); err != nil {
			return "", "", err
		}
	}
	// The Nix wrapper adds rg and bat to PATH and then runs .rexide-wrapped.
	// Return the wrapper, so that the config uses it too.
	if base := filepath.Base(bin); strings.HasPrefix(base, ".") && strings.HasSuffix(base, "-wrapped") {
		bin = filepath.Join(filepath.Dir(bin), strings.TrimSuffix(strings.TrimPrefix(base, "."), "-wrapped"))
	}
	dir := filepath.Dir(bin)
	for _, d := range []string{filepath.Join(dir, "..", "share", "rexide", "lua"), filepath.Join(dir, "lua")} {
		if _, err := os.Stat(filepath.Join(d, "rexide", "picker", "init.lua")); err == nil {
			return bin, filepath.Clean(d), nil
		}
	}
	return bin, "", errors.New("can't find rexide's Lua files beside " + bin + ": pass --lua DIR")
}

// configBlock returns the text that setup writes into init.lua.
func configBlock(bin, lua string) string {
	return fmt.Sprintf(`%s (written by rexide setup, which replaces only this block)
do
	local lua = %q
	package.path = lua .. "/?.lua;" .. lua .. "/?/init.lua;" .. package.path
	-- ctrl+alt+f files, ctrl+alt+g grep, ctrl+alt+b buffers, ctrl+alt+c
	-- changed files, ctrl+alt+r resume. Options: see
	-- rexide's README, or the comment on setup in rexide/picker/init.lua.
	require("rexide.picker").setup({ bin = %q })
end
%s
`, beginMarker, lua, bin, endMarker)
}

// replaceBlock replaces the marked block in config with block. If config has
// no marked block, replaceBlock adds one at the end.
func replaceBlock(config, block string) (string, error) {
	i := strings.Index(config, beginMarker)
	if i < 0 {
		if config != "" && !strings.HasSuffix(config, "\n") {
			config += "\n"
		}
		if config != "" {
			config += "\n"
		}
		return config + block, nil
	}
	j := strings.Index(config[i:], endMarker)
	if j < 0 {
		return "", fmt.Errorf("the config has %q but no %q after it: fix the markers, or remove them", beginMarker, endMarker)
	}
	end := i + j + len(endMarker)
	if end < len(config) && config[end] == '\n' {
		end++
	}
	return config[:i] + block + config[end:], nil
}

// setup writes the rexide block into Rex's config file, or prints it.
func setup(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	cfg := fs.String("config", configPath(), "Rex's config file")
	lua := fs.String("lua", "", "rexide's Lua directory (default: found beside this binary)")
	bin := fs.String("bin", "", "the rexide binary the config runs (default: this one)")
	printOnly := fs.Bool("print", false, "print the config block instead of writing it")
	fs.Parse(args)
	b, l, err := install()
	if *bin != "" {
		b = expand(*bin)
	}
	if *lua != "" {
		l, err = expand(*lua), nil
	}
	if err != nil {
		return err
	}
	block := configBlock(b, l)
	if *printOnly {
		fmt.Fprint(w, block)
		return nil
	}
	old, err := os.ReadFile(*cfg)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	next, err := replaceBlock(string(old), block)
	if err != nil {
		return err
	}
	if next == string(old) {
		fmt.Fprintf(w, "%s already has this setup\n", *cfg)
		return nil
	}
	if len(old) > 0 {
		if err := os.WriteFile(*cfg+".bak", old, 0o600); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(*cfg), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(*cfg, []byte(next), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(w, "wrote the rexide block in %s", *cfg)
	if len(old) > 0 {
		fmt.Fprintf(w, " (the old file is %s.bak)", *cfg)
	}
	fmt.Fprintln(w, "\nRex reads it on its next start, or now with: rex config reload")
	return nil
}

// invokedPath returns the absolute path this program was run as, without
// resolving symlinks. The bin/rexide link in a Nix profile stays the same
// across upgrades, but the store path it points to does not.
func invokedPath() string {
	arg := os.Args[0]
	if !strings.ContainsRune(arg, '/') {
		p, err := exec.LookPath(arg)
		if err != nil {
			return ""
		}
		arg = p
	}
	p, err := filepath.Abs(arg)
	if err != nil {
		return ""
	}
	return p
}
