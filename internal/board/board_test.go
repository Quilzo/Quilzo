// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package board

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func store(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "boards"))
	if err != nil {
		t.Fatal(err)
	}
	n := time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { n = n.Add(time.Second); return n }
	return s
}

var (
	open = Board{Name: "comments", Title: "Comments", Moderation: "post"}
	held = Board{Name: "letters", Title: "Letters", Moderation: "pre"}
)

func TestABoardDeclarationIsChecked(t *testing.T) {
	for _, b := range []Board{
		{Name: "Bad Name", Title: "x", Moderation: "post"},
		{Name: "x", Moderation: "post"},
		{Name: "x", Title: "x", Moderation: "sometimes"},
		{Name: "x", Title: "x", Moderation: "post", MaxLength: MaxLength + 1},
	} {
		if b.Validate() == nil {
			t.Errorf("%+v was accepted", b)
		}
	}
	set := &Set{}
	if err := set.Put(open); err != nil {
		t.Fatal(err)
	}
	if got, ok := set.Get("comments"); !ok || got.Title != "Comments" {
		t.Error("a declared board cannot be found")
	}
}

func TestAPostIsCleanedAndBounded(t *testing.T) {
	for in, want := range map[string]string{
		"  hello  ":                 "hello",
		"one\r\ntwo":                "one\ntwo",
		"a\n\n\n\n\nb":              "a\n\nb",
		"bell\a and   sep":          "bell and  sep",
		"<script>alert(1)</script>": "<script>alert(1)</script>",
	} {
		got, err := CleanBody(in, 100)
		if err != nil || got != want {
			t.Errorf("%q became %q (%v), want %q", in, got, err, want)
		}
	}
	if _, err := CleanBody("   \n ", 100); err == nil {
		t.Error("an empty post was accepted")
	}
	if _, err := CleanBody(strings.Repeat("é", 101), 100); err == nil {
		t.Error("a post over the limit was accepted")
	}
}

// A post with nothing to see is refused as an empty one, and what a member
// writes cannot turn the text after it round.
//
// Format characters were kept: a post of zero-width spaces and word
// joiners was accepted and shown as a blank comment under the member's
// name, and a right-to-left override showed "hello \u202egnp.exe" as
// "hello exe.png". The same form refuses both in a member's name.
func TestAPostWithNothingVisibleIsRefusedAndCannotReverseText(t *testing.T) {
	for _, in := range []string{"\u200b\u200b \u2060", "\ufeff", "\u202e\u2066\u2069", "\u200b\n\u200d\u00ad",
		"\u3164\u115f"} {
		if got, err := CleanBody(in, 100); err == nil {
			t.Errorf("%+q was posted as %+q", in, got)
		}
	}
	for in, want := range map[string]string{
		"hello \u202egnp.exe":           "hello gnp.exe",
		"\u2067abc\u2069 \u202aq\u202c": "abc q",
		"\u202dx\u202b":                 "x",
	} {
		if got, err := CleanBody(in, 100); err != nil || got != want {
			t.Errorf("%+q became %+q (%v), want %+q", in, got, err, want)
		}
	}
	// What people write in their own scripts keeps the marks it needs:
	// joiners in Persian and in emoji, the marks that order Arabic and
	// Hebrew beside Latin, a subdivision's flag.
	for _, in := range []string{"می\u200cخواهم", "\U0001F469\u200d\U0001F4BB", "שלום\u200f!", "مرحبا\u061c 1",
		"\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F"} {
		if got, err := CleanBody(in, 100); err != nil || got != in {
			t.Errorf("%+q became %+q (%v)", in, got, err)
		}
	}
}

// A post of blank Braille cells is an empty one too.
//
// U+2800 is a letter to Unicode, so it is neither white space nor ignorable,
// but it draws nothing: it is what people paste to post a blank message
// where zero-width characters are refused, and it was accepted and shown as
// an empty comment under the member's name. In Braille it is the space
// between words, and is kept there.
func TestAPostOfBlankBrailleIsRefused(t *testing.T) {
	for _, in := range []string{"⠀", "⠀ ⠀\n⠀", "​⠀"} {
		if got, err := CleanBody(in, 100); err == nil {
			t.Errorf("%+q was posted as %+q", in, got)
		}
	}
	const hello = "⠓⠑⠇⠇⠕⠀⠺⠕⠗⠇⠙"
	if got, err := CleanBody(hello, 100); err != nil || got != hello {
		t.Errorf("Braille became %+q (%v)", got, err)
	}
}

func TestAPostIsShownOrHeldAsTheBoardSays(t *testing.T) {
	s := store(t)
	a, err := s.Add(open, "index", "m1", "Ada", "First!")
	if err != nil || a.State != Visible {
		t.Fatalf("%+v %v", a, err)
	}
	h, _ := s.Add(held, "index", "m1", "Ada", "Dear editor")
	if h.State != Held {
		t.Fatalf("a post on a held board is %s", h.State)
	}
	if got := s.Thread("letters", "index", ""); len(got) != 0 {
		t.Error("a held post is shown to everybody")
	}
	if got := s.Thread("letters", "index", "m1"); len(got) != 1 {
		t.Error("an author cannot see their own held post")
	}
	if got := s.Thread("letters", "index", "m2"); len(got) != 0 {
		t.Error("another member sees a held post")
	}
	before := s.Version("letters", "index")
	if err := s.Approve(h.ID); err != nil {
		t.Fatal(err)
	}
	if got := s.Thread("letters", "index", ""); len(got) != 1 {
		t.Error("an approved post is not shown")
	}
	if s.Version("letters", "index") == before {
		t.Error("approving a post did not change the thread's version")
	}
	// An edited post on a held board waits again.
	if p, _ := s.Edit(held, h.ID, "m1", "Dear editor, again"); p.State != Held {
		t.Error("an edit to an approved post was shown without a person")
	}
	if _, err := s.Add(Board{Name: "x", Title: "X", Moderation: "post", Closed: true}, "index", "m1", "Ada", "hi"); err == nil {
		t.Error("a closed board took a post")
	}
}

func TestOnlyTheAuthorEditsOrDeletesAndStaffMayRemove(t *testing.T) {
	s := store(t)
	p, _ := s.Add(open, "index", "m1", "Ada", "Mine")
	if _, err := s.Edit(open, p.ID, "m2", "Not yours"); !errors.Is(err, ErrNotYours) {
		t.Errorf("another member edited a post: %v", err)
	}
	if err := s.Remove(p.ID, "m2"); !errors.Is(err, ErrNotYours) {
		t.Errorf("another member deleted a post: %v", err)
	}
	if err := s.Remove(p.ID, "m1"); err != nil {
		t.Errorf("the author could not delete: %v", err)
	}
	q, _ := s.Add(open, "index", "m1", "Ada", "Again")
	if err := s.Remove(q.ID, ""); err != nil {
		t.Errorf("staff could not remove: %v", err)
	}
	if _, err := s.Get(q.ID); !errors.Is(err, ErrNotFound) {
		t.Error("a removed post is still there")
	}
	for _, bad := range []string{"", "../../etc/passwd", strings.Repeat("a", 24)} {
		if _, err := s.Get(bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("looking up %q: %v", bad, err)
		}
	}
}

// Deleting an account deletes what it wrote.
func TestAnAuthorsPostsGoWithTheirAccount(t *testing.T) {
	s := store(t)
	s.Add(open, "index", "m1", "Ada", "one")
	s.Add(held, "about", "m1", "Ada", "two")
	keep, _ := s.Add(open, "index", "m2", "Bo", "three")
	if n, err := s.RemoveAuthor("m1"); n != 2 || err != nil {
		t.Errorf("removed %d posts, want 2: %v", n, err)
	}
	_ = filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, _ := os.ReadFile(path); strings.Contains(string(b), `"m1"`) {
				t.Errorf("%s still holds the deleted author's post", path)
			}
		}
		return nil
	})
	if _, err := s.Get(keep.ID); err != nil {
		t.Error("another author's post went too")
	}
}

// A thread's directory comes from a hash, never from the page name itself.
func TestAThreadNameCannotReachOutsideTheStore(t *testing.T) {
	s := store(t)
	p, err := s.Add(open, "../../../../tmp/escape", "m1", "Ada", "hi")
	if err != nil {
		t.Fatal(err)
	}
	path, _, err := s.find(p.ID)
	if err != nil || !strings.HasPrefix(path, s.Dir+string(os.PathSeparator)) {
		t.Errorf("the post was written at %s", path)
	}
}

// A board name that is not one a board could have reaches no file.
func TestABoardNameFromAnAddressReachesNoFile(t *testing.T) {
	s := store(t)
	s.Add(open, "index", "m1", "Ada", "hi")
	for _, bad := range []string{"..", "../comments", "comments/../comments", "/etc", ""} {
		if got := s.Thread(bad, "index", ""); len(got) != 0 {
			t.Errorf("the board %q read %d posts", bad, len(got))
		}
		if v := s.Version(bad, "index"); v != s.Version("nothing", "index") {
			t.Errorf("the board %q has a version of its own", bad)
		}
	}
}

// The public site, where members write, and the admin, where staff remove,
// each open their own Store on one directory, so a removal through one
// waits for an edit through the other, and a removed post stays removed.
// Each held a lock of its own: an edit that had read a post wrote it back
// after staff removed it.
func TestAPostRemovedThroughAnotherStoreStaysRemoved(t *testing.T) {
	site := store(t)
	p, err := site.Add(open, "/news", "m1", "Ada", "First")
	if err != nil {
		t.Fatal(err)
	}
	staff, err := Open(site.Dir)
	if err != nil {
		t.Fatal(err)
	}
	done, err := site.hold() // the site, part way through Ada's edit
	if err != nil {
		t.Fatal(err)
	}
	removed := make(chan error, 1)
	go func() { removed <- staff.Remove(p.ID, "") }()
	select {
	case err := <-removed:
		t.Fatalf("the removal did not wait for the edit: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	done()
	if err := <-removed; err != nil {
		t.Fatal(err)
	}
	if _, err := site.Edit(open, p.ID, "m1", "Second"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a removed post was edited back: %v", err)
	}
	if _, err := staff.Get(p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the removed post is there: %v", err)
	}
}

// A post that cannot be read is named when an account's posts are deleted,
// since it may be theirs, and staff can take it away. It was passed over in
// silence, and its author told that nothing of theirs was kept.
func TestAPostThatCannotBeReadIsNamedWhenItsAuthorGoes(t *testing.T) {
	s := store(t)
	fine, _ := s.Add(open, "index", "m1", "Ada", "one")
	torn, _ := s.Add(held, "about", "m1", "Ada", "two")
	keep, _ := s.Add(open, "index", "m2", "Bo", "three")
	path, _, err := s.find(torn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"id":"`+torn.ID), 0o600); err != nil {
		t.Fatal(err)
	}
	n, err := s.RemoveAuthor("m1")
	var bad *UnreadError
	if n != 1 || !errors.As(err, &bad) || len(bad.IDs) != 1 || bad.IDs[0] != torn.ID {
		t.Errorf("removed %d posts, and what could not be read is %v, want %s", n, err, torn.ID)
	}
	if _, err := s.Get(fine.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("the post that could be read: %v", err)
	}
	if err := s.Remove(torn.ID, "m2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a member took away a post that cannot be read: %v", err)
	}
	if err := s.Remove(torn.ID, ""); err != nil {
		t.Errorf("staff taking it away: %v", err)
	}
	if left, err := s.Unread(); len(left) != 0 || err != nil {
		t.Errorf("after that %v could not be read, %v", left, err)
	}
	if _, err := s.Get(keep.ID); err != nil {
		t.Errorf("another author's post: %v", err)
	}
}
