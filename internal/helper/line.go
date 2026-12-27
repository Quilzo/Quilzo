// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package helper

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/httpsig"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Pair is an online Quilzo this computer helps, as this computer keeps it.
type Pair struct {
	// Address is the office's, and Site its name as it said it.
	Address string `json:"address"`
	Site    string `json:"site"`
	// Key is this computer's half of the pair's key, and never leaves it.
	Key ed25519.PrivateKey `json:"key"`
	// May is what this computer does for it.
	May    []string  `json:"may,omitempty"`
	Joined time.Time `json:"joined"`
	By     string    `json:"by"`
	// Last is the highest job it was given. None at or below it is done.
	Last int64 `json:"last,omitempty"`
}

// ID is what this computer is known by at the office: its key's digest.
func (p Pair) ID() string {
	pub, _ := p.Key.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:16])
}

// Lets says whether this computer was told it may do a thing.
func (p Pair) Lets(need string) bool { return slices.Contains(p.May, need) }

// Host is the office's address without what every address begins with.
func (p Pair) Host() string {
	if u, err := url.Parse(p.Address); err == nil {
		return u.Host
	}
	return p.Address
}

// Pairs is this computer's file of them.
type Pairs struct{ Path string }

type pairsFile struct {
	Helping []Pair `json:"helping,omitempty"`
}

// All are those this computer helps.
func (s Pairs) All() ([]Pair, error) {
	var out []Pair
	err := atomicfile.Update(s.Path, func(f *pairsFile) error { out = f.Helping; return atomicfile.ErrUnchanged })
	return out, err
}

// At is the one at an address.
func (s Pairs) At(address string) (Pair, error) {
	all, err := s.All()
	if err != nil {
		return Pair{}, err
	}
	address, err = Address(address)
	if err != nil {
		return Pair{}, err
	}
	for _, p := range all {
		if p.Address == address {
			return p, nil
		}
	}
	return Pair{}, fmt.Errorf("this computer does not help %s", address)
}

// put keeps a pair, in place of another at the same address.
func (s Pairs) put(p Pair) error {
	return atomicfile.Update(s.Path, func(f *pairsFile) error {
		f.Helping = append(slices.DeleteFunc(f.Helping, func(o Pair) bool { return o.Address == p.Address }), p)
		return nil
	})
}

// Change changes one, as it is kept now.
func (s Pairs) Change(id string, change func(*Pair)) error {
	return atomicfile.Update(s.Path, func(f *pairsFile) error {
		for i := range f.Helping {
			if f.Helping[i].ID() == id {
				change(&f.Helping[i])
				return nil
			}
		}
		return ErrGone
	})
}

// Drop forgets one, and its key with it.
func (s Pairs) Drop(id string) error {
	return atomicfile.Update(s.Path, func(f *pairsFile) error {
		n := len(f.Helping)
		f.Helping = slices.DeleteFunc(f.Helping, func(o Pair) bool { return o.ID() == id })
		if len(f.Helping) == n {
			return atomicfile.ErrUnchanged
		}
		return nil
	})
}

// Address is an office's address as it is kept: https and a host, or http to
// this machine itself, where a certificate would say nothing.
func Address(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.User != nil {
		return "", errors.New("give the address you open your online Quilzo at, such as https://office.example.com")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && Loopback(u.Hostname())) {
		return "", errors.New("the address has to begin with https://, so nobody on the way can read or change what is said")
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

// Loopback says a host is this machine.
func Loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

// Peek asks an office what a code is for, without using it.
func Peek(ctx context.Context, c *http.Client, address, code string) (Office, error) {
	var o Office
	l := &Line{Pair: Pair{Address: address}, Client: c}
	err := l.post(ctx, JoinPath, joining{Code: code}, &o)
	if o.Site = plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(o.Site)), " "), 100, "…"); o.Site == "" {
		o.Site = Pair{Address: address}.Host()
	}
	return o, err
}

// Join uses the code: it makes the pair's key here, gives the office its
// public half, and keeps the pair.
func (s Pairs) Join(ctx context.Context, c *http.Client, address, code, name, by string, may []string) (Pair, error) {
	at, err := Address(address)
	if err != nil {
		return Pair{}, err
	}
	o, err := Peek(ctx, c, at, code)
	if err != nil {
		return Pair{}, err
	}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Pair{}, err
	}
	p := Pair{Address: at, Site: o.Site, Key: key, May: Known(may), Joined: time.Now().UTC(), By: by}
	l := &Line{Pair: p, Client: c}
	var joined Office
	if err := l.post(ctx, JoinPath, joining{Code: code, Key: pub, Name: name, May: p.May}, &joined); err != nil {
		return Pair{}, err
	}
	if joined.ID != p.ID() {
		return Pair{}, errors.New("the online Quilzo answered for another computer. Nothing was joined here")
	}
	return p, s.put(p)
}

// Line is this computer asking one office for work.
type Line struct {
	Pair   Pair
	Client *http.Client
	// Kept is where the pair is kept, which is looked at again for each job:
	// what was ticked a moment ago is what holds.
	Kept Pairs
	// Do does a job. ctx ends when nobody waits for it any more.
	Do func(ctx context.Context, p Pair, j Job) (any, error)
	// Said is told when the line changes: joined and asking, or why not.
	Said func(up bool, why string)

	mu    sync.Mutex
	skew  time.Duration // how far the office's clock is ahead of this one
	doing map[int64]context.CancelFunc
	wg    sync.WaitGroup
}

// atOnce is how many jobs are done at the same time.
const atOnce = 4

// Work asks for work and does it, until ctx ends or the office says this
// computer is not joined, which is ErrGone.
func (l *Line) Work(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	// Whatever is going on ends with the line: a computer that was taken away
	// does nothing more.
	defer l.wg.Wait()
	defer cancel()
	l.doing = map[int64]context.CancelFunc{}
	id := l.Pair.ID()
	said, up := false, false
	tell := func(now bool, why string) {
		if l.Said != nil && (!said || now != up) {
			l.Said(now, why)
		}
		said, up = true, now
	}
	for fails := 0; ; {
		all, err := l.Kept.All()
		if err != nil {
			return err
		}
		at := slices.IndexFunc(all, func(p Pair) bool { return p.ID() == id })
		if at < 0 {
			return ErrGone
		}
		l.Pair = all[at]
		ask := asking{Last: l.Pair.Last, May: l.Pair.May}
		l.mu.Lock()
		for n := range l.doing {
			ask.Doing = append(ask.Doing, n)
		}
		l.mu.Unlock()
		slices.Sort(ask.Doing)
		// By the clock on the wall, which goes on while the computer sleeps
		// and the program's own does not.
		asked := time.Now().Round(0)
		var got given
		err = l.post(ctx, NextPath, ask, &got)
		wait := time.Duration(0)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, ErrGone):
			return err
		case err != nil:
			tell(false, err.Error())
			fails++
			wait = min(time.Duration(1<<min(fails, 6))*time.Second, time.Minute)
		default:
			fails = 0
			tell(true, "")
			wait = min(time.Duration(max(got.Wait, 0))*time.Second, 10*time.Minute)
		}
		l.mu.Lock()
		for _, n := range got.Stop {
			if stop := l.doing[n]; stop != nil {
				stop()
			}
		}
		l.mu.Unlock()
		for _, j := range got.Jobs {
			l.begin(ctx, j, got.Now, asked)
		}
		if wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			}
		}
	}
}

// begin does one job, unless it was seen before or its time is over.
func (l *Line) begin(ctx context.Context, j Job, office, asked time.Time) {
	left := j.By.Sub(office)
	if office.IsZero() || left <= 0 || time.Now().Round(0).Sub(asked) > left+Hold {
		return
	}
	l.mu.Lock()
	full := len(l.doing) >= maxQueued
	l.mu.Unlock()
	fresh := false
	// Written down before it is begun: a program that is started again in the
	// middle does not do it twice.
	err := l.Kept.Change(l.Pair.ID(), func(p *Pair) {
		if fresh = j.N > p.Last; fresh {
			p.Last = j.N
		}
	})
	if err != nil || !fresh || full {
		return
	}
	jctx, cancel := context.WithTimeout(ctx, min(time.Duration(max(j.Long, 1))*time.Second, MaxLong))
	l.mu.Lock()
	l.doing[j.N] = cancel
	l.mu.Unlock()
	l.wg.Go(func() {
		defer func() { cancel(); l.mu.Lock(); delete(l.doing, j.N); l.mu.Unlock() }()
		a := answer{N: j.N}
		out, err := l.done(jctx, j)
		if err == nil {
			a.Out, err = json.Marshal(out)
		}
		if err == nil && len(a.Out) > MaxBody-(64<<10) {
			a.Out, err = nil, errors.New("what came of it is too much to send at once")
		}
		if err != nil {
			a.Err = plaintext.Clip(err.Error(), 4000, "…")
		}
		// It is still among what is being done until the office has it, so it
		// is not taken for one that was lost.
		for try := 0; try < 4; try++ {
			var ok struct{}
			err := l.post(ctx, AnswerPath, a, &ok)
			if err == nil || errors.Is(err, ErrGone) || ctx.Err() != nil {
				return
			}
			select {
			case <-time.After(time.Duration(1<<try) * time.Second):
			case <-ctx.Done():
			}
		}
	})
}

// done is Do, with a fault in it kept from ending the program.
func (l *Line) done(ctx context.Context, j Job) (out any, err error) {
	defer func() {
		if p := recover(); p != nil {
			out, err = nil, fmt.Errorf("a fault in Quilzo on your computer: %v", p)
		}
	}()
	return l.Do(ctx, l.Pair, j)
}

// post signs and sends one request, and reads what it is answered. A clock
// that is off is set by the office's, and the request signed again.
func (l *Line) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	for try := 0; ; try++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, l.Pair.Address+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "quilzo-computer")
		if l.Pair.Key != nil && path != JoinPath {
			var once [16]byte
			_, _ = rand.Read(once[:]) // which never fails
			req.Header.Set(onceHeader, hex.EncodeToString(once[:]))
			httpsig.SetContentDigest(req, body)
			l.mu.Lock()
			now := time.Now().Add(l.skew)
			l.mu.Unlock()
			if err := httpsig.Sign(req, l.Pair.ID(), httpsig.Ed25519, l.Pair.Key, signedParts, now); err != nil {
				return err
			}
		}
		resp, err := l.Client.Do(req)
		if err != nil {
			return fmt.Errorf("%s could not be reached: %w", l.Pair.Host(), err)
		}
		said, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+(1<<20)))
		_ = resp.Body.Close()
		if err != nil {
			return fmt.Errorf("%s could not be reached: %w", l.Pair.Host(), err)
		}
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(said, out); err != nil {
				return fmt.Errorf("%s did not answer as a Quilzo does", l.Pair.Host())
			}
			return nil
		}
		var no refusal
		if json.Unmarshal(said, &no) != nil || no.Error == "" {
			return fmt.Errorf("%s did not answer as a Quilzo does (%d)", l.Pair.Host(), resp.StatusCode)
		}
		if no.Gone {
			return ErrGone
		}
		if !no.Again || try == 2 {
			return errors.New(plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(no.Error)), " "), 200, "…"))
		}
		l.mu.Lock()
		l.skew = time.Until(no.Now)
		l.mu.Unlock()
		// Signatures say the time in whole seconds, and one from before the
		// office started is not taken.
		select {
		case <-time.After(1100 * time.Millisecond):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Site is the site an office opened to this computer, asked for its pages over
// the line: what a browser drawing them here is answered by.
func (l *Line) Site(n int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "a page that is being drawn is only read", http.StatusForbidden)
			return
		}
		var got pageSaid
		if err := l.post(r.Context(), PagePath, pageAsk{Door: n, Head: r.Method == http.MethodHead, URL: r.URL.RequestURI()}, &got); err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		for k, v := range got.Head {
			w.Header()[http.CanonicalHeaderKey(k)] = v
		}
		if got.Status < 100 || got.Status > 599 {
			got.Status = http.StatusBadGateway
		}
		w.WriteHeader(got.Status)
		_, _ = w.Write(got.Body)
	})
}

// Leave tells the office this computer does not help it any more, and forgets
// the pair here whatever it answers.
func (s Pairs) Leave(ctx context.Context, c *http.Client, p Pair) error {
	l := &Line{Pair: p, Client: c}
	var ok struct{}
	err := l.post(ctx, LeavePath, struct{}{}, &ok)
	if errors.Is(err, ErrGone) {
		err = nil
	}
	return errors.Join(s.Drop(p.ID()), err)
}
