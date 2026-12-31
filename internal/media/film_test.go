// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
)

func box(kind string, parts ...[]byte) []byte {
	in := bytes.Join(parts, nil)
	return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(in)+8)), kind...), in...)
}

// What a telephone writes into a film beside the picture does not go with it,
// and nothing in the file moves.
func TestAFilmDoesNotSayWhereItWasTaken(t *testing.T) {
	when := []byte{0, 0, 0, 0, 0xE5, 1, 2, 3, 0xE5, 1, 2, 4, 0, 0, 0, 90}
	long := append([]byte{1, 0, 0, 0}, bytes.Repeat([]byte{0xE7}, 16)...)
	mark, _ := hex.DecodeString(c2paBox)
	hdlr := func(kind string) []byte { return box("hdlr", make([]byte, 8), []byte(kind), make([]byte, 12)) }
	picture := []byte("the picture itself, udta meta and all")
	big := append(append(binary.BigEndian.AppendUint32(nil, 1), "mdat"...), binary.BigEndian.AppendUint64(nil, uint64(16+len(picture)))...)
	big = append(big, picture...)
	made := bytes.Join([][]byte{
		box("ftyp", []byte("isom")),
		box("moov", box("mvhd", when), box("udta", box("\xa9xyz", []byte("+27.7172+085.3240/"))),
			box("trak", box("tkhd", long), box("udta", []byte("a telephone")), box("mdia", box("mdhd", when), hdlr("vide"))),
			box("meta", []byte("com.apple.quicktime.location.ISO6709 +27.7172"))),
		box("uuid", bytes.Repeat([]byte{7}, 16), []byte("xmp says Dana")),
		box("uuid", mark, []byte("made by a model")),
		box("free", []byte("Dana's flat")),
		big,
	}, nil)
	bare, told, err := BareFilm(made)
	if err != nil || told {
		t.Fatal(told, err)
	}
	if len(bare) != len(made) || !bytes.HasSuffix(bare, big) || !bytes.Equal(made[:12], bare[:12]) {
		t.Error("something moved")
	}
	for _, gone := range []string{"27.71", "Dana", "telephone", "\xE5\x01\x02", "\xE7\xE7", "\xa9xyz"} {
		if strings.Contains(string(bare), gone) {
			t.Errorf("it still says %q", gone)
		}
	}
	for _, stays := range []string{"made by a model", "vide", "\x00\x00\x00\x5a"} {
		if !strings.Contains(string(bare), stays) {
			t.Errorf("%q is gone, and is needed", stays)
		}
	}
	if !bytes.Contains(made, []byte("+27.7172")) {
		t.Error("what was handed in was changed")
	}
	if again, _, err := BareFilm(bare); err != nil || !bytes.Equal(again, bare) {
		t.Error("done twice it is another film")
	}
	if _, told, err := BareFilm(box("moov", box("trak", box("mdia", hdlr("meta"))))); err != nil || !told {
		t.Error("a camera's own track is not noticed", err)
	}
	for name, bad := range map[string][]byte{
		"nothing": nil, "words": []byte("no film at all"), "no moov": box("ftyp", []byte("isom")),
		"cut off": made[:len(made)-3], "a box too long": append(binary.BigEndian.AppendUint32(nil, 900), "moov"...),
		"a box too short":     append(binary.BigEndian.AppendUint32(nil, 3), "moov1234"...),
		"too long to count":   append(append(binary.BigEndian.AppendUint32(nil, 1), "moov"...), bytes.Repeat([]byte{0xFF}, 8)...),
		"a head with no time": box("moov", box("mvhd", []byte{0})),
	} {
		if _, _, err := BareFilm(bad); err == nil {
			t.Errorf("%s is a film", name)
		}
	}
	deep := box("trak")
	for range 40 {
		deep = box("trak", deep)
	}
	if _, _, err := BareFilm(box("moov", deep)); err == nil {
		t.Error("boxes in boxes without end")
	}
}

func FuzzBareFilm(f *testing.F) {
	f.Add(box("moov", box("udta", []byte("x")), box("trak", box("tkhd", make([]byte, 20)))))
	f.Fuzz(func(t *testing.T, b []byte) {
		if bare, _, err := BareFilm(b); err == nil && len(bare) != len(b) {
			t.Error("the length changed")
		}
	})
}
