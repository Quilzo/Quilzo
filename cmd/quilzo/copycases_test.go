// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"html"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var copysKey = regexp.MustCompile(`id="c-key"[^>]* value="([^"]+)"`)

// sendsFile sends a form with files in it, as the window does, and answers
// with what came of it.
func (r *oneDeskRun) sendsFile(path string, fields url.Values, field string, files map[string][]byte) (int, string, string) {
	r.t.Helper()
	return r.sending(path, fields, field, files, nil)
}

// sendsFileAs is that from the page somebody is changing, which is answered
// in a few words and not with a screen.
func (r *oneDeskRun) sendsFileAs(path string, fields url.Values, field string, files map[string][]byte) (int, string, string) {
	r.t.Helper()
	return r.sending(path, fields, field, files, http.Header{"X-Quilzo-Change": {"1"}})
}

func (r *oneDeskRun) sending(path string, fields url.Values, field string, files map[string][]byte, more http.Header) (int, string, string) {
	r.t.Helper()
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	for name := range fields {
		for _, v := range fields[name] {
			_ = m.WriteField(name, v)
		}
	}
	for name, b := range files {
		w, err := m.CreateFormFile(field, name)
		if err != nil {
			r.t.Fatal(err)
		}
		_, _ = w.Write(b)
	}
	_ = m.Close()
	req, _ := http.NewRequest(http.MethodPost, r.origin+path, &body)
	req.Header.Set("Content-Type", m.FormDataContentType())
	req.Header.Set("Origin", r.origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for name := range more {
		req.Header.Set(name, more.Get(name))
	}
	res, err := r.client.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	said, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.RequestURI(), string(said)
}

// copied makes a copy of everything, and answers with the file and its key.
func (r *oneDeskRun) copied() ([]byte, string) {
	r.t.Helper()
	_, _, page := r.press("/transfer/copy", nil)
	key := copysKey.FindStringSubmatch(page)
	if key == nil {
		r.t.Fatalf("no key is shown: %.400s", wordsIn(page))
	}
	code, _, file := r.press("/transfer/copy", url.Values{"key": {html.UnescapeString(key[1])}})
	if code != http.StatusOK || len(file) < 1000 {
		r.t.Fatalf("the copy: %d, %d bytes", code, len(file))
	}
	return []byte(file), html.UnescapeString(key[1])
}

// opens has a studio open a copy, and starts it again as the window does.
func (r *oneDeskRun) opens(file []byte, key string) *oneDeskRun {
	r.t.Helper()
	code, at, page := r.sendsFile("/transfer/restore", url.Values{"key": {key}}, "file", map[string][]byte{"copy.qzb": file})
	if code != http.StatusOK || !strings.Contains(wordsIn(page), "The copy is ready") {
		r.t.Fatalf("%d %s %.500s", code, at, wordsIn(page))
	}
	if l := r.line(r.t); !strings.Contains(l, `"again":true`) {
		r.t.Errorf("the window is told %q", l)
	}
	r.end(r.t)
	return insideStudio(r.t, r.dir)
}

// aPhoto is a photo of this size in one colour.
func aPhoto(t *testing.T, w, h int, c color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// A copy made in one folder is opened in another: what visitors see, what was
// begun and not published, the pictures, what people sent, the settings and
// every earlier web app are there, and can be gone back to. What is no copy
// changes nothing, and says what to do. Opened a second time it is the same,
// and a web app that was there is kept beside it.
func TestACopyOpensWholeInAnotherFolder(t *testing.T) {
	at := t.TempDir()
	r := insideStudio(t, at)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	first := r.seen(t)
	r.press("/build", url.Values{"kind": {"business"}, "name": {"Tea & Cake “Ana”"}, "replace": {"1"}})
	if code, _, page := r.press("/settings/save", url.Values{"key": {"site.timezone"}, "value": {"Asia/Kathmandu"}}); code != http.StatusOK {
		t.Fatalf("%d %.300s", code, wordsIn(page))
	}
	if code, at, page := r.sendsFile("/media/upload", url.Values{"alt": {"My shop, from the street"}}, "file", map[string][]byte{"my shop.png": aPhoto(t, 40, 30, color.RGBA{200, 30, 30, 255})}); code != http.StatusOK {
		t.Fatalf("%d %s %.300s", code, at, wordsIn(page))
	}
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	r.press("/online/do", url.Values{"do": {"cancel"}}) // nobody signs in at Cloudflare here
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Not published yet."}})
	want := r.seen(t) // on this computer a change is seen at once
	_, _, media := r.get("/media")
	_, _, draft := r.get("/review")
	_, _, past := r.get("/history")
	file, key := r.copied()

	dir := t.TempDir()
	other := insideStudio(t, dir)
	other.press("/build", url.Values{"kind": {"portfolio"}, "name": {"Somebody Else"}})
	if code, said := other.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	before := other.seen(t)
	changed := bytes.Clone(file)
	changed[len(changed)/3] ^= 1
	_, otherKey := r.copied()
	for what, c := range map[string]struct {
		file []byte
		key  string
		says string
	}{
		"the key of another copy": {file, otherKey, "the key is that of another copy"},
		"no key":                  {file, "", "not the key of a copy"},
		"a key with a letter off": {file, key[:len(key)-3], "not the key of a copy"},
		"half the file":           {file[:len(file)/2], key, "not all of it is there"},
		"all but the last letter": {file[:len(file)-1], key, "not all of it is there"},
		"a changed letter":        {changed, key, "did not open"},
		"more behind it":          {append(bytes.Clone(file), "more"...), key, "did not open"},
		"a picture":               {aPhoto(t, 4, 4, color.White), key, "it is not a copy"},
		"one of a newer Quilzo":   {append([]byte("QUILZO-BACKUP 2\n"), file[16:]...), key, "made by a newer Quilzo than this one. Get the newest Quilzo first"},
		"an empty file":           {nil, key, "did not open"},
	} {
		code, at, page := other.sendsFile("/transfer/restore", url.Values{"key": {c.key}}, "file", map[string][]byte{"copy.qzb": c.file})
		if said := wordsIn(page); !strings.Contains(at, "e=") || !strings.Contains(said, c.says) || techWords.MatchString(said) {
			t.Errorf("%s: %d %s %.400s", what, code, at, said)
		}
	}
	other.same("after what was no copy", before)
	other.end(t)
	other = insideStudio(t, dir)
	other.same("started again after what was no copy", before)

	// Spaces around a key that was copied out of a mail are no fault.
	for _, when := range []string{"opened", "opened a second time"} {
		other = other.opens(file, "  "+key+" \n")
		other.same(when, want)
		for path, had := range map[string]string{"/media": media, "/review": draft, "/history": past} {
			_, _, has := other.get(path)
			clean := func(s string) string { return strings.ReplaceAll(wordsIn(s), r.ready.Site, other.ready.Site) }
			if clean(has) != clean(had) {
				t.Errorf("%s, %s was\n  %.900s\nand is\n  %.900s", when, path, clean(had), clean(has))
			}
		}
	}
	if aside, err := filepath.Glob(filepath.Join(dir, "before*")); err != nil || len(aside) != 2 {
		t.Errorf("what was there is kept in %v, %v", aside, err)
	}
	other.backTo("Momo House")
	other.same("gone back in the copy", first)
	other.end(t)
	r.end(t)
}

// A copy from before whole web apps were written down has its versions, and
// says of each that only its pages come back.
func TestACopyFromAnOlderQuilzoOpens(t *testing.T) {
	at := t.TempDir()
	r := insideStudio(t, at)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"The second."}})
	if code, said := r.publish(nil); code != http.StatusOK {
		t.Fatalf("%d %.400s", code, said)
	}
	want := r.seen(t)
	r.end(t)
	if err := os.Remove(filepath.Join(at, ".quilzo", "as-it-was.json")); err != nil {
		t.Fatal(err)
	}
	r = insideStudio(t, at)
	r.same("without the list", want)
	_, _, page := r.get("/history")
	if said := wordsIn(page); !strings.Contains(said, "Only its pages come back") || strings.Count(page, "Go back to this one") != 1 {
		t.Errorf("the list says %.700s", said)
	}
	file, key := r.copied()
	r.end(t)
	other := insideStudio(t, t.TempDir()).opens(file, key)
	other.same("from before", want)
	other.end(t)
}
