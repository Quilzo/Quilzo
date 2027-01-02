// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"crypto/hpke"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// A locked letter is one byte for the kind of lock, four for the number
// of the key, 1,665 that only whoever has the key can make use of, and then
// the letter itself (RFC 9180, base mode, with HKDF-SHA384 and AES-256-GCM).
//
// Two locks are on it, P-384 and ML-KEM-1024, and it stays closed as long as
// either of them holds. The first is what has been trusted for twenty years.
// The second is there for the day a quantum computer opens the first: whoever
// keeps a letter until then still cannot read it.
//
// Its length says nothing but roughly how long it is: what is written is
// filled up to the next of a few sizes before it is locked.
const (
	lockKind = 2
	headLen  = 5 + PublicLen
	// PublicLen is how long the public key is, and so is what a letter brings
	// for it: 1,568 bytes for ML-KEM-1024 and 97 for a point of P-384.
	PublicLen = 1568 + 97
	// Over is how much longer a letter is once it is locked.
	Over = headLen + 16

	leastLetter = 1 << 10
	mostLetter  = 64 << 10
	// MostWritten is the most a page sends at once: a line of JSON and a letter.
	MostWritten = 2<<10 + 1 + mostLetter + Over
)

// The kinds of letters.
const (
	KindForm = "form"
	KindBook = "book"
	KindOwn  = "own"
)

// About is what a letter is, as it stands beside the lock where everybody can
// read it. The lock holds only for these very words.
type About struct {
	// Kind is form, book, or own: a booking made on this computer.
	Kind, Name, Ver, ID, Code string
	Start                     int64
}

// words is what the lock is tied to, line by line.
func (a About) words() ([]byte, error) {
	lines := []string{a.Kind, a.Name, "", a.ID, ""}
	switch a.Kind {
	case KindForm:
		lines[2] = a.Ver
	case KindBook:
		lines[2], lines[4] = strconv.FormatInt(a.Start, 10), a.Code
	case KindOwn:
		lines[2] = strconv.FormatInt(a.Start, 10)
	default:
		return nil, fmt.Errorf("%q is no kind of letter", a.Kind)
	}
	for _, l := range lines {
		// With a line end in one, two different letters could be tied to the
		// same words.
		if strings.Contains(l, "\n") {
			return nil, errors.New("a letter is tied to one line of each")
		}
	}
	return []byte(strings.Join(lines, "\n")), nil
}

// theLock is both locks together, as the three parts of HPKE.
func theLock() (hpke.KEM, hpke.KDF, hpke.AEAD) {
	return hpke.MLKEM1024P384(), hpke.HKDFSHA384(), hpke.AES256GCM()
}

// boundTo is what ties a lock to one web app and one of its keys.
func boundTo(app string, n uint32) []byte {
	return []byte("quilzo letter 2\n" + app + "\n" + strconv.FormatUint(uint64(n), 10))
}

// CodeHash is how the code of whoever booked is known outside of the lock. It
// is the one the calendar here keeps (internal/booking).
func CodeHash(code string) string {
	sum := sha256.Sum256([]byte("quilzo booking " + code))
	return hex.EncodeToString(sum[:])
}

// Seal locks a letter as a browser does (js/kem.js).
func Seal(k *Keys, a About, plain []byte) ([]byte, error) {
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
	kem, kdf, aead := theLock()
	to, err := kem.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	enc, with, err := hpke.NewSender(to, kdf, aead, boundTo(k.App, n))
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
	out := binary.BigEndian.AppendUint32([]byte{lockKind}, n)
	return append(append(out, enc...), locked...), nil
}

// Open opens one, and answers ErrLocked for one that is not what a says.
//
// Each of its lines is a part of the lock, so one that was changed there, or
// put in the place of another, does not open. What is inside of a booking is
// held against what stands outside as well: the lock proves only that whoever
// wrote it wrote both.
func Open(k *Keys, a About, sealed []byte) ([]byte, error) {
	words, err := a.words()
	if err != nil || !isSealedLen(len(sealed)) || sealed[0] != lockKind {
		return nil, ErrLocked
	}
	filled := k.unlock(words, sealed)
	if filled == nil {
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

// unlock is what is inside, or nil where no key with the letter's number opens
// it.
func (k *Keys) unlock(words, sealed []byte) []byte {
	n := keyOf(sealed)
	kem, kdf, aead := theLock()
	for _, l := range k.Letters {
		if l.N != n {
			continue
		}
		key, err := kem.NewPrivateKey(l.Private)
		if err != nil {
			continue
		}
		// Never the one step hpke.Open: it asks for no words the lock is tied to.
		with, err := hpke.NewRecipient(sealed[5:headLen], key, kdf, aead, boundTo(k.App, n))
		if err != nil {
			continue
		}
		if filled, err := with.Open(words, sealed[headLen:]); err == nil {
			return filled
		}
	}
	return nil
}

// hasCode says whether the code inside a booking is the one whose hash stands
// outside.
func hasCode(plain []byte, hash string) bool {
	var in struct {
		Code string `json:"code"`
	}
	return json.Unmarshal(plain, &in) == nil && in.Code != "" &&
		subtle.ConstantTimeCompare([]byte(CodeHash(in.Code)), []byte(hash)) == 1
}

// keyOf is the number of the key that a locked letter names.
func keyOf(sealed []byte) uint32 { return binary.BigEndian.Uint32(sealed[1:5]) }

// isSealedLen says whether a locked letter can be that long: there are seven
// sizes.
func isSealedLen(n int) bool {
	for full := leastLetter; full <= mostLetter; full *= 2 {
		if n == full+Over {
			return true
		}
	}
	return false
}
