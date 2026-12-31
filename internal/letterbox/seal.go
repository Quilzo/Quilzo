// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

// About is what a letter is, as it stands beside the lock where everybody can
// read it. The lock holds only for these very words.
type About struct {
	// Kind is form, book, or own: a booking made on this computer.
	Kind, Name, Ver, ID, Code string
	Start                     int64
}

// Seal locks a letter as a browser does.
func Seal(k *Keys, a About, plain []byte) ([]byte, error) { return nil, errNotYet }

// Open opens one, and answers ErrLocked for one that is not what a says.
func Open(k *Keys, a About, sealed []byte) ([]byte, error) { return nil, errNotYet }
