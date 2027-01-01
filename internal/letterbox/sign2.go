// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strconv"
)

// SignKey is what this computer signs its questions with. There are two
// signatures on each, of P-384 and of ML-DSA-87, and the letterbox wants both
// (js/sign2.js): somebody who can forge one of them is still not this computer.
type SignKey struct {
	// P384 is the number a key of P-384 is, and MLDSA what one of ML-DSA-87 is
	// made from.
	P384  []byte `json:"p384"`
	MLDSA []byte `json:"mldsa87"`
}

// What both halves together are long. The public one stands in the settings of
// the letterbox, where Cloudflare takes 5 KB of text, and the signature in the
// head of a question, where it takes 128 KB in all.
const (
	point384 = 97
	ecdsaLen = 96
	// SignPublicLen is how long SignKey.Public is.
	SignPublicLen = point384 + mldsa.MLDSA87PublicKeySize
	signLen       = ecdsaLen + mldsa.MLDSA87SignatureSize
)

// signFor is what a signature of ML-DSA is for. None made for anything else
// fits here.
var signFor = &mldsa.Options{Context: "quilzo pc 2"}

// newSignKey makes one.
func newSignKey() (SignKey, error) {
	a, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		return SignKey{}, err
	}
	b, err := mldsa.GenerateKey(mldsa.MLDSA87())
	if err != nil {
		return SignKey{}, err
	}
	number, err := a.Bytes()
	return SignKey{P384: number, MLDSA: b.Bytes()}, err
}

func (s SignKey) halves() (*ecdsa.PrivateKey, *mldsa.PrivateKey, error) {
	a, err := ecdsa.ParseRawPrivateKey(elliptic.P384(), s.P384)
	if err != nil {
		return nil, nil, err
	}
	b, err := mldsa.NewPrivateKey(mldsa.MLDSA87(), s.MLDSA)
	return a, b, err
}

// Public is what the letterbox checks with: the point of P-384 and then the
// key of ML-DSA-87. It is nil for a key that is none.
func (s SignKey) Public() []byte {
	a, b, err := s.halves()
	if err != nil {
		return nil
	}
	point, err := a.PublicKey.Bytes()
	if err != nil {
		return nil
	}
	return append(point, b.PublicKey().Bytes()...)
}

// signed is what is signed of a question: for which web app it is, when it was
// asked, and the sum of all it says.
func signed(app, at string, body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte("quilzo pc 2\n" + app + "\n" + at + "\n" + hex.EncodeToString(sum[:]))
}

// Question signs one that is asked at that time, in milliseconds. What it gives
// goes into the head of the question as it is: 6,300 letters, the signature of
// P-384 (the numbers r and s) and then the one of ML-DSA-87.
func (s SignKey) Question(app string, at int64, body []byte) (string, error) {
	a, b, err := s.halves()
	if err != nil {
		return "", err
	}
	words := signed(app, strconv.FormatInt(at, 10), body)
	sum := sha512.Sum384(words)
	x, y, err := ecdsa.Sign(rand.Reader, a, sum[:])
	if err != nil {
		return "", err
	}
	out := make([]byte, ecdsaLen, signLen)
	x.FillBytes(out[:ecdsaLen/2])
	y.FillBytes(out[ecdsaLen/2:])
	more, err := b.Sign(nil, words, signFor)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(append(out, more...)), nil
}

// IsQuestion says whether a question came from the computer with that public
// key, as the letterbox does (js/sign2.js). Both signatures have to be right.
func IsQuestion(pub []byte, app, at string, body []byte, sign string) bool {
	got, err := base64.StdEncoding.DecodeString(sign)
	if err != nil || len(got) != signLen || len(pub) != SignPublicLen {
		return false
	}
	a, err := ecdsa.ParseUncompressedPublicKey(elliptic.P384(), pub[:point384])
	if err != nil {
		return false
	}
	b, err := mldsa.NewPublicKey(mldsa.MLDSA87(), pub[point384:])
	if err != nil {
		return false
	}
	words := signed(app, at, body)
	sum := sha512.Sum384(words)
	x, y := new(big.Int).SetBytes(got[:ecdsaLen/2]), new(big.Int).SetBytes(got[ecdsaLen/2:ecdsaLen])
	return mldsa.Verify(b, words, got[ecdsaLen:], signFor) == nil && ecdsa.Verify(a, sum[:], x, y)
}
