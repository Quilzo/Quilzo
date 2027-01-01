// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

import (
	"fmt"
	"slices"
	"time"
)

// Places, and whole questions, in the cases of testdata/judge.json
// (judge_test.go).

// place is a case of what a change does to the tally.
func (j *judging) place(name, shelf string, before, after *judgeRec, want ...[2]any) {
	j.t.Helper()
	c := judged[shelf]
	count := func(r *judgeRec) (string, int) {
		if r == nil || c == nil {
			return "", 0 // a board counts no places
		}
		got, err := c.FromOnline(keptID, r.Who, start.UnixMilli(), false, r.V)
		if err != nil {
			j.t.Fatalf("%s: %v", name, err)
		}
		spot, n := c.Counts(got)
		return "@" + spot, n
	}
	from, had := count(before)
	to, takes := count(after)
	tally := [][2]any{}
	switch {
	case from == to && had != takes:
		tally = append(tally, [2]any{to, takes - had})
	case from != to:
		if had > 0 {
			tally = append(tally, [2]any{from, -had})
		}
		if takes > 0 {
			tally = append(tally, [2]any{to, takes})
		}
	}
	if fmt.Sprint(tally) != fmt.Sprint(append([][2]any{}, want...)) {
		j.t.Errorf("%s: the tally changes by %v, and should by %v", name, tally, want)
	}
	j.add(judgeCase{Name: name, Does: "place", Shelf: shelf, Before: before, After: after, Want: judgeWant{Tally: tally}}, "ok")
}

func (j *judging) places() {
	shift := func(day, people, state string) *judgeRec {
		say := words("day", day, "people", people)
		if state != "" {
			say["state"] = state
		}
		return rec("shifts", "maya", say)
	}
	court := func(day, hour string) *judgeRec { return rec("court", "maya", words("day", day, "hour", hour)) }
	a, b := "2027-03-28", "2027-03-29"
	j.place("a new one takes its places", "shifts", nil, shift(a, "3", ""), [2]any{"@" + a, 3})
	j.place("a new one that is off takes none", "shifts", nil, shift(a, "3", "off"))
	j.place("one that goes gives them back", "shifts", shift(a, "3", "on"), nil, [2]any{"@" + a, -3})
	j.place("one that was off gives none back", "shifts", shift(a, "3", "off"), nil)
	j.place("two more come", "shifts", shift(a, "1", ""), shift(a, "3", ""), [2]any{"@" + a, 2})
	j.place("one less comes", "shifts", shift(a, "3", ""), shift(a, "2", ""), [2]any{"@" + a, -1})
	j.place("the same come", "shifts", shift(a, "3", ""), shift(a, "3", ""))
	j.place("they move to another day", "shifts", shift(a, "3", ""), shift(b, "3", ""), [2]any{"@" + a, -3}, [2]any{"@" + b, 3})
	j.place("they move and one more comes", "shifts", shift(a, "3", ""), shift(b, "4", ""), [2]any{"@" + a, -3}, [2]any{"@" + b, 4})
	j.place("it is switched off", "shifts", shift(a, "3", "on"), shift(a, "3", "off"), [2]any{"@" + a, -3})
	j.place("it is switched on again", "shifts", shift(a, "3", "off"), shift(a, "3", "on"), [2]any{"@" + a, 3})
	j.place("it moves while it is off", "shifts", shift(a, "3", "off"), shift(b, "3", "off"))
	j.place("it moves and is switched off", "shifts", shift(a, "3", ""), shift(b, "3", "off"), [2]any{"@" + a, -3})
	j.place("an old one that says no number takes one", "shifts", shift(a, "", ""), nil, [2]any{"@" + a, -1})
	j.place("an old one that says half a place takes one", "shifts", shift(a, "0.5", ""), nil, [2]any{"@" + a, -1})
	j.place("an old one that says minus one takes one", "shifts", shift(a, "-1", ""), nil, [2]any{"@" + a, -1})
	j.place("an old one that says more than any room holds takes one", "shifts", shift(a, "1000001", ""), nil, [2]any{"@" + a, -1})
	j.place("a number with a plus", "shifts", nil, shift(a, "+2", ""), [2]any{"@" + a, 2})
	j.place("a number with noughts before it", "shifts", nil, shift(a, "007", ""), [2]any{"@" + a, 7})
	j.place("an hour of the court", "court", nil, court(a, "18:00"), [2]any{"@" + a + "\n18:00", 1})
	j.place("another hour of the court", "court", court(a, "18:00"), court(a, "19:00"), [2]any{"@" + a + "\n18:00", -1}, [2]any{"@" + a + "\n19:00", 1})
	j.place("the same hour written another way", "court", court(a, "Six  O’CLOCK"), court(a, "six o’clock"))
	j.place("an hour in Greek capitals", "court", nil, court(a, "ΟΔΟΣ ÉTÉ"), [2]any{"@" + a + "\nοδοσ été", 1})
	j.place("an hour with a Turkish i", "court", nil, court(a, "SAAT İKİ"), [2]any{"@" + a + "\nsaat iki", 1})
	j.place("an hour with all kinds of space in it", "court", nil, court(a, "six\u00a0\u2003o\u0085clock"), [2]any{"@" + a + "\nsix o clock", 1})
	j.place("an hour that is not said", "court", nil, rec("court", "maya", words("day", a)), [2]any{"@" + a + "\n", 1})
	j.place("a list without places", "tasks", nil, filled("tasks", "maya"))
	j.place("a post of a board", "board-news", nil, rec("board-news", "maya", words("page", "index", "body", "Hello")))
}

// keep is a case of a whole question.
func (j *judging) keep(name, shelf, who string, there []judgeThing, ask *judgeAsk, should string) *judgeCase {
	j.t.Helper()
	c := judgeCase{Name: name, Does: "keep", Shelf: shelf, Who: who, Now: start.UnixMilli(), There: there, Ask: ask}
	s := newScene(j.t, start)
	for _, x := range there {
		s.put(x.Shelf, x.ID, &x.judgeRec, x.At)
	}
	var err error
	var rc *judgeRec
	if ask.ID == "" {
		got, again, werr := s.writes(shelf, who, ask, nil, true)
		if err = werr; err == nil {
			rc, c.Want.Again = back(judged[shelf], got, ask.Files), again
		}
	} else {
		had, gerr := s.store.Get(shelf, ask.ID)
		if gerr != nil {
			err = gerr
		} else {
			current := false
			for _, x := range there {
				current = current || x.ID == ask.ID && x.N == ask.N
			}
			got, _, werr := s.writes(shelf, who, ask, &had, current)
			if err = werr; err == nil {
				rc = back(judged[shelf], got, ask.Files)
			}
		}
	}
	if err != nil {
		c.Want = why(err)
	} else {
		c.Want.Rec = rc
	}
	j.add(c, should)
	return &j.cases[len(j.cases)-1]
}

// thing is one the letterbox holds: number n of the case.
func thing(shelf string, n int, r *judgeRec) judgeThing {
	at := start.Add(time.Duration(n-100) * time.Minute).UnixMilli()
	r.V.Up = at
	list := slices.Index([]string{"shifts", "tasks", "jobs", "hours", "court", "diary"}, shelf)
	return judgeThing{ID: id32(0x1000*(list+1) + n), N: at + int64(n), Kind: "rec", Shelf: shelf, At: at, judgeRec: *r}
}

// change is a question about the thing it is made on.
func change(x judgeThing, pairs ...string) *judgeAsk {
	return &judgeAsk{ID: x.ID, N: x.N, Say: words(pairs...)}
}

func anew(n int, pairs ...string) *judgeAsk {
	return &judgeAsk{Once: id32(0x900000 + n), Say: words(pairs...)}
}

func (j *judging) keeps() {
	j.keepPlaces()

	// What was changed meanwhile.
	task := thing("tasks", 1, filled("tasks", "maya"))
	j.keep("changed on the newest", "tasks", "maya", []judgeThing{task}, change(task, "title", "Paint both boats"), "ok")
	stale := change(task, "title", "Paint both boats")
	stale.N--
	j.keep("changed meanwhile", "tasks", "maya", []judgeThing{task}, stale, "changed")
	stale = change(task, "state", "done")
	stale.N--
	j.keep("changed meanwhile by somebody else", "tasks", "ben", []judgeThing{task}, stale, "changed")
	stale = change(task, "details", "x")
	stale.N--
	j.keep("changed meanwhile, and not theirs to change anyway", "tasks", "ben", []judgeThing{task}, stale, "gone")
	shift := thing("shifts", 1, rec("shifts", "maya", words("day", "2027-03-28", "people", "1")))
	stale = change(shift, "decision", "yes")
	stale.N--
	j.keep("decided on what it does not say any more", "shifts", "eve", []judgeThing{shift}, stale, "changed")
	j.keep("decided on what it says", "shifts", "eve", []judgeThing{shift}, change(shift, "decision", "yes"), "ok")

	// What is not there, and not theirs, say the same.
	j.keep("one that is not there", "tasks", "ben", []judgeThing{task}, &judgeAsk{ID: id32(0x999999), N: 1, Say: words("state", "done")}, "gone")
	diary := thing("diary", 1, rec("diary", "maya", words("line", "a")))
	j.keep("one that is somebody else's", "diary", "ben", []judgeThing{diary}, change(diary, "line", "b"), "gone")
	waiting := thing("tasks", 2, filled("tasks", "maya", held))
	j.keep("one that waits", "tasks", "ben", []judgeThing{waiting}, change(waiting, "state", "done"), "gone")

	// Sent twice.
	j.keep("a new one", "tasks", "ben", []judgeThing{task}, anew(1, "title", "Buy paint"), "ok")
	j.sentTwice()

	// A full list of one person's.
	mine := []judgeThing{thing("jobs", 1, filled("jobs", "maya")), thing("jobs", 2, rec("jobs", "maya", words("name", "Wall"))), thing("jobs", 3, filled("jobs", "ben"))}
	j.keep("a third where each keeps two", "jobs", "maya", mine, anew(1, "name", "Door"), "full")
	j.keep("a second where each keeps two", "jobs", "ben", mine, anew(1, "name", "Door"), "ok")
	j.keep("a change where each keeps two", "jobs", "maya", mine, change(mine[0], "name", "Door"), "ok")
	brought := thing("jobs", 4, filled("jobs", "ben"))
	brought.V.Brought = id32(0x77)
	j.keep("what staff brought in does not count", "jobs", "ben", append(mine, brought), anew(1, "name", "Door"), "ok")
	j.keep("a full list of wrong words", "jobs", "maya", mine, anew(1, "name", ""), "words")

	// What belongs to a job.
	shown, unseen, own := thing("jobs", 1, filled("jobs", "ben")), thing("jobs", 2, filled("jobs", "ben", held)), thing("jobs", 3, filled("jobs", "maya", held))
	untold := thing("jobs", 4, filled("jobs", "dan", open(map[string][]string{})))
	jobs := []judgeThing{shown, unseen, own, untold}
	hours := thing("hours", 5, rec("hours", "maya", words("job", unseen.ID, "time", "2")))
	j.keep("hours for a job that is shown", "hours", "maya", jobs, anew(1, "job", shown.ID, "time", "2"), "ok")
	j.keep("hours for a job that waits", "hours", "maya", jobs, anew(1, "job", unseen.ID, "time", "2"), "gone")
	j.keep("hours for their own job that waits", "hours", "maya", jobs, anew(1, "job", own.ID, "time", "2"), "ok")
	j.keep("hours for a job nobody was told of", "hours", "maya", jobs, anew(1, "job", untold.ID, "time", "2"), "gone")
	j.keep("hours for a job that is not there", "hours", "maya", jobs, anew(1, "job", id32(0x999998), "time", "2"), "gone")
	j.keep("hours for no job's number", "hours", "maya", jobs, anew(1, "job", "../../x", "time", "2"), "gone")
	j.keep("hours for a record that is no job", "hours", "maya", append(jobs, task), anew(1, "job", task.ID, "time", "2"), "gone")
	j.keep("other hours for a job that is shown no more", "hours", "maya", append(jobs, hours), change(hours, "time", "3"), "ok")
	j.keep("the same job once more, which is shown no more", "hours", "maya", append(jobs, hours), change(hours, "job", unseen.ID, "time", "3"), "ok")
	j.keep("another job, which is shown", "hours", "maya", append(jobs, hours), change(hours, "job", shown.ID), "ok")
	j.keep("another job, which is not there", "hours", "maya", append(jobs, hours), change(hours, "job", id32(0x999998)), "gone")
	j.keep("no job at all, where one is needed", "hours", "maya", append(jobs, hours), change(hours, "job", ""), "words")

	// Files.
	paper := thing("diary", 1, rec("diary", "maya", words("line", "a"), holds("paper", file(0, "a.txt"))))
	j.keep("another file in the place of one", "diary", "maya", []judgeThing{paper}, change(paper).with("paper", file(1, "b.txt")), "ok")
	j.keep("a file taken away", "diary", "maya", []judgeThing{paper}, change(paper).with("paper", nil), "ok")
	j.keep("a file added to one", "diary", "maya", []judgeThing{diary}, change(diary, "line", "b").with("paper", file(3, "c.txt")), "ok")
}

// sentTwice is a new one whose answer was lost, so it is sent once more: it is
// there already, under the word it was sent with, and is the answer, whatever
// it says this time.
func (j *judging) sentTwice() {
	j.t.Helper()
	s, ask := newScene(j.t, start.Add(-time.Minute)), anew(2, "title", "Buy paint")
	first, _, err := s.writes("tasks", "ben", ask, nil, true)
	if err != nil {
		j.t.Fatal(err)
	}
	c := judged["tasks"]
	x := judgeThing{ID: ask.Once, N: s.now.UnixMilli(), Kind: "rec", Shelf: "tasks", At: s.now.UnixMilli(), judgeRec: *back(c, first, nil)}
	s.now = start
	ask = anew(2, "title", "Buy more paint")
	second, again, err := s.writes("tasks", "ben", ask, nil, true)
	if err != nil || !again {
		j.t.Fatalf("one sent twice is kept twice (%v)", err)
	}
	j.add(judgeCase{Name: "sent twice", Does: "keep", Shelf: "tasks", Who: "ben", Now: start.UnixMilli(), There: []judgeThing{x}, Ask: ask,
		Want: judgeWant{Rec: back(c, second, nil), Again: true}}, "ok")
}

func (j *judging) keepPlaces() {
	a, b := "2027-03-28", "2027-03-29"
	shift := func(n int, who, day, people string, with ...func(*judgeRec)) judgeThing {
		return thing("shifts", n, rec("shifts", who, words("day", day, "people", people), with...))
	}
	off := func(r *judgeRec) { r.V.Say["state"] = "off" }
	five, three, other := shift(1, "ben", a, "5"), shift(2, "eve", a, "3"), shift(3, "maya", b, "2")
	full := []judgeThing{five, three, other}
	check := func(c *judgeCase, left int) {
		j.t.Helper()
		if c.Want.Left == nil || *c.Want.Left != left {
			j.t.Errorf("%s: %v are left, and should be %d", c.Name, c.Want.Left, left)
		}
	}
	check(j.keep("a full day", "shifts", "maya", full, anew(1, "day", a, "people", "1"), "room"), 0)
	j.keep("a full day and one who is off", "shifts", "maya", full, anew(1, "day", a, "people", "1", "state", "off"), "ok")
	check(j.keep("more than is left of a day", "shifts", "maya", []judgeThing{five}, anew(1, "day", a, "people", "4"), "room"), 3)
	j.keep("just what is left of a day", "shifts", "maya", []judgeThing{five}, anew(1, "day", a, "people", "3"), "ok")
	check(j.keep("more than any day has", "shifts", "maya", nil, anew(1, "day", a, "people", "9"), "room"), 8)
	j.keep("as many as a day has", "shifts", "maya", nil, anew(1, "day", a, "people", "8"), "ok")
	check(j.keep("a move to a full day", "shifts", "maya", full, change(other, "day", a), "room"), 0)
	j.keep("a move within a full day", "shifts", "ben", full, change(five, "day", a, "note", "I am late"), "ok")
	j.keep("fewer on a full day", "shifts", "ben", full, change(five, "people", "4"), "ok")
	check(j.keep("one more on a full day", "shifts", "ben", full, change(five, "people", "6"), "room"), 5)
	j.keep("a move from a full day", "shifts", "ben", full, change(five, "day", "2027-03-30"), "ok")
	check(j.keep("a move from a full day to one that has less room", "shifts", "ben", append(full, shift(4, "dan", "2027-03-30", "4")), change(five, "day", "2027-03-30"), "room"), 4)
	for _, x := range [][2]string{{"no place", "0"}, {"minus one place", "-1"}, {"half a place", "0.5"}, {"one and a half", "1.5"}, {"two written as 2.0", "2.0"}, {"two written as 2e0", "2e0"}, {"more than any room holds", "1000001"}, {"more than a number holds", "99999999999999999999"}} {
		j.keep("a new one that takes "+x[0], "shifts", "maya", nil, anew(1, "day", a, "people", x[1]), "words")
		j.keep("a change that takes "+x[0], "shifts", "maya", full, change(other, "people", x[1]), "words")
	}
	j.keep("one who is off and takes minus one place", "shifts", "maya", nil, anew(1, "day", a, "people", "-1", "state", "off"), "words")
	gone := shift(5, "maya", a, "2", off)
	check(j.keep("switched on again on a full day", "shifts", "ben", append(full, gone), change(gone, "state", "on"), "room"), 0)
	j.keep("switched off on a full day", "shifts", "maya", full, change(three, "state", "off"), "ok")
	j.keep("a note on an old one that says half a place", "shifts", "maya", []judgeThing{shift(1, "maya", a, "0.5")}, change(shift(1, "maya", a, "0.5"), "note", "x"), "ok")
	crowded := shift(1, "maya", a, "12")
	j.keep("fewer where the room was made smaller", "shifts", "maya", []judgeThing{crowded}, change(crowded, "people", "11"), "ok")
	j.keep("a decision on a day that is too full", "shifts", "eve", []judgeThing{crowded}, change(crowded, "decision", "no"), "ok")

	court := func(n int, who, day, hour string) judgeThing {
		return thing("court", n, rec("court", who, words("day", day, "hour", hour)))
	}
	taken := []judgeThing{court(1, "ben", a, "18:00 Uhr"), court(2, "maya", a, "19:00 Uhr")}
	j.keep("an hour that is taken", "court", "maya", taken, anew(1, "day", a, "hour", " 18:00   UHR "), "room")
	j.keep("an hour that is free", "court", "maya", taken, anew(1, "day", a, "hour", "20:00 Uhr"), "ok")
	j.keep("the same hour another day", "court", "maya", taken, anew(1, "day", b, "hour", "18:00 Uhr"), "ok")
	j.keep("two change places, and one is first", "court", "maya", taken, change(taken[1], "hour", "18:00 Uhr"), "room")
}
