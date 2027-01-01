// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package board

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestAPostThatIsOnlineIsBrought(t *testing.T) {
	s := store(t)
	maya := strings.Repeat("a", 32)
	mine, err := s.Add(open, "index", maya, "Maya", "Good morning\n\nall of you")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(mine.Online())
	if err != nil {
		t.Fatal(err)
	}
	var v Online
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	same := FromOnline(open.Name, mine.ID, maya, mine.Created.UnixMilli(), false, v)
	if same.OnlineMark() != mine.OnlineMark() || same.Name != "Maya" || !same.Edited.IsZero() {
		t.Errorf("there and back it is %+v, and was %+v", same, mine)
	}
	if fresh, err := s.Bring(same); err != nil || fresh {
		t.Errorf("the same is new: %v %v", fresh, err)
	}
	// Edited there, and waiting.
	v.Say[OnlineBody], v.Up = "Good evening", v.Up+60_000
	if fresh, err := s.Bring(FromOnline(open.Name, mine.ID, maya, mine.Created.UnixMilli(), true, v)); err != nil || !fresh {
		t.Errorf("an edit there: %v %v", fresh, err)
	}
	p, err := s.Get(mine.ID)
	if err != nil || p.Body != "Good evening" || p.State != Held || p.Edited.IsZero() || !p.Created.Equal(mine.Created) {
		t.Errorf("here it is %+v (%v)", p, err)
	}
	// Moved to another page there: it is at one place only.
	v.Say[OnlinePage] = "about"
	if _, err := s.Bring(FromOnline(open.Name, mine.ID, maya, mine.Created.UnixMilli(), false, v)); err != nil {
		t.Fatal(err)
	}
	if a, b := s.Thread(open.Name, "index", ""), s.Thread(open.Name, "about", ""); len(a) != 0 || len(b) != 1 {
		t.Errorf("it is under %d and %d pages", len(a), len(b))
	}
	// One made there, which has a longer number than those made here had.
	id := strings.Repeat("c", 32)
	if fresh, err := s.Bring(FromOnline(held.Name, id, maya, 1806000000123, true, Online{Say: map[string]string{OnlinePage: "index", OnlineBody: "Hello"}, By: "Maya", Up: 1806000000124})); err != nil || !fresh {
		t.Errorf("one made there: %v %v", fresh, err)
	}
	if p, err := s.Get(id); err != nil || p.Name != "Maya" || p.Board != held.Name {
		t.Errorf("one made there is %+v (%v)", p, err)
	}
	if err := s.Approve(id); err != nil {
		t.Errorf("it cannot be shown: %v", err)
	}
	if err := s.Remove(id, ""); err != nil {
		t.Errorf("it cannot be deleted: %v", err)
	}
	if _, err := s.Get(id); !errors.Is(err, ErrNotFound) {
		t.Errorf("it is still here (%v)", err)
	}
}

func TestWhatNoPostCanBeIsNotBrought(t *testing.T) {
	s := store(t)
	good := Post{ID: strings.Repeat("c", 32), Board: "comments", Thread: "index", Author: strings.Repeat("a", 32), Name: "Maya", Body: "Hello", State: Visible}
	for name, change := range map[string]func(p *Post){
		"nothing to see":     func(p *Post) { p.Body = "\u200b\u202e" },
		"too long":           func(p *Post) { p.Body = strings.Repeat("a", MaxLength+1) },
		"no page":            func(p *Post) { p.Thread = "" },
		"nobody's":           func(p *Post) { p.Author = "" },
		"no state":           func(p *Post) { p.State = "gone" },
		"a number of a path": func(p *Post) { p.ID = "../../x" },
		"a board of a path":  func(p *Post) { p.Board = "../x" },
	} {
		p := good
		change(&p)
		if _, err := s.Bring(p); err == nil {
			t.Errorf("%s: it was brought", name)
		}
	}
	good.Body = "a\u202eb\x07 <b>"
	if _, err := s.Bring(good); err != nil {
		t.Fatal(err)
	}
	if p, _ := s.Get(good.ID); p.Body != "ab <b>" {
		t.Errorf("it is kept as %q", p.Body)
	}
}
