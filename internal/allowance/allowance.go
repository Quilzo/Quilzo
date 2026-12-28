// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package allowance

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// What is used of a day at Cloudflare, in words.
//
// Its free plan gives an account so much each day, from midnight UTC, and a
// site that has used one of them up answers nobody until the next
// (developers.cloudflare.com/durable-objects/platform/pricing). Each part
// counts its own (cloud/used.js); here they are held against what there is.

// Used is what one part has used today.
type Used struct {
	Day     string `json:"day"`
	Asked   int64  `json:"asked"`
	Awake   int64  `json:"ms"`
	Read    int64  `json:"read"`
	Written int64  `json:"written"`
	Size    int64  `json:"size"`
}

// What the free plan gives an account each day, and of space at all times.
const (
	freeAsked   = 100_000
	freeAwake   = 13_000 * 1000 * 1000 / 128 // 13,000 gigabyte-seconds, each part holding 128 MB, in milliseconds
	freeRead    = 5_000_000
	freeWritten = 100_000
	freeSize    = 5 << 30
	freeOneSize = 1 << 30
)

// Meter is how a day stands.
type Meter struct {
	// Percent is of whichever is nearest its end, and Again when the day's
	// begin again.
	Percent int
	Again   time.Time
	Lines   []MeterLine
}

// MeterLine is one of what there is so much of.
type MeterLine struct {
	What, Says string
	Percent    int
	// Lasting is space, which no new day gives back.
	Lasting bool
}

// Near is whether the day's may not last.
func (m Meter) Near() bool { return m.Percent >= 80 }

// Full is whether there is no more of something.
func (m Meter) Full() bool { return m.Percent >= 100 }

// Measure is the parts' use on the day now is in.
func Measure(b []byte, now time.Time) (Meter, error) {
	var parts []Used
	if err := json.Unmarshal(b, &parts); err != nil {
		return Meter{}, fmt.Errorf("what is used today could not be read: %w", err)
	}
	now = now.UTC()
	var all Used
	biggest := int64(0)
	for _, p := range parts {
		all.Size += p.Size
		biggest = max(biggest, p.Size)
		if p.Day != now.Format(time.DateOnly) {
			continue
		}
		all.Asked += p.Asked
		all.Awake += p.Awake
		all.Read += p.Read
		all.Written += p.Written
	}
	share := func(n, of int64) int { return int(min(999, n*100/of)) }
	hours := time.Duration(all.Awake) * time.Millisecond
	m := Meter{Again: now.Truncate(24 * time.Hour).Add(24 * time.Hour), Lines: []MeterLine{
		{What: "Time awake", Percent: share(all.Awake, freeAwake), Says: fmt.Sprintf("%s of about %d hours", spell(hours), int(time.Duration(freeAwake)*time.Millisecond/time.Hour))},
		{What: "Requests", Percent: share(all.Asked, freeAsked), Says: fmt.Sprintf("%s of %s", thousands(all.Asked), thousands(freeAsked))},
		{What: "Changes written", Percent: share(all.Written, freeWritten), Says: fmt.Sprintf("%s of %s", thousands(all.Written), thousands(freeWritten))},
		{What: "Things read", Percent: share(all.Read, freeRead), Says: fmt.Sprintf("%s of %s", thousands(all.Read), thousands(freeRead))},
		{What: "Space", Percent: max(share(all.Size, freeSize), share(biggest, freeOneSize)), Lasting: true, Says: megabytes(all.Size) + " of files, pages and records"},
	}}
	for _, l := range m.Lines {
		m.Percent = max(m.Percent, l.Percent)
	}
	return m, nil
}

func spell(d time.Duration) string {
	if d < time.Hour {
		return fmt.Sprintf("%d minutes", int(d.Round(time.Minute)/time.Minute))
	}
	return fmt.Sprintf("%.1f hours", d.Hours())
}

func megabytes(n int64) string {
	if n < 1<<20 {
		return "Under 1 MB"
	}
	return thousands(n>>20) + " MB"
}

func thousands(n int64) string {
	s := []byte(fmt.Sprint(n))
	for i := len(s) - 3; i > 0; i -= 3 {
		s = slices.Insert(s, i, ',')
	}
	return string(s)
}
