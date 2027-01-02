// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/vault"
	"github.com/quilzo/quilzo/internal/winkeep"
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
// key beside what it seals can, except on Windows, which locks the key itself
// (keyLock); the store's keyring is for that, and takes over when there is
// one.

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
	b, err := atomicfile.Read(path)
	if err == nil {
		var text string
		switch text, err = unlockedKey(path, b); {
		case errors.Is(err, errLockedElsewhere) && !mint:
			// Nothing sealed with it opens here, and each thing says so itself.
			return nil, nil
		case errors.Is(err, errLockedElsewhere):
			if err := atomicfile.Replace(path, path+".other"); err != nil {
				return nil, err
			}
			err = os.ErrNotExist
		default:
			b = []byte(text)
		}
	}
	if errors.Is(err, os.ErrNotExist) && !mint {
		return nil, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		if b, err = atomicfile.Kept(path, 0o600, func() ([]byte, error) {
			kr, err := vault.NewKeyring("own", time.Now())
			if err != nil {
				return nil, err
			}
			return lockedKey(vault.EncodeKey(kr.Keys["own"].Key))
		}); err == nil {
			var text string
			text, err = unlockedKey(path, b)
			b = []byte(text)
		}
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
	sum := sha256.Sum256(append([]byte("credentials.key "), key...))
	return &vault.KEK{ID: "own-" + hex.EncodeToString(sum[:6]), Key: key}, nil
}

// On Windows the key itself is locked for the person who uses the computer, as
// the connection to Cloudflare is (internal/winkeep): the folder copied to
// another computer, or read by somebody else on this one, opens nobody's
// account.
var keyLock = func() *winkeep.Keep {
	if runtime.GOOS != "windows" {
		return nil
	}
	return winkeep.New("")
}

// lockedMark begins a key that is locked so, and no key made here does.
const lockedMark = "locked:"

var errLockedElsewhere = errors.New("this key was locked by somebody else, or on another computer")

// lockedKey is a key as it is written down.
func lockedKey(text string) ([]byte, error) {
	lock := keyLock()
	if lock == nil {
		return []byte(text + "\n"), nil
	}
	sealed, err := lock.Seal([]byte(text))
	if err != nil {
		return nil, err
	}
	return []byte(lockedMark + base64.StdEncoding.EncodeToString(sealed) + "\n"), nil
}

// unlockedKey is a key as it was before that. One written by an earlier Quilzo
// is locked now that it is read.
func unlockedKey(path string, b []byte) (string, error) {
	text, locked := strings.CutPrefix(strings.TrimSpace(string(b)), lockedMark)
	lock := keyLock()
	if !locked {
		if lock != nil {
			if to, err := lockedKey(text); err == nil {
				_ = atomicfile.Write(path, to, 0o600)
			}
		}
		return text, nil
	}
	sealed, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return "", fmt.Errorf("%s is not whole: %w", path, err)
	}
	if lock == nil {
		return "", errLockedElsewhere
	}
	plain, err := lock.Open(sealed)
	if err != nil {
		return "", errLockedElsewhere
	}
	return string(plain), nil
}
