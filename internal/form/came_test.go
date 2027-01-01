// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

var came = time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC)

func letter(id string, values map[string]string) Letter {
	return Letter{ID: strings.Repeat(id, 32), Form: "contact", Ver: contact().Version(), Values: values,
		Took: 8000, At: came.AddDate(0, 0, -7), Came: came}
}

func answers(extra map[string]string) map[string]string {
	v := map[string]string{"name": "Maya", "email": "maya@example.com", "topic": "sales", "message": "Do you bake on Sunday?", "consent": "on"}
	for k, x := range extra {
		v[k] = x
	}
	return v
}

// A form has one version for as long as nothing in it changes, whatever the
// jobs that read its answers are.
func TestAFormsVersionIsWhatItAsks(t *testing.T) {
	f, g := contact(), contact()
	g.ReadBy, g.SentOn = []string{"helper"}, []string{"mail.example"}
	if v := f.Version(); len(v) != 16 || v != g.Version() || strings.Trim(v, "0123456789abcdef") != "" {
		t.Errorf("%q and %q", v, g.Version())
	}
	g.Fields[0].Label = "Name"
	if f.Version() == g.Version() {
		t.Error("another word in a question is the same form")
	}
}

// What was fetched is kept as a message sent here is, and what a form would
// not have taken is kept and said to be junk.
func TestWhatWasFetchedIsKept(t *testing.T) {
	f := contact()
	f.Closed = true // since
	got := Arrived(f, letter("a", answers(map[string]string{"extra": "x"})))
	if got.Junk != "" || got.Values["name"] != "Maya" || got.Values["consent"] != "yes" || got.Values["extra"] != "" ||
		got.ID != strings.Repeat("a", 32) || got.At != came.AddDate(0, 0, -7).Unix() || got.Came != came.Unix() || got.Ver == "" {
		t.Errorf("a good one: %+v", got)
	}
	trapped, quick, old := letter("b", answers(nil)), letter("c", answers(nil)), letter("d", map[string]string{"colour": "red\x1b[2J", "no name": "x", Honeypot: "x"})
	trapped.Trap, quick.Took = "http://spam.example", 400
	if got := Arrived(f, trapped); got.Junk == "" || got.Values["message"] == "" {
		t.Errorf("the hidden box was filled in: %+v", got)
	}
	if got := Arrived(f, quick); got.Junk == "" {
		t.Errorf("sent in no time: %+v", got)
	}
	// Nobody knows the form any more: what was answered is there.
	if got := Arrived(nil, old); got.Junk != "" || len(got.Values) != 1 || got.Values["colour"] != "red[2J" {
		t.Errorf("of a form nobody knows: %+v", got)
	}
	bad := Arrived(f, letter("e", answers(map[string]string{"email": "no address", "message": "a\x00b\r\nc"})))
	if !strings.Contains(bad.Junk, "Email") || bad.Values["email"] != "no address" || bad.Values["message"] != "ab\nc" {
		t.Errorf("an answer the form does not take: %+v", bad)
	}
	// A clock far ahead would have it kept for ever.
	ahead := letter("f", answers(nil))
	ahead.At = came.AddDate(50, 0, 0)
	if got := Arrived(f, ahead); got.Since() != came.Unix() {
		t.Errorf("sent in fifty years: %+v", got)
	}
}

func TestManyAreWrittenOnce(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	one, two := Arrived(contact(), letter("a", answers(nil))), Arrived(contact(), letter("b", answers(nil)))
	two.Form = "orders"
	for _, want := range []int{2, 0} {
		if fresh, err := st.PutMany([]Submission{one, two, one}); err != nil || len(fresh) != want {
			t.Errorf("%d new, not %d: %v", len(fresh), want, err)
		}
	}
	if ids, err := st.IDs("contact"); err != nil || len(ids) != 1 || !ids[one.ID] {
		t.Errorf("kept: %v %v", ids, err)
	}
	// An identifier is a name of a file, and never a way to another.
	bad := one
	bad.ID = "../../" + strings.Repeat("a", 26)
	if _, err := st.PutMany([]Submission{bad}); err == nil {
		t.Error("a path was taken for an identifier")
	}
	// The disk is full, or something is in the way: it is said, and the same
	// ones can come again.
	three := Arrived(contact(), letter("c", answers(nil)))
	three.Form = "blocked"
	at := filepath.Join(st.dir, "blocked")
	if err := os.WriteFile(at, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutMany([]Submission{three}); err == nil {
		t.Error("nothing was written, and nobody is told")
	}
	_ = os.Remove(at)
	if fresh, err := st.PutMany([]Submission{three}); err != nil || len(fresh) != 1 {
		t.Errorf("after it: %d %v", len(fresh), err)
	}
	// It ends halfway: those that are there are told of now, and the others
	// when they come again.
	four, five := Arrived(contact(), letter("d", answers(nil))), Arrived(contact(), letter("e", answers(nil)))
	was := writeMany
	t.Cleanup(func() { writeMany = was })
	writeMany = func(files []atomicfile.One, mode os.FileMode) error {
		return errors.Join(was(files[:1], mode), errors.New("the disk is gone"))
	}
	if fresh, err := st.PutMany([]Submission{four, five}); err == nil || len(fresh) != 1 || fresh[0].ID != four.ID {
		t.Errorf("halfway: %+v %v", fresh, err)
	}
	writeMany = was
	if fresh, err := st.PutMany([]Submission{four, five}); err != nil || len(fresh) != 1 || fresh[0].ID != five.ID {
		t.Errorf("and the rest: %+v %v", fresh, err)
	}
}

// The days a message is kept for begin when somebody could read it, and a
// form that is gone still keeps its word.
func TestKeepingCountsFromTheFetching(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := contact()
	f.RetentionDays = 10
	sent := letter("a", answers(nil))
	sent.At, sent.Ver = came.AddDate(0, 0, -40), f.Version()
	other, nobody, here := Arrived(f, sent), Arrived(f, sent), Arrived(f, sent)
	other.Form, nobody.Form, nobody.Ver, here.Form, here.Ver, here.Came = "orders", "orders", "0123456789abcdef", "orders", "", 0
	nobody.ID, here.ID = strings.Repeat("b", 32), strings.Repeat("c", 32)
	if _, err := st.PutMany([]Submission{Arrived(f, sent), other, nobody, here}); err != nil {
		t.Fatal(err)
	}
	set := &Set{Forms: []Form{*f}}
	known := func(ver string) *Form {
		if ver == f.Version() {
			return f
		}
		return nil
	}
	if names, err := st.Others(set); err != nil || !slices.Equal(names, []string{"orders"}) {
		t.Errorf("forms that are gone: %v %v", names, err)
	}
	told := 0
	st.Erased = func() { told++ }
	count := func(now time.Time) int {
		t.Helper()
		n, err := st.Expire(set, now)
		m, err2 := st.ExpireOthers(set, known, now)
		if err != nil || err2 != nil {
			t.Fatal(err, err2)
		}
		return n + m
	}
	if n := count(came.AddDate(0, 0, 9)); n != 0 {
		t.Errorf("%d went before their time", n)
	}
	if n := count(came.AddDate(0, 0, 11)); n != 2 || told != 2 {
		t.Errorf("%d went, and it was told %d times", n, told)
	}
	if left, _ := st.IDs("orders"); len(left) != 2 {
		t.Errorf("what nobody knows the time of is gone: %v", left)
	}
	if n := count(came.Add(LongestKept()).AddDate(0, 0, 1)); n != 2 {
		t.Errorf("%d went at last", n)
	}
	if names, _ := st.Others(nil); len(names) != 0 {
		t.Errorf("left: %v", names)
	}
}
