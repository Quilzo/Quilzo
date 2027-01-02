// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/quilzo/quilzo/internal/media"
)

// The install check: whether a browser offers to install the site as an
// app, and what each platform gives somebody who does.
//
// # Why
//
// A site installs from its manifest, and a browser that will not install
// it says nothing about why: no prompt appears, and that is all. The rules
// are each browser's own, and the operator, or an agent making the site,
// had a one-line summary that could not say what was missing.
//
// # How
//
// From the manifest this site serves (manifestDoc), read back as a browser
// reads it, and from the settings behind it. Each finding names the setting
// that changes it. The platforms' rules are in the manual, with where each
// comes from: they are the browsers', and they change.

// Install is what a browser offers somebody about to install the site, as
// the operator should see it: the Design screen, `quilzo site check`,
// site_check over MCP and the line `quilzo site` prints all say the same
// thing, from this.
type Install struct {
	Name, Description string
	// Icon is whether site.icon names a picture. Without one the icon is
	// the first letter of the name, drawn here (icon.go).
	Icon bool
	// Offline is whether it keeps the pages read for when the network is
	// gone (site.offline).
	Offline  bool
	Shots    []Screenshot
	Problems []ScreenshotProblem
	// BaseURL is where the site says it is served (site.base_url).
	BaseURL string
	// Manifest is /manifest.webmanifest as a browser reads it.
	Manifest AppManifest
	// Findings are what stands between the site and a good install, the
	// ones that stop it first.
	Findings []AppFinding
	// Platforms are what somebody gets on each.
	Platforms []AppPlatform
}

// AppManifest is the part of the manifest a browser's install reads.
type AppManifest struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	ShortName   string         `json:"short_name"`
	StartURL    string         `json:"start_url"`
	Scope       string         `json:"scope"`
	Display     string         `json:"display"`
	Theme       string         `json:"theme_color"`
	Background  string         `json:"background_color"`
	Icons       []AppIcon      `json:"icons"`
	Shortcuts   []AppShortcut  `json:"shortcuts"`
	ShareTarget map[string]any `json:"share_target"`
}

// AppIcon is one of the manifest's icons.
type AppIcon struct {
	Src     string `json:"src"`
	Sizes   string `json:"sizes"`
	Type    string `json:"type"`
	Purpose string `json:"purpose"`
}

// AppShortcut is a long-press entry on the installed icon.
type AppShortcut struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// AppFinding is one thing to change, and the setting that changes it.
type AppFinding struct {
	Says    string `json:"says"`
	Setting string `json:"setting,omitempty"`
	// Stops is true when, until it changes, Chrome, Edge and Android offer
	// no install.
	Stops bool `json:"stops_install"`
}

// AppPlatform is what somebody gets on one platform.
type AppPlatform struct {
	Platform string `json:"platform"`
	Gets     string `json:"gets"`
}

// Install says what installing the site offers.
func (st *Site) Install() Install {
	in := Install{Name: st.Name, Description: st.Description, Offline: st.Offline, BaseURL: st.BaseURL}
	if st.Media != nil || st.MediaStat != nil {
		_, in.Icon = st.iconFile()
		in.Shots, in.Problems = Screenshots(st.Screenshots, st.stat)
	} else {
		in.Shots, in.Problems = Screenshots(st.Screenshots, nil)
	}
	b, _ := json.Marshal(st.manifestDoc(st.isApp()))
	_ = json.Unmarshal(b, &in.Manifest)
	in.Findings = st.appFindings(in)
	in.Platforms = in.platforms()
	return in
}

// MinInstallIcon is the smallest square icon Chromium installs a site
// with. Its own refusal names it (manifest-missing-suitable-icon,
// minimum-icon-size-in-pixels 144); its documentation asks for 192 and
// 512, which IconSizes offers.
const MinInstallIcon = 144

// largestSquare is the side of the manifest's largest square icon for any
// use, or 0.
func (m AppManifest) largestSquare() int {
	most := 0
	for _, ic := range m.Icons {
		if !strings.Contains(" "+ic.Purpose+" ", " any ") {
			continue
		}
		for _, s := range strings.Fields(ic.Sizes) {
			w, h, ok := strings.Cut(s, "x")
			wi, werr := strconv.Atoi(w)
			hi, herr := strconv.Atoi(h)
			if ok && werr == nil && herr == nil && wi == hi && wi > most {
				most = wi
			}
		}
	}
	return most
}

// hasIcon says whether the manifest has an icon for any use at size.
func (m AppManifest) hasIcon(size int) bool {
	want := fmt.Sprintf("%dx%d", size, size)
	for _, ic := range m.Icons {
		if !strings.Contains(" "+ic.Purpose+" ", " any ") {
			continue
		}
		for _, s := range strings.Fields(ic.Sizes) {
			if s == want {
				return true
			}
		}
	}
	return false
}

// maskable says whether the manifest has an icon Android can shape.
func (m AppManifest) maskable() bool {
	for _, ic := range m.Icons {
		if strings.Contains(" "+ic.Purpose+" ", " maskable ") {
			return true
		}
	}
	return false
}

func (st *Site) appFindings(in Install) []AppFinding {
	var stop, improve []AppFinding
	m := in.Manifest
	if strings.TrimSpace(m.Name) == "" && strings.TrimSpace(m.ShortName) == "" {
		stop = append(stop, AppFinding{Says: "it has no name, which installing needs", Setting: "site.name", Stops: true})
	}
	switch base := strings.TrimSpace(in.BaseURL); {
	case base == "" && st.App:
		improve = append(improve, AppFinding{Says: "it is not online yet, and people install it from its address there"})
	case base == "":
		improve = append(improve, AppFinding{Says: "where it is served is not set, so whether it is " +
			"served over https, which installing needs, is not known", Setting: "site.base_url"})
	default:
		if u, err := url.Parse(base); err == nil && u.Scheme != "https" && !localHost(u.Hostname()) {
			stop = append(stop, AppFinding{Says: "it is served over " + u.Scheme +
				", and a browser installs only what is served over https", Setting: "site.base_url", Stops: true})
		}
	}
	if m.largestSquare() < MinInstallIcon {
		stop = append(stop, AppFinding{Says: st.iconStops(), Setting: "site.icon", Stops: true})
	} else {
		var missing []string
		for _, size := range IconSizes {
			if !m.hasIcon(size) {
				missing = append(missing, strconv.Itoa(size))
			}
		}
		if !in.Icon {
			improve = append(improve, AppFinding{Says: "its icon is the first letter of its name, drawn for it: " +
				"name a picture to have your own", Setting: "site.icon"})
		} else if len(missing) > 0 {
			improve = append(improve, AppFinding{Says: st.iconLacks(missing), Setting: "site.icon"})
		}
	}
	if !m.maskable() {
		improve = append(improve, AppFinding{Says: "Android draws its icon inside a white shape, " +
			"since no icon is made to be shaped (maskable)", Setting: "site.icon_maskable"})
	}
	if strings.TrimSpace(in.Description) == "" {
		improve = append(improve, AppFinding{Says: "the install dialog says nothing about it", Setting: "site.description"})
	}
	desktop, phone := in.Count()
	if desktop == 0 {
		improve = append(improve, AppFinding{Says: "a computer shows the small install prompt: " +
			"no screenshot is wider than tall", Setting: "site.screenshots"})
	}
	if phone == 0 {
		improve = append(improve, AppFinding{Says: "a phone shows the small install prompt: " +
			"no screenshot is taller than wide", Setting: "site.screenshots"})
	}
	for _, p := range in.Problems {
		improve = append(improve, AppFinding{Says: p.String() + ", so it is left out", Setting: "site.screenshots"})
	}
	if !in.Offline {
		improve = append(improve, AppFinding{Says: "offline it shows nothing: the pages read are not kept", Setting: "site.offline"})
	}
	return append(stop, improve...)
}

// iconStops says why a browser installs no site with this icon.
func (st *Site) iconStops() string {
	f, _ := st.iconFile()
	if f.Width != f.Height {
		return fmt.Sprintf("its icon is %d×%d, and installing needs a square one", f.Width, f.Height)
	}
	return fmt.Sprintf("its icon is %d pixels square, and installing needs one of %d or more: "+
		"use a picture at least %d pixels square", f.Width, MinInstallIcon, IconSizes[len(IconSizes)-1])
}

// iconLacks says why there is no icon of the sizes missing, which Chrome's
// install criteria ask for, in terms of the picture.
func (st *Site) iconLacks(missing []string) string {
	sizes := strings.Join(missing, " or ") + " pixels"
	f, _ := st.iconFile()
	if !media.Resizable(f.Format) {
		return fmt.Sprintf("Chrome asks for icons of %d and %d pixels, and its icon is %s, of which "+
			"no copy of %s can be made here: use a PNG", IconSizes[0], IconSizes[1], strings.ToUpper(f.Format), sizes)
	}
	return fmt.Sprintf("Chrome asks for icons of %d and %d pixels, and its icon is %d pixels square, "+
		"so there is none of %s: use a picture at least %d pixels square",
		IconSizes[0], IconSizes[1], f.Width, sizes, IconSizes[len(IconSizes)-1])
}

// localHost is a name a browser installs from without https, for trying a
// site on the machine it runs on.
func localHost(h string) bool {
	return h == "localhost" || h == "127.0.0.1" || h == "::1" || strings.HasSuffix(h, ".localhost")
}

// Stops says whether anything stops Chrome, Edge and Android installing it.
func (in Install) Stops() bool {
	for _, f := range in.Findings {
		if f.Stops {
			return true
		}
	}
	return false
}

func (in Install) platforms() []AppPlatform {
	desktop, phone := in.Count()
	dialog := func(n int) string {
		if n == 0 {
			return "the small install prompt"
		}
		return "the larger install dialog, with " + plural(n, "screenshot")
	}
	shape := "its icon inside a white shape"
	if in.Manifest.maskable() {
		shape = "its icon in the launcher's own shape"
	}
	computer := "Install, from the address bar or the menu: " + dialog(desktop) +
		"; it opens in a window of its own"
	android := "Install: " + dialog(phone) + ", and " + shape
	if in.Stops() {
		computer = "no install offered: only a shortcut that opens the browser"
		android = "no install offered: only a Home screen shortcut that opens the browser"
	}
	if len(in.Manifest.Shortcuts) > 0 {
		computer += "; " + plural(len(in.Manifest.Shortcuts), "shortcut") + " on its icon"
		android += "; " + plural(len(in.Manifest.Shortcuts), "shortcut") + " on its icon"
	}
	if in.Manifest.ShareTarget != nil && !in.Stops() {
		android += "; it is offered in the share sheet"
	}
	return []AppPlatform{
		{Platform: "Chrome and Edge on a computer", Gets: computer},
		{Platform: "Android", Gets: android},
		{Platform: "iPhone and iPad", Gets: "Add to Home Screen, from the Share menu; " +
			"it opens as an app of its own, with no install prompt"},
		{Platform: "Safari on a Mac", Gets: "Add to Dock, from the File menu; it opens in a window of its own"},
		{Platform: "Firefox", Gets: "on Android, a Home screen shortcut that opens the browser; " +
			"on Windows, the site pinned to the taskbar; it does not install from the manifest"},
	}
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
	for _, f := range in.Findings {
		if f.Stops {
			return "not installable in Chrome, Edge or Android: " + f.Says + " (" + f.Setting +
				"); quilzo site check says the rest"
		}
	}
	line := "installs as an app"
	if in.Offline {
		line += " that reads offline"
	}
	if n := len(in.Findings); n > 0 {
		line += fmt.Sprintf("; %s to improve, which quilzo site check names", plural(n, "thing"))
	}
	return line
}
