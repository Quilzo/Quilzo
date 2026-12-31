// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package finished

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/media"
)

func id(c string) string { return strings.Repeat(c, 64) }

func page(body string) []byte {
	return []byte("<!doctype html><html><head><title>A &amp; B</title></head><body>" + body + "</body></html>")
}

func TestOnlyWhatAPageShowsGoes(t *testing.T) {
	files := map[string][]byte{
		"index.html": page(`<img src="/media/` + id("a") + `"><a href="/about">x</a>`), "about/index.html": page("hello"), "404.html": page(""),
		"site.css": []byte("body{}\nimg[src=\"/media/" + id("a") + "\"] { object-position: 1% 2%; }\nimg[src=\"/media/" + id("b") + "\"],\nimg[src=\"/media/" + id("c") + "\"] { object-position: 3% 4%; }\n")}
	asked := []string{}
	s, err := Make(files, func(i string) (media.File, []byte, error) {
		asked = append(asked, i)
		return media.File{ID: i, Name: "list.pdf", Kind: media.Document, Format: "pdf"}, []byte("%PDF"), nil
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(asked, []string{id("a")}) {
		t.Errorf("asked for %v", asked)
	}
	css := string(s.Files["site.css"])
	if strings.Contains(css, id("b")) || strings.Contains(css, id("c")) || !strings.Contains(css, id("a")+".pdf") {
		t.Errorf("the style names what stays here, or not what goes:\n%s", css)
	}
	if len(s.Stops) != 0 || len(s.Pages) != 2 || s.Pages[0].At != "/" || s.Pages[0].Title != "A & B" {
		t.Errorf("%+v", s)
	}
	if len(s.Looks) != 1 || !strings.Contains(s.Looks[0].What, "list.pdf") {
		t.Errorf("a file that goes as it is: %v", s.Looks)
	}
}

func TestWhatShouldNotBeSeenIsFound(t *testing.T) {
	none := func(string) (media.File, []byte, error) { return media.File{}, nil, errors.New("gone") }
	for _, c := range []struct {
		body, want string
		stop       bool
	}{
		{`key AKIAIOSFODNN7EXAMPLQ and more`, "secret key", true},
		{`pay with 4539 1488 0343 6467`, "card number", true},
		{`it is in C:\Users\Sita\Desktop\list`, `C:\Users\Sita`, false},
		{`it is in C:\\Users\\Sita\\list`, "your computer", false},
		{`<a href="http://localhost:8080/x">x</a>`, "only your own computer", false},
		{`<a href="http://192.168.1.4/x">x</a>`, "only your own computer", false},
		{`<img src='file:///C:/x.png'>`, "a file on your computer", false},
		{`write to sita.k@gmail.com`, "the email address s…@gmail.com", false},
		{`<a href="/nowhere">x</a>`, "nothing there", false},
		{`<form action="/x" method=post><input name=a></form>`, "form is left out", false},
		{`<img src="/media/` + id("d") + `">`, "not in your library", false},
	} {
		s, err := Make(map[string][]byte{"index.html": page(c.body)}, none, nil)
		if err != nil {
			t.Fatal(err)
		}
		in := s.Looks
		if c.stop {
			in = s.Stops
		}
		if !slices.ContainsFunc(in, func(x Say) bool { return strings.Contains(x.What, c.want) }) || !c.stop && len(s.Stops) > 0 {
			t.Errorf("%s\n  looks %v\n  stops %v", c.body, s.Looks, s.Stops)
		}
		if strings.Contains(string(s.Files["index.html"]), "<form") {
			t.Error("the form is still there")
		}
	}
	quiet := `<a href="https://example.com/a?b=c">x</a> <a href="#top">y</a> <a href="mailto:a@b.co">z</a> <a href="tel:+1">t</a> <img src="data:image/png;base64,AAAA">`
	if s, err := Make(map[string][]byte{"index.html": page(quiet)}, none, nil); err != nil || len(s.Looks)+len(s.Stops) > 0 {
		t.Errorf("an ordinary page: %v %v %v", s.Looks, s.Stops, err)
	}
}
