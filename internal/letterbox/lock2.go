// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"crypto/hpke"
	"encoding/binary"
	"errors"
	"strconv"
)

// A letter of version 2 is one byte for the kind of lock, four for the number
// of the key, 1,665 that only whoever has the key can make use of, and then
// the letter itself (RFC 9180, base mode, with HKDF-SHA384 and AES-256-GCM).
//
// Two locks are on it, P-384 and ML-KEM-1024, and it stays closed as long as
// either of them holds. The first is what has been trusted for twenty years.
// The second is there for the day a quantum computer opens the first: whoever
// keeps a letter until then still cannot read it.
const (
	lockKind2 = 2
	headLen2  = 5 + lockLen2
	// lockLen2 is how long the public key is, and so is what a letter brings
	// for it: 1,568 bytes for ML-KEM-1024 and 97 for a point of P-384.
	lockLen2 = 1568 + 97
	// over2 is how much longer a letter is once it is locked.
	over2 = headLen2 + 16
)

// theLock2 is both locks together, as the three parts of HPKE.
func theLock2() (hpke.KEM, hpke.KDF, hpke.AEAD) {
	return hpke.MLKEM1024P384(), hpke.HKDFSHA384(), hpke.AES256GCM()
}

// boundTo2 is what ties a lock to one web app and one of its keys.
func boundTo2(app string, n uint32) []byte {
	return []byte("quilzo letter 2\n" + app + "\n" + strconv.FormatUint(uint64(n), 10))
}

// Seal2 locks a letter as a browser does (js/kem.js).
func Seal2(k *Keys2, a About, plain []byte) ([]byte, error) {
	words, err := a.words()
	if err != nil {
		return nil, err
	}
	full := leastLetter
	for full < 4+len(plain) {
		full *= 2
	}
	if full > mostLetter {
		return nil, errors.New("this is too long for one letter")
	}
	n, pub, err := k.Public()
	if err != nil {
		return nil, err
	}
	kem, kdf, aead := theLock2()
	to, err := kem.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	enc, with, err := hpke.NewSender(to, kdf, aead, boundTo2(k.App, n))
	if err != nil {
		return nil, err
	}
	filled := make([]byte, full)
	binary.BigEndian.PutUint32(filled, uint32(len(plain)))
	copy(filled[4:], plain)
	locked, err := with.Seal(words, filled)
	if err != nil {
		return nil, err
	}
	out := binary.BigEndian.AppendUint32([]byte{lockKind2}, n)
	return append(append(out, enc...), locked...), nil
}

// Open2 opens one, and answers ErrLocked for one that is not what a says.
//
// Each of its lines is a part of the lock, so one that was changed there, or
// put in the place of another, does not open. What is inside of a booking is
// held against what stands outside as well: the lock proves only that whoever
// wrote it wrote both.
func Open2(k *Keys2, a About, sealed []byte) ([]byte, error) {
	words, err := a.words()
	if err != nil || !isSealedLen2(len(sealed)) || sealed[0] != lockKind2 {
		return nil, ErrLocked
	}
	n := keyOf(sealed)
	private := k.letterKey(n)
	if private == nil {
		return nil, ErrLocked
	}
	kem, kdf, aead := theLock2()
	key, err := kem.NewPrivateKey(private)
	if err != nil {
		return nil, ErrLocked
	}
	// Never the one step hpke.Open: it asks for no words the lock is tied to.
	with, err := hpke.NewRecipient(sealed[5:headLen2], key, kdf, aead, boundTo2(k.App, n))
	if err != nil {
		return nil, ErrLocked
	}
	filled, err := with.Open(words, sealed[headLen2:])
	if err != nil {
		return nil, ErrLocked
	}
	size := binary.BigEndian.Uint32(filled)
	if uint64(size) > uint64(len(filled)-4) {
		return nil, ErrLocked
	}
	plain := filled[4 : 4+size]
	if a.Kind == KindBook && !hasCode(plain, a.Code) {
		return nil, ErrLocked
	}
	return plain, nil
}

// isSealedLen2 says whether a locked letter can be that long: there are seven
// sizes.
func isSealedLen2(n int) bool {
	for full := leastLetter; full <= mostLetter; full *= 2 {
		if n == full+over2 {
			return true
		}
	}
	return false
}
