// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/winkeep"
)

// What people send is locked in their browser, and the key for it is a file of
// its own for each web app, beside the key to Cloudflare and outside of the web
// app, sealed for this person on this computer.
//
// It goes into a copy of the web app, because a copy without it would keep
// letters that nobody can ever open. A copy is always locked with a key of its
// own, and there alone it lies as it is. The key that tells the letterbox who
// is asking does not go along: it belongs to one computer, and another one
// makes its own.

// openedCopy is what is done with a copy before it is anybody's web app: the
// keys in it go where keys belong, and it is written down that what is online
// may be newer than what is here.
func openedCopy(root string) error {
	if err := takeCopiedKeys(root); err != nil {
		return err
	}
	k, err := loadPages(root)
	if err != nil || k.Site == "" {
		return err
	}
	return changePages(root, nil, func(k *pagesKept) { k.Copied = true })
}

func boxKeysAt(app string) (file string, lock letterbox.Locker, err error) {
	at, err := cloudKeyFile()
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Dir(at)
	return letterbox.KeysFile(dir, app), winkeep.New(dir), nil
}

// loadBoxKeys are the keys of a web app. fs.ErrNotExist is that there are none.
func loadBoxKeys(root, app string) (*letterbox.Keys, error) {
	if err := takeCopiedKeys(root); err != nil {
		return nil, err
	}
	file, lock, err := boxKeysAt(app)
	if err != nil {
		return nil, err
	}
	return letterbox.LoadKeys(file, lock)
}

func saveBoxKeys(k *letterbox.Keys) error {
	file, lock, err := boxKeysAt(k.App)
	if err != nil {
		return err
	}
	return k.Save(file, lock)
}

// takeCopiedKeys puts the keys that came in a copy where keys belong, and takes
// them out of the store, where anybody could read them.
func takeCopiedKeys(root string) error {
	at := filepath.Join(root, filepath.FromSlash(copiedKeys))
	b, err := atomicfile.Read(at)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	came, err := letterbox.FromBackup(b)
	if err != nil {
		return err
	}
	file, lock, err := boxKeysAt(came.App)
	if err != nil {
		return err
	}
	switch here, err := letterbox.LoadKeys(file, lock); {
	case err == nil:
		// This computer asks with the key it always had, and opens what is
		// locked with any of them.
		if !addKeys(here, came) {
			return atomicfile.Remove(at)
		}
		came = here
	case !errors.Is(err, fs.ErrNotExist):
		// The file there opens no more, which the one that came mends. It is
		// put aside and not lost.
		if err := atomicfile.Replace(file, file+".before"); err != nil {
			return err
		}
	}
	if err := saveBoxKeys(came); err != nil {
		return err
	}
	return atomicfile.Remove(at)
}

// addKeys gives k the keys for letters that only other has, and says whether
// there were any.
func addKeys(k, other *letterbox.Keys) (more bool) {
	for _, l := range other.Letters {
		if !slices.ContainsFunc(k.Letters, func(o letterbox.LetterKey) bool { return o.N == l.N }) {
			k.Letters, more = append(k.Letters, l), true
		}
	}
	slices.SortFunc(k.Letters, func(a, b letterbox.LetterKey) int { return int(a.N) - int(b.N) })
	// Links in letters that were sent from the other one go on working here.
	if len(k.Leave) == 0 && len(other.Leave) > 0 {
		k.Leave, more = other.Leave, true
	}
	return more
}

// changeBoxKeys changes one thing in the keys of a web app, and leaves what
// else was written meanwhile. Where change fails nothing is written.
func changeBoxKeys(root, app string, change func(k *letterbox.Keys) error) error {
	file, _, err := boxKeysAt(app)
	if err != nil {
		return err
	}
	unlock, err := atomicfile.Lock(file + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	k, err := loadBoxKeys(root, app)
	if err != nil {
		return err
	}
	if err := change(k); err != nil {
		return err
	}
	return saveBoxKeys(k)
}

// keysForCopy is the file of a copy that holds them. None where this web app
// has no letterbox, or its keys do not open here any more, which the screen
// says: everything else is worth a copy still.
func keysForCopy(root string) []backup.Source {
	k, err := loadPages(root)
	if err != nil || k.App == "" {
		return nil
	}
	keys, err := loadBoxKeys(root, k.App)
	if err != nil {
		return nil
	}
	b, err := keys.ForBackup()
	if err != nil {
		return nil
	}
	return []backup.Source{{Path: "store/" + copiedKeys, Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }}}
}

// forgetBoxKeys is for a letterbox that is gone: nothing locked with them can
// come any more.
func forgetBoxKeys(app string) error {
	file, _, err := boxKeysAt(app)
	if err != nil {
		return err
	}
	if err := atomicfile.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
