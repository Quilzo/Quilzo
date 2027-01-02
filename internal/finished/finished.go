// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package finished makes the set of files that goes online, and looks at it
// before it does.
//
// What is made on somebody's computer goes to a place where everybody can
// read it, and some of what is on a computer is nobody's business. So nothing
// is taken along because it was there: a picture goes when a page shows it,
// cleaned of what its file says besides, and every text is read once more for
// keys, card numbers and the ways a computer's own files are named.
package finished

import (
	"cmp"
	"fmt"
	"html"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/codescan"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/pii"
	"github.com/quilzo/quilzo/internal/render"
)

// Set is what goes online.
type Set struct {
	Files map[string][]byte
	// Pages are the addresses people can open, first page first.
	Pages []Page
	// Stops are reasons not to put it online. With one, it does not go.
	Stops []Say
	// Looks are what to look at first: it can go, and somebody might not
	// want it to.
	Looks []Say
}

// Page is one address, and what it is called.
type Page struct{ At, Title string }

// Say is something about one page, or about all of it with no At.
type Say struct{ At, What string }

// Bytes is how much it is.
func (s Set) Bytes() (n int64) {
	for _, b := range s.Files {
		n += int64(len(b))
	}
	return n
}

var (
	reMedia = lazyre.New(`/media/([0-9a-f]{64})`)
	rePost  = lazyre.New(`(?is)<form\b[^>]*\bmethod\s*=\s*["']?post\b[^>]*>.*?</form\s*>`)
	reTitle = lazyre.New(`(?is)<title[^>]*>(.*?)</title>`)
	reTag   = lazyre.New(`(?is)<script\b.*?</script\s*>|<style\b.*?</style\s*>|<[^>]*>`)
	reGoes  = lazyre.New(`(?is)\b(?:href|src|action|poster)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	reOnPC  = lazyre.New(`(?i)\b[a-z]:[\\/]+(?:users|documents and settings)[\\/]+[^\\/\s"'<>]+|file:///|/home/[a-z0-9_.-]+/|/Users/[A-Za-z0-9_.-]+/`)
	reFocus = lazyre.New(`(?m)^(?:img\[src="/media/[0-9a-f]{64}"\](?:,\n| ))+\{ object-position: [^}]*\}\n`)
)

// mostBytes is how large one file can be online: what Cloudflare takes.
const mostBytes = 25 << 20

var (
	// Most people write their telephone number as they dial it at home. Only
	// what a page itself calls one is pointed out, or a list of prices and
	// dates would be a list of telephone numbers.
	reTel  = lazyre.New(`(?i)href\s*=\s*["']?tel:([+0-9A-F ().%-]{7,60})`)
	reCall = lazyre.New(`(?i)\b(?:call|ring|phone|telephone|tel|mobile|cell|whats ?app|viber|sms|text)\b[^0-9+(]{0,24}(\+?\(?[0-9][0-9 ().-]{5,20}[0-9])`)
)

// numbers are the telephone numbers a page says are ones.
func numbers(text, words string) []string {
	var out []string
	for _, m := range reTel.FindAllStringSubmatch(html.UnescapeString(text), -1) {
		if to, err := url.PathUnescape(m[1]); err == nil {
			out = append(out, strings.TrimSpace(to))
		}
	}
	for _, m := range reCall.FindAllStringSubmatch(words, -1) {
		out = append(out, m[1])
	}
	return slices.DeleteFunc(out, func(s string) bool { n := len(digits(s)); return n < 7 || n > 15 })
}

func digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s)
}

// written are the kinds of file that are words.
var written = map[string]bool{".html": true, ".css": true, ".js": true, ".json": true, ".jsonl": true, ".xml": true, ".txt": true, ".md": true,
	".webmanifest": true, ".ics": true, ".svg": true}

func isText(name string) bool { return written[path.Ext(name)] || path.Ext(name) == "" }

// Make adds to the pages the pictures and other files they use, and looks at
// all of it. get reads one from the library. own are the mail domains of the
// person whose site it is, and leads the addresses that are no file and send
// whoever opens them on.
func Make(pages map[string][]byte, get func(id string) (media.File, []byte, error), own []string, leads ...string) (Set, error) {
	s := Set{Files: maps.Clone(pages)}
	names := slices.Sorted(maps.Keys(pages))
	for _, name := range names {
		if path.Ext(name) != ".html" {
			continue
		}
		body := string(s.Files[name])
		if cut := rePost.ReplaceAllString(body, ""); cut != body {
			// Written by hand into a layout, so nothing before this knew.
			s.Files[name] = []byte(cut)
			s.Looks = append(s.Looks, Say{At: atOf(name), What: "A form is left out: nothing online answers it."})
		}
	}
	if err := s.pictures(names, get); err != nil {
		return Set{}, err
	}
	s.look(own)
	s.links(leads)
	for _, name := range names {
		if path.Ext(name) != ".html" || name == "404.html" || strings.HasPrefix(name, "_") || name == "offline/index.html" {
			continue
		}
		p := Page{At: atOf(name), Title: atOf(name)}
		if m := reTitle.FindSubmatch(s.Files[name]); m != nil {
			p.Title = cmp.Or(strings.Join(strings.Fields(html.UnescapeString(string(m[1]))), " "), p.Title)
		}
		s.Pages = append(s.Pages, p)
	}
	slices.SortStableFunc(s.Pages, func(a, b Page) int {
		return cmp.Or(cmp.Compare(strings.Count(strings.TrimRight(a.At, "/"), "/"), strings.Count(strings.TrimRight(b.At, "/"), "/")), cmp.Compare(a.At, b.At))
	})
	return s, nil
}

// atOf is the address a file is opened at.
func atOf(name string) string {
	return "/" + strings.TrimSuffix(strings.TrimSuffix(name, "index.html"), "/")
}

// pictures brings in what the pages show, and only that.
func (s *Set) pictures(names []string, get func(string) (media.File, []byte, error)) error {
	used := map[string]string{} // and the first page it is on
	css := string(s.Files["site.css"])
	placed := reFocus.FindAllString(css, -1)
	s.Files["site.css"] = []byte(reFocus.ReplaceAllString(css, ""))
	for _, name := range names {
		if !isText(name) {
			continue
		}
		for _, m := range reMedia.FindAllStringSubmatch(string(s.Files[name]), -1) {
			if id := m[1]; used[id] == "" {
				used[id] = atOf(name)
			}
		}
	}
	// Where a picture is cut from is said in the style, for every picture
	// there is. Only for those that go.
	for _, rule := range placed {
		if m := reMedia.FindStringSubmatch(rule); used[m[1]] != "" {
			s.Files["site.css"] = append(s.Files["site.css"], rule...)
		}
	}
	if len(css) == 0 {
		delete(s.Files, "site.css")
	}
	exts := map[string]string{}
	for _, id := range slices.Sorted(maps.Keys(used)) {
		f, body, err := get(id)
		if err != nil {
			s.Looks = append(s.Looks, Say{At: used[id], What: "A picture or file on this page is not in your library any more."})
			continue
		}
		called := cmp.Or(f.Name, "A file")
		if len(body) > mostBytes {
			s.Stops = append(s.Stops, Say{At: used[id], What: fmt.Sprintf("%s is %d MB, and online one file can be 25 MB at most. Make it shorter or smaller, or take it off the page.", called, (len(body)+1<<20-1)>>20)})
			continue
		}
		if f.Kind == media.Image {
			clean, err := media.Bare(strings.ToLower(f.Format), body, f.Origin.SourceType)
			if err != nil {
				s.Stops = append(s.Stops, Say{At: used[id], What: "The picture " + called + " may say who made it or where it was taken, and that cannot be taken out of this kind of file. Save it as PNG or JPG, and put it in again."})
				continue
			}
			body = clean
		} else {
			say := " goes online as it is, with everything written in it."
			if f.Format == "mp4" {
				if bare, told, err := media.BareFilm(body); err == nil {
					body, say = bare, ""
					if told {
						say = " may say where it was taken: the camera wrote something beside the picture, and that goes online with it."
					}
				}
			}
			if say != "" {
				s.Looks = append(s.Looks, Say{At: used[id], What: called + say})
			}
		}
		s.Files["media/"+id] = body
		exts[id] = f.Extension()
	}
	s.Files = render.Named(s.Files, exts)
	return nil
}

// look reads every text once more.
func (s *Set) look(own []string) {
	seen, called := map[string]bool{}, map[string]bool{}
	say := func(to *[]Say, at, what string) {
		if !seen[what] {
			seen[what] = true
			*to = append(*to, Say{At: at, What: what})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		if !isText(name) {
			continue
		}
		text, at := string(s.Files[name]), atOf(name)
		if len(codescan.SecretSpans(text)) > 0 {
			say(&s.Stops, at, "There is a secret key on "+at+". Take it out: whoever has it can use what it opens.")
		}
		words := text
		if path.Ext(name) == ".html" {
			words = html.UnescapeString(reTag.ReplaceAllString(text, " "))
		} else if name != "find.json" && !strings.HasSuffix(name, ".md") && !strings.HasSuffix(name, ".txt") && !strings.HasSuffix(name, ".ics") {
			continue
		}
		if m := reOnPC.FindString(words); m != "" {
			say(&s.Looks, at, "It names a place on your computer: "+m)
		}
		for _, h := range pii.Scan(words, own) {
			if h.Kind.Blocking() {
				say(&s.Stops, at, "There is "+h.Shown+" on "+at+". Take it out first.")
				continue
			}
			switch h.Kind {
			case pii.Email:
				say(&s.Looks, at, "Everybody will see the email address "+strings.ToLower(h.Whole)+".")
			case pii.Phone:
				called[digits(h.Whole)] = true
				say(&s.Looks, at, "Everybody will see the telephone number "+h.Whole+".")
			default:
				say(&s.Looks, at, "Everybody will see "+h.Shown+".")
			}
		}
		for _, n := range numbers(text, words) {
			if d := digits(n); !called[d] {
				called[d] = true
				say(&s.Looks, at, "Everybody will see the telephone number "+n+".")
			}
		}
	}
}

// links looks whether what a page points at is there.
func (s *Set) links(leads []string) {
	for _, name := range slices.Sorted(maps.Keys(s.Files)) {
		if path.Ext(name) != ".html" {
			continue
		}
		at, told := atOf(name), map[string]bool{}
		for _, m := range reGoes.FindAllStringSubmatch(string(s.Files[name]), -1) {
			to := html.UnescapeString(m[1] + m[2])
			u, err := url.Parse(strings.TrimSpace(to))
			if err != nil || told[to] {
				continue
			}
			told[to] = true
			if u.Host != "" {
				if onlyHere(u.Hostname()) {
					s.Looks = append(s.Looks, Say{At: at, What: "A link goes to " + u.Host + ", which only your own computer or network has."})
				}
				continue
			}
			if u.Scheme != "" || u.Path == "" {
				if u.Scheme == "file" {
					s.Looks = append(s.Looks, Say{At: at, What: "A link goes to a file on your computer."})
				}
				continue
			}
			if to := path.Join("/", u.Path); !s.Has(to) && !slices.Contains(leads, to) {
				s.Looks = append(s.Looks, Say{At: at, What: "A link goes to " + u.Path + ", and there is nothing there."})
			}
		}
	}
}

// Has says whether an address of the set opens something.
func (s *Set) Has(at string) bool {
	name := strings.Trim(at, "/")
	for _, n := range []string{name, path.Join(name, "index.html"), name + ".html"} {
		if _, ok := s.Files[n]; ok {
			return true
		}
	}
	return false
}

func onlyHere(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, end := range []string{"localhost", ".localhost", ".invalid", ".local", ".internal", ".lan", ".home.arpa"} {
		if host == strings.TrimPrefix(end, ".") || strings.HasSuffix(host, "."+strings.TrimPrefix(end, ".")) {
			return true
		}
	}
	if strings.ContainsAny(host, ":") || strings.Trim(host, "0123456789.") == "" {
		return isLocalIP(host)
	}
	return !strings.Contains(host, ".")
}
