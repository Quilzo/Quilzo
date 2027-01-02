// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package beside runs the web studio as a program of its own beside this
// one, and ends it with this one.
//
// The studio is large and is needed only while a web app is made, so it is
// not a part of the program that is always there: its memory comes back when
// it ends. The two speak over the studio's own input and output, which no
// other program can hear:
//
//	studio: {"ready":true,"studio":"http://localhost:PORT","site":"http://localhost:PORT","open":"http://localhost:PORT/desk/SECRET"}
//	    or: {"error":"one plain sentence"}
//	here:   {"open":"/path"}
//	studio: {"open":"http://localhost:PORT/desk/SECRET"}
//
// An address to open signs in whoever opens it, once and for a minute. It is
// never written down here. When the studio's input ends, it saves what it is
// doing and stops, so it stops as well when this program is cut off.
package beside

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Studio says what is run and where.
type Studio struct {
	// Exe is the program and Args what it is told.
	Exe  string
	Args []string
	// Dir is the folder it works in, which is made when it is not there.
	Dir string
	// Log is a file for what it says of faults. It is written anew each time.
	Log string
	// Sum is the program's SHA-256 in hexadecimal, where it is known: a file
	// of the same name that is another is not started.
	Sum string
	// Ready is how long it may take to answer the first time, and Answer how
	// long for one more address.
	Ready, Answer time.Duration
	// Browse opens a page in the person's own browser when the studio asks
	// for it. The studio cannot: what it starts is inside its fence, and a
	// browser would be closed with it.
	Browse func(url string)
	// Again starts the studio once more, when it asks for that.
	Again func()
}

const (
	usualReady = 2 * time.Minute  // the first time on a slow computer, with everything still to be made
	usualOpen  = 15 * time.Second // for one more address
	usualStop  = 5 * time.Second  // to save what it is doing
	maxLine    = 64 << 10
	maxPath    = 32 << 10
)

// Running is the studio while it runs.
type Running struct {
	// Studio and Site are where the two answer, and First the address that
	// opens the studio.
	Studio, Site, First string

	cmd   *exec.Cmd
	in    io.WriteCloser
	fence fence
	lines chan answer
	// browse opens a page in the person's browser, and again has the studio
	// started anew.
	browse func(url string)
	again  func()
	busy   atomic.Bool
	answer time.Duration
	done   chan struct{}

	ask  sync.Mutex // one question at a time
	stop sync.Once
}

// answer is one line of the studio's.
type answer struct {
	Ready  bool   `json:"ready"`
	Studio string `json:"studio"`
	Site   string `json:"site"`
	Open   string `json:"open"`
	Error  string `json:"error"`
	// Browse is the one thing it asks for by itself: that the person's own
	// browser opens a page, where they sign in somewhere.
	Browse string `json:"browse"`
	// Busy is that it is sending something that should come to its end, and
	// Again that it has to be started anew to show what it was given.
	Busy  *bool `json:"busy"`
	Again bool  `json:"again"`
}

// Said is a fault the studio told of itself, in words for the person.
type Said string

func (s Said) Error() string { return string(s) }

// ErrMissing is given when the program is not there, and ErrOther when
// another lies in its place.
var (
	ErrMissing = errors.New("the studio's program is not there")
	ErrOther   = errors.New("the studio's program is another than it should be")
	// errSilent is one that runs and does not answer.
	errSilent = errors.New("the studio did not answer in time")
)

// Is says whether a file is the program with this SHA-256.
func Is(file io.Reader, sum string) bool {
	h := sha256.New()
	_, err := io.Copy(h, file)
	return err == nil && strings.EqualFold(hex.EncodeToString(h.Sum(nil)), sum)
}

// Start runs the studio and waits until it answers.
func (s Studio) Start(ctx context.Context) (*Running, error) {
	if fi, err := os.Stat(s.Exe); err != nil || !fi.Mode().IsRegular() {
		return nil, ErrMissing
	}
	if s.Sum != "" {
		f, err := hold(s.Exe) // and nobody changes it until it has started
		if err != nil {
			return nil, err
		}
		defer f.Close()
		if !Is(f, s.Sum) {
			return nil, ErrOther
		}
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, err
	}
	if s.Ready <= 0 {
		s.Ready = usualReady
	}
	if s.Answer <= 0 {
		s.Answer = usualOpen
	}
	r := &Running{cmd: exec.Command(s.Exe, s.Args...), lines: make(chan answer, 4), browse: s.Browse, again: s.Again, answer: s.Answer, done: make(chan struct{})} // #nosec G204 -- this program's own second half
	r.cmd.Dir = s.Dir
	if s.Log != "" {
		if f, err := atomicfile.OpenFile(s.Log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil {
			defer f.Close()
			r.cmd.Stderr = f
		}
	}
	in, err := r.cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := r.cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	r.in = in
	if err := r.fence.start(r.cmd); err != nil {
		return nil, fmt.Errorf("the studio does not start: %w", err)
	}
	heard := make(chan struct{})
	go func() { defer close(heard); r.listen(out) }()
	go func() {
		// Its output ends with it. What it started may hold the other end
		// for longer, and is not waited for.
		_, _ = r.cmd.Process.Wait()
		select {
		case <-heard:
		case <-time.After(time.Second):
		}
		_ = r.cmd.Wait() // closes the pipes
		r.fence.end()
		close(r.done)
	}()

	wait := time.NewTimer(s.Ready)
	defer wait.Stop()
	select {
	case a := <-r.lines:
		if err := r.greet(a); err != nil {
			r.Stop()
			return nil, err
		}
		return r, nil
	case <-r.done:
		// It may have said why just before.
		select {
		case a := <-r.lines:
			if a.Error != "" {
				return nil, r.greet(a)
			}
		default:
		}
		return nil, errors.New("the studio stopped before it was ready")
	case <-ctx.Done():
		r.Stop()
		return nil, ctx.Err()
	case <-wait.C:
		r.Stop()
		return nil, errSilent
	}
}

var place = lazyre.New(`^http://localhost:[1-9][0-9]{0,4}$`)

// greet takes the studio's first line. It is this program's own second half,
// and still only addresses on this PC are taken from it.
func (r *Running) greet(a answer) error {
	switch {
	case a.Error != "":
		return Said(plain(a.Error))
	case !a.Ready || !place.MatchString(a.Studio) || !place.MatchString(a.Site) || a.Studio == a.Site:
		return errors.New("the studio said something else than where it is")
	}
	r.Studio, r.Site = a.Studio, a.Site
	if !r.opens(a.Open) {
		return errors.New("the studio said something else than how to open it")
	}
	r.First = a.Open
	return nil
}

// opens says whether an address is one of the studio's that open it.
func (r *Running) opens(u string) bool {
	secret, ok := strings.CutPrefix(u, r.Studio+"/desk/")
	return ok && len(secret) >= 20 && len(secret) <= 512 && strings.Trim(secret, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_=") == ""
}

// plain is a sentence from another program, on one line and not endless.
func plain(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)), " ")
	if r := []rune(s); len(r) > 300 {
		s = string(r[:300]) + "…"
	}
	return s
}

func (r *Running) listen(out io.Reader) {
	in := bufio.NewScanner(out)
	in.Buffer(make([]byte, 0, 4096), maxLine)
	for in.Scan() {
		var a answer
		if json.Unmarshal(in.Bytes(), &a) != nil || a == (answer{}) {
			continue // nothing for us
		}
		if a.Browse != "" {
			if r.browse != nil && mayBrowse(a.Browse) {
				go r.browse(a.Browse)
			}
			continue
		}
		if a.Busy != nil {
			r.busy.Store(*a.Busy)
			continue
		}
		if a.Again {
			if r.again != nil {
				go r.again()
			}
			continue
		}
		select {
		case r.lines <- a:
		default: // nobody asked
		}
	}
	_, _ = io.Copy(io.Discard, out) // a line without an end must not hold it up
}

// mayBrowse says whether the studio may have a page opened in the browser: it
// is where people sign in to Cloudflare, and nothing else.
func mayBrowse(address string) bool {
	u, err := url.Parse(address)
	return err == nil && len(address) < 4096 && u.Scheme == "https" && u.Host == "dash.cloudflare.com" && u.User == nil
}

// Open asks for an address that leads to a page of the studio.
func (r *Running) Open(path string) (string, error) {
	if !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") || strings.HasPrefix(path, `/\`) || len(path) > maxPath || strings.ContainsFunc(path, func(c rune) bool { return c < ' ' || c == 0x7f }) {
		return "", errors.New("that is no page of the studio")
	}
	r.ask.Lock()
	defer r.ask.Unlock()
	for len(r.lines) > 0 { // what came too late for whoever asked before
		<-r.lines
	}
	b, err := json.Marshal(map[string]string{"open": path})
	if err != nil {
		return "", err
	}
	if _, err := r.in.Write(append(b, '\n')); err != nil {
		return "", errors.New("the studio stopped")
	}
	wait := time.NewTimer(r.answer)
	defer wait.Stop()
	select {
	case a := <-r.lines:
		switch {
		case a.Error != "":
			return "", Said(plain(a.Error))
		case !r.opens(a.Open):
			return "", errors.New("the studio said something else than how to open it")
		}
		return a.Open, nil
	case <-r.done:
		return "", errors.New("the studio stopped")
	case <-wait.C:
		return "", errSilent
	}
}

// Busy says that it is sending something, and would be cut off.
func (r *Running) Busy() bool { return r.busy.Load() }

// Done is closed when the studio has ended, by itself or not.
func (r *Running) Done() <-chan struct{} { return r.done }

// PID is the number Windows gives the studio.
func (r *Running) PID() int { return r.cmd.Process.Pid }

// Stop has the studio save what it is doing and end, and ends it where it
// does not. It returns when it is gone.
func (r *Running) Stop() {
	r.stop.Do(func() {
		_ = r.in.Close()
		select {
		case <-r.done:
			return
		case <-time.After(usualStop + 500*time.Millisecond):
		}
		r.fence.end()
		_ = r.cmd.Process.Kill()
	})
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
	}
}
