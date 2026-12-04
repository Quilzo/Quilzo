// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/media"
)

// shotLibrary is a media library of pictures with the given shapes, named
// by a 64-character id made from a letter.
type shotLibrary map[string]media.File

func (l shotLibrary) add(c byte, format string, kind media.Kind, w, h int, alt string) string {
	id := strings.Repeat(string(c), 64)
	l[id] = media.File{ID: id, Format: format, Kind: kind, Width: w, Height: h, Alt: alt}
	return id
}

func (l shotLibrary) stat(id string) (media.File, error) {
	if f, ok := l[id]; ok {
		return f, nil
	}
	return media.File{}, errors.New("no such file")
}

// The install dialog's rules are Chrome's, applied before Chrome would
// silently drop a picture: each one left out says why, and the kind of
// screen comes from the picture's own shape.
func TestScreenshotsKeepToTheInstallDialogsRules(t *testing.T) {
	lib := shotLibrary{}
	wide := lib.add('a', "png", media.Image, 1280, 720, "The home page")
	tall := lib.add('b', "jpeg", media.Image, 720, 1280, "The home page on a phone")
	gif := lib.add('c', "gif", media.Image, 1280, 720, "Moving")
	small := lib.add('d', "png", media.Image, 300, 200, "Small")
	long := lib.add('e', "png", media.Image, 3000, 1000, "Long")
	bare := lib.add('f', "png", media.Image, 1280, 720, "")
	shape := lib.add('0', "png", media.Image, 1600, 1000, "Another shape")
	film := lib.add('1', "mp4", media.Video, 1280, 720, "A film")
	unknown := strings.Repeat("9", 64)

	keep, left := Screenshots([]string{wide, tall, gif, small, long, bare, shape, film,
		unknown, "nonsense", wide}, lib.stat)

	if len(keep) != 2 || keep[0].ID != wide || keep[0].FormFactor() != "wide" ||
		keep[1].ID != tall || keep[1].FormFactor() != "narrow" {
		t.Fatalf("kept %+v", keep)
	}
	want := map[string]string{
		gif:        "PNG and JPEG only",
		small:      "between 320 and 3840",
		long:       "2.3 times",
		bare:       "no description",
		shape:      "same shape",
		film:       "not a picture",
		unknown:    "not in the media library",
		"nonsense": "not a media library id",
	}
	said := map[string]string{}
	for _, p := range left {
		said[p.ID] += p.Why + "|"
	}
	for id, w := range want {
		if !strings.Contains(said[id], w) {
			t.Errorf("%.12s: said %q, want %q", id, said[id], w)
		}
	}
	if !strings.Contains(said[wide], "named twice") {
		t.Errorf("the second naming of a picture was not refused: %q", said[wide])
	}
	if len(left) != len(want)+1 {
		t.Errorf("%d left out, want %d: %+v", len(left), len(want)+1, left)
	}
	// A refusal names the picture by the start of its id.
	for _, p := range left {
		if p.ID == gif && !strings.HasPrefix(p.String(), "cccccccccccc… is GIF") {
			t.Errorf("%q", p.String())
		}
	}
}

// Eight of each kind of screen, which is as many as a browser shows; the
// ninth is left out, and the other kind is counted apart.
func TestScreenshotsStopAtWhatABrowserShows(t *testing.T) {
	lib := shotLibrary{}
	var ids []string
	for i := 0; i < ScreenshotLimit+1; i++ {
		ids = append(ids, lib.add("abcdef012"[i], "png", media.Image, 1920, 1080, fmt.Sprint("Screen ", i)))
	}
	ids = append(ids, lib.add('3', "png", media.Image, 1080, 1920, "On a phone"))
	keep, left := Screenshots(ids, lib.stat)
	if len(keep) != ScreenshotLimit+1 || len(left) != 1 || left[0].ID != ids[ScreenshotLimit] ||
		!strings.Contains(left[0].Why, "past the first 8") {
		t.Fatalf("kept %d, left %+v", len(keep), left)
	}
	in := Install{Shots: keep, Offline: true}
	if d, p := in.Count(); d != 8 || p != 1 {
		t.Errorf("counted %d for a desktop and %d for a phone", d, p)
	}
}

// The manifest carries what is kept, in the shape Chrome reads, and
// nothing when no screenshot is named.
func TestTheManifestShowsTheSiteBeforeItIsInstalled(t *testing.T) {
	st := published(t, map[string]any{"index": map[string]any{"title": "Home"}})
	lib := shotLibrary{}
	wide := lib.add('a', "png", media.Image, 1280, 720, "The home page")
	tall := lib.add('b', "jpeg", media.Image, 720, 1280, "The home page on a phone")
	small := lib.add('d', "png", media.Image, 300, 200, "Small")
	st.MediaStat = lib.stat
	st.Media = func(id string) (media.File, []byte, error) {
		f, err := lib.stat(id)
		return f, nil, err
	}

	var doc map[string]any
	if err := json.Unmarshal(get(st, "/manifest.webmanifest", nil).Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["screenshots"]; ok {
		t.Fatal("a manifest with no screenshots named declares some")
	}

	st.Screenshots = ScreenshotIDs(wide + ", " + small + " " + tall)
	var got struct {
		Screenshots []map[string]string `json:"screenshots"`
	}
	if err := json.Unmarshal(get(st, "/manifest.webmanifest", nil).Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []map[string]string{
		{"src": "/media/" + wide, "sizes": "1280x720", "type": "image/png", "form_factor": "wide", "label": "The home page"},
		{"src": "/media/" + tall, "sizes": "720x1280", "type": "image/jpeg", "form_factor": "narrow", "label": "The home page on a phone"},
	}
	if len(got.Screenshots) != len(want) {
		t.Fatalf("%+v", got.Screenshots)
	}
	for i, w := range want {
		for k, v := range w {
			if got.Screenshots[i][k] != v {
				t.Errorf("screenshot %d: %s is %q, want %q", i, k, got.Screenshots[i][k], v)
			}
		}
	}
}

// `quilzo site` says what installing the site offers: whether it reads
// offline, which it said it never did after it could, and the screenshots.
func TestTheInstallSummarySaysWhatTheSiteOffers(t *testing.T) {
	for _, c := range []struct {
		in   Install
		says []string
	}{
		{Install{}, []string{"not offline (site.offline)", "a plain install prompt"}},
		{Install{Offline: true, Shots: []Screenshot{{Wide: true}, {Wide: true}, {}}},
			[]string{"reads offline", "2 screenshots for a desktop and 1 screenshot for a phone"}},
	} {
		got := c.in.Summary()
		for _, s := range c.says {
			if !strings.Contains(got, s) {
				t.Errorf("%q does not say %q", got, s)
			}
		}
	}
}
