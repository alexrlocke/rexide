// Package server implements the rexide server, which "rexide serve" runs.
//
// The server keeps file lists, rankings and previews in memory, so that
// pickers open quickly. It listens on a Unix socket. Lua blocks cannot open
// sockets, so the server also talks to them over pairs of FIFOs.
//
// The server exits after a few idle minutes. The picker block starts it again
// when it is next needed.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alexrlocke/rexide/internal/frecency"
	"github.com/alexrlocke/rexide/internal/index"
	"github.com/alexrlocke/rexide/internal/match"
	"github.com/alexrlocke/rexide/internal/picker"
	"github.com/alexrlocke/rexide/internal/preview"
	"github.com/alexrlocke/rexide/internal/proto"
)

// Version is the version of the server. The picker block restarts a server
// whose version differs from its own. When you change it, change version.lua too:
// the flake reads the version from there.
var Version = "0.2.0"

// Options configures a server.
type Options struct {
	// Dir holds the socket and the channels. See [RuntimeDir].
	Dir string
	// StateDir holds the frecency and resume state. If empty, the state is
	// kept in memory only. See [StateDir].
	StateDir string
	// Idle is how long the server may be idle before it exits. Zero means 10
	// minutes. If negative, the server never exits.
	Idle time.Duration
	// Rg, Bat and Git are the programs to run. Any that are empty are looked
	// up on PATH. The server works without rg and bat.
	Rg, Bat, Git string
	Log          *slog.Logger

	// receiverTimeout limits each call to a receiver. Zero means
	// deliverTimeout or listTimeout, depending on the call. Tests use a
	// shorter time to check what happens when a receiver hangs.
	receiverTimeout time.Duration
}

// Server is a rexide server. Create one with [New].
type Server struct {
	opts Options
	log  *slog.Logger
	ln   net.Listener
	deps picker.Deps
	pv   *preview.Previewer
	frec *frecency.Store

	mu       sync.Mutex
	sessions map[string]*picker.Session
	// specs holds the spec that each picker was opened with, before the
	// buffers and recent sources became items. Resuming a picker uses this
	// spec.
	specs    map[string]picker.Spec
	nextID   int
	channels int
	// receivers holds the registered apps, keyed by connection.
	receivers map[*proto.Conn]*Receiver
	regs      int
	waiters   map[string]chan Result
	// staged holds the specs that "rexide pick" left for the block, keyed by
	// token.
	staged map[string]picker.Spec
	// tokens maps each token to the ID of the picker opened for it.
	tokens map[string]string
	// tokenOpened wakes the calls that wait for a token's picker to open.
	tokenOpened *sync.Cond
	resume      map[string]Resume
	last        time.Time
	// boosted holds the file matchers that already have their boosts set.
	boosted map[*match.Matcher]bool
	// boostMu guards boosts, which caches the frecency boosts of each root.
	boostMu  sync.RWMutex
	boosts   map[string]boostCache
	stopped  chan struct{}
	stopOnce sync.Once
}

// boostCache holds the boosts of one root, and the version of the frecency
// store they were computed from.
type boostCache struct {
	version int
	m       map[string]int
}

// Receiver is an app that takes picked items for the Rex blocks it draws in,
// such as an editor with rexide's plugin.
//
// A receiver registers with receiver.register. The server then calls it on the
// same connection. It sends chosen items with receiver.deliver, and asks for
// the lists that the receiver serves, such as buffers, with source.list.
//
// The parameters of a receiver.deliver call to the app are:
//
//   - block: the Rex block that the pick was made over. It is empty if the user
//     chose this app from another block. The items then open in the app's
//     current window.
//   - verb: how to open the items. See Verbs.
//   - items and root: the chosen items, and the directory that their relative
//     paths start from.
//   - expires: a Unix time in milliseconds. The app should ignore a call that it
//     reads after this time, because the user has been told that it failed.
//   - locate: if true, the app should return {block}, the Rex block where the
//     items opened, so that the picker can move the focus there.
type Receiver struct {
	// ID identifies the receiver in receiver.list and receiver.deliver. The
	// server assigns it, and keeps it when the app registers again on the same
	// connection.
	ID string `json:"id"`
	// Kind identifies the app, such as "nvim", "vim" or "neorex".
	Kind string `json:"kind"`
	// Name is the name to show in the picker's footer, such as "Neovim".
	Name string `json:"name,omitempty"`
	// PIDs holds the app's processes. For Neovim, these are Neovim itself and
	// its terminal UI.
	//
	// A receiver with PIDs takes picks for its blocks only while one of those
	// processes is running there. This way, a suspended editor does not take a
	// pick made over its shell. PIDs also identify an app whose block is not
	// known.
	//
	// A receiver without PIDs always takes picks for its blocks. neorex works
	// this way, because its blocks run a helper process.
	PIDs []int `json:"pids,omitempty"`
	// Blocks holds the IDs of the Rex blocks that the app draws in.
	Blocks []string `json:"blocks,omitempty"`
	Cwd    string   `json:"cwd,omitempty"`
	// File is the path of the file that the app is showing. It is optional, and
	// helps the user to tell two editors apart.
	File string `json:"file,omitempty"`
	// Verbs holds the verbs that the app accepts in receiver.deliver: "edit",
	// "split", "vsplit", "tab" and "qflist". If empty, it accepts any verb.
	Verbs []string `json:"verbs,omitempty"`
	// Kinds holds the kinds of item that the app accepts: "file", "match",
	// "range" and "item". If empty, it accepts any kind.
	Kinds []string `json:"kinds,omitempty"`
	// Sources holds the lists that the app serves with source.list, such as
	// "buffers".
	Sources []string `json:"sources,omitempty"`

	conn *proto.Conn
	// seq is the order of registration. The newest receiver of a block wins.
	seq int
}

// Accepts reports whether r takes items of the given kind with the given verb.
// An empty verb or kind matches any.
func (r *Receiver) Accepts(verb, kind string) bool {
	return (len(r.Verbs) == 0 || verb == "" || slices.Contains(r.Verbs, verb)) &&
		(len(r.Kinds) == 0 || kind == "" || slices.Contains(r.Kinds, kind))
}

// Resume holds what is needed to reopen a picker.
type Resume struct {
	Spec   picker.Spec `json:"spec"`
	Query  string      `json:"query"`
	Cursor int         `json:"cursor"`
	// Search is the grep pattern, if live mode was off.
	Search string `json:"search,omitempty"`
	Live   bool   `json:"live"`
}

// Result is the outcome of a picker, for a "rexide pick" that is waiting for
// it.
type Result struct {
	Items     []picker.Item `json:"items"`
	Action    string        `json:"action"`
	Root      string        `json:"root"`
	Cancelled bool          `json:"cancelled,omitempty"`
}

// New returns a server. Call Listen and then Serve to run it.
func New(opts Options) *Server {
	if opts.Log == nil {
		opts.Log = slog.New(slog.DiscardHandler)
	}
	tool := index.FindTool(opts.Rg)
	rg := ""
	if tool.Name == "rg" {
		rg = tool.Argv[0]
	}
	bat := opts.Bat
	if bat == "" {
		bat, _ = exec.LookPath("bat")
	} else if p, err := exec.LookPath(bat); err == nil {
		bat = p
	} else {
		bat = ""
	}
	frecPath := ""
	if opts.StateDir != "" {
		frecPath = filepath.Join(opts.StateDir, "frecency.json")
	}
	s := &Server{
		opts:      opts,
		log:       opts.Log,
		deps:      picker.Deps{Index: index.NewManager(tool), Tools: picker.Tools{Rg: rg, Git: opts.Git}},
		pv:        preview.New(bat),
		frec:      frecency.Open(frecPath),
		sessions:  map[string]*picker.Session{},
		specs:     map[string]picker.Spec{},
		receivers: map[*proto.Conn]*Receiver{},
		waiters:   map[string]chan Result{},
		staged:    map[string]picker.Spec{},
		tokens:    map[string]string{},
		resume:    map[string]Resume{},
		boosted:   map[*match.Matcher]bool{},
		boosts:    map[string]boostCache{},
		last:      time.Now(),
		stopped:   make(chan struct{}),
	}
	s.tokenOpened = sync.NewCond(&s.mu)
	s.deps.Index.Budget = 6 * time.Millisecond
	s.loadResume()
	return s
}

// Tools returns the paths of the rg and bat binaries that the server uses. A
// path is empty if the program was not found.
func (s *Server) Tools() (rg, bat string) { return s.deps.Tools.Rg, s.pv.Bat }

// Listen opens the server's socket. If another server is running, Listen stops
// it first if replace is true, and returns ErrRunning otherwise.
func (s *Server) Listen(replace bool) error {
	if err := os.MkdirAll(s.opts.Dir, 0o700); err != nil {
		return err
	}
	sock := SocketPath(s.opts.Dir)
	if c, err := net.DialTimeout("unix", sock, 200*time.Millisecond); err == nil {
		if !replace {
			c.Close()
			return ErrRunning
		}
		pc := proto.NewConn(c, c, c)
		go pc.Serve(context.Background())
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		pc.Call(ctx, "server.stop", nil, nil)
		cancel()
		pc.Close()
		// Wait for the other server to close its socket.
		for range 50 {
			if _, err := net.DialTimeout("unix", sock, 50*time.Millisecond); err != nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	os.Chmod(sock, 0o600)
	s.ln = ln
	return nil
}

// ErrRunning is returned by Listen when another server is already running.
var ErrRunning = errors.New("a rexide server is already running")

// Serve accepts connections until Stop is called, or until the server has been
// idle for Options.Idle. Call Listen first.
func (s *Server) Serve() error {
	go s.idleLoop()
	go func() {
		<-s.stopped
		s.ln.Close()
	}()
	for {
		c, err := s.ln.Accept()
		if err != nil {
			select {
			case <-s.stopped:
				return nil
			default:
				return err
			}
		}
		go s.serveConn(proto.NewConn(c, c, c), false)
	}
}

// Stop closes every session and ends Serve. It is safe to call more than once.
func (s *Server) Stop() {
	s.stopOnce.Do(func() {
		close(s.stopped)
		s.mu.Lock()
		for _, sess := range s.sessions {
			sess.Close()
		}
		s.mu.Unlock()
		os.Remove(SocketPath(s.opts.Dir))
	})
}

// idleLoop stops the server once it has been idle for long enough.
func (s *Server) idleLoop() {
	idle := s.opts.Idle
	if idle == 0 {
		idle = 10 * time.Minute
	}
	if idle < 0 {
		return
	}
	t := time.NewTicker(min(idle/4, 30*time.Second))
	defer t.Stop()
	for {
		select {
		case <-s.stopped:
			return
		case <-t.C:
			s.mu.Lock()
			quiet := time.Since(s.last) > idle && len(s.waiters) == 0
			s.mu.Unlock()
			if quiet {
				s.log.Info("idle, exiting", "after", idle)
				s.Stop()
				return
			}
		}
	}
}

// touch records that the server was used.
func (s *Server) touch() {
	s.mu.Lock()
	s.last = time.Now()
	s.mu.Unlock()
}

// serveConn handles the calls on c until it closes, then removes any receiver
// that registered on it.
func (s *Server) serveConn(c *proto.Conn, serial bool) {
	c.Handle = s.handler
	c.Serial = serial
	// An editor may register twice in a row, such as when a window closes. The
	// last registration has to win.
	c.InOrder = func(method string) bool { return method == "receiver.register" }
	c.Serve(context.Background())
	s.mu.Lock()
	if r := s.receivers[c]; r != nil {
		s.log.Info("receiver gone", "kind", r.Kind, "pids", r.PIDs)
	}
	delete(s.receivers, c)
	s.mu.Unlock()
}

// method is a method of the server's protocol, with a one-line description.
type method struct {
	name, doc string
	fn        proto.Handler
}

func (s *Server) methods() []method {
	return []method{
		{"hello", "{} → {version, protocol, pid, rg, bat}", s.hello},
		{"server.stop", "{} → {}: exit", s.stop},
		{"server.status", "{} → sessions, receivers, tools, uptime", s.status},
		{"channel.open", "{name} → {req, rsp}: a FIFO pair for a Lua block", s.channelOpen},
		{"picker.open", "{spec, origin, resume?} → {id, title, query, cursor, state}", s.pickerOpen},
		{"picker.query", "{id, query, offset, limit, width} → page", s.pickerQuery},
		{"picker.preview", "{id, pos, width, height, top?} → preview", s.pickerPreview},
		{"preview.get", "{path, directory?, line? | text, title?, width, height, top?} → preview: a file, directory or text outside any picker", s.previewGet},
		{"picker.toggle", "{id, name} → state: hidden, ignored, follow, regex or live", s.pickerToggle},
		{"picker.select", "{id, how, pos} → state: toggle, all or clear", s.pickerSelect},
		{"picker.chosen", "{id, pos, all?} → {items, root}: what an action acts on", s.pickerChosen},
		{"picker.close", "{id, query, cursor, result?} → {}: remember for resume, answer a waiter", s.pickerClose},
		{"picker.resume", "{name?} → resume state of the last picker (or of source name)", s.pickerResume},
		{"picker.stage", "{token, spec} → {}: leave a spec (stdin items) for the picker opened with token", s.pickerStage},
		{"picker.wait", "{id | token} → result: wait for a picker to close", s.pickerWait},
		{"recent.list", "{max?} → {paths}", s.recentList},
		{"receiver.register", "{kind, name, pids?, blocks, cwd, file?, verbs?, kinds?, sources?} → {version}: an app takes picks for its blocks (again: replaces)", s.receiverRegister},
		{"receiver.find", "{block?, pids?, verb?, kind?} → receiver or null: who takes a pick there", s.receiverFind},
		{"receiver.list", "{blocks, block?, pids?} → {receivers}: the receivers in blocks, except the one that takes a pick over block", s.receiverList},
		{"receiver.deliver", "{id | block?, pids?, verb, kind?, items, root} → {delivered, kind, name, block?}: hand items to the receiver there, or to the one with id (block is where they opened)", s.receiverDeliver},
	}
}

// handler returns the handler for a method, or nil if there is none.
func (s *Server) handler(name string) proto.Handler {
	for _, m := range s.methods() {
		if m.name == name {
			fn := m.fn
			return func(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
				s.touch()
				return fn(ctx, c, raw)
			}
		}
	}
	return nil
}

func (s *Server) hello(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	rg, bat := s.Tools()
	return map[string]any{"version": Version, "protocol": proto.Version, "pid": os.Getpid(), "rg": rg, "bat": bat}, nil
}

func (s *Server) stop(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	go func() {
		time.Sleep(20 * time.Millisecond)
		s.Stop()
	}()
	return map[string]any{}, nil
}

// started is when the process started.
var started = time.Now()

func (s *Server) status(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rs := []Receiver{}
	for _, r := range s.receiversLocked() {
		rs = append(rs, *r)
	}
	rg, bat := s.Tools()
	return map[string]any{
		"version": Version, "pid": os.Getpid(), "uptime_s": int(time.Since(started).Seconds()),
		"sessions": len(s.sessions), "receivers": rs, "rg": rg, "bat": bat,
		"dir": s.opts.Dir, "state_dir": s.opts.StateDir,
	}, nil
}

// safeName matches the characters that may not appear in a channel's file
// name.
var safeName = regexp.MustCompile(`[^A-Za-z0-9_.-]`)

// channelOpen creates a pair of FIFOs for a Lua block. The block writes calls
// to the .req file and reads answers from the .rsp file, one JSON message per
// line.
func (s *Server) channelOpen(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		Name string `json:"name"`
	}](raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.channels++
	n := s.channels
	s.mu.Unlock()
	dir := filepath.Join(s.opts.Dir, "ch")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	base := filepath.Join(dir, fmt.Sprintf("%s-%d-%d", safeName.ReplaceAllString(p.Name, "_"), os.Getpid(), n))
	reqPath, rspPath := base+".req", base+".rsp"
	if err := mkfifo(reqPath); err != nil {
		return nil, err
	}
	if err := mkfifo(rspPath); err != nil {
		os.Remove(reqPath)
		return nil, err
	}
	go s.serveChannel(reqPath, rspPath)
	return map[string]any{"req": reqPath, "rsp": rspPath, "version": Version}, nil
}

// mkfifo creates a FIFO at path, replacing any file that is there.
func mkfifo(path string) error {
	os.Remove(path)
	return syscall.Mkfifo(path, 0o600)
}

// serveChannel waits for the block to open both FIFOs, then serves calls on
// them.
func (s *Server) serveChannel(reqPath, rspPath string) {
	defer os.Remove(reqPath)
	defer os.Remove(rspPath)
	type opened struct {
		f   *os.File
		err error
	}
	rch, wch := make(chan opened, 1), make(chan opened, 1)
	// Opening a FIFO blocks until the other end is open. Give up if the block
	// never opens it.
	go func() { f, err := os.OpenFile(reqPath, os.O_RDONLY, 0); rch <- opened{f, err} }()
	go func() { f, err := os.OpenFile(rspPath, os.O_WRONLY, 0); wch <- opened{f, err} }()
	var r, w *os.File
	timeout := time.After(30 * time.Second)
	for r == nil || w == nil {
		select {
		case o := <-rch:
			if o.err != nil {
				return
			}
			r = o.f
		case o := <-wch:
			if o.err != nil {
				return
			}
			w = o.f
		case <-timeout:
			// Open the other ends here, to unblock the goroutines above.
			if r == nil {
				if f, err := os.OpenFile(reqPath, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					f.Close()
				}
			}
			if w == nil {
				if f, err := os.OpenFile(rspPath, os.O_RDONLY|syscall.O_NONBLOCK, 0); err == nil {
					f.Close()
				}
			}
			s.log.Warn("channel never opened", "req", reqPath)
			return
		}
	}
	// A Lua block waits for each answer, so handle one call at a time.
	s.serveConn(proto.NewConn(r, w, closers{r, w}), true)
}

// closers closes several files as one io.Closer.
type closers []*os.File

func (cs closers) Close() error {
	for _, c := range cs {
		c.Close()
	}
	return nil
}

// Origin is the app that a picker was opened over, as described by the Rex
// module.
type Origin struct {
	Block string `json:"block"`
	// PIDs holds the foreground and child processes of a terminal block.
	PIDs PIDs   `json:"pids,omitempty"`
	Cwd  string `json:"cwd"`
}

// PIDs is a list of process IDs sent by Lua, which may encode an empty list as
// {}.
type PIDs []int

// UnmarshalJSON implements [json.Unmarshaler].
func (p *PIDs) UnmarshalJSON(b []byte) error {
	if s := strings.TrimSpace(string(b)); s == "{}" || s == "null" {
		*p = nil
		return nil
	}
	return json.Unmarshal(b, (*[]int)(p))
}

func (s *Server) pickerOpen(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		Spec   picker.Spec `json:"spec"`
		Origin Origin      `json:"origin"`
		Resume bool        `json:"resume"`
		// Token ties the picker to a "rexide pick" that is waiting for it.
		Token string `json:"token"`
	}](raw)
	if err != nil {
		return nil, err
	}
	spec := p.Spec
	if p.Token != "" {
		s.mu.Lock()
		if st, ok := s.staged[p.Token]; ok {
			spec = merge(spec, st)
			delete(s.staged, p.Token)
		}
		s.mu.Unlock()
	}
	var res Resume
	resumed := false
	if p.Resume {
		s.mu.Lock()
		r, ok := s.resume[""]
		if spec.Name != "" {
			r, ok = s.resume[spec.Name]
		}
		s.mu.Unlock()
		if ok {
			spec, res, resumed = r.Spec, r, true
		}
	}
	// Find the app that takes Enter here, and search from its working
	// directory. The origin's own directory is less useful for neorex, whose
	// panes run a helper process.
	recv := s.findReceiver(p.Origin.Block, p.Origin.PIDs, "", "")
	if spec.Root == "" && recv != nil && recv.Cwd != "" {
		spec.Root = recv.Cwd
	}
	if spec.Root == "" {
		spec.Root = p.Origin.Cwd
	}
	if spec.Root == "" {
		spec.Root, _ = os.UserHomeDir()
	}
	spec.Root = expandHome(spec.Root)
	orig := spec
	note := ""
	switch spec.Source {
	case "buffers":
		items, n := s.sourceList(ctx, p.Origin, "buffers")
		spec.Source, spec.Items, note = "items", items, n
	case "recent":
		spec.Source, spec.Items = "items", s.recentItems(spec.Root, p.Origin.Cwd, spec)
	}
	if resumed && res.Search != "" && !res.Live {
		spec.Search = res.Search
		f := false
		spec.Live = &f
	}
	s.mu.Lock()
	s.nextID++
	id := "p" + strconv.Itoa(s.nextID)
	s.mu.Unlock()
	sess, err := picker.NewSession(id, spec, s.deps)
	if err != nil {
		return nil, proto.Errorf(proto.CodeBadParams, "%v", err)
	}
	if spec.Source == "files" {
		s.tuneFiles(spec)
	}
	s.mu.Lock()
	s.sessions[id] = sess
	s.specs[id] = orig
	if p.Token != "" {
		s.tokens[p.Token] = id
		s.tokenOpened.Broadcast()
	}
	s.gc()
	s.mu.Unlock()
	q, st := sess.Snapshot()
	out := map[string]any{"id": id, "title": title(spec), "root": spec.Root, "state": st, "query": q, "cursor": 0, "note": note}
	// Name the receiver, so that the footer can show it.
	if r := recv; r != nil {
		out["receiver"] = map[string]any{"kind": r.Kind, "name": r.displayName(), "verbs": r.Verbs, "kinds": r.Kinds}
	}
	if resumed {
		out["query"], out["cursor"], out["resumed"] = res.Query, res.Cursor, true
		out["spec"] = spec
	}
	return out, nil
}

// tuneFiles applies the filename bonus and frecency options in spec to the
// file matcher of its root.
func (s *Server) tuneFiles(spec picker.Spec) {
	ix := s.deps.Index.Get(spec.Root, index.Flags{Hidden: spec.Hidden, Ignored: spec.Ignored, Follow: spec.Follow})
	m := ix.Matcher
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.boosted[m] {
		return
	}
	s.boosted[m] = true
	m.FilenameBonus = spec.Matcher.FilenameBonus == nil || *spec.Matcher.FilenameBonus
	if spec.Matcher.Frecency == nil || *spec.Matcher.Frecency {
		root, items := spec.Root, ix.Items
		m.Boost = func(i int32) int { return s.boostOf(root)[items.Text(int(i))] }
	}
}

// boostOf returns the frecency boosts of root. It computes them again if the
// frecency store has changed.
func (s *Server) boostOf(root string) map[string]int {
	v := s.frec.Version()
	s.boostMu.RLock()
	bc, ok := s.boosts[root]
	s.boostMu.RUnlock()
	if ok && bc.version == v {
		return bc.m
	}
	m := s.frec.Boosts(root)
	s.boostMu.Lock()
	s.boosts[root] = boostCache{v, m}
	s.boostMu.Unlock()
	return m
}

// title returns the picker's title: the one in spec, or one based on its name.
func title(spec picker.Spec) string {
	if spec.Title != "" {
		return spec.Title
	}
	switch spec.Name {
	case "files":
		return "Files"
	case "grep":
		return "Grep"
	case "buffers":
		return "Buffers"
	case "recent":
		return "Recent"
	case "git_status":
		return "Git Status"
	case "":
		return strings.ToUpper(spec.Source[:1]) + spec.Source[1:]
	}
	return strings.ToUpper(spec.Name[:1]) + strings.ReplaceAll(spec.Name[1:], "_", " ")
}

// gc closes the sessions that have not been used for an hour. The caller must
// hold s.mu.
func (s *Server) gc() {
	for id, sess := range s.sessions {
		if time.Since(sess.LastUsed()) > time.Hour {
			sess.Close()
			delete(s.sessions, id)
			delete(s.specs, id)
		}
	}
}

// session returns the session with the given ID, or a not_found error.
func (s *Server) session(id string) (*picker.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions[id]
	if sess == nil {
		return nil, proto.Errorf(proto.CodeNotFound, "no picker %q (the server restarted?)", id)
	}
	return sess, nil
}

func (s *Server) pickerQuery(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		ID     string `json:"id"`
		Query  string `json:"query"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
		Width  int    `json:"width"`
		// Wait is how long to wait for a list that is still loading, in
		// milliseconds. The limit is maxQueryWait.
		Wait int `json:"wait"`
	}](raw)
	if err != nil {
		return nil, err
	}
	sess, err := s.session(p.ID)
	if err != nil {
		return nil, err
	}
	if p.Limit <= 0 {
		p.Limit = 50
	}
	if p.Width <= 0 {
		p.Width = 80
	}
	sess.Await(ctx, p.Query, time.Duration(min(p.Wait, maxQueryWait))*time.Millisecond)
	page, err := sess.Query(ctx, p.Query, p.Offset, p.Limit, p.Width)
	if err != nil {
		return nil, err
	}
	// Colour the first few files before the user moves to them.
	if p.Offset == 0 && !page.Partial {
		var paths []string
		for i := range min(3, len(page.Rows)) {
			if it, ok := sess.At(i); ok && it.Path != "" {
				paths = append(paths, it.Abs(sess.Spec.Root))
			}
		}
		go s.pv.Prefetch(paths)
	}
	return page, nil
}

func (s *Server) pickerPreview(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		ID     string `json:"id"`
		Pos    int    `json:"pos"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Top    int    `json:"top"`
	}](raw)
	if err != nil {
		return nil, err
	}
	sess, err := s.session(p.ID)
	if err != nil {
		return nil, err
	}
	it, ok := sess.At(p.Pos)
	if !ok {
		return preview.Preview{Kind: "none"}, nil
	}
	pv := s.pv.Get(preview.Request{Item: it, Root: sess.Spec.Root, Width: p.Width, Height: p.Height, Top: p.Top})
	// Colour the neighbouring files too, before the user moves to them.
	var paths []string
	for _, d := range []int{1, -1, 2} {
		if n, ok := sess.At(p.Pos + d); ok && n.Path != "" {
			paths = append(paths, n.Abs(sess.Spec.Root))
		}
	}
	go s.pv.Prefetch(paths)
	return pv, nil
}

// previewGet returns a preview of a file, a directory or some text. Unlike
// pickerPreview, it doesn't need an open picker.
func (s *Server) previewGet(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		Path      string `json:"path"`
		Directory string `json:"directory"`
		Line      int    `json:"line"`
		Text      string `json:"text"`
		Title     string `json:"title"`
		Width     int    `json:"width"`
		Height    int    `json:"height"`
		Top       int    `json:"top"`
	}](raw)
	if err != nil {
		return nil, err
	}
	it := picker.Item{Kind: picker.KindFile, Path: expandHome(p.Path), Line: p.Line}
	root := expandHome(p.Directory)
	if p.Text != "" {
		it = picker.Item{Kind: picker.KindItem, Text: p.Title, Preview: p.Text}
	} else if !filepath.IsAbs(it.Abs(root)) {
		// Don't resolve the path against the server's own working directory,
		// which has nothing to do with the caller.
		return nil, proto.Errorf(proto.CodeBadParams, "a preview needs a path or a text, and a relative path also needs a directory")
	}
	pv := s.pv.Get(preview.Request{Item: it, Root: root, Width: p.Width, Height: p.Height, Top: p.Top})
	if p.Title != "" {
		pv.Title = p.Title
	}
	return pv, nil
}

func (s *Server) pickerToggle(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}](raw)
	if err != nil {
		return nil, err
	}
	sess, err := s.session(p.ID)
	if err != nil {
		return nil, err
	}
	st, err := sess.Toggle(p.Name)
	if err != nil {
		return nil, proto.Errorf(proto.CodeBadParams, "%v", err)
	}
	if sess.Spec.Source == "files" {
		sp := sess.Spec
		sp.Hidden, sp.Ignored, sp.Follow = st.Hidden, st.Ignored, st.Follow
		s.tuneFiles(sp)
	}
	return st, nil
}

func (s *Server) pickerSelect(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		ID  string `json:"id"`
		How string `json:"how"`
		Pos int    `json:"pos"`
	}](raw)
	if err != nil {
		return nil, err
	}
	sess, err := s.session(p.ID)
	if err != nil {
		return nil, err
	}
	return sess.Select(p.How, p.Pos), nil
}

// chosenItem is an item together with its absolute path, for use by an action.
type chosenItem struct {
	picker.Item
	Abs string `json:"abspath,omitempty"`
}

func (s *Server) pickerChosen(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		ID  string `json:"id"`
		Pos int    `json:"pos"`
		// All returns every match instead, up to 10,000.
		All bool `json:"all"`
	}](raw)
	if err != nil {
		return nil, err
	}
	sess, err := s.session(p.ID)
	if err != nil {
		return nil, err
	}
	var items []picker.Item
	if p.All {
		items = sess.All(10000)
	} else {
		items = sess.Chosen(p.Pos)
	}
	out := make([]chosenItem, len(items))
	for i, it := range items {
		out[i] = chosenItem{Item: it, Abs: it.Abs(sess.Spec.Root)}
	}
	return map[string]any{"items": out, "root": sess.Spec.Root}, nil
}

func (s *Server) pickerClose(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		ID     string  `json:"id"`
		Query  string  `json:"query"`
		Cursor int     `json:"cursor"`
		Result *Result `json:"result"`
	}](raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	sess := s.sessions[p.ID]
	orig, hasOrig := s.specs[p.ID]
	delete(s.sessions, p.ID)
	delete(s.specs, p.ID)
	w := s.waiters[p.ID]
	delete(s.waiters, p.ID)
	s.mu.Unlock()
	if w != nil {
		r := Result{Cancelled: true}
		if p.Result != nil {
			r = *p.Result
		}
		w <- r
	}
	if sess == nil {
		return map[string]any{}, nil
	}
	sess.Close()
	_, st := sess.Snapshot()
	spec := sess.Spec
	if hasOrig {
		spec = orig
	}
	r := Resume{Spec: spec, Query: p.Query, Cursor: p.Cursor, Live: st.Live}
	if st.CanLive && !st.Live {
		r.Search = st.Search
	}
	s.mu.Lock()
	if r.Spec.Name != "" {
		s.resume[r.Spec.Name] = r
	}
	s.resume[""] = r
	s.mu.Unlock()
	s.saveResume()
	// Count each chosen file as a visit.
	if p.Result != nil && !p.Result.Cancelled {
		var paths []string
		for _, it := range p.Result.Items {
			if it.Path != "" {
				paths = append(paths, it.Abs(sess.Spec.Root))
			}
		}
		s.frec.Add(paths...)
	}
	return map[string]any{}, nil
}

func (s *Server) pickerResume(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		Name string `json:"name"`
	}](raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.resume[p.Name]
	if !ok {
		return nil, nil
	}
	return r, nil
}

func (s *Server) pickerStage(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		Token string      `json:"token"`
		Spec  picker.Spec `json:"spec"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if p.Token == "" {
		return nil, proto.Errorf(proto.CodeBadParams, "no token")
	}
	s.mu.Lock()
	s.staged[p.Token] = p.Spec
	s.mu.Unlock()
	return map[string]any{}, nil
}

// merge applies a staged spec to the one that the block sent. The source,
// items, title and root of the staged spec win. All other options come from
// base.
func merge(base, st picker.Spec) picker.Spec {
	out := base
	if st.Source != "" {
		out.Source = st.Source
	}
	if st.Items != nil {
		out.Items = st.Items
	}
	if st.Title != "" {
		out.Title = st.Title
	}
	if st.Root != "" {
		out.Root = st.Root
	}
	if st.As != "" {
		out.As = st.As
	}
	return out
}

// tokenWait is how long picker.wait waits for the picker of a token to open.
const tokenWait = 10 * time.Second

// maxQueryWait is the longest wait that picker.query allows, in milliseconds.
// It keeps a key press from waiting for more than a frame or two.
const maxQueryWait = 40

func (s *Server) pickerWait(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}](raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	id := p.ID
	if p.Token != "" {
		// The block may not have opened the picker yet.
		deadline := time.Now().Add(tokenWait)
		wake := time.AfterFunc(tokenWait, func() {
			s.mu.Lock()
			s.tokenOpened.Broadcast()
			s.mu.Unlock()
		})
		for s.tokens[p.Token] == "" && time.Now().Before(deadline) {
			s.tokenOpened.Wait()
		}
		wake.Stop()
		id = s.tokens[p.Token]
		delete(s.tokens, p.Token)
	}
	if id == "" || s.sessions[id] == nil {
		s.mu.Unlock()
		return nil, proto.Errorf(proto.CodeNotFound, "no picker opened for %q", p.ID+p.Token)
	}
	ch := make(chan Result, 1)
	s.waiters[id] = ch
	s.mu.Unlock()
	select {
	case r := <-ch:
		return r, nil
	case <-c.Done():
		s.mu.Lock()
		delete(s.waiters, id)
		s.mu.Unlock()
		return nil, proto.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *Server) recentList(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		Max int `json:"max"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if p.Max <= 0 {
		p.Max = 200
	}
	return map[string]any{"paths": s.frec.Recent(p.Max)}, nil
}

// recentItems returns the recently picked files. If the filter in spec sets
// Cwd, it returns only the files under root. Paths are shown relative to root
// or to the home directory where possible.
func (s *Server) recentItems(root, cwd string, spec picker.Spec) []picker.Item {
	var items []picker.Item
	home, _ := os.UserHomeDir()
	for _, abs := range s.frec.Recent(500) {
		rel, err := filepath.Rel(root, abs)
		under := err == nil && !strings.HasPrefix(rel, "..")
		if spec.Filter.Cwd && !under {
			continue
		}
		text := abs
		switch {
		case under:
			text = rel
		case home != "" && strings.HasPrefix(abs, home+"/"):
			text = "~" + abs[len(home):]
		}
		items = append(items, picker.Item{Text: text, Kind: picker.KindFile, Path: abs})
	}
	return items
}

func (s *Server) receiverRegister(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	r, err := proto.Decode[Receiver](raw)
	if err != nil {
		return nil, err
	}
	if r.Kind == "" {
		return nil, proto.Errorf(proto.CodeBadParams, "a receiver needs a kind")
	}
	r.Blocks = slices.DeleteFunc(r.Blocks, func(b string) bool { return b == "" })
	r.conn = c
	s.mu.Lock()
	if old := s.receivers[c]; old != nil {
		r.seq, r.ID = old.seq, old.ID
	} else {
		s.regs++
		r.seq = s.regs
		// Include the process ID, so that an ID from an earlier server never
		// matches a receiver of this one.
		r.ID = fmt.Sprintf("r%d-%d", os.Getpid(), r.seq)
	}
	s.receivers[c] = &r
	s.mu.Unlock()
	s.log.Info("receiver registered", "kind", r.Kind, "pids", r.PIDs, "blocks", r.Blocks, "verbs", r.Verbs, "sources", r.Sources)
	return map[string]any{"version": Version, "protocol": proto.Version}, nil
}

// displayName returns the name of r to show to the user.
func (r *Receiver) displayName() string {
	if r.Name != "" {
		return r.Name
	}
	return r.Kind
}

// receiversLocked returns the receivers in order of registration, oldest first.
// The caller must hold s.mu.
func (s *Server) receiversLocked() []*Receiver {
	out := make([]*Receiver, 0, len(s.receivers))
	for _, r := range s.receivers {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b *Receiver) int { return a.seq - b.seq })
	return out
}

// findReceiver returns the receiver that takes verb for items of the given
// kind over block, or nil if there is none. The pids are the processes in the
// block's terminal. An empty verb or kind matches any.
func (s *Server) findReceiver(block string, pids []int, verb, kind string) *Receiver {
	s.mu.Lock()
	defer s.mu.Unlock()
	return route(s.receiversLocked(), block, pids, verb, kind)
}

// route picks a receiver from rs, which is in order of registration. It
// prefers a receiver registered for block, and falls back to one that runs as
// one of pids. A receiver with PIDs only counts as registered for block while
// one of them is in pids, unless pids is empty. The newest match wins.
func route(rs []*Receiver, block string, pids []int, verb, kind string) *Receiver {
	var byBlock, byPID *Receiver
	for _, r := range rs {
		if !r.Accepts(verb, kind) {
			continue
		}
		running := slices.ContainsFunc(r.PIDs, func(p int) bool { return p != 0 && slices.Contains(pids, p) })
		if block != "" && slices.Contains(r.Blocks, block) && (len(r.PIDs) == 0 || len(pids) == 0 || running) {
			byBlock = r
		}
		if running {
			byPID = r
		}
	}
	if byBlock != nil {
		return byBlock
	}
	return byPID
}

// receiverQuery describes a pick, to find the receiver that takes it.
type receiverQuery struct {
	Block string `json:"block"`
	PIDs  PIDs   `json:"pids"`
	Verb  string `json:"verb"`
	Kind  string `json:"kind"`
}

func (s *Server) receiverFind(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	q, err := proto.Decode[receiverQuery](raw)
	if err != nil {
		return nil, err
	}
	r := s.findReceiver(q.Block, q.PIDs, q.Verb, q.Kind)
	if r == nil {
		return nil, nil
	}
	return r, nil
}

// These are the default time limits for a receiver to answer. A picker cannot
// open until source.list answers, so its limit is shorter.
const (
	deliverTimeout = 2 * time.Second
	listTimeout    = time.Second
)

// receiverWait returns the time limit for a call to a receiver: the one set in
// the options, or def.
func (s *Server) receiverWait(def time.Duration) time.Duration {
	if s.opts.receiverTimeout > 0 {
		return s.opts.receiverTimeout
	}
	return def
}

// receiverList returns the receivers that draw in any of the given blocks. It
// leaves out the receiver that takes a pick made over block, because the pick
// goes there by default.
func (s *Server) receiverList(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		Blocks []string `json:"blocks"`
		Block  string   `json:"block"`
		PIDs   PIDs     `json:"pids"`
	}](raw)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	receivers := s.receiversLocked()
	current := route(receivers, p.Block, p.PIDs, "", "")
	others := []*Receiver{}
	for _, r := range receivers {
		if r != current && slices.ContainsFunc(r.Blocks, func(b string) bool { return slices.Contains(p.Blocks, b) }) {
			others = append(others, r)
		}
	}
	return map[string]any{"receivers": others}, nil
}

// receiverByID returns the receiver with the given ID, or nil if it has
// disconnected.
func (s *Server) receiverByID(id string) *Receiver {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.receivers {
		if r.ID == id {
			return r
		}
	}
	return nil
}

// receiverDeliver hands items to the receiver with the given ID, or to the one
// that takes a pick made over the given block. If there is no such receiver, it
// reports that nothing was delivered. It returns an error if the receiver is
// suspended, fails or doesn't answer in time.
func (s *Server) receiverDeliver(ctx context.Context, c *proto.Conn, raw json.RawMessage) (any, error) {
	p, err := proto.Decode[struct {
		receiverQuery
		// ID selects a receiver directly. Block and PIDs are then ignored.
		ID    string            `json:"id"`
		Items []json.RawMessage `json:"items"`
		Root  string            `json:"root"`
	}](raw)
	if err != nil {
		return nil, err
	}
	if p.Verb == "" {
		return nil, proto.Errorf(proto.CodeBadParams, "receiver.deliver needs a verb")
	}
	var r *Receiver
	if p.ID == "" {
		r = s.findReceiver(p.Block, p.PIDs, p.Verb, p.Kind)
	} else if r = s.receiverByID(p.ID); r != nil && anySuspended(r.PIDs) {
		// Neovim still answers calls while its terminal UI is suspended, but
		// the user wouldn't see the file open.
		return nil, proto.Errorf(proto.CodeUnavailable, "%s is suspended", r.displayName())
	}
	if r == nil {
		return map[string]any{"delivered": false}, nil
	}
	timeout := s.receiverWait(deliverTimeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// These parameters are documented on Receiver.
	params := map[string]any{
		"block": p.Block, "verb": p.Verb, "items": p.Items, "root": p.Root,
		"expires": time.Now().Add(timeout).UnixMilli(), "locate": p.ID != "",
	}
	var reply struct {
		Block string `json:"block"`
	}
	// If the app has stopped reading, Call can block on a full socket buffer
	// and miss the deadline. Run it in a goroutine so that this method returns
	// in time.
	done := make(chan error, 1)
	go func() { done <- r.conn.Call(ctx, "receiver.deliver", params, &reply) }()
	select {
	case err = <-done:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, proto.Errorf(proto.CodeUnavailable, "%s isn't responding", r.displayName())
		}
		var pe *proto.Error
		if errors.As(err, &pe) {
			// The receiver is still connected, but it failed.
			return nil, proto.Errorf(proto.CodeUnavailable, "%s: %s", r.displayName(), pe.Message)
		}
		// The receiver has disconnected. Remove it, and report that nothing
		// was delivered so that the adapter can act instead.
		s.forget(r)
		return map[string]any{"delivered": false}, nil
	}
	result := map[string]any{"delivered": true, "kind": r.Kind, "name": r.displayName()}
	if p.ID != "" {
		// Fall back to the app's first block if it didn't say where the items
		// opened.
		if reply.Block == "" && len(r.Blocks) > 0 {
			reply.Block = r.Blocks[0]
		}
		result["block"] = reply.Block
	}
	return result, nil
}

// forget removes r, whose connection has closed.
func (s *Server) forget(r *Receiver) {
	s.mu.Lock()
	if s.receivers[r.conn] == r {
		delete(s.receivers, r.conn)
	}
	s.mu.Unlock()
	r.conn.Close()
	s.log.Info("receiver gone", "kind", r.Kind, "pids", r.PIDs)
}

// listed is an entry in a receiver's answer to source.list. It describes an
// item and the state of a buffer.
type listed struct {
	Text     string `json:"text"`
	Path     string `json:"path"`
	Name     string `json:"name"`
	Line     int    `json:"line"`
	Detail   string `json:"detail"`
	Modified bool   `json:"modified"`
	Current  bool   `json:"current"`
}

// sourceList asks the app that a picker was opened over for one of its lists,
// such as "buffers". If there are no items to show, the returned note says
// why.
func (s *Server) sourceList(ctx context.Context, o Origin, name string) ([]picker.Item, string) {
	s.mu.Lock()
	var r *Receiver
	for _, x := range s.receiversLocked() {
		if slices.Contains(x.Sources, name) {
			if got := route([]*Receiver{x}, o.Block, o.PIDs, "", ""); got != nil {
				r = got
			}
		}
	}
	s.mu.Unlock()
	if r == nil {
		return nil, "nothing here lists " + name + ": load rexide's Neovim or Vim plugin"
	}
	ctx, cancel := context.WithTimeout(ctx, s.receiverWait(listTimeout))
	defer cancel()
	var res struct {
		Items []listed `json:"items"`
	}
	if err := r.conn.Call(ctx, "source.list", map[string]any{"name": name, "block": o.Block}, &res); err != nil {
		return nil, r.displayName() + ": " + err.Error()
	}
	var items []picker.Item
	for _, b := range res.Items {
		text := b.Text
		if text == "" {
			text = b.Name
		}
		if text == "" {
			text = b.Path
		}
		if r.Cwd != "" && b.Path != "" && b.Text == "" {
			if rel, err := filepath.Rel(r.Cwd, b.Path); err == nil && !strings.HasPrefix(rel, "..") {
				text = rel
			}
		}
		detail := []string{}
		if b.Detail != "" {
			detail = append(detail, b.Detail)
		}
		if b.Modified {
			detail = append(detail, "modified")
		}
		if b.Current {
			detail = append(detail, "current")
		}
		it := picker.Item{Text: text, Kind: picker.KindItem, Path: b.Path, Detail: strings.Join(detail, ", ")}
		if b.Path != "" {
			it.Kind = picker.KindFile
		}
		if b.Line > 1 {
			it.Line = b.Line
		}
		items = append(items, it)
	}
	return items, ""
}

// resumePath returns the path of the file that holds the resume state.
func (s *Server) resumePath() string {
	if s.opts.StateDir == "" {
		return ""
	}
	return filepath.Join(s.opts.StateDir, "resume.json")
}

// loadResume reads the saved resume state, if there is any.
func (s *Server) loadResume() {
	p := s.resumePath()
	if p == "" {
		return
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return
	}
	json.Unmarshal(b, &s.resume)
	if s.resume == nil {
		s.resume = map[string]Resume{}
	}
}

// saveResume writes the resume state to disk.
func (s *Server) saveResume() {
	p := s.resumePath()
	if p == "" {
		return
	}
	s.mu.Lock()
	b, err := json.Marshal(s.resume)
	s.mu.Unlock()
	if err != nil {
		return
	}
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, b, 0o600)
}

// expandHome replaces a leading ~ in p with the home directory.
func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[1:])
	}
	return p
}
