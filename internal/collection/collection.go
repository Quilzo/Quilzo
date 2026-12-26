// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package collection stores many records of one type, so this can hold an
// application's data rather than a site's pages.
//
// The measurement that produced this: one edit to a store of twenty thousand
// pages cost 201ms, and five writes a second is not an application. The cause
// was not content-addressing — it was that every write re-serialised and
// re-hashed every page and wrote one flat tree listing all of them, which is
// O(n) work to change one thing.
//
// Git has the same object model and does not have that cost, because it does
// two things this did not:
//
//	It reuses unchanged objects. A blob whose content has not changed already
//	exists under its hash, and there is nothing to write.
//
//	It nests trees. Writing one file rewrites the trees along its path and
//	nothing else, because every sibling subtree is still addressed by the hash
//	it already had.
//
// So records live in two levels of shards keyed by the first four hex
// characters of the record's id — the same shape as git's object directories.
// Writing one record touches its blob, its shard, the collection, and the
// root: four objects, whatever the collection holds. A million records in a
// collection means the shard a write lands in holds about fifteen of them.
//
// What this does not fix, and is worth being exact about: writes are still
// serialised by the store's ref lock, so the ceiling is one writer at a time
// rather than one writer per collection. That is the next thing to change and
// it is a different change.
package collection

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/store"
)

// Record is one row.
//
// The id is separate from the fields rather than a field inside them, because
// an identifier that lives in the data is an identifier somebody can edit. It
// is assigned once, by the store, and never by the caller — which is what lets
// it be the address of the thing rather than a claim about it.
type Record struct {
	ID     string         `json:"id"`
	Fields map[string]any `json:"fields"`
	// Created and Updated are stamped by the store. Both are held in the
	// record rather than derived from history, because deriving "when was this
	// last changed" from a commit walk is O(history) and this is asked on
	// every listing.
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
}

// Name rules for a collection: the same shape as a content type name, because
// a collection is the plural of one and two different rules would be two
// different things to get wrong.
var reName = lazyre.New(`^[a-z][a-z0-9_]{0,63}$`)

// ValidName reports whether a collection may be called this.
func ValidName(s string) error {
	if !reName.MatchString(s) {
		return fmt.Errorf(
			"%q is not a usable collection name: lowercase letters, digits "+
				"and underscores, starting with a letter", s)
	}
	// Reserved because the tree holds pages under this name already, and a
	// collection called "pages" would be two things at one address.
	if s == "pages" {
		return fmt.Errorf(
			"%q is reserved: it is where the site's pages live", s)
	}
	return nil
}

// ReservedPrefix begins the names of the collections the security register
// owns: sec_control, sec_evidence and the rest (internal/register).
const ReservedPrefix = "sec_"

// ErrReserved is a write refused because the collection is the security
// register's. It is a refusal, not a failure: no retry writes it.
var ErrReserved = errors.New("reserved for the security register")

// Reserved refuses a write to a collection the security register owns, and
// answers nil for any other name. The refusal is ErrReserved, so a surface
// answers it as a refusal: 403 from the content API, exit 3 from the
// command line.
//
// The register's records are evidence, and each is written one way: through
// register.Put, which runs the kind's invariants, asks the policy gate,
// checks the approval of a decision and records the write. A record put
// into sec_control by `quilzo records add`, the content API or the agent
// interface would have passed none of that and would look, in the tree,
// exactly like one that had. So every write in this package asks here
// first, and since every generic surface writes through this package, none
// of them can write a register collection.
//
// It is the writes that are refused. A store that already holds a
// collection of its own called sec_something can still read and export it,
// which is how its owner moves it to another name.
func Reserved(name string) error {
	if strings.HasPrefix(name, ReservedPrefix) {
		return fmt.Errorf(
			"%q is %w: names beginning %s belong to it, "+
				"and its records are written through the register and read with quilzo register",
			name, ErrReserved, ReservedPrefix)
	}
	return nil
}

// MembersFile is where the collections kept for members are declared, at
// the root of the store (internal/memberdata). Their records are not in
// the content store at all: each is a file of its own, which its owner's
// erasure deletes, beside the accounts. Named here because this package is
// where every write to the content store passes, and it must know which
// names are not its own to write.
const MembersFile = "memberdata.json"

// ErrForMembers is a write refused because the collection is kept for
// members. It is a refusal, not a failure: no retry writes it.
var ErrForMembers = errors.New("kept for members")

// ForMembers refuses a content-store write under the name of a collection
// kept for members, and answers nil for any other name.
//
// A record put into the content store is kept for ever, in every commit
// after it, and whatever a listing names is on the public site. A member's
// claim imported into a collection of the same name by `quilzo records
// import`, the content API or an agent would be both: public through the
// first listing to read it, and beyond erasure. So every write in this
// package asks here first, as it asks Reserved, and a declaration that
// cannot be read refuses every write rather than none: a broken file must
// not be the way past this.
func ForMembers(s *store.Store, name string) error {
	if s == nil || s.Root() == "" {
		return nil
	}
	body, err := atomicfile.Read(filepath.Join(s.Root(), MembersFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the collections kept for members cannot be read, so no record is written: %w", err)
	}
	var decl struct {
		Collections []struct {
			Name string `json:"name"`
		} `json:"collections"`
	}
	if err := json.Unmarshal(body, &decl); err != nil {
		return fmt.Errorf("%s does not read, so no record is written until it does: %w", MembersFile, err)
	}
	for _, c := range decl.Collections {
		if c.Name == name {
			return fmt.Errorf("%q is %w: its records are each member's own, kept apart from the content "+
				"store so they can be erased, and read with quilzo memberdata", name, ErrForMembers)
		}
	}
	return nil
}

// IDLen is the length of a generated identifier in hex characters.
//
// 128 bits. Long enough that identifiers can be minted independently — by two
// processes, or by a client that has not asked — without a collision being
// something anybody has to think about, and short enough to appear in a URL
// without being the whole URL.
const IDLen = 32

var reID = lazyre.New(`^[0-9a-f]{32}$`)

// NewID mints an identifier.
func NewID() (string, error) {
	b := make([]byte, IDLen/2)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("no entropy for an identifier: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// ValidID reports whether a string can address a record.
//
// Checked rather than trusted, because the id becomes a path inside the tree.
// An id containing a slash would place a record in a shard nobody can find it
// in, and one containing a dot would be a traversal.
func ValidID(id string) error {
	if !reID.MatchString(id) {
		return fmt.Errorf(
			"%q is not a record id: 32 hexadecimal characters", id)
	}
	return nil
}

// Path returns where a record lives inside the store's tree.
//
// Two levels of shard, from the id's own first four characters. The id is
// random, so the shards fill evenly without anybody balancing them — and
// because the id is fixed at creation, a record's path never changes, which is
// what lets a write touch one shard rather than reorganise a collection.
//
//	data/devices/a3/f9/a3f9c0...
func Path(collection, id string) string {
	return recordsRoot + collection + "/" + id[0:2] + "/" + id[2:4] + "/" + id
}

// Prefix returns the path prefix a whole collection lives under.
func Prefix(collection string) string { return recordsRoot + collection + "/" }

// recordsRoot is where every collection is: the store's own constant, since
// no page may be named under it (store.CheckPageName) and the two must agree.
const recordsRoot = store.RecordsRoot + "/"

// IsCollectionPath reports whether a tree entry belongs to a collection, and
// which one.
//
// Used to walk a store's tree without a separate index of what collections
// exist. An index would be a second thing to keep true, and the tree already
// knows.
func IsCollectionPath(path string) (collection, id string, ok bool) {
	if !strings.HasPrefix(path, recordsRoot) {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(path, recordsRoot), "/")
	if len(parts) != 4 {
		return "", "", false
	}
	if ValidName(parts[0]) != nil || ValidID(parts[3]) != nil {
		return "", "", false
	}
	// The shards have to agree with the id, or the record is somewhere it
	// cannot be found by its own address.
	if parts[1] != parts[3][0:2] || parts[2] != parts[3][2:4] {
		return "", "", false
	}
	return parts[0], parts[3], true
}

// Query is how records are selected.
//
// Deliberately small, and the shape is the argument. Every field is a value to
// match or a bound to compare, never an expression — the moment a query
// carries an expression it needs an evaluator, and an evaluator over
// user-supplied input in a data store is the shape of every injection
// vulnerability there has ever been.
//
// It is also what makes the cost predictable: a query is a scan with a filter,
// and there is no arrangement of these fields that is accidentally quadratic.
type Query struct {
	// Equals matches fields exactly. All of them must match.
	Equals map[string]any
	// NotEquals matches a field that holds a value, and a different one. A
	// field that is not there, or is null, has no value to differ, and is
	// not matched: "not equal to true" said of a record nobody filled in is
	// a claim about something nobody looked at. Exists asks for those.
	NotEquals map[string]any
	// In matches a field equal to any one of the values listed for it. An
	// empty list matches nothing, as "one of none" does.
	In map[string][]any
	// Exists matches on whether a field is there: true for a field that is
	// present and not null, false for one that is absent or null.
	Exists map[string]bool
	// Contains matches a substring, case-insensitively, in a string field.
	Contains map[string]string
	// Since and Until bound Updated, in unix seconds. Zero means unbounded.
	Since, Until int64
	// NotBefore and Before bound a date or date-and-time field by a moment
	// on the site's clock: what is still to come, and what has been.
	NotBefore, Before []Bound
	// Sort names a field to order by. Empty means by id, which is stable and
	// meaningless — deliberately, so nobody mistakes insertion order for
	// something the store promises.
	Sort string
	// Descending reverses the order.
	Descending bool
	// Limit and Offset page the result. A zero limit means DefaultLimit rather
	// than everything: a query with no limit against a million records is a
	// question somebody asked by accident.
	Limit, Offset int
}

// Bound compares a date or date-and-time field with a moment on the site's
// clock, as YYYY-MM-DDTHH:MM. Fields are read in order and the first a
// record has is the one compared: when something ends, or when it starts if
// it has no end. A date alone lasts the whole of that day. A record with
// none of them, or one that is not a date, matches neither bound.
type Bound struct {
	Fields []string
	At     string
}

func (b Bound) value(r Record) (string, bool) {
	for _, f := range b.Fields {
		if v, ok := r.Fields[f]; ok && v != nil && v != "" {
			return wallClock(v)
		}
	}
	return "", false
}

// DefaultLimit and MaxLimit bound a query.
const (
	DefaultLimit = 50
	MaxLimit     = 1000
)

// Match reports whether a record satisfies a query's filters.
func (q Query) Match(r Record) bool {
	for field, want := range q.Equals {
		if !equal(r.Fields[field], want) {
			return false
		}
	}
	for field, other := range q.NotEquals {
		got, present := r.Fields[field]
		if !present || got == nil || equal(got, other) {
			return false
		}
	}
	for field, values := range q.In {
		got := r.Fields[field]
		found := false
		for _, want := range values {
			if got != nil && equal(got, want) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for field, want := range q.Exists {
		got, present := r.Fields[field]
		if (present && got != nil) != want {
			return false
		}
	}
	for field, want := range q.Contains {
		got, ok := r.Fields[field].(string)
		if !ok {
			return false
		}
		if !strings.Contains(strings.ToLower(got), strings.ToLower(want)) {
			return false
		}
	}
	for _, b := range q.NotBefore {
		at, ok := b.value(r)
		if !ok || at < b.At {
			return false
		}
	}
	for _, b := range q.Before {
		at, ok := b.value(r)
		if !ok || at >= b.At {
			return false
		}
	}
	if q.Since > 0 && r.Updated < q.Since {
		return false
	}
	if q.Until > 0 && r.Updated > q.Until {
		return false
	}
	return true
}

// wallClock is a date or date-and-time value as YYYY-MM-DDTHH:MM, so two
// compare as text. A date alone lasts until the end of that day: an event
// with no time is on, not past, until the day is over.
func wallClock(v any) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	switch {
	case len(s) == len("2006-01-02") && s[4] == '-' && s[7] == '-':
		return s + "T23:59", true
	case len(s) == len("2006-01-02T15:04") && s[4] == '-' && s[10] == 'T' && s[13] == ':':
		return s, true
	}
	return "", false
}

// equal compares two values the way JSON round-tripping leaves them.
//
// A number that went through JSON is a float64 whatever it started as, so an
// integer typed in a query would never match an integer stored in a record
// without this. That mismatch produces a query that silently returns nothing,
// which is the worst failure a data store has: it looks like an answer.
func equal(got, want any) bool {
	if got == nil || want == nil {
		return got == want
	}
	gs, gok := got.(string)
	ws, wok := want.(string)
	if gok && wok {
		return gs == ws
	}
	if gf, ok := toFloat(got); ok {
		if wf, ok := toFloat(want); ok {
			return gf == wf
		}
	}
	gb, gok := got.(bool)
	wb, wok := want.(bool)
	if gok && wok {
		return gb == wb
	}
	return fmt.Sprint(got) == fmt.Sprint(want)
}

// cmpInt is a three-way comparison, because a boolean less-than cannot express
// "equal" and equality is exactly what the tie-break needs to know about.
func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func toFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	case int64:
		return float64(t), true
	}
	return 0, false
}

// Matching is every record a query selects, in the order it was given them.
//
// Split out of Apply because Apply's answer is a window — sorted, offset and
// limited — and a caller that wants to say something about the whole matched
// set has no way to ask for it. Counting the rows on the screen and calling it
// a total is the mistake that makes a listing say "3" under a page showing
// three of forty.
//
// Unsorted, deliberately. A caller asking about the set does not need the
// order, and sorting it would be paying for the expensive half of Apply to
// answer a question that does not depend on it.
func (q Query) Matching(in []Record) []Record {
	var out []Record
	for _, r := range in {
		if q.Match(r) {
			out = append(out, r)
		}
	}
	return out
}

// Apply filters, sorts and pages a set of records.
//
// In memory, over records the caller has already loaded. That is honest about
// what this is: a scan, not an index. It is fast enough for the collections a
// single node holds and it is not a query planner, and saying so here stops
// somebody expecting one.
func (q Query) Apply(in []Record) (out []Record, total int) {
	out = q.Matching(in)
	total = len(out)

	// A total order, with the identifier as the final tie-break.
	//
	// Two bugs lived here and both were found by building an index and asking
	// whether it agreed with the scan. It did not, on exactly one query shape:
	// sorted by a field with repeated values.
	//
	// The first was the missing tie-break. sort.SliceStable keeps the input
	// order for ties, and the input arrived from a map walk, whose order Go
	// deliberately randomises. So a listing sorted by a field with twenty
	// distinct values across three hundred records returned its rows in a
	// different arrangement on every single call — a page that appears to
	// shuffle itself on refresh, with no change to the content.
	//
	// The second is worse and was invisible. `if descending { return !less }`
	// reports that a is before b *and* that b is before a whenever the two
	// compare equal, which is not a valid ordering. sort is entitled to do
	// anything at all when given one, and "anything at all" is a class of bug
	// that reproduces on one machine and not another.
	//
	// So: compare three ways, apply the direction to the result, and fall back
	// to the identifier — which is unique, so the order is total and there are
	// no ties left for either problem to live in.
	field := q.Sort
	sort.SliceStable(out, func(i, j int) bool {
		c := 0
		switch field {
		case "", "id":
			// Already the tie-break below; nothing to compare first.
		case "created":
			c = cmpInt(out[i].Created, out[j].Created)
		case "updated":
			c = cmpInt(out[i].Updated, out[j].Updated)
		default:
			c = compare(out[i].Fields[field], out[j].Fields[field])
		}
		if q.Descending {
			c = -c
		}
		if c != 0 {
			return c < 0
		}
		// The identifier never reverses. A stable secondary key that flipped
		// with the direction would make page two of a descending listing
		// overlap page one, which is the paging bug nobody reproduces.
		return out[i].ID < out[j].ID
	})

	limit := q.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	offset := q.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > len(out) {
		offset = len(out)
	}
	end := offset + limit
	if end > len(out) {
		end = len(out)
	}
	return out[offset:end], total
}

// compare orders two field values.
//
// Numbers numerically, strings lexically, and anything else by its printed
// form — which is arbitrary but total, and a total order is what a sort needs.
// A comparison that is not total makes sort.Slice produce a different answer
// on the same input depending on the initial arrangement.
func compare(a, b any) int {
	if af, ok := toFloat(a); ok {
		if bf, ok := toFloat(b); ok {
			switch {
			case af < bf:
				return -1
			case af > bf:
				return 1
			}
			return 0
		}
	}
	as, bs := fmt.Sprint(a), fmt.Sprint(b)
	// nil sorts first and consistently, rather than as the string "<nil>"
	// landing in the middle of the alphabet.
	if a == nil && b != nil {
		return -1
	}
	if b == nil && a != nil {
		return 1
	}
	return strings.Compare(as, bs)
}

// Stamp fills in the timestamps for a write.
func Stamp(r *Record, now time.Time, existing *Record) {
	ts := now.Unix()
	r.Updated = ts
	if existing != nil && existing.Created > 0 {
		// Created never moves. A record whose creation time changes on every
		// edit cannot answer "how long have we had this", which is most of
		// what a creation time is for.
		r.Created = existing.Created
		return
	}
	r.Created = ts
}
