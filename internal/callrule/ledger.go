// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package callrule

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// Ledger keeps what went out, for the rules that count.
type Ledger interface {
	// Count hands decide what each tally's counter holds within its
	// window, leaving out the call named id, and when decide says so
	// writes the call into each of them that is not only read. One caller
	// at a time, from the reading to the writing, in this process and
	// every other.
	Count(asks []Tally, id string, now time.Time, decide func([]Sum) bool) error
}

// event is one call that went out.
type event struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Adds string    `json:"adds,omitempty"`
}

// sumOf is what events hold within a window that ends now.
//
// One dated after now is counted: a clock set back is not a way to be
// forgotten.
func sumOf(events []event, within time.Duration, id string, now time.Time) (Sum, error) {
	s := Sum{Total: new(big.Rat)}
	for _, e := range events {
		if e.ID == id || within != 0 && now.Sub(e.At) >= within {
			continue
		}
		s.Calls++
		if e.Adds != "" {
			d, err := ParseDecimal(e.Adds)
			if err != nil {
				return s, err
			}
			s.Total.Add(s.Total, d.rat())
		}
	}
	return s, nil
}

// farthest is how far back a counter is asked about by any of the tallies
// asked together: two rules may count the same calls, three an hour and ten
// a day, and what the hour is done with the day still needs.
func farthest(asks []Tally, t Tally) time.Duration {
	far := t.Within
	for _, o := range asks {
		if o.Agent != t.Agent || o.Counter != t.Counter || o.Key != t.Key || far == 0 {
			continue
		}
		if o.Within == 0 || o.Within > far {
			far = o.Within
		}
	}
	return far
}

// with is events with a call added, once, and those past within left out.
func with(events []event, t Tally, within time.Duration, id string, now time.Time) []event {
	var out []event
	for _, e := range events {
		if e.ID != id && (within == 0 || now.Sub(e.At) < within) {
			out = append(out, e)
		}
	}
	return append(out, event{ID: id, At: now.UTC(), Adds: t.Adds})
}

// Memory is a ledger that ends with the process: for a replay of calls
// already made, and an evaluation, whose calls are made up.
type Memory struct {
	mu     sync.Mutex
	events map[Tally][]event
}

// place is a tally's counter and key alone.
func (t Tally) place() Tally { return Tally{Agent: t.Agent, Counter: t.Counter, Key: t.Key} }

// Count is Ledger's.
func (m *Memory) Count(asks []Tally, id string, now time.Time, decide func([]Sum) bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.events == nil {
		m.events = map[Tally][]event{}
	}
	var sofar []Sum
	for _, t := range asks {
		s, err := sumOf(m.events[t.place()], t.Within, id, now)
		if err != nil {
			return err
		}
		sofar = append(sofar, s)
	}
	if !decide(sofar) {
		return nil
	}
	for _, t := range asks {
		if t.Reads {
			continue
		}
		m.events[t.place()] = with(m.events[t.place()], t, farthest(asks, t), id, now)
	}
	return nil
}

// Files is the ledger on disk, a file to a counter's key:
//
//	DIR/key
//	DIR/agent-id/counter-id/ab/abcdef….json
//
// A key is somebody's order or account, so it is kept as an HMAC under the
// ledger's own secret and never as itself. Only the file of the key asked
// about is read, so a call costs the same after a million others.
type Files struct{ Dir string }

// counterFile is one key's events, with the counter's own words so a person
// can be shown what is counted.
type counterFile struct {
	Agent   string `json:"agent"`
	Counter string `json:"counter"`
	// Within is the window it was last counted under, in seconds, so what
	// is past it can be swept; zero is for ever.
	Within int64   `json:"within_seconds,omitempty"`
	Events []event `json:"events"`
}

// idOf is a short name for a directory.
func idOf(kind, name string) string {
	sum := sha256.Sum256([]byte("quilzo.callrule." + kind + ".v1\x00" + name))
	return hex.EncodeToString(sum[:10])
}

func (f *Files) agentDir(agent string) string { return filepath.Join(f.Dir, idOf("agent", agent)) }

func (f *Files) path(secret []byte, t Tally) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("quilzo.callrule.key.v1\x00" + t.Counter + "\x00" + t.Key))
	k := hex.EncodeToString(mac.Sum(nil)[:16])
	return filepath.Join(f.agentDir(t.Agent), idOf("counter", t.Counter), k[:2], k+".json")
}

func readCounter(p string) (counterFile, error) {
	var c counterFile
	b, err := atomicfile.Read(p)
	if errors.Is(err, fs.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("a count does not read: %w", err)
	}
	return c, nil
}

func writeCounter(p string, c counterFile) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(p, append(b, '\n'), 0o600)
}

func (f *Files) lock() (func(), error) {
	if err := os.MkdirAll(f.Dir, 0o700); err != nil {
		return nil, err
	}
	return atomicfile.Lock(filepath.Join(f.Dir, ".lock"))
}

const secretLen = 32

// secret is what keys are kept under, made the first time anything is
// counted. One missing beside counts already kept is an error and not a
// new one: under another secret every count would read as nothing, and
// every rule here as met.
func (f *Files) secret() ([]byte, error) {
	p := filepath.Join(f.Dir, "key")
	b, err := atomicfile.Read(p)
	if err == nil {
		if len(b) != secretLen {
			return nil, errors.New("the secret counts are kept under is not whole")
		}
		return b, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.IsDir() {
			return nil, errors.New("the secret counts are kept under is gone, so none of them can be found")
		}
	}
	b = make([]byte, secretLen)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, atomicfile.Write(p, b, 0o600)
}

// Count is Ledger's.
func (f *Files) Count(asks []Tally, id string, now time.Time, decide func([]Sum) bool) error {
	unlock, err := f.lock()
	if err != nil {
		return err
	}
	defer unlock()
	secret, err := f.secret()
	if err != nil {
		return err
	}
	var sofar []Sum
	held := make([]counterFile, len(asks))
	for i, t := range asks {
		if held[i], err = readCounter(f.path(secret, t)); err != nil {
			return err
		}
		s, err := sumOf(held[i].Events, t.Within, id, now)
		if err != nil {
			return err
		}
		sofar = append(sofar, s)
	}
	if !decide(sofar) {
		return nil
	}
	// A failure part of the way leaves some counted and the call not made,
	// which errs toward refusing the next.
	for i, t := range asks {
		if t.Reads {
			continue
		}
		far := farthest(asks, t)
		if err := writeCounter(f.path(secret, t), counterFile{Agent: t.Agent, Counter: t.Counter,
			Within: int64(far / time.Second), Events: with(held[i].Events, t, far, id, now)}); err != nil {
			return err
		}
	}
	return nil
}

var reCounterFile = lazyre.New(`^[0-9a-f]{32}\.json$`)

// each hands every key's file under dir to do. Without the lock: a file is
// replaced whole, so each reads as it was or as it is, and a run is not
// held up while a million are read.
func each(dir string, do func(path string, c counterFile) error) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil || d.IsDir() || !reCounterFile.MatchString(d.Name()) {
			return err
		}
		c, err := readCounter(p)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		return do(p, c)
	})
}

// Counter is what one rule's count holds now, over every key.
type Counter struct {
	// Keys is how many have any, and Calls and Total what they come to;
	// Most is the most calls, and MostTotal the largest sum, of any one.
	Keys, Calls, Most int
	Total, MostTotal  Decimal
}

// Standing is what each of an agent's counting rules holds within its
// window, by the rule's name.
func (f *Files) Standing(agent string, rules []Rule, now time.Time) (map[string]Counter, error) {
	byCounter := map[string][]Rule{}
	out := map[string]Counter{}
	for _, r := range rules {
		if r.Counts() {
			byCounter[r.counterName()] = append(byCounter[r.counterName()], r)
			out[r.Name] = Counter{}
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	err := each(f.agentDir(agent), func(_ string, c counterFile) error {
		for _, r := range byCounter[c.Counter] {
			s, err := sumOf(c.Events, r.window(), "", now)
			if err != nil {
				return err
			}
			if s.Calls == 0 {
				continue
			}
			o := out[r.Name]
			o.Keys++
			o.Calls += s.Calls
			o.Most = max(o.Most, s.Calls)
			o.Total = Decimal{new(big.Rat).Add(o.Total.rat(), s.Total)}
			if s.Total.Cmp(o.MostTotal.rat()) > 0 {
				o.MostTotal = Decimal{s.Total}
			}
			out[r.Name] = o
		}
		return nil
	})
	return out, err
}

// Stands is where a rule's count is, in words, or nothing for a rule that
// counts nothing. It names no key: a key is somebody's order or account.
func (r Rule) Stands(c Counter) string {
	if !r.Counts() {
		return ""
	}
	if c.Calls == 0 {
		return "nothing counted yet"
	}
	most := ""
	switch {
	case r.AtMost != nil:
		most = strconv.Itoa(c.Most) + " of " + strconv.Itoa(r.AtMost.Calls)
	case r.Total != nil:
		most = c.MostTotal.String() + " of " + r.Total.Max.String()
	case r.Once != nil:
		return strconv.Itoa(c.Keys) + " counted" + perWords(r.Once.Per)
	}
	if len(r.key()) == 0 {
		return most
	}
	return strconv.Itoa(c.Keys) + " counted" + perWords(r.key()) + "; the most for one is " + most
}

// Release takes one call out of every count that holds it, and answers how
// many did: a person has found that it did not do what it was counted for.
// Whoever's counts they are: a delegate's call counts with its supervisor's
// as well as its own.
func (f *Files) Release(id string) (int, error) { return f.release(f.Dir, id) }

// ReleaseOf is Release within the counts kept for one agent.
func (f *Files) ReleaseOf(agent, id string) (int, error) { return f.release(f.agentDir(agent), id) }

func (f *Files) release(dir, id string) (int, error) {
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	unlock, err := f.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	n := 0
	err = each(dir, func(p string, c counterFile) error {
		var kept []event
		for _, e := range c.Events {
			if e.ID != id {
				kept = append(kept, e)
			}
		}
		if len(kept) == len(c.Events) {
			return nil
		}
		n++
		if len(kept) == 0 {
			return os.Remove(p)
		}
		c.Events = kept
		return writeCounter(p, c)
	})
	return n, err
}

// Forget removes every count kept for an agent.
func (f *Files) Forget(agent string) error {
	if _, err := os.Stat(f.agentDir(agent)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	unlock, err := f.lock()
	if err != nil {
		return err
	}
	defer unlock()
	return os.RemoveAll(f.agentDir(agent))
}

// Sweep removes the files whose every call is past the window they were
// counted under, and answers how many.
func (f *Files) Sweep(now time.Time) (int, error) {
	var past []string
	if err := each(f.Dir, func(p string, c counterFile) error {
		if c.past(now) {
			past = append(past, p)
		}
		return nil
	}); err != nil || len(past) == 0 {
		return 0, err
	}
	unlock, err := f.lock()
	if err != nil {
		return 0, err
	}
	defer unlock()
	n := 0
	for _, p := range past {
		// Asked again now nothing else can write: a call may have been
		// counted there since.
		if c, err := readCounter(p); err != nil || !c.past(now) {
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return n, err
		}
		n++
		// Empty now, or not removed.
		_ = os.Remove(filepath.Dir(p))
	}
	return n, nil
}

// past says every call it holds is past the window it was counted under.
func (c counterFile) past(now time.Time) bool {
	if c.Within == 0 {
		return false
	}
	for _, e := range c.Events {
		if now.Sub(e.At) < time.Duration(c.Within)*time.Second {
			return false
		}
	}
	return true
}
