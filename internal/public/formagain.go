// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"context"
	"errors"
	"fmt"
	"html"
	"iter"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// A form that was not taken is shown again, on the page it was sent from,
// with everything somebody wrote still in it and what to put right beside the
// box it is about.
//
// It was answered with a page of its own that said "Your email does not look
// like an address" and had a link to the front page. A telephone that has
// closed the page behind it, or a browser that does not keep what was typed,
// had lost all of it, and somebody who types with difficulty wrote it twice or
// gave up.
//
// Done on the page as it is drawn and not in the layouts: a site keeps the
// layouts it was made with, and a form may be one somebody pasted into theirs
// (form.Embed). What is known of a form's markup is its address and its
// fields' names, which is all this needs.
type formAgain struct {
	form   *form.Form
	values map[string]string
	files  map[string]form.Upload
	// says is what is wrong with the whole, and problems with each answer.
	says     string
	problems []form.Problem
}

type formAgainKey struct{}

// pageField carries which page a form stands on.
//
// A browser names it too, unless the page or the person asks it not to: one
// with a booking or an app on it does, and somebody who wrote to the shop from
// the French page was shown the form again on another, or on none.
const pageField = "form_page"

// saysPage is a page each form of which says which page it is on.
func saysPage(page, name string) string {
	var b strings.Builder
	done := 0
	for at := range formsOn(page) {
		b.WriteString(page[done:at] + `<input type="hidden" name="` + pageField + `" value="` + escape(name) + `">`)
		done = at
	}
	return b.String() + page[done:]
}

// formsOn is every form of this site's own on a page: where what is in it
// begins, and its name.
func formsOn(page string) iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		for from := 0; ; {
			i := asciifold.Index(page[from:], "<form")
			if i < 0 {
				return
			}
			at := from + i
			end, ok := tagEnd(page, at)
			if !ok {
				return
			}
			from = end
			if !isTagBoundary(page, at+len("<form")) {
				continue
			}
			name, ours := strings.CutPrefix(tagAttrs(page[at:end])["action"], "/form/")
			if ours && !yield(end, strings.TrimSuffix(name, "/")) {
				return
			}
		}
	}
}

func formBack(r *http.Request) *formAgain {
	a, _ := r.Context().Value(formAgainKey{}).(*formAgain)
	return a
}

// refuse answers a form that was not taken.
func (st *Site) refuse(w http.ResponseWriter, r *http.Request, f *form.Form,
	values map[string]string, files map[string]form.Upload, why error) {

	a := &formAgain{form: f, values: values, files: files}
	var refused *form.Refused
	switch {
	case errors.As(why, &refused):
		a.problems = refused.Problems
	case errors.Is(why, form.ErrSpam):
		// Not what gave it away: a script reads this too.
		a.says = "This was not accepted. Wait a few seconds, then press the button again."
	case errors.Is(why, form.ErrOld):
		a.says = "This page was open for more than a day, so this was not sent. Look through what you wrote, then press the button again."
	case f.Closed:
		a.says = "This form is closed just now, so this was not sent."
	default:
		a.says = form.Sentence(forVisitor(why))
	}
	// Words another site put into somebody's browser are not shown on this
	// one as theirs. A browser says when it was another site that sent them.
	if f.Closed || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		st.formResult(w, r, f, strings.TrimSpace(a.says+" "+a.list()))
		return
	}
	at := st.formSentFrom(r, f.Name, values[pageField])
	if at == nil {
		st.formAlone(w, r, a)
		return
	}
	next := r.Clone(context.WithValue(r.Context(), formAgainKey{}, a))
	next.Method, next.URL, next.Body = http.MethodGet, at, http.NoBody
	next.Header.Del("If-None-Match")
	st.page(w, next)
}

// list is every problem in a line of words, where there is no form to show
// them beside.
func (a *formAgain) list() string {
	var all []string
	for _, p := range a.problems {
		all = append(all, a.label(p.Field)+": "+p.Says)
	}
	return strings.Join(all, " ")
}

func (a *formAgain) label(name string) string {
	for _, fl := range a.form.Fields {
		if fl.Name == name && fl.Label != "" {
			return fl.Label
		}
	}
	return name
}

// formSentFrom is the address of the page a form was sent from: the one the
// browser names, or the form itself, when it is a page here, and else the
// first that has the form.
func (st *Site) formSentFrom(r *http.Request, name, says string) *url.URL {
	pages, _, err := st.pages()
	if err != nil {
		return nil
	}
	query := ""
	if from, err := url.Parse(r.Referer()); err == nil && from.Host == r.Host && from.Host != "" {
		says, query = strings.Trim(from.Path, "/"), from.RawQuery
		if says == "" {
			says = st.indexName()
		}
	}
	if st.isPage(pages, says) {
		return &url.URL{Path: PagePath(says), RawQuery: query}
	}
	if on := st.pagesOffering(pages, name); len(on) > 0 {
		slices.Sort(on)
		return &url.URL{Path: PagePath(on[0])}
	}
	return nil
}

// isPage reports whether a name is a page of this site, one for its members,
// or that of a record a page draws.
func (st *Site) isPage(pages map[string]any, name string) bool {
	if _, public := pages[name]; public {
		return true
	}
	if base, key, two := strings.Cut(name, "/"); two && key != "" && !strings.Contains(key, "/") {
		if _, draws := detailOf(pages[base]); draws {
			return true
		}
	}
	_, _, members := st.memberPage(name)
	return members
}

// formAlone shows the form on a page of its own: one a chatbot offered is on
// no page of the site.
func (st *Site) formAlone(w http.ResponseWriter, r *http.Request, a *formAgain) {
	if len(a.problems) == 0 {
		// Refused whole, as a script's is: it is not handed the form's
		// markup, trap and all, by the answer that refuses it.
		st.formResult(w, r, a.form, a.says)
		return
	}
	markup := reComment.ReplaceAllString(form.Embed(a.form), "")
	markup = strings.Replace(markup, "{{ stamp }}", escape(st.stamp(st.formsNow())), 1)
	markup = strings.Replace(markup, "<form ", `<form class="stacked" `, 1)
	markup = strings.ReplaceAll(markup, "  <p>\n    <label", "  <p class=\"field\">\n    <label")
	markup, _ = a.into(markup)
	title := a.form.Label
	if title == "" {
		title = "Not sent yet"
	}
	w.Header().Set("Cache-Control", "no-store")
	st.plain(w, r, http.StatusUnprocessableEntity, plainPage{title: title, own: true, text: a.form.Intro,
		more: markup, link: "/", linkText: "Back to the site"})
}

var reComment = lazyre.New(`(?s)<!--.*?-->`)

// into is a page with the form on it filled in again, and whether it has it.
func (a *formAgain) into(page string) (string, bool) {
	for end, name := range formsOn(page) {
		if name != a.form.Name {
			continue
		}
		stop := asciifold.Index(page[end:], "</form")
		if stop < 0 {
			stop = len(page) - end
		}
		body, found := a.fill(page[end : end+stop])
		out := page[:end] + a.summary(found) + body + page[end+stop:]
		// Said first by a screen reader, which reads a new page's title.
		if t := asciifold.Index(out, "<title>"); t >= 0 && t < end {
			t += len("<title>")
			out = out[:t] + "Not sent yet. " + out[t:]
		}
		return out, true
	}
	return page, false
}

// summary is what stands above the form: that it was not sent, and what to
// put right, each a link to its box.
func (a *formAgain) summary(found map[string]string) string {
	says := a.says
	switch {
	case len(a.problems) == 1:
		says = "Not sent yet. One answer needs another look."
	case len(a.problems) > 1:
		says = fmt.Sprintf("Not sent yet. %d answers need another look.", len(a.problems))
	}
	var b strings.Builder
	// Where there is no box to go to, the page opens here.
	open := ` tabindex="-1" autofocus`
	for _, p := range a.problems {
		if _, ok := found[p.Field]; ok {
			open = ""
		}
	}
	b.WriteString("\n" + `<div class="notice notice-critical" role="alert"` + open + `><p><strong>` + escape(says) + "</strong></p>")
	if len(a.problems) > 0 {
		b.WriteString("<ul>")
		for _, p := range a.problems {
			b.WriteString("<li>")
			id := found[p.Field]
			if id != "" {
				b.WriteString(`<a href="#`)
				b.WriteString(escape(id))
				b.WriteString(`">`)
			}
			b.WriteString(escape(a.label(p.Field)))
			if id != "" {
				b.WriteString("</a>")
			}
			b.WriteString(": <span>" + escape(p.Says) + "</span></li>")
		}
		b.WriteString("</ul>")
	}
	b.WriteString("</div>\n")
	return b.String()
}

// fill puts what was written back into a form's boxes, and what is wrong with
// an answer beside its own. It says which fields it found, and their ids.
//
// What somebody wrote in a field the site marked sensitive is not sent back
// to a screen others may see, and no page can choose a file for anybody: both
// are asked for again.
func (a *formAgain) fill(body string) (string, map[string]string) {
	wrong := map[string]string{}
	for _, p := range a.problems {
		wrong[p.Field] = p.Says
	}
	fields := map[string]form.Field{}
	for _, fl := range a.form.Fields {
		fields[fl.Name] = fl
	}
	found := map[string]string{}
	focused := len(a.problems) == 0
	var b strings.Builder
	for {
		at, what := nextControl(body)
		if at < 0 {
			break
		}
		end, ok := tagEnd(body, at)
		if !ok {
			break
		}
		tag := body[at:end]
		attrs := tagAttrs(tag)
		kind := strings.ToLower(attrs["type"])
		fl, asked := fields[attrs["name"]]
		if was := a.values[form.StampField]; attrs["name"] == form.StampField && was != "" && len(a.problems) > 0 {
			// The time it was first read, which passed: one letter put
			// right within a second or two was taken for a script's.
			b.WriteString(body[:at] + withAttr(tag, "value", was))
			body = body[end:]
			continue
		}
		if !asked || what == "input" && (kind == "hidden" || kind == "submit" || kind == "button" || kind == "image" || kind == "reset") {
			b.WriteString(body[:end])
			body = body[end:]
			continue
		}
		_, before := found[fl.Name]
		found[fl.Name] = attrs["id"]
		value, wrote := a.values[fl.Name], strings.TrimSpace(a.values[fl.Name]) != ""
		note, id := wrong[fl.Name], ""
		switch _, sent := a.files[fl.Name]; {
		case note != "":
			id = "problem-" + fl.Name
			tag = withAttr(tag, "aria-invalid", "true")
			if !focused {
				tag, focused = withAttr(tag, "autofocus", ""), true
			}
		case fl.Kind == form.File && sent:
			note, id = "Choose the file again. A page cannot do that for you.", "again-"+fl.Name
		case fl.Sensitive && wrote:
			note, id = "Fill this in again. It is private, so it is not shown here.", "again-"+fl.Name
		}
		if fl.Sensitive {
			value, wrote = "", false
		}
		if note != "" {
			about := id
			if was := attrs["aria-describedby"]; was != "" {
				about += " " + was
			}
			tag = withAttr(tag, "aria-describedby", about)
		}
		b.WriteString(body[:at])
		if note != "" && !before {
			b.WriteString(`<span class="field-problem" id="` + escape(id) + `">` + escape(note) + "</span>\n")
		}
		body = body[end:]
		switch {
		case what == "textarea" || what == "select":
			stop := asciifold.Index(body, "</"+what)
			if stop < 0 {
				b.WriteString(tag)
				continue
			}
			inner := body[:stop]
			body = body[stop:]
			if what == "select" {
				inner = pick(inner, value)
			} else {
				// A browser leaves out the first line break after the tag.
				inner = "\n" + escape(value)
			}
			b.WriteString(tag + inner)
		case kind == "checkbox":
			tag = withoutAttr(tag, "checked")
			if wrote {
				tag = withAttr(tag, "checked", "")
			}
			b.WriteString(tag)
		case kind == "radio":
			tag = withoutAttr(tag, "checked")
			if wrote && attrs["value"] == value {
				tag = withAttr(tag, "checked", "")
			}
			b.WriteString(tag)
		case kind == "file" || kind == "password":
			b.WriteString(tag)
		default:
			b.WriteString(withAttr(tag, "value", value))
		}
	}
	b.WriteString(body)
	return b.String(), found
}

// pick marks the option that was chosen.
func pick(options, value string) string {
	var b strings.Builder
	for {
		at := asciifold.Index(options, "<option")
		if at < 0 {
			break
		}
		end, ok := tagEnd(options, at)
		if !ok {
			break
		}
		tag := withoutAttr(options[at:end], "selected")
		is, has := tagAttrs(tag)["value"]
		if !has {
			words := options[end:]
			if i := strings.IndexByte(words, '<'); i >= 0 {
				words = words[:i]
			}
			is = strings.TrimSpace(html.UnescapeString(words))
		}
		if value != "" && is == value {
			tag = withAttr(tag, "selected", "")
		}
		b.WriteString(options[:at] + tag)
		options = options[end:]
	}
	return b.String() + options
}

// nextControl is where the next box somebody fills in begins, and which kind.
func nextControl(s string) (int, string) {
	at, what := -1, ""
	for _, t := range []string{"input", "textarea", "select"} {
		for from := 0; ; {
			i := asciifold.Index(s[from:], "<"+t)
			if i < 0 {
				break
			}
			i += from
			if isTagBoundary(s, i+1+len(t)) {
				if at < 0 || i < at {
					at, what = i, t
				}
				break
			}
			from = i + 1
		}
	}
	return at, what
}

// withAttr is a start tag with an attribute set to a value, in place of the
// one it had; an empty value for one that is only there or not.
func withAttr(tag, name, value string) string {
	tag = withoutAttr(tag, name)
	cut := len(tag) - 1
	if strings.HasSuffix(tag, "/>") {
		cut--
	}
	set := " " + name
	if value != "" || name == "value" {
		set += "=" + quoteAttr(value)
	}
	return strings.TrimRight(tag[:cut], " \t\r\n\f") + set + tag[cut:]
}

// withoutAttr is a start tag without an attribute, however often it is there.
func withoutAttr(tag, name string) string {
	for {
		less := cutAttr(tag, name)
		if less == tag {
			return tag
		}
		tag = less
	}
}

func cutAttr(tag, name string) string {
	const space = " \t\r\n\f"
	i := strings.IndexAny(tag, space)
	for i >= 0 && i < len(tag) {
		start := i
		i += len(tag[i:]) - len(strings.TrimLeft(tag[i:], space))
		word := i
		for i < len(tag) && !strings.ContainsRune(space+"=>", rune(tag[i])) {
			i++
		}
		if i == word {
			break
		}
		called := tag[word:i]
		j := i + len(tag[i:]) - len(strings.TrimLeft(tag[i:], space))
		if j < len(tag) && tag[j] == '=' {
			j++
			j += len(tag[j:]) - len(strings.TrimLeft(tag[j:], space))
			if j < len(tag) && (tag[j] == '"' || tag[j] == '\'') {
				k := strings.IndexByte(tag[j+1:], tag[j])
				if k < 0 {
					break
				}
				j += k + 2
			} else {
				for j < len(tag) && !strings.ContainsRune(space+">", rune(tag[j])) {
					j++
				}
			}
			i = j
		}
		if strings.EqualFold(called, name) {
			return tag[:start] + tag[i:]
		}
	}
	return tag
}
