package server

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestLuaVersion checks that the Lua module and the server have the same
// version. The picker block restarts a server with a different version, so a
// mismatch would restart it each time a picker opens.
func TestLuaVersion(t *testing.T) {
	cases := []struct {
		name string
		file string
	}{
		{name: "picker module", file: filepath.Join("..", "..", "lua", "rexide", "picker", "version.lua")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			m := regexp.MustCompile(`return "([^"]+)"`).FindSubmatch(b)
			if m == nil {
				t.Fatalf("%s doesn't return a version string", tc.file)
			}
			if got := string(m[1]); got != Version {
				t.Fatalf("%s says %s, the server is %s", tc.file, got, Version)
			}
		})
	}
}
