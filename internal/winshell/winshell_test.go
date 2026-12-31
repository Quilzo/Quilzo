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
	for _, want := range []string{"<RunLevel>LeastPrivilege<", "<LogonType>InteractiveToken<", "<StartWhenAvailable>true<",
		"<WakeToRun>false<", "<ExecutionTimeLimit>PT30M<", `<Command>C:\A &amp; B\Quilzo.exe<`, "<DisallowStartIfOnBatteries>false<"} {
		if !strings.Contains(s, want) {
			t.Errorf("the task does not say %s: %s", want, s)
		}
	}
}

// A task outlives the program that asked for it, so it has an end that each
// run moves on, and Windows takes it away after.
func TestADailyTimeEndsByItself(t *testing.T) {
	nepal := time.FixedZone("Nepal", 20700)
	for at, want := range map[time.Time][2]string{
		time.Date(2026, 12, 31, 8, 30, 0, 0, nepal):  {"2026-12-31T19:05:00", "2027-03-01T19:05:00"},
		time.Date(2026, 12, 31, 19, 4, 59, 0, nepal): {"2026-12-31T19:05:00", "2027-03-01T19:05:00"},
		// Asked for again by the run itself, or in the evening after it: not
		// once more today.
		time.Date(2026, 12, 31, 19, 5, 0, 0, nepal): {"2027-01-01T19:05:00", "2027-03-02T19:05:00"},
		time.Date(2026, 12, 31, 23, 0, 0, 0, nepal): {"2027-01-01T19:05:00", "2027-03-02T19:05:00"},
	} {
		s := Daily{Name: "Quilzo", Hour: 19, Minute: 5}.xml(at)
		whole(t, s)
		if !strings.Contains(s, "<StartBoundary>"+want[0]+"</StartBoundary><EndBoundary>"+want[1]+"</EndBoundary>") ||
			!strings.Contains(s, "<DeleteExpiredTaskAfter>PT0S<") {
			t.Errorf("asked for at %v, it should go from %s to %s: %s", at, want[0], want[1], s)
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
