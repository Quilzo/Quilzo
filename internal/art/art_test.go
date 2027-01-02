// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package art

import (
	"bytes"
	"image/jpeg"
	"testing"
)

// A screen that shows several pictures in little asks for little ones, and
// what it asks for is there.
func TestTheSmallCopyOfAPicture(t *testing.T) {
	for from, want := range map[string]string{
		"/art/table.jpg": "/art/table-640.jpg", "/art/table.night.jpg": "/art/table.night-640.jpg", "/art/table-1000.jpg": "/art/table-640.jpg",
		"/media/mine.jpg": "/media/mine.jpg", "table.jpg": "table.jpg", "/art/none.jpg": "/art/none.jpg", "": "",
	} {
		if got := Small(from); got != want {
			t.Errorf("%q becomes %q", from, got)
		}
	}
	r, ok := Parse(Small("/art/table.jpg"))
	if !ok {
		t.Fatal("it is not an address")
	}
	b, err := Paint(r, Palette{Page: "#eeeeee", First: "#0055aa", Second: "#aa5500"})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := jpeg.DecodeConfig(bytes.NewReader(b)); err != nil || c.Width != 640 {
		t.Errorf("%+v %v", c, err)
	}
}
