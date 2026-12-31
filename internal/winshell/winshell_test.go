// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package winshell

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"
	"time"
)

// whole reads a paper to its end, as Windows will.
func whole(t *testing.T, s string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(s))
	for {
		if _, err := d.Token(); err == io.EOF {
			return
		} else if err != nil {
			t.Fatalf("%v in %s", err, s)
		}
	}
}

func TestANoticeHoldsWhateverAFileIsCalled(t *testing.T) {
	n := Notice{Title: `Tom & "Jerry" <b>`, Text: "a\x00b\x1b[0m\n</text><audio src='x'/>", Link: `quilzo:did"/><action`, Button: "See <them>"}
	s := n.xml()
	whole(t, s)
	for _, bad := range []string{"<b>", "<audio src", "\x00", "\x1b", `did"/>`} {
		if strings.Contains(s, bad) {
			t.Errorf("the notice holds %q: %s", bad, s)
		}
	}
	if !strings.Contains(s, `<audio silent="true"/>`) {
		t.Error("the notice makes a sound")
	}
	if s := (Notice{Title: "a", Text: "b"}).xml(); strings.Contains(s, "protocol") || strings.Contains(s, "actions") {
		t.Errorf("a notice without a link has one: %s", s)
	}
}

func TestADailyTimeIsAskedForWithoutMoreRights(t *testing.T) {
	s := Daily{Name: "Quilzo", About: "Puts <Downloads> in order", Exe: `C:\A & B\Quilzo.exe`, Args: `evening "x"`, Hour: 19, Minute: 5}.
		xml(time.Date(2026, 12, 31, 23, 0, 0, 0, time.FixedZone("Nepal", 20700)))
	whole(t, s)
	for _, want := range []string{"<StartBoundary>2026-12-31T19:05:00<", "<RunLevel>LeastPrivilege<", "<LogonType>InteractiveToken<", "<StartWhenAvailable>true<",
		"<WakeToRun>false<", "<ExecutionTimeLimit>PT30M<", `<Command>C:\A &amp; B\Quilzo.exe<`, "<DisallowStartIfOnBatteries>false<"} {
		if !strings.Contains(s, want) {
			t.Errorf("the task does not say %s: %s", want, s)
		}
	}
}

func TestANameIsOneFileInOneFolder(t *testing.T) {
	for in, want := range map[string]string{"Bills": "Bills", `..\..\Startup\x`: "..-..-Startup-x", "a/b": "a-b", "  ": "Quilzo", "Shop.": "Shop", "a:b": "a-b", "": "Quilzo", "...": "Quilzo"} {
		if got := fileName(in); got != want {
			t.Errorf("%q becomes %q, want %q", in, got, want)
		}
	}
}
