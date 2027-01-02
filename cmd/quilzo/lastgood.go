// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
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

// goodPages is the second copy of the pages, a store of its own, and nil where
// there is none yet, or where pages are kept locked and a copy would not be.
func goodPages(root string, mk bool) (s, kept *store.Store) {
	at := filepath.Join(root, lastGoodDir, "pages")
	if _, err := os.Stat(at); err != nil && !mk {
		return nil, nil
	}
	s, err := open(root)
	if err != nil || s.Encrypted() {
		return nil, nil
	}
	if kept, err = store.Open(at); err != nil {
		return nil, nil
	}
	return s, kept
}

// keepPages keeps each page of the web app as it is, and as it is published, a
// second time. One page whose file the disk had lost took all the others with
// it: none could be changed or published, and going back did not help where
// that page had been the same before. What a list holds is not among them: of
// those, one that is lost is one that is not there.
//
// waited is that somebody waits for it, who publishes: each page that is kept
// already is left unread then, and of a web app with very many pages all are
// left for the next time the studio opens, which is when nobody waits.
func keepPages(root string, waited bool) {
	const many = 200
	s, kept := goodPages(root, true)
	if s == nil {
		return
	}
	now := map[string]bool{}
	keep := func(id string) (kind string, body []byte) {
		if waited && kept.Has(id) {
			now[id] = true
			kind, body, _ = kept.GetRaw(id)
			return kind, body
		}
		kind, body, err := s.GetRaw(id)
		if err != nil {
			if kind, body, err = kept.GetRaw(id); err == nil {
				err = putPage(root, s, id, kind, body)
			}
		} else if !kept.Has(id) {
			err = kept.PutRaw(id, kind, body)
		}
		now[id] = true
		if err != nil {
			return "", nil
		}
		return kind, body
	}
	for _, ref := range []string{site.RefDraft, site.RefLive} {
		id := s.GetRef(ref)
		if id == "" || now[id] {
			continue
		}
		var c store.Commit
		if kind, body := keep(id); kind != store.KindCommit || json.Unmarshal(body, &c) != nil || now[c.Tree] {
			continue
		}
		var pages map[string]string
		if kind, body := keep(c.Tree); kind == store.KindTree && json.Unmarshal(body, &pages) == nil {
			if waited && len(pages) > many {
				return
			}
			for _, page := range pages {
				keep(page)
			}
		}
	}
	_ = kept.Flush()
	for id := range pagesTwice(root) {
		if !now[id] {
			_ = atomicfile.Remove(pageFile(filepath.Join(root, lastGoodDir, "pages"), id))
		}
	}
}

// pagesTwice is every page that is kept a second time, and how long its file is.
func pagesTwice(root string) map[string]int64 {
	all := map[string]int64{}
	_ = filepath.WalkDir(filepath.Join(root, lastGoodDir, "pages", "objects"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if fi, err := d.Info(); err == nil && !strings.HasPrefix(d.Name(), ".") {
			all[filepath.Base(filepath.Dir(p))+d.Name()] = fi.Size()
		}
		return nil
	})
	return all
}

// pageFile is where a store has one of them.
func pageFile(root, id string) string { return filepath.Join(root, "objects", id[:2], id[2:]) }

// putPage puts one back in place of what is there.
func putPage(root string, s *store.Store, id, kind string, body []byte) error {
	if err := atomicfile.Remove(pageFile(root, id)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := s.PutRaw(id, kind, body); err != nil {
		return err
	}
	return s.Flush()
}

// mendPages puts back each page that is not there, or is not whole. That one is
// another is seen by its length, which costs next to nothing as the studio
// starts; keepPages reads them all a moment later, and mends the rest.
func mendPages(root string) (mended []string) {
	s, kept := goodPages(root, false)
	if s == nil {
		return nil
	}
	for id, size := range pagesTwice(root) {
		if fi, err := os.Stat(pageFile(root, id)); err == nil && fi.Size() == size {
			continue
		}
		if kind, body, err := kept.GetRaw(id); err == nil && putPage(root, s, id, kind, body) == nil {
			mended = append(mended, "a page, "+id[:12])
		}
	}
	return mended
}

// keepGood copies each of those files that can be read. What fails is left for
// the next time: nothing waits for it.
func keepGood(root string) { keepGoodAnd(root, true) }

func keepGoodAnd(root string, waited bool) {
	keepPages(root, waited)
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

// takeAway removes one of those files on purpose, and its copy first, so that
// it is not put back as one the disk lost.
func takeAway(root, rel string) error {
	rel = filepath.FromSlash(rel)
	for _, at := range []string{filepath.Join(root, lastGoodDir, rel), filepath.Join(root, rel)} {
		if err := atomicfile.Remove(at); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// takenAway is whether a file goes only through takeAway, so that one which is
// not there and has a copy was lost: the lists, and what the web app was made
// from. Without its list a shop had nothing in it, and no page could be looked
// over any more.
func takenAway(rel string) bool {
	return rel == "listings.json" || path.Dir(rel) == keptInstalled
}

// mendSmall puts the copy of each such file that is there and cannot be read
// in its place, and keeps what was there beside it. It answers with their
// names. One that is not there is not put back: it may be gone on purpose,
// unless its copy would be gone then too (takenAway). A package is, while what
// it made is there: nothing takes only that away.
func mendSmall(root string) (mended []string) {
	kept := filepath.Join(root, lastGoodDir)
	_ = filepath.WalkDir(kept, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() && p == filepath.Join(kept, "pages") {
			return fs.SkipDir
		}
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
		if os.IsNotExist(err) && takenAway(rel) && os.MkdirAll(filepath.Dir(at), 0o700) == nil {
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
	return append(mended, mendPages(root)...)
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
