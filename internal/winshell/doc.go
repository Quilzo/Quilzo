// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package winshell gives a program on this computer what Windows has for
// one: a folder to stay in, a line in the list of what is installed, an entry
// in the Start menu, from which it can be kept in the taskbar, a word that
// starts it where somebody types commands, a notice at the corner of the
// screen, and a time of the day at which it is started by itself.
//
// All of it is the person's own and needs no administrator. All of it is
// done by asking Windows and not by starting another program, and all of it
// can be taken away again.
package winshell

import (
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Entry is a program in the Start menu.
type Entry struct {
	// ID is what Windows calls it: windows, notices and the place in the
	// taskbar that have the same ID belong together.
	ID string
	// Name is what the person reads.
	Name, About string
	Exe, Args   string
	Icon        string // a file with a picture, or empty for the program's own
}

// Notice is a few words at the corner of the screen.
type Notice struct {
	Title, Text string
	// Link is opened when it is pressed. Only this program's own are taken.
	Link   string
	Button string
}

// Daily is a program started once a day, or again and again, until it has not
// been asked for again in sixty days. Windows forgets it then by itself: a
// program can be taken off a PC in ways that never tell it, as the Microsoft
// Store does, and nobody should have a task for ever that starts what is no
// longer there. So a program that is started asks again.
type Daily struct {
	Name, About  string
	Exe, Args    string
	Hour, Minute int
	// Every is how often it starts again from then on, day and night; 0 is
	// once a day. Windows counts in whole minutes.
	Every time.Duration
}

// Listed is a program on Windows' list of what is installed.
type Listed struct {
	Name, Version, By string
	Folder, Exe       string
	Remove            string // what Exe is told to take it all away
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0xFFFE || r == 0xFFFF {
			return ' '
		}
		return r
	}, s)
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(clean(s)))
	return b.String()
}

// xml is the notice as Windows takes it. It makes no sound: nothing Quilzo
// has to say by itself is worth waking somebody.
func (n Notice) xml() string {
	link, button := "", ""
	if n.Link != "" {
		link = ` activationType="protocol" launch="` + esc(n.Link) + `"`
		if n.Button != "" {
			button = `<actions><action activationType="protocol" arguments="` + esc(n.Link) + `" content="` + esc(n.Button) + `"/></actions>`
		}
	}
	return `<toast` + link + `><visual><binding template="ToastGeneric"><text>` + esc(n.Title) + `</text><text>` + esc(n.Text) +
		`</text></binding></visual>` + button + `<audio silent="true"/></toast>`
}

// dailyDays is how long a daily program is kept without being asked for
// again. Somebody away for a long holiday still finds it when they are back.
const dailyDays = 60

// onClock is how Windows' planner writes a time.
const onClock = "2006-01-02T15:04:05"

// ends reads from a task as Windows gives it back when it is over.
func ends(task string) time.Time {
	_, after, _ := strings.Cut(task, "<EndBoundary>")
	end, _, _ := strings.Cut(after, "<")
	t, _ := time.ParseInLocation(onClock, strings.TrimSpace(end), time.Local)
	return t
}

// xml is the task as Windows' own planner takes it: as the person and with
// no more rights than they have, only while they are signed in, never waking
// the computer, on battery too, and one at a time. Once a day is made up for
// when the computer was off at the time, and is ended after half an hour.
// What comes again and again is not made up for, since the next one is near,
// needs the internet, and is ended before the one after it.
//
// It begins at the next such time and not at today's when that is over, which
// Windows would take for one it missed. Without a zone the times are those
// on the person's clock, in summer and in winter.
func (d Daily) xml(from time.Time) string {
	at := time.Date(from.Year(), from.Month(), from.Day(), d.Hour, d.Minute, 0, 0, time.UTC)
	if h, m, _ := from.Clock(); h > d.Hour || h == d.Hour && m >= d.Minute {
		at = at.AddDate(0, 0, 1)
	}
	start := "<StartBoundary>" + at.Format(onClock) + "</StartBoundary><EndBoundary>" + at.AddDate(0, 0, dailyDays).Format(onClock) + "</EndBoundary><Enabled>true</Enabled>"
	when := "<CalendarTrigger>" + start + "<ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay></CalendarTrigger>"
	late, online, most := true, false, 30
	if every := int(d.Every / time.Minute); every > 0 {
		when = fmt.Sprintf("<TimeTrigger><Repetition><Interval>PT%dM</Interval><StopAtDurationEnd>false</StopAtDurationEnd></Repetition>%s</TimeTrigger>", every, start)
		late, online, most = false, true, max(1, every-1)
	}
	return fmt.Sprintf(`<?xml version="1.0"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<RegistrationInfo><Description>%s</Description></RegistrationInfo>
<Triggers>%s</Triggers>
<Principals><Principal id="Author"><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
<Settings><DeleteExpiredTaskAfter>PT0S</DeleteExpiredTaskAfter><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><StartWhenAvailable>%t</StartWhenAvailable><RunOnlyIfNetworkAvailable>%t</RunOnlyIfNetworkAvailable><WakeToRun>false</WakeToRun><ExecutionTimeLimit>PT%dM</ExecutionTimeLimit><Priority>7</Priority></Settings>
<Actions Context="Author"><Exec><Command>%s</Command><Arguments>%s</Arguments></Exec></Actions>
</Task>`, esc(d.About), when, late, online, most, esc(d.Exe), esc(d.Args))
}

// fileName is a name Windows takes for a file.
func fileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) {
			return '-'
		}
		return r
	}, clean(s))
	if s = strings.TrimRight(strings.TrimSpace(s), ". "); s == "" {
		return "Quilzo"
	}
	return s
}

// withFolder puts a folder at the end of a list of them, as Windows keeps the
// one it looks for commands in, and says whether it was not there yet.
func withFolder(list, dir string) (string, bool) {
	switch {
	case dir == "" || slices.ContainsFunc(strings.Split(list, ";"), func(d string) bool { return sameFolder(d, dir) }):
		return list, false
	case list == "":
		return dir, true
	case strings.HasSuffix(list, ";"): // as some programs leave it, and as it is again afterwards
		return list + dir + ";", true
	}
	return list + ";" + dir, true
}

// withoutFolder takes it out again, and nothing else.
func withoutFolder(list, dir string) (string, bool) {
	was := strings.Split(list, ";")
	is := slices.DeleteFunc(slices.Clone(was), func(d string) bool { return sameFolder(d, dir) })
	return strings.Join(is, ";"), len(is) != len(was)
}

func sameFolder(a, b string) bool {
	plain := func(s string) string { return strings.TrimRight(strings.Trim(strings.TrimSpace(s), `"`), `\/`) }
	return plain(a) != "" && strings.EqualFold(plain(a), plain(b))
}

// lowPower reads what Windows says of the battery: whether the computer runs
// on it, how full it is in percent, where 255 is not known, and whether the
// person, or Windows, has it spared.
func lowPower(plugged, percent, spared byte) bool {
	return spared == 1 || plugged == 0 && percent <= 20
}

// paidLine reads what Windows says of the line to the internet: one with a
// limit, one paid by what goes over it, one that is over its limit or near
// it, and one in another country.
func paidLine(cost uint32) bool { return cost&(0x2|0x4|0x10000|0x40000|0x80000) != 0 }
