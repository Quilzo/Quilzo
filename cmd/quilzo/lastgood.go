// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/feature"
)

// A second copy of the small files one person's web app needs to open.
//
// Each of them is written whole or not at all. A disk that fails, or a
// computer that goes off while it writes, can leave one empty or half there
// all the same, and then the studio did not open any more: it said "unexpected
// end of JSON input" to somebody who had done nothing wrong, and every page
// they had made was still there. So what was good is kept beside them, and
// takes the place of one that cannot be read.
//
// Only for one person's own. In a store of a team nobody puts an older list of
// who may do what back without being asked.

// lastGoodDir is where the copies are, in the store.
const lastGoodDir = "last-good"

// smallFiles are the files it is done for, by their path in the store. What
// people sent is not among them: what is deleted there is to be gone.
func smallFiles(root string) []string {
	files := []string{"config.json", "policy.json", "menus.json", "provenance.json", "forms.json", "listings.json",
		"assistants.json", "gateway.json", "as-it-was.json", "bookings.json", "business.json", "types.json"}
	for _, glob := range []string{"features/*.json", "features/*/*.json", "features/packages/*/*.json"} {
		found, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(glob)))
		for _, f := range found {
			if rel, err := filepath.Rel(root, f); err == nil {
				files = append(files, filepath.ToSlash(rel))
			}
		}
	}
	return files
}

// sound is whether a file can be read. A package is called by what is in it
// too, so of that one a single letter that changed is known: the studio opened
// with it, and published nothing any more.
func sound(rel string, b []byte) bool {
	if !json.Valid(b) {
		return false
	}
	at, file := path.Split(rel)
	if !strings.HasPrefix(at, "features/packages/") {
		return true
	}
	p, err := feature.Decode(bytes.NewReader(b))
	if err != nil {
		return false
	}
	is, err := p.Digest()
	return err == nil && is+".json" == file
}

// keepGood copies each of those files that can be read. What fails is left for
// the next time: nothing waits for it.
func keepGood(root string) {
	for _, rel := range smallFiles(root) {
		b, err := atomicfile.Read(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil || !sound(rel, b) {
			continue
		}
		to := filepath.Join(root, lastGoodDir, filepath.FromSlash(rel))
		if had, err := atomicfile.Read(to); err == nil && bytes.Equal(had, b) {
			continue
		}
		if os.MkdirAll(filepath.Dir(to), 0o700) == nil {
			_ = atomicfile.Write(to, b, 0o600)
		}
	}
}

// mendSmall puts the copy of each such file that is there and cannot be read
// in its place, and keeps what was there beside it. It answers with their
// names. One that is not there is not put back: it may be gone on purpose. A
// package is, while what it made is there: nothing takes only that away.
func mendSmall(root string) (mended []string) {
	kept := filepath.Join(root, lastGoodDir)
	_ = filepath.WalkDir(kept, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".json") {
			return nil
		}
		rel, err := filepath.Rel(kept, p)
		if err != nil {
			return nil
		}
		at := filepath.Join(root, rel)
		rel = filepath.ToSlash(rel)
		b, err := atomicfile.Read(at)
		if name, is := strings.CutPrefix(path.Dir(rel), "features/packages/"); is && os.IsNotExist(err) &&
			fileExists(featureInstalledPath(root, name)) && os.MkdirAll(filepath.Dir(at), 0o700) == nil {
			err = nil
		}
		if err != nil || sound(rel, b) {
			return nil
		}
		good, err := atomicfile.Read(p)
		if err != nil || !sound(rel, good) {
			return nil
		}
		if len(b) > 0 {
			_ = atomicfile.Write(at+".damaged", b, 0o600)
		}
		if err := atomicfile.Write(at, good, 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "  %s cannot be read, and its copy could not be put there: %v\n", rel, err)
			return nil
		}
		mended = append(mended, rel)
		return nil
	})
	return mended
}

// writable lets the files in a folder be written again that can only be read.
// They come so from a disc, a memory stick and some backup programs, and the
// studio opened with them and could save nothing. What is kept and never
// changed, a picture or an older page, is looked at when another file was so.
func writable(dir string) {
	if dir == "" {
		return
	}
	found := false
	walk := func(from string, skip ...string) {
		_ = filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
			switch {
			case err != nil:
				return nil
			case d.IsDir():
				if slices.Contains(skip, d.Name()) {
					return fs.SkipDir
				}
				return nil
			case !d.Type().IsRegular():
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Mode().Perm()&0o200 == 0 && os.Chmod(p, fi.Mode().Perm()|0o600) == nil {
				found = true
			}
			return nil
		})
	}
	walk(dir, "objects", "media")
	if found {
		walk(dir)
	}
}
