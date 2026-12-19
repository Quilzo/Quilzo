// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package idempotency

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/vault"
)

// made counts the requests done, each answering with its count.
type made struct {
	mu sync.Mutex
	n  int
}

func (m *made) do() (Answer, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n++
	return Answer{Status: 201, Location: "/r/" + string(rune('0'+m.n)), Body: []byte(`{"id":"r1"}`)}, true, nil
}

// The same key with the same request is answered as the first time and not
// done again; with another request it is refused; and a key is its scope's.
func TestTheSameRequestIsDoneOnce(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	m := &made{}
	first, replayed, err := s.Do("rest:dana", "k-1", "d1", m.do)
	if err != nil || replayed || first.Location != "/r/1" {
		t.Fatalf("%+v %v %v", first, replayed, err)
	}
	again, replayed, err := s.Do("rest:dana", "k-1", "d1", m.do)
	if err != nil || !replayed || again.Location != "/r/1" || !bytes.Equal(again.Body, first.Body) || m.n != 1 {
		t.Fatalf("sent again: %+v %v %v, done %d times", again, replayed, err, m.n)
	}
	if _, _, err := s.Do("rest:dana", "k-1", "d2", m.do); !errors.Is(err, ErrOtherRequest) || m.n != 1 {
		t.Fatalf("another request under the key: %v, done %d times", err, m.n)
	}
	if _, replayed, err := s.Do("rest:sam", "k-1", "d2", m.do); err != nil || replayed || m.n != 2 {
		t.Fatalf("another caller's key: %v %v", replayed, err)
	}
	// A form's own token: any request under it is the same one.
	s.Do("admin:dana", "once-1", "", m.do)
	if a, replayed, _ := s.Do("admin:dana", "once-1", "", m.do); !replayed || a.Location != "/r/3" || m.n != 3 {
		t.Fatalf("%+v %v", a, replayed)
	}
}

// What failed, or says nothing was done, is forgotten, so the same key may
// be sent again: a refusal put right is a legitimate recovery.
func TestWhatFailedMaySendItsKeyAgain(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	m := &made{}
	if _, _, err := s.Do("mcp:dana", "k", "d", func() (Answer, bool, error) {
		return Answer{}, false, errors.New("refused")
	}); err == nil || err.Error() != "refused" {
		t.Fatal(err)
	}
	if _, _, err := s.Do("mcp:dana", "k", "d", func() (Answer, bool, error) {
		return Answer{Status: 403}, false, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := s.Do("mcp:dana", "k", "d", m.do); err != nil || replayed || m.n != 1 {
		t.Fatalf("%v %v %d", replayed, err, m.n)
	}
}

// A request whose process stopped part way is neither answered nor done
// again: it may have been done.
func TestARequestThatDidNotFinishIsNotDoneAgain(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	func() {
		defer func() { recover() }()
		s.Do("mcp:dana", "k", "d", func() (Answer, bool, error) { panic("the process stopped") })
	}()
	m := &made{}
	if _, _, err := s.Do("mcp:dana", "k", "d", m.do); !errors.Is(err, ErrUnfinished) || m.n != 0 {
		t.Fatalf("%v, done %d times", err, m.n)
	}
	// After its day, the key is free again.
	s.Now = func() time.Time { return time.Now().Add(TTL + time.Minute) }
	if _, replayed, err := s.Do("mcp:dana", "k", "d", m.do); err != nil || replayed || m.n != 1 {
		t.Fatalf("%v %v", replayed, err)
	}
}

// A request sent again while the first is being done waits for it, and
// gets its answer.
func TestARepeatWhileTheFirstIsBeingDoneWaitsForIt(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	m := &made{}
	started, release := make(chan struct{}), make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.Do("rest:dana", "k", "d", func() (Answer, bool, error) {
			close(started)
			<-release
			return m.do()
		})
	}()
	<-started
	got := make(chan bool, 1)
	go func() {
		_, replayed, err := s.Do("rest:dana", "k", "d", m.do)
		got <- replayed && err == nil
	}()
	select {
	case <-got:
		t.Fatal("answered before the first was done")
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	if !<-got || m.n != 1 {
		t.Fatalf("done %d times", m.n)
	}
}

// Keys past their day are cleared, each holding its lock.
func TestKeysPastTheirDayAreCleared(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir}
	m := &made{}
	s.Do("rest:dana", "old", "d", m.do)
	old := time.Now().Add(-TTL - time.Hour)
	for _, f := range []string{nameOf("rest:dana", "old") + ".json", nameOf("rest:dana", "old") + ".lock"} {
		os.Chtimes(filepath.Join(dir, f), old, old)
	}
	s.Now = func() time.Time { return time.Now().Add(TTL + 2*time.Hour) }
	s.Do("rest:dana", "new", "d", m.do)
	if _, err := os.Stat(filepath.Join(dir, nameOf("rest:dana", "old")+".json")); !os.IsNotExist(err) {
		t.Fatalf("a key past its day is kept: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, nameOf("rest:dana", "new")+".json")); err != nil {
		t.Fatal(err)
	}
}

// With a keyring, an answer is sealed, and bound to its key.
func TestAnAnswerIsSealedWhereTheStoreIs(t *testing.T) {
	kr, err := vault.NewKeyring("k1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	s := &Store{Dir: dir, Keyring: func() (*vault.Keyring, error) { return kr, nil }}
	m := &made{}
	s.Do("rest:dana", "k", "d", m.do)
	// Read as what is kept, not searched for two letters: "r1" is in one
	// sealed answer in a dozen by chance, base64 being made of letters and
	// digits, and the body in the clear is base64 too, so it never said it.
	b, _ := os.ReadFile(filepath.Join(dir, nameOf("rest:dana", "k")+".json"))
	var kept map[string]json.RawMessage
	if err := json.Unmarshal(b, &kept); err != nil {
		t.Fatal(err)
	}
	if _, clear := kept["Answer"]; clear || len(kept["Sealed"]) == 0 || bytes.Contains(b, []byte(`"/r/1"`)) {
		t.Fatalf("kept in the clear: %s", b)
	}
	if a, replayed, err := s.Do("rest:dana", "k", "d", m.do); err != nil || !replayed || string(a.Body) != `{"id":"r1"}` {
		t.Fatalf("%+v %v %v", a, replayed, err)
	}
	// A keyring that cannot be read takes no key, rather than keep an
	// answer in the clear.
	broken := &Store{Dir: dir, Keyring: func() (*vault.Keyring, error) { return nil, errors.New("no key supplied") }}
	if _, _, err := broken.Do("rest:dana", "k2", "d", m.do); err == nil || m.n != 1 {
		t.Fatalf("taken with no keyring: %v, done %d times", err, m.n)
	}
	// Moved to another key, it does not open.
	other := filepath.Join(dir, nameOf("rest:sam", "k")+".json")
	os.WriteFile(other, bytes.Replace(b, []byte(`"rest:dana"`), []byte(`"rest:sam"`), 1), 0o600)
	if _, _, err := s.Do("rest:sam", "k", "d", m.do); err == nil {
		t.Fatal("an answer sealed for one key opened under another")
	}
}

func TestWhatIsAKey(t *testing.T) {
	for _, k := range []string{"a", "8e03978e-40d5-43e8-bc93-6894a57f9324", strings.Repeat("x", MaxKey)} {
		if ValidKey(k) != nil {
			t.Errorf("%q refused", k)
		}
	}
	for _, k := range []string{"", "a b", "é", "a\n", strings.Repeat("x", MaxKey+1)} {
		if ValidKey(k) == nil {
			t.Errorf("%q taken", k)
		}
	}
	if HeaderKey(` "abc" `) != "abc" || HeaderKey("abc") != "abc" {
		t.Error("a quoted key is not read as the IETF draft writes it")
	}
	if Digest([]byte("ab"), []byte("c")) == Digest([]byte("a"), []byte("bc")) {
		t.Error("parts run together")
	}
}
