// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/letterbox"
)

// copied is a copy of everything, as the button makes it, and its key.
func copied(t *testing.T, root string) (file []byte, key string) {
	t.Helper()
	h := copyHooks(root, filepath.Join(filepath.Dir(root), "no-layouts"))
	key, err := h.Key()
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := h.Write(&b, key, admin.Actor{Name: "dana", Role: auth.RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes(), key
}

// openedCopyOf is that copy in a place of its own.
func openedCopyOf(t *testing.T, file []byte, key string) (root string, m backup.Manifest) {
	t.Helper()
	k, err := backup.DecodeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := storeFolder(t)
	root = filepath.Join(dir, "st")
	if m, err = unpackCopy(bytes.NewReader(file), k, root, filepath.Join(dir, "tpl")); err != nil {
		t.Fatal(err)
	}
	return root, m
}

// An old copy asks from where it was, and so has everything again that came
// since, forgets what was forgotten since, and asks whose hours are to stand.
func TestAnOldCopyCatchesUp(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	first, second := s.writes("the first"), s.writes("the second")
	s.look()
	file, key := copied(t, s.root)

	third := s.writes("the third")
	number, _ := s.books(tenIn(3), "Ben")
	subs, err := openSubmissions(s.root)
	s.is(err)
	s.is(subs.Delete("contact", first))
	s.erased[first] = true
	set := allDay()
	set.Closed = []string{tenIn(9).Format(time.DateOnly)}
	s.is(saveBookingSetup(s.root, set, s.by, "test"))
	time.Sleep(2 * time.Millisecond)
	s.look()
	rev := s.box.Hours.Rev
	closed := func() (days []string) {
		for _, d := range s.box.Hours.Days {
			if len(d.Open) == 0 {
				days = append(days, d.Date)
			}
		}
		return days
	}

	old := *s
	var m backup.Manifest
	old.root, m = openedCopyOf(t, file, key)
	if !slices.ContainsFunc(m.Files, func(f backup.File) bool { return f.Path == "store/"+copiedKeys }) {
		t.Fatal("the key for what people send is not in the copy")
	}
	if fileExists(filepath.Join(old.root, filepath.FromSlash(copiedKeys))) {
		t.Error("and it lies open beside what it opens")
	}
	if got := old.look(); got.Messages != 1 || got.Bookings != 1 {
		t.Errorf("what came since: %+v", got)
	}
	var ids []string
	for _, x := range old.messages() {
		ids = append(ids, x.ID)
	}
	if slices.Sort(ids); !slices.Equal(ids, slices.Sorted(slices.Values([]string{second, third}))) {
		t.Errorf("the messages in it now: %v, and they should be %s and %s", ids, second, third)
	}
	if _, err := old.book().Find(number); err != nil {
		t.Error("the booking made since is not there")
	}
	if st := old.state(); !st.HoursOlder || s.box.Hours.Rev != rev {
		t.Errorf("old hours went over new ones: %v", st.HoursOlder)
	}

	// Those online, or those of the copy.
	b := &boxKeeper{root: old.root, o: &pagesOnline{root: old.root}}
	by := admin.Actor{Name: "dana", Role: auth.RoleAdmin}
	s.is(b.hours(true, by))
	if got, err := loadBookingSetup(old.root); err != nil || len(got.Closed) != 1 || old.state().HoursOlder || !slices.Equal(closed(), got.Closed) {
		t.Errorf("the hours online were to stand: %+v %v, and closed there are %v", got, err, closed())
	}
	old.root, _ = openedCopyOf(t, file, key)
	old.look()
	s.is(b.hours(false, by)) // the one before, for which there is nothing to say any more
	b.root = old.root
	s.is(b.hours(false, by))
	if len(closed()) != 0 || s.box.Hours.Rev <= rev || old.state().HoursOlder {
		t.Errorf("the hours here were to stand, and closed there are %v", closed())
	}
}

// A copy from so long ago that messages went meanwhile says between which days.
func TestAVeryOldCopySaysWhatIsNowhere(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	s.writes("the first")
	s.look()
	file, key := copied(t, s.root)
	from := time.UnixMilli(s.state().Since)
	s.writes("gone with the computer")
	s.look()
	s.look() // and says that it has it
	later := time.Now().AddDate(0, 0, 20)
	s.sky.Now = func() time.Time { return later }
	s.who.Open("/", "", "") // which has it sweep

	old := *s
	old.root, _ = openedCopyOf(t, file, key)
	_, err := lookInto(t.Context(), old.root, func(l *boxLook) { l.now, l.c.Now = s.sky.Now, s.sky.Now })
	s.is(err)
	st := old.state()
	if !st.Missing[0].Equal(from) || !st.Missing[1].After(from) || st.Missing[1].After(later) {
		t.Errorf("nowhere from %v to %v", st.Missing[0], st.Missing[1])
	}
	if got := old.messages(); len(got) != 1 {
		t.Errorf("%d messages", len(got))
	}
}

// On another computer a copy opens what was locked before, and asks with a key
// of its own, which the letterbox has to be told of first.
func TestACopyOnAnotherComputerHasAKeyOfItsOwn(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	s.writes("the first")
	s.look()
	file, key := copied(t, s.root)
	s.writes("the second")

	here, err := cloudKeyFile()
	s.is(err)
	keysIn(t, filepath.Join(t.TempDir(), "another"))
	old := *s
	old.root, _ = openedCopyOf(t, file, key)
	keys, err := loadBoxKeys(old.root, shopApp)
	s.is(err)
	if keys.Sign.Equal(s.keys.Sign) || len(keys.Letters) != 1 || !bytes.Equal(keys.Letters[0].Private, s.keys.Letters[0].Private) {
		t.Error("the keys are not those there, or it pretends to be the computer before")
	}
	if at, _ := cloudKeyFile(); at == here || !fileExists(filepath.Join(filepath.Dir(at), "letterbox-"+shopApp+".keys")) {
		t.Error("they are not where keys belong")
	}
	if _, err := fetchLetters(t.Context(), old.root); !errors.Is(err, letterbox.ErrOther) {
		t.Errorf("it was let in: %v", err)
	}
	s.box.PC = listening(keys)
	if got := old.look(); got.Messages != 1 || len(old.messages()) != 2 {
		t.Errorf("%+v", got)
	}
}

// A copy made while messages come holds every message that it says is here.
func TestACopyMadeWhileMessagesComeIsWhole(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i < 400 {
				s.who.Write("contact", s.ver, map[string]string{"name": "Maya", "message": fmt.Sprint(i)})
			}
			if _, err := fetchLetters(t.Context(), s.root); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	type one struct {
		file []byte
		key  string
	}
	var copies []one
	for range 8 {
		file, key := copied(t, s.root)
		copies = append(copies, one{file, key})
	}
	close(stop)
	wg.Wait()
	for i, c := range copies {
		old := *s
		old.root, _ = openedCopyOf(t, c.file, c.key)
		old.hasAllUpTo(old.state().Since)
		if got, err := fetchLetters(t.Context(), old.root); err != nil || len(old.messages()) != len(s.messages()) {
			t.Errorf("copy %d: %+v, %d messages of %d: %v", i, got, len(old.messages()), len(s.messages()), err)
		}
	}
}

// The daily copy has the key as well, and the layouts that are used.
func TestTheDailyCopyHasTheKeyForMessages(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	s.writes("in the copy")
	s.look()
	key, err := backup.NewKey()
	s.is(err)
	t.Setenv(backupKeyEnv, backup.EncodeKey(key))
	dir, tpl := filepath.Join(t.TempDir(), "copies"), t.TempDir()
	s.is(os.WriteFile(filepath.Join(tpl, "page.html"), []byte("<p>"), 0o600))
	c, err := loadConfig(s.root)
	s.is(err)
	s.is(c.Set("backup.dir", dir, "test", "dana"))
	s.is(saveConfig(s.root, c))
	for _, job := range deskJobs(s.root, tpl) {
		if _, err := job.Do(time.Now()); err != nil {
			t.Errorf("%s: %v", job.Name, err)
		}
	}
	made := backupsIn(dir)
	if len(made) != 1 {
		t.Fatalf("%d copies", len(made))
	}
	f, err := os.Open(made[0])
	s.is(err)
	defer f.Close()
	var paths []string
	if _, err := backup.VerifyEach(f, key, func(x backup.File, r io.Reader) error {
		paths = append(paths, x.Path)
		if b, err := io.ReadAll(r); err != nil || bytes.Contains(b, []byte(s.keys.Sign.Seed())) {
			t.Errorf("%s has the key of this computer in it, or is not whole: %v", x.Path, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"store/" + copiedKeys, "store/letterbox/state.json", "templates/page.html", "store/forms-sent/" + s.ver + ".json"} {
		if !slices.Contains(paths, want) {
			t.Errorf("%s is not in it", want)
		}
	}
	if slices.ContainsFunc(paths, func(p string) bool { return strings.HasSuffix(p, ".lock") }) {
		t.Error("a lock is in it")
	}
}

// Bookings from the letterbox are cleared up, erased and cancelled as others
// are.
func TestABookingFromTheLetterboxIsOneLikeOthers(t *testing.T) {
	s := openBoxShop(t)
	s.look()
	kept, _ := s.books(tenIn(1), "Ann")
	gone, _ := s.books(tenIn(2), "Ben")
	s.look()
	s.is(cancelBooking(s.root, gone, true, s.by))
	s.erased[gone] = true
	s.look()
	if _, err := s.book().ReadDetails(gone); !errors.Is(err, booking.ErrNotFound) {
		t.Errorf("who was forgotten: %v", err)
	}
	job, ok := retentionJob(s.root)
	if !ok {
		t.Fatal("nothing is ever let go")
	}
	if _, err := job.Do(tenIn(1).Add(allDay().Keep() + 24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.book().ReadDetails(kept); !errors.Is(err, booking.ErrNotFound) {
		t.Errorf("who booked is kept for ever: %v", err)
	}
	s.erased[kept] = true
	s.look()
	if slices.ContainsFunc(s.box.Letters, func(l letterbox.Letter) bool { return l.Number == kept || l.Number == gone }) {
		t.Error("and is known there still")
	}
}
