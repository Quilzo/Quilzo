// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"sync"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/backup"
	"github.com/quilzo/quilzo/internal/order"
	"github.com/quilzo/quilzo/internal/vault"
)

// Who ordered what, and where they live, is locked on the disk. The key lies
// beside the orders, and is itself locked for the person who uses this computer
// (keyLock): the folder copied to another one, or read by somebody else on this
// one, opens nothing.
//
// It goes into a copy of the web app, because a copy without it would keep
// orders that nobody can ever open. A copy is always locked with a key of its
// own, and there alone this one lies as it is.
const orderKeyFile = "orders/" + order.KeyFile

func orderKeyPath(root string) string { return filepath.Join(ordersDir(root), order.KeyFile) }

// lastOrderKey is the key that was read last. Every order asks for it, and
// Windows is asked only when another one lies there.
var lastOrderKey struct {
	sync.Mutex
	path string
	file []byte
	keys *vault.Keyring
}

// orderKeys gives the key to the book. It lies there twice: a disk that fails can
// leave one small file empty, and with this one every order would be gone.
func orderKeys(root string) order.Keys {
	return func(mint bool) (*vault.Keyring, error) {
		path, twin := orderKeyPath(root), filepath.Join(ordersDir(root), order.KeyTwin)
		lastOrderKey.Lock()
		defer lastOrderKey.Unlock()
		b, err := readOr(path)
		if err != nil {
			return nil, err
		}
		if b != nil && lastOrderKey.path == path && bytes.Equal(lastOrderKey.file, b) {
			return lastOrderKey.keys, nil
		}
		had, err := readOr(twin)
		if err != nil {
			return nil, err
		}
		kr, now := openOrderKey(b)
		if kr == nil {
			// The disk spoiled it, or it is gone: its twin takes its place.
			kr, now = openOrderKey(had)
		}
		if kr == nil {
			if !mint {
				return nil, order.ErrLocked
			}
			// No order is there, so nothing is lost with a key that opens no more.
			if b != nil {
				if err := atomicfile.Replace(path, path+".before"); err != nil {
					return nil, err
				}
			}
			key := make([]byte, vault.KeyBytes)
			_, _ = rand.Read(key)
			if now, err = lockedKey(vault.EncodeKey(key)); err != nil {
				return nil, err
			}
			if err := atomicfile.Write(path, now, 0o600); err != nil {
				return nil, err
			}
			b = now
			kr, _ = openOrderKey(now)
		}
		// On a full disk they are read all the same, and written the next time.
		if !bytes.Equal(b, now) {
			_ = atomicfile.Write(path, now, 0o600)
		}
		if !bytes.Equal(had, now) {
			_ = atomicfile.Write(twin, now, 0o600)
		}
		lastOrderKey.path, lastOrderKey.file, lastOrderKey.keys = path, now, kr
		return kr, nil
	}
}

// readOr is a file, and nothing where there is none.
func readOr(path string) ([]byte, error) {
	b, err := atomicfile.Read(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

// openOrderKey is the key in a file, if it opens here, and the file as it has to
// be: one that came in a copy is locked for this computer now that it is read.
func openOrderKey(b []byte) (*vault.Keyring, []byte) {
	text, plain := string(b), !bytes.HasPrefix(b, []byte(lockedMark))
	if !plain {
		var err error
		if text, err = unlockedKey("", b); err != nil {
			return nil, nil
		}
	}
	key, err := vault.DecodeKey(text)
	if err != nil {
		return nil, nil
	}
	if plain && keyLock() != nil {
		if b, err = lockedKey(vault.EncodeKey(key)); err != nil {
			return nil, nil
		}
	}
	sum := sha256.Sum256(append([]byte("orders key "), key...))
	id := "orders-" + hex.EncodeToString(sum[:6])
	return &vault.Keyring{Active: id, Keys: map[string]*vault.KEK{id: {ID: id, Key: key}}}, b
}

// orderKeyForCopy is the key as it goes into a copy. None where there are no
// orders, or where they do not open here any more, which the screen says:
// everything else is worth a copy still.
func orderKeyForCopy(root string) []backup.Source {
	if !fileExists(orderKeyPath(root)) {
		return nil
	}
	kr, err := orderKeys(root)(false)
	if err != nil {
		return nil
	}
	b := []byte(vault.EncodeKey(kr.Keys[kr.Active].Key) + "\n")
	return []backup.Source{{Path: "store/" + orderKeyFile, Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }}}
}
