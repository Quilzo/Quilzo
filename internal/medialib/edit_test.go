// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package medialib_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
)

// storedPicture puts a w×h picture with a gradient in a new library.
func storedPicture(t *testing.T, w, h int) (*medialib.Library, media.File) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(x * 3), uint8(y * 5), uint8(x + y), 0xff})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	lib, err := medialib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f, err := media.Accept("wide.png", b.Bytes(), time.Unix(1787000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	f.Alt = "a gradient"
	if err := lib.Put(f, b.Bytes()); err != nil {
		t.Fatal(err)
	}
	// Encoded as the library encodes, as an uploaded picture is: a half
	// turn of the one just stored.
	g, err := lib.Edit(f.ID, media.Edit{Turn: 180}, media.Options{}, "", "dana")
	if err != nil {
		t.Fatal(err)
	}
	return lib, g
}

// An edit that leaves the picture as it was stores nothing.
//
// A 16:9 crop of a 16:9 picture is the picture: the same bytes, so the same
// id. It was stored anyway, under the original's id, with a record naming
// itself as what it was made from, and serving it followed that to itself
// until the server ran out of memory.
func TestAnEditThatChangesNothingStoresNothing(t *testing.T) {
	lib, orig := storedPicture(t, 160, 90)
	_, err := lib.Edit(orig.ID, media.Edit{Aspect: "16:9"}, media.Options{}, "", "dana")
	if !errors.Is(err, medialib.ErrUnchanged) {
		t.Fatalf("a crop to the ratio the picture has: %v", err)
	}
	after, err := lib.Stat(orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.EditOf != orig.EditOf || after.Edit == nil || after.Edit.Turn != 180 || after.Edit.Aspect != "" {
		t.Fatalf("the original's record was rewritten: edit_of %q, edit %+v", after.EditOf, after.Edit)
	}
}

// An edit that comes back to a picture the library holds hands that one
// back as it is.
//
// Four quarter turns are where they started. The fourth was stored over the
// first, whose record then said it was made from the third: each of the four
// was made from another of them, round and round.
func TestAnEditBackToAStoredPictureLeavesItsRecordAlone(t *testing.T) {
	lib, orig := storedPicture(t, 40, 30)
	at := orig
	for i := 0; i < 3; i++ {
		next, err := lib.Edit(at.ID, media.Edit{Turn: 90}, media.Options{}, "", "dana")
		if err != nil {
			t.Fatal(err)
		}
		if next.EditOf != at.ID {
			t.Fatalf("turn %d: edit_of %q, want %q", i+1, next.EditOf, at.ID)
		}
		at = next
	}
	back, err := lib.Edit(at.ID, media.Edit{Turn: 90}, media.Options{}, "", "dana")
	if err != nil {
		t.Fatal(err)
	}
	if back.ID != orig.ID {
		t.Fatalf("four quarter turns came back to %s, not to %s",
			medialib.ShortID(back.ID), medialib.ShortID(orig.ID))
	}
	if back.EditOf != orig.EditOf {
		t.Fatalf("the original now says it was made from %s, not %s",
			medialib.ShortID(back.EditOf), medialib.ShortID(orig.EditOf))
	}
}

// A record naming itself as what it was made from is refused, whoever
// writes it.
func TestAFileIsNotMadeFromItself(t *testing.T) {
	lib, orig := storedPicture(t, 20, 20)
	_, body, err := lib.Get(orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []media.File{{EditOf: orig.ID}, {RenditionOf: orig.ID}} {
		rec := orig
		rec.EditOf, rec.RenditionOf = f.EditOf, f.RenditionOf
		if err := lib.Put(rec, body); err == nil {
			t.Fatalf("stored a file made from itself: edit_of %q rendition_of %q", rec.EditOf, rec.RenditionOf)
		}
	}
}
