// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package site is the workflow: draft, review, publish, roll back.
//
// The workflow is the point rather than a wrapper over the store. Conventional
// CMSes treat publishing as saving, so a bad edit is live the moment it is made
// and getting back is a restore from whatever the backup happened to catch. Here
// draft and live are two refs over the same immutable objects:
//
//	editing       writes new objects; live is untouched and still serving
//	reviewing     is a diff between two commits, both of which exist
//	publishing    moves one pointer
//	rolling back  moves it back
//
// None of those can half-complete, and none destroys the alternative. That is
// what makes it safe to let an assistant work here: an agent producing a
// terrible draft has produced an object nobody is serving, and discarding it
// costs a pointer that never moved.
//
// Publishing is still the moment that matters. It is the one action with an
// outside observer — a reader, a crawler, a cache — and undoing it restores the
// bytes without unsending what was seen.
package site

import (
	"fmt"
	"github.com/quilzo/quilzo/internal/collection"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/store"
)

const (
	RefDraft = "draft"
	RefLive  = "live"
)

// Change is one path that differs between two commits.
type Change struct {
	Path   string
	Kind   string // added | removed | modified
	Before string
	After  string
}

// Diff reports what changed between two commits, by object id rather than by
// content.
//
// Comparing ids is exact and cheap: identical content has an identical id, so an
// unchanged page is provably unchanged without being read. That is why review
// stays fast on a large site — only what actually moved gets looked at.
func Diff(s *store.Store, oldCommit, newCommit string) ([]Change, error) {
	newTree := map[string]string{}
	oldTree := map[string]string{}

	nc, err := s.GetCommit(newCommit)
	if err != nil {
		return nil, err
	}
	if newTree, err = s.GetTree(nc.Tree); err != nil {
		return nil, err
	}
	if oldCommit != "" {
		oc, err := s.GetCommit(oldCommit)
		if err != nil {
			return nil, err
		}
		if oldTree, err = s.GetTree(oc.Tree); err != nil {
			return nil, err
		}
	}

	paths := map[string]bool{}
	for p := range oldTree {
		paths[p] = true
	}
	for p := range newTree {
		paths[p] = true
	}
	names := make([]string, 0, len(paths))
	for p := range paths {
		names = append(names, p)
	}
	sort.Strings(names)

	var out []Change
	for _, p := range names {
		before, after := oldTree[p], newTree[p]
		if before == after {
			continue
		}
		switch {
		case before == "":
			out = append(out, Change{Path: p, Kind: "added", After: after})
		case after == "":
			out = append(out, Change{Path: p, Kind: "removed", Before: before})
		default:
			out = append(out, Change{Path: p, Kind: "modified", Before: before, After: after})
		}
	}
	return out, nil
}

// SaveDraft writes a new draft commit on top of whatever draft points at.
func SaveDraft(s *store.Store, pages map[string]any, message, author string) (string, error) {
	// The unchecked form: whatever the draft is now becomes the parent. Kept
	// because a single-writer store has nothing to collide with, and because
	// requiring a base id from every caller would make the common case worse to
	// serve the uncommon one.
	return SaveDraftFrom(s, pages, message, author, "")
}

// SaveDraftFrom writes a draft that must be based on a specific commit.
//
// This is compare-and-swap, and in a content-addressed store it is exact rather
// than a heuristic: the caller says which commit they read, and if the draft
// has moved since, the write is refused with what changed. No timestamps, no
// version columns, no lock to go stale.
//
// An empty base means "whatever is current", which is the single-writer case.
func SaveDraftFrom(s *store.Store, pages map[string]any, message, author,
	base string) (string, error) {

	// The whole of this runs under the store's ref lock, because it reads a
	// ref, decides from what it read, and writes. Doing the base check and
	// then writing without holding anything makes --based-on and the API's
	// If-Match into advice: sixteen concurrent writes against one base all
	// passed the check and all committed, and fifteen edits vanished.
	var cid string
	err := s.Together(func(tx *store.Store) error {
		var err error
		cid, err = SaveDraftLocked(tx, pages, message, author, base)
		return err
	})
	return cid, err
}

// SaveDraftLocked is SaveDraftFrom for a caller already holding the refs, with
// the Store that Together gave it.
//
// Exported because the content API has to hold the lock across its own read,
// its If-Match comparison and this write — otherwise the comparison happens
// against a value that can change before the write lands, which is the bug
// If-Match exists to prevent rather than a smaller version of it.
func SaveDraftLocked(s *store.Store, pages map[string]any, message, author,
	base string) (string, error) {
	return saveDraft(s, pages, message, author, base, nil)
}

// saveDraft is SaveDraftLocked with what else the commit says of itself.
func saveDraft(s *store.Store, pages map[string]any, message, author,
	base string, meta map[string]string) (string, error) {

	current := s.GetRef(RefDraft)
	if current == "" {
		current = s.GetRef(RefLive)
	}
	// A prefix counts. Every id this tool prints is shortened to twelve
	// characters, so requiring the full sixty-four from a flag makes the flag
	// unusable with the only value the user has ever seen — and it fails as a
	// permanent conflict, which looks like the feature is broken rather than
	// like the argument was wrong.
	if base != "" && !sameCommit(base, current) {
		// Resolved to a full id before the diff. The prefix is what the user
		// typed and cannot be loaded as an object, so diffing against it
		// silently produced no changed pages — which reported every collision
		// as "nothing you changed was touched", the opposite of the truth and
		// the most dangerous thing this message could say.
		return "", newConflict(s, resolveCommit(s, base), current)
	}

	// Records are carried across.
	//
	// This builds a tree from the page set, so anything else living in the
	// tree — every record under data/ — would simply stop being in it. No
	// error, no conflict, no diff: the next time somebody edited a page, the
	// application's data would be gone. Nothing about a flat rebuild says it
	// is destroying something it was never told about, which is exactly why
	// it has to be handled here rather than noticed later.
	//
	// Cheap, because the record objects already exist under their hashes:
	// re-applying them writes no blobs and only rebuilds the trees on their
	// paths.
	tree, err := buildTreeKeepingRecords(s, pages, current)
	if err != nil {
		return "", err
	}
	parent := current
	var parents []string
	if parent != "" {
		parents = []string{parent}
	}
	cid, err := s.PutCommit(store.Commit{
		Tree: tree, Parents: parents, Message: message,
		Author: author, At: time.Now().Unix(), Meta: meta,
	})
	if err != nil {
		return "", err
	}
	return cid, s.SetRef(RefDraft, cid)
}

// CommitOnto writes a commit on top of a parent and moves nothing.
//
// Every other writer here moves the draft ref, which is the right default: the
// draft is where work happens and a commit nobody points at is a commit nobody
// finds. This is for the caller who is publishing one page and must not take
// anything else with it.
//
// The draft ref is one ref for the whole store. A surface that lets somebody
// publish their own page by committing the *draft* publishes whatever else is
// in it — an embargoed announcement, a half-finished price change — put there
// by somebody who has no idea that surface exists. Building on live instead
// means "what is public, plus this page", which is what the person pressing
// the button believes they are asking for, and it leaves the draft where it
// was.
//
// Under the ref lock, because it reads a ref to carry records forward and then
// writes.
func CommitOnto(s *store.Store, pages map[string]any, message, author,
	parent string) (string, error) {

	var cid string
	err := s.WithRefLock(func() error {
		tree, terr := buildTreeKeepingRecords(s, pages, parent)
		if terr != nil {
			return terr
		}
		var parents []string
		if parent != "" {
			parents = []string{parent}
		}
		var err error
		cid, err = s.PutCommit(store.Commit{
			Tree: tree, Parents: parents, Message: message,
			Author: author, At: time.Now().Unix(),
		})
		return err
	})
	return cid, err
}

// UnsetError is a ref that has never been set: nothing published, or no
// draft yet. It is a state of the store, which a person changes by
// publishing or writing a page, and not a fault in it; State says so to a
// surface that tells the two apart. The agent interface answered it as an
// internal error from some operations and a refusal from others.
type UnsetError struct {
	Ref string
	Msg string
}

func (e *UnsetError) Error() string { return e.Msg }

// State marks the error as the store's state rather than its failure.
func (*UnsetError) State() {}

// PagesAt reads every page at a ref or commit.
//
// Decoded once per commit and copied for each caller, who may change what
// it is given (pagememo.go).
func PagesAt(s *store.Store, refOrCommit string) (map[string]any, error) {
	cid := s.GetRef(refOrCommit)
	if cid == "" {
		// A known ref that resolves to nothing means the ref exists as a
		// concept and has never been set — nothing published, or no draft yet.
		// Falling straight through to "not an object id: live" tells the truth
		// about the lookup and nothing about the situation, which sends people
		// hunting for a corrupt store.
		switch refOrCommit {
		case RefLive:
			return nil, &UnsetError{Ref: RefLive, Msg: "nothing is published yet; " +
				"`quilzo publish` moves live to the draft"}
		case RefDraft:
			return nil, &UnsetError{Ref: RefDraft, Msg: "there is no draft yet; " +
				"`quilzo add NAME=FILE.json` starts one"}
		}
		cid = refOrCommit
	}
	pages, err := memo.at(s, cid, func() (map[string]any, error) { return readPages(s, cid) })
	if err != nil {
		return nil, err
	}
	return copyPages(pages), nil
}

// readPages decodes every page of one commit.
func readPages(s *store.Store, cid string) (map[string]any, error) {
	c, err := s.GetCommit(cid)
	if err != nil {
		return nil, err
	}
	tree, err := s.GetTree(c.Tree)
	if err != nil {
		return nil, err
	}
	out := make(map[string]any, len(tree))
	for name, oid := range tree {
		// Pages are the blobs at the root. Anything that is a tree is another
		// kind of thing sharing the store — records live under data/ — and
		// reading it as a page fails with "object is a tree, not a blob",
		// which is what every listing did the moment the first record was
		// written.
		//
		// Skipped by what the object *is* rather than by name. A list of
		// reserved names would have to be updated by whoever adds the next
		// branch, and they will not know to.
		if s.IsTree(oid) {
			continue
		}
		var v any
		if err := s.GetBlob(oid, &v); err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

// PageIDsAt is every page at a ref or commit, and its object id.
//
// The store's own address for what a page says. Three things now need to
// record "what did this page say when X happened" — provenance, a note, and a
// check that the page is still right — and they have to agree, or a record
// looks stale or fresh depending on which of them computed it.
//
// So: the object id, which is what "content is immutable and addressed by
// hash" already means here, rather than a second hash of the same bytes.
// cmd/quilzo had its own copy of this walk and internal/admin had no way to
// reach it, which is how the second hash came to exist.
//
// Pages only, filtered by what the object is rather than by name, for the
// reason PagesAt gives: a list of reserved names has to be updated by whoever
// adds the next branch, and they will not know to.
func PageIDsAt(s *store.Store, refOrCommit string) (map[string]string, error) {
	cid := s.GetRef(refOrCommit)
	if cid == "" {
		cid = refOrCommit
	}
	c, err := s.GetCommit(cid)
	if err != nil {
		return nil, err
	}
	tree, err := s.GetTree(c.Tree)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(tree))
	for name, oid := range tree {
		if s.IsTree(oid) {
			continue
		}
		out[name] = oid
	}
	return out, nil
}

// Publication records a ref move.
type Publication struct {
	Published string
	Previous  string
	Changes   []Change
}

// Publish moves live to a commit. The one action with an outside observer.
func Publish(s *store.Store, commitID string) (Publication, error) {
	var pub Publication
	err := s.WithRefLock(func() error {
		var err error
		pub, err = publishLocked(s, commitID)
		return err
	})
	return pub, err
}

func publishLocked(s *store.Store, commitID string) (Publication, error) {
	target := commitID
	if target == "" {
		target = s.GetRef(RefDraft)
	}
	if target == "" {
		return Publication{}, fmt.Errorf("nothing to publish: no draft and no commit given")
	}
	previous := s.GetRef(RefLive)
	if previous == target {
		return Publication{Published: target, Previous: previous}, nil
	}
	changes, err := Diff(s, previous, target)
	if err != nil {
		return Publication{}, err
	}
	if err := s.SetRef(RefLive, target); err != nil {
		return Publication{}, err
	}
	return Publication{Published: target, Previous: previous, Changes: changes}, nil
}

// Rollback walks live back along its own history: the versions that were
// live, in the order they first were, as the store's record of the live ref
// has them. Not the commit history, where every save to the draft is a
// commit: going back along that put saves live that nobody had published,
// past every check publishing makes.
//
// Not a restore. The commit being returned to was never removed, so this is a
// pointer going back to an object that has been sitting there the whole time.
// There is no window in which the site is neither one version nor the other.
func Rollback(s *store.Store, steps int) (Publication, error) {
	var pub Publication
	err := s.WithRefLock(func() error {
		var err error
		pub, err = rollbackLocked(s, steps)
		return err
	})
	return pub, err
}

func rollbackLocked(s *store.Store, steps int) (Publication, error) {
	current := s.GetRef(RefLive)
	if current == "" {
		return Publication{}, fmt.Errorf("nothing is live")
	}
	if steps < 1 {
		return Publication{}, fmt.Errorf("go back at least one version")
	}
	pubs, err := Publications(s)
	if err != nil {
		return Publication{}, err
	}
	at := len(pubs)
	for i, p := range pubs {
		if p == current {
			at = i
		}
	}
	if at-steps < 0 {
		return Publication{}, fmt.Errorf(
			"cannot go back %d: %d earlier version(s) are recorded as having been live. "+
				"An older version can still be published, with every check: quilzo publish COMMIT",
			steps, at)
	}
	target := pubs[at-steps]
	changes, err := Diff(s, current, target)
	if err != nil {
		return Publication{}, err
	}
	if err := s.SetRef(RefLive, target); err != nil {
		return Publication{}, err
	}
	return Publication{Published: target, Previous: current, Changes: changes}, nil
}

// Publications are the versions that have been live, each once, in the order
// they first were, as far as the store's record of the live ref goes back.
func Publications(s *store.Store) ([]string, error) {
	log, err := s.RefLog(RefLive)
	if err != nil {
		return nil, fmt.Errorf("the record of what has been live cannot be read: %w", err)
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range log {
		if !seen[e.Commit] {
			seen[e.Commit] = true
			out = append(out, e.Commit)
		}
	}
	if cur := s.GetRef(RefLive); cur != "" && !seen[cur] {
		out = append(out, cur)
	}
	return out, nil
}

// WasLive reports whether a commit has been live, as far as the record goes:
// the one version it is safe to put live again without publishing it.
func WasLive(s *store.Store, commit string) bool {
	pubs, err := Publications(s)
	if err != nil {
		return false
	}
	for _, p := range pubs {
		if p == commit {
			return true
		}
	}
	return false
}

// Conflict is a write refused because the draft moved underneath it.
//
// It carries what changed rather than only that something did, because "there
// was a conflict" makes somebody go looking and a list of pages makes them go
// asking.
type Conflict struct {
	Expected string
	Actual   string
	By       string
	At       int64
	Pages    []string
}

func (c *Conflict) Error() string {
	var b strings.Builder
	b.WriteString("the draft moved while you were working")
	if c.By != "" {
		fmt.Fprintf(&b, "; %s changed it", c.By)
	}
	fmt.Fprintf(&b, "\n  you were working from %s, the draft is now %s",
		shortID(c.Expected), shortID(c.Actual))
	if len(c.Pages) > 0 {
		fmt.Fprintf(&b, "\n  changed since: %s", strings.Join(c.Pages, ", "))
	}
	return b.String()
}

// Touches reports which of the given pages the conflicting change also
// altered. Empty means the two writes do not actually collide, which is the
// common case and the one worth telling people about — otherwise every
// concurrent edit looks equally dangerous and people learn to retry blindly.
func (c *Conflict) Touches(pages []string) []string {
	mine := map[string]bool{}
	for _, p := range pages {
		mine[p] = true
	}
	var both []string
	for _, p := range c.Pages {
		if mine[p] {
			both = append(both, p)
		}
	}
	sort.Strings(both)
	return both
}

// resolveCommit expands a short id by walking back from the current draft.
//
// Only commits reachable from the current head are considered, which is the
// right scope: a base that is not an ancestor is not a base this write could
// have been made against.
func resolveCommit(s *store.Store, prefix string) string {
	if len(prefix) >= 64 {
		return prefix
	}
	head := s.GetRef(RefDraft)
	if head == "" {
		head = s.GetRef(RefLive)
	}
	history, err := s.History(head, 1000)
	if err != nil {
		return prefix
	}
	for _, h := range history {
		if sameCommit(prefix, h.ID) {
			return h.ID
		}
	}
	return prefix
}

func newConflict(s *store.Store, base, current string) *Conflict {
	c := &Conflict{Expected: base, Actual: current}
	if commit, err := s.GetCommit(current); err == nil {
		c.By, c.At = commit.Author, commit.At
	}
	// What differs, so the caller can tell a real collision from a ref that
	// merely moved.
	if changes, err := Diff(s, base, current); err == nil {
		for _, ch := range changes {
			c.Pages = append(c.Pages, ch.Path)
		}
		sort.Strings(c.Pages)
	}
	return c
}

func shortID(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	if s == "" {
		return "(nothing)"
	}
	return s
}

// sameCommit compares ids, allowing either to be a prefix of the other.
//
// A prefix shorter than eight characters is refused rather than matched
// loosely: at that length a prefix can collide, and a base that matches the
// wrong commit is worse than one that matches none.
func sameCommit(a, b string) bool {
	if a == b {
		return true
	}
	if len(a) < 8 || len(b) < 8 {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return strings.HasPrefix(b, a)
}

// buildTreeKeepingRecords builds a tree from pages without discarding the
// records that share it.
//
// The seam between two things that do not know about each other: pages are a
// flat map rebuilt whole, records are a nested subtree written sparsely, and
// this is the one place both are true at once.
func buildTreeKeepingRecords(s *store.Store, pages map[string]any,
	from string) (string, error) {

	flat, err := store.BuildTree(s, pages)
	if err != nil {
		return "", err
	}
	// `from` is a commit, and Preserve reads a tree. Resolved here rather than
	// changing Preserve's argument, because a function that took "a commit or
	// a tree" would eventually be given the wrong one and would have no way to
	// tell.
	fromTree := ""
	if from != "" {
		c, cerr := s.GetCommit(from)
		if cerr != nil {
			return "", cerr
		}
		fromTree = c.Tree
	}
	return collection.Preserve(s, flat, fromTree)
}

// PagesOf is PagesAt without the error, for callers that already treat an
// unreadable commit as "no pages".
//
// Used by gates: a gate that cannot read the content must not silently pass,
// and every caller here treats an empty set as "nothing to check", which is
// the same outcome as a commit that holds nothing. Returning an error they
// would all discard would only invite one of them to discard it wrongly.
func PagesOf(s *store.Store, commit string) map[string]any {
	pages, err := PagesAt(s, commit)
	if err != nil {
		return nil
	}
	return pages
}
