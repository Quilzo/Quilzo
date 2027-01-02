// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import (
	"fmt"
	"testing"
)

// What a person is told a file may be is what it may be.
func TestTheSizesSaidAreTheSizesTaken(t *testing.T) {
	if want := fmt.Sprintf("A picture can be %d MB, and a film, a sound or a document %d MB.", maxImage>>20, maxDocument>>20); Sizes != want {
		t.Errorf("it says %q, and it is %q", Sizes, want)
	}
	for _, f := range formats {
		if want := int64(maxImage); f.Kind == Image && f.MaxBytes != want {
			t.Errorf("%s may be %d", f.MIME, f.MaxBytes)
		}
	}
}
