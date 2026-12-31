// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
)

// BareFilm is an MP4 film without what else its file says: where it was
// taken, with what and when, and who made it. A telephone writes all of that,
// and the place is often somebody's home. Nothing moves: what is taken out
// becomes empty room of the same length, so the film plays as it did.
//
// told is that the camera wrote something beside the picture all the way
// through, as some sports cameras do with the place. That is left, because
// it cannot be told apart here from what a player needs.
func BareFilm(body []byte) (bare []byte, told bool, err error) {
	f := film{b: append([]byte(nil), body...)}
	if err := f.boxes(0, len(f.b), "", 0); err != nil {
		return nil, false, err
	}
	if !f.moov {
		return nil, false, errFilm
	}
	return f.b, f.told, nil
}

var errFilm = errors.New("is not a whole MP4 film")

type film struct {
	b          []byte
	moov, told bool
}

// c2paBox is what an MP4 has its signed history in, which says that a model
// made it. That is for whoever sees it, and stays.
const c2paBox = "d8fec3d61b0e483c92975828877ec481"

// boxes goes through the boxes in one part of the file, in being the one
// they are in.
func (f *film) boxes(at, end int, in string, deep int) error {
	if deep > 8 {
		return errFilm
	}
	for at < end {
		if end-at < 8 {
			return errFilm
		}
		size, head := uint64(binary.BigEndian.Uint32(f.b[at:])), 8
		kind := string(f.b[at+4 : at+8])
		switch size {
		case 0: // the last one, to the end of the file
			if in != "" {
				return errFilm
			}
			size = uint64(end - at)
		case 1:
			if end-at < 16 {
				return errFilm
			}
			size, head = binary.BigEndian.Uint64(f.b[at+8:]), 16
		}
		if size < uint64(head) || size > uint64(end-at) {
			return errFilm
		}
		next := at + int(size)
		what := f.b[at+head : next]
		switch kind {
		case "udta", "meta":
			f.empty(at, what)
		case "uuid":
			if len(what) < 16 || hex.EncodeToString(what[:16]) != c2paBox {
				f.empty(at, what)
			}
		case "free", "skip":
			clear(what) // what a program had there before is in it still
		case "moov", "trak", "mdia", "moof", "traf":
			f.moov = f.moov || kind == "moov"
			if err := f.boxes(at+head, next, kind, deep+1); err != nil {
				return err
			}
		case "mvhd", "tkhd", "mdhd":
			// When it was made and changed: two numbers of 4 bytes, or of 8.
			n := 8
			if len(what) > 0 && what[0] == 1 {
				n = 16
			}
			if len(what) < 4+n {
				return errFilm
			}
			clear(what[4 : 4+n])
		case "hdlr":
			if in == "mdia" && len(what) >= 12 && string(what[8:12]) == "meta" {
				f.told = true
			}
		}
		at = next
	}
	return nil
}

func (f *film) empty(at int, what []byte) {
	copy(f.b[at+4:], "free")
	clear(what)
}
