package match

import (
	"context"
	"testing"
)

func TestBonuses(t *testing.T) {
	cases := []struct {
		name          string
		items         []string
		query         string
		filenameBonus bool
		// boost maps the text of an item to the value that Boost returns.
		boost map[string]int
		want  string
	}{
		{
			name:  "fzf alone prefers the shorter path",
			items: []string{"mainline/x/util.go", "cmd/tool/remains.go"},
			query: "main",
			want:  "mainline/x/util.go",
		},
		{
			name:          "the filename bonus prefers a match in the file name",
			items:         []string{"mainline/x/util.go", "cmd/tool/remains.go"},
			query:         "main",
			filenameBonus: true,
			want:          "cmd/tool/remains.go",
		},
		{
			name:  "a boost lifts a recent file over a better match",
			items: []string{"src/app.go", "src/a/p/p.go"},
			query: "app",
			boost: map[string]int{"src/a/p/p.go": 200},
			want:  "src/a/p/p.go",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items := &Items{}
			items.Add(tc.items...)
			m := NewMatcher(items, SchemePath)
			m.FilenameBonus = tc.filenameBonus
			if tc.boost != nil {
				m.Boost = func(i int32) int { return tc.boost[items.Text(int(i))] }
			}
			res, err := m.Search(context.Background(), tc.query)
			if err != nil {
				t.Fatal(err)
			}
			if got := items.Text(res.Index(0)); got != tc.want {
				t.Fatalf("best match for %q = %q, want %q", tc.query, got, tc.want)
			}
		})
	}
}
