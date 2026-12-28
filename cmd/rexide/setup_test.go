package main

import (
	"strings"
	"testing"
)

func TestReplaceBlock(t *testing.T) {
	block := beginMarker + " new\nNEW\n" + endMarker + "\n"
	cases := []struct {
		name    string
		config  string
		want    string
		wantErr string
	}{
		{name: "an empty config gets the block", config: "", want: block},
		{name: "appended after the rest", config: "rex.bind(\"x\", \"y\")", want: "rex.bind(\"x\", \"y\")\n\n" + block},
		{name: "an old block is replaced, the rest kept",
			config: "before\n" + beginMarker + " (old)\nOLD\n" + endMarker + "\nafter\n",
			want:   "before\n" + block + "after\n"},
		{name: "a block at the very end", config: "a\n" + beginMarker + "\nOLD\n" + endMarker, want: "a\n" + block},
		{name: "a begin marker without an end", config: beginMarker + "\nOLD\n", wantErr: "no"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := replaceBlock(tc.config, block)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}
