// Command rexide is the server and command line for the rexide picker.
//
// Usage:
//
//	rexide serve      run the server (the Rex module starts it for you)
//	rexide pick       pick from a source or from stdin, and print the choice
//	rexide doctor     check the setup and explain what is missing
//	rexide setup      write the Rex config block
//	rexide channel    open a FIFO channel for a Lua block (internal)
//	rexide version    print the version
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/alexrlocke/rexide/internal/proto"
	"github.com/alexrlocke/rexide/internal/server"
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	ctx := context.Background()
	cmd, args := os.Args[1], os.Args[2:]
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "channel":
		err = channel(ctx, os.Stdout, args)
	case "pick":
		err = pick(ctx, args)
	case "doctor":
		err = doctor(ctx, os.Stdout, args)
	case "setup":
		err = setup(terminalInput(), os.Stdout, args)
	case "version", "--version", "-v":
		fmt.Println(server.Version)
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "rexide: unknown command %q\n\n", cmd)
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		var ex exitCode
		if errors.As(err, &ex) {
			os.Exit(int(ex))
		}
		fmt.Fprintln(os.Stderr, "rexide:", err)
		os.Exit(1)
	}
}

// exitCode is an error that ends the program with a status and no message.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

func usage(w io.Writer) {
	fmt.Fprint(w, `rexide: a fast picker for Rex

Usage:
  rexide pick SOURCE [flags]   pick from a source (files, grep, ...) and print the choice
  rexide pick - [flags]        pick from lines on stdin
  rexide doctor                check the setup
  rexide setup [flags]         write the Rex config block
  rexide serve [flags]         run the server (the Rex module starts it on first use)
  rexide version

Run "rexide COMMAND -h" for a command's flags.
`)
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	dir := fs.String("dir", server.RuntimeDir(), "directory for the socket and channels")
	state := fs.String("state", server.StateDir(), "directory for frecency and resume state")
	idle := fs.Duration("idle", 10*time.Minute, "exit after this long with nothing to do (0 never)")
	replace := fs.Bool("replace", false, "stop a server that is already running, and take over")
	rg := fs.String("rg", "", "the rg binary (default: rg on PATH, or in a usual install directory)")
	bat := fs.String("bat", "", "the bat binary (default: bat on PATH, or in a usual install directory)")
	logPath := fs.String("log", "", "write a log to this file (auto: rexide.log in --dir)")
	debug := fs.Bool("debug", false, "log every call")
	fs.Parse(args)
	logger := slog.New(slog.DiscardHandler)
	if *logPath == "auto" {
		if err := os.MkdirAll(*dir, 0o700); err != nil {
			return err
		}
		*logPath = filepath.Join(*dir, "rexide.log")
	}
	if *logPath != "" {
		f, err := os.OpenFile(*logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		level := slog.LevelInfo
		if *debug {
			level = slog.LevelDebug
		}
		logger = slog.New(slog.NewTextHandler(f, &slog.HandlerOptions{Level: level}))
	}
	if *idle == 0 {
		*idle = -1
	}
	// Rex's server often runs without the PATH that the user's shell sets, and
	// this process inherits it. Add the places where rg and bat often are.
	// Homebrew links them beside rexide, whatever its prefix is.
	os.Setenv("PATH", os.Getenv("PATH")+":"+filepath.Dir(invokedPath())+
		os.ExpandEnv(":$HOME/.cargo/bin:/home/linuxbrew/.linuxbrew/bin:/opt/homebrew/bin:/usr/local/bin"))
	s := server.New(server.Options{Dir: *dir, StateDir: *state, Idle: *idle, Rg: *rg, Bat: *bat, Log: logger})
	if err := s.Listen(*replace); err != nil {
		if errors.Is(err, server.ErrRunning) {
			// Another block, or a config reload, already started a server.
			return nil
		}
		return err
	}
	rgPath, batPath := s.Tools()
	logger.Info("serving", "version", server.Version, "socket", server.SocketPath(*dir), "rg", rgPath, "bat", batPath)
	return s.Serve()
}

// dial connects to the server in the runtime directory. If start is true and
// no server answers, dial starts one.
func dial(ctx context.Context, start bool) (*proto.Conn, error) {
	sock := server.SocketPath(server.RuntimeDir())
	nc, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil && start {
		if err := startServer(); err != nil {
			return nil, err
		}
		for range 100 {
			if nc, err = net.DialTimeout("unix", sock, 100*time.Millisecond); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("no rexide server at %s: %w", sock, err)
	}
	c := proto.NewConn(nc, nc, nc)
	go c.Serve(ctx)
	return c, nil
}

// startServer runs "rexide serve" in its own session, so that the server
// outlives this process.
func startServer() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "serve")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// channel asks the server for a FIFO pair and prints the paths as JSON.
func channel(ctx context.Context, w io.Writer, args []string) error {
	name := "lua"
	if len(args) > 0 {
		name = args[0]
	}
	c, err := dial(ctx, false)
	if err != nil {
		return err
	}
	defer c.Close()
	var out map[string]any
	if err := c.Call(ctx, "channel.open", map[string]any{"name": name}, &out); err != nil {
		return err
	}
	return writeJSON(w, out)
}

// rexBinary returns the Rex CLI to run. It prefers $REXIDE_REX, then the rex
// server that this process runs under, then "rex". The rex on PATH may be a
// different version from the server, which is why it comes last.
func rexBinary() string {
	if r := os.Getenv("REXIDE_REX"); r != "" {
		return r
	}
	return rexAncestor(os.Getppid(), procInfo)
}

// rexAncestor walks up the process tree from pid and returns the executable of
// the first process that is rex. The info function returns the executable and
// parent of a process. If no ancestor is rex, rexAncestor returns "rex".
func rexAncestor(pid int, info func(pid int) (exe string, ppid int, ok bool)) string {
	for range 32 {
		if pid <= 1 {
			break
		}
		exe, ppid, ok := info(pid)
		if !ok {
			break
		}
		if filepath.Base(exe) == "rex" {
			return exe
		}
		pid = ppid
	}
	return "rex"
}

// expand replaces a leading ~ in p with the home directory.
func expand(p string) string {
	if strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[2:])
	}
	return p
}
