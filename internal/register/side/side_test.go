// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package side

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/vault"
)

// clock is a fake clock a test moves by hand.
type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newSide(t *testing.T) (*Store, *clock, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := &clock{t: time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)}
	side := Open(filepath.Join(dir, "side"), s)
	side.Now = c.now
	return side, c, dir
}

const ada = "0123456789abcdef0123456789abcdef"

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// A side entry is named by the hash of what it holds, and gives back what
// was put, once more under the same name.
func TestASideEntryIsNamedByItsHash(t *testing.T) {
	s, _, _ := newSide(t)
	words := []byte("Accepted until the new laptops arrive.")
	d, err := s.Put("Exception", "text", words, ada)
	if err != nil {
		t.Fatal(err)
	}
	if d != digestOf(words) {
		t.Fatalf("the entry is named %s, and the hash of its words is %s", d, digestOf(words))
	}
	again, err := s.Put("Risk", "text", words)
	if err != nil || again != d {
		t.Fatalf("the same words put again are %s (%v)", again, err)
	}
	got, err := s.Get(d)
	if err != nil || !bytes.Equal(got, words) {
		t.Fatalf("the entry reads back as %q (%v)", got, err)
	}
	e, err := s.Entry(d)
	if err != nil || len(e.Kinds) != 2 || len(e.Subjects) != 1 || e.Subjects[0] != ada {
		t.Fatalf("the entry's account of itself is %+v (%v)", e, err)
	}
}

// PLAN theme 7: a side entry that does not hold what its name says is
// refused, not returned. The digest in a record is what the words are
// checked against, so a file changed beside the store is caught where it
// is read.
func TestSideEntryDigestMismatchRefused(t *testing.T) {
	s, _, _ := newSide(t)
	d, err := s.Put("Risk", "text", []byte("The supplier holds our customers' addresses."))
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Put("Risk", "text", []byte("A second risk."))
	if err != nil {
		t.Fatal(err)
	}
	hexd, hexo := strings.TrimPrefix(d, "sha256:"), strings.TrimPrefix(other, "sha256:")
	content, err := os.ReadFile(s.contentPath(hexd))
	if err != nil {
		t.Fatal(err)
	}
	meta, err := os.ReadFile(s.entryPath(hexd))
	if err != nil {
		t.Fatal(err)
	}
	restore := func() {
		os.WriteFile(s.contentPath(hexd), content, 0o600)
		os.WriteFile(s.entryPath(hexd), meta, 0o600)
	}
	for name, tamper := range map[string]func(){
		"its bytes changed": func() {
			changed := append([]byte(nil), content...)
			changed[len(changed)-1] ^= 1
			os.WriteFile(s.contentPath(hexd), changed, 0o600)
		},
		"another's bytes under its name": func() {
			b, _ := os.ReadFile(s.contentPath(hexo))
			os.WriteFile(s.contentPath(hexd), b, 0o600)
		},
		"another's entry under its name": func() {
			b, _ := os.ReadFile(s.entryPath(hexo))
			os.WriteFile(s.entryPath(hexd), b, 0o600)
		},
		"its bytes gone": func() { os.Remove(s.contentPath(hexd)) },
	} {
		tamper()
		if _, err := s.Get(d); !errors.Is(err, ErrMismatch) {
			t.Errorf("%s: read back with %v", name, err)
		}
		restore()
		if got, err := s.Get(d); err != nil || !strings.HasPrefix(string(got), "The supplier") {
			t.Fatalf("restored after %s: %v", name, err)
		}
	}
	// Listing reads what is known of each entry, never what it holds: the
	// bytes can be gone and the entry is still listed.
	os.Remove(s.contentPath(hexd))
	if all, err := s.Entries(); err != nil || len(all) != 2 {
		t.Errorf("listing read the bytes: %d %v", len(all), err)
	}
}

// PLAN theme 7: when every kind that holds an entry has kept it for as
// long as it declares, the entry is deleted, and reading it says it was
// erased, when and why. A kind that keeps its entries until a person erases
// them keeps an entry it shares.
func TestAnEntryExpiresWhenEveryKindHoldingItHasKeptItLongEnough(t *testing.T) {
	s, c, _ := newSide(t)
	keep := map[string]time.Duration{"Observation": 30 * 24 * time.Hour, "Evidence": 90 * 24 * time.Hour}
	retain := func(kind string) time.Duration { return keep[kind] }

	raw, err := s.Put("Observation", "application/json", []byte(`{"mfa":true}`))
	if err != nil {
		t.Fatal(err)
	}
	both, err := s.Put("Observation", "text", []byte("read from the export of 24 November"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put("Evidence", "text", []byte("read from the export of 24 November")); err != nil {
		t.Fatal(err)
	}
	forever, err := s.Put("Decision", "text", []byte("The board minuted it."))
	if err != nil {
		t.Fatal(err)
	}

	c.t = c.t.Add(29 * 24 * time.Hour)
	if gone, err := s.Expire(retain); err != nil || len(gone) != 0 {
		t.Fatalf("a day early, the sweep took %v (%v)", gone, err)
	}
	c.t = c.t.Add(2 * 24 * time.Hour)
	gone, err := s.Expire(retain)
	if err != nil || len(gone) != 1 || gone[0] != raw {
		t.Fatalf("past the observation's period the sweep took %v (%v)", gone, err)
	}
	var erased *Erased
	if _, err := s.Get(raw); !errors.As(err, &erased) || erased.Basis != BasisRetention || !erased.At.Equal(c.t) {
		t.Fatalf("an expired entry reads as %v", err)
	}
	if _, err := os.Stat(s.entryPath(strings.TrimPrefix(raw, "sha256:"))); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the expired entry's file is still there: %v", err)
	}
	if _, err := s.Get(both); err != nil {
		t.Errorf("an entry evidence still keeps was swept with the observation's: %v", err)
	}
	c.t = c.t.Add(60 * 24 * time.Hour)
	if gone, _ := s.Expire(retain); len(gone) != 1 || gone[0] != both {
		t.Errorf("past the evidence's period too, the sweep took %v", gone)
	}
	c.t = c.t.Add(10 * 365 * 24 * time.Hour)
	if gone, _ := s.Expire(retain); len(gone) != 0 {
		t.Errorf("an entry kept until a person erases it was swept: %v", gone)
	}
	if _, err := s.Get(forever); err != nil {
		t.Errorf("the decision's words are gone: %v", err)
	}
}

// The map from a pseudonym to a person: one pseudonym per person, the same
// every time they are asked about, and erasable, after which the pseudonym
// names nobody and says it was erased.
func TestTheSubjectMapIsErasable(t *testing.T) {
	s, c, _ := newSide(t)
	id, minted, err := s.Enrol("ada.lovelace@example.com", "person")
	if err != nil || !minted || len(id) != 32 {
		t.Fatalf("enrolling minted %q (%v, %v)", id, minted, err)
	}
	again, minted, err := s.Enrol("Ada.Lovelace@example.com", "person")
	if err != nil || minted || again != id {
		t.Fatalf("the same person enrolled again is %q (%v, %v)", again, minted, err)
	}
	other, _, _ := s.Enrol("grace@example.com", "person")
	if other == id {
		t.Fatal("two people have one pseudonym")
	}
	p, err := s.Who(id)
	if err != nil || p.Name != "ada.lovelace@example.com" {
		t.Fatalf("the pseudonym names %+v (%v)", p, err)
	}

	words, _ := s.Put("Risk", "text", []byte("Ada Lovelace raised this after the audit."), id)
	kept, _ := s.Put("Risk", "text", []byte("Nobody in particular."))
	planned, err := s.About(id)
	if err != nil || len(planned) != 1 || planned[0].Digest != words {
		t.Fatalf("the entries about the person are %+v (%v)", planned, err)
	}
	c.t = c.t.Add(time.Hour)
	if err := s.EraseEntries(planned, BasisSubject); err != nil {
		t.Fatal(err)
	}
	if err := s.EraseSubject(id, "request"); err != nil {
		t.Fatal(err)
	}
	var erased *Erased
	if _, err := s.Who(id); !errors.As(err, &erased) || erased.Basis != "request" {
		t.Fatalf("an erased pseudonym answers %v", err)
	}
	if _, err := s.Get(words); !errors.As(err, &erased) || erased.Basis != BasisSubject {
		t.Fatalf("the words about the person read as %v", err)
	}
	if _, err := s.Get(kept); err != nil {
		t.Errorf("words about nobody were erased with the person's: %v", err)
	}
	if found, ok, _ := s.Lookup("ada.lovelace@example.com"); ok {
		t.Errorf("the erased person is still found, as %s", found)
	}
	if err := s.EraseSubject(id, "request"); !errors.As(err, &erased) {
		t.Errorf("erasing an erased person again answered %v", err)
	}
	// Enrolled again, the person is somebody new: the old pseudonym stays
	// the pseudonym of nobody.
	fresh, minted, _ := s.Enrol("ada.lovelace@example.com", "person")
	if !minted || fresh == id {
		t.Errorf("enrolling an erased person gave back %s", fresh)
	}
}

// On an encrypted store the side store keeps nothing in the clear: not the
// words, not the person's address.
func TestASealedSideStoreKeepsNothingInTheClear(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	kr, err := vault.NewKeyring("k1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	st.WithKeys(kr)
	s := Open(filepath.Join(dir, "side"), st)
	if _, _, err := s.Enrol("ada.lovelace@example.com", "person"); err != nil {
		t.Fatal(err)
	}
	d, err := s.Put("Risk", "text", []byte("Ada Lovelace raised this."))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get(d); err != nil || string(got) != "Ada Lovelace raised this." {
		t.Fatalf("the sealed entry reads back as %q (%v)", got, err)
	}
	_ = filepath.WalkDir(filepath.Join(dir, "side"), func(path string, de fs.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return err
		}
		b, _ := os.ReadFile(path)
		for _, secret := range []string{"ada.lovelace", "Ada Lovelace"} {
			if readsAs(b, secret) {
				t.Errorf("%s holds %q in the clear", path, secret)
			}
		}
		return nil
	})
}

// readsAs reports whether a file holds s as somebody reading the disk
// would find it: in its bytes, or in a string of its JSON that is bytes
// written as base64, as an entry's content is. Its bytes alone are not
// enough: words kept in an entry written in the clear are base64 there,
// and a scan of the bytes passed over every one of them.
func readsAs(body []byte, s string) bool {
	if bytes.Contains(bytes.ToLower(body), bytes.ToLower([]byte(s))) {
		return true
	}
	var v any
	if json.Unmarshal(body, &v) != nil {
		return false
	}
	var walk func(v any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case string:
			b, err := base64.StdEncoding.DecodeString(x)
			return err == nil && len(b) > 0 && readsAs(b, s)
		case map[string]any:
			for _, e := range x {
				if walk(e) {
					return true
				}
			}
		case []any:
			for _, e := range x {
				if walk(e) {
					return true
				}
			}
		}
		return false
	}
	return walk(v)
}

// A name is one person's whatever the case of its ASCII letters, and no
// other character stands in for one of them, as the access policy compares
// an address with the one a provider signs somebody in by (sameBarCase in
// internal/admin). Folded as Unicode folds, the Kelvin sign (U+212A) was a
// k and the long s (U+017F) an s, so an account whose name had one of them,
// a mailbox of its own that the policy tells apart, was given the
// pseudonym of the person whose name had the letter: it wrote the register
// as them, and could be erased in their place.
func TestANameIsOnePersonsByTheCaseOfItsASCIILettersOnly(t *testing.T) {
	s, _, _ := newSide(t)
	kate, _, err := s.Enrol("kate@acme.com", "person")
	if err != nil {
		t.Fatal(err)
	}
	sam, _, _ := s.Enrol("sam@acme.com", "person")
	for name, theirs := range map[string]string{"\u212Aate@acme.com": kate, "\u017Fam@acme.com": sam, "\u00C9mile@acme.com": ""} {
		id, minted, err := s.Enrol(name, "person")
		if err != nil || !minted || id == theirs {
			t.Errorf("%+q was enrolled as %s (minted %v, %v); kate is %s and sam %s", name, id, minted, err, kate, sam)
		}
		if found, ok, err := s.Lookup(name); err != nil || !ok || found != id {
			t.Errorf("%+q is found as %q, %v (%v)", name, found, ok, err)
		}
	}
	if again, minted, _ := s.Enrol("KATE@Acme.COM", "person"); minted || again != kate {
		t.Errorf("KATE@Acme.COM is %s (minted %v); kate is %s", again, minted, kate)
	}
	if other, _, _ := s.Enrol("\u00E9mile@acme.com", "person"); other == "" {
		t.Error("nobody was enrolled")
	} else if was, _, _ := s.Lookup("\u00C9mile@acme.com"); was == other {
		t.Error("a letter outside ASCII was matched without regard to its case")
	}
	if found, ok, _ := s.Lookup("\u212Aate@acme.com"); ok && found == kate {
		t.Error("the Kelvin sign found kate")
	}
}

// What the side store refuses: a pseudonym that is not one, an empty name,
// and a name on more than one line.
func TestTheSideStoreRefusesWhatItCannotName(t *testing.T) {
	s, _, _ := newSide(t)
	if _, err := s.Who("../../etc/passwd"); err == nil {
		t.Error("a path was taken for a pseudonym")
	}
	for _, name := range []string{"", "  ", "ada\nlovelace"} {
		if _, _, err := s.Enrol(name, "person"); err == nil {
			t.Errorf("the name %q was enrolled", name)
		}
	}
	if _, err := s.Get("sha256:../../x"); err == nil {
		t.Error("a path was taken for a digest")
	}
	if _, err := s.Get(digestOf([]byte("never put"))); !errors.Is(err, ErrNotHeld) {
		t.Errorf("an entry never put answered %v", err)
	}
}

// A name is found in the subject map by its bucket of the name index,
// without reading every person the map holds: a connector names thousands
// of accounts on every run, and a map read whole for each would take as
// long as their number squared. So one person's file that does not read
// stops nobody else being found or enrolled; an index that is missing is
// built again from the map; and an erased person's name goes from the
// index with their file, so no file of the side store holds it.
func TestTheSubjectMapFindsANameByItsBucket(t *testing.T) {
	s, _, _ := newSide(t)
	ada, _, err := s.Enrol("ada.lovelace@example.com", "person")
	if err != nil {
		t.Fatal(err)
	}
	grace, _, _ := s.Enrol("grace@example.com", "person")
	if err := os.WriteFile(s.personPath(grace), []byte("not a person"), 0o600); err != nil {
		t.Fatal(err)
	}
	if found, ok, err := s.Lookup("ADA.LOVELACE@example.com"); err != nil || !ok || found != ada {
		t.Fatalf("with another person's file unreadable, ada is found as %q, %v (%v)", found, ok, err)
	}
	if _, minted, err := s.Enrol("lin@example.com", "person"); err != nil || !minted {
		t.Fatalf("with another person's file unreadable, enrolling answered %v, %v", minted, err)
	}
	if err := os.RemoveAll(filepath.Join(s.dir, "subjects", "names")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.personPath(grace)); err != nil {
		t.Fatal(err)
	}
	if found, ok, err := s.Lookup("ada.lovelace@example.com"); err != nil || !ok || found != ada {
		t.Fatalf("with the index gone, ada is found as %q, %v (%v)", found, ok, err)
	}
	if again, minted, _ := s.Enrol("ada.lovelace@example.com", "person"); minted || again != ada {
		t.Fatalf("with the index built again, ada enrolled as %s (minted %v)", again, minted)
	}
	if err := s.EraseSubject(ada, "request"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Lookup("ada.lovelace@example.com"); ok {
		t.Error("the erased person is still found")
	}
	_ = filepath.WalkDir(s.dir, func(path string, de fs.DirEntry, err error) error {
		if err != nil || de.IsDir() {
			return err
		}
		if b, _ := os.ReadFile(path); readsAs(b, "ada.lovelace") {
			t.Errorf("%s still holds the erased person's name", path)
		}
		return nil
	})
}

// A person named by a map kept before this one keeps the pseudonym the
// records already hold: adopted, the name is found by it, and enrolling the
// name again mints nothing. A pseudonym erased already is not adopted, so a
// person who was forgotten is not remembered again from an older file. A
// name the map holds under another pseudonym is still found by that one,
// and the adopted one is kept beside it as the same person's (Others), so
// that erasing either finds both.
func TestAnOlderPseudonymIsAdoptedUnchanged(t *testing.T) {
	s, _, _ := newSide(t)
	const older = "a0000000000000000000000000000001"
	ok, err := s.Adopt("Dana@example.com", "person", older)
	if err != nil || !ok {
		t.Fatalf("adopting dana's pseudonym: %v %v", ok, err)
	}
	if got, found, err := s.Lookup("dana@example.com"); err != nil || !found || got != older {
		t.Fatalf("dana is found as %q (%v %v), and was adopted as %s", got, found, err, older)
	}
	if again, err := s.Adopt("dana@example.com", "person", older); err != nil || again {
		t.Errorf("adopting dana again was answered %v %v", again, err)
	}
	if got, minted, err := s.Enrol("dana@example.com", "person"); err != nil || minted || got != older {
		t.Errorf("enrolling dana minted %q (%v %v)", got, minted, err)
	}

	// An erased pseudonym stays erased.
	const gone = "a0000000000000000000000000000002"
	if _, err := s.Adopt("lee@example.com", "person", gone); err != nil {
		t.Fatal(err)
	}
	if err := s.EraseSubject(gone, "request"); err != nil {
		t.Fatal(err)
	}
	if again, err := s.Adopt("lee@example.com", "person", gone); err != nil || again {
		t.Errorf("an erased pseudonym was adopted again: %v %v", again, err)
	}
	if _, found, _ := s.Lookup("lee@example.com"); found {
		t.Error("an erased person is named again by an older file")
	}

	// A name the map already holds under another pseudonym keeps it.
	kim, _, err := s.Enrol("kim@example.com", "person")
	if err != nil {
		t.Fatal(err)
	}
	const kimOlder = "a0000000000000000000000000000003"
	if ok, err := s.Adopt("kim@example.com", "person", kimOlder); err != nil || !ok {
		t.Fatalf("adopting kim's older pseudonym: %v %v", ok, err)
	}
	if got, _, _ := s.Lookup("kim@example.com"); got != kim {
		t.Errorf("kim is found as %s, and was named %s first", got, kim)
	}
	if p, err := s.Who(kimOlder); err != nil || p.Name != "kim@example.com" {
		t.Errorf("kim's older pseudonym names %+v (%v)", p, err)
	}
	for _, from := range []string{kim, kimOlder} {
		others, err := s.Others(from)
		if err != nil || len(others) != 1 || others[0] == from {
			t.Errorf("kim's other pseudonyms, from %s, are %v (%v)", from, others, err)
		}
	}
	// A pseudonym is one person's: an older file that gave it to somebody
	// else is refused, and changes nothing.
	if _, err := s.Adopt("someone@example.com", "person", older); err == nil {
		t.Error("a pseudonym that names dana was adopted for somebody else")
	}
	if p, _ := s.Who(older); p.Name != "Dana@example.com" {
		t.Errorf("dana's pseudonym names %q now", p.Name)
	}
}

// An error reading or writing a kept file says what failed without the
// file's path, which is where the store is kept and how it is laid out,
// and is still the error it was to errors.Is. One reached the API as
// "open /srv/quilzo/…/raw/ab/cd…: permission denied".
func TestAKeptFilesErrorNamesNoPath(t *testing.T) {
	dir := t.TempDir()
	_, err := os.ReadFile(filepath.Join(dir, "entries", "ab", "cdef"))
	wrapped := fmt.Errorf("the side entry abcdef: %w", err)
	got := Pathless(wrapped)
	if strings.Contains(got.Error(), dir) || !strings.Contains(got.Error(), "the side entry abcdef: a kept file could not be read") {
		t.Errorf("%q", got)
	}
	if !errors.Is(got, fs.ErrNotExist) {
		t.Error("errors.Is no longer reads it")
	}
	if Pathless(nil) != nil || Pathless(ErrNotHeld) != ErrNotHeld {
		t.Error("an error with no path changed")
	}

	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("this account writes where a folder's mode says it may not")
	}
	s, _, root := newSide(t)
	if _, err := s.Put("Note", "text", []byte("first")); err != nil {
		t.Fatal(err)
	}
	entries := filepath.Join(root, "side", "entries")
	if err := os.Chmod(entries, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(entries, 0o700)
	if _, err := s.Put("Note", "text", []byte("words")); err == nil || strings.Contains(err.Error(), root) {
		t.Errorf("a write the directory refuses: %v", err)
	}
}
