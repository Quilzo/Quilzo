// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// A Go program as WebAssembly holds a table that finds the function an address
// is in: a record of twenty bytes for every 4096 addresses. Each function is
// given 65,536 addresses there, so its number is written sixteen times over,
// with sixteen zeros after each. In a program of 27,000 functions that is eight
// megabytes that say 0, 1, 2, 3. So it is left out of the file, and part.js
// writes it into the program's memory before the program runs.
const (
	recordSize = 20
	perFunc    = 16
	fewest     = 1000 // functions; anything shorter is not that table
)

// table says where the table goes and how many functions it is for.
type table struct{ At, Funcs uint32 }

func (t table) size() int { return int(t.Funcs) * perFunc * recordSize }

// fill is what part.js does, for the check that the two agree.
func (t table) fill() []byte {
	b := make([]byte, t.size())
	for i := range int(t.Funcs) * perFunc {
		binary.LittleEndian.PutUint32(b[i*recordSize:], uint32(i/perFunc))
	}
	return b
}

type segment struct {
	at   uint32
	data []byte
}

const (
	// gap is how many zeros in a row are left out rather than written: a new
	// segment takes about eight bytes to begin.
	gap = 16
	// mostSegments is what browsers and the platform take in one program.
	mostSegments = 100_000
	// mostMemory is more than any program of ours begins with.
	mostMemory = 256 << 20
)

// slim is the program without the table, and where the table was.
func slim(program []byte) ([]byte, table, error) {
	const dataSection = 11
	if len(program) < 8 || !bytes.Equal(program[:4], []byte("\x00asm")) {
		return nil, table{}, errors.New("not a WebAssembly program")
	}
	r := reader{b: program, i: 8}
	for r.i < len(program) && r.err == nil {
		from := r.i
		id := r.byte()
		body := r.bytes(int(r.uint()))
		if id != dataSection || r.err != nil {
			continue
		}
		segs, err := readSegments(body)
		if err != nil {
			return nil, table{}, err
		}
		m, err := memory(segs)
		if err != nil {
			return nil, table{}, err
		}
		t := findTable(m)
		if t.Funcs == 0 {
			return nil, table{}, errors.New("the table of functions is not in this program: " +
				"Go lays it out otherwise now, and slim.go is to be written again")
		}
		clear(m[t.At:][:t.size()])
		segs = segmentsOf(m)
		if len(segs) > mostSegments {
			return nil, table{}, fmt.Errorf("the program's data comes in %d pieces, and %d is the most", len(segs), mostSegments)
		}
		section := writeSegments(segs)
		out := append([]byte{}, program[:from]...)
		out = append(out, dataSection)
		out = binary.AppendUvarint(out, uint64(len(section)))
		out = append(out, section...)
		return append(out, program[r.i:]...), t, nil
	}
	if r.err != nil {
		return nil, table{}, r.err
	}
	return nil, table{}, errors.New("the program holds no data")
}

// memory is what the segments come to once the program is loaded: Go leaves
// long runs of zeros out of them, as memory begins as zeros.
func memory(segs []segment) ([]byte, error) {
	var size uint64
	for _, s := range segs {
		size = max(size, uint64(s.at)+uint64(len(s.data)))
	}
	if size > mostMemory {
		return nil, errors.New("the program's data reaches further than any of ours")
	}
	m := make([]byte, size)
	for _, s := range segs {
		copy(m[s.at:], s.data)
	}
	return m, nil
}

// segmentsOf is memory without its long runs of zeros.
func segmentsOf(m []byte) []segment {
	var segs []segment
	for i := 0; i < len(m); {
		if m[i] == 0 {
			i++
			continue
		}
		from, end := i, i+1 // end is after the last byte that is not zero
		for i++; i < len(m) && i-end < gap; i++ {
			if m[i] != 0 {
				end = i + 1
			}
		}
		segs = append(segs, segment{uint32(from), m[from:end]})
		i = end
	}
	return segs
}

// findTable is where in memory the table is, and for how many functions.
func findTable(m []byte) table {
	const each = perFunc * recordSize
	records := func(n uint32) []byte {
		b := make([]byte, recordSize)
		binary.LittleEndian.PutUint32(b, n)
		return bytes.Repeat(b, perFunc)
	}
	// The end of one function's records and the beginning of the next's, far
	// enough in that the numbers are not to be met by chance.
	i := bytes.Index(m, append(records(fewest-1), records(fewest)...))
	start := i - (fewest-1)*each
	if i < 0 || start < 0 || start%4 != 0 {
		return table{}
	}
	t := table{At: uint32(start)}
	for at := start; at+each <= len(m) && bytes.Equal(m[at:at+each], records(t.Funcs)); at += each {
		t.Funcs++
	}
	if t.Funcs < fewest {
		return table{}
	}
	return t
}

func readSegments(body []byte) ([]segment, error) {
	r := reader{b: body}
	segs := make([]segment, 0, 64)
	for range r.uint() {
		if mode := r.uint(); mode != 0 && r.err == nil {
			return nil, fmt.Errorf("a data segment of kind %d, which Go did not write before", mode)
		}
		if r.byte() != 0x41 { // i32.const
			return nil, errors.New("a data segment whose place is worked out")
		}
		at := uint32(r.int())
		if r.byte() != 0x0b { // end
			return nil, errors.New("a data segment whose place is worked out")
		}
		segs = append(segs, segment{at, r.bytes(int(r.uint()))})
		if r.err != nil {
			return nil, r.err
		}
	}
	return segs, r.err
}

func writeSegments(segs []segment) []byte {
	out := binary.AppendUvarint(nil, uint64(len(segs)))
	for _, s := range segs {
		out = append(out, 0, 0x41)
		out = appendInt(out, int32(s.at))
		out = append(out, 0x0b)
		out = binary.AppendUvarint(out, uint64(len(s.data)))
		out = append(out, s.data...)
	}
	return out
}

// appendInt writes a signed number as WebAssembly does.
func appendInt(b []byte, v int32) []byte {
	for {
		c := byte(v & 0x7f)
		v >>= 7
		if v == 0 && c&0x40 == 0 || v == -1 && c&0x40 != 0 {
			return append(b, c)
		}
		b = append(b, c|0x80)
	}
}

type reader struct {
	b   []byte
	i   int
	err error
}

func (r *reader) byte() byte {
	if r.err != nil || r.i >= len(r.b) {
		r.err = errors.New("the program ends in the middle")
		return 0
	}
	r.i++
	return r.b[r.i-1]
}

func (r *reader) bytes(n int) []byte {
	if r.err != nil || n < 0 || n > len(r.b)-r.i {
		r.err = errors.New("the program ends in the middle")
		return nil
	}
	r.i += n
	return r.b[r.i-n : r.i]
}

func (r *reader) uint() uint64 {
	var v uint64
	for s := 0; s < 64; s += 7 {
		c := r.byte()
		v |= uint64(c&0x7f) << s
		if c < 0x80 {
			return v
		}
	}
	r.err = errors.New("a number that is too long")
	return 0
}

func (r *reader) int() int32 {
	var v int64
	for s := 0; s < 35; s += 7 {
		c := r.byte()
		v |= int64(c&0x7f) << s
		if c < 0x80 {
			if c&0x40 != 0 {
				v |= -1 << (s + 7)
			}
			return int32(v)
		}
	}
	r.err = errors.New("a number that is too long")
	return 0
}
