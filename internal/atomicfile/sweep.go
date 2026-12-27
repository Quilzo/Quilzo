// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// SweepAfter is how old a file under a name of its own is before it is
// nobody's: a write takes a moment, and one this old was stopped.
const SweepAfter = 10 * time.Minute

// temp is what os.CreateTemp makes of ".NAME.*", ".new-*" and ".tmp-", which
// is what every write here and in the store goes through.
var temp = lazyre.New(`^\.(?:.+\.|new-|tmp-)[0-9]{6,20}$`)

// Temp reports whether name is one a file has while it is written, and never
// after.
func Temp(name string) bool { return temp.MatchString(name) }

// Sweep removes what writes that were stopped in the middle left under root,
// and says how many.
//
// A program that is killed, or a computer that loses its power, never gets to
// remove what it was writing. It was kept for good: with a person's records in
// it after they were erased, and with a key in it that a backup then took
// along. What cannot be removed is left for whoever may.
func Sweep(root string, now time.Time) int {
	n := 0
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d == nil {
			return nil
		}
		if d.IsDir() {
			// What an agent's commands make is not written this way.
			if path == filepath.Join(root, "workspaces") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !Temp(d.Name()) {
			return nil
		}
		if fi, err := d.Info(); err == nil && now.Sub(fi.ModTime()) > SweepAfter && os.Remove(path) == nil {
			n++
		}
		return nil
	})
	return n
}
