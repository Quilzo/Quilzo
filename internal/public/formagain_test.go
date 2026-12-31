// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
)

// A form's markup as a site made with an earlier release has it in its
// layout, and as somebody pasted it into one.
const formLayout = `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body><main>
<h1>{{ page.title }}</h1>{% if form %}<form class="stacked" method="post" action="/form/{{ form.name }}"{% if form.multipart %} enctype="multipart/form-data"{% end %}>
{% for f in form.fields %}<p class="field" id="f-{{ f.name }}-field"><label for="f-{{ f.name }}">{{ f.label }}</label>
{% if f.textarea %}<textarea id="f-{{ f.name }}" name="{{ f.name }}" rows="5"{% if f.required %} required{% end %}></textarea>{% end %}
{% if f.choices %}<select id="f-{{ f.name }}" name="{{ f.name }}">{% for c in f.choices %}<option value="{{ c }}">{{ c }}</option>{% end %}</select>{% end %}
{% if f.checkbox %}<input id="f-{{ f.name }}" name="{{ f.name }}" type="checkbox" value="true">{% end %}
{% if f.type %}<input id="f-{{ f.name }}" name="{{ f.name }}" type="{{ f.type }}">{% end %}
{% if f.file %}<input id="f-{{ f.name }}" name="{{ f.name }}" type="file" accept="{{ f.accept }}">{% end %}
{% if f.help %}<span class="hint">{{ f.help }}</span>{% end %}</p>{% end %}
<p class="hp"><input name="website_url" type="text" tabindex="-1"></p><input type="hidden" name="form_started" value="{{ stamp }}">
<button type="submit">Send</button></form>{% end %}</main></body></html>`

func orderForm() form.Form {
	return form.Form{Name: "order", Label: "Order a door", Notice: "Kept 90 days.", Fields: []form.Field{
		{Name: "name", Label: "Your name", Kind: form.Line, Required: true},
		{Name: "email", Label: "Your email", Kind: form.Email, Required: true},
		{Name: "phone", Label: "Telephone", Kind: form.Line},
		{Name: "about", Label: "What is it about?", Kind: form.Choice, Choices: []string{"A new door", "A repair"}},
		{Name: "words", Label: "Tell us more", Kind: form.Para},
		{Name: "health", Label: "Anything about your health", Kind: form.Line, Sensitive: true},
		{Name: "photo", Label: "A picture", Kind: form.File},
		{Name: "yes", Label: "You may write to me", Kind: form.Agree},
	}}
}

// withOrder is a site with that form on /order, drawn through a layout.
func withOrder(t *testing.T, layout string) (*Site, *form.Store) {
	t.Helper()
	st, fs := withForm(t)
	set := &form.Set{Forms: []form.Form{orderForm()}}
	st.Forms.Set = func() (*form.Set, error) { return set, nil }
	st.Layouts = render.OneLayout(layout)
	if _, err := site.SaveDraft(st.Store, map[string]any{
		"index": map[string]any{"title": "Home"}, "order": map[string]any{"title": "Order", "form": "order"}}, "order", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	return st, fs
}

func written(changes map[string]string) url.Values {
	v := url.Values{"name": {`Åsa "Q" O'Neill <b>`}, "email": {"asa@example"}, "phone": {"+44 113 496 0000"}, "about": {"A repair"},
		"words": {"One line.\r\nAnother </textarea><script>alert(1)</script>"}, "health": {"a bad knee"}, "yes": {"true"},
		form.StampField: {signed(time.Now().Add(-9 * time.Second))}}
	for k, s := range changes {
		v.Set(k, s)
	}
	return v
}

// tagOf is the start tag of the box with that name.
func tagOf(t *testing.T, page, name string) string {
	t.Helper()
	for rest := page; ; {
		at, _ := nextControl(rest)
		if at < 0 {
			t.Fatalf("no box called %s in %s", name, page)
		}
		end, _ := tagEnd(rest, at)
		if tagAttrs(rest[at:end])["name"] == name {
			return rest[at:end]
		}
		rest = rest[end:]
	}
}

// A form that is not taken comes back on its own page with every word still
// in it, and what to put right beside the box.
func TestARefusedFormKeepsWhatWasWritten(t *testing.T) {
	pasted := orderForm()
	for name, layout := range map[string]string{
		"an earlier layout": formLayout,
		"pasted markup":     `<!doctype html><html lang="en"><head><title>{{ page.title }}</title></head><body>` + form.Embed(&pasted) + `</body></html>`,
		// Neither on this layout: the form is shown on a page of its own.
		"no form drawn": tpl,
	} {
		t.Run(name, func(t *testing.T) {
			st, fs := withOrder(t, layout)
			w := post(t, st, "/form/order", written(nil))
			page := w.Body.String()
			if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
				t.Fatalf("answered %d, kept as %q", w.Code, w.Header().Get("Cache-Control"))
			}
			if subs, _ := fs.List("order"); len(subs) != 0 {
				t.Error("it was kept as well")
			}
			for box, want := range map[string]string{"name": `Åsa "Q" O'Neill <b>`, "email": "asa@example", "phone": "+44 113 496 0000"} {
				if got := tagAttrs(tagOf(t, page, box))["value"]; got != want {
					t.Errorf("%s holds %q", box, got)
				}
			}
			if !strings.Contains(page, `<option value="A repair" selected>`) || strings.Contains(page, `<option value="A new door" selected>`) {
				t.Error("the choice was lost")
			}
			if _, on := tagAttrs(tagOf(t, page, "yes"))["checked"]; !on {
				t.Error("the tick was lost")
			}
			if !strings.Contains(page, "One line.\r\nAnother &lt;/textarea&gt;&lt;script&gt;") || strings.Contains(page, "<script>alert(1)") {
				t.Error("the message was lost, or got out of its box")
			}
			email := tagAttrs(tagOf(t, page, "email"))
			about := strings.Fields(email["aria-describedby"])
			if email["aria-invalid"] != "true" || len(about) == 0 || about[0] != "problem-email" {
				t.Errorf("the box with the mistake says %v", email)
			}
			if _, on := email["autofocus"]; !on || strings.Count(page, " autofocus") != 1 {
				t.Error("the page does not open at the box with the mistake")
			}
			if !strings.Contains(page, `id="problem-email">This is not a whole email address. One looks like name@example.com.</span>`) {
				t.Error("nothing beside the box says what is wrong")
			}
			if tagAttrs(tagOf(t, page, "name"))["aria-invalid"] != "" {
				t.Error("a right answer is said to be wrong")
			}
			if !strings.Contains(page, "One answer needs another look.") || !strings.Contains(page, `<a href="#`+email["id"]+`">Your email</a>`) {
				t.Error("nothing above the form says what to do")
			}
		})
	}
}

// What a site marked sensitive is not sent back to a screen others may see.
func TestARefusedFormShowsNothingSensitive(t *testing.T) {
	st, _ := withOrder(t, formLayout)
	page := post(t, st, "/form/order", written(nil)).Body.String()
	if strings.Contains(page, "a bad knee") {
		t.Error("a sensitive answer was shown")
	}
	if box := tagAttrs(tagOf(t, page, "health")); box["aria-describedby"] != "again-health" || !strings.Contains(page, "It is private, so it is not shown here.") {
		t.Errorf("nothing says it has to be written again: %v", box)
	}
}

// Everything wrong is said at once, and each in its own words.
func TestARefusedFormSaysEverythingAtOnce(t *testing.T) {
	st, _ := withOrder(t, formLayout)
	page := post(t, st, "/form/order", written(map[string]string{"name": " ", "about": "Neither"})).Body.String()
	for _, want := range []string{"3 answers need another look.", `id="problem-name">Fill this in.`, `id="problem-email">This is not a whole email address.`, `id="problem-about">Choose one.`} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q", want)
		}
	}
}

// A file has to be chosen again, which only the person can do.
func TestARefusedFormAsksForTheFileAgain(t *testing.T) {
	st, _ := withOrder(t, formLayout)
	var body bytes.Buffer
	m := multipart.NewWriter(&body)
	for k, v := range written(nil) {
		_ = m.WriteField(k, v[0])
	}
	part, _ := m.CreateFormFile("photo", "door.png")
	_, _ = part.Write([]byte("\x89PNG\r\n\x1a\n0000"))
	_ = m.Close()
	req := httptest.NewRequest(http.MethodPost, "/form/order", &body)
	req.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, req)
	page := w.Body.String()
	box := tagAttrs(tagOf(t, page, "photo"))
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(box["aria-describedby"], "photo") || !strings.Contains(page, "hoose") {
		t.Fatalf("%d, the file's box says %v", w.Code, box)
	}
	if box["value"] != "" {
		t.Error("a page chose a file")
	}
}

// It comes back on the page it was sent from, and what another site had
// somebody's browser send is not shown on this one as theirs.
func TestARefusedFormComesBackWhereItWas(t *testing.T) {
	st, _ := withOrder(t, formLayout)
	if _, err := site.SaveDraft(st.Store, map[string]any{"index": map[string]any{"title": "Home"},
		"another": map[string]any{"title": "Another", "form": "order"}, "order": map[string]any{"title": "Order", "form": "order"}}, "two", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	send := func(head map[string]string) string {
		req := httptest.NewRequest(http.MethodPost, "/form/order", strings.NewReader(written(nil).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for k, v := range head {
			req.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		st.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusUnprocessableEntity {
			t.Errorf("answered %d", w.Code)
		}
		return w.Body.String()
	}
	for from, title := range map[string]string{"http://example.com/order": "Order", "http://example.com/another?a=b": "Another",
		"": "Another", "https://elsewhere.example/order": "Another", "http://example.com/gone": "Another"} {
		if page := send(map[string]string{"Referer": from}); !strings.Contains(page, "<title>Not sent yet. "+title+"</title>") {
			t.Errorf("sent from %q it came back elsewhere", from)
		}
	}
	if page := send(map[string]string{"Sec-Fetch-Site": "cross-site"}); strings.Contains(page, "asa@example") || !strings.Contains(page, "not a whole email address") {
		t.Error("another site's words are shown as the visitor's own")
	}
}

// Sent too soon after the page was opened, which a browser that fills in
// boxes can do for somebody: what they wrote is kept, and what to do is said.
func TestAFormSentTooSoonKeepsWhatWasWritten(t *testing.T) {
	st, _ := withOrder(t, formLayout)
	v := written(map[string]string{"email": "asa@example.org"})
	v.Set(form.StampField, signed(time.Now()))
	w := post(t, st, "/form/order", v)
	page := w.Body.String()
	if w.Code != http.StatusUnprocessableEntity || tagAttrs(tagOf(t, page, "email"))["value"] != "asa@example.org" {
		t.Errorf("answered %d and lost the words", w.Code)
	}
	if !strings.Contains(page, "press the button again") || strings.Contains(page, "aria-invalid") || strings.Contains(strings.ToLower(page), "honeypot") {
		t.Error("it does not say what to do")
	}
	if stamp := tagAttrs(tagOf(t, page, form.StampField))["value"]; stamp == "" {
		t.Error("the page has no time of its own to send again with")
	}
}

// A browser that names no page, as on one with a booking or an app, still has
// the form come back on the page it was on: the form says which that is.
func TestARefusedFormSaysWhichPageItWasOn(t *testing.T) {
	st, _ := withOrder(t, formLayout)
	if _, err := site.SaveDraft(st.Store, map[string]any{"index": map[string]any{"title": "Home", "form": "order"},
		"a": map[string]any{"title": "First", "form": "order"}, "order": map[string]any{"title": "Order", "form": "order"}}, "three", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	for at, title := range map[string]string{"/": "Home", "/order": "Order", "/a": "First"} {
		on := tagAttrs(tagOf(t, getPage(st, at).Body.String(), pageField))["value"]
		page := post(t, st, "/form/order", written(map[string]string{pageField: on})).Body.String()
		if !strings.Contains(page, "<title>Not sent yet. "+title+"</title>") {
			t.Errorf("sent from %s, which says it is %q, it came back elsewhere", at, on)
		}
	}
	page := post(t, st, "/form/order", written(map[string]string{pageField: `"><script>x`})).Body.String()
	if !strings.Contains(page, "Not sent yet. First") || strings.Contains(page, "<script>x") {
		t.Error("a page that is not one of this site's is believed")
	}
}

// What is put right is sent at once, however fast: the page was read long
// enough the first time.
func TestAMendedFormIsTakenAtOnce(t *testing.T) {
	st, store := withOrder(t, formLayout)
	first := written(nil)
	again := post(t, st, "/form/order", first).Body.String()
	stamp := tagAttrs(tagOf(t, again, form.StampField))["value"]
	if stamp != first.Get(form.StampField) {
		t.Error("the page starts its clock again")
	}
	w := post(t, st, "/form/order", written(map[string]string{"email": "asa@example.org", form.StampField: stamp}))
	if w.Code != http.StatusOK {
		t.Errorf("answered %d", w.Code)
	}
	if kept, err := store.List("order"); err != nil || len(kept) != 1 {
		t.Errorf("%d kept, %v", len(kept), err)
	}
}

// The page of one record, a post or something for sale, does as any page: a
// form on it comes back there, and it speaks the site's language.
func TestARecordsPageIsAPageLikeAnyOther(t *testing.T) {
	st := blogSite(t)
	withForms, _ := withOrder(t, formLayout)
	st.Forms, st.StampKey = withForms.Forms, withForms.StampKey
	st.Locales = &i18n.Config{Default: "fr", Locales: []i18n.Locale{"fr"}}
	if _, err := site.SaveDraft(st.Store, map[string]any{"index": map[string]any{"title": "Crumb"}, "about": map[string]any{"title": "About", "form": "order"},
		"post": map[string]any{"detail": "latest_posts", "detail_key": "slug", "form": "order"}}, "asks", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	read := getPage(st, "/post/rye").Body.String()
	if !strings.Contains(read, "(facultatif)") || strings.Contains(read, "(optional)") {
		t.Error("a post's page has this program's own words in another language than its own")
	}
	on := tagAttrs(tagOf(t, read, pageField))["value"]
	w := post(t, st, "/form/order", written(map[string]string{pageField: on}))
	page := w.Body.String()
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(page, "Rye, at last") || tagAttrs(tagOf(t, page, "name"))["value"] == "" {
		t.Errorf("answered %d, and not on the post it was sent from (%q)", w.Code, on)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("ETag") != "" {
		t.Errorf("what somebody wrote may be kept: %v", w.Header())
	}
	page = post(t, st, "/form/order", written(map[string]string{pageField: "post/gone"})).Body.String()
	if tagAttrs(tagOf(t, page, "name"))["value"] == "" {
		t.Error("a post taken down took what was written with it")
	}
}
