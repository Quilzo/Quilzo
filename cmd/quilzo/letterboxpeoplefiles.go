// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// The files that members put into a list lie in the letterbox in locked pieces,
// and the key of each stands in its record. They are fetched here, six pieces
// with an answer, opened when all are there, and looked at like any file that
// is sent to this computer.

func piecesDir(root string) string { return filepath.Join(boxDir(root), "pieces") }

func pieceFile(root string, p letterbox.Piece) string {
	return filepath.Join(piecesDir(root), fmt.Sprintf("%s.%d.%d", p.ID, p.F, p.I))
}

// mostOfFile is how many pieces the largest file has.
const mostOfFile = (form.MaxFileBytes + letterbox.PieceMost - 17) / (letterbox.PieceMost - 16)

// wantPieces asks for those of the files that are not here yet.
func wantPieces(root string, p *peopleKept, now time.Time, a *letterbox.Ask) error {
	set, err := memberdata.Load(root)
	if err != nil {
		return err
	}
	waits := false
	for i := range set.Collections {
		c := &set.Collections[i]
		if !c.HasFiles() {
			continue
		}
		st, err := lookedStore(root)
		if err != nil {
			return err
		}
		recs, _, _, err := st.Look(c.Name)
		if err != nil {
			return err
		}
		for _, r := range recs {
			for _, k := range r.Files {
				if !k.Waits() || p.noFile(r.ID, k, now) {
					continue
				}
				waits = true
				for i := 0; i < k.Online.Count && len(a.Want) < letterbox.MostPieces; i++ {
					if x := (letterbox.Piece{ID: r.ID, F: k.Online.F, I: i}); !fileExists(pieceFile(root, x)) {
						a.Want = append(a.Want, x)
					}
				}
			}
		}
	}
	if !waits {
		return os.RemoveAll(piecesDir(root))
	}
	return nil
}

// noFile is whether a file did not come a short while ago, or is none that can.
func (p *peopleKept) noFile(id string, k memberdata.Kept, now time.Time) bool {
	no, ok := p.No[fileNamed(id, k.Online.F)]
	return k.Online.Count < 1 || k.Online.Count > mostOfFile || ok && no.Mark == k.Online.Key && now.Sub(no.At).Abs() < triesNo
}

func fileNamed(id string, f int) string { return fmt.Sprintf("%s.%d", id, f) }

// pieces keeps those that came, and each file whose last one is here.
func (t *peopleTaker) pieces(list []letterbox.GotPiece) error {
	files := map[string]letterbox.Piece{}
	for _, x := range list {
		at, ok := t.p.Things[x.ID]
		if !ok || at.Kind != kindRecord {
			continue // of a letter
		}
		r, err := t.h.recs.Mine(at.Shelf, at.Who, x.ID)
		if err != nil {
			continue // erased meanwhile
		}
		k, ok := fileWaiting(r, x.F)
		switch {
		case !ok || x.I < 0 || x.I >= k.Online.Count:
			continue
		case len(x.Sealed) == 0:
			t.p.No[fileNamed(x.ID, x.F)] = notTaken{Mark: k.Online.Key, Why: "gone", At: time.Now().UTC()}
			continue
		}
		if err := os.MkdirAll(piecesDir(t.root), 0o700); err != nil {
			return err
		}
		if err := atomicfile.Write(pieceFile(t.root, x.Piece), x.Sealed, 0o600); err != nil {
			return err
		}
		files[fileNamed(x.ID, x.F)] = x.Piece
	}
	for name, x := range files {
		at := t.p.Things[x.ID]
		c, ok := t.h.set.Get(at.Shelf)
		if !ok {
			continue
		}
		r, err := t.h.recs.Mine(at.Shelf, at.Who, x.ID)
		if err != nil {
			return err
		}
		k, _ := fileWaiting(r, x.F)
		data, all, err := t.joined(r.ID, *k.Online)
		if !all && err == nil {
			continue
		}
		if err == nil {
			err = t.h.recs.Arrived(c, r, k.Field, k.Online.Key, data)
		}
		if err != nil && isDisk(err) {
			return err
		}
		for i := range k.Online.Count {
			if err := atomicfile.Remove(pieceFile(t.root, letterbox.Piece{ID: x.ID, F: x.F, I: i})); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err != nil {
			t.p.No[name] = notTaken{Mark: k.Online.Key, Why: err.Error(), At: time.Now().UTC()}
		}
	}
	return nil
}

// fileWaiting is the file of a record that is called f there, while it is not here.
func fileWaiting(r memberdata.Record, f int) (memberdata.Kept, bool) {
	for _, k := range r.Files {
		if k.Waits() && k.Online.F == f {
			return k, true
		}
	}
	return memberdata.Kept{}, false
}

// errNotWhole is a file whose pieces do not make one.
var errNotWhole = errors.New("this file did not arrive whole")

// joined is a file, opened, and whether all of it is here.
func (t *peopleTaker) joined(id string, f memberdata.OnlineFile) (data []byte, all bool, err error) {
	key, err := base64.RawURLEncoding.DecodeString(f.Key)
	if err != nil || len(key) != 32 {
		return nil, false, errNotWhole
	}
	var out bytes.Buffer
	for i := range f.Count {
		sealed, err := atomicfile.Read(pieceFile(t.root, letterbox.Piece{ID: id, F: f.F, I: i}))
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		plain, err := openPiece(t.app, id, f.F, i, f.Count, key, sealed)
		if err != nil {
			return nil, false, err
		}
		out.Write(plain)
	}
	if int64(out.Len()) != f.Size {
		return nil, false, errNotWhole
	}
	return out.Bytes(), true, nil
}

// openPiece opens piece i of count of file f of a record. Its number is its
// nonce, for each file has a key of its own.
func openPiece(app, id string, f, i, count int, key, sealed []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	lock, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, lock.NonceSize())
	binary.BigEndian.PutUint32(nonce[8:], uint32(i))
	plain, err := lock.Open(nil, nonce, sealed, fmt.Appendf(nil, "quilzo file 1\n%s\n%s\n%d\n%d\n%d", app, id, f, i, count))
	if err != nil {
		return nil, errNotWhole
	}
	return plain, nil
}
