// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package golink

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestALinkOfTheOwnersOwn(t *testing.T) {
	s := &Set{}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	l, err := s.Add("", "  Poster in the\nwindow ", "book", now)
	if err != nil || l.Name != "poster-in-the-window" || l.Title != "Poster in the window" || l.To != "/book" {
		t.Fatalf("%+v %v", l, err)
	}
	two, err := s.Add("", "Poster in the window", "/", now)
	if err != nil || two.Name == l.Name || len(s.Links) != 2 {
		t.Errorf("the second of a name: %+v %v", two, err)
	}
	// Changed, it keeps the address that is on the paper.
	again, err := s.Add(l.Name, "The window", "/prices?x=1#cuts", now.Add(time.Hour))
	if err != nil || again.Name != l.Name || !again.Made.Equal(l.Made) || len(s.Links) != 2 {
		t.Errorf("changed: %+v %v", again, err)
	}
	if got, ok := s.Get("Poster-In-The-Window"); !ok || got.To != "/prices?x=1#cuts" {
		t.Errorf("typed off the paper: %+v %v", got, ok)
	}
	for _, title := range []string{"बिक्री", "🎈", strings.Repeat("very long ", 5)} {
		if l, err := s.Add("", title, "/", now); err != nil || !validName(l.Name) {
			t.Errorf("%q: %+v %v", title, l, err)
		}
	}
	b, _ := json.Marshal(s)
	back, err := Parse(b)
	if err != nil || len(back.Links) != len(s.Links) {
		t.Errorf("read back: %v", err)
	}
	if err := s.Remove(l.Name); err != nil {
		t.Error(err)
	}
	if _, ok := s.Get(l.Name); ok || s.Remove(l.Name) != ErrNone {
		t.Error("it is still there")
	}
}

func TestALinkLeadsNowhereElse(t *testing.T) {
	for _, to := range []string{"https://evil.example/", "//evil.example/", "/\\evil.example", "\\\\evil.example", "/x\r\nSet-Cookie: a=b", "http:evil", "javascript://x", "/go/other", "/go", "///evil.example", strings.Repeat("x", MaxTo+1)} {
		if got, err := Lead(to); err == nil && !strings.HasPrefix(got, "/http:evil") {
			t.Errorf("%q leads to %q", to, got)
		}
	}
	for to, want := range map[string]string{"": "/", "book": "/book", "/book#free": "/book#free", "/a b": "/a%20b"} {
		if got, err := Lead(to); err != nil || got != want {
			t.Errorf("%q leads to %q, %v", to, got, err)
		}
	}
	s := &Set{}
	for _, bad := range []Link{{Name: "x y", Title: "x", To: "/"}, {Name: "x", Title: "", To: "/"}, {Name: "x", Title: strings.Repeat("x", MaxTitle+1), To: "/"}} {
		if _, err := s.Add(bad.Name, bad.Title, bad.To, time.Now()); err == nil {
			t.Errorf("made %+v", bad)
		}
	}
	for _, kept := range []string{`{"links":[{"name":"a","to":"https://evil.example"}]}`, `{"links":[{"name":"a","to":"/"},{"name":"a","to":"/b"}]}`, `{"links":[{"name":"../a","to":"/"}]}`, `{`} {
		if _, err := Parse([]byte(kept)); err == nil {
			t.Errorf("read %s", kept)
		}
	}
}
