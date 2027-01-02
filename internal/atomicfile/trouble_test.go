// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package atomicfile

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"
)

// What the disk refused is told of in words, however many hands the error has
// been through, and what was refused for another reason is not.
func TestTroubleIsTheDisksAlone(t *testing.T) {
	for _, no := range noRoom {
		err := fmt.Errorf("cannot store it: %w", &os.PathError{Op: "write", Path: "/a/b", Err: no})
		if got := Trouble(err.Error()); !strings.Contains(got, "no room left") || strings.Contains(got, "/a/b") {
			t.Errorf("%v is told as %q", err, got)
		}
	}
	for _, no := range inTheWay {
		err := &os.PathError{Op: "rename", Path: `C:\a`, Err: no}
		if got := Trouble(err.Error()); !strings.Contains(got, "Another program has a file") || strings.Contains(got, `C:\`) {
			t.Errorf("%v is told as %q", err, got)
		}
	}
	for _, other := range []string{"", "the page needs a title", syscall.EINVAL.Error(), syscall.ENOENT.Error()} {
		if got := Trouble(other); got != "" {
			t.Errorf("%q is told as %q", other, got)
		}
	}
	if len(noRoom) == 0 {
		t.Error("no error is a full disk")
	}
}
