// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package idempotency remembers what a write sent with an idempotency key
// answered, so the same write sent again, because the first answer was
// lost, is answered as the first time and not done twice.
//
// # What a key promises
//
// A key is the caller's, kept per scope (who sent it, and through what),
// for a day (TTL):
//
//   - The same key with the same request gets the first answer, without
//     the request being done again.
//   - The same key with another request is refused (ErrOtherRequest): a
//     key names one request, and a client that reuses one has a bug that
//     answering would hide.
//   - Sent while the first is still being done, it waits for the first,
//     and then gets its answer.
//   - A request that failed, or whose answer says nothing was done, is
//     forgotten, so it may be sent again with the same key: a refusal
//     fixed is a legitimate recovery.
//   - A request whose process stopped while it was being done is neither
//     answered nor done again (ErrUnfinished). It may have been done, and
//     only somebody who looks can say.
//
// # Where it is kept
//
// One file per key, named by a digest of its scope and key, and beside it
// the lock that the request holds while it is done. The lock belongs to
// the process (atomicfile), so a process that dies lets it go, and the
// file it left says the request began and did not finish. Answers are
// sealed with the store's keyring when the store has one, bound to their
// key, because an answer can be a record the store keeps sealed.
package idempotency

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/vault"
)

// TTL is how long a key is kept: long enough for a client's retries over
// an outage, short enough that the store does not keep every write's
// answer.
const TTL = 24 * time.Hour

// MaxKey is the longest key taken, in bytes.
const MaxKey = 255

var (
	// ErrOtherRequest is a key sent again with a request other than the one
	// it was first sent with.
	ErrOtherRequest = errors.New("this idempotency key was sent before with another request; " +
		"a key names one request, so send a new key for a new one")
	// ErrUnfinished is a key whose request began and did not finish: the
	// process doing it stopped, so it may have been done.
	ErrUnfinished = errors.New("a request with this idempotency key began and did not finish, " +
		"so it may have been done; look, and send it with a new key if it was not")
)

// Answer is what a request answered, as it is given again.
type Answer struct {
	// Status is an HTTP answer's status, and zero for any other.
	Status int `json:",omitempty"`
	// Type is an HTTP answer's Content-Type.
	Type string `json:",omitempty"`
	// Location is where what the request made is.
	Location string `json:",omitempty"`
	Body     []byte `json:",omitempty"`
}

// entry is one key as it is kept.
type entry struct {
	Scope  string
	Key    string
	Digest string `json:",omitempty"`
	At     time.Time
	// Done says the request finished and Answer (or Sealed) is its answer.
	// An entry that is not done is one whose request is being done, or
	// whose process stopped while it was.
	Done   bool            `json:",omitempty"`
	Answer *Answer         `json:",omitempty"`
	Sealed json.RawMessage `json:",omitempty"`
}

// Store keeps the keys of one store.
type Store struct {
	// Dir holds the keys.
	Dir string
	// Keyring is the store's keyring, which seals answers when the store
	// has one; nil, with no error, when it has none, and the answers are
	// kept in the clear as everything else is. Asked for only when a key
	// is sent, since supplying a keyring can run a command. Nil asks for
	// none.
	Keyring func() (*vault.Keyring, error)
	// Now is injectable for tests.
	Now func() time.Time
}

// swept is when this process last cleared each directory's keys past
// their day, as Unix seconds: kept apart from any one Store, since a host
// makes a Store for each caller it serves.
var swept sync.Map // Dir → *atomic.Int64

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ValidKey reports whether key can be a key: one to MaxKey bytes of
// printable ASCII without spaces, as an HTTP header carries it.
func ValidKey(key string) error {
	if key == "" || len(key) > MaxKey {
		return fmt.Errorf("an idempotency key is 1 to %d characters", MaxKey)
	}
	for i := 0; i < len(key); i++ {
		if key[i] <= ' ' || key[i] > '~' {
			return errors.New("an idempotency key is printable ASCII without spaces")
		}
	}
	return nil
}

// HeaderKey is the key an Idempotency-Key header gives: its value as it is,
// or as a quoted string, the way the IETF draft writes it.
func HeaderKey(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return v
}

// Digest is a request's digest from its parts, each kept apart from the
// next, so two requests are the same only when every part is.
func Digest(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		fmt.Fprintf(h, "%d:", len(p))
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Do does a request once for scope and key.
//
// digest names the request, so the key sent with another is refused;
// empty, any request under the key is the same one (a form's own once-only
// token, whose fields a person may have changed before sending it again).
// do does the request, and says whether its answer is kept: an answer that
// says nothing was done is not, and nor is one that failed. replayed says
// the answer is the first time's, and do was not called.
func (s *Store) Do(scope, key, digest string, do func() (a Answer, keep bool, err error)) (a Answer, replayed bool, err error) {
	if err := ValidKey(key); err != nil {
		return Answer{}, false, err
	}
	var kr *vault.Keyring
	if s.Keyring != nil {
		var err error
		if kr, err = s.Keyring(); err != nil {
			return Answer{}, false, fmt.Errorf("the store's keyring could not be read, so an answer could not be kept sealed: %w", err)
		}
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Answer{}, false, err
	}
	s.sweep()
	name := nameOf(scope, key)
	path := filepath.Join(s.Dir, name+".json")
	unlock, err := lock(filepath.Join(s.Dir, name+".lock"))
	if err != nil {
		return Answer{}, false, err
	}
	defer unlock()

	now := s.now()
	if e, ok := s.read(path, now); ok && e.Scope == scope && e.Key == key {
		switch {
		case digest != "" && e.Digest != digest:
			return Answer{}, false, ErrOtherRequest
		case !e.Done:
			return Answer{}, false, ErrUnfinished
		}
		first, err := answerOf(e, name, kr)
		if err != nil {
			return Answer{}, false, err
		}
		return first, true, nil
	}

	// Written down as begun before it is done, so a process that stops
	// part way leaves a key that says so.
	e := entry{Scope: scope, Key: key, Digest: digest, At: now}
	if err := s.write(path, e); err != nil {
		return Answer{}, false, err
	}
	a, keep, err := do()
	if err != nil || !keep {
		os.Remove(path)
		return a, false, err
	}
	e.Done = true
	if kr != nil {
		b, merr := json.Marshal(a)
		sealed, serr := kr.Seal(b, []byte(name))
		if merr != nil || serr != nil {
			// Not kept in the clear when it cannot be sealed: the key is left
			// unfinished, which a repeat is told, rather than the answer
			// written where the store keeps nothing in the clear.
			return a, false, nil
		}
		if e.Sealed, err = vault.Marshal(sealed); err != nil {
			return a, false, nil
		}
	} else {
		e.Answer = &a
	}
	// The request was done: its answer is given even when it cannot be
	// kept, and the key, left unfinished, tells a repeat it may have been.
	_ = s.write(path, e)
	return a, false, nil
}

// nameOf is the file name a key is kept under.
func nameOf(scope, key string) string {
	sum := sha256.Sum256([]byte(scope + "\x00" + key))
	return hex.EncodeToString(sum[:])
}

// read is the key kept at path, when it is there and not past its day.
func (s *Store) read(path string, now time.Time) (entry, bool) {
	b, err := atomicfile.Read(path)
	if err != nil {
		return entry{}, false
	}
	var e entry
	if json.Unmarshal(b, &e) != nil || now.Sub(e.At) >= TTL {
		return entry{}, false
	}
	return e, true
}

func (s *Store) write(path string, e entry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

// answerOf is a done key's answer, opened when it was sealed.
func answerOf(e entry, name string, kr *vault.Keyring) (Answer, error) {
	if e.Answer != nil {
		return *e.Answer, nil
	}
	if len(e.Sealed) == 0 {
		return Answer{}, nil
	}
	if kr == nil {
		return Answer{}, errors.New("the first answer to this idempotency key is sealed, and no key to open it was supplied")
	}
	sealed, err := vault.Unmarshal(e.Sealed)
	if err != nil {
		return Answer{}, err
	}
	b, err := kr.Open(sealed, []byte(name))
	if err != nil {
		return Answer{}, err
	}
	var a Answer
	return a, json.Unmarshal(b, &a)
}

// lock takes the lock at path, as one that may be removed while it is
// waited for: taken, it is the lock only if the path still names the file
// that was locked, and otherwise it is taken again.
func lock(path string) (func(), error) {
	for {
		f, err := atomicfile.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		if err := atomicfile.LockFile(f); err != nil {
			f.Close()
			return nil, err
		}
		held, herr := f.Stat()
		named, nerr := os.Stat(path)
		if herr == nil && nerr == nil && os.SameFile(held, named) {
			return func() {
				atomicfile.UnlockFile(f)
				f.Close()
			}, nil
		}
		atomicfile.UnlockFile(f)
		f.Close()
		if herr != nil {
			return nil, herr
		}
	}
}

// sweep clears keys past their day, at most once an hour in a process.
// Each is cleared holding its lock, so a key in use is never cleared.
func (s *Store) sweep() {
	now := s.now()
	v, _ := swept.LoadOrStore(s.Dir, new(atomic.Int64))
	at := v.(*atomic.Int64)
	last := at.Load()
	if now.Unix()-last < int64(time.Hour/time.Second) || !at.CompareAndSwap(last, now.Unix()) {
		return
	}
	names, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, d := range names {
		name, ok := strings.CutSuffix(d.Name(), ".lock")
		if !ok {
			continue
		}
		// A lock is made when its key is first used, so one younger than a
		// day has no key past its day.
		if info, err := d.Info(); err != nil || now.Sub(info.ModTime()) < TTL {
			continue
		}
		lockPath := filepath.Join(s.Dir, d.Name())
		unlock, err := lock(lockPath)
		if err != nil {
			continue
		}
		path := filepath.Join(s.Dir, name+".json")
		if _, fresh := s.read(path, now); !fresh {
			os.Remove(path)
			os.Remove(lockPath)
		}
		unlock()
	}
}
