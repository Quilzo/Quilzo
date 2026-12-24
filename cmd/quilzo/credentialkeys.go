// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/vault"
)

// The keys that seal what this install signs in elsewhere with: people's
// connected accounts and the credentials of services.
//
// The store's own keyring when it has one, its key supplied from outside
// (vault enable). Without one, a key made here the first time something has
// to be sealed, in credentials.key: connecting an account used to be
// refused until somebody ran a command, kept the key it printed and
// restarted with it in the environment, which is three steps in front of
// the one that was asked for.
//
// What that key is worth is said where it matters (docs/cms.md). It keeps
// what is sealed from a copy of one file, and from every backup, which
// leaves it out: whoever has a backup has no way into anybody's account. It
// does not keep it from somebody who can read the whole directory, as no
// key beside what it seals can; the store's keyring is for that, and takes
// over when there is one.

func credentialKeyPath(root string) string { return filepath.Join(root, credentialKeyFile) }

// credentialKeyFile is left out of every backup by its name
// (backupSources).
const credentialKeyFile = "credentials.key"

// credentialKeys are the keys to open and seal credentials with; nil when
// there are none and making one is not asked for.
func credentialKeys(root string, mint bool) (*vault.Keyring, error) {
	kr, err := loadKeyring(root)
	if err != nil {
		return nil, err
	}
	return withOwnKey(root, kr, mint && kr == nil)
}

// credentialReader is credentialKeys for opening only, with the store's own
// asked for at most once a minute (frameKeyring): a key held by a key
// service is not fetched for every call an agent makes.
func credentialReader(root string) (*vault.Keyring, error) {
	kr, err := frameKeyring(root)
	if err != nil {
		return nil, err
	}
	return withOwnKey(root, kr, false)
}

// withOwnKey is kr with this install's own credential key added: the one
// that seals when kr is nil, and one that only opens what it sealed before
// when the store has a keyring of its own.
func withOwnKey(root string, kr *vault.Keyring, mint bool) (*vault.Keyring, error) {
	own, err := ownCredentialKey(root, mint)
	if err != nil || own == nil {
		return kr, err
	}
	if kr == nil {
		return &vault.Keyring{Active: own.ID, Keys: map[string]*vault.KEK{own.ID: own}}, nil
	}
	both := &vault.Keyring{Active: kr.Active, Keys: map[string]*vault.KEK{}}
	for id, k := range kr.Keys {
		both.Keys[id] = k
	}
	if _, taken := both.Keys[own.ID]; !taken {
		old := *own
		old.Retired = true
		both.Keys[own.ID] = &old
	}
	return both, nil
}

func ownCredentialKey(root string, mint bool) (*vault.KEK, error) {
	path := credentialKeyPath(root)
	k, err := readCredentialKey(path)
	if err != nil || k != nil || !mint {
		return k, err
	}
	unlock, err := atomicfile.Lock(path + ".lock")
	if err != nil {
		return nil, err
	}
	defer unlock()
	// Another process may have made it meanwhile, and what it sealed since
	// opens with that one alone.
	if k, err := readCredentialKey(path); err != nil || k != nil {
		return k, err
	}
	kr, err := vault.NewKeyring("own", time.Now())
	if err != nil {
		return nil, err
	}
	if err := atomicfile.Write(path, []byte(vault.EncodeKey(kr.Keys["own"].Key)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return readCredentialKey(path)
}

func readCredentialKey(path string) (*vault.KEK, error) {
	b, err := atomicfile.Read(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	key, err := vault.DecodeKey(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, fmt.Errorf("%s is not a key: %w", path, err)
	}
	// Named by what it is, so something sealed with another install's, or
	// with one since replaced, is said to be that, and not to be damaged.
	sum := sha256.Sum256(append([]byte("quilzo credential key "), key...))
	return &vault.KEK{ID: "own-" + hex.EncodeToString(sum[:6]), Key: key}, nil
}
