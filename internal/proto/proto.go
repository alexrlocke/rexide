// Package proto implements rexide's wire protocol.
//
// The protocol is newline-delimited JSON over a Unix socket or a pair of
// FIFOs. Each message is one JSON object on one line:
//
//	{"v":1,"id":7,"method":"picker.query","params":{...}}         a call
//	{"v":1,"id":7,"result":{...}}                                 its result
//	{"v":1,"id":7,"error":{"code":"not_found","message":"..."}}   its error
//	{"v":1,"method":"picker.close","params":{...}}                a notice
//
// Either side may call the other. A notice is a call without an ID, and gets
// no answer. The v field is the protocol version.
//
// Unknown fields and notices with an unknown method are ignored. A call with
// an unknown method gets an error with the code "unknown_method".
package proto

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Version is the protocol version that this package implements.
const Version = 1

// MaxLine is the maximum length of a message, in bytes.
const MaxLine = 16 << 20

// Message is one message on the wire.
type Message struct {
	V      int             `json:"v"`
	ID     int64           `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *Error          `json:"error,omitempty"`
}

// Error is the error returned by a failed call.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Errorf returns an Error with the given code and a formatted message.
func Errorf(code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// The error codes used by rexide.
const (
	CodeUnknownMethod = "unknown_method"
	CodeBadParams     = "bad_params"
	CodeNotFound      = "not_found"
	CodeUnavailable   = "unavailable"
	CodeInternal      = "internal"
)

// Handler handles a call or a notice. If it returns an *Error, the caller
// receives that error's code. Any other error has the code "internal". The
// result of a notice is discarded.
type Handler func(ctx context.Context, c *Conn, params json.RawMessage) (any, error)

// Conn is one connection. Incoming calls run concurrently, each in its own
// goroutine, unless Serial or InOrder says otherwise.
type Conn struct {
	r *bufio.Reader
	w io.Writer
	c io.Closer

	// Handle returns the handler for a method, or nil if it is unknown. Set it
	// before calling Serve.
	Handle func(method string) Handler
	// Serial handles incoming calls one at a time, in order.
	Serial bool
	// InOrder reports whether to handle calls to a method before reading the
	// next message, so that they take effect in the order they were sent. Such
	// a handler must be quick, and must not call the peer. It may be nil.
	InOrder func(method string) bool

	wmu     sync.Mutex
	mu      sync.Mutex
	nextID  int64
	pending map[int64]chan *Message
	closed  bool
	done    chan struct{}

	// Values holds state that handlers keep for the connection.
	Values sync.Map
}

// NewConn returns a connection that reads from r and writes to w. If closer is
// not nil, Close closes it.
func NewConn(r io.Reader, w io.Writer, closer io.Closer) *Conn {
	return &Conn{
		r:       bufio.NewReaderSize(r, 64<<10),
		w:       w,
		c:       closer,
		pending: map[int64]chan *Message{},
		done:    make(chan struct{}),
	}
}

// Done returns a channel that is closed when the connection ends.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Close ends the connection. Calls that are waiting for an answer fail with
// ErrClosed.
func (c *Conn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.mu.Unlock()
	close(c.done)
	if c.c != nil {
		return c.c.Close()
	}
	return nil
}

// Serve reads and handles messages until the peer disconnects or ctx is
// cancelled. It closes the connection before returning.
func (c *Conn) Serve(ctx context.Context) error {
	defer c.Close()
	go func() {
		select {
		case <-ctx.Done():
			c.Close()
		case <-c.done:
		}
	}()
	for {
		line, err := readLine(c.r)
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if len(line) == 0 {
			continue
		}
		var m Message
		if err := json.Unmarshal(line, &m); err != nil {
			c.send(&Message{Error: Errorf(CodeBadParams, "bad message: %v", err)})
			continue
		}
		if m.Method == "" {
			c.answer(&m)
			continue
		}
		if c.Serial || (c.InOrder != nil && c.InOrder(m.Method)) {
			c.dispatch(ctx, &m)
		} else {
			go c.dispatch(ctx, &m)
		}
	}
}

// readLine reads one line of at most MaxLine bytes.
func readLine(r *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return nil, err
		}
		buf = append(buf, chunk...)
		if len(buf) > MaxLine {
			return nil, fmt.Errorf("message over %d bytes", MaxLine)
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

// answer passes a response to the call that is waiting for it.
func (c *Conn) answer(m *Message) {
	c.mu.Lock()
	ch := c.pending[m.ID]
	delete(c.pending, m.ID)
	c.mu.Unlock()
	if ch != nil {
		ch <- m
	}
}

// dispatch runs the handler for m and sends its response.
func (c *Conn) dispatch(ctx context.Context, m *Message) {
	var h Handler
	if c.Handle != nil {
		h = c.Handle(m.Method)
	}
	if h == nil {
		if m.ID != 0 {
			c.send(&Message{ID: m.ID, Error: Errorf(CodeUnknownMethod, "unknown method %q", m.Method)})
		}
		return
	}
	res, err := h(ctx, c, m.Params)
	if m.ID == 0 {
		return
	}
	reply := &Message{ID: m.ID}
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			reply.Error = pe
		} else {
			reply.Error = &Error{Code: CodeInternal, Message: err.Error()}
		}
	} else {
		b, err := json.Marshal(res)
		if err != nil {
			reply.Error = &Error{Code: CodeInternal, Message: err.Error()}
		} else {
			reply.Result = b
		}
	}
	c.send(reply)
}

// send writes m to the connection as one line.
func (c *Conn) send(m *Message) error {
	m.V = Version
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	b = append(b, '\n')
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(b)
	return err
}

// ErrClosed is returned by calls on a closed connection.
var ErrClosed = errors.New("connection closed")

// Call calls method on the peer and waits for the answer. It decodes the
// result into out, unless out is nil. If the peer returns an error, Call
// returns it as an *Error.
func (c *Conn) Call(ctx context.Context, method string, params, out any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ch := make(chan *Message, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return ErrClosed
	}
	c.nextID++
	id := c.nextID
	c.pending[id] = ch
	c.mu.Unlock()
	if err := c.send(&Message{ID: id, Method: method, Params: b}); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return ErrClosed
		}
		if m.Error != nil {
			return m.Error
		}
		if out != nil && len(m.Result) > 0 {
			return json.Unmarshal(m.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

// Notify sends a notice, which is a call that gets no answer.
func (c *Conn) Notify(method string, params any) error {
	b, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.send(&Message{Method: method, Params: b})
}

// Decode decodes params into a new T. If that fails, it returns an *Error with
// the code CodeBadParams.
func Decode[T any](params json.RawMessage) (T, error) {
	var v T
	// Lua encodes an empty table as [], so treat it as no parameters.
	if p := bytes.TrimSpace(params); len(p) == 0 || string(p) == "[]" || string(p) == "null" {
		return v, nil
	}
	if err := json.Unmarshal(params, &v); err != nil {
		return v, Errorf(CodeBadParams, "%v", err)
	}
	return v, nil
}
