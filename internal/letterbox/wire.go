// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox

import "encoding/json"

// Ask is one question of this computer to the letterbox. Every part may be
// left out.
type Ask struct {
	Offer *Offer
	Hours *Hours
	Own   []Own
	// Erase are letters and bookings that are to be gone there.
	Erase []string
	// Shut closes it for good, before it is taken down.
	Shut bool
	// Setup asks for the settings of the bookings it was last given.
	Setup bool
	// Since is the number of the newest letter that is on this computer's
	// disk: a letter up to it is fetched.
	Since int64
	// Max is how many bytes of letters to send, 0 for the usual.
	Max int
	// SeenFrom and SeenBefore are days, YYYY-MM-DD: the counts from the first
	// are wanted, and those before the second are kept here already.
	SeenFrom, SeenBefore string
}

// Got is the answer.
type Got struct {
	V int `json:"v"`
	// Now is its clock, in milliseconds.
	Now int64 `json:"now"`
	// Self names this very letterbox: another one says something else.
	Self string `json:"self"`
	Born int64  `json:"born"`
	Size int64  `json:"size"`
	// Last is the number of the last thing in this answer, and More whether
	// there is more.
	Last int64 `json:"last"`
	More bool  `json:"more"`
	// Old names a part of the question that was older than what is there.
	Old []string `json:"old"`
	// Swept is the number up to which fetched letters are gone there, and
	// Late how many went without being fetched.
	Swept   int64    `json:"swept"`
	Late    int      `json:"late"`
	Offer   int64    `json:"offer"`
	Hours   int64    `json:"hours"`
	Setup   string   `json:"setup"`
	Letters []Letter `json:"letters"`
	Books   []Booked `json:"books"`
	Erased  []string `json:"erased"`
	Seen    []Seen   `json:"seen"`
}

// Letter is something locked, and what is known of it without opening it.
type Letter struct {
	N      int64  `json:"n"`
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Ver    string `json:"ver"`
	Key    uint32 `json:"key"`
	Start  int64  `json:"start"`
	Code   string `json:"code"`
	Number string `json:"number"`
	At     int64  `json:"at"`
	Len    int    `json:"len"`
	// Sealed is the letter itself, Len bytes.
	Sealed []byte `json:"-"`
}

// Booked is a line of the calendar there.
type Booked struct {
	Number  string `json:"number"`
	ID      string `json:"id"`
	N       int64  `json:"n"`
	Service string `json:"service"`
	Start   int64  `json:"start"`
	Minutes int    `json:"minutes"`
	Until   int64  `json:"until"`
	Code    string `json:"code"`
	Blocked int    `json:"blocked"`
	Own     int    `json:"own"`
	By      string `json:"by"`
	// Gone is when it was cancelled, in milliseconds, 0 while it stands.
	Gone int64 `json:"gone"`
}

// Seen is one count of one day.
type Seen struct {
	Day  string `json:"day"`
	What string `json:"what"`
	Name string `json:"name"`
	C    int    `json:"c"`
}

// Own is a booking or a blocked time made on this computer, which stands
// whatever the calendar there says.
type Own struct {
	Number  string `json:"number"`
	ID      string `json:"id"`
	Service string `json:"service"`
	Start   int64  `json:"start"`
	Minutes int    `json:"minutes"`
	Until   int64  `json:"until"`
	Blocked bool   `json:"blocked"`
	Gone    bool   `json:"gone"`
	Key     uint32 `json:"key"`
	Len     int    `json:"len"`
	Sealed  []byte `json:"-"`
}

// Offer is what the pages that are online have: which forms and services are
// taken, and which names are counted.
type Offer struct {
	Rev      int64                   `json:"rev"`
	Set      string                  `json:"set"`
	Origins  []string                `json:"origins"`
	Forms    map[string]FormOffer    `json:"forms"`
	Services map[string]ServiceOffer `json:"services"`
	Pages    []string                `json:"pages"`
	Codes    []string                `json:"codes"`
	// Views is how many visits are counted in a day.
	Views int `json:"views"`
}

// FormOffer is one form: the versions of it that are out there, the newest
// first, and how long an answer may be before it is locked.
type FormOffer struct {
	Ver []string `json:"ver"`
	Max int      `json:"max"`
}

// ServiceOffer is one thing that can be booked.
type ServiceOffer struct {
	Title   string `json:"title"`
	Minutes int    `json:"minutes"`
	Buffer  int    `json:"buffer"`
}

// Hours are the opening hours, day by day, worked out here so that nobody
// there needs to know a time zone.
type Hours struct {
	Rev    int64      `json:"rev"`
	Zone   string     `json:"zone"`
	Notice int        `json:"notice"`
	Ahead  int        `json:"ahead"`
	AtOnce int        `json:"atonce"`
	Paused bool       `json:"paused"`
	Closed []string   `json:"closed"`
	Feed   string     `json:"feed"`
	Setup  string     `json:"setup"`
	Days   []HoursDay `json:"days"`
}

// HoursDay is one day. It is written as a list: the date, its words, the
// spans it is open in minutes of the wall clock, and that day's clock.
type HoursDay struct {
	Date, Words string
	Open        [][2]int
	Clock       []ClockPiece
}

// ClockPiece says that the wall clock shows Wall, in minutes of the day, at
// Unix, and goes on for Long minutes. Use is whether a time of it is offered.
type ClockPiece struct {
	Unix       int64
	Wall, Long int
	Use        bool
}

func (d HoursDay) MarshalJSON() ([]byte, error) {
	open := d.Open
	if open == nil {
		open = [][2]int{}
	}
	clock := make([][4]int64, 0, len(d.Clock))
	for _, c := range d.Clock {
		use := int64(0)
		if c.Use {
			use = 1
		}
		clock = append(clock, [4]int64{c.Unix, int64(c.Wall), int64(c.Long), use})
	}
	return json.Marshal([]any{d.Date, d.Words, open, clock})
}
