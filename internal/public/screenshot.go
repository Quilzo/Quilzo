// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Screenshots of the site, for the dialog a browser shows before it installs
// it.
//
// # Why
//
// Asked to install a site, a browser shows a small prompt: an icon, a name,
// an address, and a button. Given screenshots and a description, Chrome shows
// a larger dialog instead, like a listing in an app store, so somebody can
// see what they are installing before they install it. A Quilzo site already
// had the description, the icon and a window of its own; it had no way to
// name the pictures.
//
// # The rules, and why they are enforced here
//
// The pictures are named in site.screenshots by their media library ids, so
// they are pictures the site already holds and serves, with the description
// every picture here must have, read out as each screenshot's label.
//
// Chrome's own rules decide what it shows (its manifest guide): PNG or JPEG;
// each side between 320 and 3840 pixels; the longer side no more than 2.3
// times the shorter; the same shape for every screenshot of one kind of
// screen; eight at most. A desktop shows only the screenshots marked "wide",
// and Android ignores those. A picture that breaks a rule is not shown, and
// nothing tells the operator why, so the rules are applied here instead:
// what breaks one is left out of the manifest, and Problems says why, where
// the operator sets them (the Design screen, and `quilzo site`'s first lines).
//
// The kind of screen comes from the picture itself: wider than it is tall is
// a desktop's, anything else a phone's. A setting for it would be a second
// statement of what the picture already says, and could contradict it.

// ScreenshotLimit is how many screenshots of one kind of screen Chrome shows.
const ScreenshotLimit = 8

// Screenshot is one picture the install dialog can show.
type Screenshot struct {
	ID   string
	File media.File
	// Wide is a desktop's screenshot; otherwise it is a phone's.
	Wide bool
}

// FormFactor is the manifest's name for the kind of screen.
func (s Screenshot) FormFactor() string {
	if s.Wide {
		return "wide"
	}
	return "narrow"
}

// ScreenshotProblem is a named picture left out, and why.
type ScreenshotProblem struct {
	ID, Why string
}

// String is the problem as a sentence: the start of the id, and why.
func (p ScreenshotProblem) String() string {
	return plaintext.Clip(p.ID, 12, "…") + " " + p.Why
}

// ScreenshotIDs reads site.screenshots: media library ids, separated by
// commas, spaces or both.
func ScreenshotIDs(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
}

// Screenshots sorts the named pictures into those the install dialog can
// show, in the order they were named, and those it cannot, with why.
func Screenshots(ids []string, stat func(id string) (media.File, error)) ([]Screenshot, []ScreenshotProblem) {
	var keep []Screenshot
	var left []ScreenshotProblem
	seen := map[string]bool{}
	// The first screenshot kept for each kind of screen sets its shape.
	first := map[bool]Screenshot{}
	count := map[bool]int{}
	for _, id := range ids {
		if seen[id] {
			left = append(left, ScreenshotProblem{id, "is named twice"})
			continue
		}
		seen[id] = true
		f, why := screenshotFile(id, stat)
		if why != "" {
			left = append(left, ScreenshotProblem{id, why})
			continue
		}
		s := Screenshot{ID: id, File: f, Wide: f.Width > f.Height}
		if lead, ok := first[s.Wide]; ok &&
			s.File.Width*lead.File.Height != lead.File.Width*s.File.Height {
			left = append(left, ScreenshotProblem{id, fmt.Sprintf(
				"is %d×%d, a different shape from %s at %d×%d; every %s screenshot has to be the same shape",
				f.Width, f.Height, plaintext.Clip(lead.ID, 12, ""), lead.File.Width, lead.File.Height, screenName(s.Wide))})
			continue
		}
		if count[s.Wide] == ScreenshotLimit {
			left = append(left, ScreenshotProblem{id, fmt.Sprintf(
				"is a %s screenshot past the first %d, which is as many as a browser shows",
				screenName(s.Wide), ScreenshotLimit)})
			continue
		}
		count[s.Wide]++
		keep = append(keep, s)
		if _, ok := first[s.Wide]; !ok {
			first[s.Wide] = s
		}
	}
	return keep, left
}

// screenshotFile is the picture an id names, or why it cannot be a
// screenshot on its own terms.
func screenshotFile(id string, stat func(string) (media.File, error)) (media.File, string) {
	if !reID.MatchString(id) {
		return media.File{}, "is not a media library id"
	}
	if stat == nil {
		return media.File{}, "cannot be looked up: this site has no media library"
	}
	f, err := stat(id)
	if err != nil {
		return media.File{}, "is not in the media library"
	}
	switch {
	case f.Kind != media.Image:
		return f, "is not a picture"
	case f.Format != "png" && f.Format != "jpeg":
		return f, fmt.Sprintf("is %s; the install dialog shows PNG and JPEG only", strings.ToUpper(f.Format))
	case f.Width <= 0 || f.Height <= 0:
		return f, "has no recorded size"
	}
	long, short := max(f.Width, f.Height), min(f.Width, f.Height)
	switch {
	case short < 320 || long > 3840:
		return f, fmt.Sprintf("is %d×%d; each side has to be between 320 and 3840 pixels", f.Width, f.Height)
	case long*10 > short*23:
		return f, fmt.Sprintf("is %d×%d; the longer side can be at most 2.3 times the shorter", f.Width, f.Height)
	case strings.TrimSpace(f.Alt) == "":
		return f, "has no description, which the dialog reads out as its label; add one in the media library"
	}
	return f, ""
}

func screenName(wide bool) string {
	if wide {
		return "desktop"
	}
	return "phone"
}

// screenshotManifest is the manifest's screenshot list.
func (st *Site) screenshotManifest() []map[string]any {
	if st.Media == nil && st.MediaStat == nil {
		return nil
	}
	keep, _ := Screenshots(st.Screenshots, st.stat)
	out := make([]map[string]any, 0, len(keep))
	for _, s := range keep {
		out = append(out, map[string]any{
			"src":         "/media/" + s.ID,
			"sizes":       fmt.Sprintf("%dx%d", s.File.Width, s.File.Height),
			"type":        s.File.MIME(),
			"form_factor": s.FormFactor(),
			"label":       strings.TrimSpace(s.File.Alt),
		})
	}
	return out
}

// Install is what a browser offers somebody about to install the site, as
// the operator should see it: the Design screen and `quilzo site` say the
// same thing, from this.
type Install struct {
	Name, Description string
	// Icon is whether site.icon names a picture, so the installed app is
	// not a letter on a tile the platform chose.
	Icon bool
	// Offline is whether it keeps the pages read for when the network is
	// gone (site.offline).
	Offline  bool
	Shots    []Screenshot
	Problems []ScreenshotProblem
}

// Install says what installing the site offers.
func (st *Site) Install() Install {
	in := Install{Name: st.Name, Description: st.Description, Offline: st.Offline}
	if st.Media != nil || st.MediaStat != nil {
		_, in.Icon = st.iconFile()
		in.Shots, in.Problems = Screenshots(st.Screenshots, st.stat)
	} else {
		in.Shots, in.Problems = Screenshots(st.Screenshots, nil)
	}
	return in
}

// Count is how many screenshots there are for each kind of screen.
func (in Install) Count() (desktop, phone int) {
	for _, s := range in.Shots {
		if s.Wide {
			desktop++
		} else {
			phone++
		}
	}
	return desktop, phone
}

// Summary is the one line `quilzo site` prints about it.
func (in Install) Summary() string {
	parts := []string{"installable: /manifest.webmanifest"}
	if in.Offline {
		parts = append(parts, "reads offline")
	} else {
		parts = append(parts, "not offline (site.offline)")
	}
	desktop, phone := in.Count()
	switch {
	case desktop+phone == 0:
		parts = append(parts, "a plain install prompt: no screenshots (site.screenshots)")
	default:
		parts = append(parts, fmt.Sprintf("install dialog with %s for a desktop and %s for a phone",
			plural(desktop, "screenshot"), plural(phone, "screenshot")))
	}
	return strings.Join(parts, " · ")
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
