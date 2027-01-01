// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !js

package main

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// What commands and Claude would like to have done online. None of it is done
// by them: it is written down here, the window shows it, and the person presses
// Yes or No. Only what was pressed is done.

const (
	// asksKept is how long a wish waits. The next day nobody remembers why it
	// was asked.
	asksKept = 24 * time.Hour
	// maxWhy is how much of its reason is kept, in letters.
	maxWhy = 300
)

// opposite is what a wish takes the place of, beside the same wish made
// before: nobody takes bookings and takes none.
var opposite = map[string]string{"pause": "resume", "resume": "pause", "auto-on": "auto-off", "auto-off": "auto-on"}

func asksPath(root string) string { return filepath.Join(boxDir(root), "asks.json") }

// ask writes down what a command or Claude wishes, for the person to press.
func ask(root string, a admin.Wish) error {
	if _, ok := wishes[a.Do]; !ok {
		return fmt.Errorf("%q is nothing that can be asked for", a.Do)
	}
	if a.Do != "back" {
		a.Build = ""
	} else if k, err := loadPages(root); err != nil {
		return err
	} else if !slices.ContainsFunc(k.Sets, func(s pagesSet) bool { return s.Build == a.Build }) {
		return errors.New("that earlier one is not known here")
	}
	id := make([]byte, 8)
	_, _ = rand.Read(id) // which never fails: Go ends the program first
	now := time.Now().UTC()
	a.ID, a.At = hex.EncodeToString(id), now
	a.Why, a.By = plaintext.Clip(a.Why, maxWhy, "…"), plaintext.Clip(a.By, 60, "…")
	if err := os.MkdirAll(boxDir(root), 0o700); err != nil {
		return err
	}
	if _, err := asksWaiting(root, now); err != nil {
		return err
	}
	return atomicfile.Update(asksPath(root), func(all *[]admin.Wish) error {
		*all = slices.DeleteFunc(stillAsked(*all, now), func(x admin.Wish) bool { return x.Do == a.Do || x.Do == opposite[a.Do] })
		*all = append(*all, a)
		return nil
	})
}

func stillAsked(all []admin.Wish, now time.Time) []admin.Wish {
	return slices.DeleteFunc(all, func(a admin.Wish) bool {
		old := now.Sub(a.At)
		return old > asksKept || old < -time.Hour
	})
}

// asksWaiting are the ones that wait.
func asksWaiting(root string, now time.Time) ([]admin.Wish, error) {
	var all []admin.Wish
	err := loadJSON(asksPath(root), &all)
	if isDamaged(err) {
		return nil, atomicfile.Remove(asksPath(root)) // what nobody can read waits for nobody
	}
	return stillAsked(all, now), err
}

// takeWish takes one off the list, whatever was answered: nothing is pressed
// twice.
func takeWish(root, id string, now time.Time) (a admin.Wish, err error) {
	err = atomicfile.Update(asksPath(root), func(all *[]admin.Wish) error {
		*all = stillAsked(*all, now)
		i := slices.IndexFunc(*all, func(x admin.Wish) bool { return x.ID == id })
		if i < 0 {
			return errors.New("that is not asked any more")
		}
		a = (*all)[i]
		*all = slices.Delete(*all, i, i+1)
		return nil
	})
	return a, err
}
