//go:build !linux

package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestParsePs(t *testing.T) {
	cases := []struct {
		name, line, exe string
		ppid            int
		ok              bool
	}{
		{name: "a path with spaces", line: "  3269 /Applications/Rex.app/Contents/Helpers/Rex Server.app/Contents/MacOS/rex\n", exe: "/Applications/Rex.app/Contents/Helpers/Rex Server.app/Contents/MacOS/rex", ppid: 3269, ok: true},
		{name: "empty, as for a gone process", line: "", ok: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			exe, ppid, ok := parsePS(tc.line)
			if exe != tc.exe || ppid != tc.ppid || ok != tc.ok {
				t.Fatalf("parsePS(%q) = %q, %d, %v; want %q, %d, %v", tc.line, exe, ppid, ok, tc.exe, tc.ppid, tc.ok)
			}
		})
	}
	t.Run("ps on this process", func(t *testing.T) {
		if _, err := exec.LookPath("ps"); err != nil {
			t.Skip("no ps (the Nix build's sandbox)")
		}
		exe, ppid, ok := procInfo(os.Getpid())
		if !ok || ppid != os.Getppid() || exe == "" {
			t.Fatalf("procInfo(self) = %q, %d, %v; want our parent %d", exe, ppid, ok, os.Getppid())
		}
	})
}
