// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/register"
	"github.com/quilzo/quilzo/internal/sources"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/vault"
)

// What is sealed beside the history, moved to the active key with it.
//
// `vault rewrap` moved the history's objects and said that the other keys
// were then needed only for old backups. The register's side store, the
// credentials of sources, agents and connected accounts, conversations with
// the assistant and what agents' runs kept are sealed with the same keys and
// were left as they were: whoever let go of the old key on that word lost
// all of them, and a key given up because it had leaked went on opening
// them.

// rewrapBeside moves all of it, and answers how many it moved.
func rewrapBeside(root string, s *store.Store, kr *vault.Keyring) (int, error) {
	moved := 0
	turn := func(path string, aad []byte) error {
		was, err := atomicfile.Read(path)
		if err != nil {
			return err
		}
		next, err := kr.RewrapBytes(was, aad)
		if err != nil || next == nil {
			return inFile(root, path, err)
		}
		// Not over what somebody wrote meanwhile, which has the active key.
		if now, err := atomicfile.Read(path); err != nil || !bytes.Equal(now, was) {
			return err
		}
		moved++
		return atomicfile.Write(path, next, 0o600)
	}
	if err := register.Open(s).Side().EachSealed(turn); err != nil {
		return moved, err
	}
	if err := (&sources.Vault{Store: s}).EachSealed(turn); err != nil {
		return moved, err
	}

	// One file each, named for what it is bound to.
	for pattern, aad := range map[string]func(path string) []byte{
		filepath.Join(talksDir(root), "*", "*.sealed"): func(p string) []byte {
			return talkAAD(strings.TrimSuffix(filepath.Base(p), ".sealed"))
		},
		filepath.Join(agentRunsDir(root), "*.frames", "*.sealed"): func(p string) []byte {
			run, n := runFile(p, ".frames")
			return frameAAD(run, n)
		},
		filepath.Join(agentRunsDir(root), "*.shell", "*.sealed"): func(p string) []byte {
			run, n := runFile(p, ".shell")
			return outputAAD(run, n)
		},
	} {
		files, err := filepath.Glob(pattern)
		if err != nil {
			return moved, err
		}
		for _, p := range files {
			if err := turn(p, aad(p)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return moved, err
			}
		}
	}

	// Many in one file, each bound to its name.
	each := func(raw json.RawMessage, aad []byte, path string) (json.RawMessage, error) {
		// These files are written with spaces, for a person to read, and
		// what is sealed is told by how it begins without them.
		var flat bytes.Buffer
		if err := json.Compact(&flat, raw); err != nil {
			return raw, inFile(root, path, err)
		}
		next, err := kr.RewrapBytes(flat.Bytes(), aad)
		if err != nil || next == nil {
			return raw, inFile(root, path, err)
		}
		moved++
		return next, nil
	}
	if _, err := os.Stat(connectionsPath(root)); err == nil {
		if err := changeAccounts(root, func(f *accounts, with *vault.Keyring) error {
			// With the key kept here for a store that had no keyring, too.
			kr = with
			for key, a := range f.Accounts {
				if a.Sealed, err = each(a.Sealed, accountAAD(key), connectionsPath(root)); err != nil {
					return err
				}
				f.Accounts[key] = a
			}
			return nil
		}); err != nil {
			return moved, err
		}
	}
	if _, err := os.Stat(agentSecretsPath(root)); err == nil {
		if kr, err = credentialKeys(root, false); err != nil {
			return moved, err
		}
		unlock, err := atomicfile.Lock(agentSecretsPath(root) + ".lock")
		if err != nil {
			return moved, err
		}
		defer unlock()
		f, err := loadAgentSecrets(root)
		if err != nil {
			return moved, err
		}
		for name, raw := range f.Sealed {
			if f.Sealed[name], err = each(raw, secretAAD(name), agentSecretsPath(root)); err != nil {
				return moved, err
			}
		}
		if err := saveAgentSecrets(root, f); err != nil {
			return moved, err
		}
	}
	return moved, nil
}

// inFile says which file an error is about, by where it is in the store.
func inFile(root, path string, err error) error {
	if err == nil {
		return nil
	}
	rel, rerr := filepath.Rel(root, path)
	if rerr != nil {
		rel = path
	}
	return &fs.PathError{Op: "rewrap", Path: filepath.ToSlash(rel), Err: err}
}

// runFile is which run a file one kept is of, and its number; the picture
// of now is 0 (runFrames.now).
func runFile(p, kind string) (string, int) {
	n, _, _ := strings.Cut(filepath.Base(p), ".")
	num, _ := strconv.Atoi(n)
	return strings.TrimSuffix(filepath.Base(filepath.Dir(p)), kind), num
}

// stillUnder are the files beside the history that name a key other than
// the active one as theirs, by where they are in the store. It is read off
// the disk and not worked out from what was moved, so that nobody is told a
// key can go while something, of whatever kind, still needs it.
func stillUnder(root string, kr *vault.Keyring) ([]string, error) {
	var names [][]byte
	for id := range kr.Keys {
		if id != kr.Active {
			quoted, _ := json.Marshal(id)
			names = append(names, append([]byte(`"kek":`), quoted...), append([]byte(`"kek": `), quoted...))
		}
	}
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel = filepath.ToSlash(rel); d.IsDir() && rel == "objects" {
			return filepath.SkipDir // The history, which says for itself.
		}
		if !d.Type().IsRegular() || !startsAsJSON(p) {
			return nil
		}
		b, err := atomicfile.Read(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		for _, name := range names {
			if bytes.Contains(b, name) {
				out = append(out, rel)
				break
			}
		}
		return nil
	})
	sort.Strings(out)
	return out, err
}

// startsAsJSON reports whether a file could hold something sealed, which is
// JSON, without reading a film to find out.
func startsAsJSON(p string) bool {
	f, err := atomicfile.Open(p)
	if err != nil {
		return true // Read, and said, by whoever asked.
	}
	defer f.Close()
	b := make([]byte, 1)
	_, err = f.Read(b)
	return err == nil && (b[0] == '{' || b[0] == '[')
}
