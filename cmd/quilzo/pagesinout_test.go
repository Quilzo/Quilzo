// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
)

// storeOf is the store of a studio in this folder, to look into.
func storeOf(t *testing.T, dir string) *store.Store {
	t.Helper()
	s, err := store.Open(dir + "/.quilzo")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// packed is files in one packed folder, in this order.
func packed(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for i := 0; i+1 < len(files); i += 2 {
		w, err := z.Create(files[i])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, files[i+1])
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// The pages of a web app go to another program as one file which that program
// opens, with the words of every page in it, and what is left open is not.
// Another Quilzo has them as they were.
func TestPagesGoToAnotherProgram(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	for _, title := range []string{"मेनु र मूल्य", "Who? What: <where>", "CON"} {
		r.press("/pages/new", url.Values{"title": {title}, "menu": {"1"}})
	}
	r.sends("/change", url.Values{"page": {"index"}, "do": {"words"}, "path": {"hero.lead"}, "value": {"Momo & chiya ]]> every day."}})
	pages := pagesNow(t, storeOf(t, dir))
	titles := map[string]string{}
	// The page that stands for each thing they sell is no page to read.
	each := len(pages)
	maps.DeleteFunc(pages, func(_ string, body any) bool { _, is := render.DetailOf(body); return is })
	if each != len(pages)+1 {
		t.Fatalf("%d pages stand for each thing they sell", each-len(pages))
	}
	for name, body := range pages {
		titles[name], _ = body.(map[string]any)["title"].(string)
	}
	takes := func(format string) []byte {
		t.Helper()
		code, _, body := r.press("/transfer/export", url.Values{"format": {format}})
		if code != http.StatusOK {
			t.Fatalf("%s: %d %.300s", format, code, wordsIn(body))
		}
		return []byte(body)
	}

	wp := takes("wxr")
	var feed struct {
		Items []struct {
			Title string `xml:"title"`
			Words string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
		} `xml:"channel>item"`
	}
	if err := xml.Unmarshal(wp, &feed); err != nil || len(feed.Items) != len(pages) {
		t.Fatalf("WordPress would read %d of %d pages, %v", len(feed.Items), len(pages), err)
	}
	said := ""
	for _, it := range feed.Items {
		if len(it.Words) < 10 || strings.Contains(it.Words, "[[") || !slices.Contains(slices.Collect(maps.Values(titles)), it.Title) {
			t.Errorf("%s has %q", it.Title, it.Words)
		}
		said += it.Words
	}
	if !strings.Contains(said, "Momo &amp; chiya ]]&gt; every day.") {
		t.Errorf("the first page's words are not there: %.500s", said)
	}

	texts := takes("markdown")
	z, err := zip.NewReader(bytes.NewReader(texts), int64(len(texts)))
	if err != nil || len(z.File) != len(pages) {
		t.Fatalf("%d texts of %d pages, %v", len(z.File), len(pages), err)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, f.Name)
		in, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(in)
		if err != nil || !bytes.HasPrefix(b, []byte("# ")) || bytes.Contains(b, []byte("[[")) || len(b) < 15 {
			t.Errorf("%s says %q, %v", f.Name, b, err)
		}
	}
	for _, want := range []string{"मेनु र मूल्य.txt", "Who What where.txt", "Page CON.txt", "Visit.txt"} {
		if !slices.Contains(names, want) {
			t.Errorf("no file is called %s: %v", want, names)
		}
	}

	// Into another Quilzo, where nothing is made, and into one where much is.
	whole := takes("json")
	if !json.Valid(whole) {
		t.Fatalf("%.300s", whole)
	}
	for _, file := range []struct {
		name string
		body []byte
	}{{"my-pages-for-quilzo.json", whole}, {"my-pages.zip", texts}, {"my-pages-for-wordpress.xml", wp}} {
		empty := t.TempDir()
		other := insideStudio(t, empty)
		code, _, brought := other.sendsFile("/transfer/import", nil, "file", map[string][]byte{file.name: file.body})
		if code != http.StatusOK || !strings.Contains(wordsIn(brought), fmt.Sprint(len(pages))+" pages are here now") {
			t.Fatalf("%s: %d %.500s", file.name, code, wordsIn(brought))
		}
		there := pagesNow(t, storeOf(t, empty))
		if len(there) != len(pages) {
			t.Errorf("%s: %d pages are %d", file.name, len(pages), len(there))
		}
		if file.name == "my-pages-for-quilzo.json" {
			for name := range pages {
				if there[name] == nil {
					t.Errorf("%s has another address", name)
				}
			}
			if at := linksByPlace(there); len(at) == 0 {
				t.Error("no link came along")
			}
			if said := wordsIn(brought); !strings.Contains(said, "The lists on these pages did not come along, such as what is sold") {
				t.Errorf("that the list is not here is not said: %.500s", said)
			}
		}
		if code, page := other.publish(url.Values{"reason": {"The owner read what was found and chose to publish"}}); code != http.StatusOK || !strings.Contains(page, "Your web app is ready") {
			t.Errorf("%s cannot be published: %d %.600s", file.name, code, page)
		}
		other.end(t)
	}
	r.end(t)
}

// Whatever file somebody brings in, no page they have is changed or gone, what
// came is listed by its name, and what cannot come is said with what to do.
func TestPagesComeInBesideTheOnesThereAre(t *testing.T) {
	dir := t.TempDir()
	r := insideStudio(t, dir)
	r.press("/build", url.Values{"kind": {"restaurant"}, "name": {"Momo House"}})
	s := storeOf(t, dir)
	mine := pagesNow(t, s)
	brings := func(name string, body []byte) string {
		t.Helper()
		_, _, page := r.sendsFile("/transfer/import", nil, "file", map[string][]byte{name: body})
		said := wordsIn(page)
		if m := regexp.MustCompile("(?i)quilzo (?:media|site|import)|front matter|draft|redirect|JSON|YAML|\\bMarkdown\\b|unexpected|\\bslug\\b|`").FindString(strings.ReplaceAll(said, name, "")); m != "" {
			t.Errorf("%s: it says %q: %.600s", name, m, said)
		}
		now := pagesNow(t, s)
		for at, was := range mine {
			if a, _ := json.Marshal(was); now[at] == nil {
				t.Errorf("%s: %s is gone", name, at)
			} else if b, _ := json.Marshal(now[at]); !bytes.Equal(a, b) {
				t.Errorf("%s: %s is another one", name, at)
			}
		}
		return said
	}
	has := func(what, title string) (string, string) {
		t.Helper()
		for at, body := range pagesNow(t, s) {
			if body.(map[string]any)["title"] == title {
				b, _ := json.Marshal(body)
				return at, string(b)
			}
		}
		t.Errorf("%s: no page is called %q", what, title)
		return "", ""
	}

	// The same name as one of theirs.
	said := brings("about.txt", []byte("# About\r\n\r\nWe are **another** place. See [the menu](/menu) and [us](/about).\r\n\r\n- tea\r\n- cake\r\n"))
	if !strings.Contains(said, "The page is here now") || !strings.Contains(said, "You have a page called “About” already. That one stays as it is") {
		t.Errorf("it says %.700s", said)
	}
	at, body := has("about.txt", "About 2")
	if at != "about-2" || !strings.Contains(body, "We are **another** place.") || !strings.Contains(body, "[us](/about-2)") || !strings.Contains(body, "[the menu](/menu)") || strings.Contains(body, "# About") {
		t.Errorf("at %s it is %s", at, body)
	}
	// The same file once more is the same press.
	if said := brings("about.txt", []byte("# About\r\n\r\nWe are **another** place. See [the menu](/menu) and [us](/about).\r\n\r\n- tea\r\n- cake\r\n")); !strings.Contains(said, "The page is here now") {
		t.Errorf("once more it says %.300s", said)
	}
	for at := range pagesNow(t, s) {
		if at == "about-3" {
			t.Error("pressed twice, it came twice")
		}
	}

	// The ways a text is written on a PC.
	wide := []byte{0xFF, 0xFE}
	for _, u := range utf16.Encode([]rune("# बिहानको चिया\r\nसात बजेदेखि।\r\n")) {
		wide = append(wide, byte(u), byte(u>>8))
	}
	brings("anything.txt", wide)
	if _, body := has("UTF-16", "बिहानको चिया"); !strings.Contains(body, "सात बजेदेखि।") {
		t.Errorf("%s", body)
	}
	brings("Opening hours.txt", []byte("\xEF\xBB\xBFFrom nine. [[x]]"))
	if at, body := has("a BOM", "Opening hours"); at != "opening-hours" || !strings.Contains(body, `"From nine. [x]"`) {
		t.Errorf("at %s it is %s", at, body)
	}
	brings("offline.md", []byte("# Offline\n\nWhen the net is gone."))
	if at, _ := has("a kept address", "Offline"); at != "offline-page" {
		t.Errorf("it is at %s", at)
	}

	// From WordPress: what is not public there is named, a picture counted.
	wp := `<?xml version="1.0"?><rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:wp="http://wordpress.org/export/1.2/"><channel><title>Old</title>` +
		`<item><title>Our &amp; history</title><link>https://old.example/2019/05/history/</link><wp:post_name>history</wp:post_name><wp:status>publish</wp:status><wp:post_type>post</wp:post_type><content:encoded><![CDATA[<h2>1960</h2><p>It began. <a href="https://old.example/x">Read</a><script>alert(1)</script><img src="https://old.example/a.jpg"></p>]]></content:encoded></item>` +
		`<item><title>Secret plan</title><wp:post_name>plan</wp:post_name><wp:status>draft</wp:status><wp:post_type>page</wp:post_type><content:encoded><![CDATA[<p>Not yet.</p>]]></content:encoded></item>` +
		`<item><title>Home menu</title><wp:status>publish</wp:status><wp:post_type>nav_menu_item</wp:post_type></item></channel></rss>`
	said = brings("old.WordPress.2026-01-01.xml", []byte(wp))
	for _, want := range []string{"The page is here now", "Our & history", "These are not public where they come from", "Secret plan", "One picture did not come along"} {
		if !strings.Contains(said, want) {
			t.Errorf("from WordPress it does not say %q: %.900s", want, said)
		}
	}
	if _, body := has("WordPress", "Our & history"); !strings.Contains(body, "It began.") || strings.Contains(body, "alert") || strings.Contains(body, "Not yet") {
		t.Errorf("%s", body)
	}

	// From another Quilzo, with a picture that is not here.
	id := strings.Repeat("ab", 32)
	said = brings("x.json", []byte(`{"index":{"title":"Other","hero":{"title":"Other","image":"/media/`+id+`","cta_label":"Go","cta_href":"/team#top"},"sections":[{"prose":{"paragraphs":["Hello."]}}]},"about":{"title":"About","sections":[{"cta":{"cta_href":"/","cta_label":"Home"}}]},"team":{"title":"Team"}}`))
	if !strings.Contains(said, "3 pages are here now") || !strings.Contains(said, "One picture did not come along") {
		t.Errorf("it says %.700s", said)
	}
	if at, body := has("the first page of another", "Other"); at == "index" || strings.Contains(body, id) || !strings.Contains(body, `"/team#top"`) {
		t.Errorf("at %s it is %s", at, body)
	}

	// Many at once, with what is no page among them.
	said = brings("many.zip", packed(t, "a/One.txt", "# One\n\nFirst.", "a/Two.md", "Second.", "a/photo.jpg", "\xff\xd8\xff", "__MACOSX/a/._One.txt", "x", "../../evil.txt", "Third."))
	if !strings.Contains(said, "3 pages are here now") || !strings.Contains(said, "One more thing in the file is no page") {
		t.Errorf("it says %.700s", said)
	}

	// What cannot come in.
	before := len(pagesNow(t, s))
	for name, c := range map[string]struct {
		body []byte
		says string
	}{
		"empty.txt":   {nil, "There is nothing in that file."},
		"spaces.txt":  {[]byte(" \n\n"), "There is nothing in that file."},
		"letter.docx": {packed(t, "word/document.xml", "<x/>"), "press Save as, choose Plain text"},
		"old.doc":     {[]byte("\xd0\xcf\x11\xe0 and more"), "press Save as, choose Plain text"},
		"photo.jpg":   {[]byte("\xff\xd8\xff\xe0 and more"), "What can be brought in is a file from WordPress, text files, and a file from another Quilzo."},
		"page.html":   {[]byte("<html><p>x</p></html>"), "Copy its words, and put them in a new page."},
		"half.json":   {[]byte(`{"index":{"title":"Oth`), "a part of it is missing"},
		"half.xml":    {[]byte(wp[:len(wp)/2]), "a part of it is missing"},
		"half.zip":    {packed(t, "a.txt", "hello")[:40], "a part of it is missing"},
		"none.zip":    {packed(t, "a.jpg", "\xff\xd8\xff", "b.jpg", "\xff\xd8\xff"), "There is no page in that file."},
		"none.json":   {[]byte(`[]`), "a part of it is missing"},
		"list.json":   {[]byte(`{"collection":"prices","records":[{"id":"1","fields":{"name":"Tea"}}]}`), "Lists cannot be brought in here."},
		"old.txt":     {[]byte("caf\xe9 au lait"), "choose UTF-8 beside Encoding"},
		"held.md":     {[]byte("---\ntitle: Plan\ndraft: true\n---\nNot yet."), "Make it public there first"},
		"copy.qzb":    {[]byte("QZB1 something"), "Open it above, under “Open a copy again”"},
		"huge.txt":    {bytes.Repeat([]byte("word "), 1<<20), "too long for one page"},
	} {
		if said := brings(name, c.body); !strings.Contains(said, c.says) {
			t.Errorf("%s: it says %.500s", name, said)
		}
	}
	if now := len(pagesNow(t, s)); now != before {
		t.Errorf("there were %d pages, and there are %d", before, now)
	}
	if _, _, page := r.press("/transfer/import", nil); !strings.Contains(wordsIn(page), "The file did not arrive whole.") {
		t.Errorf("with no file it says %.300s", wordsIn(page))
	}

	// All of them can be published, and read.
	if code, said := r.publish(nil); code != http.StatusOK || !strings.Contains(said, "Your web app is ready") {
		t.Errorf("%d %.900s", code, said)
	}
	visitor := newTab(t, r.ready.Site)
	for at := range pagesNow(t, s) {
		if at == "index" {
			at = ""
		}
		if code, _, page := visitor.get("/" + at); code != http.StatusOK || strings.Contains(wordsIn(page), "[[") {
			t.Errorf("/%s answers %d", at, code)
		}
	}
	if live, err := site.PagesAt(s, s.GetRef(site.RefLive)); err != nil || len(live) != before {
		t.Errorf("%d are public of %d, %v", len(live), before, err)
	}
	r.end(t)
}
