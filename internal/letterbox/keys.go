// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"crypto/ed25519"
	"errors"
	"time"
)

// LetterKey is one key that letters are locked to.
type LetterKey struct {
	N       uint32    `json:"n"`
	Private []byte    `json:"private"`
	Made    time.Time `json:"made"`
}

// Keys are what one web app's letters are opened with, the newest last, and
// what this computer signs its questions to the letterbox with.
type Keys struct {
	App     string             `json:"app"`
	Letters []LetterKey        `json:"letters"`
	Sign    ed25519.PrivateKey `json:"sign"`
}

var errNotYet = errors.New("not made yet")

// NewKeys makes the keys of a web app.
func NewKeys(app string) (*Keys, error) { return nil, errNotYet }

// LoadKeys reads them from a file that lock sealed.
func LoadKeys(file string, lock Locker) (*Keys, error) { return nil, errNotYet }

// Save writes them, sealed.
func (k *Keys) Save(file string, lock Locker) error { return errNotYet }

// Public is the key in use, as a browser is given it.
func (k *Keys) Public() (n uint32, pub []byte, err error) { return 0, nil, errNotYet }

// Renew makes a new key for letters, and with signToo a new one to sign with.
func (k *Keys) Renew(now time.Time, signToo bool) error { return errNotYet }

// ForBackup is what goes into an encrypted copy: all but the key to sign with,
// which belongs to one computer.
func (k *Keys) ForBackup() ([]byte, error) { return nil, errNotYet }

// FromBackup reads that, with a new key to sign with.
func FromBackup(b []byte) (*Keys, error) { return nil, errNotYet }
