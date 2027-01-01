// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/section"
)

// Each ready beginning is shown as the finished page: in its own look, with
// its own pictures in its colours, and with nothing left to fill in.
func TestEachBeginningIsShownAsTheFinishedPage(t *testing.T) {
	_, b := atTheDesk(t)
	styles := map[string]string{}
	for _, k := range deskKinds() {
		at := samplePath + k.Name
		w := b.do(http.MethodGet, at, nil)
		page := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(page, "<h1") || strings.Contains(page, "[[") {
			t.Fatalf("%s answers %d: %.300s", k.Name, w.Code, page)
		}
		if strings.Contains(page, "<a href") || strings.Contains(strings.Join(reMarkup.FindAllString(page, -1), ""), `href="/about"`) {
			t.Errorf("%s has links that lead nowhere", k.Name)
		}
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'self'") || strings.Contains(page, `"`+siteCSSPath) {
			t.Errorf("%s cannot be shown on the first screen in its own look", k.Name)
		}
		css := b.do(http.MethodGet, at+".css", nil)
		if css.Code != http.StatusOK || len(css.Body.String()) < 1000 {
			t.Errorf("%s has no look of its own", k.Name)
		}
		styles[css.Body.String()] = k.Name
		pictures := reArt.FindAllString(page, -1)
		if len(pictures) == 0 {
			t.Errorf("%s has no picture", k.Name)
		}
		for _, p := range pictures {
			if !strings.Contains(p, "-640.jpg") || !strings.Contains(page, at+p) {
				t.Errorf("%s asks for %s", k.Name, p)
			}
			if w := b.do(http.MethodGet, at+p, nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" {
				t.Errorf("%s: its picture %s answers %d", k.Name, p, w.Code)
			}
		}
	}
	if len(styles) != len(deskKinds()) {
		t.Errorf("%d beginnings have %d looks", len(deskKinds()), len(styles))
	}
	for _, no := range []string{"nothing", "", "business/../../settings", "business/art/../x", "business/art/nothing.jpg"} {
		if w := b.do(http.MethodGet, samplePath+no, nil); w.Code == http.StatusOK {
			t.Errorf("%q answers as a beginning", no)
		}
	}
}

// What is still to be written stands in a picture as a soft line, and not in
// the brackets it is kept in.
func TestABlankIsASoftLineInAPicture(t *testing.T) {
	blank := section.Mark("your <price>")
	got := softBlanks(`<p title="` + "[[your price]]" + `">It costs ` + "[[your price]]" + ` and [this] stays.</p>`)
	if want := `<p title="your price">It costs <span class="to-write">your price</span> and [this] stays.</p>`; got != want {
		t.Errorf("it is\n%s\nand not\n%s (a blank is %q)", got, want, blank)
	}
	if same := `<p>nothing to write</p>`; softBlanks(same) != same {
		t.Error("a page without a blank is changed")
	}
}

// A picture of somebody's own is asked for as it is: only those that come with
// the program have a smaller copy.
func TestOnlyPicturesOfTheProgramAreMadeSmaller(t *testing.T) {
	own := `<img src="/media/abc.jpg" srcset="/media/abc-640.jpg 640w" sizes="50vw">`
	if got := smallPictures(own, "/x"); got != own {
		t.Errorf("it became %s", got)
	}
	if got := smallPictures(`<img src="/art/table.jpg" srcset="/art/table-640.jpg 640w, /art/table.jpg 1600w" sizes="50vw" alt="">`, "/x"); got != `<img src="/x/art/table-640.jpg" alt="">` {
		t.Errorf("it became %s", got)
	}
}
