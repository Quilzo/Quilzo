// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package store

import (
	"fmt"
	"strings"
)

// Writing part of a tree without rebuilding all of it.
//
// BuildTree re-serialises and re-hashes every entry it is given, which is O(n)
// work to change one thing: measured at 201ms for a single edit in a store of
// twenty thousand pages, or five writes a second. That is a property of the
// function, not of content-addressing — git has the same object model and does
// not pay it, because an object whose content has not changed already exists
// under its hash and there is nothing to write.
//
// PutPaths takes a base tree and a set of changes, and touches only what
// changed. Everything else keeps the object id it already had, which is what
// makes the cost proportional to the edit rather than to the store.

// Change is one addition, replacement or removal.
type Change struct {
	// Path is a slash-separated location: "pages/index", "data/users/ab/cd/id".
	Path string
	// Value is the new content. Nil with Delete set removes the entry.
	Value  any
	Delete bool
}

// validPath refuses a path that would escape or collide.
//
// A path is an address inside an immutable object, so a traversal here is not
// a filesystem problem — it is a record written where another one is meant to
// be, which is worse, because nothing on disk complains.
func validPath(p string) error {
	if p == "" {
		return fmt.Errorf("an empty path")
	}
	if strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		return fmt.Errorf("%q must not begin or end with a slash", p)
	}
	if strings.Contains(p, "//") {
		return fmt.Errorf("%q contains an empty segment", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("%q contains a traversal", p)
		}
	}
	if strings.ContainsAny(p, "\x00\n\r\\") {
		return fmt.Errorf("%q contains a character a path cannot hold", p)
	}
	return nil
}
