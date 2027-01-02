// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"os"
	"strings"
	"syscall"
	"testing"
)

// A Windows with no English says its faults in its own language. They are told
// in the same plain words as on any other, and nobody reads a file's name.
func TestAFaultIsKnownInWhateverLanguageWindowsHas(t *testing.T) {
	was := inItsWords
	defer func() { inItsWords = was }()
	german := map[syscall.Errno]string{5: "Zugriff verweigert", 1117: "Die Anforderung konnte wegen eines E/A-Gerätefehlers nicht ausgeführt werden."}
	inItsWords = func(n syscall.Errno) string { return german[n] }
	for its, want := range map[string]string{
		`open C:\Users\me\AppData\refs\draft: Zugriff verweigert`:                                  "This computer did not let Quilzo write its files",
		`read C:\a: Die Anforderung konnte wegen eines E/A-Gerätefehlers nicht ausgeführt werden.`: "The disk of this computer did not answer",
	} {
		if said, known := troubleSaid(its); !known || !strings.HasPrefix(said, want) || strings.Contains(said, `C:\`) {
			t.Errorf("%s is told as %q", its, said)
		}
	}
	if said, known := troubleSaid("Das ist etwas anderes"); known {
		t.Errorf("another is told as %q", said)
	}
	// As the system under this test says it, whichever that is.
	inItsWords = was
	no := syscall.EACCES
	if os.PathSeparator == '\\' {
		no = 5
	}
	if said, known := troubleSaid((&os.PathError{Op: "open", Path: "x", Err: no}).Error()); !known || !strings.HasPrefix(said, "This computer did not let") {
		t.Errorf("here it is told as %q", said)
	}
}
