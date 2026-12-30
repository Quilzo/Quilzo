// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build js

package egress

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"sync"
	"syscall/js"
	"time"
)

// Leaving a program that has no network of its own.
//
// As WebAssembly there are no sockets here: the platform fetches for it, and
// opens a connection when it is asked for one by name (cloud/part.js). A name is
// looked up there and not here, so an address cannot be checked at the moment
// it is dialled. The platform reaches public addresses only, which is what those
// checks are for; an address written as numbers is still checked here.

// Out is how a request leaves this program: the platform makes it. refuses is
// asked first, with the host and port, and says why not.
func Out(_ *http.Transport, refuses func(host string) error) http.RoundTripper {
	return fetched{refuses}
}

type fetched struct{ refuses func(host string) error }

func (f fetched) RoundTrip(r *http.Request) (*http.Response, error) {
	host := r.URL.Host
	if r.URL.Port() == "" {
		port := "443"
		if r.URL.Scheme == "http" {
			port = "80"
		}
		host = net.JoinHostPort(r.URL.Hostname(), port)
	}
	if err := f.refuses(host); err != nil {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, err
	}
	r = r.Clone(r.Context())
	// Whoever asked decides whether a redirect is followed, and checks where
	// it leads.
	r.Header.Set("js.fetch:redirect", "manual")
	return http.DefaultTransport.RoundTrip(r)
}

// dialOut asks the platform for a connection, for what does not speak HTTP: a
// mail server.
func dialOut(ctx context.Context, network, address string) (net.Conn, error) {
	host := js.Global().Get("quilzo")
	if network != "tcp" || host.Type() != js.TypeObject || host.Get("dial").Type() != js.TypeFunction {
		return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("nothing here opens connections")}
	}
	name, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return nil, err
	}
	c, err := settled(ctx, host.Call("dial", name, n))
	if err != nil {
		return nil, &net.OpError{Op: "dial", Net: network, Err: err}
	}
	return &conn{c: c, at: address}, nil
}

// conn is a connection the platform holds: read gives its next piece, or null
// at its end, write takes one, seal encrypts it from here on, and close ends it.
type conn struct {
	c    js.Value
	at   string
	left []byte
	mu   sync.Mutex
	by   time.Time
}

func (c *conn) until() (context.Context, context.CancelFunc) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.by.IsZero() {
		return context.WithCancel(context.Background())
	}
	return context.WithDeadline(context.Background(), c.by)
}

func (c *conn) Read(p []byte) (int, error) {
	if len(c.left) == 0 {
		ctx, done := c.until()
		defer done()
		v, err := settled(ctx, c.c.Call("read"))
		if err != nil {
			return 0, err
		}
		if v.IsNull() || v.IsUndefined() {
			return 0, io.EOF
		}
		c.left = make([]byte, v.Length())
		js.CopyBytesToGo(c.left, v)
	}
	n := copy(p, c.left)
	c.left = c.left[n:]
	return n, nil
}

func (c *conn) Write(p []byte) (int, error) {
	ctx, done := c.until()
	defer done()
	u := js.Global().Get("Uint8Array").New(len(p))
	js.CopyBytesToJS(u, p)
	if _, err := settled(ctx, c.c.Call("write", u)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Seal has the platform encrypt the connection and check whose it is. There is
// no list here of who may vouch for a server, and the platform keeps one.
func (c *conn) Seal() error {
	ctx, done := c.until()
	defer done()
	_, err := settled(ctx, c.c.Call("seal"))
	return err
}

func (c *conn) Close() error { c.c.Call("close"); return nil }

func (c *conn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.by = t
	return nil
}
func (c *conn) SetReadDeadline(t time.Time) error  { return c.SetDeadline(t) }
func (c *conn) SetWriteDeadline(t time.Time) error { return c.SetDeadline(t) }
func (c *conn) LocalAddr() net.Addr                { return at("platform") }
func (c *conn) RemoteAddr() net.Addr               { return at(c.at) }

type at string

func (at) Network() string  { return "tcp" }
func (a at) String() string { return string(a) }

// settled is what a promise comes to, unless ctx ends first.
func settled(ctx context.Context, p js.Value) (js.Value, error) {
	type end struct {
		v   js.Value
		err error
	}
	came := make(chan end, 1)
	var ok, no js.Func
	over := func() { ok.Release(); no.Release() }
	ok = js.FuncOf(func(_ js.Value, a []js.Value) any { came <- end{v: a[0]}; over(); return nil })
	no = js.FuncOf(func(_ js.Value, a []js.Value) any {
		came <- end{err: errors.New(js.Global().Get("String").Invoke(a[0]).String())}
		over()
		return nil
	})
	p.Call("then", ok, no)
	select {
	case e := <-came:
		return e.v, e.err
	case <-ctx.Done():
		return js.Null(), ctx.Err()
	}
}
