package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetup(t *testing.T) {
	// block returns the block that setup writes for this agent and editor.
	block := func(editor, agent string) string {
		return configBlock(blockOptions{bin: "/bin/rexide", lua: "/lua", editor: editor, agent: agent})
	}
	edited := strings.Replace(block("", ""), `bin = "/bin/rexide"`, `bin = "/bin/rexide", hidden = true`, 1)
	cases := []struct {
		name   string
		config string
		args   []string
		// input is what the user types. If it is "", standard input isn't a
		// terminal. If it is " ", it is a terminal, but the input has ended.
		input string
		// want is the new config. If it is "", the config must stay the same.
		want    string
		wantErr string
	}{
		{name: "no config: the block", want: block("", "")},
		{name: "other config: the block goes after it", config: "rex.bind(1)", want: "rex.bind(1)\n\n" + block("", "")},
		{name: "flags", args: []string{"--agent", "claude", "--editor", "nvim -p"}, want: block("nvim -p", claudeCommand)},
		{name: "an agent it can't configure", args: []string{"--agent", "codex"}, wantErr: `"codex"`},
		{name: "old paths are replaced, the rest kept",
			config: "before\n" + configBlock(blockOptions{bin: "/old/rexide", lua: "/old"}) + "after\n",
			want:   "before\n" + block("", "") + "after\n"},
		{name: "a block at the very end", config: strings.TrimSuffix(configBlock(blockOptions{bin: "/old", lua: "/old"}), "\n"), want: block("", "")},
		{name: "again: earlier choices stay", config: configBlock(blockOptions{bin: "/old", lua: "/old", editor: "vim", agent: claudeCommand}), want: block("vim", claudeCommand)},
		{name: "again: a flag replaces a choice", config: block("vim", claudeCommand), args: []string{"--editor", "nvim"}, want: block("nvim", claudeCommand)},
		{name: "again: it doesn't ask", config: block("", ""), input: "1\n1\n"},
		{name: "an edited block: left alone", config: edited},
		{name: "an edited block: says what to add", config: edited, args: []string{"--agent", "claude"},
			wantErr: "\n\n\tagent = { \"claude\", \"--prefill\", \"{prompt}\" },\n\n"},
		{name: "a block without the picker is replaced", config: beginMarker + "\nOLD\n" + endMarker + "\n", want: block("", "")},
		{name: "a begin marker without an end", config: beginMarker + "\nOLD\n", wantErr: "no \"" + endMarker},
		{name: "asks for both", input: "1\n2\n", want: block("nvim", claudeCommand)},
		{name: "Enter picks the first", input: "\n\n", want: block("", claudeCommand)},
		{name: "asks again after a bad answer", input: "9\nx\n2\n\n", want: block("", "")},
		{name: "a flag: it doesn't ask", args: []string{"--editor", "vim"}, input: "1\n1\n", want: block("vim", "")},
		{name: "the input ends: nothing is chosen", input: " ", want: block("", "")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installPrograms(t, "claude", "nvim", "vim")
			t.Setenv("VISUAL", "")
			t.Setenv("EDITOR", "/usr/bin/vim -X")
			cfg := filepath.Join(t.TempDir(), "init.lua")
			if tc.config != "" {
				if err := os.WriteFile(cfg, []byte(tc.config), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			args := append([]string{"--config", cfg, "--bin", "/bin/rexide", "--lua", "/lua"}, tc.args...)
			var out strings.Builder
			var err error
			if tc.input == "" {
				err = setup(nil, &out, args)
			} else {
				err = setup(strings.NewReader(strings.TrimPrefix(tc.input, " ")), &out, args)
			}
			if tc.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
			}
			want := tc.want
			if want == "" {
				want = tc.config
			}
			got, err := os.ReadFile(cfg)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Fatalf("got:\n%s\nwant:\n%s\noutput:\n%s", got, want, out.String())
			}
		})
	}
}

func TestAskAgentAndEditor(t *testing.T) {
	cases := []struct {
		name      string
		installed []string
		editor    string   // the value of $EDITOR
		want      []string // the choices of both questions
	}{
		{name: "only what is installed", installed: []string{"claude", "nvim"}, editor: "emacs",
			want: []string{"1. Claude Code", "2. none", "1. your default (emacs)", "2. nvim"}},
		{name: "the default isn't listed twice", installed: []string{"nvim", "vim"}, editor: "nvim",
			want: []string{"1. your default (nvim)", "2. vim"}},
		{name: "no default", installed: []string{"nvim"}, want: []string{"1. nvim", "2. none"}},
		{name: "nothing to choose between: no questions", editor: "vi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			installPrograms(t, tc.installed...)
			t.Setenv("VISUAL", "")
			t.Setenv("EDITOR", tc.editor)
			var out strings.Builder
			askAgentAndEditor(strings.NewReader("\n\n"), &out)
			var got []string
			for _, l := range strings.Split(out.String(), "\n") {
				if strings.HasPrefix(l, "  ") {
					got = append(got, strings.TrimSpace(l))
				}
			}
			if g, w := strings.Join(got, "\n"), strings.Join(tc.want, "\n"); g != w {
				t.Fatalf("got choices:\n%s\nwant:\n%s", g, w)
			}
		})
	}
}

// installPrograms sets PATH to a new directory that contains only the named
// programs. They do nothing.
func installPrograms(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}
