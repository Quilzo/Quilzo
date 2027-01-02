// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// Online is where the days counted by the letterbox of a web app that is
// online are kept, beside those of the site on this computer.
func Online(dir string) string { return filepath.Join(dir, "online") }

// Counted is a day as a letterbox counted it, with Count for every line of it.
// It knows visits that came from elsewhere and not who is who, so a visitor
// here is somebody who came, and the same person twice is two.
func Counted(date string) Day {
	d := newDay(date)
	fill(&d)
	return d
}

// Count adds one line: a page that was opened, a place they came from, or a
// link of the owner's own that was used. Any other kind is of a newer letterbox
// and is left out.
func (d *Day) Count(what, name string, n int) {
	if n <= 0 {
		return
	}
	name = clean(name)
	switch what {
	case "page":
		p := d.Pages[name]
		p.Views += n
		d.Pages[name] = p
		d.Views += n
	case "from":
		d.Visitors += n
		source := FromNowhere
		if name != "" {
			d.Referrers[name] += n
			source = kindOf(strings.ToLower(name))
		}
		d.Sources[source] += n
	case "code":
		d.Links[name] += n
	}
}

// Keep writes one such day down in the place of what was there for it: a day
// is always given whole, so giving it twice counts nothing twice.
func Keep(dir string, d Day) error {
	if day, err := time.Parse(time.DateOnly, d.Date); err != nil || day.Format(time.DateOnly) != d.Date {
		return fmt.Errorf("%q is not a day", d.Date)
	}
	most(d.Pages, MaxPaths, func(p Page) int { return p.Views })
	most(d.Referrers, MaxReferrers, same)
	most(d.Links, MaxLinks, same)
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, d.Date+".json")
	if was, err := atomicfile.Read(file); err == nil && bytes.Equal(was, b) {
		return nil // asked for every few minutes, a quiet day stays as it is
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(file, b, 0o600)
}

func same(n int) int { return n }

// most leaves the n greatest of m, so that no file grows without an end.
func most[T any](m map[string]T, n int, size func(T) int) {
	if len(m) <= n {
		return
	}
	names := slices.SortedFunc(maps.Keys(m), func(a, b string) int {
		if c := size(m[b]) - size(m[a]); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	for _, name := range names[n:] {
		delete(m, name)
	}
}
