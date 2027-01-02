// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"html"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

// wordsOfTheTrade are words that somebody who never made a web page does not
// know, and that stood on these screens.
var wordsOfTheTrade = regexp.MustCompile(`(?i)\b(crop\w*|focal|aspect|percentages?|supersed\w*|succession|draft|commit|16:9|licen[cs]e|decoder|resampl\w*|NaN|validate|sha256|[0-9a-f]{12,})\b`)

// A picture is cut, turned and put in the place of another, and back again,
// each in words anybody knows, and the one it was made from stays as it is.
func TestAPictureIsCutTurnedAndPutInThePlaceOfAnother(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	bring := func(name string, body []byte) string {
		t.Helper()
		_, _, answer := r.sendsFileAs("/media/upload", url.Values{"alt": {"It shows " + name}}, "file", map[string][]byte{name: body})
		m := keptAt.FindStringSubmatch(answer)
		if m == nil {
			t.Fatalf("%s was not kept: %.300s", name, answer)
		}
		return m[1]
	}
	said := func(path string, given url.Values) string {
		t.Helper()
		code, _, page := r.press(path, given)
		words := wordsIn(page)
		if code != http.StatusOK {
			t.Errorf("%s %v answers %d: %.300s", path, given, code, words)
		}
		if w := wordsOfTheTrade.FindString(words); w != "" {
			t.Errorf("%s %v: the screen says %q", path, given, w)
		}
		if m := badNotice.FindStringSubmatch(page); m != nil {
			return "no: " + html.UnescapeString(m[1])
		}
		if m := goodNotice.FindStringSubmatch(page); m != nil {
			return html.UnescapeString(m[1])
		}
		return ""
	}
	shop, door := bring("shop.jpg", fromAPhone(t, 60, 40)), bring("door.png", noise(t, 80, 60))

	// What is not possible is said, and nothing is made.
	box := func(x, y, w, h string) url.Values {
		return url.Values{"id": {shop}, "x": {x}, "y": {y}, "w": {w}, "h": {h}, "keep": {"1"}}
	}
	for _, c := range []struct {
		given url.Values
		says  string
	}{
		{url.Values{"id": {shop}}, "leaves the picture as it is"},
		{url.Values{"id": {shop}, "keep": {"1"}}, "leaves the picture as it is"},
		{box("10", "", "", ""), "all four numbers"},
		{box("a", "b", "c", "d"), "all four numbers"},
		{box("10", "10", "0", "20"), "more than 0"},
		{box("NaN", "0", "50", "50"), "past the edge"},
		{box("0", "0", "NaN", "50"), "past the edge"},
		{box("60", "0", "50", "50"), "past the edge"},
		{box("-5", "0", "50", "50"), "past the edge"},
		{box("0", "0", "1e300", "50"), "past the edge"},
		{box("0", "0", "100", "100"), "leaves the picture as it is"},
	} {
		if got := said("/media/edit", c.given); !strings.HasPrefix(got, "no: ") || !strings.Contains(got, c.says) {
			t.Errorf("%v: %q", c.given, got)
		}
	}
	if _, _, page := r.get("/media"); strings.Count(page, `class="media-card"`) != 2 {
		t.Errorf("there are %d pictures, not 2", strings.Count(page, `class="media-card"`))
	}

	// Shown first, and kept when asked.
	_, _, page := r.press("/media/edit", url.Values{"id": {shop}, "turn": {"90"}, "aspect": {"1:1"}})
	shown := regexp.MustCompile(`src="(/media/edit/preview\?[^"]+)"`).FindStringSubmatch(page)
	if shown == nil || !strings.Contains(page, "Keep this copy") {
		t.Fatalf("the copy is not shown: %.400s", wordsIn(page))
	}
	if code, _, body := r.get(strings.ReplaceAll(shown[1], "&amp;", "&")); code != http.StatusOK {
		t.Errorf("the picture of it answers %d: %.200s", code, body)
	} else if img, _, err := image.Decode(strings.NewReader(body)); err != nil || img.Bounds().Dx() != img.Bounds().Dy() {
		t.Errorf("it is not square: %v", err)
	}
	if got := said("/media/edit", url.Values{"id": {shop}, "turn": {"90"}, "aspect": {"1:1"}, "keep": {"1"}}); !strings.Contains(got, "is here now") || !strings.Contains(got, "“shop.jpg” is as it was") {
		t.Errorf("kept: %q", got)
	}
	if code, _, body := r.get("/media/file/" + shop); code != http.StatusOK {
		t.Errorf("the first one answers %d", code)
	} else if img, _, err := image.Decode(strings.NewReader(body)); err != nil || img.Bounds().Dx() != 40 || img.Bounds().Dy() != 60 {
		t.Errorf("the first one was changed: %v", err)
	}

	// In the place of another: there, back again, and there once more.
	if !r.sends("/change", url.Values{"page": {"index"}, "do": {"picture"}, "path": {"hero.image"}, "value": {"/media/" + shop}}) {
		t.Fatal("it does not go on the page")
	}
	has := func(id string) {
		t.Helper()
		if _, _, page := r.get("/preview/index"); !strings.Contains(page, "/media/"+id) {
			t.Error("the page does not show it")
		}
	}
	for _, c := range [][2]string{{shop, door}, {door, shop}, {shop, door}} {
		if got := said("/media/replace", url.Values{"id": {c[0]}, "with": {c[1]}}); !strings.Contains(got, "in the place of") || !strings.Contains(got, "People see it after you publish") {
			t.Errorf("replaced: %q", got)
		}
		has(c[1])
	}
	if got := said("/media/replace", url.Values{"id": {shop}, "with": {door}}); !strings.Contains(got, "No page shows “shop.jpg”") {
		t.Errorf("once more: %q", got)
	}
	gone := strings.Repeat("0", 64)
	for _, c := range []struct{ id, with, says string }{
		{door, door, "the same one"}, {door, "", "Choose"}, {door, gone, "not here any more"}, {gone, door, "not here any more"},
	} {
		if got := said("/media/replace", url.Values{"id": {c.id}, "with": {c.with}}); !strings.HasPrefix(got, "no: ") || !strings.Contains(got, c.says) {
			t.Errorf("%.8s by %.8s: %q", c.id, c.with, got)
		}
	}
	has(door)

	// One that moves stands still when it is cut, which is said first.
	var moves bytes.Buffer
	two := []color.Color{color.Black, color.White}
	a, b := image.NewPaletted(image.Rect(0, 0, 9, 9), two), image.NewPaletted(image.Rect(0, 0, 9, 9), two)
	b.SetColorIndex(1, 1, 1)
	if err := gif.EncodeAll(&moves, &gif.GIF{Image: []*image.Paletted{a, b}, Delay: []int{9, 9}}); err != nil {
		t.Fatal(err)
	}
	if _, _, page := r.get("/media/edit?id=" + bring("wave.gif", moves.Bytes())); !strings.Contains(page, "the copy stands still") {
		t.Error("nobody is told that the copy does not move")
	}
	r.end(t)
}

// Somebody else's picture may be shown until a day, and that day is the last
// one it is published on: today still counts, yesterday does not.
func TestAPictureIsShownUntilItsLastDayIsOver(t *testing.T) {
	r := insideStudio(t, t.TempDir())
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea House"}})
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	_, _, answer := r.sendsFileAs("/media/upload", url.Values{"alt": {"The view from the hill"}}, "file", map[string][]byte{"view.png": b.Bytes()})
	m := keptAt.FindStringSubmatch(answer)
	if m == nil {
		t.Fatalf("it was not kept: %.300s", answer)
	}
	if !r.sends("/change", url.Values{"page": {"index"}, "do": {"picture"}, "path": {"hero.image"}, "value": {"/media/" + m[1]}}) {
		t.Fatal("it does not go on the page")
	}
	until := func(day time.Time) {
		t.Helper()
		code, _, page := r.press("/media/rights", url.Values{"id": {m[1]}, "licence": {"bought"}, "holder": {"Somebody else"}, "until": {day.Format(time.DateOnly)}})
		if code != http.StatusOK || badNotice.MatchString(page) {
			t.Fatalf("%d %.400s", code, wordsIn(page))
		}
		if !strings.Contains(page, `value="`+day.Format(time.DateOnly)+`"`) {
			t.Errorf("the screen does not show %s again", day.Format(time.DateOnly))
		}
	}
	// Not over midnight, where today would be another day than a moment ago.
	if now := time.Now(); now.Hour() == 23 && now.Minute() > 57 {
		time.Sleep(3 * time.Minute)
	}
	until(time.Now())
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("on its last day: %d %.400s", code, said)
	}
	until(time.Now().AddDate(0, 0, -1))
	r.press("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"The day after."}})
	_, _, page := r.get("/review")
	said := wordsIn(page)
	if shownNow.MatchString(page) || !strings.Contains(said, "The day until which you may show a picture is over.") || !strings.Contains(said, "“view.png”") {
		t.Errorf("the day after: %.500s", said)
	}
	if w := wordsOfTheTrade.FindString(said); w != "" {
		t.Errorf("the day after, the screen says %q", w)
	}
	r.end(t)
}
