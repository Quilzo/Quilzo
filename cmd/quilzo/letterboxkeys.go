// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"bytes"
	"errors"
	"fmt"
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
	if k.Box != nil {
		if err := changeBox(root, k.App, nil, func(st *boxState) { st.Behind = true }); err != nil {
			return err
		}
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
	k, err := letterbox.LoadKeys(file, lock)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w. If that does not help, renew the lock under Put it online. People can write to you again then, "+
			"and what they sent before may open nowhere", err)
	}
	return k, err
}

// errNoKeys is what is said of a web app with a letterbox whose keys are gone.
var errNoKeys = errors.New("the key for what people send is not on this computer any more. Open a copy of your web app that has a password: " +
	"the key is in it. If you have none, renew the lock under Put it online. People can write to you again then, " +
	"and what they sent before opens nowhere")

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
		// The file there opens no more, which the one that came mends.
		if err := keysAside(file); err != nil {
			return err
		}
	}
	if err := saveBoxKeys(came); err != nil {
		return err
	}
	return atomicfile.Remove(at)
}

// keysAside keeps a file of keys that opens no more out of the way of the new
// one. Windows may open it again one day, for whoever gets their old password
// back. One that cannot even be read just now may be a good one, which another
// program has open.
func keysAside(file string) error {
	switch _, err := atomicfile.Read(file); {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return errors.New("the key for what people send could not be read just now. Try again in a minute")
	}
	return atomicfile.Replace(file, file+".before")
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
	return more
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
	for _, at := range []string{file + ".before", file} {
		if err := atomicfile.Remove(at); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
