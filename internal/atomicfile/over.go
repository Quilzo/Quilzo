// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"crypto/sha256"
	"errors"
	"os"
)

// A write held to what was read.
//
// Some state is a whole that a person reads, changes on a screen or with a
// command, and writes back: the model gateway's routes, the content types,
// the experiments, the personalisation rules, the assistants, the deciders.
// The admin and the command line each wrote what they had read, so the
// change saved first was lost with no error, and which one was decided by
// timing. Where a change can be made again on what is stored now, Update
// does that. Where it cannot, because a person decided it on what they were
// shown, the write is held to what was read instead, and refused when the
// file has changed since.

// ErrChanged is a write refused because the file changed since it was read.
var ErrChanged = errors.New("the file changed since it was read")

// Seen is what a file held when it was read. The zero value holds a write
// to nothing.
type Seen struct {
	sum  [sha256.Size]byte
	read bool
}

// Saw is the Seen of a file read as b, nil for one that was not there.
func Saw(b []byte) Seen { return Seen{sum: sha256.Sum256(b), read: true} }

// WriteOver writes data to path as Write does, under the lock beside it
// (path + ".lock"), if the file still holds what seen says it held, and is
// ErrChanged, writing nothing, if it does not. A zero seen writes whatever
// is there. Written, seen is what was written, so the same reader writing
// again is not refused for its own change.
func WriteOver(path string, data []byte, mode os.FileMode, seen *Seen) error {
	unlock, err := Lock(path + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	if seen.read {
		cur, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if sha256.Sum256(cur) != seen.sum {
			return ErrChanged
		}
	}
	if err := Write(path, data, mode); err != nil {
		return err
	}
	*seen = Saw(data)
	return nil
}
