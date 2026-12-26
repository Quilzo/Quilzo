// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/register/side"
)

// The raw evidence: each file as it was received, under its SHA-256, and
// beside it, kept for good, the list of what was read from it.
//
// The register cannot forget, and a raw file has to be able to go: it holds
// whatever its sender put in it, people's names included, and how long it
// is kept is a decision about personal data. So the bytes are kept where the
// register keeps everything it names by digest, its side store, sealed with
// the store's keyring, and a record holds only their digest. They are kept
// for as long as the register's retention says of RawFile, counted from the
// last time the file was received, and longer while a record of a kind
// that keeps them longer names them; the register's upkeep erases them when
// that is up. What is kept after the bytes have gone is what lets every fact
// read from them still be checked: what was known of the file (its size and
// when it came) and the list of the records it yielded, each with the hash
// of its fields, whose digest the register holds.
//
// This had a store of its own beside the side store, with its own sealing,
// its own files and its own period (396 days, against the register's 400),
// and its bytes went only when somebody ran its expiry by hand.

// kindYield is what holds a list of what was read from a file in the side
// store: no record kind keeps one for a period, so it is kept until a
// person erases it, which is what keeps every fact checkable.
const kindYield = "RawFile.yield"

// Raw is the raw evidence in a register's side store.
type Raw struct {
	side *side.Store
}

// OpenRaw is the raw evidence kept in a side store.
func OpenRaw(s *side.Store) *Raw { return &Raw{side: s} }

var (
	// ErrNotHeld is a digest nothing was sealed under here.
	ErrNotHeld = errors.New("the raw evidence store holds nothing under that digest")
	// ErrMismatch is a file that does not hold what its name says.
	ErrMismatch = errors.New("the raw file does not match the digest it is filed under")

	reHex = lazyre.New(`^[0-9a-f]{64}$`)
)

// Expired is the error a read of a raw file gets once its time is up.
type Expired struct{ At time.Time }

func (e *Expired) Error() string {
	return "the raw file was erased on " + e.At.UTC().Format("2 January 2006") + ", when its time to be kept was up"
}

// Sealed is what is known about a raw file, without the file.
type Sealed struct {
	Digest   register.Digest `json:"digest"`
	Size     int64           `json:"size"`
	Received time.Time       `json:"received"`
	// Last is when the file was last received, and Until when it may be
	// erased: Last and the time RawFile keeps it for, or later while a
	// record of another kind names it.
	Last  time.Time `json:"last"`
	Until time.Time `json:"until"`
	// Erased is when the bytes were erased, or zero while they are held.
	Erased time.Time `json:"erased,omitzero"`
}

// Held reports whether the bytes are still kept.
func (s Sealed) Held() bool { return s.Erased.IsZero() }

func hexOf(d register.Digest) (string, error) {
	h, ok := strings.CutPrefix(string(d), "sha256:")
	if !ok || !reHex.MatchString(h) {
		return "", fmt.Errorf("%q is not a digest: sha256: and 64 hexadecimal characters", label(string(d)))
	}
	return h, nil
}

func digestOf(b []byte) register.Digest {
	sum := sha256.Sum256(b)
	return register.Digest("sha256:" + hex.EncodeToString(sum[:]))
}

// DigestOf is the digest a file is sealed under.
func DigestOf(b []byte) register.Digest { return digestOf(b) }

// sealedOf is what a side entry says of a raw file.
func sealedOf(e side.Entry) Sealed {
	s := Sealed{Digest: register.Digest(e.Digest), Size: e.Size, Received: unix(e.First)}
	for kind, at := range e.Kinds {
		if kind == kindYield {
			continue
		}
		if kind == string(register.KindRawFile) && unix(at).After(s.Last) {
			s.Last = unix(at)
		}
		if until := unix(at).Add(register.RetentionOf(register.Kind(kind))); until.After(s.Until) {
			s.Until = until
		}
	}
	return s
}

func unix(sec int64) time.Time {
	if sec == 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0).UTC()
}

// sideError is a side store's answer as this store's: a digest not here,
// a file that does not match, or one whose time was up.
func sideError(err error) error {
	var gone *side.Erased
	switch {
	case errors.As(err, &gone):
		return &Expired{At: gone.At}
	case errors.Is(err, side.ErrNotHeld):
		return ErrNotHeld
	case errors.Is(err, side.ErrMismatch):
		return fmt.Errorf("%w: %v", ErrMismatch, err)
	}
	return err
}

// Seal keeps a file under its digest, before anything has read it, and
// says what is known of it. Sealing a file already held changes only when
// it was last received; one whose bytes were erased is held again. When it
// was first received never changes, so a second import of the same file is
// the same import.
func (r *Raw) Seal(body []byte) (Sealed, error) {
	d, err := r.side.Put(string(register.KindRawFile), "application/octet-stream", body)
	if err != nil {
		return Sealed{}, err
	}
	return r.Meta(register.Digest(d))
}

// HoldFor keeps a file already sealed for as long as a kind whose record
// names it keeps what it names: a statement about a control read from a
// file keeps the file for as long as evidence is kept.
func (r *Raw) HoldFor(d register.Digest, kind register.Kind) error {
	return sideError(r.side.Hold(string(d), string(kind)))
}

// Meta is what is known about a raw file, held or erased.
func (r *Raw) Meta(d register.Digest) (Sealed, error) {
	if _, err := hexOf(d); err != nil {
		return Sealed{}, err
	}
	e, err := r.side.Entry(string(d))
	var gone *side.Erased
	switch {
	case err == nil:
		return sealedOf(e), nil
	case errors.As(err, &gone) && gone.Entry != nil:
		s := sealedOf(*gone.Entry)
		s.Erased = gone.At.UTC()
		return s, nil
	case errors.As(err, &gone):
		return Sealed{Digest: d, Erased: gone.At.UTC()}, nil
	}
	return Sealed{}, sideError(err)
}

// Open is a raw file's bytes, checked against the digest they are filed
// under. A file whose time was up is an *Expired.
func (r *Raw) Open(d register.Digest) ([]byte, error) {
	if _, err := hexOf(d); err != nil {
		return nil, err
	}
	b, err := r.side.Get(string(d))
	if err != nil {
		return nil, sideError(err)
	}
	return b, nil
}

// PutYield keeps the list of what was read from a file, under the list's
// own digest, and returns that digest.
func (r *Raw) PutYield(list []byte) (register.Digest, error) {
	d, err := r.side.Put(kindYield, "text/plain", list)
	return register.Digest(d), err
}

// Yield is a list of what was read from a file, checked against its digest.
func (r *Raw) Yield(d register.Digest) ([]byte, error) {
	if _, err := hexOf(d); err != nil {
		return nil, err
	}
	b, err := r.side.Get(string(d))
	if err != nil {
		return nil, sideError(err)
	}
	return b, nil
}
