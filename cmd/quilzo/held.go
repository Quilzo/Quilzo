// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"weak"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/taxonomy"
)

// State files handed out to be changed and handed back to be saved.
//
// The menus, forms, listings, vocabularies and languages are
// each read whole by a screen or a command, changed, and written back
// whole: the admin's screens are given a loader and a saver, and the
// command line does the same. A change made from the admin while a
// command was making another, or by two people at once, was lost to
// whichever wrote second, with no error. Where a change can be worked out
// again on what is stored at the time of writing, atomicfile.Update does
// that. These cannot: a person decided the change on what they were shown.
// So a value read through a heldFile is written back only over the file
// it was read from (atomicfile.WriteOver), and otherwise refused, to be
// made again on what is there.

// The files read and written this way, one each.
var (
	heldForms    heldFile[form.Set]
	heldListings heldFile[listing.Set]
	heldVocab    heldFile[taxonomy.Set]
	heldMenus    heldFile[menu.Set]
	heldLocales  heldFile[i18n.Config]
)

func saveForms(root string, set *form.Set) error { return heldForms.save(formsPath(root), set) }
func saveListings(root string, set *listing.Set) error {
	return heldListings.save(listingPath(root), set)
}
func saveVocabularies(root string, set *taxonomy.Set) error {
	return heldVocab.save(vocabPath(root), set)
}
func saveMenus(root string, set *menu.Set) error    { return heldMenus.save(menuPath(root), set) }
func saveLocales(root string, c *i18n.Config) error { return heldLocales.save(localesPath(root), c) }

// heldFile is one kind of state file, remembering for each value it read
// what the file held then. A value is forgotten when nothing uses it any
// more, so a server that reads on every request keeps nothing for it.
type heldFile[T any] struct {
	mu   sync.Mutex
	seen map[weak.Pointer[T]]atomicfile.Seen
}

// load reads the file at path into a new value, as loadJSON does: a file
// that is not there is the empty value.
func (h *heldFile[T]) load(path string) (*T, error) {
	v := new(T)
	b, err := atomicfile.Read(path)
	switch {
	case os.IsNotExist(err):
		b = nil
	case err != nil:
		return v, err
	default:
		if err := json.Unmarshal(b, v); err != nil {
			return v, err
		}
	}
	h.remember(v, atomicfile.Saw(b))
	return v, nil
}

// save writes v to path, as saveJSON does, and only over what the file
// held when v was read from it. A value not read through load (one built
// anew, as a demonstration installs) is written over whatever is there.
func (h *heldFile[T]) save(path string, v *T) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	seen := h.recall(v)
	if err := atomicfile.WriteOver(path, append(b, '\n'), 0o600, &seen); errors.Is(err, atomicfile.ErrChanged) {
		return changedError(filepath.Base(path))
	} else if err != nil {
		return err
	}
	h.remember(v, seen)
	return nil
}

// changedError is a save refused because the file changed under it. It is
// atomicfile.ErrChanged, so the admin can tell the person rather than fail.
type changedError string

func (e changedError) Error() string {
	return string(e) + " was changed by somebody else while this change was being made, " +
		"so nothing was saved: make the change again"
}

func (e changedError) Unwrap() error { return atomicfile.ErrChanged }

func (h *heldFile[T]) remember(v *T, s atomicfile.Seen) {
	wp := weak.Make(v)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.seen == nil {
		h.seen = map[weak.Pointer[T]]atomicfile.Seen{}
	}
	if _, known := h.seen[wp]; !known {
		runtime.AddCleanup(v, h.forget, wp)
	}
	h.seen[wp] = s
}

func (h *heldFile[T]) recall(v *T) atomicfile.Seen {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seen[weak.Make(v)]
}

func (h *heldFile[T]) forget(wp weak.Pointer[T]) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.seen, wp)
}
