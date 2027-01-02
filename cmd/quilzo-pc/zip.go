// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// studioExe is the second program, which makes web apps. It lies beside this
// one.
const studioExe = "quilzo-studio.exe"

// Somebody who opens a zip folder and presses Quilzo in it has Windows take
// that one file out, into a folder for passing things that is called after
// the zip. The other file stays behind, and is taken out here.

// outOf are the names Windows gives that folder, with the zip's own in it:
// Temp1_quilzo.zip, or a number in braces, _quilzo.zip and three letters.
var outOf = lazyre.New(`(?i)^(?:Temp\d+_|(?:[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}|\{[0-9a-f-]{36}\})_)(.+\.zip)(?:\.[0-9a-f]{3})?$`)

// maxPart bounds what is taken out.
const maxPart = 256 << 20

// fromZip takes the studio out of the zip this program was opened in, when
// that is still in the Downloads folder under its name and holds this very
// program, or in a folder there: Quilzo puts zips into one, its own too. It
// gives where the studio lies then.
func fromZip(self, temp, downloads, to string) (string, error) {
	rel, err := filepath.Rel(temp, self)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("it was not opened in a zip folder")
	}
	m := outOf.FindStringSubmatch(strings.Split(filepath.ToSlash(rel), "/")[0])
	if m == nil || strings.ContainsAny(m[1], `/\:`) {
		return "", errors.New("it was not opened in a zip folder")
	}
	at, err := outOfZip(filepath.Join(downloads, m[1]), self, to)
	if err == nil {
		return at, nil
	}
	es, _ := os.ReadDir(downloads)
	for _, e := range es {
		if !e.IsDir() {
			continue
		}
		if at, err := outOfZip(filepath.Join(downloads, e.Name(), m[1]), self, to); err == nil {
			return at, nil
		}
	}
	return "", err
}

func outOfZip(name, self, to string) (string, error) {
	z, err := zip.OpenReader(name)
	if err != nil {
		return "", err
	}
	defer z.Close()
	fi, err := os.Stat(self)
	if err != nil {
		return "", err
	}
	for _, f := range z.File {
		if path.Base(f.Name) != filepath.Base(self) || f.UncompressedSize64 != uint64(fi.Size()) {
			continue
		}
		for _, g := range z.File {
			if g.Name == path.Join(path.Dir(f.Name), studioExe) && g.UncompressedSize64 <= maxPart {
				return takeOut(g, to)
			}
		}
	}
	return "", errors.New("the zip folder holds something else")
}

func takeOut(f *zip.File, to string) (string, error) {
	r, err := f.Open()
	if err != nil {
		return "", err
	}
	defer r.Close()
	if err := os.MkdirAll(to, 0o700); err != nil {
		return "", err
	}
	at := filepath.Join(to, studioExe)
	w, err := os.CreateTemp(to, "part-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(w.Name())
	_, err = io.Copy(w, io.LimitReader(r, maxPart+1)) // a zip that says one size and holds another ends in an error of its own
	if err = errors.Join(err, w.Close()); err != nil {
		return "", err
	}
	return at, atomicfile.Replace(w.Name(), at)
}
