// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package winkeep

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// keyFile is beside what is sealed, and read by nobody but its owner.
func (k *Keep) keyFile() string { return filepath.Join(k.dir, "connection.key") }

// Seal locks plain with the key in the folder, which is made the first time.
func (k *Keep) Seal(plain []byte) ([]byte, error) {
	if len(plain) == 0 {
		return nil, errEmpty
	}
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return nil, err
	}
	key, err := atomicfile.Kept(k.keyFile(), 0o600, func() ([]byte, error) {
		b := make([]byte, 32)
		_, _ = rand.Read(b) // which never fails: Go ends the program first
		return []byte(hex.EncodeToString(b) + "\n"), nil
	})
	if err != nil {
		return nil, err
	}
	with, err := sealer(key)
	if err != nil {
		return nil, err
	}
	return with.Seal(nil, nil, plain, []byte(purpose)), nil
}

// Open gives back what Seal was given.
func (k *Keep) Open(sealed []byte) ([]byte, error) {
	if len(sealed) == 0 {
		return nil, errEmpty
	}
	key, err := atomicfile.Read(k.keyFile())
	if err != nil {
		return nil, err
	}
	with, err := sealer(key)
	if err != nil {
		return nil, err
	}
	return with.Open(nil, nil, sealed, []byte(purpose))
}

// sealer is AES-256-GCM, with the number used once made anew for each seal and
// kept in it.
func sealer(key []byte) (cipher.AEAD, error) {
	b, err := hex.DecodeString(strings.TrimSpace(string(key)))
	if err != nil || len(b) != 32 {
		return nil, errors.New("the file with the key is damaged")
	}
	block, err := aes.NewCipher(b)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
