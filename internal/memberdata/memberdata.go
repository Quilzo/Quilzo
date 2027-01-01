// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package memberdata keeps records that belong to a site's members: a
// client's claims, an applicant's applications, a partner's requests.
//
// # Why this is not a collection in the content store
//
// A record a member writes is their personal data, which they may ask to
// see, to take away and to have erased. The content store keeps everything
// for ever by design, in every commit after it, and whatever a listing
// names of it is on the public site. So these records are kept as accounts,
// posts and form submissions are: each a plain file, deletable on its own,
// under the member it belongs to, and nothing that reads the content store
// can reach one. The content store refuses a record under the name of a
// collection kept here (collection.ForMembers), so one cannot be put there
// by mistake either.
//
// # What a collection kept for members is
//
// A declaration: a name, the questions a record answers (the kinds a form
// asks, internal/form), what the person is told before they send one, what
// it is for, its lawful basis, how long it is kept, and rules.
//
// # The rules, which deny unless one allows
//
// A rule says who may do what, to which fields:
//
//	{"who": "owner", "may": "read",   "fields": ["subject", "amount", "status"]}
//	{"who": "owner", "may": "create", "fields": ["subject", "amount", "details"]}
//	{"who": "owner", "may": "change", "fields": ["details"]}
//	{"who": "staff", "may": "read",   "fields": ["subject", "amount", "details"]}
//	{"who": "staff", "may": "change", "fields": ["status"]}
//	{"who": "agent:triage", "may": "read", "fields": ["subject", "amount"]}
//
// The owner is the member a record belongs to. "member" is anybody signed
// in, who may read and change what a rule names of somebody else's record,
// and "anyone" whoever opens the page, who may only read (shared.go), or,
// where a rule says "total", see what some fields come to for everybody
// together and no record (totals.go). With neither named, nobody's record is
// shown to another. Staff are people at
// the console or in the admin, with the permission on the collection's data
// (/@data/NAME) as well. An agent is named one by one, and so is a
// program's token, which may only read. A field no rule names for someone
// is not shown to them, not taken from them and not changed by them; a
// collection with no rules is one nobody can use.
//
// # Files
//
//	memberdata.json                       the declarations, beside forms.json
//	memberdata/COLLECTION/OWNER/ID.json   one record, under its owner's account
//	memberdata/COLLECTION/.totals.json    the totals last shown, where a rule allows any
//
// A record's path is built from its owner, so the site reads a member's
// records from their own directory and no other. Written with atomicfile,
// mode 0600.
package memberdata

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Who is somebody a rule may name.
type Who struct {
	// Kind is Owner, Member, Anyone, Role, Staff, Agent or Token.
	Kind string
	// Name is the role's, the agent's or the token's, for those three.
	Name string
}

// The kinds of somebody a rule names, and what a rule lets them do.
const (
	Owner  = "owner"
	Member = "member"
	Anyone = "anyone"
	Staff  = "staff"
	Agent  = "agent"
	Token  = "token"

	Read   = "read"
	Create = "create"
	Change = "change"
	Delete = "delete"
)

// Limits.
const (
	// MaxRules on one collection.
	MaxRules = 24
	// DefaultPerMember is how many records one member may keep in a
	// collection that does not say.
	DefaultPerMember = 50
	// MaxPerMember is the most a collection may let one member keep.
	MaxPerMember = 1000
)

var reName = lazyre.New(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// Rule allows somebody one thing, on some fields.
type Rule struct {
	Who    string   `json:"who"`
	May    string   `json:"may"`
	Fields []string `json:"fields"`
	// Least is the smallest group of people a total is of, in a rule that
	// allows totals (totals.go); zero is DefaultLeast.
	Least int `json:"smallest_group,omitempty"`
}

// whom is who a rule names.
func (r Rule) whom() (Who, error) {
	switch r.Who {
	case Owner, Member, Anyone, Staff:
		return Who{Kind: r.Who}, nil
	}
	kind, name, ok := strings.Cut(r.Who, ":")
	if ok && (kind == Agent || kind == Token) && reName.MatchString(name) {
		return Who{Kind: kind, Name: name}, nil
	}
	if ok && kind == Role && reRole.MatchString(name) {
		return Who{Kind: Role, Name: name}, nil
	}
	return Who{}, fmt.Errorf("a rule names %q, which is nobody a rule may name: owner, member, anyone, role:NAME, staff, "+
		"agent:NAME or token:NAME", r.Who)
}

// Collection is one kind of record members keep.
type Collection struct {
	Name  string `json:"name"`
	Title string `json:"title"`
	Intro string `json:"intro,omitempty"`
	// Fields are what a record holds, of the kinds a form asks for: a
	// line, a paragraph, an address, a number, a day, a choice, a box to
	// tick or a file (files.go). One of the kind formula is worked out from
	// the others (worked.go).
	Fields []form.Field `json:"fields"`
	// Notice is what the member is told before they send one, Purpose
	// what it is for and Basis its lawful basis, as a form says them; all
	// three are required, as they are of a form that collects personal
	// data.
	Notice  string `json:"notice"`
	Purpose string `json:"purpose"`
	Basis   string `json:"basis"`
	// RetentionDays is how long a record is kept after it last changed.
	// Zero is the forms' default.
	RetentionDays int `json:"retention_days,omitempty"`
	// UntilErased keeps a record until its owner deletes it, or their
	// account: what somebody keeps in an app is theirs to end, and goes
	// with no date. The owner must be allowed to delete one.
	UntilErased bool `json:"until_erased,omitempty"`
	// Signed shows whose a record is, by the name on their account, to
	// others a rule shows it to.
	Signed bool `json:"signed,omitempty"`
	// Review keeps a record from other people until staff let it be seen,
	// and again after its owner changes it.
	Review bool `json:"review,omitempty"`
	// History keeps what a record said before, with who changed it and
	// when (history.go).
	History bool `json:"history,omitempty"`
	// Offline lets one be added without a connection: it waits on the
	// device of whoever wrote it, and is sent when there is one (away.go).
	Offline bool `json:"offline,omitempty"`
	// Remind has people reminded of a day in what is theirs (remind.go).
	Remind *Remind `json:"remind,omitempty"`
	// Places is how many there is room for (places.go).
	Places *Places `json:"places,omitempty"`
	// PerMember is how many records one member may keep here; zero is
	// DefaultPerMember.
	PerMember int    `json:"per_member,omitempty"`
	Rules     []Rule `json:"rules"`
}

// asForm is the collection as the form its fields are asked through.
func (c *Collection) asForm(fields []string) *form.Form {
	f := &form.Form{Name: c.Name, Label: c.Title, Intro: c.Intro, Notice: c.Notice,
		Purpose: c.Purpose, Basis: c.Basis, RetentionDays: c.RetentionDays}
	for _, fl := range c.Fields {
		// What is worked out is asked of nobody (worked.go).
		if fl.Kind != form.Formula && (fields == nil || slices.Contains(fields, fl.Name)) {
			f.Fields = append(f.Fields, asAsked(fl))
		}
	}
	return f
}

// Validate refuses a declaration that could not work or would not deny.
func (c *Collection) Validate() error {
	if err := collection.ValidName(c.Name); err != nil {
		return err
	}
	if err := collection.Reserved(c.Name); err != nil {
		return err
	}
	if strings.TrimSpace(c.Title) == "" {
		return fmt.Errorf("%s needs a title, which is what its owner sees it called", c.Name)
	}
	if strings.TrimSpace(c.Purpose) == "" || c.Basis == "" {
		return fmt.Errorf("%s keeps personal data, so it says what for (purpose) and on what lawful basis (basis)", c.Name)
	}
	whole := c.asForm(nil)
	for _, fl := range c.Fields {
		if fl.When != nil {
			return fmt.Errorf("%s asks %s only on an earlier answer; a record kept for members asks every "+
				"field it has, so that what a rule names is always there to show", c.Name, fl.Name)
		}
	}
	if err := errors.Join(c.validateOffline(), c.validateRemind(), c.validatePlaces()); err != nil {
		return err
	}
	if err := c.validateWorked(whole); err != nil {
		return err
	}
	if c.PerMember < 0 || c.PerMember > MaxPerMember {
		return fmt.Errorf("%s lets a member keep %d records; it is between 1 and %d", c.Name, c.PerMember, MaxPerMember)
	}
	if len(c.Rules) > MaxRules {
		return fmt.Errorf("%s has %d rules; the limit is %d", c.Name, len(c.Rules), MaxRules)
	}
	declared := map[string]bool{}
	for _, fl := range c.Fields {
		declared[fl.Name] = true
	}
	all := []Who{{Kind: Owner}, {Kind: Member}, {Kind: Staff}}
	for _, role := range c.Roles() {
		all = append(all, Who{Kind: Role, Name: role})
	}
	for _, who := range all {
		reads := c.FieldsFor(who, Read)
		switch who.Kind {
		case Member:
			reads = c.Shared(true)
		case Role:
			reads = c.Among(Reader{ID: "x", Roles: []string{who.Name}}, Read)
		}
		for _, f := range c.FieldsFor(who, Change) {
			if !slices.Contains(reads, f) {
				return fmt.Errorf("%s lets %s change %s and not read it; a field somebody changes is one "+
					"they are shown", c.Name, who, f)
			}
		}
	}
	for i, r := range c.Rules {
		who, err := r.whom()
		if err != nil {
			return fmt.Errorf("%s, rule %d: %w", c.Name, i+1, err)
		}
		switch r.May {
		case Read, Total:
		case Create:
			if who.Kind != Owner && who.Kind != Role {
				return fmt.Errorf("%s, rule %d: somebody creates a record as the member it belongs to, whoever has an account "+
					"(owner) or a role (role:NAME); %s may not", c.Name, i+1, r.Who)
			}
		case Approve:
			if who.Kind != Role {
				return fmt.Errorf("%s, rule %d: a decision is a role's (role:NAME); %s may not take one", c.Name, i+1, r.Who)
			}
		case Change:
			if who.Kind == Token || who.Kind == Anyone {
				return fmt.Errorf("%s, rule %d: a program's token, and whoever opens the page, may read what a "+
					"rule names and change nothing; %s may not change", c.Name, i+1, r.Who)
			}
			if who.Kind == Agent {
				for _, f := range r.Fields {
					if fl, _ := c.Field(f); fl.Kind == form.File {
						return fmt.Errorf("%s, rule %d lets %s change %s, which is a file; a job writes words, so leave it out",
							c.Name, i+1, r.Who, f)
					}
					if declared[f] && !slices.Contains(c.FieldsFor(who, Read), f) {
						return fmt.Errorf("%s, rule %d lets %s change %s and not read it", c.Name, i+1, r.Who, f)
					}
				}
			}
		case Delete:
			if who.Kind != Owner {
				return fmt.Errorf("%s, rule %d: a record is deleted by its owner; staff erase one in the admin, and %s may not",
					c.Name, i+1, r.Who)
			}
			if len(r.Fields) > 0 {
				return fmt.Errorf("%s, rule %d: a record is deleted whole, so the rule names no fields", c.Name, i+1)
			}
			continue
		default:
			return fmt.Errorf("%s, rule %d: %q is not something a rule allows: read, create, change, approve, delete or total",
				c.Name, i+1, r.May)
		}
		if len(r.Fields) == 0 {
			return fmt.Errorf("%s, rule %d names no fields, so it would allow nothing; name the fields", c.Name, i+1)
		}
		seen := map[string]bool{}
		for _, f := range r.Fields {
			if !declared[f] && (r.May != Total || f != Added) {
				return fmt.Errorf("%s, rule %d names %q, which is not one of its fields", c.Name, i+1, f)
			}
			if seen[f] {
				return fmt.Errorf("%s, rule %d names %q twice", c.Name, i+1, f)
			}
			seen[f] = true
		}
	}
	if err := errors.Join(c.validateReads(), c.validateTotals(), c.validateTeam()); err != nil {
		return err
	}
	return c.validateShared()
}

// FieldsFor is what the rules allow who to do may with, in the order the
// collection declares its fields; none when no rule allows it.
func (c *Collection) FieldsFor(who Who, may string) []string {
	allowed := map[string]bool{}
	for _, r := range c.Rules {
		w, err := r.whom()
		if err != nil || r.May != may || w != who {
			continue
		}
		for _, f := range r.Fields {
			allowed[f] = true
		}
	}
	var out []string
	for _, fl := range c.Fields {
		if allowed[fl.Name] {
			out = append(out, fl.Name)
		}
	}
	return out
}

// Allows says whether any rule lets who do may.
func (c *Collection) Allows(who Who, may string) bool { return len(c.FieldsFor(who, may)) > 0 }

// Field is one of the collection's fields by name.
func (c *Collection) Field(name string) (form.Field, bool) {
	for _, fl := range c.Fields {
		if fl.Name == name {
			return fl, true
		}
	}
	return form.Field{}, false
}

// Retention is how long a record is kept after it last changed.
func (c *Collection) Retention() time.Duration { return c.asForm(nil).Retention() }

// Limit is how many records one member may keep here.
func (c *Collection) Limit() int {
	if c.PerMember > 0 {
		return c.PerMember
	}
	return DefaultPerMember
}

// Accept is Take for what a member sent from one of the site's own pages:
// the field nobody sees and the timing stamp first, as a form checks them.
func (c *Collection) Accept(fields []string, sent Sent, had *Record, now time.Time, key []byte) (Taken, error) {
	if err := form.CheckHuman(sent.Values[form.Honeypot], sent.Values[form.StampField], key, now, form.OldestPage); err != nil {
		return Taken{}, err
	}
	return c.Take(fields, sent, had)
}

// Decide checks what staff or a job set, field by field, against each
// field's kind, and answers the fields set and their values. Only the fields
// allowed may be set, and only those named change. There is no stamp to
// check: it is not sent from a page of the site. A file is not written in
// words, so all this does with one is take it away, for an empty value.
func (c *Collection) Decide(allowed []string, values map[string]string) ([]string, map[string]string, error) {
	if len(values) == 0 {
		return nil, nil, fmt.Errorf("nothing to set: name a field and its value, FIELD=VALUE")
	}
	var named []string
	for name := range values {
		if !slices.Contains(allowed, name) {
			return nil, nil, fmt.Errorf("%s is not a field of %s that may be changed here", name, c.Name)
		}
		if fl, _ := c.Field(name); fl.Kind == form.File && values[name] != "" {
			return nil, nil, fmt.Errorf("%s is a file: put one in on the record's own page. An empty value takes it away", name)
		}
		named = append(named, name)
	}
	sort.Strings(named)
	says, err := c.checked(named, values)
	if err != nil {
		return nil, nil, err
	}
	return named, says, nil
}

// checked holds what somebody wrote for the fields named to what each takes.
// What turns the text after it round goes first: these are read by other
// people, and a name or a file that reads as another is how one is fooled.
func (c *Collection) checked(fields []string, values map[string]string) (map[string]string, error) {
	plain := maps.Clone(values)
	for name, v := range plain {
		switch fl, _ := c.Field(name); fl.Kind {
		case form.Line, form.Para, form.Email:
			plain[name] = plaintext.Unturned(v)
		}
	}
	sub, err := form.AcceptShare(c.asForm(fields), plain, "", time.Now())
	return sub.Values, err
}

// Set is every collection kept for members.
type Set struct {
	Collections []Collection `json:"collections"`
}

// Get finds one.
func (s *Set) Get(name string) (*Collection, bool) {
	if s == nil {
		return nil, false
	}
	for i := range s.Collections {
		if s.Collections[i].Name == name {
			return &s.Collections[i], true
		}
	}
	return nil, false
}

// Names are the collections' names, sorted.
func (s *Set) Names() []string {
	var out []string
	if s == nil {
		return out
	}
	for _, c := range s.Collections {
		out = append(out, c.Name)
	}
	sort.Strings(out)
	return out
}

// Put adds a collection or replaces the one of its name, once it
// validates.
func (s *Set) Put(c Collection) error {
	if err := c.Validate(); err != nil {
		return err
	}
	for i := range s.Collections {
		if s.Collections[i].Name == c.Name {
			s.Collections[i] = c
			return nil
		}
	}
	s.Collections = append(s.Collections, c)
	sort.Slice(s.Collections, func(i, j int) bool { return s.Collections[i].Name < s.Collections[j].Name })
	return nil
}

// Remove takes a declaration away.
func (s *Set) Remove(name string) bool {
	for i := range s.Collections {
		if s.Collections[i].Name == name {
			s.Collections = append(s.Collections[:i], s.Collections[i+1:]...)
			return true
		}
	}
	return false
}

// Load reads the declarations from a store's root. No file is no
// collections; one that does not read, or declares one that does not
// validate, is an error, so nothing is served from a declaration that
// was not checked.
func Load(root string) (*Set, error) {
	body, err := atomicfile.Read(filepath.Join(root, collection.MembersFile))
	if errors.Is(err, os.ErrNotExist) {
		return &Set{}, nil
	}
	if err != nil {
		return nil, err
	}
	var s Set
	if err := json.Unmarshal(body, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", collection.MembersFile, err)
	}
	for i := range s.Collections {
		if err := s.Collections[i].Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", collection.MembersFile, err)
		}
	}
	return &s, nil
}

// Save writes the declarations to a store's root, over whatever is there:
// for a declaration made anew. A change to what is declared is Update.
func Save(root string, s *Set) error {
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(root, collection.MembersFile), append(body, '\n'), 0o600)
}

// Update reads the declarations, lets change alter them and writes them
// back, all under the file's lock: two people declaring at once each
// changed what they had read and saved it whole, and the second save took
// the first one's collection away. What is read is held to what Load holds
// it to, and so is what change leaves; an error from change writes
// nothing.
func Update(root string, change func(*Set) error) error {
	return atomicfile.Update(filepath.Join(root, collection.MembersFile), func(s *Set) error {
		for i := range s.Collections {
			if err := s.Collections[i].Validate(); err != nil {
				return fmt.Errorf("%s: %w", collection.MembersFile, err)
			}
		}
		return change(s)
	})
}

// -- records ----------------------------------------------------------------

// Record is one thing a member keeps.
type Record struct {
	ID         string `json:"id"`
	Collection string `json:"collection"`
	// Owner is the member it belongs to, by their account's id.
	Owner  string            `json:"owner"`
	Values map[string]string `json:"values"`
	// Files are what it holds beside its words, each in ID.files; the value
	// of its field is what the file is called.
	Files   []Kept    `json:"files,omitempty"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// Open is who else was told they would see it when its owner last
	// wrote it, "member" or "anyone", and which fields; Held is one that
	// waits for staff before others do (shared.go).
	Open map[string][]string `json:"open,omitempty"`
	Held bool                `json:"held,omitempty"`
	// Brought says which spreadsheet staff brought it in from, a word for
	// each time they did; empty when somebody wrote it (Bring).
	Brought string `json:"brought,omitempty"`
	// Once is the word the device it was written on marked it with, so that
	// sent twice it is kept once (away.go).
	Once string `json:"once,omitempty"`
	// Log is what it said before (history.go).
	Log []Step `json:"log,omitempty"`
}

// Shown is the record's values cut to the fields named, in that order.
func (r Record) Shown(fields []string) []Value {
	var out []Value
	for _, f := range fields {
		out = append(out, Value{Field: f, Value: r.Values[f]})
	}
	return out
}

// Value is one field of a record as somebody is shown it.
type Value struct {
	Field string `json:"field"`
	Value string `json:"value"`
}

// Unreadable is a record's file that is not the record its place says it
// is: cut short, damaged, or saying it is another's. What it holds is not
// known; whose it is, is, because its place says so, and that is what
// erasing and finding need.
type Unreadable struct {
	Collection string `json:"collection"`
	Owner      string `json:"owner"`
	ID         string `json:"id"`
}

func (u Unreadable) String() string { return u.Collection + "/" + u.Owner + "/" + u.ID }

// UnreadError is records on the disk that could not be read. It comes
// with the records that could, so a caller decides what a gap means: the
// member's own list shows the rest and says so, and what must leave
// nothing out (an export, a person's erasure, a check that a collection
// holds nothing) says which could not be read rather than answer as
// though they were not there, which is what skipping them did.
type UnreadError struct{ Records []Unreadable }

func (e *UnreadError) Error() string {
	var names []string
	for i, u := range e.Records {
		if i == 5 {
			names = append(names, fmt.Sprintf("and %d more", len(e.Records)-i))
			break
		}
		names = append(names, u.String())
	}
	return fmt.Sprintf("%d record(s) could not be read: %s", len(e.Records), strings.Join(names, ", "))
}

// unread is the error for what could not be read, nil when nothing.
func unread(u []Unreadable) error {
	if len(u) == 0 {
		return nil
	}
	return &UnreadError{Records: u}
}

// Errors a caller tells apart.
var (
	// ErrNotFound is a record that is not there, or not the asker's: the
	// same answer, so the address is no way to learn which records exist.
	ErrNotFound = errors.New("no such record")
	// ErrChanged is a record that somebody else changed while it was being
	// written.
	ErrChanged = errors.New("somebody changed this while you were writing")
	// ErrFull is a member at the collection's limit.
	ErrFull = errors.New("you already keep as many of these as this site takes")
)

var (
	reID    = lazyre.New(`^[0-9a-f]{32}$`)
	reOwner = lazyre.New(`^[0-9a-f]{16,64}$`)
)

// Store is the records, in a directory.
type Store struct {
	Dir string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// FileCeiling is the most the files kept here may come to, and OwnCeiling
	// one account's; zero is MaxFileBytes and MaxOwnFileBytes.
	FileCeiling, OwnCeiling int64
	// Erased is told that something kept here has gone, after the store is
	// let go of: once for each change that took any. Nil tells nobody.
	Erased func()

	mu   sync.Mutex
	gone bool // under hold: a record went
	// seen is what the site last read of each collection (shared.go).
	seen looks
	// totals is held while one is read, worked out or kept (totals.go).
	totals sync.Mutex
}

// Open returns the store under dir, making it.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &Store{Dir: dir}, nil
}

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// hold holds the store against this process and every other with it open:
// the site writes a member's records and the console changes and erases
// them, each its own process.
func (s *Store) hold() (func(), error) {
	s.mu.Lock()
	unlock, err := atomicfile.Lock(filepath.Join(s.Dir, ".lock"))
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	done := func() {
		s.seen.stale()
		tell := s.gone && s.Erased != nil
		s.gone = false
		unlock()
		s.mu.Unlock()
		if tell {
			s.Erased()
		}
	}
	if err := s.stopped(); err != nil {
		done()
		return nil, err
	}
	return done, nil
}

func (s *Store) path(coll, owner, id string) (string, error) {
	if err := collection.ValidName(coll); err != nil {
		return "", err
	}
	if !reOwner.MatchString(owner) {
		return "", fmt.Errorf("%q is not an account", owner)
	}
	if !reID.MatchString(id) {
		return "", ErrNotFound
	}
	return filepath.Join(s.Dir, coll, owner, id+".json"), nil
}

func (s *Store) write(r Record) error {
	p, body, err := s.asFile(r)
	if err != nil {
		return err
	}
	return atomicfile.Write(p, body, 0o600)
}

// asFile is where a record is kept, its directory made, and what is written
// there.
func (s *Store) asFile(r Record) (string, []byte, error) {
	p, err := s.path(r.Collection, r.Owner, r.ID)
	if err != nil {
		return "", nil, err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return "", nil, err
	}
	body, err := json.MarshalIndent(r, "", "  ")
	return p, append(body, '\n'), err
}

func readRecord(p string) (Record, error) {
	body, err := atomicfile.Read(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Record{}, ErrNotFound
		}
		return Record{}, err
	}
	var r Record
	if err := json.Unmarshal(body, &r); err != nil {
		return Record{}, err
	}
	return r, nil
}

// Create keeps a new record for owner, with values already accepted.
func (s *Store) Create(c *Collection, owner string, values map[string]string) (Record, error) {
	return s.Add(c, owner, Taken{Values: values})
}

// Counted is how many of an account's records count against how many one
// person may keep: those they wrote, and not those staff brought in.
func Counted(recs []Record) int {
	n := 0
	for _, r := range recs {
		if r.Brought == "" {
			n++
		}
	}
	return n
}

// Add keeps a new record for owner, with its files.
func (s *Store) Add(c *Collection, owner string, t Taken) (Record, error) {
	r, _, err := s.AddOnce(c, owner, t, "")
	return r, err
}

// AddOnce is Add for what a device may send again: one its owner has already
// under the same word is answered, and said to have been there.
func (s *Store) AddOnce(c *Collection, owner string, t Taken, once string) (Record, bool, error) {
	done, err := s.hold()
	if err != nil {
		return Record{}, false, err
	}
	defer done()
	mine, bad, err := s.owned(c.Name, owner)
	if err != nil {
		return Record{}, false, err
	}
	if r, there := sentBefore(mine, once); there {
		return r, true, nil
	}
	if err := s.checkLinks(c, t, nil); err != nil {
		return Record{}, false, err
	}
	// One that could not be read is still one they keep.
	if Counted(mine)+len(bad) >= c.Limit() {
		return Record{}, false, ErrFull
	}
	id, err := collection.NewID()
	if err != nil {
		return Record{}, false, err
	}
	now := s.now().UTC()
	r := Record{ID: id, Collection: c.Name, Owner: owner, Values: map[string]string{}, Created: now, Updated: now, Once: once}
	for k, v := range t.Values {
		if fl, _ := c.Field(k); fl.Kind != form.Formula {
			r.Values[k] = v
		}
	}
	r.hold(t.Files)
	r.written(c)
	if err := s.checkPlace(c, r, nil); err != nil {
		return Record{}, false, err
	}
	if err := s.putFiles(r, t.Files); err != nil {
		return Record{}, false, errors.Join(err, s.dropFiles(r))
	}
	if err := s.write(r); err != nil {
		return Record{}, false, errors.Join(err, s.dropFiles(r))
	}
	return r, false, nil
}

// hold names files in the record, in the order of their fields' names.
func (r *Record) hold(files map[string]File) {
	for _, f := range files {
		r.Files = append(r.Files, f.Kept)
	}
	sort.Slice(r.Files, func(i, j int) bool { return r.Files[i].Field < r.Files[j].Field })
}

// dropFiles removes a record's files, all of them.
func (s *Store) dropFiles(r Record) error {
	r.Files = nil
	return s.trimFiles(r)
}

// Mine is owner's record, read from owner's own directory: there is no
// way to name another member's through it.
func (s *Store) Mine(coll, owner, id string) (Record, error) {
	if err := s.settled(); err != nil {
		return Record{}, err
	}
	return s.mine(coll, owner, id)
}

func (s *Store) mine(coll, owner, id string) (Record, error) {
	p, err := s.path(coll, owner, id)
	if err != nil {
		return Record{}, ErrNotFound
	}
	r, err := readRecord(p)
	if err != nil {
		return Record{}, err
	}
	if r.Owner != owner || r.ID != id || r.Collection != coll {
		return Record{}, ErrNotFound
	}
	return r, nil
}

// Owned is owner's records in a collection, newest first, and an
// *UnreadError beside them for any that could not be read.
func (s *Store) Owned(coll, owner string) ([]Record, error) {
	if err := s.settled(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, bad, err := s.owned(coll, owner)
	if err != nil {
		return nil, err
	}
	return recs, unread(bad)
}

func (s *Store) owned(coll, owner string) ([]Record, []Unreadable, error) {
	if err := collection.ValidName(coll); err != nil {
		return nil, nil, err
	}
	if !reOwner.MatchString(owner) {
		return nil, nil, fmt.Errorf("%q is not an account", owner)
	}
	return readDir(filepath.Join(s.Dir, coll, owner), coll, owner)
}

// readDir is the records in one owner's directory, and the files named as
// records there that are not one. A file not named as a record is no
// record: the temporary file of a write in progress is one.
func readDir(dir, coll, owner string) ([]Record, []Unreadable, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var out []Record
	var bad []Unreadable
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !reID.MatchString(id) {
			continue
		}
		r, err := readRecord(filepath.Join(dir, e.Name()))
		if errors.Is(err, ErrNotFound) {
			continue // erased since the directory was listed
		}
		if err != nil || r.Owner != owner || r.Collection != coll || r.ID != id {
			bad = append(bad, Unreadable{Collection: coll, Owner: owner, ID: id})
			continue
		}
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out, bad, nil
}

// Set is a change by staff, named by, with files.
func (s *Store) Set(c *Collection, id string, t Taken, by string) (Record, error) {
	return s.change(c, "", id, t, nil, Staff+":"+by, nil)
}

// change is every change of a record. was says whether the record is still
// what whoever changes it was shown; by is who, as a step names them
// (history.go).
func (s *Store) change(c *Collection, owner, id string, t Taken, was func(Record) bool, by string, after func(*Record)) (Record, error) {
	done, err := s.hold()
	if err != nil {
		return Record{}, err
	}
	defer done()
	var r Record
	if owner != "" {
		r, err = s.mine(c.Name, owner, id)
	} else {
		r, err = s.get(c.Name, id)
	}
	if err != nil {
		return Record{}, err
	}
	if was != nil && !was(r) {
		return r, ErrChanged
	}
	if err := s.checkLinks(c, t, &r); err != nil {
		return r, err
	}
	had := r
	had.Values = maps.Clone(r.Values)
	for _, f := range t.Fields {
		if v, ok := t.Values[f]; ok {
			r.Values[f] = v
		} else {
			delete(r.Values, f)
		}
	}
	r.Files = slices.DeleteFunc(slices.Clone(r.Files), func(k Kept) bool { return slices.Contains(t.Fields, k.Field) })
	r.hold(t.Files)
	if len(t.Fields) > 0 {
		// Who may see it is not what it says: how long it is kept counts
		// from when that last changed.
		r.Updated = s.now().UTC()
		c.settle(had, &r, t.Fields, by, r.Updated)
	}
	if after != nil {
		after(&r)
	}
	if err := s.checkPlace(c, r, &had); err != nil {
		return had, err
	}
	// The new files first, then the record that names them, then the old
	// ones go: stopped anywhere, a record names files that are there.
	if err := s.putFiles(r, t.Files); err != nil {
		return had, errors.Join(err, s.trimFiles(had))
	}
	if err := s.write(r); err != nil {
		return had, errors.Join(err, s.trimFiles(had))
	}
	return r, s.trimFiles(r)
}

// Get is a record by its id, whoever owns it: for staff and for an agent a
// rule names, never for the site.
func (s *Store) Get(coll, id string) (Record, error) {
	if err := s.settled(); err != nil {
		return Record{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(coll, id)
}

func (s *Store) get(coll, id string) (Record, error) {
	if collection.ValidName(coll) != nil || !reID.MatchString(id) {
		return Record{}, ErrNotFound
	}
	owners, err := os.ReadDir(filepath.Join(s.Dir, coll))
	if errors.Is(err, os.ErrNotExist) {
		return Record{}, ErrNotFound
	}
	if err != nil {
		return Record{}, err
	}
	for _, o := range owners {
		if !o.IsDir() || !reOwner.MatchString(o.Name()) {
			continue
		}
		if r, err := s.mine(coll, o.Name(), id); err == nil {
			return r, nil
		}
	}
	return Record{}, ErrNotFound
}

// All is every record in a collection, newest first, and an
// *UnreadError beside them for any that could not be read.
func (s *Store) All(coll string) ([]Record, error) {
	if err := s.settled(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	recs, bad, err := s.all(coll)
	if err != nil {
		return nil, err
	}
	return recs, unread(bad)
}

func (s *Store) all(coll string) ([]Record, []Unreadable, error) {
	if err := collection.ValidName(coll); err != nil {
		return nil, nil, err
	}
	owners, err := os.ReadDir(filepath.Join(s.Dir, coll))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var out []Record
	var bad []Unreadable
	for _, o := range owners {
		if !o.IsDir() || !reOwner.MatchString(o.Name()) {
			continue
		}
		rs, b, err := readDir(filepath.Join(s.Dir, coll, o.Name()), coll, o.Name())
		if err != nil {
			return nil, nil, err
		}
		out = append(out, rs...)
		bad = append(bad, b...)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Created.Equal(out[j].Created) {
			return out[i].Created.After(out[j].Created)
		}
		return out[i].ID < out[j].ID
	})
	return out, bad, nil
}

// Collections are the collections the store holds records of, declared or
// not: a collection taken off the site keeps its records until they are
// erased.
func (s *Store) Collections() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() && collection.ValidName(e.Name()) == nil {
			out = append(out, e.Name())
		}
	}
	sort.Strings(out)
	return out, nil
}

// OfOwners is every record of these accounts, in every collection, and
// an *UnreadError beside them for any that could not be read.
func (s *Store) OfOwners(owners ...string) ([]Record, error) {
	if err := s.settled(); err != nil {
		return nil, err
	}
	colls, err := s.Collections()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	var bad []Unreadable
	for _, c := range colls {
		for _, o := range owners {
			rs, b, err := s.owned(c, o)
			if err != nil {
				return nil, err
			}
			out = append(out, rs...)
			bad = append(bad, b...)
		}
	}
	return out, unread(bad)
}

// Every is every record the store holds, in every collection, and an
// *UnreadError beside them for any that could not be read.
func (s *Store) Every() ([]Record, error) {
	if err := s.settled(); err != nil {
		return nil, err
	}
	colls, err := s.Collections()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Record
	var bad []Unreadable
	for _, c := range colls {
		rs, b, err := s.all(c)
		if err != nil {
			return nil, err
		}
		out = append(out, rs...)
		bad = append(bad, b...)
	}
	return out, unread(bad)
}

// Erase deletes records, and the owner's directory once it is empty, so
// nothing on the disk is left to say they kept any. It answers how many
// went; one already gone is not counted and is not an error. Everything
// of one owner is EraseOwner, which takes what could not be read too.
func (s *Store) Erase(records []Record) (int, error) {
	done, err := s.hold()
	if err != nil {
		return 0, err
	}
	defer done()
	n := 0
	for _, r := range records {
		gone, err := s.remove(r.Collection, r.Owner, r.ID)
		if err != nil {
			return n, err
		}
		if gone {
			n++
		}
	}
	return n, nil
}

// remove deletes one record, under hold: its files first, so that none is
// left with no record to say it is there, then the record, and its owner's
// directory once that is empty.
func (s *Store) remove(coll, owner, id string) (bool, error) {
	p, err := s.path(coll, owner, id)
	if err != nil {
		return false, err
	}
	if err := os.RemoveAll(strings.TrimSuffix(p, ".json") + ".files"); err != nil {
		return false, err
	}
	if err := os.Remove(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	s.gone = true
	// Empty now, or not removed: what it still holds is somebody's.
	_ = os.Remove(filepath.Dir(p))
	return true, nil
}

// EraseOwner deletes everything kept for one account, in every
// collection, declared or not: each of its directories whole, so a record
// that could not be read goes with the rest, and so does anything else in
// them. Erasing what could be read and reporting success was the old
// way, and it left a damaged record on the disk of somebody told that
// everything of theirs was gone. It answers how many records went.
func (s *Store) EraseOwner(owner string) (int, error) {
	if !reOwner.MatchString(owner) {
		return 0, fmt.Errorf("%q is not an account", owner)
	}
	done, err := s.hold()
	if err != nil {
		return 0, err
	}
	defer done()
	colls, err := s.Collections()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range colls {
		m, err := s.removeDir(c, owner)
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

// EraseOwned is EraseOwner for one collection.
func (s *Store) EraseOwned(coll, owner string) (int, error) {
	if err := collection.ValidName(coll); err != nil {
		return 0, err
	}
	if !reOwner.MatchString(owner) {
		return 0, fmt.Errorf("%q is not an account", owner)
	}
	done, err := s.hold()
	if err != nil {
		return 0, err
	}
	defer done()
	return s.removeDir(coll, owner)
}

// removeDir deletes one owner's directory of one collection whole, under
// hold, and answers how many records were in it.
func (s *Store) removeDir(coll, owner string) (int, error) {
	dir := filepath.Join(s.Dir, coll, owner)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := os.RemoveAll(dir); err != nil {
		return 0, err
	}
	s.gone = true
	n := 0
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && reID.MatchString(id) {
			n++
		}
	}
	return n, nil
}

// Forget erases everything kept for an account, lets del delete the
// account, and erases again. The second time is for a record sent as the
// account went: a request already signed in when the deletion started
// writes after the first erasure, and was left behind for an account that
// no longer exists. The site checks after each write that the account is
// still there (it erases what it wrote when not), and this catches what
// was written between the two. When the first erasure fails del is not
// called, so the account is kept to try again.
func (s *Store) Forget(owner string, del func() error) (int, error) {
	n, err := s.EraseOwner(owner)
	if err != nil {
		return n, err
	}
	if err := del(); err != nil {
		return n, err
	}
	m, err := s.EraseOwner(owner)
	return n + m, err
}

// Expire erases every record of a declared collection that has not
// changed for longer than the collection keeps one, and answers how many
// went. Safe to run as often as anybody likes: each record's own age
// decides, on the record as it is read under the store's hold, so one its
// owner changed a moment ago is not erased for the age it had before.
// Listing first and erasing after, as it did, erased exactly that. A
// record that could not be read is aged by when its file last changed:
// without that it would be kept for ever.
func (s *Store) Expire(set *Set, now time.Time) (int, error) {
	done, err := s.hold()
	if err != nil {
		return 0, err
	}
	defer done()
	n := 0
	for _, c := range set.Collections {
		if err := s.sweepFiles(c.Name); err != nil {
			return n, err
		}
		recs, bad, err := s.all(c.Name)
		if err != nil {
			return n, err
		}
		if c.UntilErased {
			continue
		}
		cutoff := now.Add(-c.Retention())
		for _, r := range recs {
			if !r.Updated.Before(cutoff) {
				continue
			}
			gone, err := s.remove(r.Collection, r.Owner, r.ID)
			if err != nil {
				return n, err
			}
			if gone {
				n++
			}
		}
		for _, u := range bad {
			p, err := s.path(u.Collection, u.Owner, u.ID)
			if err != nil {
				return n, err
			}
			fi, err := os.Stat(p)
			if err != nil || !fi.ModTime().Before(cutoff) {
				continue
			}
			gone, err := s.remove(u.Collection, u.Owner, u.ID)
			if err != nil {
				return n, err
			}
			if gone {
				n++
			}
		}
	}
	return n, nil
}
