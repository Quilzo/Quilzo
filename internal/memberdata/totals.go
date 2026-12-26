// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/form"
)

// Totals of records that whoever sees them may not read: how many people
// asked for help this month, what a neighbourhood saved together.
//
// Nobody sees one unless a rule says so, and says which fields:
//
//	{"who": "anyone", "may": "total", "fields": ["saved", "area"], "smallest_group": 5}
//
// It lets members, or whoever opens the page, see what those fields come to
// for everybody together, and share it out by them. It shows them no record,
// no name and no value. What follows is so that they cannot work one out.
//
// # What is held back
//
// A number is of at least the smallest group of people the rule names, by
// whose the records are and not by how many there are. One is held back too
// when a single person makes up nearly all of it, since the total is then
// near enough theirs (safe). The lowest and the highest are always somebody's
// own, and are not totals at all.
//
// When a chart holds one bar back, somebody who knows what they all come to
// takes the others from it and has it. So what is held back is held together
// with the next smallest until it, too, is of enough people (holding).
//
// When a chart is shared out two ways at once, or narrowed as well as shared
// out, every part of it that there is must be of enough people, or none is
// shown: which few are missing cannot be told apart then. It is drawn
// without its split, or by longer steps, when that is enough.
//
// And when everybody gave the same answer, how many gave each answer says
// what each of them gave. That is held back however many they are, and what
// is held back is never said to be for that reason, which would say it too.
//
// Only what was written by somebody told of the totals is in them, as a
// record is only shown to those its writer was told of (shared.go).
//
// # What changes gives one away
//
// A total seen before and after one person adds something is that person's
// value, and a page that is always up to date would show it to whoever is
// watching. So the totals of a collection are worked out together, kept, and
// worked out again only when the records of that many people have changed
// since (Store.Totals). A page says as of when they are. They wait too when
// an earlier one is asked for again after a day has passed: the last thirty
// days without the thirty-first are one more difference. A bar may have
// changed by one of those people, and nothing says by whom.
//
// What is kept for that, .totals.json beside the records, holds the numbers
// that are shown and, for each person, a word made from which records of
// theirs were counted and when they last changed, under a name nothing else
// has. It holds nothing anybody wrote, and what is erased leaves it at once.
//
// # What this does not do
//
// Somebody who can make several accounts can be several people. Where anybody
// may sign up, that is what the smallest group is up against, and it is no
// defence: what must not be known is not to be totalled there.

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
	// nearlyAll is what the rest must come to, beside one person's part,
	// for that part not to be read from the whole.
	nearlyAll = 0.1
)

// validateTotals holds the rules that allow totals to what one may allow.
func (c *Collection) validateTotals() error {
	for i, r := range c.Rules {
		if r.May != Total {
			if r.Least != 0 {
				return fmt.Errorf("%s, rule %d has a smallest group, which is for a rule that allows totals", c.Name, i+1)
			}
			continue
		}
		if r.Who != Member && r.Who != Anyone {
			return fmt.Errorf("%s, rule %d: totals are for people who may not read the records, member or anyone; %s reads them", c.Name, i+1, r.Who)
		}
		if r.Least != 0 && (r.Least < MinLeast || r.Least > maxLeast) {
			return fmt.Errorf("%s, rule %d: the smallest group a total is of is between %d and %d people, and not %d; with fewer, "+
				"one could work out another's", c.Name, i+1, MinLeast, maxLeast, r.Least)
		}
		for _, f := range r.Fields {
			if f == Added {
				continue
			}
			switch k, _ := c.Gives(f); k {
			case form.Number, form.Choice, form.Agree, form.Date:
			default:
				return fmt.Errorf("%s, rule %d: %s holds words, which come to no total; a total is of numbers, and by choices and dates", c.Name, i+1, f)
			}
		}
	}
	return nil
}

// Totalled is the fields a rule lets somebody see totals of: whoever opens
// the page, and with signedIn, anybody with an account.
func (c *Collection) Totalled(signedIn bool) []string {
	var out []string
	for _, r := range c.Rules {
		if r.May != Total || r.Who != Anyone && !signedIn {
			continue
		}
		for _, f := range r.Fields {
			if !slices.Contains(out, f) {
				out = append(out, f)
			}
		}
	}
	return out
}

// Least is the smallest group of people any total of the collection is of:
// the largest its rules name, so that no two of its totals are of different
// ones.
func (c *Collection) Least() int {
	least := 0
	for _, r := range c.Rules {
		if r.May == Total {
			n := r.Least
			if n == 0 {
				n = DefaultLeast
			}
			least = max(least, n)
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
	for f, says := range q.Where {
		if _, ok := c.sorted(f); !ok {
			return fmt.Errorf("totals are not narrowed by %s, which is not a choice; one record could be picked out by it (%s)", f, strings.Join(says, ", "))
		}
	}
	for _, f := range q.Needs() {
		if !slices.Contains(may, f) {
			return fmt.Errorf("no rule lets it be totalled by %s; it may be by %s", f, strings.Join(may, ", "))
		}
	}
	return nil
}

// totalsSeen says who sees totals, of what, in a sentence, for whoever writes
// a record and whoever adds the app.
func (c *Collection) totalsSeen(named func([]string) string) string {
	who, may := "", c.Totalled(false)
	switch all := c.Totalled(true); {
	case len(all) == 0:
		return ""
	case len(may) == len(all):
		who = "Anybody who visits"
	case len(may) == 0:
		who, may = "Other people with an account here", all
	default:
		who, may = "Anybody who visits, or has an account here,", all
	}
	may = slices.DeleteFunc(slices.Clone(may), func(f string) bool { _, is := c.Field(f); return !is })
	of := ""
	if len(may) > 0 {
		of = " of " + named(may)
	}
	return fmt.Sprintf("%s can see totals%s, only for %d people or more together and never one person's.", who, of, c.Least())
}

// -- what is safe to show ---------------------------------------------------

// part is what a total, or one bar of one, is made of: how much of it is
// each person's.
type part struct {
	of map[string]float64
}

func (p *part) add(owner string, x float64) {
	if p.of == nil {
		p.of = map[string]float64{}
	}
	p.of[owner] += x
}

// safe is whether it is of enough people, no one of whom makes up nearly all
// of it: what the others come to, without the second largest, who knows their
// own, is all that hides the largest from them.
func (p *part) safe(least int) bool {
	if len(p.of) < least {
		return false
	}
	var all, first, second float64
	for _, x := range p.of {
		x = math.Abs(x)
		all += x
		if x > first {
			first, second = x, first
		} else if x > second {
			second = x
		}
	}
	return first == 0 || all-first-second >= nearlyAll*first
}

// holding is which parts of a whole are held back: those not safe, and then
// the next smallest until what is held is safe together. alike says that
// being in the only part there is says something of everybody in it.
func holding(parts map[string]*part, least int, alike bool) map[string]bool {
	held := map[string]bool{}
	for k, p := range parts {
		if !p.safe(least) || alike && len(parts) == 1 {
			held[k] = true
		}
	}
	for order := byPeople(parts); len(held) > 0 && len(held) < len(parts); {
		var together part
		for k := range held {
			for who, x := range parts[k].of {
				// As far from nothing as they could be: two that cancel out
				// are still two values.
				together.add(who, math.Abs(x))
			}
		}
		if together.safe(least) {
			break
		}
		for _, k := range order {
			if !held[k] {
				held[k] = true
				break
			}
		}
	}
	return held
}

// way is one of the ways a question parts the records.
type way struct {
	in func(Record) string
	// alike is a way by an answer somebody gave: a choice, and not a time.
	alike bool
	// shown is whether a part of it is in the answer, and not only taken
	// from it.
	shown func(string) bool
}

func (w working) ways(every string) []way {
	any := func(string) bool { return true }
	var out []way
	inside := w.q.LastDays > 0
	if w.q.By != "" && every != "" {
		// Days outside of those asked for are one more step of the same
		// time, and not another way of parting it.
		same := inside && w.q.Day == w.q.By
		out = append(out, way{shown: any, in: func(r Record) string {
			d := w.day(r, w.q.By)
			switch {
			case d.IsZero():
				return ""
			case same && !w.lately(r):
				return "earlier"
			}
			return startOf(d, every).Format(time.DateOnly)
		}})
		inside = inside && !same
	} else if w.q.By != "" {
		out = append(out, way{alike: true, shown: any, in: func(r Record) string { return w.says(r, w.q.By) }})
	}
	if w.q.Split != "" {
		out = append(out, way{alike: true, shown: any, in: func(r Record) string { return w.says(r, w.q.Split) }})
	}
	var narrowed []string
	for f := range w.q.Where {
		narrowed = append(narrowed, f)
	}
	slices.Sort(narrowed)
	for _, f := range narrowed {
		out = append(out, way{alike: true, in: func(r Record) string { return w.says(r, f) },
			shown: func(s string) bool {
				return slices.ContainsFunc(w.q.Where[f], func(x string) bool { return w.c.meant(f, x) == s })
			}})
	}
	if inside {
		out = append(out, way{in: func(r Record) string { return strconv.FormatBool(w.lately(r)) }, shown: func(s string) bool { return s == "true" }})
	}
	return out
}

// held is what must not be shown of a question's answer: everything (all),
// or the parts named, of the one way it goes by.
func (w working) held(recs []Record, every string, least int) (parts map[string]bool, all bool) {
	ways := w.ways(every)
	var whole part
	cells, places := map[string]*part{}, map[string][]string{}
	for _, r := range recs {
		x, has := w.value(r)
		if !has {
			continue
		}
		at := make([]string, len(ways))
		in := true
		for i, y := range ways {
			at[i] = y.in(r)
			in = in && y.shown(at[i])
		}
		if in {
			whole.add(r.Owner, x)
		}
		k := strings.Join(at, "\x00")
		if cells[k] == nil {
			cells[k], places[k] = &part{}, at
		}
		cells[k].add(r.Owner, x)
	}
	if !whole.safe(least) {
		return nil, true
	}
	switch len(ways) {
	case 0:
		return nil, false
	case 1:
		parts = holding(cells, least, ways[0].alike)
		if len(parts) == len(cells) {
			return nil, true
		}
		if w.q.By == "" {
			for k := range parts {
				if ways[0].shown(k) {
					return nil, true
				}
			}
			return nil, false
		}
		return parts, false
	}
	for _, p := range cells {
		if !p.safe(least) {
			return nil, true
		}
	}
	// Among those who are alike in every other way, everybody the same.
	for i, y := range ways {
		if !y.alike {
			continue
		}
		among := map[string]map[string]bool{}
		for _, at := range places {
			rest := strings.Join(slices.Delete(slices.Clone(at), i, i+1), "\x00")
			if among[rest] == nil {
				among[rest] = map[string]bool{}
			}
			among[rest][at[i]] = true
		}
		for _, says := range among {
			if len(says) == 1 {
				return nil, true
			}
		}
	}
	return nil, false
}

// total works a question out as a total of everybody's records, holding back
// what would tell somebody's own.
func (c *Collection) total(q Question, recs []Record, least int, now time.Time) Answer {
	w := working{c: c, q: q, now: now}
	steps := []string{w.step(recs)}
	if steps[0] != "" {
		steps = Steps[slices.Index(Steps, steps[0]):]
	}
	splits := []string{""}
	if q.Split != "" {
		splits = []string{q.Split, ""}
	}
	var best Answer
	shown := 0
	for _, every := range steps {
		for _, split := range splits {
			w.q.Split = split
			parts, all := w.held(recs, every, least)
			if all {
				continue
			}
			a, n := w.without(recs, every, parts)
			a.NoSplit = split != q.Split
			if len(parts) == 0 {
				return a
			}
			if n > shown {
				best, shown = a, n
			}
		}
	}
	if shown > 0 {
		return best
	}
	return Answer{Held: true, AsOf: now.UTC()}
}

// without is the answer with the parts named held back, and nothing in it
// left of them, and how many records the rest of it is of.
func (w working) without(recs []Record, every string, parts map[string]bool) (Answer, int) {
	a := w.answer(w.matching(recs), every)
	a.AsOf, a.Undated, a.Held = w.now.UTC(), 0, len(parts) > 0
	shown := 0
	for i, g := range a.Groups {
		k := g.Name
		if every != "" {
			k = g.Day.Format(time.DateOnly)
		}
		for j := range a.Cells[i] {
			x := &a.Cells[i][j]
			if parts[k] {
				*x = Cell{Held: true}
			}
			shown += x.N
			w.alone(x)
		}
	}
	w.alone(&a.All)
	if every != "" && (w.q.LastDays == 0 || w.q.Day != w.q.By) {
		// How far the records go is somebody's day, when it is held back.
		gone := func(i int) bool { return a.Cells[i][0].Held }
		for len(a.Groups) > 0 && gone(0) {
			a.Groups, a.Cells = a.Groups[1:], a.Cells[1:]
		}
		for len(a.Groups) > 0 && gone(len(a.Groups)-1) {
			a.Groups, a.Cells = a.Groups[:len(a.Groups)-1], a.Cells[:len(a.Cells)-1]
		}
	}
	return a, shown
}

// alone leaves a total by itself: how many records a sum or an average is of
// is another total, which nobody checked.
func (w working) alone(x *Cell) {
	if w.q.Show != Count {
		x.N = min(x.N, 1)
	}
}

// -- kept until enough has changed ------------------------------------------

const totalsFile = ".totals.json"

// kept is a collection's totals as they were last worked out, together.
type kept struct {
	Made time.Time `json:"made"`
	// Under is the declaration they were worked out by: its fields and its
	// rules.
	Under string `json:"under"`
	// People is a word for what of each person's was counted, by a name
	// made with Salt; Left is how many have gone from it since.
	Salt   string            `json:"salt"`
	People map[string]string `json:"people"`
	Left   int               `json:"left,omitempty"`
	Shown  map[string]Answer `json:"shown"`
}

// totals is what a store remembers of them between two pages.
type totals struct {
	mu sync.Mutex
	at map[string]keptAt
}

type keptAt struct {
	k    kept
	mod  time.Time
	size int64
	// seen is the version of the records it was last held against.
	seen string
}

func (k kept) name(owner string) string { return k.word("whose", owner) }

func (k kept) word(what ...string) string {
	h := hmac.New(sha256.New, []byte(k.Salt))
	for _, s := range what {
		fmt.Fprintf(h, "%q;", s)
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// of is each person's name in it, and a word for what of theirs is counted.
func (k kept) of(recs []Record) map[string]string {
	each := map[string][]string{}
	for _, r := range recs {
		each[r.Owner] = append(each[r.Owner], r.ID+strconv.FormatInt(r.Updated.UnixNano(), 36))
	}
	out := map[string]string{}
	for owner, what := range each {
		sort.Strings(what)
		out[k.name(owner)] = k.word(what...)
	}
	return out
}

// changed is how many people's records are not what was counted.
func (k kept) changed(now map[string]string) int {
	n := k.Left
	for name, word := range now {
		if k.People[name] != word {
			n++
		}
	}
	for name := range k.People {
		if _, still := now[name]; !still {
			n++
		}
	}
	return n
}

// says is whether anybody was shown a number by it.
func (k kept) says() bool {
	for _, a := range k.Shown {
		if a.All.N > 0 {
			return true
		}
	}
	return false
}

// under is the parts of a declaration that its totals are worked out by.
func (c *Collection) under() string {
	b, _ := json.Marshal([]any{c.Fields, c.Rules})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:12])
}

// Totals answers q for people who may not read the records, of everybody's
// together. all are the questions the site's pages ask of the collection:
// they are answered at one moment, so that no two of them are of different
// records. The answer is the last one, until as many people's records as the
// smallest group have changed. CheckTotal says who may be shown it.
func (s *Store) Totals(c *Collection, all []Question, q Question, now time.Time) (Answer, error) {
	recs, version, _, err := s.Look(c.Name)
	if err != nil {
		return Answer{}, err
	}
	s.totals.mu.Lock()
	defer s.totals.mu.Unlock()
	path, key, under := filepath.Join(s.Dir, c.Name, totalsFile), q.Key(), c.under()
	was := s.kept(c.Name, path)
	if a, ok := was.k.Shown[key]; ok && was.seen == version && was.k.Under == under {
		return a, nil
	}
	may := c.Totalled(true)
	recs = slices.DeleteFunc(slices.Clone(recs), func(r Record) bool {
		return r.Held || slices.ContainsFunc(may, func(f string) bool { return !slices.Contains(r.Open[Total], f) })
	})
	people := was.k.of(recs)
	changed := was.k.changed(people)
	a, asked := was.k.Shown[key]
	switch {
	case was.k.Made.IsZero(), was.k.Under != under, !asked && changed > 0, changed > 0 && !was.k.says(), changed >= c.Least():
		// Worked out again. What the owner of the site changed, a rule, a
		// formula or what a page shows, is not made to wait.
	case asked:
		// Whoever has gone leaves it now, and is counted as having.
		gone := 0
		for name := range was.k.People {
			if _, still := people[name]; !still {
				delete(was.k.People, name)
				gone++
			}
		}
		was.k.Left += gone
		was.seen = version
		return a, s.keep(c.Name, path, was, gone > 0)
	}
	next := kept{Made: now.UTC(), Under: under, Salt: was.k.Salt, Shown: map[string]Answer{}}
	if next.Salt == "" {
		b := make([]byte, 16)
		_, _ = rand.Read(b)
		next.Salt = hex.EncodeToString(b)
	}
	next.People = next.of(recs)
	worked := c.WorkedAll(recs, now)
	for _, x := range append(slices.Clone(all), q) {
		if k := x.Key(); next.Shown[k].AsOf.IsZero() && x.Check(c) == nil {
			next.Shown[k] = c.total(x, worked, c.Least(), now)
		}
	}
	err = s.keep(c.Name, path, keptAt{k: next, seen: version}, true)
	// Somebody may have been erased between the reading and the writing.
	s.letGoOf(c.Name)
	return next.Shown[key], err
}

// kept is what was last worked out, from memory while the file it is in has
// not changed.
func (s *Store) kept(coll, path string) keptAt {
	fi, err := os.Stat(path)
	if err != nil {
		return keptAt{}
	}
	if had, ok := s.totals.at[coll]; ok && had.mod.Equal(fi.ModTime()) && had.size == fi.Size() {
		return had
	}
	out := keptAt{mod: fi.ModTime(), size: fi.Size()}
	body, err := atomicfile.Read(path)
	if err != nil || json.Unmarshal(body, &out.k) != nil {
		return keptAt{}
	}
	return out
}

func (s *Store) keep(coll, path string, k keptAt, write bool) error {
	if write && len(k.k.People)+k.k.Left > 0 {
		body, err := json.Marshal(k.k)
		if err != nil {
			return err
		}
		if err := atomicfile.Write(path, append(body, '\n'), 0o600); err != nil {
			return err
		}
		fi, err := os.Stat(path)
		if err != nil {
			return err
		}
		k.mod, k.size = fi.ModTime(), fi.Size()
	}
	if s.totals.at == nil {
		s.totals.at = map[string]keptAt{}
	}
	s.totals.at[coll] = k
	return nil
}

// letGo takes whoever keeps nothing here any more out of what is kept for
// totals, under hold: nothing left on the disk says that they did.
func (s *Store) letGo() {
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	s.totals.mu.Lock()
	defer s.totals.mu.Unlock()
	for _, e := range entries {
		if e.IsDir() {
			s.letGoOf(e.Name())
		}
	}
}

func (s *Store) letGoOf(coll string) {
	path := filepath.Join(s.Dir, coll, totalsFile)
	body, err := atomicfile.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var k kept
	owners, dirErr := os.ReadDir(filepath.Join(s.Dir, coll))
	if err == nil && dirErr == nil && json.Unmarshal(body, &k) == nil {
		here := map[string]bool{}
		for _, o := range owners {
			here[k.name(o.Name())] = true
		}
		was := len(k.People)
		maps.DeleteFunc(k.People, func(name, _ string) bool { return !here[name] })
		if len(k.People) == was {
			return
		}
		k.Left += was - len(k.People)
		if body, err = json.Marshal(k); err == nil && atomicfile.Write(path, append(body, '\n'), 0o600) == nil {
			delete(s.totals.at, coll)
			return
		}
	}
	// What cannot be read, or written again, is worked out again.
	delete(s.totals.at, coll)
	_ = os.Remove(path)
}
