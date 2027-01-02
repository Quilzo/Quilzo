// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"html"
	"strings"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/letterbox/js"
)

// The scripts a page of this site can carry, and what turns each on.
//
// A page is whole without a script, and the policy it is sent with lets
// none run unless a feature the owner turned on needs one: then exactly
// that script is admitted, by its hash or by a nonce on the page carrying
// it. So whoever reads a page, a person or an agent that built it, can be
// told which scripts are on it and why, and ScriptsIn tells them.

// PageScript is a script on a page: what it does, and what put it there.
type PageScript struct {
	Does string `json:"does"`
	On   string `json:"on"`
}

// pageScripts are the scripts this program puts on pages, by their source
// or by where they are served from.
var pageScripts = []struct {
	body, src string
	PageScript
}{
	{body: offlineJS, PageScript: PageScript{"registers the worker that keeps pages for reading offline", "site.offline"}},
	{body: nativeJS, PageScript: PageScript{"goes back, says when there is no connection and pulls to refresh, once the app is installed", "site.members"}},
	{body: offlineFormsJS, PageScript: PageScript{"sends the forms kept while offline, and says what became of them",
		"app.offline_forms"}},
	{body: pushJS, PageScript: PageScript{"asks for notifications when the visitor presses the button, and only then",
		"app.push, on /notifications"}},
	{body: fieldJS, PageScript: PageScript{"scans a code, finds where somebody is, takes a signature", "an app's fields that are filled in so"}},
	{body: remindJS, PageScript: PageScript{"reminds somebody of a day in what is theirs, when they press the button", "an app's records with a day to be reminded of"}},
	{body: awayJS, PageScript: PageScript{"shows what waits on this device to be sent", "an app's records that may be added without a connection"}},
	{body: liveJS, PageScript: PageScript{"shows a thread's new posts without a reload", "boards, on a page with a thread"}},
	{body: agentJS, PageScript: PageScript{"opens the site's assistant beside the page", "an assistant's launcher"}},
	{body: askVoiceJS, PageScript: PageScript{"speaks, listens and translates for the assistant, on the visitor's device",
		"an assistant's voice or translate option"}},
	{body: askStaticJS, PageScript: PageScript{"answers questions on a static copy of the site", "an assistant, in a static copy"}},
	{src: "/ask-live.js", PageScript: PageScript{"hands a conversation with the assistant to a person", "handoff"}},
	{src: "/account.js", PageScript: PageScript{"a member's passkey sign-in and account", "site.members"}},
	{src: js.First.Path, PageScript: PageScript{"counts a visit without keeping anything in the browser, and asks the letterbox how it is", "a web app that is online, or tried on its owner's computer"}},
	{src: js.Write.Path, PageScript: PageScript{"locks what somebody writes or books in their browser and sends it to the letterbox", "a page of such a web app that somebody writes on"}},
	{src: js.ForPart["people"].Path, PageScript: PageScript{"signs somebody in with their device, and shows what people with an account share", "a web app with accounts"}},
	{src: js.ForPart["side"].Path, PageScript: PageScript{"shows one of two versions of a part of the page", "a trial, or a part that only some visitors are shown"}},
	{src: js.ForPart["letters"].Path, PageScript: PageScript{"locks and sends files, comments and reviews, and opens an answer", "a page that takes one of them"}},
	{src: js.ForPart["ask"].Path, PageScript: PageScript{"asks the chatbot, and shows the sentences it picked from the pages", "a chatbot that a model answers"}},
	{src: js.ForPart["money"].Path, PageScript: PageScript{"leads somebody to the payment company, and says when their time is held", "a service that asks for a deposit"}},
	{src: js.ForPart["bell"].Path, PageScript: PageScript{"asks a device to be rung, when somebody presses the button", "reminders"}},
	{src: js.ForPart["later"].Path, PageScript: PageScript{"shows a page from a minute on, or until one", "a page that comes or goes at a minute"}},
	{body: frameSizerJS, PageScript: PageScript{"sizes each component's frame to what it holds", "site.scripts, on a page with a component"}},
	{body: frameReportJS, PageScript: PageScript{"tells the page how tall a component is", "site.scripts, in a component's frame"}},
}

// notOurs is a script no feature of this program put on the page: one a
// site's own layout holds.
var notOurs = PageScript{"a script none of this program's features put there", "the site's own layout"}

// ScriptElement is a script element a page carries that a browser runs:
// the address it loads from, as written, or the text between its tags,
// and the site's own script it says it is (data-script), or "".
type ScriptElement struct {
	Src, Text, Name string
}

// ScriptElementsIn is each script element in page that a browser runs, in
// order. Data in a script element (structured data, speculation rules, an
// import map) does not run and is left out.
func ScriptElementsIn(page string) []ScriptElement {
	tags := a11y.Tags(page)
	var out []ScriptElement
	for i, t := range tags {
		if t.Name != "script" || t.Closing || !runs(t.Attrs["type"]) {
			continue
		}
		e := ScriptElement{Src: strings.TrimSpace(html.UnescapeString(t.Attrs["src"])),
			Name: html.UnescapeString(t.Attrs["data-script"])}
		if e.Src == "" && i+1 < len(tags) && tags[i+1].Name == "script" && tags[i+1].Closing {
			e.Text = page[t.End:tags[i+1].Start]
		}
		out = append(out, e)
	}
	return out
}

// ScriptsIn names the scripts a page carries, in order. Data in a script
// element (structured data, speculation rules, an import map) does not run
// and is not named.
func ScriptsIn(page string) []PageScript {
	var out []PageScript
	for _, e := range ScriptElementsIn(page) {
		src, _, _ := strings.Cut(e.Src, "?")
		body := e.Text
		named := notOurs
		// One of the site's own scripts, named by the entry that declares it
		// (userscripts.go). The policy, not this, is what lets it run: only
		// the hash of an approved script is admitted.
		if name := e.Name; name != "" && src == "" {
			named = PageScript{"the site's own script " + name + " (quilzo site scripts show " + name + ")", "site.scripts"}
		}
		for _, s := range pageScripts {
			if (s.src != "" && s.src == src) || (s.body != "" && src == "" && s.body == body) {
				named = s.PageScript
				break
			}
		}
		out = append(out, named)
	}
	return out
}

// runs says a script element of this type is a script a browser runs:
// a classic script or a module, and not data.
func runs(typ string) bool {
	switch strings.ToLower(strings.TrimSpace(html.UnescapeString(typ))) {
	case "", "module", "text/javascript", "application/javascript", "application/ecmascript", "text/ecmascript",
		"text/jscript", "application/x-javascript", "text/x-javascript":
		return true
	}
	return false
}
