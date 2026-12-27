// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"bytes"
	"errors"
	"fmt"
	"os"
)

// Kept is what a file made on first use and never again holds: a key, that
// what was signed or sealed with it goes on being read. mk makes it when
// there is none.
//
// It is made under a lock and put in place whole. Written straight to its
// name, a key was lost three ways: a full disk left it empty, and the audit
// log then wrote people's names with no key to hide them; two programs
// starting together each kept their own, and one's work could not be read;
// and one that started a moment later read half of it. An empty file is
// none, so an install that has one mends itself.
func Kept(path string, mode os.FileMode, mk func() ([]byte, error)) ([]byte, error) {
	read := func() ([]byte, error) {
		b, err := Read(path)
		if errors.Is(err, os.ErrNotExist) || err == nil && len(bytes.TrimSpace(b)) == 0 {
			return nil, nil
		}
		return b, err
	}
	if b, err := read(); b != nil || err != nil {
		return b, err
	}
	unlock, err := Lock(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	// Another program may have made it while this one waited.
	if b, err := read(); b != nil || err != nil {
		return b, err
	}
	b, err := mk()
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, fmt.Errorf("nothing was made to keep in %s", path)
	}
	return b, Write(path, b, mode)
}
