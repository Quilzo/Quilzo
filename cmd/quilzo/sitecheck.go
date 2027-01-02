// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/public"
)

// `quilzo site check`, and site_check over MCP: whether a browser offers to
// install the site as an app, what stops it, and what each platform gives
// somebody who installs it (public.Install).
//
// The site's own: what /manifest.webmanifest says, which anybody may read,
// and the settings behind it. Not per ref: the manifest is made from the
// settings and the menus, which the draft and the live site share.

// siteCheck is the report, as `--json` and MCP give it.
type siteCheck struct {
	Installable bool                 `json:"installable"`
	BaseURL     string               `json:"base_url"`
	Offline     bool                 `json:"offline"`
	Manifest    public.AppManifest   `json:"manifest"`
	Screenshots map[string]int       `json:"screenshots"`
	Findings    []public.AppFinding  `json:"findings"`
	Platforms   []public.AppPlatform `json:"platforms"`
	// Features are what the app does beyond installing, each with whether
	// it is on and set up (appfeatures.go).
	Features []appFeature `json:"features"`
	// Touch is whether its pages work by touch (sitetouch.go).
	Touch *touchReport `json:"touch"`
	// MemberData is the leak check of the draft, the site the next
	// publish would serve: whether any address shows a member's record
	// to somebody else (leakcheck.go).
	MemberData *leakReport `json:"member_data"`
}

func checkSite(root, tplDir string) (*siteCheck, error) {
	return checkSiteTouching(root, tplDir, true)
}

// checkSiteTouching is checkSite, laying the pages out in a browser to see
// whether they work by touch when touch is set.
func checkSiteTouching(root, tplDir string, touch bool) (*siteCheck, error) {
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, siteOpts{})
	if err != nil {
		return nil, err
	}
	c := siteCheckOf(installOf(root, st))
	c.Features = appFeatures(root, st)
	if c.MemberData, err = checkLeaks(root, "", tplDir); err != nil {
		return nil, err
	}
	c.Touch = &touchReport{Why: "not asked for (--no-touch)", Pages: []touchPage{}}
	if touch {
		exe, _, berr := browserPath(root)
		why := ""
		if berr != nil {
			why = "no browser to lay the pages out in: " + berr.Error()
		}
		c.Touch = checkTouch(context.Background(), exe, why, st.Handler(), touchPaths(c.Manifest))
	}
	return c, nil
}

func siteCheckOf(in public.Install) *siteCheck {
	desktop, phone := in.Count()
	c := &siteCheck{Installable: !in.Stops(), BaseURL: in.BaseURL, Offline: in.Offline,
		Manifest: in.Manifest, Screenshots: map[string]int{"wide": desktop, "narrow": phone},
		Findings: in.Findings, Platforms: in.Platforms}
	if c.Findings == nil {
		c.Findings = []public.AppFinding{}
	}
	return c
}

func siteCheckCmd(root string, args []string) error {
	fs := flag.NewFlagSet("site check", flag.ContinueOnError)
	tplDir := fs.String("templates", "templates", "where the layouts live")
	noTouch := fs.Bool("no-touch", false, "do not lay the pages out in a browser to see whether they work by touch")
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errMisused{errors.New("usage: quilzo site check [--no-touch]")}
	}
	c, err := checkSiteTouching(root, *tplDir, !*noTouch)
	if err != nil {
		return err
	}
	if w.JSON(c) {
		return nil
	}
	printSiteCheck(c)
	return nil
}

func printSiteCheck(c *siteCheck) {
	m := c.Manifest
	if c.Installable {
		w.Human("%sinstalls as an app%s\n", bold, reset)
	} else {
		w.Human("%snot installable in Chrome, Edge or Android%s\n", bold, reset)
	}
	name := m.Name
	if name == "" {
		name = "no name"
	}
	if m.ShortName != "" && m.ShortName != m.Name {
		name += fmt.Sprintf(" (%q on its icon)", m.ShortName)
	}
	w.Human("  %-10s %s, %s, opens at %s\n", "manifest", name, m.Display, m.StartURL)
	var icons []string
	for _, ic := range m.Icons {
		icons = append(icons, strings.TrimSpace(ic.Sizes+" "+ic.Purpose))
	}
	if len(icons) == 0 {
		icons = []string{"none"}
	}
	w.Human("  %-10s %s\n", "icons", strings.Join(icons, ", "))
	w.Human("  %-10s %d wide, %d narrow\n", "pictures", c.Screenshots["wide"], c.Screenshots["narrow"])
	var shortcuts []string
	for _, s := range m.Shortcuts {
		shortcuts = append(shortcuts, s.Name)
	}
	if len(shortcuts) == 0 {
		shortcuts = []string{"none: they are the first menu's top-level pages"}
	}
	w.Human("  %-10s %s\n", "shortcuts", strings.Join(shortcuts, ", "))
	share := "not offered"
	if m.ShareTarget != nil {
		share = "offered, into a form"
	}
	w.Human("  %-10s %s\n", "sharing", share)
	offline := "off"
	if c.Offline {
		offline = "on: the pages read are kept"
	}
	w.Human("  %-10s %s\n", "offline", offline)
	for _, f := range c.Features {
		mark := ""
		if f.On && !f.Ready {
			mark = yellow + "! " + reset
		}
		w.Human("  %-10s %s%s (%s)\n", f.Name, mark, f.Says, f.Setting)
	}
	if t := c.Touch; t != nil {
		mark := ""
		if t.Checked && !t.OK {
			mark = yellow + "! " + reset
		}
		w.Human("  %-10s %s%s\n", "touch", mark, t.Line())
		for _, p := range t.Pages {
			if p.Problem != "" {
				w.Human("    %s: not laid out, %s\n", p.Path, p.Problem)
				continue
			}
			if p.Viewport != "" {
				w.Human("    %s: %s\n", p.Path, p.Viewport)
			}
			for _, s := range p.Small {
				w.Human("    %s: %s is %g by %g pixels\n", p.Path, s.Selector, s.Width, s.Height)
			}
			if p.More > 0 {
				w.Human("    %s: and %d more\n", p.Path, p.More)
			}
			for _, h := range p.Hover {
				w.Human("    %s: %s shows controls on hover alone; give it :focus-within too, or show them\n", p.Path, h)
			}
		}
	}

	if len(c.Findings) == 0 {
		w.Human("\nnothing to change\n")
	} else {
		w.Human("\nto change\n")
		for _, f := range c.Findings {
			mark := "  "
			if f.Stops {
				mark = yellow + "! " + reset
			}
			w.Human("  %s%s (%s)\n", mark, f.Says, f.Setting)
		}
		if !c.Installable {
			w.Human("  %s!%s stops the install in Chrome, Edge and Android\n", yellow, reset)
		}
	}
	w.Human("\nwhat a visitor gets\n")
	for _, p := range c.Platforms {
		w.Human("  %s%s%s: %s\n", bold, p.Platform, reset, p.Gets)
	}
	printLeakReport(c.MemberData)
}

// printLeakReport says what the leak check found, plainly: a publish it
// refuses is said to be refused, with each address.
func printLeakReport(r *leakReport) {
	if r == nil {
		return
	}
	w.Human("\nmembers' records\n")
	switch {
	case r.Skipped != "":
		w.Human("  %s\n", r.Skipped)
	case !r.Refused():
		w.Human("  %sno address shows one to anybody else%s: %d requests, by nobody and by another member, "+
			"with a made-up member's record in %s\n", green, reset, r.Asked, strings.Join(r.Collections, ", "))
	default:
		w.Human("  %s!%s publishing is refused: these show a member's record to somebody who is not that member\n",
			yellow, reset)
		for _, l := range r.Leaks {
			w.Human("    %s, asked by %s (%d): %s\n", l.Address, l.As, l.Status, l.Shows)
		}
		for _, p := range r.Unasked {
			w.Human("    %s, which the site serves and the leak check does not know how to ask\n", p)
		}
	}
}
