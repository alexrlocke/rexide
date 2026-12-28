package main

import "testing"

func TestRexAncestor(t *testing.T) {
	// proc is a process in a fake process tree, which maps each PID to a proc.
	type proc struct {
		exe  string
		ppid int
	}
	cases := []struct {
		name string
		tree map[int]proc
		from int
		want string
	}{
		{name: "the Mac app's server, above the shell",
			tree: map[int]proc{
				50: {"/nix/store/x-fish/bin/fish", 40},
				40: {"/usr/bin/login", 30},
				30: {"/Applications/Rex.app/Contents/Helpers/Rex Server.app/Contents/MacOS/rex", 1},
			},
			from: 50, want: "/Applications/Rex.app/Contents/Helpers/Rex Server.app/Contents/MacOS/rex"},
		{name: "none: rex on PATH", tree: map[int]proc{50: {"/bin/bash", 1}}, from: 50, want: "rex"},
		{name: "a process that's gone", tree: map[int]proc{}, from: 50, want: "rex"},
		{name: "a loop stops", tree: map[int]proc{50: {"/bin/sh", 51}, 51: {"/bin/sh", 50}}, from: 50, want: "rex"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info := func(pid int) (string, int, bool) {
				p, ok := tc.tree[pid]
				return p.exe, p.ppid, ok
			}
			if got := rexAncestor(tc.from, info); got != tc.want {
				t.Fatalf("rexAncestor = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("this process's own tree, for real", func(t *testing.T) {
		// In the process tree of the test itself, the walk must still end with
		// a result.
		if got := rexAncestor(1<<30, procInfo); got != "rex" {
			t.Fatalf("a pid that doesn't exist gave %q", got)
		}
		_, ppid, ok := procInfo(1 << 30)
		if ok || ppid != 0 {
			t.Fatal("procInfo found a process that doesn't exist")
		}
	})
}
