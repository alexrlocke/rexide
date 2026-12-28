// Package index lists the files under project roots and caches the lists.
//
// It runs "rg --files", which respects .gitignore, or find when rg is missing.
// A list fills while the command runs, so searches can start before the
// listing is complete.
package index

import (
	"bufio"
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/alexrlocke/rexide/internal/match"
)

// Tool is a command that lists files.
type Tool struct {
	// Name is the kind of tool, "rg" or "find".
	Name string
	// Argv is the command and its fixed arguments.
	Argv []string
	// Strip is a prefix to remove from each line, such as "./".
	Strip string
}

// Flags control which files a listing includes.
type Flags struct {
	// Hidden includes dot files and folders, except .git.
	Hidden bool
	// Ignored includes files that .gitignore and similar files exclude. It
	// only affects rg.
	Ignored bool
	// Follow follows symbolic links.
	Follow bool
}

// FindTool returns rg if it is available, and find otherwise. The rg argument
// may name a specific binary to use. If empty, FindTool looks on PATH.
func FindTool(rg string) Tool {
	if rg == "" {
		rg = "rg"
	}
	if p, err := exec.LookPath(rg); err == nil {
		return Tool{Name: "rg", Argv: []string{p, "--files", "--color", "never"}}
	}
	return Tool{Name: "find", Argv: []string{"find", ".", "-type", "f", "-not", "-path", "*/.git/*"}, Strip: "./"}
}

// argv returns the command line that lists files with flags f.
func (t Tool) argv(f Flags) []string {
	argv := append([]string(nil), t.Argv...)
	switch t.Name {
	case "rg":
		if f.Hidden {
			argv = append(argv, "--hidden", "--glob", "!.git")
		}
		if f.Ignored {
			argv = append(argv, "--no-ignore")
		}
		if f.Follow {
			argv = append(argv, "--follow")
		}
	case "find":
		if f.Follow {
			argv = append(argv[:1], append([]string{"-L"}, argv[1:]...)...)
		}
		if !f.Hidden {
			argv = append(argv, "-not", "-path", "*/.*")
		}
	}
	return argv
}

// Index is the file list of one root.
type Index struct {
	Root    string
	Items   *match.Items
	Matcher *match.Matcher
	Started time.Time

	done chan struct{}
	err  error
}

// Done returns a channel that is closed when the list is complete.
func (ix *Index) Done() <-chan struct{} { return ix.done }

// Loading reports whether files are still being listed.
func (ix *Index) Loading() bool {
	select {
	case <-ix.done:
		return false
	default:
		return true
	}
}

// Err returns the listing's error. It is only valid once the list is complete.
func (ix *Index) Err() error {
	<-ix.done
	return ix.err
}

// Manager keeps one index for each root and set of flags.
type Manager struct {
	Tool Tool
	// MaxAge is how old a complete index may be before Get refreshes it. Get
	// serves the old list in the meantime. Zero means 30 seconds.
	MaxAge time.Duration
	// MaxFiles limits the size of a listing. Zero means 2,000,000.
	MaxFiles int
	// Budget is the time budget of each search. See [match.Matcher].
	Budget time.Duration

	mu     sync.Mutex
	byRoot map[key]*Index
	// refreshing holds the roots being listed again, so that only one refresh
	// runs at a time for each.
	refreshing map[key]bool
}

// NewManager returns a manager that lists files with tool.
func NewManager(tool Tool) *Manager {
	return &Manager{Tool: tool, byRoot: map[key]*Index{}, refreshing: map[key]bool{}}
}

// Get returns the index of root, and starts a listing if there is none. If the
// index is stale, Get returns it as is and refreshes it in the background.
func (m *Manager) Get(root string, f Flags) *Index {
	k := key{root, f}
	maxAge := m.MaxAge
	if maxAge == 0 {
		maxAge = 30 * time.Second
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	ix := m.byRoot[k]
	if ix == nil {
		ix = m.start(root, f)
		m.byRoot[k] = ix
		return ix
	}
	if !ix.Loading() && time.Since(ix.Started) > maxAge && !m.refreshing[k] {
		m.refreshing[k] = true
		fresh := m.start(root, f)
		go func() {
			<-fresh.done
			m.mu.Lock()
			defer m.mu.Unlock()
			delete(m.refreshing, k)
			if fresh.err == nil {
				m.byRoot[k] = fresh
			}
		}()
	}
	return ix
}

// start creates an index for root and lists its files in the background.
func (m *Manager) start(root string, f Flags) *Index {
	items := &match.Items{}
	matcher := match.NewMatcher(items, match.SchemePath)
	matcher.Budget = m.Budget
	ix := &Index{Root: root, Items: items, Matcher: matcher, Started: time.Now(), done: make(chan struct{})}
	limit := m.MaxFiles
	if limit == 0 {
		limit = 2_000_000
	}
	go func() {
		defer close(ix.done)
		ix.err = run(context.Background(), m.Tool.argv(f), m.Tool.Strip, root, limit, items)
	}()
	return ix
}

// run executes argv in root and adds each line of its output to items, up to
// limit lines.
func run(ctx context.Context, argv []string, strip, root string, limit int, items *match.Items) error {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = root
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	batch := make([]string, 0, 1024)
	n := 0
	for sc.Scan() {
		line := strings.TrimPrefix(sc.Text(), strip)
		if line == "" {
			continue
		}
		batch = append(batch, line)
		n++
		// Start with small batches, so that the first results show
		// immediately.
		if len(batch) >= min(1024, 64<<(n/4096)) {
			items.Add(batch...)
			batch = batch[:0]
		}
		if n >= limit {
			cmd.Process.Kill()
			break
		}
	}
	items.Add(batch...)
	// rg exits with 1 when there are no files, and with 2 when some could not
	// be read. The files it did list are still valid in both cases.
	if err := cmd.Wait(); err != nil {
		if _, ok := err.(*exec.ExitError); !ok {
			return err
		}
	}
	return nil
}

// key identifies a listing by its root and flags.
type key struct {
	root  string
	flags Flags
}
