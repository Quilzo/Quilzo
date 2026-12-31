// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"bytes"
	"encoding/binary"
)

// maxPoints is the largest picture a page is given. A small file can say it
// is a wall of a thousand million points, and the page would try.
const maxPoints = 60_000_000

// points is how many points a picture has, as its first bytes say, or 0.
func points(b []byte) int64 {
	be16 := func(at int) int64 {
		if at+2 > len(b) {
			return 0
		}
		return int64(binary.BigEndian.Uint16(b[at:]))
	}
	le := func(at, n int) int64 {
		var v int64
		for i := n - 1; i >= 0; i-- {
			if at+i >= len(b) {
				return 0
			}
			v = v<<8 | int64(b[at+i])
		}
		return v
	}
	switch {
	case bytes.HasPrefix(b, []byte("\x89PNG")):
		if len(b) < 24 {
			return 0
		}
		w, h := int64(binary.BigEndian.Uint32(b[16:])), int64(binary.BigEndian.Uint32(b[20:]))
		if w > 1<<20 || h > 1<<20 {
			return maxPoints + 1
		}
		return w * h
	case bytes.HasPrefix(b, []byte("GIF8")):
		return le(6, 2) * le(8, 2)
	case bytes.HasPrefix(b, []byte("RIFF")) && len(b) > 30:
		switch string(b[12:16]) {
		case "VP8X":
			return (le(24, 3) + 1) * (le(27, 3) + 1)
		case "VP8L":
			v := le(21, 4)
			return (v&0x3fff + 1) * (v>>14&0x3fff + 1)
		}
		return (le(26, 2) & 0x3fff) * (le(28, 2) & 0x3fff)
	case bytes.HasPrefix(b, []byte{0xFF, 0xD8}):
		for at := 2; at+9 < len(b); {
			if b[at] != 0xFF {
				return 0
			}
			switch m := b[at+1]; {
			case m == 0xFF:
				at++
				continue
			case m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC:
				return be16(at+5) * be16(at+7)
			}
			at += 2 + int(be16(at+2))
		}
	}
	return 0
}
