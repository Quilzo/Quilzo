// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/board"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// Posts of a board, in the cases of testdata/judge.json (judge_test.go).

func newBoards(t *testing.T) *board.Store {
	st, err := board.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st.Now = func() time.Time { return start }
	return st
}

// asPost is a record of the cases as a post, and asRec the way back.
func asPost(t *testing.T, b board.Board, r *judgeRec) board.Post {
	var v board.Online
	words, err := json.Marshal(r.V)
	if err == nil {
		err = json.Unmarshal(words, &v)
	}
	if err != nil {
		t.Fatal(err)
	}
	return board.FromOnline(b.Name, keptID, r.Who, start.Add(-48*time.Hour).UnixMilli(), r.Held == 1, v)
}

func asRec(p board.Post) *judgeRec {
	v := p.Online()
	out := &judgeRec{Who: p.Author, V: memberdata.Online{Say: v.Say, Open: v.Open, By: v.By, Up: v.Up}}
	if p.State == board.Held {
		out.Held = 1
	}
	return out
}

// inForce is the board as it is judged by: where anybody may make an account,
// every post waits.
func inForce(shelf string) board.Board {
	b := judgedBoards[shelf]
	if shelf == "board-open" {
		b.Moderation = "pre"
	}
	return b
}

func (j *judging) readPost(b board.Board, who string, r *judgeRec) (judgeWant, bool) {
	st, by := newBoards(j.t), reader(who)
	p := asPost(j.t, b, r)
	if _, err := st.Bring(p); err != nil {
		j.t.Fatal(err)
	}
	w := judgeWant{Reads: []string{}, Changes: []string{}, Adds: []string{}, Log: []memberdata.OnlineStep{}}
	if len(st.Thread(b.Name, p.Thread, by.ID)) > 0 {
		w.Reads = []string{"page", "body"}
	}
	if by.ID == "" {
		return w, false
	}
	if _, err := st.Edit(b, p.ID, by.ID, "something else"); err == nil {
		w.Changes = []string{"body"}
	}
	if _, err := st.Add(b, p.Thread, by.ID, judgedPeople[who].Name, "something"); err == nil {
		w.Adds = []string{"page", "body"}
	}
	return w, st.Remove(p.ID, by.ID) == nil
}

func (j *judging) writePost(shelf, who string, before *judgeRec, ask *judgeAsk) judgeWant {
	st, by, b := newBoards(j.t), reader(who), inForce(shelf)
	var p board.Post
	var err error
	if before == nil {
		if b.Closed {
			return judgeWant{No: "gone"}
		}
		if page := ask.Say["page"]; page != "index" && page != "about" {
			return judgeWant{No: "words"} // no page that shows this board (internal/public, pageShowsBoard)
		}
		p, err = st.Add(b, ask.Say["page"], by.ID, judgedPeople[who].Name, ask.Say["body"])
	} else {
		if _, err := st.Bring(asPost(j.t, b, before)); err != nil {
			j.t.Fatal(err)
		}
		body, said := ask.Say["body"]
		if !said || len(ask.Say) > 1 {
			return judgeWant{No: "gone"}
		}
		if p, err = st.Edit(b, keptID, by.ID, body); err == nil {
			p.Name = judgedPeople[who].Name
		}
	}
	switch {
	case errors.Is(err, board.ErrNotYours):
		return judgeWant{No: "gone"}
	case err != nil:
		return judgeWant{No: "words"}
	}
	return judgeWant{Rec: asRec(p)}
}

func (j *judging) boards() {
	post := func(shelf, who, body string, with ...func(*judgeRec)) *judgeRec {
		return rec(shelf, who, words("page", "index", "body", body), with...)
	}
	for _, who := range []string{"", "maya", "ben", "eve"} {
		name := who
		if name == "" {
			name = "a visitor"
		}
		j.read(name+" and a post that is shown", "board-news", who, post("board-news", "maya", "Good morning"))
		j.read(name+" and a post that waits", "board-ask", who, post("board-ask", "maya", "When do you open?", held))
		j.read(name+" and a board that is shut", "board-shut", who, post("board-shut", "maya", "It was nice here"))
	}
	for _, x := range []struct{ name, shelf, page, body, should string }{
		{"a post is shown at once", "board-news", "index", "Hello, all of you", "ok"},
		{"a post waits where somebody looks first", "board-ask", "index", "Do you open on Sunday?", "ok"},
		{"a post waits where anybody may join", "board-open", "about", "Hello from outside", "ok"},
		{"a shut board takes nothing", "board-shut", "index", "Hello?", "gone"},
		{"a post under a page that shows no board", "board-news", "prices", "Hello", "words"},
		{"a post under no page", "board-news", "", "Hello", "words"},
		{"a post of nothing", "board-news", "index", "", "words"},
		{"a post of white space", "board-news", "index", " \t\n \u00a0\u2003 ", "words"},
		{"a post of what cannot be seen", "board-news", "index", "\u200b\u2060\u200d\ufe0f\u3164\u2800", "words"},
		{"a post of what turns text round", "board-news", "index", "\u202e\u2066\u2069", "words"},
		{"a post of one letter", "board-news", "index", "a", "ok"},
		{"a post as long as it may be", "board-ask", "index", strings.Repeat("é", 40), "ok"},
		{"a post one letter too long", "board-ask", "index", strings.Repeat("é", 41), "words"},
		{"a post too long by spaces at its end", "board-ask", "index", strings.Repeat("é", 40) + "     ", "ok"},
		{"a long post in Devanagari", "board-open", "index", strings.Repeat("नमस्ते ", 1400) + "!", "ok"},
		{"a post with HTML in it stays text", "board-news", "index", `<img src=x onerror="alert(1)"> & <b>bold</b>`, "ok"},
		{"a post whose lines end as Windows ends them", "board-news", "index", "one\r\ntwo\r\n\r\n\r\n\r\nthree", "ok"},
		{"a lone return goes from a post", "board-news", "index", "one\rtwo", "ok"},
		{"many empty lines become one", "board-news", "index", "one\n\n\n\n\n\ntwo\n\nthree", "ok"},
		{"empty lines with spaces in them stay", "board-news", "index", "one\n \n \ntwo", "ok"},
		{"control characters go from a post", "board-news", "index", "a\u0007b\u0000c\u001b[31md\u007fe\u0085f\u009fg", "ok"},
		{"a tab stays in a post", "board-news", "index", "a\tb", "ok"},
		{"the line and paragraph separators go from a post", "board-news", "index", "a\u2028b\u2029c", "ok"},
		{"what turns a post round goes", "board-news", "index", "see \u202egnp.exe\u202c now \u2067a\u2069", "ok"},
		{"Arabic keeps its marks in a post", "board-news", "index", "السعر \u200f12\u200e kg\u061c (ABC)", "ok"},
		{"Persian keeps its joiners in a post", "board-news", "index", "می\u200cخواهم", "ok"},
		{"a family of emoji stays together", "board-news", "index", "👩‍👩‍👧‍👦 🏴󠁧󠁢󠁳󠁣󠁴󠁿", "ok"},
		{"Braille keeps its spaces", "board-news", "index", "⠓⠊⠀⠽⠕⠥", "ok"},
	} {
		got := j.write(x.name, x.shelf, "ben", nil, say("page", x.page, "body", x.body), x.should)
		if got != nil && (got.Held == 1) != (x.shelf != "board-news") {
			j.t.Errorf("%s: waiting is %d", x.name, got.Held)
		}
	}
	j.write("an edited post stays shown where nobody looks first", "board-news", "maya", post("board-news", "maya", "Good morning"), say("body", "Good evening"), "ok")
	if r := j.write("an edited post waits again", "board-ask", "maya", post("board-ask", "maya", "When do you open?"), say("body", "And when do you shut?"), "ok"); r.Held != 1 {
		j.t.Error("an edited post does not wait")
	}
	j.write("an edited post waits again where anybody may join", "board-open", "maya", post("board-open", "maya", "Hello"), say("body", "Buy my pills"), "ok")
	j.write("a post that waits is edited and goes on waiting", "board-news", "maya", post("board-news", "maya", "Good morning", held), say("body", "Good evening"), "ok")
	j.write("somebody else's post is not edited", "board-news", "ben", post("board-news", "maya", "Good morning"), say("body", "Bad morning"), "gone")
	j.write("a manager edits nobody's post", "board-news", "eve", post("board-news", "maya", "Good morning"), say("body", "Bad morning"), "gone")
	j.write("somebody else's post that waits is not there", "board-ask", "ben", post("board-ask", "maya", "Good morning", held), say("body", "Bad morning"), "gone")
	j.write("a post does not move to another page", "board-news", "maya", post("board-news", "maya", "Good morning"), say("page", "about", "body", "Good morning"), "gone")
	j.write("an edit to nothing", "board-news", "maya", post("board-news", "maya", "Good morning"), say("body", " "), "words")
	j.write("an edit too long", "board-ask", "maya", post("board-ask", "maya", "Good morning"), say("body", strings.Repeat("a", 41)), "words")
	j.write("a shut board lets a writer mend what they wrote", "board-shut", "maya", post("board-shut", "maya", "Good mroning"), say("body", "Good morning"), "ok")
}
