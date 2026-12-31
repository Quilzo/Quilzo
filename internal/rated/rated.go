// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package rated keeps what customers say about what they booked or bought.
//
// A business nobody has heard of is chosen on what other people say of it,
// so what they say has to be worth believing. Three rules make it so, and
// each is kept by how this is built and not by anybody's word:
//
//   - One for each booking or order. It is said through a link sent for that
//     one, so nobody who was not a customer has anything to press.
//   - Every one is counted. An owner may keep the words of one off the page
//     for a reason from a short list, and the page says which reason. The
//     stars are counted all the same, so there is nothing to gain by hiding.
//   - The customer can change it or take it back; the owner can only answer.
//
// What customers say is kept by the site, a file each. What the owner says
// about them is kept apart (Answers), where the site cannot write.
package rated

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Store is where they are kept.
type Store struct{ Dir string }

// Entry is one booking or order somebody was asked about, and what they said.
type Entry struct {
	ID string `json:"id"`
	// What is what it was, and Of which service or product: "service:cut"
	// or "offer:mug".
	What string `json:"what"`
	Of   string `json:"of,omitempty"`
	// Day is when they came or bought, and Asked when they were asked.
	Day   time.Time `json:"day"`
	Asked time.Time `json:"asked"`
	// Token is the hash of what the link holds, and Who stands for the
	// address it was sent to: it can be made from the address by the
	// owner's part alone, and the address cannot be made from it.
	Token string `json:"token"`
	Who   string `json:"who,omitempty"`
	Said  *Said  `json:"said,omitempty"`
	// Shut says that nothing is said by the link, which goes on asking for no
	// more letters: whoever has it did not come.
	Shut bool `json:"shut,omitempty"`
}

// Said is what somebody said.
type Said struct {
	Stars int       `json:"stars"`
	Words string    `json:"words,omitempty"`
	Name  string    `json:"name,omitempty"`
	At    time.Time `json:"at"`
	// Changed is when they last changed it.
	Changed time.Time `json:"changed,omitzero"`
}

// Bounds on what is said.
const (
	MaxWords  = 1500
	MaxName   = 40
	MaxAnswer = 1500
)

// Keep is how long a link nobody used works.
const Keep = 90 * 24 * time.Hour

// Errors whoever holds a link is told.
var (
	ErrNoEntry = errors.New("this link is not whole, or is older than it works for")
	ErrStars   = errors.New("choose how many stars, from one to five")
	ErrLong    = fmt.Errorf("that is longer than %d letters", MaxWords)
)

var reID = lazyre.New(`^[0-9a-f]{24}$`)

// ID is what a booking or an order is kept under: one for each, and it says
// nothing of which.
func ID(about string) string {
	h := sha256.Sum256([]byte("said about " + about))
	return hex.EncodeToString(h[:12])
}

func hash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s Store) path(id string) string { return filepath.Join(s.Dir, id+".json") }

func (s Store) read(id string) (Entry, error) {
	var e Entry
	if !reID.MatchString(id) {
		return e, ErrNoEntry
	}
	b, err := atomicfile.Read(s.path(id))
	if errors.Is(err, os.ErrNotExist) {
		return e, ErrNoEntry
	}
	if err != nil {
		return e, err
	}
	if err := json.Unmarshal(b, &e); err != nil {
		return e, err
	}
	if e.ID != id {
		return e, ErrNoEntry
	}
	return e, nil
}

// change does something to one entry with nobody else at it.
func (s Store) change(id string, do func(e *Entry, had bool) error) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(filepath.Join(s.Dir, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	e, err := s.read(id)
	had := err == nil
	if err != nil && !errors.Is(err, ErrNoEntry) {
		return err
	}
	if err := do(&e, had); err != nil {
		return err
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path(id), b, 0o600)
}

// Ask makes the link somebody says it by, as the end of an address. Asked
// again, the link made before stops working, unless something was said by it.
func (s Store) Ask(about, what, of, who string, day, now time.Time) (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token, id := base64.RawURLEncoding.EncodeToString(raw), ID(about)
	// The day on their own calendar. As a moment it was the day before for a
	// visit in the morning east of London.
	day = time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.UTC)
	return id + "/" + token, s.change(id, func(e *Entry, had bool) error {
		if had && e.Said != nil {
			return errors.New("they have said how it was already")
		}
		*e = Entry{ID: id, What: what, Of: of, Who: who, Day: day, Asked: now.UTC(), Token: hash(token)}
		return nil
	})
}

// Has says that somebody said how one was.
func (s Store) Has(about string) bool {
	e, err := s.read(ID(about))
	return err == nil && e.Said != nil
}

// Shut stops the link sent about one, unless they have said how it was, or
// has it work again.
func (s Store) Shut(about string, shut bool) error {
	if _, err := s.read(ID(about)); errors.Is(err, ErrNoEntry) {
		return nil
	}
	return s.change(ID(about), func(e *Entry, had bool) error {
		e.Shut = shut && e.Said == nil
		return nil
	})
}

// AskedSince is what each was asked about since a time, by who they are: the
// entries' ids.
func (s Store) AskedSince(at time.Time) (map[string][]string, error) {
	out := map[string][]string{}
	return out, s.each(func(e Entry) {
		if e.Who != "" && !e.Shut && e.Asked.After(at) {
			out[e.Who] = append(out[e.Who], e.ID)
		}
	})
}

// Gone says that there is nothing under an id, and not that it cannot be read.
func (s Store) Gone(id string) bool {
	_, err := os.Stat(s.path(id))
	return reID.MatchString(id) && errors.Is(err, os.ErrNotExist)
}

// Unread are the entries that are there and cannot be read: whose they are
// nobody can say.
func (s Store) Unread() ([]string, error) {
	files, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || f.IsDir() {
			continue
		}
		if _, err := s.read(id); err != nil {
			if !s.Gone(id) {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

func (e Entry) opens(token string, now time.Time) bool {
	return token != "" && subtle.ConstantTimeCompare([]byte(hash(token)), []byte(e.Token)) == 1 && (e.Said != nil || now.Sub(e.Asked) < Keep)
}

// Open is what a link is about.
func (s Store) Open(id, token string, now time.Time) (Entry, error) {
	e, err := s.read(id)
	if err == nil && !e.opens(token, now) {
		err = ErrNoEntry
	}
	if err != nil {
		return Entry{}, err
	}
	return e, nil
}

// Say keeps what somebody says, or what they say instead. first is whether
// it is the first time.
func (s Store) Say(id, token string, said Said, now time.Time) (e Entry, first bool, err error) {
	if said.Stars < 1 || said.Stars > 5 {
		return e, false, ErrStars
	}
	said.Words = strings.TrimSpace(plaintext.Clean(strings.ReplaceAll(said.Words, "\r\n", "\n")))
	said.Name = strings.Join(strings.Fields(plaintext.Clean(said.Name)), " ")
	if utf8.RuneCountInString(said.Words) > MaxWords {
		return e, false, ErrLong
	}
	if utf8.RuneCountInString(said.Name) > MaxName {
		said.Name = plaintext.Clip(said.Name, MaxName, "…")
	}
	err = s.change(id, func(was *Entry, had bool) error {
		if !had || was.Shut || !was.opens(token, now) {
			return ErrNoEntry
		}
		said.At, said.Changed = now.UTC(), time.Time{}
		if first = was.Said == nil; !first {
			said.At, said.Changed = was.Said.At, now.UTC()
		}
		was.Said = &said
		e = *was
		return nil
	})
	return e, first, err
}

// TakeBack is somebody taking back what they said. They may say it again.
func (s Store) TakeBack(id, token string, now time.Time) (Entry, error) {
	var out Entry
	return out, s.change(id, func(e *Entry, had bool) error {
		if !had || !e.opens(token, now) {
			return ErrNoEntry
		}
		// Their link goes on working for as long as a new one would.
		e.Said, e.Asked = nil, now.UTC()
		out = *e
		return nil
	})
}

// Stop is somebody asking not to be asked again, for whatever they book.
func (s Store) Stop(id, token string, now time.Time) error {
	e, err := s.Open(id, token, now)
	if err != nil {
		return err
	}
	if !reID.MatchString(e.Who) {
		return nil
	}
	dir := filepath.Join(s.Dir, "stopped")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(dir, e.Who), nil, 0o600)
}

// Stopped says whether whoever is behind who asked that.
func (s Store) Stopped(who string) bool {
	if !reID.MatchString(who) {
		return false
	}
	_, err := os.Stat(filepath.Join(s.Dir, "stopped", who))
	// Not known is a reason not to ask.
	return !errors.Is(err, os.ErrNotExist)
}

func (s Store) each(do func(Entry)) error {
	files, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, f := range files {
		id, ok := strings.CutSuffix(f.Name(), ".json")
		if !ok || f.IsDir() {
			continue
		}
		if e, err := s.read(id); err == nil {
			do(e)
		}
	}
	return nil
}

// All is everything said, the newest first.
func (s Store) All() ([]Entry, error) {
	var out []Entry
	err := s.each(func(e Entry) {
		if e.Said != nil && e.Said.Stars >= 1 && e.Said.Stars <= 5 {
			out = append(out, e)
		}
	})
	slices.SortFunc(out, func(a, b Entry) int { return cmp.Or(b.Said.At.Compare(a.Said.At), strings.Compare(a.ID, b.ID)) })
	return out, err
}

// By is what was asked of whoever is behind who, and said by them.
func (s Store) By(who string) ([]Entry, error) {
	var out []Entry
	if !reID.MatchString(who) {
		return nil, nil
	}
	return out, s.each(func(e Entry) {
		if e.Who == who {
			out = append(out, e)
		}
	})
}

// Forget takes one away for good, which is owed to whoever asks for it.
func (s Store) Forget(id string) error {
	if !reID.MatchString(id) {
		return ErrNoEntry
	}
	unlock, err := atomicfile.Lock(filepath.Join(s.Dir, ".lock"))
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.Remove(s.path(id)); errors.Is(err, os.ErrNotExist) {
		return ErrNoEntry
	} else if err != nil {
		return err
	}
	return nil
}

// Expire lets go of links nobody used in time.
func (s Store) Expire(now time.Time) (int, error) {
	var old []string
	err := s.each(func(e Entry) {
		if e.Said == nil && now.Sub(e.Asked) >= Keep {
			old = append(old, e.ID)
		}
	})
	n := 0
	for _, id := range old {
		if s.Forget(id) == nil {
			n++
		}
	}
	return n, err
}

// Answers are the owner's: what they answered, and whose words are kept off
// the page and why, by entry.
type Answers map[string]Answer

// Answer is what the owner did about one.
type Answer struct {
	Words string    `json:"words,omitempty"`
	At    time.Time `json:"at,omitzero"`
	// Hidden is why the words are not shown: a key of Reasons.
	Hidden string `json:"hidden,omitempty"`
}

// Reasons are why words may be kept off the page. That somebody was not
// pleased is not one.
var Reasons = []struct{ Key, Says string }{
	{"private", "they had somebody’s private details in them"},
	{"abuse", "they were abusive"},
	{"advert", "they were an advertisement"},
}

func reason(key string) string {
	for _, r := range Reasons {
		if r.Key == key {
			return r.Says
		}
	}
	return ""
}

// ParseAnswers reads them as they are kept.
func ParseAnswers(b []byte) (Answers, error) {
	a := Answers{}
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("the answers to reviews cannot be read: %w", err)
	}
	return a, nil
}

// With is the answers with one of them changed.
func (a Answers) With(id string, do func(*Answer) error) (Answers, error) {
	if !reID.MatchString(id) {
		return a, ErrNoEntry
	}
	out := maps.Clone(a)
	if out == nil {
		out = Answers{}
	}
	one := out[id]
	if err := do(&one); err != nil {
		return a, err
	}
	one.Words = strings.TrimSpace(plaintext.Clean(strings.ReplaceAll(one.Words, "\r\n", "\n")))
	if utf8.RuneCountInString(one.Words) > MaxAnswer {
		return a, fmt.Errorf("an answer is at most %d letters", MaxAnswer)
	}
	if one.Hidden != "" && reason(one.Hidden) == "" {
		keys := []string{}
		for _, r := range Reasons {
			keys = append(keys, r.Key)
		}
		return a, fmt.Errorf("the words of a review are kept off the page only because they are %s; that it is a bad one is no reason, and it is counted either way", strings.Join(keys, ", "))
	}
	if out[id] = one; one == (Answer{}) {
		delete(out, id)
	}
	return out, nil
}
