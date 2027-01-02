// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winkeep

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestWhatIsSealedOpensAndIsNotShown(t *testing.T) {
	k := New(filepath.Join(t.TempDir(), "not", "there", "yet"))
	for _, plain := range [][]byte{[]byte("a key"), {0}, bytes.Repeat([]byte("long "), 40000)} {
		was := bytes.Clone(plain)
		one, err := k.Seal(plain)
		if err != nil {
			t.Fatal(err)
		}
		two, err := k.Seal(plain)
		if err != nil {
			t.Fatal(err)
		}
		if len(plain) > 1 && bytes.Contains(one, plain[:5]) || bytes.Equal(one, two) || !bytes.Equal(plain, was) {
			t.Error("the seal shows what is in it, or that it is the same")
		}
		for range 2 {
			if got, err := k.Open(one); err != nil || !bytes.Equal(got, plain) {
				t.Fatal(got, err)
			}
		}
		for _, at := range []int{0, len(one) / 2, len(one) - 1} {
			bad := bytes.Clone(one)
			bad[at] ^= 1
			if got, err := k.Open(bad); err == nil && !bytes.Equal(got, plain) {
				t.Errorf("changed at %d, it opens as something else", at)
			}
		}
		if _, err := k.Open(one[:len(one)/2]); err == nil {
			t.Error("half of it opens")
		}
	}
	for _, none := range [][]byte{nil, {}} {
		if _, err := k.Seal(none); err == nil {
			t.Error("nothing was sealed")
		}
		if _, err := k.Open(none); err == nil {
			t.Error("nothing opened")
		}
	}
}
