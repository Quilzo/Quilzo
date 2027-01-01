// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/memberdata"
)

// The cases of testdata/judge.json (judge_test.go), by what they are about.

func ago(d time.Duration) int64 { return start.Add(-d).UnixMilli() }

// filled are records with something in every field.
func filled(shelf, who string, with ...func(*judgeRec)) *judgeRec {
	return rec(shelf, who, maps.Clone(map[string]map[string]string{
		"shifts":   {"day": "2027-03-28", "people": "2", "state": "on", "note": "I bring the keys", "phone": "+977 1 4000000", "decision": "yes", "reason": "You asked first"},
		"tasks":    {"title": "Paint the boat", "state": "doing", "details": "Two coats", "until": "2027-04-01", "checked": "yes"},
		"offers":   {"title": "A bicycle", "price": "40.50", "words": "Blue, a little rust", "contact": "maya@example.com", "place": "27.71720, 85.32400"},
		"expenses": {"what": "Train to Pokhara", "net": "120", "rate": "13", "sort": "travel", "allowed": "yes", "paid": "yes"},
		"jobs":     {"name": "Roof", "client": "The Sharma family"},
		"savings":  {"area": "north", "saved": "300"},
		"court":    {"day": "2027-03-28", "hour": "18:00"},
	}[shelf]), with...)
}

// whoReads goes through who sees, changes, adds and deletes what.
func (j *judging) whoReads() {
	called := func(who string) string {
		if who == "" {
			return "a visitor"
		}
		return who
	}
	nobody, half := open(map[string][]string{}), map[string]map[string][]string{
		"shifts":   {"member": {"day"}, "role:manager": {"day", "note"}},
		"tasks":    {"member": {"state"}},
		"offers":   {"visitor": {"title"}, "member": {"contact"}},
		"expenses": {"role:boss": {"what", "net", "allowed"}, "role:book": {"what"}},
	}
	for _, shelf := range []string{"shifts", "tasks", "offers", "expenses"} {
		for _, who := range []string{"", "maya", "ben", "eve", "dan"} {
			j.read(called(who)+" and one of Maya's "+shelf, shelf, who, filled(shelf, "maya"))
			j.read(called(who)+" and one of Maya's "+shelf+" that waits", shelf, who, filled(shelf, "maya", held))
			j.read(called(who)+" and one of Maya's "+shelf+" from when nobody was told", shelf, who, filled(shelf, "maya", nobody))
			j.read(called(who)+" and one of Maya's "+shelf+" from when less was told", shelf, who, filled(shelf, "maya", open(half[shelf])))
		}
	}
	for _, shelf := range []string{"jobs", "savings", "court"} {
		for _, who := range []string{"", "maya", "ben"} {
			j.read(called(who)+" and one of Maya's "+shelf, shelf, who, filled(shelf, "maya"))
		}
	}
	// Who was told more than the rule says now is no wider than the rule.
	w := j.read("told more than the rule says now", "tasks", "ben", filled("tasks", "maya", open(map[string][]string{"member": {"title", "state", "details", "until"}, "visitor": {"title"}})))
	if !slices.Equal(w.Reads, []string{"title", "state"}) {
		j.t.Errorf("a narrower rule shows %v", w.Reads)
	}
	w = j.read("told then the rule grew", "tasks", "ben", filled("tasks", "maya", open(map[string][]string{"member": {"title"}})))
	if !slices.Equal(w.Reads, []string{"title"}) || len(w.Changes) > 0 {
		j.t.Errorf("a wider rule opens what was written before it: %v %v", w.Reads, w.Changes)
	}
	// What is worked out is shown with everything it is worked out from.
	w = j.read("worked out from something that was not told", "expenses", "dan", filled("expenses", "maya", open(map[string][]string{"role:boss": {"what", "net", "tax", "gross"}})))
	if slices.Contains(w.Reads, "tax") || slices.Contains(w.Reads, "gross") {
		j.t.Errorf("what is worked out tells more than it is made from: %v", w.Reads)
	}
	j.read("worked out and not named when it was told", "expenses", "dan", filled("expenses", "maya", open(map[string][]string{"role:boss": {"what", "net", "rate"}})))
	j.read("a role that no rule names is only a word", "shifts", "ola", filled("shifts", "maya"))
	j.read("a manager and her own shift", "shifts", "eve", filled("shifts", "eve"))
	j.read("a boss and his own expenses", "expenses", "dan", filled("expenses", "dan"))
	j.read("a boss and his own expenses that wait", "expenses", "dan", filled("expenses", "dan", held))
	j.read("somebody told under two names", "offers", "ben", filled("offers", "maya", open(map[string][]string{"visitor": {"title", "price", "words", "contact"}, "member": {"contact"}})))
	j.read("somebody told of a field that is not there any more", "tasks", "ben", filled("tasks", "maya", open(map[string][]string{"member": {"title", "colour"}})))
	j.read("a total tells nobody anything", "savings", "ben", rec("savings", "maya", words("area", "north", "saved", "300"), open(map[string][]string{"total": {"area", "saved"}, "member": {}})))

	// What it said before.
	steps := func(closed int) func(*judgeRec) {
		out := []memberdata.OnlineStep{
			{At: ago(30 * time.Hour), By: "member:" + judgedPeople["maya"].ID, Name: "Maya", Said: []memberdata.Said{{Field: "title", Was: "Paint", Now: "Paint the boat"}, {Field: "details", Now: "Two coats"}}},
			{At: ago(20 * time.Hour), By: "staff:anna", Name: "anna", Said: []memberdata.Said{{Field: "checked", Now: "yes"}}},
			{At: ago(10 * time.Hour), By: "member:" + judgedPeople["ben"].ID, Name: judgedPeople["ben"].Name, Said: []memberdata.Said{{Field: "state", Was: "to do", Now: "doing"}}}}
		for i := range closed {
			out[i].Closed = true
		}
		return logged(out...)
	}
	for _, who := range []string{"", "maya", "ben"} {
		j.read(called(who)+" and what it said before", "tasks", who, filled("tasks", "maya", steps(0)))
		j.read(called(who)+" and what it said before more people were told", "tasks", who, filled("tasks", "maya", steps(2)))
	}
}

// everyKind goes through what each kind of field takes.
func (j *judging) everyKind() {
	long := func(s string, n int) string { return strings.Repeat(s, n) }
	type edge struct{ name, value, kept, should string }
	same := func(name, v string) edge { return edge{name, v, v, "ok"} }
	none := func(name, v string) edge { return edge{name, v, "", "ok"} }
	no := func(name, v string) edge { return edge{name, v, "", "words"} }
	for _, x := range []struct {
		field string
		edges []edge
	}{
		{"line", []edge{none("nothing", ""), none("white space", " \t \u00a0\u2003"), same("one letter", "a"), same("as long as it may be", long("a", 4000)), no("one letter too long", long("a", 4001)),
			same("as long as it may be in Devanagari", long("न", 4000)), no("one letter too long in emoji", long("🙂", 4001)), {"too long by spaces at its ends", "  " + long("a", 4000) + "  ", long("a", 4000), "ok"},
			{"spaces at its ends", "  a b  ", "a b", "ok"}, {"a line break at its end", "a\r\n", "a", "ok"}, no("a line break in it", "a\nb"), no("a return in it", "a\rb"), same("a tab in it", "a\tb"),
			no("a bell in it", "a\u0007b"), no("a zero in it", "a\u0000b"), no("a deleted letter in it", "a\u007fb"), same("a high control character in it", "a\u0085b"), {"a next line sign at its end", "a\u0085", "a", "ok"},
			same("a byte order mark at its ends", "\ufeffa\ufeff"), {"a hard space at its ends", "\u00a0a\u00a0b\u00a0", "a\u00a0b", "ok"}, {"an ideographic space at its ends", "\u3000東京\u3000", "東京", "ok"},
			same("a zero width space", "\u200b"), same("a line separator in it", "a\u2028b"),
			{"turned round text", "hello \u202egnp.exe", "hello gnp.exe", "ok"}, {"turned round and back", "\u2067a\u2069 \u202ab\u202c \u202dc\u202c \u2066d\u2068", "a b c d", "ok"}, none("only what turns text round", "\u202e\u202c"),
			{"a turn before its spaces", "\u202e  a", "a", "ok"},
			same("Arabic with its marks", "السعر \u200f12\u200e kg\u061c"), same("Hebrew", "שלום 12"), same("Devanagari", "नमस्ते दुनिया, क्षमा"), same("Persian with a joiner", "می\u200cخواهم"), same("a family of emoji", "👩‍👩‍👧‍👦"),
			same("HTML stays text", `<script>alert("1")</script> & 'x'`), same("a formula of a spreadsheet", "=1+1"), same("a word that is a number of things", "__proto__")}},
		{"para", []edge{none("nothing", ""), {"lines as Windows ends them", "one\r\ntwo\r\n", "one\ntwo", "ok"}, {"lines as old computers ended them", "one\rtwo", "one\ntwo", "ok"}, same("many empty lines", "one\n\n\n\n\ntwo"),
			{"as long as it may be in Windows lines", long("a\r\n", 1999) + "ab", long("a\n", 1999) + "ab", "ok"}, no("one letter too long", long("a\n", 2000)+"a"), no("an escape in it", "a\u001b[31mb"),
			{"turned round text", "a\n\u202egnp.exe", "a\ngnp.exe", "ok"}, same("Arabic over two lines", "مرحبا\nالسعر 12"), none("empty lines", "\n\n \r\n")}},
		{"email", []edge{none("nothing", ""), same("an address", "maya@example.com"), {"spaces at its ends", " maya@example.com ", "maya@example.com", "ok"}, same("capitals stay", "Maya.Rai+club@Example.COM"), no("no at", "maya"), no("no dot", "maya@example"),
			no("a dot at the end", "maya@example."), no("a dot at the start", "maya@.com"), same("the shortest", "a@b.c"), same("two dots", "a@b..c"), no("nobody", "@example.com"), no("two ats", "a@b@c.com"), no("a space in it", "a b@c.com"),
			no("a hard space in it", "a\u00a0b@c.com"), no("a name before it", "Maya <maya@example.com>"), no("quotes", `"maya"@example.com`), same("64 letters before the at", long("a", 64)+"@example.com"), no("65 letters before the at", long("a", 65)+"@example.com"),
			same("254 bytes", "a@"+long("b", 248)+".com"), no("255 bytes", "a@"+long("b", 249)+".com"), same("letters that are not English", "आशा@example.com"), no("two lines", "a@b.c\nd@e.f"), {"turned round", "\u202emaya@example.com", "maya@example.com", "ok"}}},
		{"number", []edge{none("nothing", ""), same("a whole one", "12"), same("with decimals", "4.50"), same("less than nothing", "-3"), same("with a plus", "+7"), same("nothing at all", "0"), same("less than nothing at all", "-0"), same("noughts before it", "007"),
			same("no nought before the point", ".5"), same("nothing after the point", "5."), same("with an e", "1e3"), same("with a capital E and a minus", "1E-3"), same("the largest", "1.7976931348623157e308"), no("too large", "1e309"), same("too small to tell from nothing", "1e-400"),
			no("a comma", "1,5"), no("thousands apart", "1 000"), no("no number", "NaN"), no("without end", "Infinity"), no("without end the other way", "-inf"), no("letters after it", "12kg"), no("two minuses", "--1"), no("an e and no more", "1e"),
			no("only a point", "."), no("only a plus", "+"), no("Devanagari figures", "१२"), no("Arabic figures", "١٢"), no("a fraction", "1/2"), no("money", "£5"), no("a hex number", "0x10"), same("many figures", "0."+long("3", 300)), {"spaces at its ends", " 12 ", "12", "ok"},
			no("a true minus sign", "−3")}},
		{"day", []edge{none("nothing", ""), same("the day the clocks go on in London", "2027-03-28"), same("the day they go back", "2027-10-31"), same("the day they go on in New York", "2027-03-14"), same("29 February in a leap year", "2028-02-29"), no("29 February in another year", "2027-02-29"),
			no("30 February", "2028-02-30"), no("29 February 2100", "2100-02-29"), same("29 February 2000", "2000-02-29"), no("31 April", "2027-04-31"), no("month 13", "2027-13-01"), no("month 0", "2027-00-10"), no("day 0", "2027-01-00"), no("no noughts", "2027-1-1"),
			no("two figures of the year", "27-01-01"), no("five figures of the year", "10000-01-01"), same("the first year", "0001-01-01"), same("the last year", "9999-12-31"), no("with a time", "2027-01-01T10:00"), no("the other way round", "01-02-2027"), no("with slashes", "2027/01/02"),
			{"spaces at its ends", " 2027-01-02\n", "2027-01-02", "ok"}, no("not a day", "tomorrow"), no("Devanagari figures", "२०२७-०१-०२")}},
		{"choice", []edge{none("nothing", ""), same("one of them", "red"), same("one with a space", "sky blue"), same("one in Devanagari", "नीला"), {"spaces at its ends", " red ", "red", "ok"}, no("in capitals", "Red"), no("two spaces in it", "sky  blue"), no("none of them", "green"),
			no("two of them", "red,sky blue"), no("turned round", "\u202ered"), no("a word every object knows", "constructor")}},
		{"box", []edge{none("nothing", ""), same("ticked", "yes"), {"ticked as a browser says it", "on", "yes", "ok"}, {"ticked as a program says it", "true", "yes", "ok"}, no("not", "no"), no("in capitals", "YES"), no("a number", "1"), {"spaces at its ends", " on ", "yes", "ok"}}},
		{"spot", []edge{none("nothing", ""), {"a place", "27.7172,85.324", "27.71720, 85.32400", "ok"}, {"to about a metre", " 51.503351 , -0.119649 ", "51.50335, -0.11965", "ok"}, {"the south pole", "-90,-180", "-90.00000, -180.00000", "ok"}, no("too far north", "90.1,0"), no("too far east", "0,180.1"),
			no("one number", "51.5"), no("three numbers", "51.5,0,3"), no("words", "the market"), no("no number", "NaN,1"), {"with an e", "1e1,-2e0", "10.00000, -2.00000", "ok"}}},
	} {
		for _, e := range x.edges {
			got := j.write(x.field+": "+e.name, "diary", "maya", nil, say(x.field, e.value), e.should)
			if got != nil && got.V.Say[x.field] != e.kept {
				j.t.Errorf("%s: %s is kept as %+q, and should be %+q", x.field, e.name, got.V.Say[x.field], e.kept)
			}
		}
	}
	for _, x := range [][2]string{{"an underscore", "1_000"}, {"a hex number with its p", "0x1p3"}} {
		j.write("number: "+x[0], "diary", "maya", nil, say("number", x[1]), "ok")
		j.cases[len(j.cases)-1].Stricter = true
	}

	// Everything has to be filled in, and each is missing once.
	whole := words("line", "a", "para", "b", "email", "a@b.c", "number", "1", "day", "2027-03-28", "choice", "red", "box", "on")
	all := func() *judgeAsk { return (&judgeAsk{Say: maps.Clone(whole)}).with("paper", file(0, "a.txt")) }
	j.write("needed: all of it", "needed", "maya", nil, all(), "ok")
	for _, f := range slices.Sorted(maps.Keys(whole)) {
		ask := all()
		delete(ask.Say, f)
		j.write("needed: without the "+f, "needed", "maya", nil, ask, "words")
		had := rec("needed", "maya", maps.Clone(whole), holds("paper", file(0, "a.txt")))
		had.V.Say["box"] = "yes"
		j.write("needed: the "+f+" taken away", "needed", "maya", had, say(f, " "), "words")
	}
	j.write("needed: without the paper", "needed", "maya", nil, &judgeAsk{Say: maps.Clone(whole)}, "words")
	had := rec("needed", "maya", maps.Clone(whole), holds("paper", file(0, "a.txt")))
	had.V.Say["box"] = "yes"
	j.write("needed: the paper taken away", "needed", "maya", had, say().with("paper", nil), "words")
	j.write("needed: another paper", "needed", "maya", had, say().with("paper", file(1, "b.txt")), "ok")
	j.write("needed: one line and no more", "needed", "maya", had, say("line", "another"), "ok")

	// More and less than a list asks.
	full := words("line", "a", "para", "b", "email", "a@b.c", "number", "1", "day", "2027-03-28", "choice", "red", "box", "yes", "spot", "1.00000, 2.00000")
	j.write("diary: nothing at all is a record too", "diary", "maya", nil, say(), "ok")
	j.write("diary: all of it at once", "diary", "maya", nil, (&judgeAsk{Say: maps.Clone(full)}).with("paper", file(0, "a.txt")), "ok")
	j.write("diary: all of it taken away", "diary", "maya", rec("diary", "maya", maps.Clone(full), holds("paper", file(0, "a.txt"))),
		say("line", "", "para", "", "email", "", "number", "", "day", "", "choice", "", "box", "", "spot", "").with("paper", nil), "ok")
	j.write("diary: two wrong and one right", "diary", "maya", nil, say("line", "a", "number", "x", "day", "y"), "words")
	j.write("diary: a field nobody asked for is left out", "diary", "maya", nil, say("line", "a", "colour", "red"), "ok")
	j.write("diary: a field nobody asked for changes nothing", "diary", "maya", rec("diary", "maya", words("line", "a")), say("line", "b", "colour", "red"), "ok")
	j.write("diary: the name of a file without the file", "diary", "maya", nil, say("paper", "a.txt"), "words")
	j.write("diary: another file of the same name", "diary", "maya", rec("diary", "maya", words(), holds("paper", file(0, "a.txt"))), say().with("paper", file(1, "a.txt")), "ok")
	j.write("diary: a change that leaves the file", "diary", "maya", rec("diary", "maya", words(), holds("paper", file(0, "a.txt"))), say("line", "b"), "ok")
	j.write("diary: 0.1 and 0.2 stay as they were typed", "diary", "maya", nil, say("number", "0.1", "line", "0.2"), "ok")

	// A field that is asked on an answer.
	for _, x := range []struct {
		name, should string
		ask          *judgeAsk
	}{
		{"asked: coming, and how many", "ok", say("comes", "yes", "how_many", "3")},
		{"asked: coming, and not how many", "words", say("comes", "yes")},
		{"asked: not coming, and nothing more", "ok", say("comes", "no")},
		{"asked: not coming, and how many all the same", "ok", say("comes", "no", "how_many", "3")},
		{"asked: not coming, and what is not asked is not looked at", "ok", say("comes", "no", "how_many", "many")},
		{"asked: a diet and which", "ok", say("comes", "no", "diet", "on", "which", "no nuts")},
		{"asked: a diet and not which", "words", say("comes", "no", "diet", "on")},
		{"asked: which without the diet", "ok", say("comes", "no", "which", "no nuts")},
	} {
		j.write(x.name, "asks", "maya", nil, x.ask, x.should)
	}
	j.write("asked: coming no more, so how many goes", "asks", "maya", rec("asks", "maya", words("comes", "yes", "how_many", "3")), say("comes", "no", "how_many", "3"), "ok")
}

// team goes through roles, decisions, holding back and history.
func (j *judging) team() {
	lacks := func(r *judgeRec, field string) {
		if r != nil && r.V.Say[field] != "" {
			j.t.Errorf("%s: %s is still %q", j.cases[len(j.cases)-1].Name, field, r.V.Say[field])
		}
	}
	shift := func(with ...func(*judgeRec)) *judgeRec { return filled("shifts", "maya", with...) }
	expense := func(with ...func(*judgeRec)) *judgeRec { return filled("expenses", "maya", with...) }

	j.write("a new shift", "shifts", "maya", nil, say("day", "2027-03-28", "people", "2"), "ok")
	j.write("a new shift of a manager", "shifts", "eve", nil, say("day", "2027-03-28", "people", "1", "note", "Mine"), "ok")
	j.write("a new shift that is decided already", "shifts", "eve", nil, say("day", "2027-03-28", "people", "1", "decision", "yes"), "ok")
	lacks(j.cases[len(j.cases)-1].Want.Rec, "decision")
	j.write("a manager decides", "shifts", "eve", filled("shifts", "maya", func(r *judgeRec) { delete(r.V.Say, "decision"); delete(r.V.Say, "reason") }), say("decision", "yes", "reason", "Fine"), "ok")
	j.write("a manager decides the other way", "shifts", "eve", shift(), say("decision", "no"), "ok")
	j.write("a manager takes the decision back", "shifts", "eve", shift(), say("decision", "", "reason", ""), "ok")
	j.write("a manager decides the same once more", "shifts", "eve", shift(), say("decision", "yes"), "ok")
	j.write("a manager does not decide on her own", "shifts", "eve", filled("shifts", "eve"), say("decision", "yes"), "gone")
	j.write("whoever asked does not decide", "shifts", "maya", shift(), say("decision", "yes"), "gone")
	j.write("another member does not decide", "shifts", "ben", shift(), say("decision", "yes"), "gone")
	j.write("a role no rule names does not decide", "shifts", "ola", shift(), say("decision", "yes"), "gone")
	j.write("a manager does not decide on what waits", "shifts", "eve", shift(held), say("decision", "yes"), "gone")
	j.write("a manager does not decide on what she is not shown", "shifts", "eve", shift(open(map[string][]string{"member": {"day", "people", "state"}})), say("decision", "yes"), "gone")
	j.write("a decision that is none", "shifts", "eve", shift(), say("decision", "perhaps"), "words")
	j.write("a manager does not move the day", "shifts", "eve", shift(), say("day", "2027-03-29"), "gone")
	j.write("a manager switches it off, as any member may", "shifts", "eve", shift(), say("state", "off"), "ok")
	j.write("a manager switches it off and decides", "shifts", "eve", shift(), say("state", "off", "decision", "no", "reason", "Nobody comes"), "ok")

	lacks(j.write("the day changes, so the decision goes", "shifts", "maya", shift(), say("day", "2027-03-29"), "ok"), "decision")
	lacks(j.write("the note changes, so the decision goes", "shifts", "maya", shift(), say("note", "No keys"), "ok"), "reason")
	lacks(j.write("another member changes what was decided on", "shifts", "ben", shift(), say("state", "off"), "ok"), "decision")
	if r := j.write("saved without a change, so the decision stays", "shifts", "maya", shift(), say("day", "2027-03-28", "people", "2", "state", "on", "note", "I bring the keys", "phone", "+977 1 4000000"), "ok"); r.V.Say["decision"] != "yes" || len(r.V.Log) > 0 {
		j.t.Error("saving the same takes the decision away")
	}
	j.write("spaces at the end are no change", "shifts", "maya", shift(), say("note", "I bring the keys  "), "ok")
	j.write("somebody else's phone is not there", "shifts", "ben", shift(), say("phone", "1"), "gone")
	j.write("one field they may and one they may not", "shifts", "ben", shift(), say("state", "off", "note", "x"), "gone")

	lacks(j.write("the amount changes after it was allowed", "expenses", "maya", expense(), say("net", "1200"), "ok"), "allowed")
	lacks(j.write("another receipt after it was allowed", "expenses", "maya", expense(holds("receipt", file(0, "a.txt"))), say().with("receipt", file(1, "a.txt")), "ok"), "allowed")
	lacks(j.write("the receipt is taken away after it was allowed", "expenses", "maya", expense(holds("receipt", file(0, "a.txt"))), say().with("receipt", nil), "ok"), "paid")
	j.write("the book sorts it, which is no part of the decision", "expenses", "dan", expense(), say("sort", "food"), "ok")
	j.write("the boss allows and the book pays at once", "expenses", "dan", filled("expenses", "maya", func(r *judgeRec) { delete(r.V.Say, "allowed"); delete(r.V.Say, "paid") }), say("allowed", "yes", "paid", "on"), "ok")
	j.write("one decision leaves the other", "expenses", "ola", expense(), say("paid", ""), "ok")
	j.write("nobody writes what is worked out", "expenses", "maya", expense(), say("gross", "1"), "gone")
	j.write("nobody fills in what is worked out", "expenses", "maya", nil, say("what", "x", "net", "1", "gross", "1"), "ok")
	j.write("nobody sorts their own where only the book may", "expenses", "maya", expense(), say("sort", "food"), "gone")
	j.write("the book sorts its own", "expenses", "dan", filled("expenses", "dan"), say("sort", "food"), "ok")
	j.write("a receipt that is not read by the book is not changed by it", "expenses", "ola", expense(holds("receipt", file(0, "a.txt"))), say().with("receipt", file(1, "b.txt")), "gone")

	// Somebody looks first.
	offer := func(with ...func(*judgeRec)) *judgeRec { return filled("offers", "maya", with...) }
	waits := func(r *judgeRec) {
		if r == nil || r.Held != 1 {
			j.t.Errorf("%s: it does not wait", j.cases[len(j.cases)-1].Name)
		}
	}
	waits(j.write("a new offer waits", "offers", "maya", nil, say("title", "A chair", "price", "5"), "ok"))
	waits(j.write("held again after a change", "offers", "maya", offer(), say("words", "Now with a bell"), "ok"))
	waits(j.write("held again though nothing changed", "offers", "maya", offer(), say("words", "Blue, a little rust"), "ok"))
	waits(j.write("held again after somebody else's change", "offers", "ben", offer(), say("words", "I know this bicycle"), "ok"))
	waits(j.write("still held after its owner's change", "offers", "maya", offer(held), say("price", "39"), "ok"))
	j.write("somebody else changes nothing that waits", "offers", "ben", offer(held), say("words", "x"), "gone")
	if r := j.write("one that was held stays so where nobody looks first", "tasks", "maya", filled("tasks", "maya", held), say("title", "Paint it"), "ok"); r.Held != 1 {
		j.t.Error("one that was held is shown by its owner's change")
	}
	j.write("another member leaves one that is not held so", "tasks", "ben", filled("tasks", "maya"), say("state", "done"), "ok")

	// Who was told.
	old := open(map[string][]string{"member": {"title"}})
	if r := j.write("its owner writes again and was told of the rule as it is now", "tasks", "maya", filled("tasks", "maya", old), say("state", "done"), "ok"); !slices.Equal(r.V.Open["member"], []string{"title", "state"}) {
		j.t.Errorf("open is %v", r.V.Open)
	}
	j.write("somebody else's change does not tell its owner", "tasks", "ben", filled("tasks", "maya", open(map[string][]string{"member": {"title", "state", "details"}})), say("state", "done"), "ok")
	j.write("somebody else does not change what they were not told of", "tasks", "ben", filled("tasks", "maya", old), say("state", "done"), "gone")
	j.write("totals are told too", "savings", "maya", nil, say("area", "north", "saved", "12.5"), "ok")
	j.write("totals are told again", "savings", "maya", rec("savings", "maya", words("area", "north", "saved", "1"), open(map[string][]string{})), say("saved", "2"), "ok")

	// What it said before.
	step := func(at time.Duration, by, field, was, now string) memberdata.OnlineStep {
		return memberdata.OnlineStep{At: ago(at), By: by, Name: calledIn(by), Said: []memberdata.Said{{Field: field, Was: was, Now: now}}}
	}
	maya, ben := memberdata.ByMember(judgedPeople["maya"].ID), memberdata.ByMember(judgedPeople["ben"].ID)
	j.write("a change is written down", "tasks", "maya", filled("tasks", "maya"), say("title", "Paint the boats", "details", ""), "ok")
	j.write("somebody else's change is written down", "tasks", "ben", filled("tasks", "maya", logged(step(time.Hour, maya, "title", "x", "Paint the boat"))), say("state", "done"), "ok")
	if r := j.write("more people are told, so what was written before is closed", "tasks", "maya", filled("tasks", "maya", old, logged(step(time.Hour, maya, "title", "x", "Paint the boat"))), say("state", "done"), "ok"); len(r.V.Log) != 2 || !r.V.Log[0].Closed || !r.V.Log[1].Closed {
		j.t.Errorf("the log is %+v", r.V.Log)
	}
	j.write("no more people are told, so nothing is closed", "tasks", "maya", filled("tasks", "maya", logged(step(time.Hour, ben, "state", "to do", "doing"))), say("state", "done"), "ok")
	j.write("fewer people are told, so nothing is closed", "tasks", "maya", filled("tasks", "maya", open(map[string][]string{"member": {"title", "state", "details"}}), logged(step(time.Hour, ben, "state", "to do", "doing"))), say("state", "done"), "ok")
	long := strings.Repeat("नमस्ते ", 60)
	j.write("a long answer is kept short in the log", "tasks", "maya", filled("tasks", "maya"), say("details", long), "ok")
	j.write("a long answer that is changed at its end is written down", "tasks", "maya", filled("tasks", "maya", func(r *judgeRec) { r.V.Say["details"] = strings.TrimSpace(long) }), say("details", long+"!"), "ok")
	j.write("500 bytes are kept whole in the log", "tasks", "maya", filled("tasks", "maya"), say("details", strings.Repeat("a", 500)), "ok")
	j.write("501 bytes are not", "tasks", "maya", filled("tasks", "maya"), say("details", strings.Repeat("a", 501)), "ok")
	var many []memberdata.OnlineStep
	for i := range memberdata.MaxSteps {
		many = append(many, step(time.Duration(200-i)*time.Minute, ben, "state", "to do", "doing"))
	}
	if r := j.write("the oldest of 100 steps goes", "tasks", "ben", filled("tasks", "maya", logged(many...)), say("state", "done"), "ok"); len(r.V.Log) != 100 {
		j.t.Errorf("%d steps are kept", len(r.V.Log))
	}
	j.write("a list without a history keeps none", "offers", "maya", offer(), say("price", "1"), "ok")
	j.write("a file in the log is only its name", "expenses", "maya", expense(), say().with("receipt", file(2, "train.txt")), "ok")

	// Who may not write at all.
	j.write("nobody adds where no rule lets them", "board-shut", "maya", nil, say("page", "index", "body", "Hello"), "gone")
	j.write("somebody else's diary is not there", "diary", "ben", rec("diary", "maya", words("line", "a")), say("line", "b"), "gone")
	j.write("a change that asks nothing", "tasks", "maya", filled("tasks", "maya"), say(), "gone")
	j.write("hours for a job, by a manager without the day", "hours", "eve", nil, say("job", "", "time", "2"), "words")
}
