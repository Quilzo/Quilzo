// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/form"
)

// Totals of records that whoever sees them may not read: how many people
// asked for help this month, what a neighbourhood saved together. Nobody
// sees one unless a rule says so, and names the fields:
//
//	{"who": "anyone", "may": "total", "fields": ["saved", "area"], "smallest_group": 5}
//
// It shows them no record, no name and no value. Three things keep them from
// working one out, by themselves or by holding two totals side by side.
//
// A total is of enough people. One of fewer than the rule's smallest group,
// counted by whose the records are, is not shown, and none is told from few.
// Nor is one that a single person makes up half of. The lowest and the
// highest are always somebody's own, and are no totals.
//
// Each is moved a little, up or down, by at most what the person who adds
// most to it adds (moved). So where two differ by one person, as by a filter
// or by a day more, the difference is as much chance as it is that person's.
// The same records are always moved by the same, so asking in many ways does
// not wear it away.
//
// And each is kept, and worked out again only once as many people as the
// smallest group have added, changed or deleted something (Store.Total). A
// page that was always up to date would show what each person added to
// whoever was watching; and somebody who changes their own again and again
// is still one.
//
// Only what was written by somebody told of the totals is in them
// (Record.Open, shared.go).
//
// What this does not do: somebody with many accounts is many people, so
// where anybody may sign up the smallest group is no wall. And what is so of
// everybody in a group is known of each of them.

// Total is what a rule allows that shows what fields come to for everybody
// together, and no record.
const Total = "total"

const (
	// DefaultLeast is the smallest group of people a total is of, where the
	// rule does not say, and MinLeast the smallest it may say: with two,
	// each knows the other's.
	DefaultLeast = 5
	MinLeast     = 3
	maxLeast     = 1000

	totalsFile = ".totals.json"
	// maxKept is how many totals of a collection are kept; a page asks for
	// a few, and what is no longer asked for goes when there are more.
	maxKept = 200
)

// validateTotals holds the rules that allow totals to what one may allow.
func (c *Collection) validateTotals() error {
	for i, r := range c.Rules {
		why := ""
		switch {
		case r.May != Total && r.Least != 0:
			why = "a smallest group is for a rule that allows totals"
		case r.May != Total:
		case r.Who != Member && r.Who != Anyone:
			why = "totals are for people who may not read the records, member or anyone; " + r.Who + " reads them"
		case r.Least != 0 && (r.Least < MinLeast || r.Least > maxLeast):
			why = fmt.Sprintf("the smallest group a total is of is between %d and %d people, and not %d", MinLeast, maxLeast, r.Least)
		default:
			for _, f := range r.Fields {
				if k, _ := c.Gives(f); k != form.Number && !c.sorted(f) && !c.dated(f) {
					why = f + " is not a number, a choice or a date, so it comes to no total"
				}
			}
		}
		if why != "" {
			return fmt.Errorf("%s, rule %d: %s", c.Name, i+1, why)
		}
	}
	return nil
}

// Totalled is the fields a rule lets somebody see totals of: whoever opens
// the page, and with signedIn, anybody with an account.
func (c *Collection) Totalled(signedIn bool) []string {
	var out []string
	for _, r := range c.Rules {
		if r.May == Total && (r.Who == Anyone || signedIn) {
			for _, f := range r.Fields {
				if !slices.Contains(out, f) {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

// Least is the smallest group of people any total of the collection is of:
// the largest its rules name.
func (c *Collection) Least() int {
	least := 0
	for _, r := range c.Rules {
		if r.May == Total && r.Least == 0 {
			least = max(least, DefaultLeast)
		} else if r.May == Total {
			least = max(least, r.Least)
		}
	}
	return max(least, MinLeast)
}

// CheckTotal says why somebody may not be shown a question's total.
func (c *Collection) CheckTotal(q Question, signedIn bool) error {
	if err := q.Check(c); err != nil {
		return err
	}
	if q.Show == Lowest || q.Show == Highest {
		return fmt.Errorf("the %s is always one person's own, so it is not shown as a total; show the sum or the average", q.Show)
	}
	may := c.Totalled(signedIn)
	if len(may) == 0 {
		return ErrNoTotals
	}
	for f := range q.Where {
		if !c.sorted(f) {
			return fmt.Errorf("totals are not narrowed by %s, which is not a choice; one record could be picked out by it", f)
		}
	}
	for _, f := range q.Needs() {
		if !slices.Contains(may, f) {
			return fmt.Errorf("the rule for totals does not name %s; it names %s", f, strings.Join(may, ", "))
		}
	}
	return nil
}

// ErrNoTotals is a total no rule allows.
var ErrNoTotals = errors.New("no rule lets anybody see totals of what others keep")

// totalsSeen says who sees totals, of what, in a sentence, for whoever writes
// a record and whoever adds the app.
func (c *Collection) totalsSeen(named func([]string) string) string {
	who, may := "Other people with an account here", c.Totalled(true)
	if len(may) == 0 {
		return ""
	}
	if len(c.Totalled(false)) > 0 {
		who = "Anybody who visits"
	}
	of := named(may)
	if of != "" {
		of = " of " + of
	}
	return fmt.Sprintf("%s can see totals%s, only for %d people or more together, and never one person's.", who, of, c.Least())
}

// kept is a collection's totals as they were last shown, by what was asked.
// They are of many people, and nothing in it is anybody's own.
type kept struct {
	Salt  []byte          `json:"salt"`
	Shown map[string]once `json:"shown"`
}

// once is one of them: by which declaration it was worked out, and how many
// people's records there were then.
type once struct {
	Answer
	Under  string `json:"under"`
	People int    `json:"people"`
}

// Total answers a question of everybody's records together, for somebody who
// may not read them (CheckTotal). It is the last answer until enough people
// have changed something, or its owner the declaration.
func (s *Store) Total(c *Collection, q Question) (Answer, error) {
	s.totals.Lock()
	defer s.totals.Unlock()
	if a, done, err := s.total(c, q, false); done || err != nil {
		return a, err
	}
	// One that is shown is kept until enough people change something, so it
	// is never of half a spreadsheet, or of a person half erased: it is
	// worked out again of what is there while nobody else writes.
	done, err := s.hold()
	if err != nil {
		return Answer{}, err
	}
	defer done()
	s.seen.stale()
	a, _, err := s.total(c, q, true)
	return a, err
}

// total is Total as the records are read just now. It is not done when what
// it comes to has to be kept and nobody holds the store.
func (s *Store) total(c *Collection, q Question, held bool) (a Answer, done bool, err error) {
	recs, _, _, err := s.Look(c.Name)
	if err != nil {
		return Answer{}, false, err
	}
	may := c.Totalled(true)
	recs = slices.DeleteFunc(slices.Clone(recs), func(r Record) bool {
		return r.Held || slices.ContainsFunc(may, func(f string) bool { return !slices.Contains(r.Open[Total], f) })
	})
	b, _ := json.Marshal([]any{c.Fields, c.Rules})
	under, key := fmt.Sprintf("%x", sha256.Sum256(b)), q.Key()
	path := filepath.Join(s.Dir, c.Name, totalsFile)
	k := kept{Shown: map[string]once{}}
	if body, err := atomicfile.Read(path); err == nil {
		_ = json.Unmarshal(body, &k) // one that cannot be read is worked out again
	}
	was := k.Shown[key]
	if was.shows() && was.Under == under && changed(recs, was.AsOf, was.People) < c.Least() {
		return was.Answer, true, nil
	}
	if len(k.Salt) == 0 {
		k.Salt = make([]byte, 32)
		_, _ = rand.Read(k.Salt)
	}
	now := s.now().UTC()
	w := working{c: c, q: q, now: now, cell: func(recs []Record) Cell { return c.moved(q, recs, k.Salt) }}
	next := once{Answer: w.total(c.WorkedAll(recs, now)), Under: under, People: len(owners(recs))}
	if !next.shows() && !was.shows() {
		return next.Answer, true, nil // nothing was shown, so nothing is kept
	}
	if !held {
		return Answer{}, false, nil
	}
	if k.Shown == nil || len(k.Shown) >= maxKept {
		k.Shown = map[string]once{}
	}
	k.Shown[key] = next
	if b, err = json.Marshal(k); err == nil {
		err = atomicfile.Write(path, append(b, '\n'), 0o600)
	}
	if err != nil {
		// Shown and not kept, the next one would be up to the moment.
		return Answer{}, false, err
	}
	return next.Answer, true, nil
}

func owners(recs []Record) map[string]bool {
	out := map[string]bool{}
	for _, r := range recs {
		out[r.Owner] = true
	}
	return out
}

// changed is how many people have added, changed or deleted something since,
// when there were so many of them. Somebody who deleted all they had and
// added more is counted once, as nobody can say they are not the same.
func changed(recs []Record, since time.Time, were int) int {
	wrote, old := map[string]bool{}, map[string]bool{}
	for _, r := range recs {
		if r.Updated.After(since) {
			wrote[r.Owner] = true
		}
		if !r.Created.After(since) {
			old[r.Owner] = true
		}
	}
	gone, fresh := were-len(old), len(owners(recs))-len(old)
	return len(wrote) + max(0, gone-fresh)
}

// total works a question out for people who may not read what it is from. A
// chart over time takes the first step whose every bar is of enough people,
// or else the one that shows most.
func (w working) total(recs []Record) Answer {
	in, best, most := w.matching(recs), Answer{}, -1
	for _, every := range w.steps(in) {
		a := w.answer(in, every)
		a.Undated, a.AsOf = 0, w.now
		held, shown := a.trim(w)
		whole := held == 0 && shown > 0
		if whole || shown > most {
			best, most = a, shown
		}
		if whole {
			break
		}
	}
	return best
}

// trim takes what is held back out of a chart where that it is there at all
// would say something: a day before any other, or a choice long gone. It
// answers how many of the rest are held back and how many are shown.
func (a *Answer) trim(w working) (held, shown int) {
	all := func(row []Cell) bool { return !slices.ContainsFunc(row, func(x Cell) bool { return !x.Held }) }
	choices := w.c.choices(w.q.By)
	for i := len(a.Groups) - 1; i >= 0; i-- {
		g := a.Groups[i]
		first := !slices.ContainsFunc(a.Cells[:i], func(row []Cell) bool { return !all(row) })
		edge := !g.Day.IsZero() && (first || i == len(a.Groups)-1)
		offered := g.Day.IsZero() && !g.None && slices.Contains(choices, g.Name)
		if all(a.Cells[i]) && (edge || g.Day.IsZero() && !offered) {
			a.Groups, a.Cells = slices.Delete(a.Groups, i, i+1), slices.Delete(a.Cells, i, i+1)
		}
	}
	for _, row := range a.Cells {
		for _, x := range row {
			if x.Held {
				held++
			} else {
				shown++
			}
		}
	}
	return held, shown
}

// shows is whether there is any number in an answer.
func (a Answer) shows() bool {
	return a.All.Given || slices.ContainsFunc(a.Cells, func(row []Cell) bool {
		return slices.ContainsFunc(row, func(x Cell) bool { return x.Given })
	})
}

// moved is what some records come to, for somebody who may not read them:
// held back when too few people wrote them or one makes up half of it, and
// else moved by a part of what the one who adds most adds, and rounded to
// about that. Which part goes by the records and by a salt nobody sees.
func (c *Collection) moved(q Question, recs []Record, salt []byte) Cell {
	w := working{c: c, q: q}
	each, n, sum, all := map[string]float64{}, 0, 0.0, 0.0
	h := hmac.New(sha256.New, salt)
	_, _ = io.WriteString(h, q.Of)
	for _, r := range recs {
		if v, has := w.value(r); has {
			x, _ := v.Float64()
			each[r.Owner] += x
			sum += x
			n++
			// What it says too: two changes in one tick of the clock have
			// one time, and moved alike their difference would be exact.
			fmt.Fprintf(h, "\n%s %d %v", r.ID, r.Updated.UnixNano(), x)
		}
	}
	most := 0.0
	for _, x := range each {
		most, all = max(most, math.Abs(x)), all+math.Abs(x)
	}
	if len(each) < c.Least() || 2*most > all {
		return Cell{Held: true}
	}
	part := float64(binary.BigEndian.Uint32(h.Sum(nil)))/math.MaxUint32*2 - 1 // from -1 to 1
	x := sum + part*most
	switch q.Show {
	case Count:
		x = max(x, float64(c.Least()))
	case Average:
		x, most = x/float64(n), most/float64(n)
	}
	if most > 0 {
		step := math.Pow(10, math.Floor(math.Log10(most)))
		x = math.Round(x/step) * step
	}
	return Cell{Value: x, Given: true}
}
