// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package winshell gives a program on this computer what Windows has for
// one: a folder to stay in, a line in the list of what is installed, an entry
// in the Start menu, from which it can be kept in the taskbar, a notice at
// the corner of the screen, and a time of the day at which it is started by
// itself.
//
// All of it is the person's own and needs no administrator. All of it is
// done by asking Windows and not by starting another program, and all of it
// can be taken away again.
package winshell

import (
	"encoding/xml"
	"fmt"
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

// Daily is a program started once a day, until it has not been asked for
// again in sixty days. Windows forgets it then by itself: a program can be
// taken off a PC in ways that never tell it, as the Microsoft Store does, and
// nobody should have a task for ever that starts what is no longer there. So
// a program that is started asks again.
type Daily struct {
	Name, About  string
	Exe, Args    string
	Hour, Minute int
	// Every is how often it starts again from then on, through the day; 0 is
	// once a day.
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

// xml is the task as Windows' own planner takes it: as the person and with
// no more rights than they have, only while they are signed in, once more
// when the computer was off at the time, never waking it, on battery too,
// and ended after half an hour.
//
// It begins at the next such time and not at today's when that is over, which
// Windows would take for one it missed. Without a zone the times are those
// on the person's clock, in summer and in winter.
func (d Daily) xml(from time.Time) string {
	at := time.Date(from.Year(), from.Month(), from.Day(), d.Hour, d.Minute, 0, 0, time.UTC)
	if h, m, _ := from.Clock(); h > d.Hour || h == d.Hour && m >= d.Minute {
		at = at.AddDate(0, 0, 1)
	}
	const clock = "2006-01-02T15:04:05"
	return fmt.Sprintf(`<?xml version="1.0"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<RegistrationInfo><Description>%s</Description></RegistrationInfo>
<Triggers><CalendarTrigger><StartBoundary>%s</StartBoundary><EndBoundary>%s</EndBoundary><Enabled>true</Enabled><ScheduleByDay><DaysInterval>1</DaysInterval></ScheduleByDay></CalendarTrigger></Triggers>
<Principals><Principal id="Author"><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>
<Settings><DeleteExpiredTaskAfter>PT0S</DeleteExpiredTaskAfter><MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy><DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries><StopIfGoingOnBatteries>false</StopIfGoingOnBatteries><StartWhenAvailable>true</StartWhenAvailable><WakeToRun>false</WakeToRun><ExecutionTimeLimit>PT30M</ExecutionTimeLimit><Priority>7</Priority></Settings>
<Actions Context="Author"><Exec><Command>%s</Command><Arguments>%s</Arguments></Exec></Actions>
</Task>`, esc(d.About), at.Format(clock), at.AddDate(0, 0, dailyDays).Format(clock), esc(d.Exe), esc(d.Args))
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
