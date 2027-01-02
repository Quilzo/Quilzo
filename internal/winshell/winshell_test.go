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

func TestWhatComesAgainIsNotMadeUpFor(t *testing.T) {
	s := Daily{Name: "Quilzo", About: "Looks", Exe: `C:\A\Quilzo.exe`, Args: "look", Hour: 23, Minute: 55, Every: 15 * time.Minute}.
		xml(time.Date(2027, 1, 1, 23, 40, 0, 0, time.UTC))
	whole(t, s)
	for _, want := range []string{"<StartBoundary>2027-01-01T23:55:00<", "<TimeTrigger><Repetition><Interval>PT15M</Interval>", "<StartWhenAvailable>false<",
		"<WakeToRun>false<", "<ExecutionTimeLimit>PT14M<", "<MultipleInstancesPolicy>IgnoreNew<", "<RunOnlyIfNetworkAvailable>true<", "<RunLevel>LeastPrivilege<"} {
		if !strings.Contains(s, want) {
			t.Errorf("the task does not say %s: %s", want, s)
		}
	}
	if strings.Contains(s, "CalendarTrigger") || strings.Contains(s, "<Duration>") {
		t.Errorf("it ends in the middle of a day: %s", s)
	}
	if end := ends(s); !end.Equal(time.Date(2027, 3, 2, 23, 55, 0, 0, time.Local)) {
		t.Errorf("read back, it ends on %s: %s", end, s)
	}
	for _, s := range []string{"", "<Task/>", "<EndBoundary>", "<EndBoundary>soon</EndBoundary>"} {
		if !ends(s).IsZero() {
			t.Errorf("%q ends on %s", s, ends(s))
		}
	}
	if s := (Daily{}).xml(time.Now()); strings.Contains(s, "Repetition") || !strings.Contains(s, "<RunOnlyIfNetworkAvailable>false<") {
		t.Errorf("once a day is not once a day: %s", s)
	}
}

func TestAFolderComesOntoTheListAndGoesAgain(t *testing.T) {
	const dir = `C:\Users\Asha\AppData\Local\Programs\Quilzo\bin`
	for list, want := range map[string]string{
		"": dir, `C:\a;%USERPROFILE%\b`: `C:\a;%USERPROFILE%\b;` + dir, `C:\a;C:\b;`: `C:\a;C:\b;` + dir + ";", `C:\a;;"C:\b c"`: `C:\a;;"C:\b c";` + dir,
	} {
		got, added := withFolder(list, dir)
		if got != want || !added {
			t.Errorf("%q becomes %q, %v", list, got, added)
		}
		if twice, added := withFolder(got, dir); twice != got || added {
			t.Errorf("it is on the list twice: %q", twice)
		}
		if back, gone := withoutFolder(got, dir); back != list || !gone {
			t.Errorf("%q does not come back: %q, %v", list, back, gone)
		}
	}
	for _, list := range []string{strings.ToUpper(dir) + `\;C:\a`, `C:\a;"` + dir + `"`} {
		if got, added := withFolder(list, dir); added {
			t.Errorf("another way to write it is not seen: %q", got)
		}
		if got, gone := withoutFolder(list, dir); got != `C:\a` || !gone {
			t.Errorf("it stays: %q", got)
		}
	}
	for _, list := range []string{"", `C:\a`, dir + `2;C:\Quilzo\bin`} {
		if got, gone := withoutFolder(list, dir); got != list || gone {
			t.Errorf("%q becomes %q without having it", list, got)
		}
	}
	if got, added := withFolder(`C:\a`, ""); added {
		t.Errorf("no folder is put on the list: %q", got)
	}
}

func TestWhenQuilzoSpares(t *testing.T) {
	for _, c := range []struct {
		plugged, percent, spared byte
		want                     bool
	}{{1, 5, 0, false}, {0, 21, 0, false}, {0, 20, 0, true}, {0, 255, 0, false}, {255, 255, 0, false}, {1, 100, 1, true}, {0, 90, 1, true}} {
		if got := lowPower(c.plugged, c.percent, c.spared); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	for cost, want := range map[uint32]bool{0: false, 1: false, 2: true, 4: true, 0x20001: false, 0x40001: true, 0x10002: true} {
		if got := paidLine(cost); got != want {
			t.Errorf("a line of the kind %#x: %v", cost, got)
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
