// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"
)

// lazySite is the made site at one person's computer: a program of its own, as
// it is beside every other admin (startcmd.go), run only while somebody looks
// at it.
//
// Its address answers from the start. This holds the port, starts the site
// when the first browser asks, passes the bytes between the two, and ends it
// when nobody has for a while. A person who changes their site for an hour and
// looks at it twice has it in memory twice.
type lazySite struct {
	ln    net.Listener
	start func(port int) *exec.Cmd
	// quiet is how long it is kept after the last browser went.
	quiet time.Duration
	// fresh, when set, is asked before the site hears what a browser asks for,
	// and once a second while one is there, and sees to it that the site shows
	// what is new.
	fresh func()

	mu    sync.Mutex
	run   *siteRunning
	open  int
	idle  *time.Timer
	done  bool
	conns map[net.Conn]bool
	ended chan struct{}
	once  sync.Once
}

type siteRunning struct {
	addr string
	pipe io.Closer
	gone chan struct{}
	cmd  *exec.Cmd
}

func newLazySite(ln net.Listener, start func(port int) *exec.Cmd, fresh func()) *lazySite {
	l := &lazySite{ln: ln, start: start, fresh: fresh, quiet: 5 * time.Minute, conns: map[net.Conn]bool{}, ended: make(chan struct{})}
	go l.accept()
	if fresh != nil {
		go l.keepFresh()
	}
	return l
}

// keepFresh is for a page that is open and waits to be told of a change.
func (l *lazySite) keepFresh() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-l.ended:
			return
		case <-t.C:
		}
		l.mu.Lock()
		looked := l.open > 0
		l.mu.Unlock()
		if looked {
			l.fresh()
		}
	}
}

// deskSiteRun is `quilzo site` on a port of its own, ended by its input. It
// shows the pages as they are now (refHere).
func deskSiteRun(root, templates string) func(int) *exec.Cmd {
	return func(port int) *exec.Cmd {
		exe, err := os.Executable()
		if err != nil {
			exe = os.Args[0]
		}
		cmd := exec.Command(exe, append(siteArgs(), "--root", root, "site", // #nosec G204 -- this program itself
			"--addr", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), "--templates", templates, "--as-it-is")...)
		cmd.Env = append(os.Environ(), stopWithParentEnv+"=1", "GOGC=50", "GOMEMLIMIT=64MiB")
		cmd.Stderr = os.Stderr
		hidden(cmd)
		return cmd
	}
}

func (l *lazySite) accept() {
	for {
		c, err := l.ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		go l.serve(c)
	}
}

// serve carries one connection.
func (l *lazySite) serve(c net.Conn) {
	defer c.Close()
	if !l.come(c) {
		return
	}
	defer l.leave(c)
	at, err := l.running()
	if err != nil {
		fmt.Fprintf(os.Stderr, "  %sthe site did not start: %v%s\n", noteYellow, err, noteReset)
		const page = `<!doctype html><html lang="en"><meta charset="utf-8"><title>Not yet</title><h1>Your web app did not open</h1><p>Load this page again in a moment. If it stays, close Quilzo and open it again.</p></html>`
		_, _ = fmt.Fprintf(c, "HTTP/1.1 503 Service Unavailable\r\nContent-Type: text/html; charset=utf-8\r\nRetry-After: 2\r\nConnection: close\r\nContent-Length: %d\r\n\r\n%s", len(page), page)
		return
	}
	site, err := net.DialTimeout("tcp", at, 5*time.Second)
	if err != nil {
		return
	}
	defer site.Close()
	back := make(chan struct{})
	go func() {
		defer close(back)
		_, _ = io.Copy(c, site)
		// The site said all it will: the browser is told, and may still be
		// sending nothing for as long as it likes.
		_ = c.Close()
	}()
	_, _ = io.Copy(site, heard{c, l.fresh})
	if t, ok := site.(*net.TCPConn); ok {
		_ = t.CloseWrite()
	}
	<-back
}

// heard is what a browser says, with everything fresh before it is passed on.
// A browser asks for one page after the other on one connection, and somebody
// who changed a price and looked again saw the old one for a second.
type heard struct {
	from  io.Reader
	fresh func()
}

func (h heard) Read(b []byte) (int, error) {
	n, err := h.from.Read(b)
	if n > 0 && h.fresh != nil {
		h.fresh()
	}
	return n, err
}

func (l *lazySite) come(c net.Conn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done {
		return false
	}
	l.open++
	l.conns[c] = true
	if l.idle != nil {
		l.idle.Stop()
		l.idle = nil
	}
	return true
}

func (l *lazySite) leave(c net.Conn) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.open--
	delete(l.conns, c)
	if l.open > 0 || l.done || l.run == nil {
		return
	}
	l.idle = time.AfterFunc(l.quiet, func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.open == 0 && l.run != nil {
			_ = l.run.pipe.Close()
			l.run = nil
		}
	})
}

// running is where the site answers, started when it is not running.
func (l *lazySite) running() (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.run != nil {
		select {
		case <-l.run.gone:
			l.run = nil
		default:
			return l.run.addr, nil
		}
	}
	if l.done {
		return "", errors.New("Quilzo is closing")
	}
	// A port the system says is free now, and another when it was not by the
	// time the site asked for it.
	var last error
	for range 3 {
		free, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		at, port := free.Addr().String(), portIn(free)
		_ = free.Close()
		run, err := l.begin(at, port)
		if err == nil {
			l.run = run
			return at, nil
		}
		last = err
	}
	return "", last
}

// begin starts the site and waits until it answers.
func (l *lazySite) begin(at string, port int) (*siteRunning, error) {
	cmd := l.start(port)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	run := &siteRunning{addr: at, pipe: in, gone: make(chan struct{}), cmd: cmd}
	go func() { _ = cmd.Wait(); close(run.gone) }()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for {
		c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", at)
		if err == nil {
			_ = c.Close()
			return run, nil
		}
		select {
		case <-run.gone:
			return nil, errors.New("it ended as it started")
		case <-ctx.Done():
			_ = in.Close()
			return nil, errors.New("it took too long to answer")
		case <-time.After(15 * time.Millisecond):
		}
	}
}

// siteEnds is how long the site has to finish before it is made to.
const siteEnds = 2 * time.Second

// stop ends the site, and is done when it is gone.
func (l *lazySite) stop() {
	l.once.Do(func() {
		defer close(l.ended)
		_ = l.ln.Close()
		l.mu.Lock()
		l.done = true
		run := l.run
		for c := range l.conns {
			_ = c.Close()
		}
		if l.idle != nil {
			l.idle.Stop()
		}
		l.mu.Unlock()
		if run == nil {
			return
		}
		_ = run.pipe.Close()
		select {
		case <-run.gone:
		case <-time.After(siteEnds):
			_ = run.cmd.Process.Kill()
			<-run.gone
		}
	})
	<-l.ended
}
