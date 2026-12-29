package main

import (
	"bufio"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// These markers surround the block that setup writes in Rex's init.lua. Setup
// leaves the rest of the file alone.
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

// claudeCommand is the command that starts Claude Code, written as a Lua table.
// The --prefill flag fills in the prompt without sending it.
const claudeCommand = `{ "claude", "--prefill", "{prompt}" }`

// blockOptions are the values that setup fills in when it writes the config
// block.
type blockOptions struct {
	bin    string // the path of the rexide binary
	lua    string // the directory of rexide's Lua files
	editor string // the command for a new editor, or "" to use $VISUAL or $EDITOR
	agent  string // the command for a new agent as a Lua table, or "" for none
}

// luaFields returns the options that the block passes to the picker's setup
// function. Each one is a Lua table field, such as editor = "nvim".
func (o blockOptions) luaFields() []string {
	fields := []string{fmt.Sprintf("bin = %q", o.bin)}
	if o.editor != "" {
		fields = append(fields, fmt.Sprintf("editor = %q", o.editor))
	}
	if o.agent != "" {
		fields = append(fields, "agent = "+o.agent)
	}
	return fields
}

// configBlock returns the text that setup writes into init.lua.
//
// Setup compares this text with the user's block to find out whether they have
// edited it. If you change the text, the blocks from earlier versions look edited,
// and setup no longer updates them.
func configBlock(o blockOptions) string {
	fields := " " + strings.Join(o.luaFields(), "") + " "
	if o.editor != "" || o.agent != "" {
		fields = "\n\t\t" + strings.Join(o.luaFields(), ",\n\t\t") + ",\n\t"
	}
	return fmt.Sprintf(`%s (written by rexide setup, which replaces only this block)
do
	local lua = %q
	package.path = lua .. "/?.lua;" .. lua .. "/?/init.lua;" .. package.path
	-- ctrl+alt+f files, ctrl+alt+g grep, ctrl+alt+b buffers, ctrl+alt+c
	-- changed files, ctrl+alt+r resume. Options: see
	-- rexide's README, or the comment on setup in rexide/picker/init.lua.
	require("rexide.picker").setup({%s})
end
%s
`, beginMarker, o.lua, fields, endMarker)
}

// valueRE matches a name and its quoted value in a config block, such as
// bin = "/usr/bin/rexide".
var valueRE = regexp.MustCompile(`(\w+) = ("(?:[^"\\]|\\.)*")`)

// parseBlock returns the options that an earlier setup wrote into block. If the
// user has edited the block since then, unedited is false and the options may be
// incomplete.
func parseBlock(block string) (o blockOptions, unedited bool) {
	values := map[string]string{}
	for _, m := range valueRE.FindAllStringSubmatch(block, -1) {
		values[m[1]], _ = strconv.Unquote(m[2])
	}
	o = blockOptions{bin: values["bin"], lua: values["lua"], editor: values["editor"]}
	if strings.Contains(block, claudeCommand) {
		o.agent = claudeCommand
	}
	return o, configBlock(o) == block
}

// splitConfig splits config into the marked block and the text before and after
// it. If config has no marked block, block is empty and before is all of config.
func splitConfig(config string) (before, block, after string, err error) {
	i := strings.Index(config, beginMarker)
	if i < 0 {
		return config, "", "", nil
	}
	j := strings.Index(config[i:], endMarker)
	if j < 0 {
		return "", "", "", fmt.Errorf("the config has %q but no %q after it: fix the markers, or remove them", beginMarker, endMarker)
	}
	end := i + j + len(endMarker)
	return config[:i], config[i:end] + "\n", strings.TrimPrefix(config[end:], "\n"), nil
}

// choice is one of the answers that ask offers.
type choice struct {
	title string // what the user sees
	value string // what ask returns
}

// ask prints a question with numbered choices, and returns the value of the one
// that the user picks. An empty answer picks the first choice, and an invalid one
// makes ask try again. If the input ends without an answer, ask returns "".
func ask(in *bufio.Scanner, w io.Writer, question string, choices []choice) string {
	fmt.Fprintln(w, question)
	for i, c := range choices {
		fmt.Fprintf(w, "  %d. %s\n", i+1, c.title)
	}
	fmt.Fprint(w, "Choose [1]: ")
	for in.Scan() {
		n, err := strconv.Atoi(cmp.Or(strings.TrimSpace(in.Text()), "1"))
		if err == nil && n >= 1 && n <= len(choices) {
			return choices[n-1].value
		}
		fmt.Fprintf(w, "Enter a number from 1 to %d: ", len(choices))
	}
	fmt.Fprintln(w)
	return ""
}

// askAgentAndEditor asks which coding agent and editor Ctrl+Y should open. It
// offers only programs that are installed, and skips a question if there is nothing
// to choose from. The results are values for the fields of blockOptions.
func askAgentAndEditor(r io.Reader, w io.Writer) (agent, editor string) {
	in := bufio.NewScanner(r)
	if _, err := exec.LookPath("claude"); err == nil {
		agent = ask(in, w, "Which coding agent should Ctrl+Y start?", []choice{
			{title: "Claude Code", value: claudeCommand},
			{title: "none"},
		})
	}

	var choices []choice
	defaultEditor := ""
	if command := strings.Fields(cmp.Or(os.Getenv("VISUAL"), os.Getenv("EDITOR"))); len(command) > 0 {
		defaultEditor = filepath.Base(command[0])
		choices = append(choices, choice{title: "your default (" + defaultEditor + ")"})
	}
	// These editors all accept +N to open a file at line N, which rexide uses for
	// grep matches.
	for _, name := range []string{"neorex", "nvim", "vim", "nano"} {
		if _, err := exec.LookPath(name); err == nil && name != defaultEditor {
			choices = append(choices, choice{title: name, value: name})
		}
	}
	if defaultEditor == "" {
		choices = append(choices, choice{title: "none"})
	}
	if len(choices) > 1 {
		editor = ask(in, w, "Which editor should Ctrl+Y open?", choices)
	}
	return agent, editor
}

// terminalInput returns standard input if it is a terminal, and nil otherwise.
func terminalInput() io.Reader {
	if fi, err := os.Stdin.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	return os.Stdin
}

// setup runs "rexide setup", which writes the rexide block into Rex's config file.
//
// What it does depends on the block that is already in the file:
//
//   - If there is none, setup adds one. Unless a flag chooses the agent or the
//     editor, it first asks the user for both on in. If in is nil, it doesn't ask.
//   - If setup wrote the block, it updates the block. It keeps the agent and the
//     editor from last time, unless a flag replaces them.
//   - If the user has edited the block, setup doesn't change it. It returns an
//     error that lists the lines to change, if there are any.
func setup(in io.Reader, w io.Writer, args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	cfg := fs.String("config", configPath(), "Rex's config file")
	lua := fs.String("lua", "", "rexide's Lua directory (default: found beside this binary)")
	bin := fs.String("bin", "", "the rexide binary the config runs (default: this one)")
	agent := fs.String("agent", "", "the coding agent that Ctrl+Y starts (only claude is supported)")
	editor := fs.String("editor", "", "the editor that Ctrl+Y opens, such as nvim (default: $VISUAL or $EDITOR)")
	printOnly := fs.Bool("print", false, "print the config block instead of writing it")
	fs.Parse(args)
	switch *agent {
	case "":
	case "claude":
		*agent = claudeCommand
	default:
		return fmt.Errorf("--agent supports only claude, not %q: to use another agent, set the agent option as docs/editors.md describes", *agent)
	}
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
	o := blockOptions{bin: b, lua: l, editor: *editor, agent: *agent}
	if *printOnly {
		fmt.Fprint(w, configBlock(o))
		return nil
	}
	old, err := os.ReadFile(*cfg)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	before, block, after, err := splitConfig(string(old))
	if err != nil {
		return err
	}
	previous, unedited := parseBlock(block)
	switch {
	case block == "":
		if in != nil && o.agent == "" && o.editor == "" {
			o.agent, o.editor = askAgentAndEditor(in, w)
		}
		// Leave an empty line between the user's config and the block.
		if before != "" {
			before = strings.TrimSuffix(before, "\n") + "\n\n"
		}
	case unedited:
		o.agent = cmp.Or(o.agent, previous.agent)
		o.editor = cmp.Or(o.editor, previous.editor)
	case strings.Contains(block, `require("rexide.picker")`):
		// The user has edited the block. A block without the picker is from an old
		// version of rexide, and is replaced below.
		var missing []string
		if l := fmt.Sprintf("local lua = %q", o.lua); !strings.Contains(block, l) {
			missing = append(missing, l)
		}
		for _, l := range o.luaFields() {
			if !strings.Contains(block, l) {
				missing = append(missing, l+",")
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("you have edited the rexide block in %s, so setup did not change it.\n\nSet these in the block yourself:\n\n\t%s\n\nOr delete the block and run rexide setup again", *cfg, strings.Join(missing, "\n\t"))
		}
		fmt.Fprintf(w, "%s already has this setup\n", *cfg)
		return nil
	}
	next := before + configBlock(o) + after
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
