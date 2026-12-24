// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package collection

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/store"
)

// Reading and writing records against a commit.
//
// Records share the tree with pages and are separated by prefix: pages keep
// the names they always had, and records live under data/. That separation is
// what lets both exist without either knowing about the other — but it is also
// the thing that has to be got right in one specific place, because the page
// writer builds its tree from the page set alone.
//
// A flat rebuild from pages would drop every record in the store, silently,
// on the next time anybody edited a page. There is no error, no conflict, no
// diff showing the loss — the tree simply no longer contains them. That is the
// worst failure this design can have, and Preserve below is what prevents it.

// Check validates a record before it is stored. Nil means unvalidated.
//
// A parameter rather than a package-level hook, because every caller has to
// decide — and a test walks the source to make sure each one passes a real
// check rather than nil. That is the same arrangement the page write path
// uses: gateWrite is called explicitly and a test refuses a surface that
// forgets, which is what caught the content API storing pages nobody had
// validated.
type Check func(collection string, fields map[string]any) error

// Put stores a record and returns the new tree.
//
// The tree, not a commit: whether this becomes a draft, a promotion or
// something else is the caller's decision, and a function that made it here
// would make the same decision for every caller.
//
// The type gate runs here rather than in each of the four surfaces that write
// records. It was in none of them: types bound to pages only, so a record
// could be anything while the equivalent page was refused. One chokepoint is
// what makes the answer the same from the command line, the browser, the
// content API and the agent interface — the property this project has twice
// shipped without.
func Put(s *store.Store, baseTree, collection string, r Record,
	now time.Time, check Check) (tree string, out Record, err error) {

	// Before anything is written. The store is append-only, so a record that
	// does not satisfy its type is addressable forever once it lands, and
	// "fix it in the next write" leaves the broken one in the history.
	if check != nil {
		if err := check(collection, r.Fields); err != nil {
			return "", Record{}, err
		}
	}

	if err := ValidName(collection); err != nil {
		return "", Record{}, err
	}
	if err := Reserved(collection); err != nil {
		return "", Record{}, err
	}
	if err := ForMembers(s, collection); err != nil {
		return "", Record{}, err
	}
	if r.ID == "" {
		id, err := NewID()
		if err != nil {
			return "", Record{}, err
		}
		r.ID = id
	}
	if err := ValidID(r.ID); err != nil {
		return "", Record{}, err
	}
	if r.Fields == nil {
		r.Fields = map[string]any{}
	}

	existing, _ := Get(s, baseTree, collection, r.ID)
	Stamp(&r, now, existing)

	tree, err = s.PutNested(baseTree, []store.Change{{
		Path:  Path(collection, r.ID),
		Value: r,
	}})
	if err != nil {
		return "", Record{}, err
	}
	return tree, r, nil
}

// PutMany stores several records in one write.
//
// One call rather than a loop, because the cost of a commit is paid per commit
// and not per record: writing a thousand records one at a time pays for a
// thousand tree rebuilds and a thousand ref moves. Measured at roughly three
// times the throughput for five hundred at a time, which is the difference
// between an import that finishes and one somebody watches.
func PutMany(s *store.Store, baseTree, collection string, records []Record,
	now time.Time) (string, []Record, error) {

	return putMany(s, baseTree, collection, records, now, false)
}

// RestoreMany writes records keeping the timestamps they arrive with.
//
// Only for restoring an export. Every other write stamps `now`, and it has to
// stay that way: a caller that could choose its own Updated could make an edit
// look older than it is, which is the first thing somebody covering their
// tracks would reach for. This is deliberately not reachable from the HTTP
// API, MCP or an agent — it exists for `quilzo import`, a local command that
// writes an audit record naming the operator.
//
// The reason it is needed at all: a catalogue restored from a backup with
// every item created at restore time sorts wrongly from its first day, and no
// destination can reconstruct the real dates. Losing them is a real loss; a
// local operator choosing them is not a new capability, because that operator
// could write the store file directly.
func RestoreMany(s *store.Store, baseTree, collection string, records []Record,
	now time.Time) (string, []Record, error) {

	return putMany(s, baseTree, collection, records, now, true)
}

func putMany(s *store.Store, baseTree, collection string, records []Record,
	now time.Time, preserve bool) (string, []Record, error) {

	if err := ValidName(collection); err != nil {
		return "", nil, err
	}
	if err := Reserved(collection); err != nil {
		return "", nil, err
	}
	if err := ForMembers(s, collection); err != nil {
		return "", nil, err
	}
	changes := make([]store.Change, 0, len(records))
	out := make([]Record, 0, len(records))
	for _, r := range records {
		if r.ID == "" {
			id, err := NewID()
			if err != nil {
				return "", nil, err
			}
			r.ID = id
		}
		if err := ValidID(r.ID); err != nil {
			return "", nil, err
		}
		if r.Fields == nil {
			r.Fields = map[string]any{}
		}
		created, updated := r.Created, r.Updated
		existing, _ := Get(s, baseTree, collection, r.ID)
		Stamp(&r, now, existing)
		// Restored timestamps win, but only when the export actually carried
		// them. A zero here means "the export did not say", and inventing 1970
		// would be worse than the stamp Stamp just wrote.
		if preserve {
			if created > 0 {
				r.Created = created
			}
			if updated > 0 {
				r.Updated = updated
			}
		}
		changes = append(changes, store.Change{
			Path: Path(collection, r.ID), Value: r})
		out = append(out, r)
	}
	tree, err := s.PutNested(baseTree, changes)
	if err != nil {
		return "", nil, err
	}
	return tree, out, nil
}

// Get reads one record.
func Get(s *store.Store, tree, collection, id string) (*Record, error) {
	if err := ValidName(collection); err != nil {
		return nil, err
	}
	if err := ValidID(id); err != nil {
		return nil, err
	}
	if tree == "" {
		return nil, fmt.Errorf("no such record")
	}
	oid, ok, err := s.Find(tree, Path(collection, id))
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("no such record")
	}
	return read(s, oid)
}

// Delete removes a record and returns the new tree.
func Delete(s *store.Store, baseTree, collection, id string) (string, error) {
	if err := ValidName(collection); err != nil {
		return "", err
	}
	if err := Reserved(collection); err != nil {
		return "", err
	}
	if err := ValidID(id); err != nil {
		return "", err
	}
	if _, err := Get(s, baseTree, collection, id); err != nil {
		// Refused rather than treated as done. "Delete succeeded" for
		// something that was never there hides a client working against the
		// wrong collection or the wrong id, and it will keep hiding it.
		return "", fmt.Errorf("no such record")
	}
	return s.PutNested(baseTree, []store.Change{{
		Path: Path(collection, id), Delete: true,
	}})
}

// List returns the records in a collection, filtered and paged.
//
// Every record in the collection is read to answer this, which is a scan and
// is said plainly rather than hidden behind a name like Query. It is the
// honest cost of having no index, it is fine for the collections a single node
// holds, and knowing it is a scan is what stops somebody building a page that
// runs twenty of them.
func List(s *store.Store, tree, collection string, q Query) ([]Record, int, error) {
	if err := ValidName(collection); err != nil {
		return nil, 0, err
	}
	if tree == "" {
		return nil, 0, nil
	}
	sub, ok, err := s.Find(tree, branch(collection))
	if err != nil || !ok {
		return nil, 0, err
	}
	entries, err := s.GetNested(sub)
	if err != nil {
		return nil, 0, err
	}
	var all []Record
	for _, oid := range entries {
		r, err := read(s, oid)
		if err != nil {
			// One unreadable record must not make the collection
			// unreadable. It is reported by `verify`, which is the tool for
			// it; a listing that fails entirely tells somebody their data is
			// gone when one row is damaged.
			continue
		}
		all = append(all, *r)
	}
	page, total := q.Apply(all)
	return page, total, nil
}

// Names returns the collections that exist in a tree.
//
// Derived from the tree rather than from a registry. A registry is a second
// thing to keep true, and the first time it disagrees with the tree nobody
// knows which one is lying.
func Names(s *store.Store, tree string) ([]string, error) {
	if tree == "" {
		return nil, nil
	}
	data, ok, err := s.Find(tree, store.RecordsRoot)
	if err != nil || !ok {
		return nil, err
	}
	entries, err := s.GetTree(data)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for name := range entries {
		if ValidName(name) == nil {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Count returns how many records a collection holds, without reading them.
func Count(s *store.Store, tree, collection string) (int, error) {
	if tree == "" {
		return 0, nil
	}
	sub, ok, err := s.Find(tree, branch(collection))
	if err != nil || !ok {
		return 0, err
	}
	// Down to the trees that hold records, whose length is the answer.
	level := []string{sub}
	for range shardDepth {
		var next []string
		for _, oid := range level {
			t, err := s.GetTree(oid)
			if err != nil {
				return 0, err
			}
			for _, child := range t {
				next = append(next, child)
			}
		}
		level = next
	}
	n := 0
	for _, oid := range level {
		t, err := s.GetTree(oid)
		if err != nil {
			return 0, err
		}
		n += len(t)
	}
	return n, nil
}

// branch is where a collection's records are, as a path to one tree.
func branch(collection string) string { return strings.TrimSuffix(Prefix(collection), "/") }

// Preserve is pagesTree with the records of another tree in it.
//
// The page writer builds its tree from the page set alone, so without this
// every record in the store disappears the next time anybody edits a page —
// silently, with no error and no conflict, because the tree simply stops
// containing them.
//
// The branch the records are on is carried whole, by its id, which is the
// hash of everything on it: nothing on it is read, and nothing can be left
// out or altered. It was read and written again record by record, so that
// saving a page of a site with five thousand records took as long as reading
// five thousand records, and one that could not be read stopped every page
// from being saved.
func Preserve(s *store.Store, pagesTree, recordsFrom string) (string, error) {
	if recordsFrom == "" {
		return pagesTree, nil
	}
	data, ok, err := s.Find(recordsFrom, store.RecordsRoot)
	if err != nil || !ok {
		return pagesTree, err
	}
	// That it is there and is a tree: an id that names nothing would be a
	// site whose records are gone, found out later.
	if _, err := s.GetTree(data); err != nil {
		return "", fmt.Errorf("cannot carry the records across the write: %w", err)
	}
	root, err := s.GetTree(pagesTree)
	if err != nil {
		return "", err
	}
	root[store.RecordsRoot] = data
	return s.PutTree(root)
}

// read loads one record blob.
func read(s *store.Store, oid string) (*Record, error) {
	var r Record
	if err := s.GetBlob(oid, &r); err != nil {
		return nil, err
	}
	return &r, nil
}
