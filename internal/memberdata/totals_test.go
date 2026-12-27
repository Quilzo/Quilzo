// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func totalled(least int, fields ...string) Rule {
	return Rule{Who: Anyone, May: Total, Fields: fields, Least: least}
}

func TestATotalIsShownWhereARuleSaysSo(t *testing.T) {
	c := costs()
	q := Question{Show: Sum, Of: "price", By: "area"}
	if err := c.CheckTotal(q, true); err != ErrNoTotals {
		t.Errorf("totals with no rule: %v", err)
	}
	c = costs(Rule{Who: Member, May: Total, Fields: []string{"price", "area", Added}})
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckTotal(q, true); err != nil {
		t.Error(err)
	}
	if err := c.CheckTotal(q, false); err != ErrNoTotals {
		t.Errorf("a visitor is shown what members are: %v", err)
	}
	for why, q := range map[string]Question{
		"always one person's own":                {Show: Highest, Of: "price"},
		"the rule for totals does not name day":  {Show: Count, By: "day"},
		"the rule for totals does not name size": {Show: Count, Where: map[string][]string{"size": {"Big"}}},
		"picked out by it":                       {Show: Count, Where: map[string][]string{"what": {"Thing"}}},
	} {
		if err := c.CheckTotal(q, true); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, and not %q", err, why)
		}
	}
	// No rule to read is one to see totals, nor the other way about.
	if got := c.Shared(true); len(got) != 0 {
		t.Errorf("a rule for totals shows records: %v", got)
	}
	if got := c.SeenBy(); !strings.Contains(got, "Nobody else sees what is written here") || !strings.Contains(got, "only for 5 people or more") {
		t.Errorf("whoever writes one is told %q", got)
	}
	for why, r := range map[string]Rule{
		"between 3 and 1000 people":           {Who: Member, May: Total, Fields: []string{"price"}, Least: 2},
		"is not a number, a choice or a date": {Who: Member, May: Total, Fields: []string{"what"}},
		"for people who may not read":         {Who: Staff, May: Total, Fields: []string{"price"}},
		"for a rule that allows totals":       {Who: Member, May: Read, Fields: []string{"price"}, Least: 9},
	} {
		c := costs(r)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%v, and not %q", err, why)
		}
	}
}

// askTotal is a total as somebody who may not read the records is shown it.
func askTotal(t *testing.T, st *Store, c *Collection, q Question) Answer {
	t.Helper()
	if err := c.CheckTotal(q, false); err != nil {
		t.Fatal(err)
	}
	a, err := st.Total(c, q)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// near is whether a total is what it should be, give or take what one person
// adds, and half as much again for rounding it.
func near(x Cell, want, give float64) bool {
	return !x.Held && x.Given && math.Abs(x.Value-want) <= give*3/2
}

func TestATotalOfTooFewIsHeldBack(t *testing.T) {
	sum, byArea := Question{Show: Sum, Of: "price"}, Question{Show: Sum, Of: "price", By: "area"}
	type some struct {
		people      int
		price, area string
		each        int
	}
	for name, x := range map[string]struct {
		some []some
		q    Question
		all  float64 // what it comes to; nought when it is held back
		bars string
	}{
		"four people are too few":             {[]some{{4, "10", "North", 1}}, sum, 0, ""},
		"one person with many records is one": {[]some{{1, "10", "North", 30}}, sum, 0, ""},
		"five are enough":                     {[]some{{5, "10", "North", 1}}, sum, 50, ""},
		"one who is half of it is told":       {[]some{{1, "9000", "North", 1}, {30, "10", "North", 1}}, sum, 0, ""},
		// Whether nobody or a few chose the others is not said: when
		// everybody gave one answer, that would say it of each.
		"few and none look the same":       {[]some{{6, "10", "North", 1}, {4, "10", "South", 1}}, byArea, 100, "North=60 South=held East=held"},
		"all of enough":                    {[]some{{6, "10", "North", 1}, {5, "10", "South", 1}, {9, "10", "East", 1}}, byArea, 200, "North=60 South=50 East=90"},
		"that a few did not say is unsaid": {[]some{{6, "10", "North", 1}, {2, "10", "", 1}}, byArea, 80, "North=60 South=held East=held"},
	} {
		t.Run(name, func(t *testing.T) {
			c, st := costs(totalled(5, "price", "area")), opened(t)
			if err := c.Validate(); err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, s := range x.some {
				for range s.people {
					for range s.each {
						keepOne(t, st, &c, person(n), spent(s.price, s.area, "2026-06-01"))
					}
					n++
				}
			}
			a := askTotal(t, st, &c, x.q)
			if x.all == 0 && a.All != (Cell{Held: true}) || x.all != 0 && !near(a.All, x.all, 10) {
				t.Errorf("all of it is %+v, and not about %v", a.All, x.all)
			}
			var bars []string
			for i, g := range a.Groups {
				cell, was := a.Cells[i][0], "held"
				if !cell.Held {
					people := 0
					for _, s := range x.some {
						if s.area == g.Name {
							people += s.people
						}
					}
					if !near(cell, float64(people*10), 10) || people < 5 {
						t.Errorf("%s is %+v of %d people", g.Name, cell, people)
					}
					was = strconv.Itoa(people * 10)
				}
				if cell.N != 0 {
					t.Errorf("%s says how many records it is of: %+v", g.Name, cell)
				}
				bars = append(bars, g.Name+"="+was)
			}
			if got := strings.Join(bars, " "); got != x.bars {
				t.Errorf("the bars are %q, not %q", got, x.bars)
			}
		})
	}
}

// Two totals that differ by one person say little more of them than chance
// does: a filter that leaves them out, a day more or less, or the same total
// before and after they joined. Over many tries, what the difference is when
// they added nothing, and when they added as much as anybody, is much the
// same; and so is how many there are when one joined and when one who was
// there changed something.
func TestTwoTotalsDoNotTellTheOneBetweenThem(t *testing.T) {
	c := costs(totalled(5, "price"))
	told := func(theirs string, show string) map[float64]int {
		out := map[float64]int{}
		for round := range 4000 {
			salt := []byte(strconv.Itoa(round))
			var recs []Record
			for i := range 12 {
				recs = append(recs, Record{ID: strconv.Itoa(i), Owner: person(i), Values: spent("10", "North", "")})
			}
			q := Question{Show: show, Of: "price"}
			without := c.moved(q, recs, salt)
			if theirs == "" {
				recs[3].Updated = time.Unix(1, 0)
			} else {
				recs = append(recs, Record{ID: "ana", Owner: ana, Values: spent(theirs, "North", "")})
			}
			out[math.Round((c.moved(q, recs, salt).Value-without.Value)*10)/10]++
		}
		return out
	}
	for name, x := range map[string]struct{ a, b, show string }{
		"what they added": {"0", "10", Sum}, "that they are there": {"", "10", Count},
	} {
		no, yes := told(x.a, x.show), told(x.b, x.show)
		both := 0
		for d, n := range no {
			both += min(n, yes[d])
		}
		if both < 4000/4 {
			t.Errorf("%s shows: a difference tells it apart but for %d in 4000 tries: %v and %v", name, both, no, yes)
		}
	}
	// Asked again, or as part of something else, the same records are moved
	// by the same, so no number of askings adds up to the answer.
	var recs []Record
	for i := range 7 {
		recs = append(recs, Record{ID: strconv.Itoa(i), Owner: person(i), Values: spent("10", "North", "")})
	}
	narrowed := Question{Show: Sum, Of: "price", By: "area", Where: map[string][]string{"area": {"North"}}}
	if a, b := c.moved(Question{Show: Sum, Of: "price"}, recs, []byte("s")), c.moved(narrowed, recs, []byte("s")); a != b {
		t.Errorf("the same records come to %v and to %v", a, b)
	}
}

// Days of too few become the weeks, or the months, that are of enough, and a
// day before any other is not said to be there.
func TestATotalOverTimeTakesStepsOfEnough(t *testing.T) {
	c := costs(totalled(5, "day"))
	fresh := func() *Store {
		st := opened(t)
		st.Now = func() time.Time { return time.Date(2026, 6, 20, 9, 0, 0, 0, time.UTC) }
		return st
	}
	q, st := Question{Show: Count, By: "day", Every: "day"}, fresh()
	for d := 1; d <= 9; d++ {
		keepOne(t, st, &c, person(d), spent("1", "", fmt.Sprintf("2026-05-%02d", d)))
		keepOne(t, st, &c, person(d), spent("1", "", fmt.Sprintf("2026-06-%02d", d)))
	}
	if a := askTotal(t, st, &c, q); a.Every != "month" || len(a.Groups) != 2 || !near(a.Cells[0][0], 9, 1) {
		t.Errorf("by %s: %s", a.Every, values(a))
	}
	st = fresh()
	keepOne(t, st, &c, ana, spent("1", "", "1961-02-03"))
	for d := 1; d <= 9; d++ {
		keepOne(t, st, &c, person(d), spent("1", "", "2026-06-02"))
	}
	if a := askTotal(t, st, &c, q); len(a.Groups) != 1 || a.Groups[0].Day.Year() != 2026 {
		t.Errorf("somebody's own day shows: %+v", a.Groups)
	}
}

// A total that moved each time somebody added something would say what they
// added. It moves when as many have as the smallest group is.
func TestATotalWaitsUntilEnoughPeopleHaveChangedIt(t *testing.T) {
	now := time.Date(2026, 6, 10, 9, 0, 0, 0, time.UTC)
	c, st := costs(totalled(5, "price")), opened(t)
	st.Now = func() time.Time { return now }
	see := func(st *Store) Answer {
		now = now.Add(time.Hour)
		return askTotal(t, st, &c, Question{Show: Sum, Of: "price"})
	}
	for i := range 4 {
		keepOne(t, st, &c, person(i), spent("10", "", ""))
		if a := see(st); !a.All.Held {
			t.Fatalf("of %d people it is %+v", i+1, a.All)
		}
	}
	keepOne(t, st, &c, person(4), spent("10", "", ""))
	first := see(st)
	if !near(first.All, 50, 10) {
		t.Fatalf("of five it is %+v", first.All)
	}
	same := func(why string, st *Store) {
		t.Helper()
		if a := see(st); a.All != first.All || !a.AsOf.Equal(first.AsOf) {
			t.Fatalf("%s shows: %+v", why, a)
		}
	}
	same("time going by", st)
	// One person, however often they change theirs, or go and come back, is
	// one, and is never two.
	r := keepOne(t, st, &c, person(9), spent("7", "", ""))
	for i := range 8 {
		if _, err := st.Change(c.Name, person(9), r.ID, []string{"price"}, map[string]string{"price": strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
		same("one person's change", st)
	}
	if _, err := st.EraseOwner(person(0)); err != nil {
		t.Fatal(err)
	}
	same("one who left", st)
	keepOne(t, st, &c, person(0), spent("10", "", ""))
	same("one who left and came back", st)
	again, err := Open(st.Dir)
	if err != nil {
		t.Fatal(err)
	}
	again.Now = st.Now
	same("starting again", again)
	for i := range 2 {
		keepOne(t, st, &c, person(10+i), spent("20", "", ""))
		same("four people's changes", st)
	}
	keepOne(t, st, &c, person(12), spent("20", "", ""))
	if a := see(st); !near(a.All, 117, 20) || a.AsOf.Equal(first.AsOf) {
		t.Errorf("after five it is %+v", a)
	}
}

func TestWhatIsKeptOfTotalsIsNobodys(t *testing.T) {
	c, st := costs(totalled(5, "price", "area")), opened(t)
	for i := range 7 {
		keepOne(t, st, &c, person(i), spent("1234567", "North", ""))
	}
	q := Question{Show: Sum, Of: "price", By: "area"}
	askTotal(t, st, &c, q)
	path := filepath.Join(st.Dir, c.Name, totalsFile)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), person(3)) || strings.Contains(string(body), "1234567") || strings.Contains(string(body), strconv.Itoa(7*1234567)) {
		t.Errorf("the file names somebody, or says what they wrote: %s", body)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Errorf("others may read it: %v %v", fi.Mode(), err)
	}
	if recs, err := st.All(c.Name); err != nil || len(recs) != 7 {
		t.Errorf("beside it, %d records are read: %v", len(recs), err)
	}
	// Everybody going leaves nothing that is shown of them, or kept.
	for i := range 7 {
		if _, err := st.EraseOwner(person(i)); err != nil {
			t.Fatal(err)
		}
	}
	if a := askTotal(t, st, &c, q); a.shows() {
		t.Errorf("with nobody left it says %+v", a)
	}
	if body, _ = os.ReadFile(path); strings.Contains(string(body), "given") {
		t.Errorf("with nobody left it keeps %s", body)
	}
}

// Somebody who was told that nobody would see totals of theirs is in none.
func TestOnlyWhatWasWrittenKnowingOfTheTotalsIsInThem(t *testing.T) {
	was, c, st := costs(), costs(totalled(5, "price", "area")), opened(t)
	q := Question{Show: Count}
	for i := range 30 {
		keepOne(t, st, &was, person(i), spent("10", "North", ""))
	}
	if a := askTotal(t, st, &c, q); a.shows() {
		t.Errorf("shown %+v", a)
	}
	for i := range 6 {
		keepOne(t, st, &c, person(40+i), spent("10", "North", ""))
	}
	if a := askTotal(t, st, &c, q); !near(a.All, 6, 1) {
		t.Errorf("shown %+v", a.All)
	}
}

func TestWhatASectionAsks(t *testing.T) {
	c := costs(totalled(5, "price"))
	of := func(d map[string]any) string {
		a := c.Asks(d)
		var out []string
		for _, f := range a.Figures {
			out = append(out, f.Label+f.Key())
		}
		return fmt.Sprintf("%s %v %v %s", a.View, a.Mine, a.Totals, strings.Join(out, " "))
	}
	for want, d := range map[string]map[string]any{
		`figures true false Spent{"show":"sum","of":"price","where":{"area":["North","South"]},"last_days":7,"day":"day"} {"show":"count","where":{"area":["East"]},"last_days":7,"day":"day"}`: {
			"view": "figures", "whose": "mine", "last_days": 7.0, "date": "day", "where": map[string]any{"area": []any{"North", "South"}},
			"figures": []any{map[string]any{"label": "Spent", "of": "price"}, map[string]any{"where": map[string]any{"area": "East"}}}},
		`bars false false {"show":"count","by":"area"}`: {"view": "bars"},
		`columns false true {"show":"average","of":"price","by":"added","every":"week","last_days":30,"day":"added"}`: {
			"view": "columns", "whose": "totals", "show": "average", "of": "price", "every": "week", "last_days": 30.0},
		`line false false {"show":"count","by":"day","split":"size","last_days":30,"day":"day"}`: {
			"view": "line", "group": "day", "split": "size", "last_days": 30.0},
		`table false false `: {"view": "table"},
	} {
		if got := of(d); got != want {
			t.Errorf("%v asks\n%s, not\n%s", d, got, want)
		}
	}
	if err := c.CheckAsks(map[string]any{"view": "figures", "figures": []any{map[string]any{"label": "Spent", "show": "sum", "of": "area"}}}); err == nil ||
		!strings.Contains(err.Error(), "the figure “Spent”: it shows the sum of area") {
		t.Errorf("%v", err)
	}
	if err := c.CheckAsks(map[string]any{"view": "bars", "whose": "totals"}); err == nil || !strings.Contains(err.Error(), "the rule for totals does not name area") {
		t.Errorf("%v", err)
	}
}

func BenchmarkWorked(b *testing.B) {
	c := costs()
	var recs []Record
	for i := range 5000 {
		recs = append(recs, Record{ID: strconv.Itoa(i), Values: spent("12.5", "North", "2026-06-01")})
	}
	for b.Loop() {
		c.WorkedAll(recs, time.Now())
	}
}

// A total that is shown is kept until enough people change something, so it
// is of whole spreadsheets: neither of the half that was there while one was
// being brought in, nor without the rest for as long as nobody else writes.
func TestATotalIsOfWholeSpreadsheets(t *testing.T) {
	c := costs(totalled(5, "price"))
	q := Question{Show: Sum, Of: "price"}
	rows := func(from, to int) (out []Row) {
		for n := from; n < to; n++ {
			out = append(out, Row{Owner: person(n), Values: map[string]string{"what": "Kit", "price": "10"}})
		}
		return out
	}
	kept := func(st *Store) int {
		t.Helper()
		var k kept
		body, err := os.ReadFile(filepath.Join(st.Dir, c.Name, totalsFile))
		if err != nil || json.Unmarshal(body, &k) != nil {
			t.Fatalf("no total was kept: %v", err)
		}
		return k.Shown[q.Key()].People
	}

	// Half of it is there as somebody looks, and the rest as they ask what
	// it comes to.
	st, now := opened(t), time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	st.Now = func() time.Time { return now }
	half, err := st.Bring(&c, rows(0, 30))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range half[10:] {
		if err := os.RemoveAll(filepath.Join(st.Dir, c.Name, r.Owner)); err != nil {
			t.Fatal(err)
		}
	}
	if recs, _, _, err := st.Look(c.Name); err != nil || len(recs) != 10 {
		t.Fatalf("a look half way sees %d: %v", len(recs), err)
	}
	if err := st.writeAll(half[10:]); err != nil {
		t.Fatal(err)
	}
	if a := askTotal(t, st, &c, q); !near(a.All, 300, 10) || kept(st) != 30 {
		t.Errorf("the total is %+v, of %d people", a.All, kept(st))
	}

	// One brought in a moment after a total was shown is seen to be new,
	// however many rows it has.
	now = now.Add(time.Millisecond)
	if _, err := st.Bring(&c, rows(30, 1030)); err != nil {
		t.Fatal(err)
	}
	if a := askTotal(t, st, &c, q); !near(a.All, 10300, 10) || kept(st) != 1030 {
		t.Errorf("after the next, the total is %+v, of %d people", a.All, kept(st))
	}
}
