package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/alexrlocke/rexide/internal/picker"
	"github.com/alexrlocke/rexide/internal/server"
)

func writeJSON(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(b))
	return err
}

// token returns a random name that ties a picker to the command waiting on it.
func token() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// pickFlags holds the flags of the pick command.
type pickFlags struct {
	fs      *flag.FlagSet
	block   *string
	sess    *string
	root    *string
	query   *string
	preview *string
	rex     *string
}

func newPickFlags(name string) *pickFlags {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	return &pickFlags{
		fs:      fs,
		block:   fs.String("b", os.Getenv("REX_BLOCK"), "the Rex block to open the picker over (default $REX_BLOCK)"),
		sess:    fs.String("s", os.Getenv("REX_SESSION"), "the Rex session (default: the block's)"),
		root:    fs.String("root", "", "where to list files and search (default: the block's working directory)"),
		query:   fs.String("query", "", "the starting query"),
		preview: fs.String("preview", "", "where to show the preview: right, bottom, left, top or off (default: as in the config)"),
		rex:     fs.String("rex", "", "the rex CLI (default: the Rex this runs under)"),
	}
}

// show asks Rex to open source over the block. The token ties the picker to
// this command.
func (p *pickFlags) show(ctx context.Context, source, tok string, printResult bool) error {
	if *p.block == "" {
		return errors.New("not in a Rex block: $REX_BLOCK isn't set (or pass -b)")
	}
	rex := *p.rex
	if rex == "" {
		rex = rexBinary()
	}
	args := map[string]any{"source": source, "token": tok, "print": printResult}
	if *p.root != "" {
		args["root"] = expand(*p.root)
	}
	if *p.query != "" {
		args["query"] = *p.query
	}
	switch *p.preview {
	case "":
	case "off":
		args["layout"] = map[string]any{"preview": false}
	default:
		args["layout"] = map[string]any{"preview": *p.preview}
	}
	b, _ := json.Marshal(args)
	argv := []string{"do", "rexide_pick", "-b", *p.block, "--args", string(b)}
	if *p.sess != "" {
		argv = append(argv, "-s", *p.sess)
	}
	cmd := exec.CommandContext(ctx, rex, argv...)
	cmd.Stdin = nil
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s do rexide_pick: %v: %s", rex, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// pick opens a picker and prints each chosen item on its own line. Files are
// printed as paths, relative to the current directory when they are inside it.
// Other items are printed as text.
func pick(ctx context.Context, args []string) error {
	p := newPickFlags("pick")
	as := p.fs.String("as", "item", "for stdin: what each line is: item, file, grep or jsonl")
	title := p.fs.String("title", "", "the picker's title")
	asJSON := p.fs.Bool("json", false, "print the result as JSON")
	var source string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") || len(args) > 0 && args[0] == "-" {
		source, args = args[0], args[1:]
	}
	p.fs.Parse(args)
	if source == "" {
		source = p.fs.Arg(0)
	}
	if source == "" {
		return errors.New("usage: rexide pick SOURCE (files, grep, ...) or rexide pick - < lines")
	}
	c, err := dial(ctx, true)
	if err != nil {
		return err
	}
	defer c.Close()
	tok := token()
	if source == "-" {
		items := picker.ReadItems(os.Stdin, *as)
		spec := map[string]any{"source": "items", "items": items, "title": *title}
		if *as == "file" || *as == "grep" {
			cwd, _ := os.Getwd()
			spec["root"] = cwd
		}
		if err := c.Call(ctx, "picker.stage", map[string]any{"token": tok, "spec": spec}, nil); err != nil {
			return err
		}
		source = "select"
	}
	if err := p.show(ctx, source, tok, true); err != nil {
		return err
	}
	var res server.Result
	if err := c.Call(ctx, "picker.wait", map[string]any{"token": tok}, &res); err != nil {
		return err
	}
	if res.Cancelled || len(res.Items) == 0 {
		return exitCode(130)
	}
	if *asJSON {
		return writeJSON(os.Stdout, res)
	}
	cwd, _ := os.Getwd()
	for _, it := range res.Items {
		fmt.Println(display(it, res.Root, cwd))
	}
	return nil
}

// display returns the text that pick prints for an item.
func display(it picker.Item, root, cwd string) string {
	if it.Path == "" {
		return it.Text
	}
	abs := it.Abs(root)
	if rel, err := filepath.Rel(cwd, abs); err == nil && !strings.HasPrefix(rel, "..") {
		abs = rel
	}
	if it.Kind == picker.KindMatch && it.Line > 0 {
		return fmt.Sprintf("%s:%d", abs, it.Line)
	}
	return abs
}
