// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package analytics

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A day that was counted online is shown with the same screens as one counted
// here, and giving it twice counts nothing twice.
func TestADayCountedOnlineIsKeptWhole(t *testing.T) {
	dir := Online(t.TempDir())
	now := time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC)
	day := func(menu int) Day {
		d := Counted("2027-01-05")
		d.Count("page", "/menu", menu)
		d.Count("page", "/", 2)
		d.Count("from", "www.google.com", 3)
		d.Count("from", "", 4)
		d.Count("code", "poster", 1)
		d.Count("weather", "rain", 9)
		d.Count("page", "/never", -3)
		return d
	}
	for _, menu := range []int{5, 5, 6} {
		if err := Keep(dir, day(menu)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := Read(dir, 2, now)
	if err != nil {
		t.Fatal(err)
	}
	s, d := Summarise(got), got[1]
	if s.Views != 8 || s.Visitors != 7 || d.Pages["/menu"].Views != 6 || len(d.Pages) != 2 ||
		d.Referrers["www.google.com"] != 3 || d.Sources[FromSearch] != 3 || d.Sources[FromNowhere] != 4 || d.Links["poster"] != 1 {
		t.Errorf("%+v", d)
	}
}

// Names and days come from outside: neither is ever a path, and the file does
// not grow without an end.
func TestADayFromOutsideIsBounded(t *testing.T) {
	dir := t.TempDir()
	for _, date := range []string{"", "../../x", "2027-1-5", "2027-02-30"} {
		if err := Keep(filepath.Join(dir, "online"), Counted(date)); err == nil {
			t.Errorf("%q was taken for a day", date)
		}
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("written for no day: %v", left)
	}
	d := Counted("2027-01-05")
	for i := range MaxPaths + 50 {
		d.Count("page", fmt.Sprintf("/p%d\x1b", i), 1)
		d.Count("from", fmt.Sprintf("h%d.example", i), 1)
		d.Count("code", fmt.Sprintf("c%d", i), 1)
	}
	d.Count("page", "/well read", 7)
	if err := Keep(dir, d); err != nil {
		t.Fatal(err)
	}
	got, err := Read(dir, 1, time.Date(2027, 1, 5, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if k := got[0]; len(k.Pages) != MaxPaths || len(k.Referrers) != MaxReferrers || len(k.Links) != MaxLinks || k.Pages["/well read"].Views != 7 {
		t.Errorf("%d pages, %d places, %d links", len(k.Pages), len(k.Referrers), len(k.Links))
	}
}
