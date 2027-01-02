// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package memberdata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
)

// What people keep in an app and show each other: a team's tasks, the
// things members offer, answers everybody may read.
//
// # Shown to whoever its writer was told
//
// A rule says today who may read what. A record says who its owner was told
// would, when they last wrote it (Record.Open), and it is shown to nobody
// beyond both. So a rule that is widened opens what is written after it and
// not what was written before, by somebody who was told that only staff
// would read it; one that is narrowed closes everything at once.
//
// # Read fast
//
// The site draws these on every request, for everybody signed in, and
// keeps the pages that show them up to date as they change. Look holds what
// a collection was a moment ago, and reads again only the directories that
// changed. What must leave nothing out (an export, an erasure, a sweep)
// never reads through it.

// asForm's parts that only a record kept here has.
func (c *Collection) seenBy(signed string) string {
	named := func(fields []string) string {
		var out []string
		for _, f := range fields {
			if fl, ok := c.Field(f); ok {
				label := fl.Label
				if label == "" {
					label = fl.Name
				}
				out = append(out, "“"+strings.TrimRight(label, " ?:.")+"”")
			}
		}
		if n := len(out); n > 1 {
			return strings.Join(out[:n-1], ", ") + " and " + out[n-1]
		}
		return strings.Join(out, "")
	}
	open := c.FieldsFor(Who{Kind: Anyone}, Read)
	var members []string
	for _, f := range c.Shared(true) {
		if !slices.Contains(open, f) {
			members = append(members, f)
		}
	}
	var says []string
	if len(open) > 0 {
		says = append(says, "Anybody who visits can see "+named(open)+".")
	}
	if len(members) > 0 {
		says = append(says, "Other people with an account here can see "+named(members)+".")
	}
	says = append(says, c.rolesSay(named, c.Shared(true))...)
	totals := c.totalsSeen(named)
	if len(says) == 0 {
		if totals != "" {
			totals = "Nobody else sees what is written here. " + totals
		}
		return totals
	}
	if c.Signed {
		says = append(says, signed)
	}
	if c.Keeps() {
		says = append(says, "What it said before is kept with it, with who changed it and when.")
	}
	if c.Review {
		says = append(says, "A person looks at it before others see it.")
	}
	if totals != "" {
		says = append(says, totals)
	}
	return strings.Join(says, " ")
}

// SeenBy is who sees one beside its owner and the staff, in a sentence or
// two; empty when nobody does.
func (c *Collection) SeenBy() string { return c.seenBy("Your name is shown with it.") }

// ShownTo is SeenBy as somebody who did not write it is told: the site's
// staff, and whoever adds the app.
func (c *Collection) ShownTo() string { return c.seenBy("The writer's name is shown with it.") }

// Told is what a member is told before they send one: the notice, what it
// is for, the basis, who else sees it, whether a model reads it, and how
// long it is kept (form.Form.Told).
func (c *Collection) Told() string { return c.TellingOf(nil) }

// TellingOf is Told, where the app's jobs that read one work with services
// at these hosts, which it may go on to.
func (c *Collection) TellingOf(hosts []string) string {
	f := c.asForm(nil)
	f.SeenBy, f.SentOn = c.SeenBy(), hosts
	for _, r := range c.Rules {
		if w, err := r.whom(); err == nil && w.Kind == Agent && r.May == Read && !slices.Contains(f.ReadBy, w.Name) {
			f.ReadBy = append(f.ReadBy, w.Name)
		}
	}
	if c.UntilErased {
		f.Ends = "We keep it until you delete it, or your account."
	}
	return f.Told()
}

// validateShared holds the rules for other people to what makes sense
// beside the owner's.
func (c *Collection) validateShared() error {
	owner := c.FieldsFor(Who{Kind: Owner}, Read)
	for _, f := range c.Others() {
		if !slices.Contains(owner, f) {
			return fmt.Errorf("%s shows %s to other people and not to the one who wrote it; let the owner read it too", c.Name, f)
		}
	}
	if c.UntilErased && !c.OwnerDeletes() {
		return fmt.Errorf("%s keeps a record until its owner deletes it, and no rule lets them: add "+
			`{"who": "owner", "may": "delete"}`, c.Name)
	}
	if c.UntilErased && c.RetentionDays != 0 {
		return fmt.Errorf("%s keeps a record until its owner deletes it and for %d days; it is one or the other", c.Name, c.RetentionDays)
	}
	if (c.Signed || c.Review) && len(c.Others()) == 0 {
		return fmt.Errorf("%s shows nobody but its owner and staff a record, so there is no name to show with it and nothing to look at first", c.Name)
	}
	return nil
}

// Shared is the fields a rule shows to somebody else: whoever opens the
// page, and with signedIn, anybody with an account.
func (c *Collection) Shared(signedIn bool) []string {
	open := c.FieldsFor(Who{Kind: Anyone}, Read)
	if !signedIn {
		return open
	}
	members := c.FieldsFor(Who{Kind: Member}, Read)
	var out []string
	for _, fl := range c.Fields {
		if slices.Contains(open, fl.Name) || slices.Contains(members, fl.Name) {
			out = append(out, fl.Name)
		}
	}
	return out
}

// OwnerDeletes says whether a record's owner may delete it.
func (c *Collection) OwnerDeletes() bool {
	return slices.ContainsFunc(c.Rules, func(r Rule) bool { return r.Who == Owner && r.May == Delete })
}

// Reads is the fields of a record somebody is shown: its owner, somebody
// else who is signed in, or a visitor. None is a record they are not told
// exists.
func (c *Collection) Reads(r Record, who Reader) []string {
	if who.ID != "" && r.Owner == who.ID {
		return c.FieldsFor(Who{Kind: Owner}, Read)
	}
	if r.Held {
		return nil
	}
	var told, out []string
	for _, w := range who.are() {
		told = append(told, r.Open[w.String()]...)
	}
	for _, f := range c.Among(who, Read) {
		// What is worked out says no more than what it is worked out from,
		// so it is shown to whoever its writer was told of for all of that.
		if !slices.ContainsFunc(c.From(f), func(f string) bool { return !slices.Contains(told, f) }) {
			out = append(out, f)
		}
	}
	return out
}

// Changes is the fields of a record a signed-in member may change: on
// their own what the owner may, and on anybody's what any member and their
// roles may, of what they are shown. A decision is taken on somebody else's
// and never on their own.
func (c *Collection) Changes(r Record, who Reader) []string {
	if who.ID == "" {
		return nil
	}
	reads := c.Reads(r, who)
	may := c.Among(who, Change)
	if r.Owner == who.ID {
		may = append(may, c.FieldsFor(Who{Kind: Owner}, Change)...)
	} else {
		may = append(may, c.Among(who, Approve)...)
	}
	var out []string
	for _, f := range reads {
		if slices.Contains(may, f) {
			out = append(out, f)
		}
	}
	return out
}

// written marks a record as written by its owner now: they were told who
// sees it as the rules are now. One that was held stays held: what a job
// wrote in it, and what somebody was asked to look at, is still there.
func (r *Record) written(c *Collection) {
	before := r.Open
	r.Open = nil
	whom := []Who{{Kind: Anyone}, {Kind: Member}}
	for _, role := range c.Roles() {
		whom = append(whom, Who{Kind: Role, Name: role})
	}
	for _, w := range whom {
		if fields := c.FieldsFor(w, Read); len(fields) > 0 {
			if r.Open == nil {
				r.Open = map[string][]string{}
			}
			r.Open[w.String()] = fields
		}
	}
	r.closeLog(before)
	if fields := c.Totalled(true); len(fields) > 0 {
		if r.Open == nil {
			r.Open = map[string][]string{}
		}
		r.Open[Total] = fields
	}
	r.Held = r.Held || c.Review && len(c.Others()) > 0
}

// Mark is the record's fields as they are now, in a word: what a form was
// drawn from, so a change made meanwhile is seen and not written over.
func (r Record) Mark(fields []string) string {
	sorted := slices.Clone(fields)
	sort.Strings(sorted)
	h := sha256.New()
	for _, f := range sorted {
		fmt.Fprintf(h, "%q=%q;", f, r.Values[f])
		if k, ok := r.FileIn(f); ok {
			// Two photographs are often called the same.
			fmt.Fprintf(h, "%s;", k.SHA256)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// Rewrite is a member's change to a record they may change, theirs or
// somebody else's (Changes). was is the Mark of what they were shown, and
// ErrChanged says it is not so any more; empty does not ask.
func (s *Store) Rewrite(c *Collection, r Record, who Reader, fields []string, values map[string]string, was string) (Record, error) {
	return s.Put(c, r, who, takes(fields, values), was)
}

// Put is Rewrite with files.
func (s *Store) Put(c *Collection, r Record, who Reader, t Taken, was string) (Record, error) {
	may := c.Changes(r, who)
	for _, f := range slices.Concat(t.Asked, t.Fields) {
		if !slices.Contains(may, f) {
			return r, ErrNotFound
		}
	}
	// A decision is on what the record says, so it is never taken unseen.
	seen := func(r Record) bool { return was == c.MarkFor(r, who, t.Asked) }
	if was == "" && !slices.ContainsFunc(t.Asked, func(f string) bool { return slices.Contains(c.Decided(), f) }) {
		seen = nil
	}
	return s.change(c, r.Owner, r.ID, t, seen, ByMember(who.ID), func(r *Record) {
		if r.Owner == who.ID {
			r.written(c)
		} else if c.Review {
			r.Held = true
		}
	})
}

// inWords reports whether a field holds whatever somebody types in it,
// where a choice, a number or a day says one of a few things.
func inWords(k form.Kind) bool {
	switch k {
	case form.Choice, form.Number, form.Date, form.Agree:
		return false
	}
	return true
}

// Together reports whether a record may hold the words of somebody beside
// its owner: any member may write in one. What a run started by one record
// reads is then several people's, and not the owner's alone.
func (c *Collection) Together() bool {
	return slices.ContainsFunc(c.FieldsFor(Who{Kind: Member}, Change), func(f string) bool {
		fl, _ := c.Field(f)
		return inWords(fl.Kind)
	})
}

// Fill is a job's change to a record: the fields a rule lets it change
// (Decide has checked them), and no other. Words it writes where anybody
// who visits can read them wait for a person first, with the record they
// are in: nothing a job wrote is made public by itself. by is who did it, as
// a step of its history names them.
func (s *Store) Fill(c *Collection, id string, fields []string, values map[string]string, by string) (Record, error) {
	open := c.Shared(false)
	return s.change(c, "", id, takes(fields, values), nil, by, func(r *Record) {
		for _, f := range fields {
			if fl, _ := c.Field(f); inWords(fl.Kind) && slices.Contains(open, f) && r.Values[f] != "" {
				r.Held = true
			}
		}
	})
}

// Let shows a record that was held to the people its rules show it to.
func (s *Store) Let(coll, id string) (Record, error) {
	return s.change(&Collection{Name: coll}, "", id, Taken{}, nil, "", func(r *Record) { r.Held = false })
}

// Hold keeps a record from everybody but its owner and the staff until it
// is let be seen again.
func (s *Store) Hold(coll, id string) (Record, error) {
	return s.change(&Collection{Name: coll}, "", id, Taken{}, nil, "", func(r *Record) { r.Held = true })
}

// Kept is how long a record is kept, in words that follow "kept".
func (c *Collection) Kept() string {
	if c.UntilErased {
		return "until whoever wrote it deletes it, or their account"
	}
	days := int(c.Retention().Hours() / 24)
	if days == 1 {
		return "1 day after it last changed"
	}
	return strconv.Itoa(days) + " days after it last changed"
}

// Look is a collection's records, newest first, as the site shows them,
// and a word that changes when any of them does. What another process wrote
// in the last second may not be in it yet; what this one wrote is. The
// records are everybody's to read and nobody's to change. unread is how
// many could not be read.
func (s *Store) Look(coll string) (recs []Record, version string, unread int, err error) {
	if err := collection.ValidName(coll); err != nil {
		return nil, "", 0, err
	}
	if err := s.settled(); err != nil {
		return nil, "", 0, err
	}
	return s.seen.look(filepath.Join(s.Dir, coll), coll, s.now)
}

// lookFor is how long a look is good for, and settled how old a
// directory's last change must be before what was read of it is trusted
// next time: two changes inside one tick of the disk's clock leave it
// saying the same.
const (
	lookFor  = time.Second
	settled  = 2 * time.Second
	lookKeep = 50_000
)

type looks struct {
	mu   sync.Mutex
	at   map[string]*looked
	dirs map[string]lookedDir
	held int
}

type looked struct {
	when    time.Time
	recs    []Record
	version string
	unread  int
}

type lookedDir struct {
	mod  time.Time
	recs []Record
	bad  int
	sure bool
	// sum is of all that the records say. Their times are not enough: two
	// changes in one tick of the clock have the same.
	sum []byte
}

// sumOf is a directory's records as one short word, nothing for none.
func sumOf(recs []Record) ([]byte, error) {
	if len(recs) == 0 {
		return nil, nil
	}
	h := sha256.New()
	if err := json.NewEncoder(h).Encode(recs); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

// stale forgets the looks, not the directories read for them.
func (l *looks) stale() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.at = nil
}

func (l *looks) look(dir, coll string, clock func() time.Time) ([]Record, string, int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if had := l.at[coll]; had != nil && now.Sub(had.when) < lookFor && !now.Before(had.when) {
		return had.recs, had.version, had.unread, nil
	}
	owners, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", 0, err
	}
	out := &looked{when: now}
	h := sha256.New()
	here := map[string]bool{}
	for _, o := range owners {
		if !o.IsDir() || !reOwner.MatchString(o.Name()) {
			continue
		}
		// Asked of the directory itself: what listing its parent says of it
		// is an older answer on some systems.
		fi, err := os.Stat(filepath.Join(dir, o.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue // erased since
		}
		if err != nil {
			return nil, "", 0, err
		}
		key := coll + "/" + o.Name()
		here[key] = true
		d, had := l.dirs[key]
		if !had || !d.sure || !d.mod.Equal(fi.ModTime()) {
			recs, bad, err := readDir(filepath.Join(dir, o.Name()), coll, o.Name())
			if err != nil {
				return nil, "", 0, err
			}
			sum, err := sumOf(recs)
			if err != nil {
				return nil, "", 0, err
			}
			l.held += len(recs) - len(d.recs)
			d = lookedDir{mod: fi.ModTime(), recs: recs, bad: len(bad), sure: now.Sub(fi.ModTime()) > settled, sum: sum}
			if l.dirs == nil || l.held > lookKeep {
				l.dirs, l.held = map[string]lookedDir{}, len(recs)
			}
			l.dirs[key] = d
		}
		out.recs = append(out.recs, d.recs...)
		out.unread += d.bad
		h.Write(d.sum)
	}
	// Somebody whose records are erased is let go of here too.
	for key, d := range l.dirs {
		if strings.HasPrefix(key, coll+"/") && !here[key] {
			l.held -= len(d.recs)
			delete(l.dirs, key)
		}
	}
	sort.SliceStable(out.recs, func(i, j int) bool {
		if !out.recs[i].Created.Equal(out.recs[j].Created) {
			return out.recs[i].Created.After(out.recs[j].Created)
		}
		return out.recs[i].ID < out.recs[j].ID
	})
	out.version = hex.EncodeToString(h.Sum(nil))[:24]
	if l.at == nil {
		l.at = map[string]*looked{}
	}
	l.at[coll] = out
	return out.recs, out.version, out.unread, nil
}
