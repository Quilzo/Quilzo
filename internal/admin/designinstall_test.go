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
// the screenshots the manifest carries, shown whole, and each picture it
// leaves out with why, since the browser would leave it out in silence; and
// where to open the site to install it.
func TestTheDesignScreenSaysWhatInstallingTheSiteOffers(t *testing.T) {
	srv, token := setup(t)
	designFake(srv, map[string]string{})
	wide := strings.Repeat("a", 64)
	srv.SiteInstall = func() (public.Install, string) {
		return public.Install{Name: "Gram", Description: "A small press.", Offline: true,
			Shots: []public.Screenshot{{ID: wide, Wide: true,
				File: media.File{ID: wide, Width: 1280, Height: 720, Alt: "The home page"}}},
			Problems: []public.ScreenshotProblem{{ID: strings.Repeat("b", 64),
				Why: "is GIF; the install dialog shows PNG and JPEG only"}}}, "https://gram.example"
	}
	body := get(t, srv, "/design", token).Body.String()
	for _, want := range []string{
		`id="install"`,
		`<img src="/media/file/` + wide + `" alt="The home page"`,
		`class="media-shot whole"`,
		"1 screenshot for a desktop and 0 screenshots for a phone",
		"a phone shows the small prompt",
		"Keeps the pages read on a device",
		"bbbbbbbbbbbb… is GIF; the install dialog shows PNG and JPEG only",
		`href="https://gram.example/"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the screen does not show %q", want)
		}
	}

	// Nothing named, no address: the small prompt, and what to set.
	srv.SiteInstall = func() (public.Install, string) { return public.Install{}, "" }
	body = get(t, srv, "/design", token).Body.String()
	for _, want := range []string{"The small prompt", "<code>site.screenshots</code>",
		"<code>site.base_url</code>", "<code>site.icon</code>", "<code>site.offline</code>"} {
		if !strings.Contains(body, want) {
			t.Errorf("with nothing set, the screen does not say %q", want)
		}
	}
	if strings.Contains(body, `aria-label="Screenshots in the install dialog"`) {
		t.Error("an empty list of screenshots was drawn")
	}
}
