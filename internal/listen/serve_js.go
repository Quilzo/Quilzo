// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package listen

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"runtime/debug"
	"strconv"
	"sync"
	"syscall/js"
	"time"
)

// Serving where the platform holds the network.
//
// As WebAssembly this program has no sockets. What runs it (cloud/part.js on
// Cloudflare) takes the connections, ends TLS, bounds how many there are and
// how long a request's headers may be, and hands over one request at a time by
// calling a function. So a server here is that function, and what the handler
// writes goes back a piece at a time, as it is written: a page that keeps a
// line open for news is told as it happens, and a long file is never whole in
// memory.
//
// What net/http does for a handler beyond the network is done here too: the
// type of an answer that names none is told from its first bytes, an answer
// that may have no body has none, and a handler that panics ends its own
// answer and not the program.

// Serve hands the server's handler to the platform under its address, and
// returns when it is asked to stop.
func (l Limits) Serve(srv *http.Server) error {
	host := js.Global().Get("quilzo")
	if host.Type() != js.TypeObject {
		return errors.New("nothing here hands over requests: this program is run by cloud/part.js")
	}
	stopping := make(chan struct{})
	base := context.WithValue(context.Background(), stoppingKey{}, (<-chan struct{})(stopping))
	next := l.bodies(srv.Handler)
	take := js.FuncOf(func(_ js.Value, a []js.Value) any { return handOver(base, next, a[0]) })
	host.Call("serve", srv.Addr, take)
	<-l.Stop
	close(stopping)
	host.Call("serve", srv.Addr, js.Null())
	take.Release()
	return nil
}

// handOver answers one request: {method, url, host, from, head: [name, value,
// ...], read: a function that gives the body's next piece, or null when there is
// none}. It returns a promise of {status, head, next, end}, where next gives the
// answer's next piece and end says nobody is reading any more.
func handOver(base context.Context, h http.Handler, in js.Value) js.Value {
	ctx, cancel := context.WithCancel(base)
	r, err := asked(ctx, in)
	return promise(func(ok, no func(any)) {
		if err != nil {
			cancel()
			no(js.Global().Get("Error").New(err.Error()))
			return
		}
		a := &answer{head: http.Header{}, headOnly: r.Method == http.MethodHead}
		a.cond.L = &a.mu
		a.tell = func() { ok(a.start(cancel)) }
		defer func() {
			if v := recover(); v != nil && v != any(http.ErrAbortHandler) {
				_, _ = os.Stderr.WriteString("panic answering " + r.Method + " " + r.URL.Path + "\n" + string(debug.Stack()))
			} else if v == nil {
				a.finish()
				return
			}
			a.broke()
		}()
		h.ServeHTTP(a, r)
	})
}

// asked is the request the platform handed over.
func asked(ctx context.Context, in js.Value) (*http.Request, error) {
	u, err := url.ParseRequestURI(in.Get("url").String())
	if err != nil {
		return nil, err
	}
	r := (&http.Request{Method: in.Get("method").String(), URL: u, RequestURI: in.Get("url").String(),
		Host: in.Get("host").String(), RemoteAddr: in.Get("from").String(),
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: http.Header{}, Body: http.NoBody}).WithContext(ctx)
	head := in.Get("head")
	for i := 0; i+1 < head.Length(); i += 2 {
		r.Header.Add(head.Index(i).String(), head.Index(i+1).String())
	}
	if read := in.Get("read"); read.Type() == js.TypeFunction {
		r.Body, r.ContentLength = &body{read: read}, -1
		if n, err := strconv.ParseInt(r.Header.Get("Content-Length"), 10, 64); err == nil && n >= 0 {
			r.ContentLength = n
		}
	}
	return r, nil
}

// body reads a request's body a piece at a time.
type body struct {
	read js.Value
	left []byte
	err  error
}

func (b *body) Read(p []byte) (int, error) {
	for len(b.left) == 0 && b.err == nil {
		v, err := await(b.read.Invoke())
		switch {
		case err != nil:
			b.err = err
		case v.IsNull() || v.IsUndefined():
			b.err = io.EOF
		default:
			b.left = make([]byte, v.Length())
			js.CopyBytesToGo(b.left, v)
		}
	}
	if len(b.left) == 0 {
		return 0, b.err
	}
	n := copy(p, b.left)
	b.left = b.left[n:]
	return n, nil
}

func (b *body) Close() error { b.err, b.left = http.ErrBodyReadAfterClose, nil; return nil }

const (
	// pieceSize is how much of an answer is put together before it is sent,
	// when the handler does not ask for it to go sooner.
	pieceSize = 64 << 10
	// heldMost is how far a handler may be ahead of whoever is reading.
	heldMost = 512 << 10
)

// answer is what a handler writes to.
type answer struct {
	mu       sync.Mutex
	cond     sync.Cond
	head     http.Header
	status   int
	headOnly bool
	began    bool // status and headers are settled
	told     bool // and given to the platform
	tell     func()
	held     []byte
	flushed  bool
	done     bool
	broken   bool
	gone     bool // nobody reads it any more
	by       time.Time
}

func (a *answer) Header() http.Header { return a.head }

func (a *answer) WriteHeader(status int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.begin(status)
}

func (a *answer) begin(status int) {
	// What comes before the answer itself has nowhere to go here.
	if a.began || status < 200 {
		return
	}
	a.began, a.status, a.head = true, status, a.head.Clone()
	if a.head == nil {
		a.head = http.Header{}
	}
}

// bodiless is an answer that has no body, whatever is written.
func (a *answer) bodiless() bool {
	return a.status == http.StatusNoContent || a.status == http.StatusNotModified
}

var errGone = errors.New("whoever asked has gone")

func (a *answer) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.begin(http.StatusOK)
	if a.bodiless() {
		return 0, http.ErrBodyNotAllowed
	}
	if !a.told && a.head.Get("Content-Type") == "" && a.head.Get("Content-Encoding") == "" && len(p) > 0 && len(a.held) == 0 {
		a.head.Set("Content-Type", http.DetectContentType(p))
	}
	if a.headOnly {
		return len(p), nil
	}
	for len(a.held) > heldMost && !a.gone && !a.late() {
		a.cond.Wait()
	}
	if a.gone {
		return 0, errGone
	}
	if a.late() {
		return 0, os.ErrDeadlineExceeded
	}
	a.held = append(a.held, p...)
	if len(a.held) >= pieceSize {
		a.send()
	}
	return len(p), nil
}

func (a *answer) late() bool { return !a.by.IsZero() && time.Now().After(a.by) }

// send lets what is held go. The lock is held.
func (a *answer) send() {
	a.flushed = true
	if !a.told {
		a.told = true
		a.tell()
	}
	a.cond.Broadcast()
}

// Flush, and FlushError and SetWriteDeadline, are what an http.ResponseController
// asks for.
func (a *answer) Flush() { _ = a.FlushError() }

func (a *answer) FlushError() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.begin(http.StatusOK)
	a.send()
	if a.gone {
		return errGone
	}
	return nil
}

func (a *answer) SetWriteDeadline(t time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.by = t
	if !t.IsZero() {
		// Whoever waits is woken to see that it is too late.
		time.AfterFunc(time.Until(t)+time.Millisecond, a.cond.Broadcast)
	}
	a.cond.Broadcast()
	return nil
}

func (a *answer) SetReadDeadline(time.Time) error { return nil }

// finish is the handler having returned.
func (a *answer) finish() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.begin(http.StatusOK)
	if !a.told && !a.headOnly && !a.bodiless() && a.head.Get("Content-Length") == "" {
		a.head.Set("Content-Length", strconv.Itoa(len(a.held)))
	}
	a.done = true
	a.send()
}

// broke is the handler having panicked: an answer not begun is an error, and
// one that was is cut off, so that nobody takes the half for the whole.
func (a *answer) broke() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.told {
		a.began, a.status, a.held = true, http.StatusInternalServerError, nil
		a.head = http.Header{"Content-Type": {"text/plain; charset=utf-8"}}
		a.done = true
	} else {
		a.broken = true
	}
	a.send()
}

// start is the answer as the platform is given it. The lock is held.
func (a *answer) start(cancel func()) js.Value {
	var head []any
	for k, vs := range a.head {
		switch k {
		// The platform's own, about its connection.
		case "Connection", "Transfer-Encoding", "Keep-Alive", "Date":
			continue
		}
		for _, v := range vs {
			head = append(head, k, v)
		}
	}
	var next, end js.Func
	over := sync.OnceFunc(func() {
		cancel()
		// Not from within themselves.
		go func() { next.Release(); end.Release() }()
	})
	next = js.FuncOf(func(js.Value, []js.Value) any {
		return promise(func(ok, no func(any)) {
			p, last, err := a.piece()
			switch {
			case err != nil:
				no(js.Global().Get("Error").New(err.Error()))
				over()
			case last:
				ok(nil)
				over()
			default:
				u := js.Global().Get("Uint8Array").New(len(p))
				js.CopyBytesToJS(u, p)
				ok(u)
			}
		})
	})
	end = js.FuncOf(func(js.Value, []js.Value) any {
		go func() {
			a.mu.Lock()
			a.gone, a.held = true, nil
			a.cond.Broadcast()
			a.mu.Unlock()
			over()
		}()
		return nil
	})
	return js.ValueOf(map[string]any{"status": a.status, "head": head, "next": next, "end": end,
		"empty": a.headOnly || a.bodiless()})
}

// piece waits for the next piece of the body.
func (a *answer) piece() (p []byte, last bool, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for !(a.flushed && len(a.held) > 0) && !a.done && !a.broken && !a.gone {
		a.cond.Wait()
	}
	switch {
	case a.gone:
		return nil, true, nil
	case len(a.held) > 0:
		p, a.held, a.flushed = a.held, nil, false
		a.cond.Broadcast()
		return p, false, nil
	case a.broken:
		return nil, false, errors.New("the answer broke off")
	}
	return nil, true, nil
}

// promise is a JavaScript promise that do settles, in a goroutine of its own:
// the call that asks for it is JavaScript's one thread, which must not wait.
func promise(do func(ok, no func(any))) js.Value {
	var with js.Func
	with = js.FuncOf(func(_ js.Value, a []js.Value) any {
		yes, no := a[0], a[1]
		go func() {
			defer with.Release()
			do(func(v any) { yes.Invoke(v) }, func(v any) { no.Invoke(v) })
		}()
		return nil
	})
	return js.Global().Get("Promise").New(with)
}

// await is what a promise comes to.
func await(p js.Value) (js.Value, error) {
	type end struct {
		v   js.Value
		err error
	}
	came := make(chan end, 1)
	ok := js.FuncOf(func(_ js.Value, a []js.Value) any { came <- end{v: a[0]}; return nil })
	no := js.FuncOf(func(_ js.Value, a []js.Value) any {
		came <- end{err: errors.New(js.Global().Get("String").Invoke(a[0]).String())}
		return nil
	})
	defer ok.Release()
	defer no.Release()
	p.Call("then", ok, no)
	e := <-came
	return e.v, e.err
}
