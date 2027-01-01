// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// house is a computer that keeps Quilzo, for a test.
type house struct {
	kept, eve, clears bool
	asked             int
	err               error
}

func (h *house) Kept() bool     { return h.kept }
func (h *house) Clears() bool   { return h.clears }
func (h *house) Keep() error    { h.kept = h.err == nil; return h.err }
func (h *house) Evenings() bool { h.asked++; return h.eve }
func (h *house) SetEvenings(on bool) error {
	if h.err == nil {
		h.eve, h.kept = on, h.kept || on
	}
	return h.err
}
func (h *house) Leave() error { h.kept, h.eve = false, false; return h.err }

func TestAnEveningWithNobodyThere(t *testing.T) {
	p := seated(t)
	before := tree(t, p.d.folder.Dir())
	title, text, _ := p.d.Evening(context.Background())
	if title != "10 files could be put away" || !strings.Contains(text, "Nothing has moved") {
		t.Errorf("it says %q, %q", title, text)
	}
	if !same(before, tree(t, p.d.folder.Dir())) {
		t.Fatal("files were moved though the person wants to be asked")
	}
	p.d.set.Auto = true
	if title, text, _ = p.d.Evening(context.Background()); title != "10 files are put away" || text != "Every one can be put back." {
		t.Errorf("it says %q, %q", title, text)
	}
	p.go_("/did").sees(", by myself")
	if title, _, _ = p.d.Evening(context.Background()); title != "" {
		t.Errorf("there is nothing to do and it says %q", title)
	}
	p.press("Put these 10 back")
	if !same(before, tree(t, p.d.folder.Dir())) {
		t.Error("not everything is back")
	}
}

func TestAnEveningNeverComesBetween(t *testing.T) {
	defer func(d time.Duration) { patience = d }(patience)
	patience = 50 * time.Millisecond
	p := seated(t)
	p.d.set.Auto = true
	for name, set := range map[string]func(){
		"on hold": func() { p.d.set.Off = true },
		"at work": func() { p.d.work = &work{stop: func() {}} },
	} {
		p.d.mu.Lock()
		set()
		p.d.mu.Unlock()
		if title, _, _ := p.d.Evening(context.Background()); title != "" || p.moved() {
			t.Errorf("%s: it worked all the same: %q", name, title)
		}
		p.d.mu.Lock()
		p.d.set.Off, p.d.plan, p.d.work = false, nil, nil
		p.d.mu.Unlock()
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	if title, _, _ := p.d.Evening(stopped); title != "" || p.moved() {
		t.Errorf("it was stopped and says %q", title)
	}
}

func TestAnEveningWithTheWindowOpenIsTold(t *testing.T) {
	p := seated(t)
	p.d.set.Auto = true
	p.say("where is my boarding pass?")
	p.d.Evening(context.Background())
	p.go_("/").sees("It is evening, so I put your Downloads in order.", "Done. 10 files are put away.")
}

// TestAnEveningThatWasMissed is a PC that was off at seven. It is not evening
// when the work is done then.
func TestAnEveningThatWasMissed(t *testing.T) {
	p := seated(t)
	p.d.set.Auto = true
	p.d.o.Now = func() time.Time { return now.Add(14 * time.Hour) }
	p.say("hello")
	if _, _, did := p.d.Evening(context.Background()); !did {
		t.Fatal("nothing was done")
	}
	p.go_("/").sees("I could not do it last evening, so now I put your Downloads in order.").misses("It is evening")
}

// TestAnEveningWhenTheWindowCloses says nothing at the corner of the screen of
// a program that is going.
func TestAnEveningWhenTheWindowCloses(t *testing.T) {
	p := seated(t)
	p.d.set.Auto = true
	if err := p.d.Close(); err != nil {
		t.Fatal(err)
	}
	if title, text, did := p.d.Evening(context.Background()); title != "" || did {
		t.Errorf("it says %q, %q", title, text)
	}
}

func TestAnEveningSaysWhatWentWrong(t *testing.T) {
	p := seated(t)
	if err := os.Rename(p.d.folder.Dir(), filepath.Join(filepath.Dir(p.d.folder.Dir()), "Elsewhere")); err != nil {
		t.Skip(err)
	}
	title, text, _ := p.d.Evening(context.Background())
	if title != "I cannot get at your Downloads" || text != "The reason: the folder is not there. If it is on another disk, put that in and try again." {
		t.Errorf("it says %q, %q", title, text)
	}
	if p.d.work != nil {
		t.Error("it is still at work")
	}
}

func TestQuilzoIsKeptWhereItIsAskedTo(t *testing.T) {
	p := seated(t)
	h := &house{}
	p.go_("/sorter").misses("In the Start menu")
	p.d.o.Home = h
	p.go_("/sorter").sees("In the Start menu", "Nothing moves until you say yes.").press("Put it there").sees("Pin to taskbar")
	p.press("Each evening at 7")
	if !h.eve {
		t.Fatal("the switch did nothing")
	}
	p.sees("It works when you ask it to, and each evening at 7.")
	const goes = "my list for putting files back and the connection to Cloudflare are deleted with it"
	p.sees("what you made stays.").misses(goes)
	h.clears = true // as where the Microsoft Store put it
	p.go_("/sorter").sees(goes).press("Take Quilzo off").sees("So you find Quilzo under Q")
	if h.eve || h.kept {
		t.Error("something stayed")
	}
	h.err = errors.New("Windows says no")
	p.press("Put it there").sees("That did not work: Windows says no.")
	// The planner is slow to ask, so a talk does not ask it.
	h.err, h.asked = nil, 0
	p.go_("/").say("sort").say("yes").sees("Next time, shall I do this without asking first?")
	if h.asked != 0 {
		t.Errorf("the planner was asked %d times", h.asked)
	}
	p.press("Yes, from now on").sees("Shall I do this each evening at 7 by myself?").press("Yes, each evening").misses("Shall I do this each evening")
	if !h.eve {
		t.Error("the evenings did not begin")
	}
}
