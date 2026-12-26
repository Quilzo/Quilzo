// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package side is the register's side store: the words and the files a
// record names by their hash, and the map from a pseudonym to the person it
// stands for, each kept where it can be erased.
//
// # Why there is a second store
//
// The register is an append-only store addressed by hash, and it cannot
// forget anything without breaking every hash above it. That is what makes
// it evidence, and it is why personal data does not go in it. A person is a
// pseudonym there, 128 random bits; free text, where a person's name ends
// up, is the digest of the words; a raw file is the digest of the file. The
// pseudonym, the words and the file are here, one file each, and erasing
// one deletes that file and nothing in the register, so every hash and
// every chain still checks after a person is erased.
//
// # Files
//
//	side/entries/AB/CDEF…       one entry: its media, size, which kinds hold it and since when, whom it is about
//	side/content/AB/CDEF…       what the entry holds: the words, or the file
//	side/erased/ABCDEF….json    what was erased, when and why, and the entry without whom it was about; nothing of what it held
//	side/subjects/ID            one person: the pseudonym, their name, what sort of account
//	side/subjects/names/XX      a bucket of the name index: the names that hash to XX, each with its pseudonym
//	side/subjects/erased/ID.json  an erased person: when and why; nothing of who they were
//	side/.lock                  held while anything here changes
//
// An entry's name is the SHA-256 of what it holds, and reading one checks
// the hash, so a file changed beside the store is refused where it is read.
// What an entry holds is a file of its own, apart from what is known about
// it, so a listing, a retention sweep or a screen reads the small file and
// never the large one: a raw evidence file can be 64 MB, and was read whole
// to list it.
// On an encrypted store each file is sealed with the store's own keyring,
// bound to its name, so nothing here is in the clear either. A tombstone is
// in the clear on every store: it says only that something under a name
// was erased, and when, which is what a screen shows in its place.
package side

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Sealer seals and opens a file kept beside the store, under the store's
// keyring when it has one. *store.Store is one.
type Sealer interface {
	Seal(payload, aad []byte) ([]byte, error)
	Unseal(body, aad []byte) ([]byte, error)
}

// Store is the side store in one directory.
type Store struct {
	dir  string
	seal Sealer
	// Now is the clock, for tests. Nil is the system's.
	Now func() time.Time
}

// Open is the side store in dir, sealed by seal. Nothing is created until
// something is written.
func Open(dir string, seal Sealer) *Store { return &Store{dir: dir, seal: seal} }

// Dir is where the side store keeps its files.
func (s *Store) Dir() string { return s.dir }

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

var (
	// ErrNotHeld is a digest nothing was ever put under here, or not on
	// this instance: the words may be kept by another, or were never kept.
	ErrNotHeld = errors.New("the side store holds nothing under that digest")
	// ErrMismatch is an entry that does not hold what its name says.
	ErrMismatch = errors.New("the side entry does not match its digest")
	// ErrNoSubject is a pseudonym the map has never named.
	ErrNoSubject = errors.New("the subject map names nobody by that pseudonym")
	// ErrSubjectErased is an entry about a person who was erased, which is
	// not kept: their erasure is of everything about them, then and after.
	ErrSubjectErased = errors.New("the person it is about was erased, and nothing more about them is kept")

	reHex       = lazyre.New(`^[0-9a-f]{64}$`)
	rePseudonym = lazyre.New(`^[0-9a-f]{32}$`)
)

// The bases an entry is erased on by the side store itself. A person's
// erasure gives its own (the Erasure record's basis).
const (
	// BasisRetention is an entry every kind holding it had kept for as
	// long as it declares.
	BasisRetention = "retention"
	// BasisSubject is an entry about a person who was erased.
	BasisSubject = "subject"
)

// Erased is what was under a name before it was erased: when, and on what
// basis. It is an error, so a reader of an erased entry is told so in
// place of the entry.
type Erased struct {
	At    time.Time `json:"at"`
	Basis string    `json:"basis"`
	// Entry is what was known about the entry, without whom it was about:
	// its media, size, and which kinds held it since when, so a screen and
	// a check can still say what was erased. Nil for a person's own
	// tombstone.
	Entry *Entry `json:"entry,omitempty"`
}

func (e *Erased) Error() string {
	return fmt.Sprintf("erased on %s (%s)", e.At.Format("2 January 2006"), e.Basis)
}

// Entry is what the side store knows about one entry, without what it
// holds.
type Entry struct {
	// Digest is the entry's name: "sha256:" and 64 hexadecimal characters.
	Digest string `json:"digest"`
	// Media is "text" for words a person wrote, or the media type of a file.
	Media string `json:"media"`
	Size  int64  `json:"size"`
	// First is when the entry was first put, in seconds since 1970. It is
	// kept across an erasure, so what is put again after its bytes went is
	// the same entry it was: a raw file sent again was received when it was
	// first received.
	First int64 `json:"first"`
	// Kinds is each kind whose records hold the entry, with the last time a
	// record of it was put, in seconds since 1970: what retention is
	// counted from.
	Kinds map[string]int64 `json:"kinds"`
	// Subjects are the pseudonyms of the people the entry is about, erased
	// with them.
	Subjects []string `json:"subjects,omitempty"`
}

// Person is one entry of the subject map: who a pseudonym stands for.
type Person struct {
	Pseudonym string `json:"pseudonym"`
	// Name is how the person is known to the systems that name them: their
	// account's principal, user principal name or address.
	Name string `json:"name"`
	// Type is what sort of person or account it is, as the register's
	// Subject records say.
	Type    string    `json:"type"`
	Created time.Time `json:"created"`
}

func (s *Store) entryPath(hexd string) string {
	return filepath.Join(s.dir, "entries", hexd[:2], hexd[2:])
}
func (s *Store) contentPath(hexd string) string {
	return filepath.Join(s.dir, "content", hexd[:2], hexd[2:])
}
func (s *Store) tombPath(hexd string) string { return filepath.Join(s.dir, "erased", hexd+".json") }
func (s *Store) personPath(id string) string { return filepath.Join(s.dir, "subjects", id) }
func (s *Store) personTomb(id string) string {
	return filepath.Join(s.dir, "subjects", "erased", id+".json")
}

// hexOf is a digest's hexadecimal part, or an error for anything that is
// not a digest: a digest is a file's name here, and a path is not one.
func hexOf(digest string) (string, error) {
	h, ok := strings.CutPrefix(digest, "sha256:")
	if !ok || !reHex.MatchString(h) {
		return "", fmt.Errorf("%q is not a digest: sha256: and 64 hexadecimal characters", clip(digest))
	}
	return h, nil
}

// clip is what a refusal quotes of a value it was given: one short line,
// cut on a character.
func clip(s string) string { return plaintext.Clip(s, 80, "…") }

// locked runs fn holding the side store's lock, which every change takes:
// two processes adding one entry, or enrolling one person, write one.
func (s *Store) locked(fn func() error) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Pathless(err)
	}
	unlock, err := atomicfile.Lock(filepath.Join(s.dir, ".lock"))
	if err != nil {
		return Pathless(err)
	}
	defer unlock()
	return Pathless(fn())
}

// write puts a sealed file in place, with only its owner able to read it.
func (s *Store) write(path string, payload, aad []byte) error {
	body, err := s.seal.Seal(payload, aad)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return Pathless(err)
	}
	return Pathless(atomicfile.Write(path, body, 0o600))
}

// read is a sealed file's payload.
func (s *Store) read(path string, aad []byte) ([]byte, error) {
	body, err := atomicfile.Read(path)
	if err != nil {
		return nil, Pathless(err)
	}
	return s.seal.Unseal(body, aad)
}

// EachSealed names every file the side store keeps sealed, with what each is
// bound to, to do, holding the store's lock throughout: what moves them all
// to a new key (quilzo vault rewrap) knows neither.
func (s *Store) EachSealed(do func(path string, aad []byte) error) error {
	if _, err := os.Stat(s.dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return s.locked(func() error {
		return filepath.WalkDir(s.dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(s.dir, path)
			if err != nil {
				return err
			}
			at := strings.Split(filepath.ToSlash(rel), "/")
			switch name := strings.Join(at[1:], ""); {
			case at[0] == "entries" && reHex.MatchString(name):
				return do(path, entryAAD(name))
			case at[0] == "content" && reHex.MatchString(name):
				return do(path, contentAAD(name))
			case at[0] == "subjects" && len(at) == 2 && rePseudonym.MatchString(name):
				return do(path, personAAD(name))
			case at[0] == "subjects" && len(at) == 3 && at[1] == "names":
				return do(path, bucketAAD(at[2]))
			}
			return nil
		})
	})
}

// Pathless is a file error without the file's path in it, which errors.Is
// still reads (fs.ErrNotExist, fs.ErrPermission). Where a store keeps its
// files is the host's to know: an error that reached a screen or the API
// as "open /srv/quilzo/…/raw/ab/cd…: permission denied" told every reader
// of it where the store is and how it is laid out.
//
// Only the part the operating system wrote changes: what the store said
// around it, such as which entry, stays, and errors.Is and errors.As read
// the error as they read the one it replaces.
func Pathless(err error) error {
	var pe *fs.PathError
	if !errors.As(err, &pe) {
		return err
	}
	plain := fmt.Sprintf("a kept file could not be %s: %v", pathOp(pe.Op), pe.Err)
	return &pathless{msg: strings.Replace(err.Error(), pe.Error(), plain, 1), err: err}
}

type pathless struct {
	msg string
	err error
}

func (p *pathless) Error() string { return p.msg }
func (p *pathless) Unwrap() error { return p.err }

func pathOp(op string) string {
	switch op {
	case "open", "read":
		return "read"
	case "stat", "lstat":
		return "looked at"
	case "remove", "unlinkat":
		return "removed"
	case "rename":
		return "replaced"
	default:
		return "used (" + op + ")"
	}
}

func entryAAD(hexd string) []byte   { return []byte("quilzo/side/entry/" + hexd) }
func contentAAD(hexd string) []byte { return []byte("quilzo/side/content/" + hexd) }
func personAAD(id string) []byte    { return []byte("quilzo/side/subject/" + id) }
func bucketAAD(b string) []byte     { return []byte("quilzo/side/names/" + b) }

// The name index: which pseudonym a name is, found without reading every
// person in the map.
//
// A connector names every account it reads, on every run, and a map read
// whole to find each one takes as long as the number of accounts squared,
// and stops at the first person's file that does not read. So a name is
// filed in one of 256 buckets by the first byte of a hash of it, and found
// by reading that bucket alone. A bucket is sealed as a person's file is,
// so the names in it are no more in the clear than the map's; its own name
// says one byte of a hash, which tells nobody whether a given person is in
// the map. A person's file is the authority: the index is checked against
// it, built again from the map when it is missing, and an erasure takes
// the person's name out of it with their file.

// nameKey is a name as the index compares it: the case of an ASCII letter
// passed over, and every other byte as it is, as the access policy
// compares an address with the one a provider signs somebody in by
// (sameBarCase in internal/admin).
//
// It folded case as Unicode folds it, and Unicode folds the Kelvin sign
// (U+212A) to a k and the long s (U+017F) to an s. An account whose name
// had one of them is a mailbox of its own, and the policy tells it apart;
// the map gave it the pseudonym of the person whose name had the letter, so
// it wrote the register as them, and erasing it by name erased them.
func nameKey(name string) string {
	b := []byte(strings.TrimSpace(name))
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// bucketOf is the bucket a name is filed in.
func bucketOf(name string) string {
	sum := sha256.Sum256([]byte("quilzo/side/name/v1\x00" + nameKey(name)))
	return hex.EncodeToString(sum[:1])
}

func (s *Store) namesDir() string           { return filepath.Join(s.dir, "subjects", "names") }
func (s *Store) bucketPath(b string) string { return filepath.Join(s.namesDir(), b) }

// bucket is one bucket of the index: each name's key and its pseudonym.
func (s *Store) bucket(b string) (map[string]string, error) {
	payload, err := s.read(s.bucketPath(b), bucketAAD(b))
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	if err := json.Unmarshal(payload, &m); err != nil {
		return nil, fmt.Errorf("the subject map's name index does not read: %w", err)
	}
	return m, nil
}

// file puts a name in the index, or takes it out with an empty pseudonym.
// It is called holding the lock.
func (s *Store) file(name, pseudonym string) error {
	b := bucketOf(name)
	m, err := s.bucket(b)
	if err != nil {
		return err
	}
	if pseudonym == "" {
		delete(m, nameKey(name))
	} else {
		m[nameKey(name)] = pseudonym
	}
	if len(m) == 0 {
		if err := os.Remove(s.bucketPath(b)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return s.write(s.bucketPath(b), payload, bucketAAD(b))
}

// indexed builds the name index from the map when it is missing and the
// map is not empty: a map written before the index was, or an index
// somebody deleted. It is called holding the lock, and a person whose file
// does not read is an error, because an index built without them would
// mint a second pseudonym for them.
func (s *Store) indexed() error {
	if _, err := os.Stat(s.namesDir()); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	people, err := s.Subjects()
	if err != nil || len(people) == 0 {
		return err
	}
	for _, p := range people {
		if err := s.file(p.Name, p.Pseudonym); err != nil {
			return err
		}
	}
	return nil
}

// Put keeps content under its digest, as held by a record of kind and about
// the people subjects names by pseudonym, and returns the digest. The same
// content put again is the same entry: the kind and the people are added
// to it, and the kind's time is moved on, which is what its retention is
// counted from.
//
// media is "text" for words a person wrote, or the media type of a file.
func (s *Store) Put(kind, media string, content []byte, subjects ...string) (string, error) {
	if strings.TrimSpace(kind) == "" {
		return "", fmt.Errorf("a side entry is held by a kind of record, and none was named")
	}
	for _, p := range subjects {
		if !rePseudonym.MatchString(p) {
			return "", fmt.Errorf("%q is not a pseudonym", clip(p))
		}
	}
	sum := sha256.Sum256(content)
	hexd := hex.EncodeToString(sum[:])
	digest := "sha256:" + hexd
	err := s.locked(func() error {
		// Under the lock an erasure takes, so an entry about a person is
		// either there for their erasure to find, or refused after it.
		for _, p := range subjects {
			if s.SubjectErased(p) != nil {
				return fmt.Errorf("%w: %s", ErrSubjectErased, p)
			}
		}
		now := s.now().Unix()
		e, err := s.entry(hexd)
		var erased *Erased
		switch {
		case err == nil:
		case errors.Is(err, ErrNotHeld), errors.As(err, &erased):
			// New, or put again after it was erased: somebody wrote the
			// same words, or sent the same file, a second time, and that
			// is new.
			e = Entry{Digest: digest, Media: media, Size: int64(len(content)), First: now, Kinds: map[string]int64{}}
			if erased != nil && erased.Entry != nil && erased.Entry.First > 0 {
				e.First = erased.Entry.First
			}
		default:
			return err
		}
		// What it holds first, then what is known about it: an entry is
		// never named without its bytes beside it. Bytes already here and
		// checked are not written again.
		if _, err := s.content(hexd, e.Size); err != nil {
			if err := s.write(s.contentPath(hexd), content, contentAAD(hexd)); err != nil {
				return err
			}
		}
		if e.Media == "" {
			e.Media = media
		}
		e.Kinds[kind] = now
		for _, p := range subjects {
			if !slices.Contains(e.Subjects, p) {
				e.Subjects = append(e.Subjects, p)
			}
		}
		sort.Strings(e.Subjects)
		payload, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if err := s.write(s.entryPath(hexd), payload, entryAAD(hexd)); err != nil {
			return err
		}
		if err := os.Remove(s.tombPath(hexd)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Pathless(err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return digest, nil
}

// Hold records that a kind's record names an entry already here, as Put
// does for one it is given the bytes of, so the entry is kept for as long
// as that kind keeps what it names, counted from now. An entry that is not
// here, or was erased, is not held: its bytes are needed to keep it again.
func (s *Store) Hold(digest, kind string) error {
	if strings.TrimSpace(kind) == "" {
		return fmt.Errorf("a side entry is held by a kind of record, and none was named")
	}
	hexd, err := hexOf(digest)
	if err != nil {
		return err
	}
	return s.locked(func() error {
		e, err := s.entry(hexd)
		if err != nil {
			return err
		}
		e.Kinds[kind] = s.now().Unix()
		payload, err := json.Marshal(e)
		if err != nil {
			return err
		}
		return s.write(s.entryPath(hexd), payload, entryAAD(hexd))
	})
}

// entry reads what is known about one entry, or says it was erased
// (*Erased) or never put here (ErrNotHeld).
func (s *Store) entry(hexd string) (Entry, error) {
	payload, err := s.read(s.entryPath(hexd), entryAAD(hexd))
	if errors.Is(err, fs.ErrNotExist) {
		if t, terr := s.tomb(s.tombPath(hexd)); terr == nil {
			return Entry{}, t
		}
		return Entry{}, ErrNotHeld
	}
	if err != nil {
		return Entry{}, fmt.Errorf("%w: %v", ErrMismatch, err)
	}
	var e Entry
	if err := json.Unmarshal(payload, &e); err != nil || e.Digest != "sha256:"+hexd {
		return Entry{}, fmt.Errorf("%w: it does not read as the entry it is filed as", ErrMismatch)
	}
	if e.Kinds == nil {
		e.Kinds = map[string]int64{}
	}
	return e, nil
}

// content is what an entry holds, checked against its name and its size.
func (s *Store) content(hexd string, size int64) ([]byte, error) {
	b, err := s.read(s.contentPath(hexd), contentAAD(hexd))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: what it holds is not here", ErrMismatch)
		}
		return nil, fmt.Errorf("%w: %v", ErrMismatch, err)
	}
	sum := sha256.Sum256(b)
	if hex.EncodeToString(sum[:]) != hexd || int64(len(b)) != size {
		return nil, ErrMismatch
	}
	return b, nil
}

func (s *Store) tomb(path string) (*Erased, error) {
	b, err := atomicfile.Read(path)
	if err != nil {
		return nil, err
	}
	var e Erased
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, err
	}
	return &e, nil
}

// Get is what is kept under a digest, checked against it. An entry that
// was erased answers *Erased, one never put here ErrNotHeld, and one that
// does not hold what its name says ErrMismatch.
func (s *Store) Get(digest string) ([]byte, error) {
	hexd, err := hexOf(digest)
	if err != nil {
		return nil, err
	}
	e, err := s.entry(hexd)
	if err != nil {
		return nil, err
	}
	return s.content(hexd, e.Size)
}

// Entry is what the side store knows about one entry, without what it
// holds; checked, as Get checks it.
func (s *Store) Entry(digest string) (Entry, error) {
	hexd, err := hexOf(digest)
	if err != nil {
		return Entry{}, err
	}
	return s.entry(hexd)
}

// Entries is every entry the side store holds, in the order of their
// digests. An entry that does not check is an error, not left out: a sweep
// that skipped what it could not read would keep it for ever.
func (s *Store) Entries() ([]Entry, error) {
	var out []Entry
	root := filepath.Join(s.dir, "entries")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && path == root {
			return fs.SkipDir
		}
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		hexd := filepath.Base(filepath.Dir(path)) + d.Name()
		if !reHex.MatchString(hexd) {
			return nil
		}
		e, err := s.entry(hexd)
		if err != nil {
			return fmt.Errorf("the side entry %s: %w", hexd, err)
		}
		out = append(out, e)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Digest < out[j].Digest })
	return out, Pathless(err)
}

// About is every entry about the person a pseudonym stands for.
func (s *Store) About(pseudonym string) ([]Entry, error) {
	all, err := s.Entries()
	if err != nil {
		return nil, err
	}
	var out []Entry
	for _, e := range all {
		if slices.Contains(e.Subjects, pseudonym) {
			out = append(out, e)
		}
	}
	return out, nil
}

// EraseEntries deletes each entry, leaving a tombstone that says when and
// on what basis. An entry already gone is not an error: erasing is what
// was asked, and it is so.
func (s *Store) EraseEntries(entries []Entry, basis string) error {
	return s.locked(func() error {
		for _, e := range entries {
			hexd, err := hexOf(e.Digest)
			if err != nil {
				return err
			}
			if err := s.erase(hexd, basis); err != nil {
				return err
			}
		}
		return nil
	})
}

// Erase deletes one entry, as EraseEntries does.
func (s *Store) Erase(digest, basis string) error {
	return s.EraseEntries([]Entry{{Digest: digest}}, basis)
}

func (s *Store) erase(hexd, basis string) error {
	var was *Entry
	if e, err := s.entry(hexd); err == nil {
		// What is known about it stays, without whom it was about.
		e.Subjects = nil
		was = &e
	}
	if err := s.tombstone(s.tombPath(hexd), basis, was); err != nil {
		return err
	}
	for _, path := range []string{s.contentPath(hexd), s.entryPath(hexd)} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Pathless(err)
		}
	}
	return nil
}

func (s *Store) tombstone(path, basis string, was *Entry) error {
	b, err := json.Marshal(Erased{At: s.now(), Basis: basis, Entry: was})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return atomicfile.Write(path, b, 0o600)
}

// Expire deletes every entry that each kind holding it has kept for as long
// as retain says it keeps its entries, and returns their digests. A kind
// retain gives no period keeps its entries until a person erases them, so
// an entry it shares is kept.
func (s *Store) Expire(retain func(kind string) time.Duration) ([]string, error) {
	var gone []string
	err := s.locked(func() error {
		all, err := s.Entries()
		if err != nil {
			return err
		}
		now := s.now()
		for _, e := range all {
			if !expired(e, retain, now) {
				continue
			}
			hexd, _ := hexOf(e.Digest)
			if err := s.erase(hexd, BasisRetention); err != nil {
				return err
			}
			gone = append(gone, e.Digest)
		}
		return nil
	})
	return gone, err
}

func expired(e Entry, retain func(string) time.Duration, now time.Time) bool {
	if len(e.Kinds) == 0 {
		return false
	}
	for kind, put := range e.Kinds {
		keep := retain(kind)
		if keep <= 0 || now.Before(time.Unix(put, 0).Add(keep)) {
			return false
		}
	}
	return true
}

// Enrol is the pseudonym of the person a name belongs to, minted the first
// time they are named. minted says it was new. Names are compared without
// regard to the case of their ASCII letters, and by every other character
// exactly (nameKey), as the access policy compares an address.
func (s *Store) Enrol(name, typ string) (pseudonym string, minted bool, err error) {
	name = strings.TrimSpace(name)
	if err := validName(name); err != nil {
		return "", false, err
	}
	err = s.locked(func() error {
		if found, ok, err := s.lookup(name); err != nil || ok {
			pseudonym = found
			return err
		}
		b := make([]byte, 16)
		if _, err := rand.Read(b); err != nil {
			return fmt.Errorf("no entropy for a pseudonym: %w", err)
		}
		pseudonym, minted = hex.EncodeToString(b), true
		payload, err := json.Marshal(Person{Pseudonym: pseudonym, Name: name, Type: typ, Created: s.now()})
		if err != nil {
			return err
		}
		if err := s.write(s.personPath(pseudonym), payload, personAAD(pseudonym)); err != nil {
			return err
		}
		return s.file(name, pseudonym)
	})
	return pseudonym, minted, err
}

// Adopt enrols a name under the pseudonym a map kept before this one gave
// it, so that the person keeps the pseudonym the records already name them
// by: moving the entries across changes no record. adopted says the map
// took it in now.
//
// A pseudonym erased already is not adopted: the person behind it asked to
// be forgotten, and an older file is not how they come back. A name the map
// holds under another pseudonym is still found by that one, and this one is
// kept beside it as the same person's, so that an erasure of either finds
// the other (Others). A pseudonym that already names somebody else is
// refused, changing nothing: one pseudonym is one person.
func (s *Store) Adopt(name, typ, pseudonym string) (adopted bool, err error) {
	name = strings.TrimSpace(name)
	if err := validName(name); err != nil {
		return false, err
	}
	if !rePseudonym.MatchString(pseudonym) {
		return false, fmt.Errorf("%q is not a pseudonym", clip(pseudonym))
	}
	err = s.locked(func() error {
		if _, err := os.Stat(s.personTomb(pseudonym)); err == nil {
			return nil
		}
		p, err := s.Who(pseudonym)
		switch {
		case err == nil && nameKey(p.Name) == nameKey(name):
			return nil
		case err == nil:
			return fmt.Errorf("the pseudonym %s names somebody else in the subject map, and is not given to a second person", pseudonym)
		case !errors.Is(err, ErrNoSubject):
			return err
		}
		payload, err := json.Marshal(Person{Pseudonym: pseudonym, Name: name, Type: typ, Created: s.now()})
		if err != nil {
			return err
		}
		if err := s.write(s.personPath(pseudonym), payload, personAAD(pseudonym)); err != nil {
			return err
		}
		adopted = true
		if _, found, err := s.lookup(name); err != nil || found {
			return err
		}
		return s.file(name, pseudonym)
	})
	return adopted, err
}

// Others is every other pseudonym the map holds for the person a pseudonym
// stands for: what two maps gave one person before they were one map. It
// reads the whole map, as only an erasure needs it.
func (s *Store) Others(pseudonym string) ([]string, error) {
	p, err := s.Who(pseudonym)
	if err != nil {
		return nil, err
	}
	people, err := s.Subjects()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, q := range people {
		if q.Pseudonym != pseudonym && nameKey(q.Name) == nameKey(p.Name) {
			out = append(out, q.Pseudonym)
		}
	}
	return out, nil
}

// validName refuses a name that is no name: empty, or on more than one
// line, or longer than any address.
func validName(name string) error {
	if name == "" {
		return fmt.Errorf("a person is enrolled under a name, and none was given")
	}
	if len(name) > 320 {
		return fmt.Errorf("a name of %d bytes is longer than any address", len(name))
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("a name is one line")
		}
	}
	return nil
}

// Lookup is the pseudonym of the person a name belongs to, if they are
// enrolled and not erased.
func (s *Store) Lookup(name string) (string, bool, error) {
	name = strings.TrimSpace(name)
	if _, err := os.Stat(s.namesDir()); errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Stat(filepath.Join(s.dir, "subjects")); errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		var found string
		var ok bool
		err := s.locked(func() error {
			var err error
			found, ok, err = s.lookup(name)
			return err
		})
		return found, ok, err
	}
	return s.lookup(name)
}

// lookup finds a name in its bucket of the index, building the index first
// when it is missing, and checks the person's own file says the same.
func (s *Store) lookup(name string) (string, bool, error) {
	if err := s.indexed(); err != nil {
		return "", false, err
	}
	m, err := s.bucket(bucketOf(name))
	if err != nil {
		return "", false, err
	}
	pseudonym, ok := m[nameKey(name)]
	if !ok {
		return "", false, nil
	}
	p, err := s.Who(pseudonym)
	var erased *Erased
	switch {
	case err == nil && nameKey(p.Name) == nameKey(name):
		return pseudonym, true, nil
	case err == nil, errors.As(err, &erased), errors.Is(err, ErrNoSubject):
		// The index is behind the map: an erasure that stopped between
		// the two, or a person whose file was replaced. The file wins.
		return "", false, nil
	}
	return "", false, err
}

// Who is the person a pseudonym stands for. An erased one answers *Erased,
// and one the map never named ErrNoSubject.
func (s *Store) Who(pseudonym string) (Person, error) {
	if !rePseudonym.MatchString(pseudonym) {
		return Person{}, fmt.Errorf("%q is not a pseudonym", clip(pseudonym))
	}
	payload, err := s.read(s.personPath(pseudonym), personAAD(pseudonym))
	if errors.Is(err, fs.ErrNotExist) {
		if t, terr := s.tomb(s.personTomb(pseudonym)); terr == nil {
			return Person{}, t
		}
		return Person{}, ErrNoSubject
	}
	if err != nil {
		return Person{}, err
	}
	var p Person
	if err := json.Unmarshal(payload, &p); err != nil || p.Pseudonym != pseudonym {
		return Person{}, fmt.Errorf("the subject map's entry for %s does not read as one", pseudonym)
	}
	return p, nil
}

// Subjects is every person the map names, in the order of their
// pseudonyms.
func (s *Store) Subjects() ([]Person, error) {
	dir := filepath.Join(s.dir, "subjects")
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Person
	for _, de := range list {
		if de.IsDir() || !rePseudonym.MatchString(de.Name()) {
			continue
		}
		p, err := s.Who(de.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// EraseSubject deletes the map's entry for a pseudonym, leaving a tombstone
// that says when and on what basis; from then on the pseudonym names
// nobody. A pseudonym already erased answers *Erased, and one never named
// ErrNoSubject.
func (s *Store) EraseSubject(pseudonym, basis string) error {
	p, err := s.Who(pseudonym)
	if err != nil {
		return err
	}
	return s.locked(func() error {
		if err := s.indexed(); err != nil {
			return err
		}
		if err := s.tombstone(s.personTomb(pseudonym), basis, nil); err != nil {
			return err
		}
		if err := os.Remove(s.personPath(pseudonym)); err != nil {
			return err
		}
		return s.file(p.Name, "")
	})
}

// SubjectErased is when and why a pseudonym's person was erased, or nil
// when they were not.
func (s *Store) SubjectErased(pseudonym string) *Erased {
	if !rePseudonym.MatchString(pseudonym) {
		return nil
	}
	t, err := s.tomb(s.personTomb(pseudonym))
	if err != nil {
		return nil
	}
	return t
}
