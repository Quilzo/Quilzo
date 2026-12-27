// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strconv"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/memberdata"
)

// What the leak check looks for in figures and charts. A word planted in a
// record is in no sum, so the numbers planted are looked for too: each as it
// is written, what they come to together, and what is worked out from them.
// A total of so few people is not shown at all, whatever the rules say of
// totals, so none of these is ever on a page that may not show the records.

// leakNumber is what is planted in a field that takes a number, made from
// the word that others get: eight figures, so nothing is it by chance.
func leakNumber(word, field string) string {
	sum := sha256.Sum256([]byte(word + " " + field))
	return strconv.Itoa(10_000_000 + int(binary.BigEndian.Uint32(sum[:4])%89_999_999))
}

// leakNumbers is every number an answer to somebody must not hold: of a field
// of these records they may not read, alone and with the others.
func leakNumbers(c *memberdata.Collection, recs []memberdata.Record, who memberdata.Reader) [][]byte {
	var out [][]byte
	for _, f := range c.Fields {
		if k, _ := c.Gives(f.Name); k != form.Number {
			continue
		}
		var hidden, open []float64
		for _, r := range recs {
			x, err := strconv.ParseFloat(r.Values[f.Name], 64)
			if err != nil {
				continue
			}
			if slices.Contains(c.Reads(r, who), f.Name) {
				open = append(open, x)
			} else {
				hidden = append(hidden, x)
			}
		}
		all := append(slices.Clone(hidden), open...)
		for some := 1; some < 1<<len(all); some++ {
			if some&(1<<len(hidden)-1) == 0 {
				continue // of those they may read alone
			}
			sum, n := 0.0, 0
			for i, x := range all {
				if some&(1<<i) != 0 {
					sum, n = sum+x, n+1
				}
			}
			out = append(out, leakWritten(f, sum)...)
			if n > 1 {
				out = append(out, leakWritten(f, sum/float64(n))...)
			}
		}
	}
	return out
}

// leakWritten is a number in each way a page or a feed would write it: with
// its decimals and without, its thousands apart as each language does (en, de
// and fr stand for all three ways), or as it is kept. One of a few figures is
// left out: it could be anything.
func leakWritten(f form.Field, x float64) [][]byte {
	ways := []string{strconv.FormatFloat(x, 'f', -1, 64)}
	for _, lang := range []string{"en", "de", "fr"} {
		for _, decimals := range []int{-1, 0, memberdata.Few} {
			ways = append(ways, memberdata.Say(x, decimals, "", lang))
		}
		if f.Decimals != nil {
			ways = append(ways, memberdata.Say(x, *f.Decimals, "", lang))
		}
	}
	var out [][]byte
	for _, s := range ways {
		if len(s) >= 8 {
			out = append(out, bytes.ToLower([]byte(s)))
		}
	}
	return out
}
