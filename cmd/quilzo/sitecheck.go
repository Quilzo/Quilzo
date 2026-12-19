// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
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
}

func checkSite(root, tplDir string) (*siteCheck, error) {
	design, err := loadDesign(tplDir)
	if err != nil {
		return nil, fmt.Errorf("nothing to render against: %w", err)
	}
	st, err := siteFor(root, design, siteOpts{})
	if err != nil {
		return nil, err
	}
	return siteCheckOf(st.Install()), nil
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
	pos, err := parseAnywhere(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return errMisused{errors.New("usage: quilzo site check")}
	}
	c, err := checkSite(root, *tplDir)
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
}
