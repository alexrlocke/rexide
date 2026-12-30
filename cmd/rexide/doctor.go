package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/alexrlocke/rexide/internal/server"
)

// check is one line of the doctor report.
type check struct {
	Name   string `json:"name"`
	Status string `json:"status"` // ok, info, warn or fail
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"`
}

// doctor checks the setup and explains how to fix any problems it finds.
func doctor(ctx context.Context, w io.Writer, args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	asJSON := fs.Bool("json", false, "print the checks as JSON")
	cfg := fs.String("config", configPath(), "Rex's config file")
	rexFlag := fs.String("rex", "", "the rex CLI (default: the Rex this runs under)")
	fs.Parse(args)
	var checks []check
	add := func(name, status, detail, fix string) {
		checks = append(checks, check{name, status, detail, fix})
	}

	add("rexide", "ok", server.Version, "")

	// Check that the server is running, or that it can be started.
	dir := server.RuntimeDir()
	sock := server.SocketPath(dir)
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, err := dial(cctx, true)
	if err != nil {
		add("server", "fail", err.Error(), "run rexide serve --debug to see why it can't start")
	} else {
		var h struct {
			Version string `json:"version"`
			PID     int    `json:"pid"`
			Rg      string `json:"rg"`
			Bat     string `json:"bat"`
		}
		err := c.Call(ctx, "hello", nil, &h)
		c.Close()
		switch {
		case err != nil:
			add("server", "fail", err.Error(), "rexide serve --replace")
		case h.Version != server.Version:
			add("server", "warn", fmt.Sprintf("pid %d runs %s, this is %s", h.PID, h.Version, server.Version), "the picker restarts it when it opens; or rexide serve --replace")
		default:
			add("server", "ok", fmt.Sprintf("pid %d at %s", h.PID, sock), "")
		}
		if err == nil {
			checks = append(checks,
				checkTool("rg", h.Rg, "files use find, grep uses grep -r (slower, no .gitignore)", "ripgrep"),
				checkTool("bat", h.Bat, "previews are plain text", "bat"))
		}
	}

	// Check the Rex config.
	data, err := os.ReadFile(*cfg)
	switch {
	case err != nil:
		add("config", "fail", err.Error(), "rexide setup")
	case strings.Contains(string(data), `require("rexide.picker")`):
		add("config", "ok", *cfg+" sets up rexide.picker", "")
	case strings.Contains(string(data), beginMarker):
		add("config", "warn", *cfg+" has a rexide block, but not the picker's (an older rexide?)", "rexide setup (it replaces the block)")
	default:
		add("config", "fail", *cfg+" doesn't set up rexide", "rexide setup")
	}

	// Report which adapter the config picks for this block.
	if block := os.Getenv("REX_BLOCK"); block == "" {
		add("block", "warn", "not in a Rex block: run doctor in one to check its adapter", "")
	} else {
		rex := *rexFlag
		if rex == "" {
			rex = rexBinary()
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		out, err := exec.CommandContext(cctx, rex, "do", "rexide_picker_adapter", "-b", block).Output()
		cancel()
		var p struct {
			Adapter string `json:"adapter"`
			Hint    string `json:"hint"`
			Version string `json:"version"`
		}
		if err != nil || json.Unmarshal(out, &p) != nil {
			add("block", "fail", "Rex has no rexide_picker_adapter action: the config isn't loaded, or is an older rexide's", "rexide setup, then rex config reload")
		} else {
			add("block", "ok", fmt.Sprintf("%s adapter: Enter does %s", p.Adapter, p.Hint), "")
			// An app registered for the block takes Enter before the adapter
			// does.
			if c, err := dial(ctx, false); err == nil {
				var r *server.Receiver
				c.Call(ctx, "receiver.find", map[string]any{"block": block}, &r)
				c.Close()
				if r != nil {
					name := r.Name
					if name == "" {
						name = r.Kind
					}
					add("receiver", "ok", name+" is registered for this block: Enter opens there", "")
				}
			}
			if p.Version != server.Version {
				add("lua", "warn", "the config loads rexide Lua "+p.Version+", this is "+server.Version, "rexide setup, then rex config reload")
			}
		}
	}

	if *asJSON {
		return writeJSON(w, checks)
	}
	failed := false
	for _, ch := range checks {
		mark := map[string]string{"ok": "✓", "info": "·", "warn": "!", "fail": "✗"}[ch.Status]
		fmt.Fprintf(w, "%s %-8s %s\n", mark, ch.Name, ch.Detail)
		if ch.Fix != "" && ch.Status != "ok" {
			fmt.Fprintf(w, "  %-8s → %s\n", "", ch.Fix)
		}
		failed = failed || ch.Status == "fail"
	}
	if failed {
		return exitCode(1)
	}
	return nil
}

// checkTool returns the doctor's check of rg or bat. The found argument is the
// path that the server uses, or "" if it found none. The without argument says
// what happens without the tool, and pkg is the package to install.
func checkTool(name, found, without, pkg string) check {
	if found != "" {
		return check{name, "ok", found, ""}
	}
	// The user's shell may have a PATH that the server doesn't.
	if p, err := exec.LookPath(name); err == nil {
		return check{name, "warn", fmt.Sprintf("the server can't find %s: %s", p, without),
			fmt.Sprintf("add %s = %q to pick.setup, then rex config reload and rex do rexide_picker_start replace=true", name, p)}
	}
	return check{name, "warn", "not found: " + without, "install " + pkg}
}
