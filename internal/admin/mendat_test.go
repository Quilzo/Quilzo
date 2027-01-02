// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
)

// aVideo is a recording in a library of the server's, whose sound nobody
// listened to.
func aVideo(t *testing.T, srv *Server) (*medialib.Library, media.File) {
	t.Helper()
	lib, err := medialib.Open(filepath.Join(t.TempDir(), "media"))
	if err != nil {
		t.Fatal(err)
	}
	body := append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), bytes.Repeat([]byte{0}, 64)...)
	f, err := media.Accept("film.mp4", body, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := lib.Put(f, body); err != nil {
		t.Fatal(err)
	}
	srv.Media = &Media{Library: func() (*medialib.Library, error) { return lib, nil }}
	return lib, f
}

// What the check found is said so that a baker knows what is wrong, who is
// shut out and where to go, and the rule is there for whoever looks it up.
func TestReviewSaysWhatIsWrongAndLeadsToIt(t *testing.T) {
	srv, token := setup(t)
	_, film := aVideo(t, srv)
	srv.Layouts = render.OneLayout(`<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body><h1>{{ page.title }}</h1>
{% if page.film %}<h2>Our film</h2><video controls src="{{ page.film }}"></video>{% end %}{% if page.picture %}<img src="{{ page.picture }}" alt="IMG_2034">{% end %}</body></html>`)
	if _, err := site.SaveDraft(srv.Store, map[string]any{"index": map[string]any{"title": "Home", "film": "/media/" + film.ID},
		"fr/about": map[string]any{"title": "About", "picture": "/x.png"}}, "a film", "test"); err != nil {
		t.Fatal(err)
	}
	body := get(t, srv, "/review", token).Body.String()
	for _, want := range []string{
		"1 thing shuts somebody out, and has to be mended before this goes live.",
		`<strong>A video has no captions</strong>, under “Our film”`, "Somebody who cannot hear it misses what is said.",
		`<a href="/media?show=` + film.ID + `#captions-` + film.ID + `">Mend it`,
		`<strong>A picture&#39;s description says nothing</strong>`, `<a href="/change?page=fr%2Fabout">Mend it`,
		`Rule <code>video-has-no-captions</code>, WCAG 1.2.2`, "Must be mended", "Worth mending",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("Review does not say %s", want)
		}
	}
	if strings.Contains(body, "blocking failure") {
		t.Error("Review speaks of blocking failures")
	}
	for f, want := range map[a11y.Finding]string{
		{Rule: "theme-contrast", Page: "theme"}: "/design", {Rule: "no-title", Page: "about"}: "/change?page=about",
		{Rule: "video-has-no-captions", Page: "about", Excerpt: `<video src="https://elsewhere.example/a.mp4">`}: "/media",
	} {
		if got := mendAt(f); got != want {
			t.Errorf("%s leads to %q, not %q", f.Rule, got, want)
		}
	}
}

// Captions are added to a video where it is, by the rules of the console: a
// captions file and nothing else, on a video.
func TestCaptionsAreAddedOnTheMediaScreen(t *testing.T) {
	srv, token := setup(t)
	lib, film := aVideo(t, srv)
	srv.Languages = &Languages{Load: func() (*i18n.Config, error) {
		return &i18n.Config{Default: "ne", Locales: []i18n.Locale{"en", "ne", "gsw-CH"}}, nil
	}}
	screen := func() string { return get(t, srv, "/media", token).Body.String() }
	if body := screen(); !strings.Contains(body, `id="captions-`+film.ID+`" open>`) || !strings.Contains(body, "no captions yet") ||
		!strings.Contains(body, `<option value="ne" lang="ne">नेपाली</option><option value="en" lang="en">English</option><option value="gsw-CH" lang="gsw-CH">gsw-CH</option>`) {
		t.Errorf("a video without captions does not ask for them, in the site's languages first")
	}
	send := func(name, words string, fields map[string]string) string {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		if name != "" {
			fw, _ := mw.CreateFormFile("file", name)
			_, _ = fw.Write([]byte(words))
		}
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/media/captions", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("answered %d: %s", w.Code, w.Body.String())
		}
		said, _ := url.QueryUnescape(w.Header().Get("Location"))
		return said
	}
	tracks := func() []media.Track {
		f, err := lib.Stat(film.ID)
		if err != nil {
			t.Fatal(err)
		}
		return f.Tracks
	}
	const vtt = "WEBVTT\n\n00:01.000 --> 00:02.000\nHello.\n"
	for name, c := range map[string]struct {
		file, words string
		fields      map[string]string
		says        string
	}{
		"nothing chosen":   {"", "", map[string]string{"id": film.ID, "lang": "en"}, "Choose a captions file"},
		"another kind":     {"notes.txt", "Hello", map[string]string{"id": film.ID, "lang": "en"}, "not a captions file"},
		"markup in it":     {"a.vtt", vtt + "<script>x</script>", map[string]string{"id": film.ID, "lang": "en"}, "not a captions file"},
		"no language":      {"a.vtt", vtt, map[string]string{"id": film.ID, "lang": `en" x="`}, "Choose the language"},
		"a video as track": {"", "", map[string]string{"id": film.ID, "lang": "en", "track": film.ID}, "not a captions file"},
	} {
		if said := send(c.file, c.words, c.fields); !strings.Contains(said, "?e=") || !strings.Contains(said, c.says) {
			t.Errorf("%s: it said %q", name, said)
		}
	}
	if len(tracks()) != 0 {
		t.Fatalf("something that was refused was added: %v", tracks())
	}
	if said := send("a.vtt", vtt, map[string]string{"id": film.ID, "lang": "en"}); !strings.Contains(said, "film.mp4 has captions now: English.") {
		t.Errorf("it said %q", said)
	}
	first := tracks()
	if len(first) != 1 || first[0].Lang != "en" || first[0].Label != "English" || first[0].Kind != media.TrackCaptions {
		t.Fatalf("it has %v", first)
	}
	// Put right, and one that is here already in another language.
	for _, said := range []string{
		send("b.vtt", strings.Replace(vtt, "Hello", "Hello there", 1), map[string]string{"id": film.ID, "lang": "en"}),
		send("", "", map[string]string{"id": film.ID, "lang": "ne", "track": first[0].ID}),
	} {
		if strings.Contains(said, "e=") && !strings.Contains(said, "m=film.mp4 has captions now") {
			t.Errorf("it said %q", said)
		}
	}
	if got := tracks(); len(got) != 2 || got[0].Lang != "en" || got[0].ID == first[0].ID || got[1].Lang != "ne" || got[1].ID != first[0].ID {
		t.Errorf("it has %v", got)
	}
	if body := screen(); strings.Contains(body, "no captions yet") || strings.Contains(body, `id="captions-`+film.ID+`" open>`) {
		t.Error("a video with captions still asks for them")
	}
}
