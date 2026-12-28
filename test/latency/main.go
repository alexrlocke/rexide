// Command latency measures the speed of the rexide server.
//
// These are the targets, on a tree of 55,000 files:
//
//	open to first results   under 30 ms warm, under 80 ms cold
//	key press to rows       under 16 ms at p95
//	cached preview          under 10 ms
//
// It starts "rexide serve" in a temporary directory and talks to it over a
// socket. Drawing in the block takes about 1 ms more. To measure that, create
// the file $REXIDE_DIR/debug and look for "lat draw" in Rex's log.
//
// Usage:
//
//	go run ./test/latency -bin ./result/bin/rexide -root /path/to/nixpkgs
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/alexrlocke/rexide/internal/proto"
)

type page struct {
	Matched int  `json:"matched"`
	Total   int  `json:"total"`
	Loading bool `json:"loading"`
	Partial bool `json:"partial"`
	Micros  int  `json:"us"`
}

func main() {
	bin := flag.String("bin", "rexide", "the rexide binary")
	root := flag.String("root", ".", "the tree to pick files from")
	flag.Parse()
	if err := run(*bin, *root); err != nil {
		fmt.Fprintln(os.Stderr, "latency:", err)
		os.Exit(1)
	}
}

func run(bin, root string) error {
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "rexide-latency")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	srv := exec.Command(bin, "serve", "--dir", filepath.Join(dir, "run"), "--state", filepath.Join(dir, "state"), "--idle", "-1s")
	if err := srv.Start(); err != nil {
		return err
	}
	defer srv.Process.Kill()
	sock := filepath.Join(dir, "run", "rexide.sock")
	var nc net.Conn
	for range 200 {
		if nc, err = net.Dial("unix", sock); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	c := proto.NewConn(nc, nc, nc)
	go c.Serve(ctx)

	// Measure opening a picker. A cold open lists the tree, and a warm open
	// finds the list in the cache.
	open := func() (string, time.Duration, page, error) {
		t0 := time.Now()
		var o struct {
			ID string `json:"id"`
		}
		if err := c.Call(ctx, "picker.open", map[string]any{"spec": map[string]any{"source": "files", "name": "files", "root": root}}, &o); err != nil {
			return "", 0, page{}, err
		}
		// Query as the block does, and wait up to a frame for the list.
		var p page
		for {
			if err := c.Call(ctx, "picker.query", map[string]any{"id": o.ID, "query": "", "limit": 60, "width": 80, "wait": 25}, &p); err != nil {
				return "", 0, page{}, err
			}
			if p.Matched > 0 || !p.Loading {
				break
			}
		}
		return o.ID, time.Since(t0), p, nil
	}
	_, cold, p, err := open()
	if err != nil {
		return err
	}
	fmt.Printf("open, cold: first %d rows in %.1f ms (loading %v)\n", p.Matched, ms(cold), p.Loading)
	// Let the listing finish, then open the picker again.
	for p.Loading {
		time.Sleep(20 * time.Millisecond)
		id, _, q, err := open()
		if err != nil {
			return err
		}
		c.Call(ctx, "picker.close", map[string]any{"id": id}, nil)
		p = q
	}
	var warm []time.Duration
	var id string
	for range 20 {
		var d time.Duration
		if id, d, p, err = open(); err != nil {
			return err
		}
		warm = append(warm, d)
	}
	fmt.Printf("open, warm: %d files; p50 %.1f ms, p95 %.1f ms\n", p.Total, ms(pct(warm, 50)), ms(pct(warm, 95)))

	// Type each query one letter at a time.
	var keys, server []time.Duration
	for _, q := range []string{"pkgs/top-level/all-packages.nix", "nixos/modules/services/web", "default.nix", "lib/strings", "xorg", "readme"} {
		for i := 1; i <= len(q); i++ {
			t0 := time.Now()
			if err := c.Call(ctx, "picker.query", map[string]any{"id": id, "query": q[:i], "limit": 60, "width": 80, "wait": 25}, &p); err != nil {
				return err
			}
			keys = append(keys, time.Since(t0))
			server = append(server, time.Duration(p.Micros)*time.Microsecond)
		}
	}
	fmt.Printf("key → rows: %d keys; p50 %.2f ms, p95 %.2f ms, max %.2f ms\n", len(keys), ms(pct(keys, 50)), ms(pct(keys, 95)), ms(pct(keys, 100)))
	fmt.Printf("  of which in the server: p50 %.2f ms, p95 %.2f ms\n", ms(pct(server, 50)), ms(pct(server, 95)))

	// Request a preview, then request it again from the cache.
	c.Call(ctx, "picker.query", map[string]any{"id": id, "query": "all-packages.nix", "limit": 10, "width": 80}, &p)
	var pv struct {
		Pending bool `json:"pending"`
	}
	prev := func() (time.Duration, error) {
		pv.Pending = false // omitted when false: don't keep the last answer's
		t0 := time.Now()
		err := c.Call(ctx, "picker.preview", map[string]any{"id": id, "pos": 0, "width": 80, "height": 40}, &pv)
		return time.Since(t0), err
	}
	first, err := prev()
	if err != nil {
		return err
	}
	colour := time.Now()
	for pv.Pending {
		if time.Since(colour) > 10*time.Second {
			return fmt.Errorf("the preview was still pending after 10 s")
		}
		time.Sleep(20 * time.Millisecond)
		if _, err := prev(); err != nil {
			return err
		}
	}
	fmt.Printf("preview: coloured by bat %.0f ms after it was asked for\n", ms(time.Since(colour)))
	var cached []time.Duration
	for range 20 {
		d, _ := prev()
		cached = append(cached, d)
	}
	fmt.Printf("preview: first %.1f ms (plain text while bat runs); cached p50 %.2f ms, p95 %.2f ms\n", ms(first), ms(pct(cached, 50)), ms(pct(cached, 95)))

	var st json.RawMessage
	c.Call(ctx, "server.status", nil, &st)
	return nil
}

// ms returns d in milliseconds.
func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// pct returns the given percentile of ds.
func pct(ds []time.Duration, p int) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	i := (len(s)*p + 99) / 100
	return s[max(0, min(i, len(s))-1)]
}
