// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/public"
)

// The Design screen says what a browser shows somebody installing the site:
// the screenshots the manifest carries, shown whole; what stops the install
// and what would make it better, each with its setting, since the browser
// says nothing; what each platform gives; and where to open the site to
// install it.
func TestTheDesignScreenSaysWhatInstallingTheSiteOffers(t *testing.T) {
	srv, token := setup(t)
	designFake(srv, map[string]string{})
	wide := strings.Repeat("a", 64)
	srv.SiteInstall = func() public.Install {
		return public.Install{Name: "Gram", Description: "A small press.", Offline: true,
			BaseURL: "https://gram.example",
			Shots: []public.Screenshot{{ID: wide, Wide: true,
				File: media.File{ID: wide, Width: 1280, Height: 720, Alt: "The home page"}}},
			Findings:  []public.AppFinding{{Says: "a phone shows the small install prompt", Setting: "site.screenshots"}},
			Platforms: []public.AppPlatform{{Platform: "Android", Gets: "Install: the small install prompt"}}}
	}
	body := get(t, srv, "/design", token).Body.String()
	for _, want := range []string{
		`id="install"`,
		`<img src="/media/file/` + wide + `" alt="The home page"`,
		`class="media-shot whole"`,
		"It installs; 1 thing would make it better.",
		"a phone shows the small install prompt: <code>site.screenshots</code>",
		`<th scope="row">Android</th><td>Install: the small install prompt</td>`,
		`href="https://gram.example/"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}

	// Stopped, no address: what stops it, and what to set.
	srv.SiteInstall = func() public.Install {
		return public.Install{Findings: []public.AppFinding{{Says: "it has no icon", Setting: "site.icon", Stops: true}}}
	}
	body = get(t, srv, "/design", token).Body.String()
	for _, want := range []string{"Chrome, Edge and Android do not offer to install it.",
		"<strong>Stops the install:</strong> it has no icon: <code>site.icon</code>",
		"<code>site.base_url</code>", "<code>site.name</code>"} {
		if !strings.Contains(body, want) {
			t.Errorf("with nothing set, the screen does not say %q", want)
		}
	}
	if strings.Contains(body, `aria-label="Screenshots in the install dialog"`) {
		t.Error("an empty list of screenshots was drawn")
	}
	// Nothing to change is said as such.
	srv.SiteInstall = func() public.Install { return public.Install{Name: "Gram"} }
	if body = get(t, srv, "/design", token).Body.String(); !strings.Contains(body, "nothing is left to change") {
		t.Error("a site with nothing to change was not said to install")
	}
}
