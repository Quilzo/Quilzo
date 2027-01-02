// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"math"
	"regexp"
	"strconv"
	"testing"
)

// TestTheNameBeginsWithTheMark: the Q the name is drawn with is the middle of
// the mark's own strokes. Two drawings of one letter that are kept apart by
// hand are two letters before long.
func TestTheNameBeginsWithTheMark(t *testing.T) {
	number := regexp.MustCompile(`-?\d+(?:\.\d+)?`)
	of := func(d string) []float64 {
		var out []float64
		for _, s := range number.FindAllString(d, -1) {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, v)
		}
		return out
	}
	same := func(what string, got, want float64) {
		if math.Abs(got-want) > 0.011 {
			t.Errorf("%s is %.3f in the name and %.3f in the mark", what, got, want)
		}
	}
	// M x y A r r 0 1 1 x y A cap … x y A r r 0 1 0 x y A cap … x y Z
	shape, line := of(MarkLoop), of(markLoopLine)
	if len(shape) != 30 || len(line) != 9 {
		t.Fatalf("the loop is %d numbers and its line %d; this test no longer reads them", len(shape), len(line))
	}
	same("the loop's start, across", line[0], (shape[0]+shape[21])/2)
	same("the loop's start, down", line[1], (shape[1]+shape[22])/2)
	same("the loop's size", line[2], (shape[2]+shape[16])/2)
	same("the loop's end, across", line[7], (shape[7]+shape[14])/2)
	same("the loop's end, down", line[8], (shape[8]+shape[15])/2)
	shape, line = of(MarkTail), of(markTailLine)
	if len(shape) != 20 || len(line) != 4 {
		t.Fatalf("the tail is %d numbers and its line %d; this test no longer reads them", len(shape), len(line))
	}
	same("the tail's start, across", line[0], (shape[0]+shape[11])/2)
	same("the tail's start, down", line[1], (shape[1]+shape[12])/2)
	same("the tail's end, across", line[2], (shape[2]+shape[9])/2)
	same("the tail's end, down", line[3], (shape[3]+shape[10])/2)
}
