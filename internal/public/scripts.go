// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"html"
	"strings"

	"github.com/quilzo/quilzo/internal/a11y"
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
	{body: liveJS, PageScript: PageScript{"shows a thread's new posts without a reload", "boards, on a page with a thread"}},
	{body: agentJS, PageScript: PageScript{"opens the site's assistant beside the page", "an assistant's launcher"}},
	{body: askVoiceJS, PageScript: PageScript{"speaks, listens and translates for the assistant, on the visitor's device",
		"an assistant's voice or translate option"}},
	{body: askStaticJS, PageScript: PageScript{"answers questions on a static copy of the site", "an assistant, in a static copy"}},
	{src: "/ask-live.js", PageScript: PageScript{"hands a conversation with the assistant to a person", "handoff"}},
	{src: "/account.js", PageScript: PageScript{"a member's passkey sign-in and account", "site.members"}},
}

// notOurs is a script no feature of this program put on the page: one a
// site's own layout holds.
var notOurs = PageScript{"a script none of this program's features put there", "the site's own layout"}

// ScriptsIn names the scripts a page carries, in order. Data in a script
// element (structured data, speculation rules, an import map) does not run
// and is not named.
func ScriptsIn(page string) []PageScript {
	tags := a11y.Tags(page)
	var out []PageScript
	for i, t := range tags {
		if t.Name != "script" || t.Closing || !runs(t.Attrs["type"]) {
			continue
		}
		src, _, _ := strings.Cut(strings.TrimSpace(html.UnescapeString(t.Attrs["src"])), "?")
		body := ""
		if src == "" && i+1 < len(tags) && tags[i+1].Name == "script" && tags[i+1].Closing {
			body = page[t.End:tags[i+1].Start]
		}
		named := notOurs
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
