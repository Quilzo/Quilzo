// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

import (
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
)

// The number of an order is for people: eight figures, said on the telephone
// and written beside a payment. The last one is worked out from the others, so
// that one wrong figure, or two that changed places, is noticed. It opens
// nothing: who has one has a number and no more. An order is found by its id.

const figures = 8

// damm is the table of H. M. Damm: a check figure that is wrong for every
// single wrong figure and for every two neighbours that changed places.
var damm = [10][10]byte{
	{0, 3, 1, 7, 5, 9, 8, 6, 4, 2},
	{7, 0, 9, 2, 1, 5, 4, 8, 6, 3},
	{4, 2, 0, 6, 8, 7, 1, 3, 5, 9},
	{1, 7, 5, 0, 9, 8, 3, 4, 2, 6},
	{6, 1, 2, 3, 0, 4, 5, 9, 7, 8},
	{3, 6, 7, 4, 2, 0, 9, 5, 8, 1},
	{5, 8, 6, 9, 7, 2, 0, 1, 3, 4},
	{8, 9, 4, 5, 3, 6, 2, 0, 1, 7},
	{9, 4, 3, 8, 6, 1, 7, 2, 0, 5},
	{2, 5, 8, 1, 4, 3, 6, 7, 9, 0},
}

// check is the check figure of some figures, and 0 where the last of them is
// it already.
func check(s string) byte {
	var at byte
	for i := range len(s) {
		at = damm[at][s[i]-'0']
	}
	return at
}

// NewNumber makes one that taken does not know.
func NewNumber(taken func(number string) bool) (string, error) {
	// A shop has a few thousand orders and there are nine million numbers: a
	// hundred that are all taken is a fault, and not bad luck.
	for range 100 {
		n, err := rand.Int(rand.Reader, big.NewInt(9_000_000))
		if err != nil {
			return "", err
		}
		s := new(big.Int).Add(n, big.NewInt(1_000_000)).String()
		s += string(rune('0' + check(s)))
		if !taken(s) {
			return s, nil
		}
	}
	return "", errors.New("no number was free")
}

// ValidNumber says whether a number is one that was ever given out as it is.
func ValidNumber(s string) bool {
	if len(s) != figures || s[0] == '0' {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return check(s) == 0
}

// What is said of a number somebody typed that cannot be one.
var (
	ErrFigures = errors.New("a number has eight figures, such as 4827 1357")
	ErrTypo    = errors.New("one figure is wrong. Look at the number again")
)

// zeros are where the figures begin in the scripts they may be typed in.
var zeros = []rune{'0', '०', '০', '٠', '۰', '０'}

// ReadNumber is a number as somebody types it, with spaces or a line between
// and in the figures of their own script.
func ReadNumber(typed string) (string, error) {
	var b strings.Builder
	for _, r := range typed {
		switch {
		case strings.ContainsRune(" \t\r\n-–./\u00a0\u202f", r):
			continue
		case b.Len() > figures:
			return "", ErrFigures
		}
		found := false
		for _, zero := range zeros {
			if found = r >= zero && r <= zero+9; found {
				b.WriteByte(byte('0' + r - zero))
				break
			}
		}
		if !found {
			return "", ErrFigures
		}
	}
	s := b.String()
	if len(s) != figures {
		return "", ErrFigures
	}
	if !ValidNumber(s) {
		return "", ErrTypo
	}
	return s, nil
}

// SaidNumber is a number in its two groups, as it is read aloud.
func SaidNumber(s string) string {
	if len(s) != figures {
		return s
	}
	return s[:4] + " " + s[4:]
}
