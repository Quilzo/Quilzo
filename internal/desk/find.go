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

	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/tidy"
)

const (
	maxSeen  = 200_000         // files looked at for one search
	maxFound = 12              // files shown for it
	maxDeep  = 12              // folders in folders
	maxLook  = 4 * time.Second // for names alone, since the pages wait for it
)

// one is a file there is.
type one struct {
	name string // inside the folder, with "/"
	size int64
	mod  time.Time
	here bool // it is on this PC, and not fetched when it is read
}

// everything lists the folder's files and those in its folders, without
// what is hidden or a link, and says whether that was all of them.
func (d *Desk) everything(ctx context.Context) (out []one, all bool) {
	all = true
	_ = d.folder.All(maxDeep, func(name string, fi fs.FileInfo) bool {
		if all = ctx.Err() == nil && len(out) < maxSeen; all {
			out = append(out, one{name, fi.Size(), fi.ModTime(), tidy.Here(fi)})
		}
		return all
	})
	return out, all
}

// kindOf are words for files of one kind, whatever those are called.
var kindOf = map[string]string{"picture": tidy.Picture, "photo": tidy.Picture, "image": tidy.Picture, "film": tidy.Film, "video": tidy.Film, "movie": tidy.Film,
	"music": tidy.Sound, "song": tidy.Sound, "program": tidy.Program}

// newest are words for what came last.
var newest = []string{"newest", "latest", "last", "recent", "recently", "just", "new", "download", "downloads", "downloaded", "yesterday", "today"}

// named finds files as names does. "My latest ticket" is a ticket, where none
// is called so, and "the last file I downloaded" is whichever that was.
func (d *Desk) named(want []string) turn {
	t := d.names(want)
	if len(t.Found) > 0 && !t.Near {
		return t
	}
	rest := slices.DeleteFunc(slices.Clone(want), func(w string) bool { return slices.Contains(newest, w) })
	if len(rest) == len(want) {
		return t
	}
	if u := d.names(rest); len(rest) == 0 || len(u.Found) > 0 && !u.Near {
		u.Newest = len(rest) == 0
		return u
	}
	return t
}

// names finds files by what they and their folders are called: those with
// all the words, or, where there is none, those with some, and the newest of
// them first.
func (d *Desk) names(want []string) turn {
	ctx, stop := context.WithTimeout(context.Background(), maxLook)
	defer stop()
	files, all := d.everything(ctx)
	type hit struct {
		one
		score int
		part  bool // a number was only part of a longer one
	}
	var hits []hit
	for _, o := range files {
		name, dir := search.FoldLetters(path.Base(o.name)), search.FoldLetters(path.Dir(o.name))
		score, all, part := 0, true, false
		for _, w := range want {
			stem := single(search.FoldLetters(w))
			switch {
			case number(w) && strings.Contains(name, w):
				score += 3
				part = part || !whole(name, w)
			case strings.Contains(name, stem):
				score += 3
			case strings.Contains(dir, stem):
				score++
			case kindOf[stem] != "" && tidy.Kind(name) == kindOf[stem]:
			default:
				all = false
			}
		}
		if all {
			score += 100 // also where nothing is looked for but the newest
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
	t := turn{Card: "found", Find: strings.Join(want, " "), Short: !all, Near: len(hits) > 0 && hits[0].score < 100}
	for _, h := range hits {
		if h.score < 100 && hits[0].score >= 100 || h.part && !hits[0].part {
			break
		}
		if len(t.Found) < maxFound {
			t.Found = append(t.Found, h.name)
		} else {
			t.More++
		}
	}
	return t
}

// single is a word without the s of many: "tickets" finds "ticket" as well.
func single(w string) string {
	if len(w) > 3 && !strings.HasSuffix(w, "ss") {
		return strings.TrimSuffix(w, "s")
	}
	return w
}

func folderWord(w string) bool { return w == "folder" || w == "folders" }

// within opens a folder in the folder that is asked for by its name, and says
// whether there is one.
func (d *Desk) within(want []string) bool {
	rest := slices.DeleteFunc(slices.Clone(want), folderWord)
	if len(rest) == 0 || len(rest) == len(want) || d.reach() != nil {
		return false
	}
	es, _ := os.ReadDir(d.folder.Dir())
	for _, e := range es {
		name := search.FoldLetters(e.Name())
		if !e.IsDir() || slices.ContainsFunc(rest, func(w string) bool { return !strings.Contains(name, single(search.FoldLetters(w))) }) {
			continue
		}
		if err := d.shell(e.Name(), false); err != nil {
			d.add(turn{Say: "That did not work: " + Plain(err) + ".", Card: "jobs"})
		} else {
			d.add(turn{Say: "I open the folder “" + e.Name() + "”."})
		}
		return true
	}
	return false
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
	if !d.can() {
		return
	}
	if !inside {
		d.add(d.named(ws))
		return
	}
	d.begin(turn{}, "read", func(ctx context.Context, w *work) {
		read := d.reading(w)
		all, _ := d.everything(ctx)
		sort.SliceStable(all, func(i, j int) bool { return all[i].mod.After(all[j].mod) })
		var out []string
		t := turn{Card: "found", Find: strings.Join(ws, " "), Inside: true}
		for _, o := range all {
			if t.Short = ctx.Err() != nil; t.Short || len(out) == maxFound {
				t.Full = !t.Short
				break
			}
			if k := tidy.Kind(o.name); k != tidy.Document && k != tidy.Table && k != tidy.Slides {
				continue
			}
			if o.size > tidy.MaxInside || !o.here {
				t.Unread++
				continue
			}
			f, _, err := d.folder.Read(o.name)
			if err != nil {
				t.Unread++
				continue
			}
			s := search.FoldLetters(read(o.name, f, o.size))
			if s == "" && o.size > 0 {
				t.Unread++
			} else {
				t.Read++
			}
			if s != "" && !slices.ContainsFunc(ws, func(w string) bool { return !strings.Contains(s, search.FoldLetters(w)) }) {
				out = append(out, o.name)
			}
			_ = f.Close()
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
	if d.folder == nil {
		return "", os.ErrNotExist
	}
	fi, err := d.folder.Lstat(name)
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		return "", os.ErrNotExist
	}
	return filepath.Join(d.folder.Dir(), p), nil
}
