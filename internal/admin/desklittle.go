// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/starter"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/tmpl"
	"github.com/quilzo/quilzo/internal/webfont"
)

// Pages in little: what somebody chooses between, and what they made, is shown
// as the page itself, drawn by what draws it for visitors and made small by
// the browser (the "little" template). A drawing of it would be one more thing
// to keep true, and a photograph would be old by the next morning.

// samplePath is where the ready beginnings are, each as somebody made up had
// filled it in.
const samplePath = "/build/sample/"

// sampleDrawn is one of them: the page, its stylesheet and its colours.
type sampleDrawn struct {
	page, css string
	theme     *theme.Theme
}

// samplesDrawn draws each once. They are the same for everybody and for as
// long as the program runs.
var samplesDrawn sync.Map

func drawnSample(name string) (*sampleDrawn, error) {
	draw, _ := samplesDrawn.LoadOrStore(name, sync.OnceValues(func() (*sampleDrawn, error) { return drawSample(name) }))
	return draw.(func() (*sampleDrawn, error))()
}

func drawSample(name string) (*sampleDrawn, error) {
	kind, _ := feature.SiteKindNamed(name)
	p, err := feature.Sample(kind)
	if err != nil {
		return nil, err
	}
	look, err := p.Site.Look()
	if err != nil {
		return nil, err
	}
	th, _ := theme.New(look, nil)
	set := &webfont.Set{}
	if with, added := set.WithShelf(th.Faces()); added {
		set = with
		th, _ = theme.New(look, set.Families())
	}
	shipped, err := starter.Layouts()
	if err != nil {
		return nil, err
	}
	layouts, err := render.NewLayouts(shipped)
	if err != nil {
		return nil, err
	}
	pages := map[string]any{}
	for _, pg := range p.Pages {
		pages[pg.Name] = pg.Body
	}
	body := pages["index"]
	site := &public.Site{Name: p.Site.Name, IconStyle: th.IconStyle(), Scheme: th.Scheme(),
		Menus: func() (*menu.Set, error) { return &menu.Set{Menus: p.Menus}, nil }}
	src := site.Sources(pages)
	src.Examples = func(string) []any { return feature.SampleGoods(name) }
	ctx, err := src.For("index", body, nil)
	if err != nil {
		return nil, err
	}
	_, layout, err := layouts.For(body)
	if err != nil {
		return nil, err
	}
	out, err := tmpl.RenderMarked(layout, ctx, nil)
	if err != nil {
		return nil, err
	}
	// Nobody presses anything in it, and its other pages are nowhere.
	out = reLeads.ReplaceAllString(out, "$1")
	at := samplePath + name
	out = strings.ReplaceAll(out, siteCSSPath, at+".css")
	return &sampleDrawn{page: smallPictures(out, at), css: starter.Stylesheet(th) + littleCSS, theme: th}, nil
}

var (
	// reImages is a picture on a page, and reCopies what it says of its copies
	// of other widths.
	reImages = lazyre.New(`<img[^>]*>`)
	reCopies = lazyre.New(` srcset="[^"]*"| sizes="[^"]*"`)
	// reLeads is where a link leads.
	reLeads = lazyre.New(`(<a\b[^>]*) href="[^"]*"`)
	// reArt is the address of a picture that comes with the program.
	reArt = lazyre.New(`/art/[a-z0-9.-]+\.jpg`)
)

// smallPictures has a page ask for the narrowest copy of each picture that
// comes with the program, below the address at. A page a hand wide needs no
// other, and a slow computer is a second faster with six of them.
func smallPictures(page, at string) string {
	return reImages.ReplaceAllStringFunc(page, func(img string) string {
		if !reArt.MatchString(img) {
			return img
		}
		return reArt.ReplaceAllStringFunc(reCopies.ReplaceAllString(img, ""), func(a string) string { return at + art.Small(a) })
	})
}

// siteCSSPath is the stylesheet every layout names.
const siteCSSPath = "/site.css"

// handleSample answers for one of the ready beginnings: NAME is the page,
// NAME.css what it is drawn with and NAME/art/… its pictures, in its colours.
func (s *Server) handleSample(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, samplePath)
	name, picture, isPicture := strings.Cut(rest, "/")
	name, isCSS := strings.CutSuffix(name, ".css")
	d, err := drawnSample(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	switch {
	case isPicture:
		to := r.Clone(r.Context())
		to.URL.Path = "/" + picture
		art.Serve(w, to, func(mood string) art.Palette { return art.For(d.theme, mood) }, "private, max-age=3600")
	case isCSS:
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
		_, _ = io.WriteString(w, d.css)
	default:
		framed(w)
		_, _ = io.WriteString(w, d.page)
	}
}

// framed says that what follows is a page, which this admin may show inside
// one of its screens and nobody else may.
func framed(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", adminPolicy("'self'"))
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
}

// asPicture is a page of the person's own, drawn for a picture of it: in the
// look asked for, when it is one they do not wear yet, and with what is still
// to be written as a soft line and not in the brackets it is kept in.
func asPicture(page string, r *http.Request) string {
	page = strings.ReplaceAll(page, `"`+siteCSSPath+`"`, `"`+siteCSSPath+"?little=1"+lookAsked(r)+`"`)
	return softBlanks(smallPictures(page, ""))
}

var (
	reMarkup   = lazyre.New(`<[^>]*>`)
	reAnyBlank = lazyre.New(`\[\[([^\[\]]*)\]\]`)
)

// softBlanks marks each blank in the words of a page, and only takes the
// brackets off inside a tag, where nothing can be marked.
func softBlanks(page string) string {
	if !strings.Contains(page, "[[") {
		return page
	}
	var b strings.Builder
	at := 0
	words := func(s string) { b.WriteString(reAnyBlank.ReplaceAllString(s, `<span class="to-write">$1</span>`)) }
	for _, tag := range reMarkup.FindAllStringIndex(page, -1) {
		words(page[at:tag[0]])
		b.WriteString(reAnyBlank.ReplaceAllString(page[tag[0]:tag[1]], "$1"))
		at = tag[1]
	}
	words(page[at:])
	return b.String()
}

// littleCSS comes after the site's own stylesheet in a picture of a page.
// Nothing moves in a picture, and what is below its edge is not drawn: with
// six or twelve of them on a screen a slow computer had its hands full.
const littleCSS = `
*, *::before, *::after { animation: none !important; transition: none !important; -webkit-backdrop-filter: none !important; backdrop-filter: none !important; }
main > :nth-child(n+6), main ~ * { display: none !important; }
.to-write { border: 2px dashed currentColor; border-radius: .3em; padding: 0 .3em; opacity: .6; -webkit-box-decoration-break: clone; box-decoration-break: clone; }
`
