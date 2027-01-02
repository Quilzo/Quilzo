// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package store holds content that cannot be edited, only added to.
//
// Every CMS breach worth reading about has the same shape. WordPress's wp2shell
// chained a REST batch-route confusion with SQL injection to reach an admin
// account and then uploaded a plugin, achieving pre-auth remote code execution
// on a stock install with no plugins present. Drupal's 2026 disclosure was SQL
// injection in the database abstraction layer itself.
//
// Both chains need the same two links: a query the attacker can influence, and
// somewhere that writing data means writing something which later executes.
// This package removes the first. Package tmpl removes the second.
//
// # The model
//
// It is git's, applied to content rather than files. Three immutable object
// kinds, each addressed by the SHA-256 of its own bytes:
//
//	blob    a piece of content
//	tree    a named mapping from path segment to object id
//	commit  a tree, its parents, and who did it and why
//
// Nothing is ever modified. Editing a page writes a new blob, a new tree
// pointing at it, and a new commit; the old objects are still there and still
// exactly what they were. There is no UPDATE and no DELETE, so there is no
// statement for an injection to alter, and reading is a file open on a path
// derived from a hash.
//
// # Why this rather than a database
//
// Publishing becomes moving a pointer: atomic, and instantly reversible. That
// matters more than it sounds. Rolling back a conventional CMS is frightening
// because the previous state was overwritten and has to be reconstructed from a
// backup taken at some other moment. Here the previous state was never touched,
// so rollback is a pointer moving back and cannot half-complete.
//
// It also gives an assistant somewhere safe to work. An agent proposing a
// change produces a commit nobody is serving; reviewing it is a diff, and
// rejecting it costs a pointer that never moved.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/vault"
)

// MaxPathSegments bounds how deep a tree entry may be nested.
//
// Five is what the record layout needs — data/<collection>/<aa>/<bb>/<id> — and
// eight leaves room without letting a caller choose the depth of the tree the
// reader has to walk.
const MaxPathSegments = 8

const (
	KindBlob   = "blob"
	KindTree   = "tree"
	KindCommit = "commit"
)

var (
	// An object id becomes part of a filesystem path, so it is validated at the
	// boundary rather than trusted from every caller.
	reID = lazyre.New(`^[0-9a-f]{64}$`)
	// Names in a tree. Deliberately narrow: no traversal, no leading dot, and a
	// single optional slash.
	//
	// The slash exists for one reason — a site in more than one language stores
	// its French pages as fr/about — and it is bounded to one because that is
	// all that use needs. Each half must independently satisfy the same rule as
	// a bare name, so ".." cannot appear on either side, an empty half is
	// refused, and no name can begin or end with a separator. A tree name never
	// becomes a filesystem path (objects are filed under their hash), so what
	// this protects is the URL and the tree's own structure.
	// One segment. Paths are split on the separator and each part checked
	// against this, so the pattern no longer has to describe the separator —
	// which is what let "a/../b" through a pattern that tried to.
	reSegment = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// Commit records a tree and how it came to be.
type Commit struct {
	Tree    string            `json:"tree"`
	Parents []string          `json:"parents"`
	Message string            `json:"message"`
	Author  string            `json:"author"`
	At      int64             `json:"at"`
	Meta    map[string]string `json:"meta,omitempty"`
}

// Store is an append-only object store on a plain filesystem.
type Store struct {
	mu      sync.Mutex
	root    string
	objects string
	refs    string
	// keys encrypts objects at rest when it is set. Nil means plaintext, which
	// is the default: a store that silently encrypted with a key generated on
	// first run would be a store whose contents are lost when that key is.
	keys *vault.Keyring
	// durability chooses fsync-per-object or fsync-per-commit.
	durability Durability
	// pending holds object files written but not yet flushed.
	pending  map[string]bool
	flushing sync.Mutex
	// turns is who is waiting to save (together.go).
	turns turns
	// base, moved and from are of the Store a turn is given: the one it
	// writes to, where each ref has been moved in this group, oldest first,
	// and where it was before.
	base  *Store
	moved map[string][]string
	from  map[string]string
	// unread is why a ref was not read in this turn, and then nothing of the
	// group is kept: what was made was made without knowing what is there.
	unread error
}

// WithKeys turns on encryption at rest.
//
// Set after Open rather than as an option to it, because supplying the key is
// the operator's decision and the failure to supply one has to be visible at
// the point of that decision rather than swallowed by a constructor.
func (s *Store) WithKeys(kr *vault.Keyring) *Store {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = kr
	return s
}

// Encrypted reports whether this store is writing sealed objects.
func (s *Store) Encrypted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.keys != nil
}

// ObjectID is the address of an object, which is a fact about its bytes.
//
// The kind is folded into the hash so a blob and a tree with identical bytes get
// different ids. Without that, content an attacker controls could be crafted to
// also parse as a tree and have one object stand in for the other — the same
// domain-separation reasoning that puts a prefix byte on Merkle leaves.
func ObjectID(kind string, payload []byte) string {
	h := sha256.New()
	h.Write([]byte(kind))
	h.Write([]byte{0})
	h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))
}

// canonical produces bytes for a value that are stable across runs and machines.
// Go's encoding/json already sorts map keys, which is what makes identical
// content land on an identical id and deduplicate.
func canonical(v any) ([]byte, error) {
	return json.Marshal(v)
}

// Open creates or reuses a store rooted at dir.
func Open(dir string) (*Store, error) {
	s := &Store{
		root:    dir,
		objects: filepath.Join(dir, "objects"),
		refs:    filepath.Join(dir, "refs"),
	}
	for _, d := range []string{s.objects, s.refs} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, fmt.Errorf("cannot create %s: %w", d, err)
		}
	}
	return s, nil
}

func (s *Store) Root() string { return s.root }

func (s *Store) pathFor(oid string) (string, error) {
	if !reID.MatchString(oid) {
		return "", fmt.Errorf("not an object id: %q", oid)
	}
	return filepath.Join(s.objects, oid[:2], oid[2:]), nil
}

// Has reports whether an object is stored.
func (s *Store) Has(oid string) bool {
	p, err := s.pathFor(oid)
	if err != nil {
		return false
	}
	_, err = os.Stat(p)
	return err == nil
}

// writeAtomic writes through a temporary file and renames.
//
// A reader must never observe a half-written object. Renaming within a directory
// is atomic, so either the whole object is there or none of it is.
func writeAtomic(path string, body []byte, perm os.FileMode, sync bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op once the rename succeeds

	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	if sync {
		if err := syncFile(f); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		return err
	}
	if err := atomicfile.Replace(tmp, path); err != nil || !sync {
		return err
	}
	// The name is in the folder, and is not on the disk until that is. Where
	// a folder cannot be flushed (Windows) there is nothing to do about it.
	if d, err := atomicfile.Open(filepath.Dir(path)); err == nil {
		_ = syncFile(d)
		_ = d.Close()
	}
	return nil
}

// settled is how long a system takes to put what it was given on the disk
// when nobody asks it to: half a minute, and a few seconds more.
const settled = time.Minute

func (s *Store) write(kind string, payload []byte) (string, error) {
	if s.base != nil {
		// What waits to be flushed is one list, whoever wrote it.
		return s.base.write(kind, payload)
	}
	oid := ObjectID(kind, payload)
	path, err := s.pathFor(oid)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	body := append(append([]byte(kind), 0), payload...)
	if info, err := os.Stat(path); err == nil && info.Size() >= int64(len(body)) {
		// Already stored, with identical bytes, sealed or not. Rewriting
		// would be pointless and opens a window where the object is absent.
		//
		// A shorter one is what a power cut left of a save that was never
		// finished, and is written again: taken for the object, it made
		// every later save of the same words a page nobody could read.
		//
		// And one written a moment ago may be on no disk yet, when a save
		// that stopped wrote it or another process did. Nobody else flushes
		// it, so it waits with this commit's own.
		if flushesLater && time.Since(info.ModTime()) < settled {
			if s.pending == nil {
				s.pending = map[string]bool{}
			}
			s.pending[path] = true
		}
		return oid, nil
	}

	// Encryption sits here, at the one place objects reach the disk. Putting it
	// anywhere else would mean finding every writer, and the next writer added
	// would not know to look.
	//
	// The object id is deliberately computed above, from the plaintext. The
	// name is load-bearing everywhere else in this system — deduplication key,
	// ETag, what a content type binds to, what an approval signs — so it stays
	// the hash of the content and the file holds the sealed form.
	if s.keys != nil {
		sealed, err := s.keys.Seal(body, []byte(oid))
		if err != nil {
			return "", fmt.Errorf("cannot encrypt %s: %w", kind, err)
		}
		if body, err = vault.Marshal(sealed); err != nil {
			return "", err
		}
	}

	// Objects are deferred by default: immutable, named by their own hash, and
	// unreachable until a ref points at them, so an unflushed one is garbage
	// rather than corruption.
	now := s.durability == SyncEach || !flushesLater
	if err := writeAtomic(path, body, 0o400, now); err != nil {
		return "", fmt.Errorf("cannot store %s: %w", kind, err)
	}
	if !now {
		// Recorded inline rather than through a helper, because write already
		// holds the mutex and a Go mutex is not reentrant. Calling a locking
		// helper from here deadlocked on the very first object written, which
		// is about as quiet as a failure gets: no error, no panic, just a
		// process that stops.
		if s.pending == nil {
			s.pending = map[string]bool{}
		}
		s.pending[path] = true
	}
	return oid, nil
}

// PutBlob stores a piece of content.
func (s *Store) PutBlob(v any) (string, error) {
	payload, err := canonical(v)
	if err != nil {
		return "", fmt.Errorf("content is not serialisable: %w", err)
	}
	return s.write(KindBlob, payload)
}

// CheckTreeEntries validates the names and ids in a tree.
//
// Factored out of PutTree so PutRaw enforces the same rules. PutRaw checks
// that the bytes hash to the id it was asked for and nothing else, and for a
// tree that is not enough: a peer chooses both the bytes and the name, so
// `ObjectID(kind, payload) == want` is satisfied by any tree it likes,
// including one whose keys are `../../../../tmp/pwned`. GetTree is a bare
// unmarshal, and everything downstream -- the exporter above all -- treats
// those keys as page names and joins them onto a path.
//
// So the invariant every consumer already assumes is enforced at the boundary
// where objects enter the store, rather than at each of the places that later
// trusts it.
func CheckTreeEntries(entries map[string]string) error {
	for name, oid := range entries {
		if err := checkTreeEntry(name, oid); err != nil {
			return err
		}
	}
	return nil
}

// ValidPath reports whether name is a path the store can hold: at most
// MaxPathSegments segments joined by "/", each of letters, digits, dot,
// dash and underscore, starting with a letter or digit, at most 64 bytes.
//
// It is the one page-name rule. An experiment, a personalisation rule, a
// feature package and the assistant each had their own, and each refused
// pages the store holds: `quilzo add About_Us=…` worked and `quilzo
// experiment add x --page About_Us` said it was not a page name. A surface
// that needs less than every path (no folders, a shorter name) asks this
// and then its own question, so no surface can accept what the store
// refuses or refuse what it holds for want of a character.
func ValidPath(name string) bool { return CheckPath(name) == nil }

// CheckPath is ValidPath with the reason: the sentence the store refuses a
// path with when it is written, for a surface to say before anything is.
//
// The rule was only met at the commit, so a surface that had not asked
// first passed the refusal on as its own failure: the content API answered
// 500 "the write failed" for Ürün and "a b", which a client retries, and the
// editor's Save a bare 500 page for an address it had offered to edit.
func CheckPath(name string) error {
	segs := strings.Split(name, "/")
	// Bounded, not unbounded. The old rule allowed at most one slash, which
	// was a real limit and not an accident; nesting needs five levels
	// (data/<collection>/<aa>/<bb>/<id>) and nothing needs more. Relaxing a
	// bound to what the design requires is different from removing it, and an
	// unbounded path is a tree an attacker chooses the depth of.
	if len(segs) > MaxPathSegments {
		return fmt.Errorf("%q has %d segments and the limit is %d",
			name, len(segs), MaxPathSegments)
	}
	for _, seg := range segs {
		if !reSegment.MatchString(seg) {
			// A name with no slash is its own one segment, and was said twice.
			which := "it"
			if len(segs) > 1 {
				which = strconv.Quote(seg)
			}
			return fmt.Errorf(
				"%q is not a usable path: %s is not a segment of letters, "+
					"digits, dot, dash and underscore, starting with a "+
					"letter or digit, at most 64 characters", name, which)
		}
	}
	return nil
}

// RecordsRoot is the entry at the root of a site's tree that its records
// are kept under: data/<collection>/<aa>/<bb>/<id> (collection.Path).
const RecordsRoot = "data"

// ValidPageName reports whether a page may be called name (CheckPageName).
func ValidPageName(name string) bool { return CheckPageName(name) == nil }

// CheckPageName is CheckPath for a page: a path the store can hold, and one
// outside the tree the records are kept in. BuildTree refuses any other, so
// a surface that asks this first says so before anything is written.
//
// Pages and records share one root, and the root is read two ways. A page
// is one key of it, so tr/about is a single entry; a record is a path down
// trees nested from the data entry. GetNested flattens both into one map of
// paths, and the record reader takes every path under data/ as a record. So
// a page called data/users/ab/cd/<id> was that record: Get answered with the
// page's fields, the next save carried them forward as the record's
// (collection.Preserve), and what the record had said was gone. A page
// called data/users/anything was listed and counted as a user, in a sec_
// collection too, which no record writer may write. And a page called data
// took the place of the subtree every record hangs from: the save was
// refused with "is a blob, not a tree", or, on a store with no records yet,
// every record write after it was.
//
// By name, where reading pages asks what the object is (site.PagesAt): a
// page not yet written has no object to ask, and once written the two are
// one path. All of data/ rather than the paths a record can have, because
// the reader matches a collection by prefix, and a rule shaped like today's
// record path would stop holding the day that path changes.
func CheckPageName(name string) error {
	if err := CheckPath(name); err != nil {
		return err
	}
	if first, _, _ := strings.Cut(name, "/"); first == RecordsRoot {
		return fmt.Errorf("%q cannot be a page: %s/ is where the site's records "+
			"are kept, and a page there is read as one of them or hides them all; "+
			"give the page an address outside %s/", name, RecordsRoot, RecordsRoot)
	}
	return nil
}

// checkTreeEntry validates one name and the id it points at.
//
// A key may be a path of segments, each of which must still be a usable
// segment.
//
// Nesting is what makes a write proportional to the edit rather than to the
// store: a record at data/users/ab/cd/id is addressable without every page
// beside it being re-hashed to reach it. Every segment is validated
// individually, so allowing the separator has not allowed a traversal —
// "a/../b" fails on the ".." segment exactly as "a/.." did when it was one
// name.
func checkTreeEntry(name, oid string) error {
	if err := CheckPath(name); err != nil {
		return err
	}
	if !reID.MatchString(oid) {
		return fmt.Errorf("%q points at %q, which is not an object id", name, oid)
	}
	return nil
}

// PutTree stores a named mapping from path segment to object id.
func (s *Store) PutTree(entries map[string]string) (string, error) {
	if err := CheckTreeEntries(entries); err != nil {
		return "", err
	}
	payload, err := canonical(entries)
	if err != nil {
		return "", err
	}
	return s.write(KindTree, payload)
}

// PutCommit stores a commit.
func (s *Store) PutCommit(c Commit) (string, error) {
	if !reID.MatchString(c.Tree) {
		return "", fmt.Errorf("commit tree %q is not an object id", c.Tree)
	}
	for _, p := range c.Parents {
		if !reID.MatchString(p) {
			return "", fmt.Errorf("commit parent %q is not an object id", p)
		}
	}
	if c.Parents == nil {
		c.Parents = []string{}
	}
	payload, err := canonical(c)
	if err != nil {
		return "", err
	}
	return s.write(KindCommit, payload)
}

func (s *Store) read(oid, expect string) ([]byte, error) {
	kind, payload, err := s.open(oid)
	if err != nil {
		return nil, err
	}
	if kind != expect {
		return nil, fmt.Errorf("object %s is a %s, not a %s", oid, kind, expect)
	}
	// Verify the bytes still hash to the name they are filed under. Corruption
	// and tampering look identical from here, and both should stop a read rather
	// than return content that is not what was written.
	if ObjectID(kind, payload) != oid {
		return nil, fmt.Errorf(
			"object %s does not hash to its own id; the store has been corrupted "+
				"or altered", oid)
	}
	return payload, nil
}

// open is an object's kind and payload as its file holds them, unsealed,
// and not yet checked against its name: read does that, for whoever wants
// what the object says.
//
// Separate from read for the walk under GetNested, which needs to know only
// what each object is. Asking read, it checked the hash of every page and
// record in the store to learn that each was not a tree, and a record whose
// bytes had rotted stopped every listing of every collection, where it had
// been one row that its own reader refused.
func (s *Store) open(oid string) (string, []byte, error) {
	path, err := s.pathFor(oid)
	if err != nil {
		return "", nil, err
	}
	body, err := atomicfile.Read(path)
	if err != nil {
		return "", nil, fmt.Errorf("no object %s", oid)
	}

	// A store can be half converted: turning encryption on does not rewrite
	// what is already there, so both forms have to be readable and the reader
	// cannot be told which to expect.
	if vault.IsSealed(body) {
		if s.keys == nil {
			return "", nil, fmt.Errorf(
				"object %s is encrypted and no key was supplied. The content is "+
					"intact; without the key encryption key it cannot be read, "+
					"which is the point", oid)
		}
		sealed, err := vault.Unmarshal(body)
		if err != nil {
			return "", nil, fmt.Errorf("object %s is malformed: %w", oid, err)
		}
		if body, err = s.keys.Open(sealed, []byte(oid)); err != nil {
			return "", nil, fmt.Errorf("object %s: %w", oid, err)
		}
	}

	i := strings.IndexByte(string(body), 0)
	if i < 0 {
		return "", nil, fmt.Errorf("object %s is malformed", oid)
	}
	return string(body[:i]), body[i+1:], nil
}

// GetBlob reads content back into v.
func (s *Store) GetBlob(oid string, v any) error {
	payload, err := s.read(oid, KindBlob)
	if err != nil {
		return err
	}
	return json.Unmarshal(payload, v)
}

// GetTree reads a tree.
func (s *Store) GetTree(oid string) (map[string]string, error) {
	payload, err := s.read(oid, KindTree)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	if err := json.Unmarshal(payload, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetCommit reads a commit.
func (s *Store) GetCommit(oid string) (Commit, error) {
	payload, err := s.read(oid, KindCommit)
	if err != nil {
		return Commit{}, err
	}
	var c Commit
	if err := json.Unmarshal(payload, &c); err != nil {
		return Commit{}, err
	}
	return c, nil
}

func (s *Store) refPath(name string) (string, error) {
	if !reSegment.MatchString(name) {
		return "", fmt.Errorf("%q is not a usable ref name", name)
	}
	return filepath.Join(s.refs, name), nil
}

// SetRef points a ref at a commit. This is what publishing is.
func (s *Store) SetRef(name, oid string) error {
	if !reID.MatchString(oid) {
		return fmt.Errorf("%q is not an object id", oid)
	}
	if !s.Has(oid) {
		return fmt.Errorf("refusing to point %s at %s, which is not stored", name, oid)
	}
	if s.moved != nil {
		if _, err := s.refPath(name); err != nil {
			return err
		}
		if _, ok := s.from[name]; !ok {
			s.from[name] = s.base.GetRef(name)
		}
		s.moved[name] = append(s.moved[name], oid)
		return nil
	}
	return s.moveRef(name, []string{oid})
}

// moveRef points a ref at each of oids in turn, and at the last of them when
// it returns.
func (s *Store) moveRef(name string, oids []string) error {
	path, err := s.refPath(name)
	if err != nil {
		return err
	}
	// Everything this ref reaches is made durable first. Reverse the order and
	// a crash leaves a ref pointing at an object that is not there — a store
	// that verifies as broken rather than as incomplete.
	//
	// Outside the lock, because Flush takes it and a Go mutex is not
	// reentrant: calling it from inside deadlocked the process on the first
	// commit, which is a very quiet way for a store to stop working.
	if err := s.Flush(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	previous, err := s.readRef(name)
	if err != nil {
		return err
	}
	last := oids[len(oids)-1]
	if err := writeAtomic(path, []byte(last), 0o600, true); err != nil {
		return err
	}
	var moves []string
	at := previous
	for _, oid := range oids {
		if oid != at {
			moves = append(moves, oid)
		}
		at = oid
	}
	if len(moves) == 0 {
		return nil
	}
	if err := s.appendRefLog(name, previous, moves); err != nil {
		return fmt.Errorf("%s now points at %s and the record of it could not be written: %w",
			name, last[:12], err)
	}
	return nil
}

// The record of where each ref has pointed.
//
// A ref says where it points now and nothing about where it pointed before.
// "Go back to the previous version" was therefore worked out from the commit
// history, where every save to the draft is a commit too: going back one
// step from what was live landed on a save nobody had published, and putting
// it live that way skipped every check publishing makes. So each move is
// written down, one line per move, and going back means going back along
// this record.
//
// Written after the ref, so a crash between the two leaves a move the
// record does not know about, which fails closed: a version the record does
// not name is one nobody can go back to without publishing it. A store from
// before the record existed starts it, at its first move, with the commit
// the ref pointed at until then.

// RefEntry is one recorded move.
type RefEntry struct {
	Commit string
	At     time.Time
}

func (s *Store) refLogPath(name string) (string, error) {
	if !reSegment.MatchString(name) {
		return "", fmt.Errorf("%q is not a usable ref name", name)
	}
	return filepath.Join(s.root, "reflogs", name), nil
}

// appendRefLog records moves, oldest first. Held lock.
func (s *Store) appendRefLog(name, previous string, moves []string) error {
	path, err := s.refLogPath(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	var lines string
	if _, err := os.Stat(path); os.IsNotExist(err) && previous != "" && reID.MatchString(previous) {
		lines = previous + " 0\n"
	}
	if b, err := atomicfile.Read(path); err == nil && len(b) > 0 && b[len(b)-1] != '\n' {
		// A power cut left the last line without its end. What is added goes
		// on a line of its own, or this move would be unreadable too.
		lines = "\n"
	}
	now := time.Now().Unix()
	for _, oid := range moves {
		lines += fmt.Sprintf("%s %d\n", oid, now)
	}
	f, err := atomicfile.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(lines); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// RefLog is every commit a ref has pointed at since the store began keeping
// the record, oldest first. A ref that has not moved since then has none.
// An entry carried over from before the record has no time.
func (s *Store) RefLog(name string) ([]RefEntry, error) {
	path, err := s.refLogPath(name)
	if err != nil {
		return nil, err
	}
	b, err := atomicfile.Read(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []RefEntry
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 || !reID.MatchString(f[0]) {
			continue
		}
		e := RefEntry{Commit: f[0]}
		if sec, err := strconv.ParseInt(f[1], 10, 64); err == nil && sec > 0 {
			e.At = time.Unix(sec, 0).UTC()
		}
		out = append(out, e)
	}
	return out, nil
}

// GetRef returns what a ref points at, or "" if it does not exist.
//
// "" is also the answer for one that is there and could not be read, with the
// program out of open files for one, and a save on top of that would be a
// save on an empty site. So nothing moves a ref it cannot read (moveRef), and
// a turn that met one keeps nothing (runGroup).
func (s *Store) GetRef(name string) string {
	if at := s.moved[name]; len(at) > 0 {
		return at[len(at)-1]
	}
	at, err := s.readRef(name)
	if err != nil && s.moved != nil && s.unread == nil {
		s.unread = err
	}
	return at
}

// readRef is what a ref points at, "" for one that is not there, and an
// error for one that is and could not be read.
func (s *Store) readRef(name string) (string, error) {
	path, err := s.refPath(name)
	if err != nil {
		return "", nil // no ref can have the name, so none is there
	}
	body, err := atomicfile.Read(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("where %s points could not be read, so nothing was changed: %w", name, err)
	}
	at := strings.TrimSpace(string(body))
	if reID.MatchString(at) {
		return at, nil
	}
	// A disk that lost its power can leave the file with nothing in it, or
	// with zeros. Taken for a store with no pages, the next save began an
	// empty web app over everything there was. Where it pointed last is on
	// the record of its moves.
	if log, err := s.RefLog(name); err == nil {
		for i := len(log) - 1; i >= 0; i-- {
			if s.Has(log[i].Commit) {
				return log[i].Commit, nil
			}
		}
	}
	return at, nil
}

// History walks back along first parents.
func (s *Store) History(oid string, limit int) ([]struct {
	ID     string
	Commit Commit
}, error) {
	var out []struct {
		ID     string
		Commit Commit
	}
	seen := map[string]bool{}
	current := oid
	for current != "" && len(out) < limit {
		if seen[current] {
			break
		}
		seen[current] = true
		c, err := s.GetCommit(current)
		if err != nil {
			return out, err
		}
		out = append(out, struct {
			ID     string
			Commit Commit
		}{current, c})
		if len(c.Parents) > 0 {
			current = c.Parents[0]
		} else {
			current = ""
		}
	}
	return out, nil
}

// Verify re-hashes every object.
//
// The point of content addressing is that this check exists and is cheap. A
// conventional CMS cannot answer "has anything in here been altered outside the
// application" at all.
//
// # It did not work on an encrypted store
//
// This read each file, looked for the null byte separating the kind from the
// payload, and hashed what followed. On an encrypted store the file holds the
// sealed form — JSON, no null byte — so the first object it reached was
// reported malformed and the walk stopped:
//
//	object 4da978b9d015… is malformed
//
// So the one check this system is built around answered "corrupt" for every
// store that turned encryption on, which is the configuration where an
// operator most wants to ask it. Found by running it.
//
// A sealed object is now unsealed before it is hashed, which checks strictly
// more than the plaintext path does: that the object decrypts under a key the
// keyring holds, that its additional authenticated data is still its own
// object id — so a ciphertext moved to another object's filename is caught —
// and then that the plaintext hashes to that id.
//
// Both forms are handled, because turning encryption on does not rewrite what
// is already there and a half-converted directory is the ordinary state.
func (s *Store) Verify() (int, error) {
	checked := 0
	shards, err := os.ReadDir(s.objects)
	if err != nil {
		return 0, err
	}
	for _, shard := range shards {
		if !shard.IsDir() {
			continue
		}
		names, err := os.ReadDir(filepath.Join(s.objects, shard.Name()))
		if err != nil {
			return checked, err
		}
		for _, n := range names {
			if strings.HasPrefix(n.Name(), ".") {
				continue
			}
			oid := shard.Name() + n.Name()
			body, err := atomicfile.Read(filepath.Join(s.objects, shard.Name(), n.Name()))
			if err != nil {
				return checked, err
			}
			if err := CheckObject(oid, body, s.keys); err != nil {
				return checked, err
			}
			checked++
		}
	}
	return checked, nil
}

// CheckObject is Verify's check of one object, body as it is filed under
// oid: that it opens under keys where it is sealed, and hashes to oid.
//
// Apart from Verify for a backup, which holds a store's objects as files
// and has to say whether they would check once restored. It checked only
// that each file was the one it had read, so `backup create` said "backed
// up and checked", and `backup verify` that a backup "checks", of a store
// whose history `quilzo verify` and the restore of that very backup refused.
func CheckObject(oid string, body []byte, keys *vault.Keyring) error {
	if vault.IsSealed(body) {
		if keys == nil {
			return fmt.Errorf(
				"object %s is encrypted and no key is loaded, so it "+
					"cannot be checked; supply the keys this store "+
					"was sealed with", oid)
		}
		sealed, uerr := vault.Unmarshal(body)
		if uerr != nil {
			return fmt.Errorf("object %s is malformed: %w", oid, uerr)
		}
		// The object id as additional authenticated data, which is
		// what Seal used. A ciphertext moved to a different filename
		// fails here rather than later.
		var err error
		if body, err = keys.Open(sealed, []byte(oid)); err != nil {
			return fmt.Errorf("object %s: %w", oid, err)
		}
	}
	i := strings.IndexByte(string(body), 0)
	if i < 0 {
		return fmt.Errorf("object %s is malformed", oid)
	}
	if ObjectID(string(body[:i]), body[i+1:]) != oid {
		return fmt.Errorf("object %s does not match its contents", oid)
	}
	return nil
}

// BuildTree stores each page as a blob and gathers them into one tree.
//
// Every write of the page set builds its tree here, whichever surface sent
// it, so this is where a page name is held to CheckPageName. PutTree holds
// each key to CheckPath only, which a record's data entry has to pass. Every
// name is asked before any page is stored, so a refused set leaves nothing
// behind. A page already under data/ from before the rule is refused with
// the rest of its set: carried forward it goes on being read as a record,
// and moving it out of data/ is what lets the next save through.
func BuildTree(s *Store, pages map[string]any) (string, error) {
	entries := make(map[string]string, len(pages))
	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := CheckPageName(name); err != nil {
			return "", err
		}
	}
	for _, name := range names {
		oid, err := s.PutBlob(pages[name])
		if err != nil {
			return "", err
		}
		entries[name] = oid
	}
	return s.PutTree(entries)
}

// -- raw object access, for replication ---------------------------------------

// Kinds is every object kind a store holds.
//
// Enumerated so a replica can refuse an unknown one rather than write it. A
// peer offering an object of a kind this build has never heard of is either
// running a newer version or making something up, and storing it either way
// puts bytes in the store that nothing here can read or verify.
func Kinds() []string { return []string{KindBlob, KindTree, KindCommit} }

// GetRaw reads an object's kind and payload without interpreting either.
//
// For replication, which moves objects rather than content. The payload is the
// plaintext — an encrypted store holds the sealed form on disk, but the object
// id is the hash of the plaintext, so plaintext is what the id means and what a
// peer has to be given for the id to check out on the other side.
//
// That is a real disclosure decision and it is the right one: replication is
// between stores an operator has deliberately paired, and a peer that cannot
// read what it replicates cannot serve it either. Encryption at rest protects
// the disk, not the pairing.
func (s *Store) GetRaw(oid string) (string, []byte, error) {
	for _, kind := range Kinds() {
		payload, err := s.read(oid, kind)
		if err == nil {
			return kind, payload, nil
		}
		// A kind mismatch means "try the next one". Anything else — missing,
		// malformed, encrypted with no key, failing its own hash — is the real
		// answer and is returned rather than retried under another kind.
		if !strings.Contains(err.Error(), ", not a ") {
			return "", nil, err
		}
	}
	return "", nil, fmt.Errorf("no object %s", oid)
}

// PutRaw stores an object received from a peer, refusing anything that does not
// hash to the id it was asked for.
//
// This is the whole trust model of replication in one function. A peer is not
// trusted; it is checked. Nothing about the transport, the TLS certificate or
// the token matters to whether the object is right — the name is the hash, so
// the bytes either produce that name or they are not the object that was
// requested, and there is no third possibility.
//
// A peer that substitutes content therefore cannot substitute it undetectably;
// it can only fail to answer. Which is the property a merkle store gets for
// free and that every replication protocol built on mutable identifiers has to
// bolt on with signatures.
func (s *Store) PutRaw(want, kind string, payload []byte) error {
	known := false
	for _, k := range Kinds() {
		if k == kind {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf(
			"a peer offered %s as a %q, which is not an object kind this "+
				"build knows. Refused rather than stored: bytes nothing here "+
				"can read or verify are worse in the store than absent",
			want, kind)
	}
	if got := ObjectID(kind, payload); got != want {
		return fmt.Errorf(
			"a peer offered %s and sent bytes that hash to %s. The name is "+
				"the hash, so those are not that object", want, got)
	}
	// The hash check is not enough for a tree, and it is worth being precise
	// about why.
	//
	// It proves the bytes are the object that was asked for. It cannot prove
	// the object is well formed, because a peer chooses both the bytes and the
	// name it offers them under -- so ObjectID(kind, payload) == want is
	// satisfied by any tree the peer likes, including one whose keys are
	// "../../../../tmp/pwned". PutTree validates every segment; this path
	// parsed nothing.
	//
	// Downstream, GetTree is a bare unmarshal and every consumer treats those
	// keys as page names. `quilzo export` joins one onto an output directory
	// and writes it, which turned a poisoned tree from a peer into an
	// arbitrary file write with attacker-chosen contents. The exporter is
	// fixed separately; the invariant belongs here, at the boundary where
	// objects enter, rather than at each place that later assumes it.
	if kind == KindTree {
		var entries map[string]string
		if err := json.Unmarshal(payload, &entries); err != nil {
			return fmt.Errorf(
				"a peer offered %s as a tree and it does not parse: %w",
				want, err)
		}
		if err := CheckTreeEntries(entries); err != nil {
			return fmt.Errorf(
				"a peer offered %s as a tree and it names something that is "+
					"not a path in this store: %w", want, err)
		}
	}
	_, err := s.write(kind, payload)
	return err
}
