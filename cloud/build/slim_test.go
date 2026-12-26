// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"math/rand/v2"
	"testing"
)

func program(segs []segment) []byte {
	b := append([]byte("\x00asm\x01\x00\x00\x00"), 1, 1, 0) // a section before
	s := writeSegments(segs)
	b = append(b, 11)
	b = binary.AppendUvarint(b, uint64(len(s)))
	b = append(b, s...)
	return append(b, 0, 3, 2, 'x', 'y') // and one after
}

// loaded is a program's memory as it begins.
func loaded(t *testing.T, p []byte) []byte {
	t.Helper()
	r := reader{b: p, i: 8}
	for r.i < len(p) {
		id := r.byte()
		body := r.bytes(int(r.uint()))
		if r.err != nil {
			t.Fatal(r.err)
		}
		if id != 11 {
			continue
		}
		segs, err := readSegments(body)
		if err != nil {
			t.Fatal(err)
		}
		m, err := memory(segs)
		if err != nil {
			t.Fatal(err)
		}
		return append(m, make([]byte, 4<<20-len(m))...)
	}
	return nil
}

func TestAProgramWithoutItsTableIsTheSameOnceItIsFilledIn(t *testing.T) {
	noise := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(rand.Uint32()) | 1
		}
		return b
	}
	for _, funcs := range []uint32{fewest + 1, 5000} {
		tab := table{Funcs: funcs}
		data := append(append(noise(4096), tab.fill()...), noise(777)...)
		// Half as Go writes it, in tiny pieces, and half as one.
		half := 4096 + len(tab.fill())/2
		segs := []segment{{64, noise(100)}}
		for _, s := range segmentsOf(data[:half]) {
			segs = append(segs, segment{s.at + 8192, s.data})
		}
		before := program(append(segs, segment{8192 + uint32(half), data[half:]}, segment{3 << 20, noise(50)}))
		after, got, err := slim(before)
		if err != nil {
			t.Fatal(err)
		}
		if got.At != 8192+4096 || got.Funcs != funcs {
			t.Fatalf("found %+v", got)
		}
		if len(before)-len(after) < tab.size()/2 {
			t.Errorf("%d bytes were taken out of %d", len(before)-len(after), tab.size())
		}
		m := loaded(t, after)
		if bytes.Equal(m, loaded(t, before)) {
			t.Error("the table is still there")
		}
		copy(m[got.At:], got.fill())
		if !bytes.Equal(m, loaded(t, before)) {
			t.Error("filled in, the memory is not what it was")
		}
	}
}

func TestWhatIsNotAsExpectedIsRefusedAndNotGuessedAt(t *testing.T) {
	short := table{Funcs: fewest / 2}
	for name, p := range map[string][]byte{
		"no table":         program([]segment{{0, make([]byte, 9000)}}),
		"a short one":      program([]segment{{0, short.fill()}}),
		"not a program":    []byte("hello, there"),
		"cut in half":      program([]segment{{0, make([]byte, 9000)}})[:400],
		"nothing at all":   nil,
		"without data":     []byte("\x00asm\x01\x00\x00\x00"),
		"an odd place":     program([]segment{{1, table{Funcs: 2000}.fill()}}),
		"far away":         program([]segment{{1 << 30, []byte("x")}}),
		"a number too far": append([]byte("\x00asm\x01\x00\x00\x00\x0b"), bytes.Repeat([]byte{0xff}, 12)...),
	} {
		if _, _, err := slim(p); err == nil {
			t.Errorf("%s: taken", name)
		}
	}
}

func TestNumbersAreWrittenAsTheyAreRead(t *testing.T) {
	for _, v := range []int32{0, 1, 63, 64, 127, 128, 8191, 8192, 1 << 20, 1<<31 - 1, -1, -64, -65, -1 << 31} {
		r := reader{b: appendInt(nil, v)}
		if got := r.int(); got != v || r.err != nil || r.i != len(r.b) {
			t.Errorf("%d came back as %d (%v)", v, got, r.err)
		}
	}
}
