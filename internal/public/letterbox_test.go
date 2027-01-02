// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"maps"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/letterbox"
	"github.com/quilzo/quilzo/internal/letterbox/js"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/phrase"
	"github.com/quilzo/quilzo/internal/privacy"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/site"
)

const boxAt = "https://salon-letterbox.example.workers.dev"

// evil is a name somebody typed that is full of what ends an element, a
// script and an attribute.
const evil = `Hart's </script><script>alert(1)</script> & "Salon" <!--`

// boxSite is the salon of bookingSite with a contact form, online with a
// letterbox.
func boxSite(t *testing.T, more map[string]any) *Site {
	t.Helper()
	st, _, _, _ := bookingSite(t)
	pages := map[string]any{
		"index":   map[string]any{"title": "Hart's Salon"},
		"contact": map[string]any{"title": "Contact", "form": "contact"},
		"book": map[string]any{"title": "Book", "sections": []any{
			map[string]any{"booking": map[string]any{"title": "Book a cut", "service": "cut"}}}},
	}
	maps.Copy(pages, more)
	if _, err := site.SaveDraft(st.Store, pages, "more", "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := site.Publish(st.Store, ""); err != nil {
		t.Fatal(err)
	}
	set := &form.Set{Forms: []form.Form{{Name: "contact", Label: "Send a message", Notice: "We use it only to answer you.",
		Thanks: `Thanks "a lot" <3`, Fields: []form.Field{
			{Name: "name", Label: "Your name", Kind: form.Line, Required: true},
			{Name: "message", Label: "Your message", Kind: form.Para}}},
		{Name: "old", Label: "Old", Notice: "Nobody.", Closed: true, Fields: []form.Field{{Name: "name", Label: "Name", Kind: form.Line}}}}}
	fs, err := form.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st.Forms = &Forms{Set: func() (*form.Set, error) { return set, nil }, Store: fs}
	st.FilesOnly = true
	st.Letterbox = &Letterbox{At: boxAt, App: "0123456789abcdef", Key: 3, Pub: make([]byte, letterbox.PublicLen),
		Shop: evil, Phone: "+977 1 5550100", Email: "hello@example.org"}
	return st
}

func filesOf(t *testing.T, st *Site) Files {
	t.Helper()
	f, err := st.ForFiles()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

var (
	reData   = regexp.MustCompile(`<script type="application/json" id="qz-box">(.*?)</script>`)
	rePolicy = regexp.MustCompile(`<meta http-equiv="Content-Security-Policy" content="([^"]*)"`)
	reElse   = regexp.MustCompile(`(?s)<p data-box-else>(.*?)</p>\s*<form([^>]*)>`)
)

func policyOf(t *testing.T, page string) map[string]string {
	t.Helper()
	m := rePolicy.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no policy in\n%.400s", page)
	}
	out := map[string]string{}
	for _, d := range strings.Split(html.UnescapeString(m[1]), ";") {
		name, rest, _ := strings.Cut(strings.TrimSpace(d), " ")
		out[name] = rest
	}
	return out
}

// Every page with a form or a calendar writes to the letterbox, and to
// nothing else; and it says how else to reach the shop before the form, for
// whoever has no script.
func TestThePagesWriteToTheLetterbox(t *testing.T) {
	st := boxSite(t, nil)
	files := filesOf(t, st)
	for name, want := range map[string]string{
		"contact/index.html": `data-box="form" data-name="contact" data-ver="`,
		"book/index.html":    `data-box="book" data-service="cut"`,
	} {
		page := string(files.Files[name])
		m := reElse.FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("%s has no form after its other text:\n%s", name, page)
		}
		if !strings.Contains(m[2], want) || !strings.HasSuffix(m[2], " hidden") || strings.Contains(m[2], "method") || strings.Contains(m[2], "action") {
			t.Errorf("%s: the form is <form%s>", name, m[2])
		}
		if !strings.Contains(m[1], `href="tel:+97715550100"`) || !strings.Contains(m[1], `href="mailto:hello@example.org"`) ||
			!strings.Contains(m[1], html.EscapeString(evil)) {
			t.Errorf("%s: without a script it says %s", name, m[1])
		}
		if strings.Contains(page, "form_started") || strings.Contains(page, `name="page"`) || strings.Contains(page, pageField) {
			t.Errorf("%s still has the server's own hidden boxes", name)
		}
		if !strings.Contains(page, `name="website_url"`) {
			t.Errorf("%s has no box that catches a robot", name)
		}
		if !strings.Contains(page, boxStyle) {
			t.Errorf("%s shows the form before it can be sent", name)
		}
		if rep := a11y.Check(name, page); rep.Blocks() {
			t.Errorf("%s is not usable by everybody: %+v", name, rep)
		}
	}
	for name, body := range files.Files {
		if !strings.HasSuffix(name, ".html") || name == "offline/index.html" {
			continue
		}
		page, policy := string(body), policyOf(t, string(body))
		// It runs the scripts it has a use for, and its policy knows no others.
		writes := strings.Contains(page, " data-box=")
		tags, allowed := js.First.Tag(), "example.org"+js.First.Path
		if writes {
			tags += js.Write.Tag()
			allowed += " example.org" + js.Write.Path + " '" + js.LockSum + "'"
			// The page knows what locks a letter by its sum, and takes no other.
			if m := reData.FindStringSubmatch(page); m == nil || !strings.Contains(m[1], `"lock":"`+js.LockSum+`"`) {
				t.Errorf("%s does not know the lock it may run", name)
			}
		}
		if want := slices.Contains([]string{"contact/index.html", "book/index.html", "booking/index.html"}, name); writes != want {
			t.Errorf("somebody writes on %s: %v", name, writes)
		}
		if !strings.Contains(page, "</script>\n"+tags+"\n</head>") || policy["script-src"] != allowed {
			t.Errorf("%s does not run what it needs and nothing else: %s\n%.3000s", name, policy["script-src"], page)
		}
		if policy["connect-src"] != "'self' "+boxAt {
			t.Errorf("%s may speak to %s", name, policy["connect-src"])
		}
	}
	if string(files.Files["qz-lock.js"]) != js.Lock {
		t.Error("what locks a letter is not beside the pages")
	}
	for _, s := range js.Scripts() {
		if string(files.Files[s.Path[1:]]) != string(s.Body) || !strings.Contains(files.Headers, s.Path+"\n  Cache-Control: public, max-age=31536000, immutable\n") {
			t.Errorf("%s is not beside the pages, or is not kept", s.Path)
		}
	}
	if string(files.Files["qz-here.txt"]) != "here\n" || !strings.Contains(files.Headers, "/qz-here.txt\n  Cache-Control: no-store\n") {
		t.Error("a page cannot tell no internet from no letterbox")
	}
	if want := []Boxed{{Name: "contact", Ver: st.openForm("contact").Version(), At: "/contact"}}; !slices.Equal(files.Forms, want) {
		t.Errorf("the forms are %+v", files.Forms)
	}
	if want := []Boxed{{Name: "cut", At: "/book"}}; !slices.Equal(files.Services, want) {
		t.Errorf("the services are %+v", files.Services)
	}
}

// What somebody typed stands in the page as what they typed, and ends nothing.
func TestNothingTypedBreaksOutOfThePage(t *testing.T) {
	st := boxSite(t, nil)
	for name, body := range filesOf(t, st).Files {
		if !strings.HasSuffix(name, ".html") || name == "offline/index.html" {
			continue
		}
		page := string(body)
		if strings.Contains(page, "<script>alert") || strings.Contains(page, `"Salon"`) {
			t.Errorf("%s runs what somebody typed", name)
		}
		m := reData.FindAllStringSubmatch(page, -1)
		if len(m) != 1 {
			t.Fatalf("%s has the data %d times", name, len(m))
		}
		var got struct {
			V                  int
			At, App, Pub, Shop string
			Phone, Email, Zone string
			Key                uint32
			Words, Services    map[string]string
		}
		if err := json.Unmarshal([]byte(m[0][1]), &got); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(page, js.Write.Path) {
			if got.V != 1 || got.At != boxAt || got.App+got.Pub+got.Shop != "" || got.Words != nil {
				t.Errorf("%s, on which nobody writes, says %+v", name, got)
			}
			continue
		}
		pub, err := base64.StdEncoding.DecodeString(got.Pub)
		if err != nil || len(pub) != letterbox.PublicLen || got.V != 1 || got.At != boxAt || got.App != "0123456789abcdef" || got.Key != 3 ||
			got.Shop != evil || got.Phone != "+977 1 5550100" || got.Email != "hello@example.org" || got.Zone != "Europe/London" || got.Services["cut"] != "Haircut" {
			t.Errorf("%s says %+v", name, got)
		}
		if !strings.Contains(got.Words["closed"], evil) || !strings.Contains(got.Words["closed"], "+977 1 5550100, hello@example.org") {
			t.Errorf("%s says %q when it is closed", name, got.Words["closed"])
		}
	}
	page := string(filesOf(t, st).Files["contact/index.html"])
	if !strings.Contains(page, ` data-thanks="Thanks &#34;a lot&#34; &lt;3"`) {
		t.Errorf("the form's own thanks are not in it:\n%s", reElse.FindString(page))
	}
}

// A page of bookings is in every version at one address, in the app's look,
// whatever else the app has.
func TestTheBookingPageIsInEveryVersion(t *testing.T) {
	st := boxSite(t, nil)
	page := string(filesOf(t, st).Files["booking/index.html"])
	for _, want := range []string{`<h1>Your booking</h1>`, `data-box="mine" hidden`, "/site.css", "noindex", "open the whole link you were given", `href="tel:+97715550100"`} {
		if !strings.Contains(page, want) {
			t.Errorf("it has no %s", want)
		}
	}
	if rep := a11y.Check("booking", page); rep.Blocks() {
		t.Errorf("it is not usable by everybody: %+v", rep)
	}
	st.Bookings = nil
	if !strings.Contains(string(filesOf(t, st).Files["booking/index.html"]), mineMark) {
		t.Error("a booking made before the calendar was taken away cannot be seen")
	}
	// A page of the owner's own at that address is theirs, and has it too.
	own := boxSite(t, map[string]any{"booking": map[string]any{"title": "How we book", "sections": []any{
		map[string]any{"prose": map[string]any{"paragraphs": []any{"Come in and ask for Ana."}}}}}})
	page = string(filesOf(t, own).Files["booking/index.html"])
	if !strings.Contains(page, "Ask for Ana") && !strings.Contains(page, "ask for Ana") || strings.Count(page, mineMark) != 1 {
		t.Errorf("the owner's own page is\n%s", page)
	}
	// One that has no part to put it in still has the block.
	own.Layouts = render.OneLayout(`<html><head><title>{{ page.title }}</title></head><body>{{ page.title }}</body></html>`)
	if page = string(filesOf(t, own).Files["booking/index.html"]); strings.Count(page, mineMark) != 1 {
		t.Errorf("without a main part it is\n%s", page)
	}
}

// Without a letterbox there is nothing of all this.
func TestWithoutALetterboxNothingIsAdded(t *testing.T) {
	st := boxSite(t, nil)
	st.Letterbox, st.Bookings = nil, nil
	files := filesOf(t, st)
	for name, body := range files.Files {
		for _, no := range []string{"qz-box", "data-box", "<form class=\"stacked\"", herePath} {
			if strings.Contains(string(body), no) {
				t.Errorf("%s has %q", name, no)
			}
		}
	}
	if files.Files["booking/index.html"] != nil || files.Files["qz-here.txt"] != nil || files.Files["qz-lock.js"] != nil || files.Files[js.First.Path[1:]] != nil || files.Forms != nil || files.Codes != nil ||
		strings.Contains(files.Headers, herePath) {
		t.Error("there is a part of a letterbox")
	}
}

// A form written by hand into a layout writes there as well, however its tag
// is written; one the site knows nothing of is left for finished.Make.
func TestAFormInALayoutWritesThereToo(t *testing.T) {
	st := boxSite(t, nil)
	st.Layouts = render.OneLayout(`<html lang="es"><head><title>{{ page.title }}</title></head><body><main>` +
		"<FORM\n id='f' ACTION='/form/contact#x' data-x=\"a > b\" METHOD=POST><input type=hidden name=form_started value=1><input name=name></FORM>" +
		`<form method="post" action="/form/nothing"><input name="a"></form><form action="/search"><input name="q"></form></main></body></html>`)
	page := string(filesOf(t, st).Files["contact/index.html"])
	if !strings.Contains(page, `<form data-x="a > b" id="f" data-box="form" data-name="contact"`) &&
		!strings.Contains(page, `<form data-x="a &gt; b" id="f" data-box="form" data-name="contact"`) {
		t.Errorf("it is\n%s", page)
	}
	if strings.Contains(page, "form_started") || !strings.Contains(page, `<form method="post" action="/form/nothing">`) || !strings.Contains(page, `<form action="/search" `) {
		t.Errorf("another form was changed:\n%s", page)
	}
	if !strings.Contains(page, "Para ponerse en contacto con") {
		t.Error("a page in Spanish says it in English")
	}
}

// What is closed or gone is not shown, and its owner is told.
func TestWhatIsClosedStaysAndIsSaid(t *testing.T) {
	st := boxSite(t, map[string]any{
		"old":   map[string]any{"title": "Old", "form": "old"},
		"shave": map[string]any{"title": "Shave", "sections": []any{map[string]any{"booking": map[string]any{"service": "shave"}}}},
		"talk":  map[string]any{"title": "Talk", "sections": []any{map[string]any{"comments": map[string]any{"board": "talk"}}}},
	})
	left, err := st.LeftOut()
	if err != nil {
		t.Fatal(err)
	}
	want := []Left{{"old", "the form, which is closed"}, {"shave", "bookings"}, {"talk", "comments"}}
	if !slices.Equal(left, want) {
		t.Errorf("the owner is told of %+v", left)
	}
	if page := string(filesOf(t, st).Files["old/index.html"]); strings.Contains(page, "<form") {
		t.Error("a closed form is shown")
	}
}

// A printed code leads where it led, with its name for the count.
func TestPrintedCodesBecomeLines(t *testing.T) {
	st := boxSite(t, map[string]any{"menu": map[string]any{"title": "Menu"}})
	st.Links = func() (*golink.Set, error) {
		return &golink.Set{Links: []golink.Link{{Name: "window", To: "/menu?size=big#cakes"}, {Name: "poster", To: "/menu"}}}, nil
	}
	files := filesOf(t, st)
	if want := "/go/poster /menu?c=poster 302\n/go/window /menu?size=big&c=window#cakes 302\n"; files.Redirects != want {
		t.Errorf("the lines are\n%s", files.Redirects)
	}
	if !slices.Equal(files.Codes, []string{"poster", "window"}) || !slices.Contains(files.Leads, "/go/poster") {
		t.Errorf("the codes are %v, and %v leads somewhere", files.Codes, files.Leads)
	}
	st.Letterbox = nil
	if files = filesOf(t, st); files.Redirects != "" || files.Codes != nil {
		t.Error("without a letterbox nobody counts them")
	}
}

// Somebody else's code on a page could read what people write before it is
// locked. So it stays, and so does what asks people first; what runs by
// itself, or in a box of its own, goes along.
func TestScriptsThatTalkToOthersStay(t *testing.T) {
	pages := scriptPages()
	pages["hello"] = map[string]any{"title": "Hello", "script": map[string]any{"purpose": "greets people", "runs": "page", "on": []any{"about"}, "code": "window.greets = 1"}}
	st, _, approved := scriptSite(t, pages)
	st.Scripts, st.FilesOnly = true, true
	for name := range pages {
		if site.IsScript(pages[name]) {
			approved[name] = digestOf(t, pages, name)
		}
	}
	before, err := st.LeftOut()
	if err != nil || len(before) != 0 {
		t.Fatalf("without a letterbox the owner was told %v, %v", before, err)
	}
	st.Letterbox = &Letterbox{At: boxAt, Shop: "Hart's"}
	left, err := st.LeftOut()
	if err != nil {
		t.Fatal(err)
	}
	ads := "the script “ads”, which asks people first"
	want := []Left{{"about", ads}, {"index", ads}, {"pricing", ads}, {"pricing", "the script “tag”, which talks to somebody else's address"}}
	if !slices.Equal(left, want) {
		t.Errorf("the owner is told of %+v", left)
	}
	files := filesOf(t, st).Files
	if page := string(files["pricing/index.html"]); strings.Contains(page, "window.counted") || strings.Contains(page, "window.offers") || policyOf(t, page)["connect-src"] != "'self' "+boxAt {
		t.Errorf("the script runs beside what people write:\n%s", page)
	}
	if !strings.Contains(string(files["about/index.html"]), "window.greets") || !strings.Contains(string(files["index.html"]), "component-frame") {
		t.Error("a script that talks to nobody stayed")
	}
}

// The chatbot that quotes the pages is there without anybody to answer, and
// one that asks a model is not, and is named.
func TestTheChatbotThatQuotesThePagesGoesAlong(t *testing.T) {
	st := boxSite(t, map[string]any{"hours": map[string]any{"title": "Hours", "sections": []any{
		map[string]any{"prose": map[string]any{"title": "When we are open", "paragraphs": []any{"We are open on Tuesdays from nine to twelve."}}},
		map[string]any{"ask": map[string]any{"title": "Ask", "assistant": "help", "label": "Your question"}}}}})
	set := &assistant.Set{Assistants: []assistant.Assistant{
		{Name: "help", Title: "Ask us", Public: true, Launcher: &assistant.Launcher{Style: "pill", Label: "Ask"}},
		{Name: "clever", Title: "Clever", Public: true, UseModel: true},
		{Name: "papers", Title: "Papers", Public: true, Documents: []string{"x"}},
		{Name: "inside", Title: "Inside", UseModel: true}}}
	all := &Assistants{Set: func() (*assistant.Set, error) { return set, nil }}
	st.Assistants = all.Quoting()
	files := filesOf(t, st)
	if !strings.Contains(string(files.Files["ask/help/knowledge.json"]), "open on Tuesdays") || files.Files["ask/help/index.html"] == nil || files.Files["agent.css"] == nil {
		t.Errorf("the chatbot has not come along: %v", slices.Sorted(maps.Keys(files.Files)))
	}
	page := string(files.Files["hours/index.html"])
	if !strings.Contains(page, `class="qz-launch-btn" href="/ask/help"`) || strings.Contains(page, agentJS) {
		t.Errorf("its button is not a link:\n%s", page)
	}
	if strings.Contains(string(files.Files["ask/help/index.html"]), "qz-box") {
		t.Error("the chatbot's page writes to the letterbox")
	}
	left, err := st.LeftOut()
	if err != nil || len(left) != 2 || !strings.Contains(left[0].What, "“Clever”") || !strings.Contains(left[1].What, "“Papers”") {
		t.Errorf("the owner is told of %v, %v", left, err)
	}
	if set.Assistants[0].Static || (*Assistants)(nil).Quoting() != nil {
		t.Error("the chatbot itself was changed")
	}
}

// What a page says of what happens with what people send is true of the app
// it is on, and of no other.
func TestThePrivacyPageIsTrueOfThisApp(t *testing.T) {
	script := regexp.MustCompile(`(?s)<script.*?</script>`) // nobody reads that
	page := func(st *Site) string {
		return html.UnescapeString(script.ReplaceAllString(string(filesOf(t, st).Files["privacy/index.html"]), ""))
	}
	paragraphs := []any{"Ana runs this."}
	for _, s := range privacy.Before {
		paragraphs = append(paragraphs, s)
	}
	with := map[string]any{"privacy": map[string]any{"title": "Privacy", "sections": []any{
		map[string]any{"prose": map[string]any{"paragraphs": append(paragraphs, "You can complain.")}}}}}
	st := boxSite(t, with)
	st.Letterbox.Shop = "Hart's Salon"
	for _, s := range append(privacy.Sentences(privacy.App{Shop: "Hart's Salon", Forms: true, Bookings: true}), "Ana runs this.", "You can complain.") {
		if !strings.Contains(page(st), s) {
			t.Errorf("it does not say %q", s)
		}
	}
	if strings.Contains(page(st), "asks you for nothing") {
		t.Error("it says that it asks for nothing, over a form")
	}
	if got := filesOf(t, st).Untold; got != nil {
		t.Errorf("the owner is told to write %v, which is there", got)
	}
	// Only a form, and only a calendar.
	st.Bookings = nil
	if p := page(st); !strings.Contains(p, "What you write in a form is locked") || strings.Contains(p, "The time and the service") {
		t.Error("it speaks of bookings there are none of")
	}
	st = boxSite(t, with)
	st.Forms = nil
	if p := page(st); !strings.Contains(p, "What you write in a booking is locked") || !strings.Contains(p, "The time and the service") {
		t.Error("it speaks of a form there is none of")
	}
	st.Bookings = nil
	if p := page(st); strings.Contains(p, "locked in your browser") || !strings.Contains(p, "We count how often") {
		t.Error("an app that only counts says more than that")
	}
	// A page with a picture from somebody else's address: whether that sets a
	// cookie is not for this program to say.
	st.CSPValue = func() string { return "default-src 'none'; img-src 'self' data: https://pictures.example" }
	if p := page(st); strings.Contains(p, "sets no cookies") {
		t.Error("it promises for somebody else")
	}
	// And as it was, where nothing is online to write to.
	st.Letterbox = nil
	if p := page(st); !strings.Contains(p, privacy.Before[0]) {
		t.Error("finished pages with nothing behind them say something else")
	}
	// The owner's own page is theirs.
	own := boxSite(t, map[string]any{"privacy": map[string]any{"title": "Privacy", "sections": []any{
		map[string]any{"prose": map[string]any{"paragraphs": []any{"We keep nothing. This site sets no cookies, ever."}}}}}})
	if p := page(own); !strings.Contains(p, "We keep nothing. This site sets no cookies, ever.") || strings.Contains(p, "locked in your browser") {
		t.Error("the owner's own words were changed")
	}
	if got := filesOf(t, own).Untold; !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "locked in your browser") }) {
		t.Errorf("the owner is not told what to write: %v", got)
	}
}

// How to reach the shop is what the letterbox was told, or the business, or a
// page; and where there is nothing, no sentence ends in the air.
func TestHowToReachTheShop(t *testing.T) {
	st := boxSite(t, map[string]any{"contact": map[string]any{"title": "Contact", "form": "contact", "sections": []any{
		map[string]any{"features": map[string]any{"items": []any{map[string]any{"title": "Call", "href": "tel:[[your telephone number]]"},
			map[string]any{"title": "Write", "href": "mailto:ana%40example.org?subject=Hi"}}}}}}})
	st.Letterbox.Shop, st.Letterbox.Phone, st.Letterbox.Email = "", "", ""
	if how, _ := reached(st.reach()); how != "ana@example.org" || st.shop() != "Hart's Salon" {
		t.Errorf("%s is reached at %q", st.shop(), how)
	}
	said := st.boxSays("en", "London time", nil)
	if !strings.HasSuffix(said["seen"], "opens its computer. To reach Hart's Salon: ana@example.org") {
		t.Errorf("with no telephone it says %q", said["seen"])
	}
	none := boxSite(t, nil)
	none.Letterbox.Phone, none.Letterbox.Email = "", ""
	for name, s := range none.boxSays("en", "London time", nil) {
		if strings.HasSuffix(strings.TrimSpace(s), ":") || strings.Contains(s, "REACH") || strings.Contains(s, "PHONE") {
			t.Errorf("%s: %q", name, s)
		}
	}
	files := filesOf(t, none)
	if !files.Unreachable || !strings.Contains(string(files.Files["contact/index.html"]), "<p data-box-else>Nothing can be sent from here just now.</p>") {
		t.Error("nobody is told that there is no other way")
	}
	if filesOf(t, boxSite(t, nil)).Unreachable {
		t.Error("there is a telephone number")
	}
}

// A page that changes with the date though nobody changes it is named, and one
// that stays as it is is not.
func TestPagesThatChangeWithTheDateAreNamed(t *testing.T) {
	st := boxSite(t, map[string]any{
		"offer": map[string]any{"title": "Offer", site.Expires: "2099-01-01"},
		"was":   map[string]any{"title": "Was", site.Expires: "2020-01-01"},
		"soon":  map[string]any{"title": "Soon", site.Starts: "2099-01-01"}})
	if got, err := st.Dated(); err != nil || !slices.Equal(got, []string{"/offer", "/soon"}) {
		t.Errorf("%v, %v", got, err)
	}
	st = feedSite(t)
	if got, err := st.Dated(); err != nil || len(got) > 0 {
		t.Errorf("a list that does not change is named: %v, %v", got, err)
	}
	for i := range st.Listings.Set.Listings {
		st.Listings.Set.Listings[i].Where = []listing.Condition{{Field: "bath", Match: listing.Upcoming}}
	}
	if got, err := st.Dated(); err != nil || !slices.Equal(got, []string{"/cloth"}) {
		t.Errorf("what is to come is not named: %v, %v", got, err)
	}
}

// Every word of it is in the languages of the other words, with the same gaps.
func TestTheWordsAreInEveryLanguage(t *testing.T) {
	gaps := regexp.MustCompile(`SHOP|REACH|PHONE|DAY|TIME|\{[a-z]+\}|London`)
	all := []string{toReach, "Nothing can be sent from here just now.", "This is a trial on this computer. Nothing is kept.", "Your booking",
		"To see or cancel your booking, open the whole link you were given."}
	words := slices.Clone(boxWords)
	for _, p := range pageParts {
		if p, ok := p.(partSays); ok {
			for _, kind := range slices.Sorted(maps.Keys(js.ForPart)) {
				words = append(words, p.Says(kind)...)
			}
		}
	}
	for _, p := range boxSite(t, nil).ownPages() {
		all = append(all, p.Title)
	}
	for _, w := range words {
		all = append(all, w.says)
		if w.alone != "" {
			all = append(all, w.alone)
		}
	}
	for _, s := range all {
		s = strings.Replace(s, "ZONE", "London time", 1)
		want := gaps.FindAllString(s, -1)
		slices.Sort(want)
		for _, lang := range phrase.Languages() {
			is, ok := phrase.Say(lang, s)
			got := gaps.FindAllString(is, -1)
			slices.Sort(got)
			if !ok || !slices.Equal(got, want) {
				t.Errorf("%s: %q is %q", lang, s, is)
			}
		}
	}
}

// A page is given out whole, with the policy and the key of today: one that a
// browser kept is not answered "not modified".
func TestAPageWithAScriptIsNeverTheOldOne(t *testing.T) {
	st := boxSite(t, nil)
	r := httptest.NewRequest(http.MethodGet, "/contact", nil)
	r.Header.Set("Accept", "text/html")
	r.Header.Set("If-None-Match", "*")
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("ETag") != "" || !strings.Contains(w.Header().Get("Content-Security-Policy"), js.Write.Path) {
		t.Errorf("%d, ETag %q", w.Code, w.Header().Get("ETag"))
	}
	r = httptest.NewRequest(http.MethodGet, "/site.css", nil)
	w = httptest.NewRecorder()
	st.Handler().ServeHTTP(w, r)
	if strings.Contains(w.Body.String(), "qz-box") {
		t.Error("a stylesheet has the script")
	}
}

// What is tried on the owner's own computer is answered as it is online, and
// kept nowhere.
func TestATrialIsAnsweredAndNothingIsKept(t *testing.T) {
	st := boxSite(t, nil)
	var err error
	if st.Letterbox, err = Trial(); err != nil {
		t.Fatal(err)
	}
	st.FilesOnly = false
	h := st.Handler()
	ask := func(method, to, body string) (int, map[string]any) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, to, strings.NewReader(body)))
		out := map[string]any{}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s: %d %s", method, to, w.Code, w.Body)
		}
		return w.Code, out
	}
	page := getPage(st, "/contact").Body.String()
	if !strings.Contains(page, "This is a trial on this computer. Nothing is kept.") || !strings.Contains(page, `data-box="form"`) || !strings.Contains(page, `"at":""`) {
		t.Errorf("the page is\n%s", page)
	}
	if _, got := ask("POST", "/1/hello", `{"page":"/"}`); got["stamp"] == "" || got["paused"] != false {
		t.Errorf("hello: %v", got)
	}
	// Two seconds ago, for nobody fills in a form at once.
	stamp := strconv.FormatInt(time.Now().Unix()-3, 10) + ".trial"
	sealed := strings.Repeat("s", 1<<10+letterbox.Over)
	line := func(name, ver string, id int) string {
		return fmt.Sprintf(`{"name":%q,"ver":%q,"id":"%032x","key":1,"stamp":%q}`, name, ver, id, stamp) + "\n"
	}
	put := func(name, ver string, id int) string { return line(name, ver, id) + sealed }
	longest := strings.Repeat("s", 64<<10+letterbox.Over)
	ver := st.openForm("contact").Version()
	for _, c := range []struct {
		line string
		code int
		no   any
	}{
		{put("contact", ver, 1), 200, nil},
		{strings.Repeat(" ", 1800) + line("contact", ver, 4) + longest, 200, nil},
		{put("contact", "other", 2), 404, "gone"},
		{put("old", st.formNamed("old").Version(), 3), 503, "closed"},
		{`{"name":"contact","ver":"` + ver + `"}`, 413, "size"},
		{`nonsense`, 400, "words"},
		{strings.Repeat("x", 72<<10), 413, "size"},
	} {
		if code, got := ask("POST", "/1/put", c.line); code != c.code || got["no"] != c.no {
			t.Errorf("put %.60s: %d %v", c.line, code, got)
		}
	}
	_, free := ask("GET", "/1/free?s=cut", "")
	days := free["days"].([]any)
	first := days[0].(map[string]any)
	if free["zone"] != "London time" || len(days) != 7 || free["next"] == "" || first["words"] != "Tuesday 3 November" {
		t.Fatalf("free: %v", free)
	}
	at, _ := json.Marshal(first["times"].([]any)[0].([]any)[0])
	code := "a-private-code"
	hash := sha256.Sum256([]byte("quilzo booking " + code))
	book := func(id int) string {
		return fmt.Sprintf(`{"id":"%032x","service":"cut","start":%s,"code":%q,"key":1,"stamp":%q}`, id, at, hex.EncodeToString(hash[:]), stamp) + "\n" + sealed
	}
	status, got := ask("POST", "/1/book", book(1))
	number, _ := got["number"].(string)
	if status != 200 || !booking.ValidID(number) || got["when"] != "Tuesday 3 November at "+first["times"].([]any)[0].([]any)[1].(string) {
		t.Fatalf("book: %d %v", status, got)
	}
	if status, got = ask("POST", "/1/book", book(1)); status != 200 || got["number"] != number {
		t.Errorf("sent twice, it is booked twice: %d %v", status, got)
	}
	if status, got = ask("POST", "/1/book", book(2)); status != 409 || got["no"] != "taken" {
		t.Errorf("the same time again: %d %v", status, got)
	}
	_, later := ask("GET", "/1/free?s=cut&from="+free["next"].(string), "")
	if later["days"].([]any)[0].(map[string]any)["date"] != free["next"] {
		t.Errorf("later: %v", later)
	}
	mine := `{"number":"` + number + `","code":"` + code + `"}`
	if status, got = ask("POST", "/1/mine", mine); status != 200 || got["state"] != "booked" || got["service"] != "cut" || got["title"] != "Haircut" || got["zone"] != "London time" {
		t.Errorf("mine: %d %v", status, got)
	}
	if status, got = ask("POST", "/1/mine", `{"number":"`+number+`","code":"no"}`); status != 404 || got["no"] != "booking" {
		t.Errorf("somebody else's: %d %v", status, got)
	}
	if status, got = ask("POST", "/1/cancel", mine); status != 200 || got["state"] != "cancelled" {
		t.Errorf("cancel: %d %v", status, got)
	}
	// Nothing of it is in the calendar or among the messages.
	setup, _ := st.Bookings.Setup()
	busy, err := st.Bookings.Book.Window(setup, st.bookingNow())
	kept, kerr := st.Forms.Store.List("contact")
	if err != nil || kerr != nil || len(busy) != 0 || len(kept) != 0 {
		t.Errorf("kept: %v %v %v %v", busy, kept, err, kerr)
	}
	// Online nothing of it answers.
	st.Letterbox = &Letterbox{At: boxAt}
	if w := getPage(st, "/1/free?s=cut"); w.Code != 404 {
		t.Errorf("without the trial it answers %d", w.Code)
	}
}

// A file of scripts is let in by its whole address and no other file with it:
// at each address the pages are at, and on the owner's own computer wherever
// they are asked for.
func TestThePolicyNamesEachScriptAndNoOther(t *testing.T) {
	st := boxSite(t, nil)
	st.BaseURL = "https://salon.example"
	st.Letterbox.Homes = []LetterboxHome{{"https://sample.mine.workers.dev", boxAt}, {"https://salon.example", "https://letters.salon.example"}}
	want := ""
	for _, path := range []string{js.First.Path, js.Write.Path} {
		for _, at := range []string{"salon.example", "sample.mine.workers.dev"} {
			want += " " + at + path
		}
	}
	page := string(filesOf(t, st).Files["contact/index.html"])
	if got := policyOf(t, page)["script-src"]; " "+got != want+" '"+js.LockSum+"'" {
		t.Errorf("the policy lets in %s", got)
	}
	// And it speaks to the letterbox of each, which the script is told.
	if got := policyOf(t, page)["connect-src"]; got != "'self' "+boxAt+" https://letters.salon.example" {
		t.Errorf("the page may speak to %s", got)
	}
	if !strings.Contains(page, `"homes":{"https://salon.example":"https://letters.salon.example","https://sample.mine.workers.dev":"`+boxAt+`"}`) {
		t.Error("the script is not told which letterbox answers where")
	}
	var err error
	if st.Letterbox, err = Trial(); err != nil {
		t.Fatal(err)
	}
	st.FilesOnly = false
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4173/", nil)
	w := httptest.NewRecorder()
	st.Handler().ServeHTTP(w, r)
	if got := w.Header().Get("Content-Security-Policy"); !strings.Contains(got, "script-src 127.0.0.1:4173"+js.First.Path+";") {
		t.Errorf("on the owner's computer it lets in %s", got)
	}
	w = httptest.NewRecorder()
	st.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, js.First.Path, nil))
	if w.Body.String() != string(js.First.Body) || w.Header().Get("Cache-Control") != forGood || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/javascript") {
		t.Errorf("the script is answered %d with %v", w.Code, w.Header())
	}
	if got := w.Header().Get("Content-Security-Policy"); strings.Contains(got, js.Write.Path) {
		t.Errorf("a script of its own has the policy of a page: %s", got)
	}
}

// What a page says it needs is what it is given.
func TestAPageIsGivenTheScriptsItNames(t *testing.T) {
	first, write := js.First.Path, js.Write.Path
	for page, want := range map[string][]string{
		`<p>Nothing</p>`:                             {first},
		`<p>Write data-box="form" there.</p>`:        {first, write},
		`<form data-box="form">`:                     {first, write},
		`<div data-qz="side a">`:                     {first, js.ForPart["side"].Path},
		`<div data-qz="money cut">`:                  {first, write, js.ForPart["money"].Path},
		`<a data-qz="ask"><b data-qz="ask">`:         {first, write, js.ForPart["ask"].Path},
		`<a data-qz="people x"><b data-qz="bell">`:   {first, write, js.ForPart["bell"].Path, js.ForPart["people"].Path},
		`<a data-qz="nobody-knows"><b data-qzz="x">`: {first},
	} {
		var got []string
		for _, s := range needsOf(page).scripts() {
			got = append(got, s.Path)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s is given %v", page, got)
		}
	}
	for name, s := range js.ForPart {
		sum := sha256.Sum256(s.Body)
		if !strings.HasPrefix(s.Path, js.PathIs) || len(s.Body) == 0 || !strings.Contains(s.Tag(), `integrity="sha256-`+base64.StdEncoding.EncodeToString(sum[:])+`"`) {
			t.Errorf("%s: %s, %d bytes", name, s.Tag(), len(s.Body))
		}
	}
}

// The list of what works online is one, and is whole: each has a name of its
// own, and something to say once it works.
func TestTheListOfWhatWorksOnline(t *testing.T) {
	seen := map[string]bool{}
	for _, l := range online {
		if l.name == "" || l.called == "" || l.use == "" || seen[l.name] || !KnownOnline(l.name) || WorksOnline(l.name) != l.works {
			t.Errorf("%+v", l)
		}
		seen[l.name] = true
	}
	works, not := SaysOnline()
	if len(works)+len(not) != len(online) || !WorksOnline("form") || !WorksOnline("booking") || WorksOnline("nothing") || KnownOnline("nothing") {
		t.Errorf("it says %q and %q", works, not)
	}
}
