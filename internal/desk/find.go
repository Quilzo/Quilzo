// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"context"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/tidy"
)

const (
	maxSeen  = 20000 // files looked at for one search
	maxFound = 12    // files shown for it
	maxDeep  = 4     // folders in folders
)

// one is a file there is.
type one struct {
	name string // inside the folder, with "/"
	size int64
	mod  time.Time
	here bool // it is on this PC, and not fetched when it is read
}

// everything lists the folder's files and those in its folders, without
// what is hidden or a link.
func (d *Desk) everything(ctx context.Context) []one {
	var out []one
	root, err := os.OpenRoot(d.folder.Dir())
	if err != nil {
		return nil
	}
	defer root.Close()
	_ = fs.WalkDir(root.FS(), ".", func(p string, e fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil || len(out) >= maxSeen:
			return fs.SkipAll
		case err != nil:
			return fs.SkipDir
		case p != "." && strings.HasPrefix(e.Name(), "."):
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		case e.IsDir():
			if strings.Count(p, "/") >= maxDeep {
				return fs.SkipDir
			}
			return nil
		case !e.Type().IsRegular() || strings.EqualFold(e.Name(), "desktop.ini"):
			return nil
		}
		if fi, err := e.Info(); err == nil {
			out = append(out, one{p, fi.Size(), fi.ModTime(), tidy.Here(fi)})
		}
		return nil
	})
	return out
}

// names finds files by what they and their folders are called: those with
// all the words first, and the newest of them first.
func (d *Desk) names(want []string) []string {
	type hit struct {
		one
		score int
		part  bool // a number was only part of a longer one
	}
	var hits []hit
	for _, o := range d.everything(context.Background()) {
		name, dir := strings.ToLower(path.Base(o.name)), strings.ToLower(path.Dir(o.name))
		score, all, part := 0, true, false
		for _, w := range want {
			// "tickets" finds "ticket" as well.
			stem := w
			if len(w) > 4 {
				stem = strings.TrimSuffix(w, "s")
			}
			switch {
			case number(w) && strings.Contains(name, w):
				score += 3
				part = part || !whole(name, w)
			case strings.Contains(name, stem):
				score += 3
			case strings.Contains(dir, stem):
				score++
			default:
				all = false
			}
		}
		if all {
			score += 100
		}
		if score > 0 {
			hits = append(hits, hit{o, score, part})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		if hits[i].part != hits[j].part {
			return !hits[i].part
		}
		return hits[i].mod.After(hits[j].mod)
	})
	var out []string
	for _, h := range hits[:min(len(hits), maxFound)] {
		if h.score < 100 && hits[0].score >= 100 || h.part && !hits[0].part {
			break
		}
		out = append(out, h.name)
	}
	return out
}

func number(w string) bool {
	return strings.Trim(w, "0123456789") == ""
}

// whole reports whether a number is in a name by itself: 42 is in "ticket
// 42" and in "ticket 042", and not in "ticket 142".
func whole(name, n string) bool {
	digit := func(i int) bool { return i >= 0 && i < len(name) && name[i] >= '0' && name[i] <= '9' }
	for at := 0; ; {
		i := strings.Index(name[at:], n)
		if i < 0 {
			return false
		}
		i += at
		from := i
		for from > 0 && name[from-1] == '0' {
			from--
		}
		if !digit(from-1) && !digit(i+len(n)) {
			return true
		}
		at = i + 1
	}
}

// find looks for a file, by name, or in what the papers say as well. The
// lock is held.
func (d *Desk) find(want string, inside bool) {
	ws := words(want)
	if len(ws) == 0 {
		d.add(turn{Say: "Tell me a word that is in the file’s name."})
		return
	}
	if !inside {
		d.add(turn{Card: "found", Find: strings.Join(ws, " "), Found: d.names(ws)})
		return
	}
	d.begin(turn{}, "read", func(ctx context.Context, w *work) {
		read := d.reading(w)
		all := d.everything(ctx)
		sort.SliceStable(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
		var out []string
		t := turn{Card: "found", Find: strings.Join(ws, " "), Inside: true}
		root, err := os.OpenRoot(d.folder.Dir())
		if err == nil {
			defer root.Close()
			for _, o := range all {
				if t.Short = ctx.Err() != nil; t.Short || len(out) == maxFound {
					break
				}
				if k := tidy.Kind(o.name); k != tidy.Document && k != tidy.Table && k != tidy.Slides {
					continue
				}
				if o.size > tidy.MaxInside || !o.here {
					t.Unread++
					continue
				}
				f, err := root.Open(filepath.FromSlash(o.name))
				if err != nil {
					continue
				}
				if fi, err := f.Stat(); err == nil && fi.Mode().IsRegular() {
					s := strings.ToLower(read(path.Base(o.name), f, fi.Size()))
					if s == "" && fi.Size() > 0 {
						t.Unread++
					} else {
						t.Read++
					}
					if s != "" && !slices.ContainsFunc(ws, func(w string) bool { return !strings.Contains(s, w) }) {
						out = append(out, o.name)
					}
				}
				_ = f.Close()
			}
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		t.Found = out
		d.ended(w, t)
	})
}

// opens are the kinds of file that show something and start nothing. A page
// or a drawing from a stranger runs in a browser with that file's rights,
// and an old Office file can carry a program, so those are only shown in
// their folder.
var opens = []string{".pdf", ".txt", ".md", ".csv", ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp", ".rtf",
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".heic", ".tif", ".tiff",
	".mp4", ".mov", ".mkv", ".webm", ".avi", ".mp3", ".m4a", ".wav", ".flac", ".ogg", ".aac"}

func canOpen(name string) bool { return slices.Contains(opens, strings.ToLower(path.Ext(name))) }

// where is a file's full name, for one that is there, in the folder, and a
// file.
func (d *Desk) where(name string) (string, error) {
	p := filepath.FromSlash(name)
	if !filepath.IsLocal(p) || strings.ContainsAny(name, ":\x00") || strings.Contains(name, `\`) {
		return "", os.ErrNotExist
	}
	root, err := os.OpenRoot(d.folder.Dir())
	if err != nil {
		return "", err
	}
	defer root.Close()
	fi, err := root.Lstat(p)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		return "", os.ErrNotExist
	}
	return filepath.Join(d.folder.Dir(), p), nil
}
