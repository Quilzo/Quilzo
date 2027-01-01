// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// A web app that is online keeps what its people share there, so that they
// read and write while this computer is off (internal/letterbox). There it is
// the truth, and here is a copy of it: what somebody wrote there is mirrored
// here as it is, and what staff change here goes up from here.

// OnlineVisitor is what Anyone is called there.
const OnlineVisitor = "visitor"

// OnlineName is somebody as the letterbox names them, and OnlineNamed the way
// back.
func OnlineName(who string) string {
	if who == Anyone {
		return OnlineVisitor
	}
	return who
}

func OnlineNamed(who string) string {
	if who == OnlineVisitor {
		return Anyone
	}
	return who
}

// Online is what a record says, as it is kept there.
type Online struct {
	// Say is what its fields say, and holds no empty ones.
	Say map[string]string `json:"say"`
	// Files are those it holds, by their fields.
	Files map[string]OnlineFile `json:"files,omitempty"`
	// Open is who else its owner was told would see it, and which fields.
	Open map[string][]string `json:"open"`
	// By is the owner's name when they last wrote it, where it is shown.
	By string `json:"by,omitempty"`
	// Log is what it said before, the oldest first.
	Log []OnlineStep `json:"log,omitempty"`
	// Brought is the spreadsheet staff brought it in from.
	Brought string `json:"brought,omitempty"`
	// Up is when it last changed, in milliseconds.
	Up int64 `json:"up"`
}

// OnlineStep is Step as it is kept there. By is "member:ID" with that one's
// name, and only "staff" or "agent" for the others: which of the staff it was
// is nobody's business there.
type OnlineStep struct {
	At     int64  `json:"at"`
	By     string `json:"by"`
	Name   string `json:"name,omitempty"`
	Said   []Said `json:"said"`
	Closed bool   `json:"closed,omitempty"`
}

// OnlineFile is a file of a record there: number F of it, in Count pieces,
// each locked with Key.
type OnlineFile struct {
	F     int    `json:"f"`
	Name  string `json:"name"`
	Size  int64  `json:"size"`
	Type  string `json:"type"`
	Key   string `json:"key"`
	Count int    `json:"count"`
}

// Weighed is what a decision is about: what the owner writes.
func (c *Collection) Weighed() []string { return c.weighed() }

// Online is a record as it is to be kept there. name is what somebody is
// called who is named as a step of its history names a member.
func (c *Collection) Online(r Record, name func(by string) string) Online {
	v := Online{Say: map[string]string{}, Open: map[string][]string{}, Brought: r.Brought, Up: r.Updated.UnixMilli()}
	for f, says := range r.Values {
		if fl, _ := c.Field(f); fl.Kind != form.Formula {
			if says = saying(says); says != "" {
				v.Say[f] = says
			}
		}
	}
	for who, fields := range r.Open {
		v.Open[OnlineName(who)] = fields
	}
	for _, k := range r.Files {
		if k.Online == nil {
			// It is on this computer only, and there its name says so much.
			continue
		}
		if v.Files == nil {
			v.Files = map[string]OnlineFile{}
		}
		x := *k.Online
		x.Name = saying(x.Name)
		v.Files[k.Field] = x
	}
	if c.Signed {
		v.By = name(ByMember(r.Owner))
	}
	for _, s := range r.Log {
		x := OnlineStep{At: s.At.UnixMilli(), Closed: s.Closed}
		for _, one := range s.Said {
			one.Was, one.Now = saying(one.Was), saying(one.Now)
			x.Said = append(x.Said, one)
		}
		if x.By, _, _ = strings.Cut(s.By, ":"); x.By == Member {
			x.By, x.Name = s.By, name(s.By)
		}
		v.Log = append(v.Log, x)
	}
	// The oldest steps have no room there where the answers are long. They stay
	// here.
	for len(v.Log) > 0 {
		if b, _ := json.Marshal(v); len(b) <= MostOnline {
			break
		}
		v.Log = v.Log[(len(v.Log)+3)/4:]
	}
	return v
}

// MostOnline is how many bytes a record takes there.
const MostOnline = 32 << 10

// maxOnline is the longest answer that is taken from there, in letters: a post
// of a board may be longer than a record's, and nothing is longer than that.
const maxOnline = 10_000

var errOdd = errors.New("a record that is online is not one this app can have")

// FromOnline is the record that is kept there as v. What the rules say now is
// not asked: it was taken when they allowed it. What no answer may hold is.
func (c *Collection) FromOnline(id, owner string, at int64, held bool, v Online) (Record, error) {
	if !reID.MatchString(id) || !reOwner.MatchString(owner) || at <= 0 {
		return Record{}, errOdd
	}
	r := Record{ID: id, Collection: c.Name, Owner: owner, Values: map[string]string{}, Held: held,
		Created: time.UnixMilli(at).UTC(), Updated: time.UnixMilli(max(at, v.Up)).UTC()}
	if reID.MatchString(v.Brought) {
		r.Brought = v.Brought
	}
	for f, says := range v.Say {
		if collection.ValidName(f) != nil || !sayable(says) {
			return Record{}, errOdd
		}
		if fl, _ := c.Field(f); says != "" && fl.Kind != form.Formula {
			r.Values[f] = says
		}
	}
	for who, fields := range v.Open {
		if len(fields) > 0 {
			if r.Open == nil {
				r.Open = map[string][]string{}
			}
			r.Open[OnlineNamed(who)] = fields
		}
	}
	for f, x := range v.Files {
		if collection.ValidName(f) != nil || !sayable(x.Name) {
			return Record{}, errOdd
		}
		r.Files = append(r.Files, Kept{FileRef: form.FileRef{Field: f, Name: x.Name, Size: x.Size}, Online: &x})
	}
	slices.SortFunc(r.Files, func(a, b Kept) int { return strings.Compare(a.Field, b.Field) })
	for _, s := range v.Log {
		for _, x := range s.Said {
			if !sayable(x.Was) || !sayable(x.Now) {
				return Record{}, errOdd
			}
		}
		r.Log = append(r.Log, Step{At: time.UnixMilli(s.At).UTC(), By: s.By, Said: s.Said, Closed: s.Closed})
	}
	if n := len(r.Log); n > MaxSteps {
		r.Log = r.Log[n-MaxSteps:]
	}
	return r, nil
}

// sayable is whether an answer is one that could have been taken: no control
// character but a line break or a tab, and no longer than any may be.
func sayable(s string) bool {
	return len(s) <= maxOnline*utf8.UTFMax && utf8.ValidString(s) && utf8.RuneCountInString(s) <= maxOnline &&
		!strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 && r != '\n' && r != '\t' || r == 0x7f || plaintext.Turns(r) })
}

// saying is an answer as it goes there: without what none is taken with any
// more, which one that was kept here long ago may have.
func saying(s string) string {
	if sayable(s) {
		return s
	}
	s = strings.Map(func(r rune) rune {
		if !sayable(string(r)) || r == utf8.RuneError {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxOnline {
		s = string(r[:maxOnline])
	}
	return s
}

// OnlineMark is what a record says that goes up, in a word: another one than
// when it was last the same there and here is a change made here.
func (r Record) OnlineMark() string {
	files := map[string]string{}
	for _, k := range r.Files {
		if k.Online != nil {
			files[k.Field] = k.Online.Key
		}
	}
	values := map[string]string{}
	for f, says := range r.Values {
		if says = saying(says); says != "" {
			values[f] = says
		}
	}
	open := maps.Clone(r.Open)
	maps.DeleteFunc(open, func(_ string, fields []string) bool { return len(fields) == 0 })
	if len(open) == 0 {
		open = nil
	}
	b, _ := json.Marshal([]any{r.Owner, values, files, open, r.Held}) // words, which always encode
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

// Mirror makes what is kept here of a collection what it is there: recs as
// they are there now, and none of gone. Nothing is asked of it that is asked
// of somebody who writes, since there is where it was asked. What only this
// computer knows of one stays: the word it was sent with, the bytes of a file
// that has come, and the steps of its history that had no room there.
func (s *Store) Mirror(c *Collection, recs []Record, gone []string) error {
	if len(recs) == 0 && len(gone) == 0 {
		return nil
	}
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	var fresh []Record
	for _, r := range recs {
		if r.Collection != c.Name {
			return errOdd
		}
		had, err := s.mine(c.Name, r.Owner, r.ID)
		switch {
		case err == nil:
			r = had.as(r)
			if reflect.DeepEqual(r, had) {
				continue
			}
		case !errors.Is(err, ErrNotFound) && !unreadable(err):
			return err
		}
		fresh = append(fresh, r)
	}
	if err := s.writeAll(fresh); err != nil {
		return err
	}
	for _, r := range fresh {
		if err := s.trimFiles(r); err != nil {
			return err
		}
	}
	return s.without(c.Name, gone)
}

// Fresh has the next Look read all that changed, also what another store of this
// program wrote a moment ago.
func (s *Store) Fresh() { s.seen.stale() }

// unreadable is a file that was read and is no record: what is there is put in
// its place.
func unreadable(err error) bool {
	return errors.As(err, new(*json.SyntaxError)) || errors.As(err, new(*json.UnmarshalTypeError))
}

// without removes the records called so, under hold.
func (s *Store) without(coll string, gone []string) error {
	for _, id := range gone {
		r, err := s.get(coll, id)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err == nil {
			_, err = s.remove(coll, r.Owner, id)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// as is the record as it is there, with what only this computer knows of it.
func (had Record) as(r Record) Record {
	r.Created, r.Once = had.Created, had.Once
	if had.Updated.UnixMilli() == r.Updated.UnixMilli() {
		r.Updated = had.Updated
	}
	if r.Brought == "" {
		r.Brought = had.Brought
	}
	for i, k := range r.Files {
		if was, ok := had.FileIn(k.Field); ok && was.Online != nil && k.Online != nil && was.Online.Key == k.Online.Key {
			r.Files[i] = was
		}
	}
	// A file that was put in here, and is on this computer only.
	for _, k := range had.Files {
		if _, there := r.FileIn(k.Field); !there && k.Online == nil && r.Values[k.Field] == had.Values[k.Field] {
			r.Files = append(r.Files, k)
		}
	}
	slices.SortFunc(r.Files, func(a, b Kept) int { return strings.Compare(a.Field, b.Field) })
	// Of a step this computer knows the time more finely, and which of the staff
	// it was.
	for i, x := range r.Log {
		if at := slices.IndexFunc(had.Log, func(s Step) bool {
			return s.At.UnixMilli() == x.At.UnixMilli() && (s.By == x.By || strings.HasPrefix(s.By, x.By+":"))
		}); at >= 0 {
			r.Log[i].At, r.Log[i].By = had.Log[at].At, had.Log[at].By
		}
	}
	older := had.Log
	if len(r.Log) > 0 {
		older = slices.DeleteFunc(slices.Clone(older), func(s Step) bool { return s.At.UnixMilli() >= r.Log[0].At.UnixMilli() })
	}
	if r.Log = append(slices.Clone(older), r.Log...); len(r.Log) > MaxSteps {
		r.Log = r.Log[len(r.Log)-MaxSteps:]
	}
	return r
}

// Waits reports whether a file is still on its way here from there.
func (k Kept) Waits() bool { return k.Online != nil && k.SHA256 == "" }

// ErrNotThat is a file that is not what its field takes, by its bytes. It is
// not kept, and the record no longer names it.
var ErrNotThat = errors.New("this file is not what it says it is, so it was not kept")

// Arrived keeps the bytes of a file that waits (Kept.Waits), opened and whole.
// Nobody could look at them before: what they are is asked here, as it is of a
// file that is sent to this computer, and a picture is drawn again from its
// pixels.
func (s *Store) Arrived(c *Collection, r Record, field, key string, data []byte) error {
	fl, _ := c.Field(field)
	k, _ := r.FileIn(field)
	f, wrong := takeFile(fl, form.Upload{Name: k.Name, Data: data}, s.now())
	done, err := s.hold()
	if err != nil {
		return err
	}
	defer done()
	now, err := s.mine(c.Name, r.Owner, r.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(now.Files, func(k Kept) bool { return k.Field == field && k.Waits() && k.Online.Key == key })
	if i < 0 {
		return nil // another has taken its place meanwhile
	}
	if wrong != nil {
		now.Files = slices.Delete(slices.Clone(now.Files), i, i+1)
		delete(now.Values, field)
		return errors.Join(fmt.Errorf("%w: %v", ErrNotThat, wrong), s.write(now))
	}
	f.Online, f.Name = now.Files[i].Online, now.Files[i].Name
	if err := s.putFiles(now, map[string]File{field: f}); err != nil {
		return errors.Join(err, s.trimFiles(now))
	}
	now.Files[i] = f.Kept
	return s.write(now)
}

// OnlineTotal is what a question of everybody's records comes to (Total), as it
// is kept there for those who may not read them. For is who they are: whoever
// opens the page, OnlineVisitor, or Member, somebody signed in.
type OnlineTotal struct {
	For string `json:"for"`
	Answer
}

// OnlineTotalOf is an answer as it goes there. One that shows nothing says
// nothing of when that was: it is the same a minute later.
func OnlineTotalOf(who string, a Answer) OnlineTotal {
	if !a.shows() {
		a.AsOf = time.Time{}
	}
	return OnlineTotal{For: who, Answer: a}
}

// OnlineTotalID is what the answer to a question is called there.
func OnlineTotalID(coll string, q Question) string {
	sum := sha256.Sum256([]byte("total of " + coll + "\n" + q.Key()))
	return hex.EncodeToString(sum[:16])
}
