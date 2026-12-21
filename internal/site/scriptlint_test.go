// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"slices"
	"strings"
	"testing"
)

func boxedLint(code string, connects ...string) Script {
	return Script{Purpose: "p", Runs: Boxed, Consent: Necessary, Code: code, Connects: connects}
}

func pageLint(code string, connects ...string) Script {
	return Script{Purpose: "p", Runs: OnPage, On: []string{"pricing"}, Consent: Necessary, Code: code, Connects: connects}
}

// saw reports whether the lint found kind, saying want, on line.
func saw(fs []LintFinding, kind, want string, line int) bool {
	for _, f := range fs {
		if f.Kind == kind && strings.Contains(f.What, want) && (f.Line == line || slices.Contains(f.Also, line)) {
			return true
		}
	}
	return false
}

// Each rule, caught on the line it is on.
func TestTheLintNamesWhatAScriptDoes(t *testing.T) {
	loader := pageLint(`import("https://cdn.example/m.js")`)
	loader.Loads = []string{"https://cdn.example"}
	for _, c := range []struct {
		name string
		s    Script
		kind string
		want string
		line int
	}{
		// What a box cannot do.
		{"a cookie", boxedLint(`var c = document.cookie;`), LintCannot, "cannot use document.cookie", 1},
		{"storage", boxedLint("x = 1;\nlocalStorage.setItem('a', 1)"), LintCannot, "cannot use localStorage", 2},
		{"the session's storage", boxedLint(`sessionStorage.getItem("a")`), LintCannot, "sessionStorage", 1},
		{"a database", boxedLint(`indexedDB.open("db")`), LintCannot, "indexedDB", 1},
		{"storage by its name in brackets", boxedLint(`window["localStorage"].x = 1`), LintCannot, "localStorage", 1},
		{"the top window", boxedLint(`window.top.location = "https://x.example"`), LintCannot, "cannot reach the page (window.top", 1},
		{"the parent's document", boxedLint("\n\nparent.document.body"), LintCannot, "parent.document", 3},
		{"the top's location", boxedLint(`top.location.href = "/"`), LintCannot, "top.location", 1},
		{"an alert", boxedLint(`alert("hi")`), LintCannot, "cannot show alert()", 1},
		{"a confirmation", boxedLint(`if (confirm("sure?")) {}`), LintCannot, "confirm()", 1},
		{"a window", boxedLint(`window.open("https://x.example")`), LintCannot, "cannot open a window", 1},
		{"a form sent", boxedLint(`form.submit()`), LintCannot, "cannot send a form", 1},
		{"an origin not declared", boxedLint(`fetch("https://api.other.example/x")`, "https://api.example"),
			LintCannot, "cannot reach https://api.other.example (fetch): connects does not name it", 1},
		{"a socket", boxedLint(`new WebSocket("wss://live.other.example")`), LintCannot, "https://live.other.example (WebSocket)", 1},
		{"events", boxedLint(`new EventSource("https://events.other.example/s")`), LintCannot, "(EventSource)", 1},
		{"a request", boxedLint("var x = new XMLHttpRequest();\nx.open(\"GET\", \"https://data.other.example/a\")"),
			LintCannot, "https://data.other.example (XMLHttpRequest)", 2},
		{"plain http", boxedLint(`fetch("http://api.example/x")`, "https://api.example"), LintCannot, "it is not https", 1},
		{"on the page", pageLint(`fetch("https://api.other.example/x")`), LintCannot, "unless it is this site's own address", 1},
		{"this site, from a box", boxedLint(`fetch("/api/rates")`), LintCannot, "it names nothing", 1},
		{"a template's origin", boxedLint("fetch(`https://api.other.example/${id}`)"), LintCannot, "https://api.other.example", 1},
		{"code from an origin not loaded", pageLint(`import("https://cdn.example/m.js")`), LintCannot, "loads does not name it", 1},

		// What to look at.
		{"eval", boxedLint(`eval(code)`), LintLook, "runs text as code (eval)", 1},
		{"eval after a regular expression", boxedLint(`var r = /'/; eval(x)`), LintLook, "(eval)", 1},
		{"eval in a template's code", boxedLint("var t = `a ${eval(x)} b`"), LintLook, "(eval)", 1},
		{"a function from text", boxedLint(`new Function("a", "return a")`), LintLook, "new Function", 1},
		{"a timer given a string", boxedLint(`setTimeout("go()", 10)`), LintLook, "setTimeout with a string", 1},
		{"code imported", pageLint(`import("https://cdn.example/m.js")`), LintLook, "runs code from https://cdn.example", 1},
		{"code imported from an origin loaded", loader, LintLook, "runs code from https://cdn.example", 1},
		{"an import worked out", pageLint("import(base + '/m.js')"), LintLook, "worked out as it runs", 1},
		{"a static import", pageLint(`import { a } from "https://cdn.example/a.js"`), LintLook, "runs code from https://cdn.example", 1},
		{"scripts imported", boxedLint(`importScripts("x.js")`), LintLook, "importScripts", 1},
		{"a script element", pageLint("var s = document.createElement('script');\ns.src = \"https://tags.example/t.js\";"),
			LintLook, "makes a script element", 1},
		{"a script element's address", pageLint("var s = document.createElement('script');\ns.src = \"https://tags.example/t.js\";"),
			LintLook, "points a script element at code", 2},
		{"an element of a kind passed in", pageLint("j=d.createElement(s);\nj.src='https://tags.example/t.js'"),
			LintLook, "may be a script element", 1},
		{"its address", pageLint("j=d.createElement(s);\nj.src='https://tags.example/t.js'"),
			LintLook, "which runs whatever https://tags.example serves", 2},
		{"document.write", pageLint(`document.write("<p>")`), LintLook, "document.write()", 1},
		{"innerHTML", boxedLint(`el.innerHTML = msg`), LintLook, "writes text as markup (innerHTML =)", 1},
		{"innerHTML added to", boxedLint(`el.innerHTML += msg`), LintLook, "innerHTML =", 1},
		{"outerHTML", boxedLint(`el.outerHTML = msg`), LintLook, "outerHTML =", 1},
		{"insertAdjacentHTML", boxedLint(`el.insertAdjacentHTML("beforeend", msg)`), LintLook, "insertAdjacentHTML()", 1},
		{"a field read on the page", pageLint(`var v = input.value`), LintLook, "reads what visitors type (.value): on the page", 1},
		{"a field read in a box", boxedLint(`var v = input.value`), LintLook, "reads what is typed into its frame", 1},
		{"a form read", pageLint(`new FormData(form)`), LintLook, "reads a whole form (FormData)", 1},
		{"a form sent, listened to", pageLint(`document.addEventListener("submit", f)`), LintLook, "listens for a form being sent", 1},
		{"keys listened to", pageLint(`addEventListener('keydown', f)`), LintLook, "addEventListener('keydown')", 1},
		{"input listened to", pageLint(`el.addEventListener("input", f)`), LintLook, "addEventListener('input')", 1},
		{"a handler for keys", pageLint(`el.onkeypress = f`), LintLook, ".onkeypress =", 1},
		{"a password field", pageLint(`document.querySelector("input[type=password]")`), LintLook, "names a password or card field", 1},
		{"a card field", pageLint(`document.querySelector('[autocomplete="cc-number"]')`), LintLook, "a skimmer", 1},
		{"a beacon", pageLint(`navigator.sendBeacon("https://stats.example/b", data)`, "https://stats.example"),
			LintLook, "navigator.sendBeacon", 1},
		{"a message to anyone", boxedLint(`window.parent.postMessage(data, "*")`), LintLook, "postMessage(…, '*')", 1},
		{"a picture's address", pageLint(`new Image().src = "https://px.example/p?d=" + d`), LintLook,
			"sends data to https://px.example in a picture's address", 1},
		{"a picture kept", pageLint("var i = new Image();\ni.src = u;"), LintLook, "sends data in a picture's address", 2},
		{"where the visitor goes", pageLint(`location.href = "https://elsewhere.example"`), LintLook,
			"changes where the visitor goes (location.href =): on a page with Buy buttons", 1},
		{"the window's location", pageLint(`window.location = u`), LintLook, "(window.location =)", 1},
		{"location.assign", pageLint(`location.assign(u)`), LintLook, "(location.assign())", 1},
		{"location.replace", pageLint(`location.replace(u)`), LintLook, "(location.replace())", 1},
		{"a link's address", pageLint(`a.href = "https://x.example"`), LintLook, "a Buy button can be pointed at another checkout", 1},
		{"a link's address set", pageLint(`a.setAttribute("href", u)`), LintLook, "changes where a link goes", 1},
		{"a form's address", pageLint(`form.action = "https://x.example"`), LintLook, "changes where a form sends what is typed", 1},
		{"another window", pageLint(`window.open(u)`), LintLook, "opens another window", 1},
		{"a box's own frame", boxedLint(`location.href = "/x"`), LintLook, "changes where its frame goes", 1},
		{"base64", boxedLint(`var b = "` + strings.Repeat("QUJD", 60) + `"`), LintLook, "240 characters that look like base64", 1},
		{"escapes", boxedLint(`var s = "\x68\x74\x74\x70\x73\x3a"`), LintLook, "spells a string in 6 escapes", 1},
		{"character codes", boxedLint(`String.fromCharCode(104, 105)`), LintLook, "String.fromCharCode", 1},
		{"atob", boxedLint(`atob("aGk=")`), LintLook, "decodes base64 (atob)", 1},

		// And the declaration.
		{"where it sends", boxedLint(`fetch("https://api.example/x")`, "https://api.example"), LintLook,
			"sends data to https://api.example (connects)", 0},
		{"what it loads", loader, LintLook, "runs whatever https://cdn.example serves, which nobody here approved", 0},
		{"storing with no consent", pageLint("x = 1;\nlocalStorage.setItem('seen', 1)"), LintLook,
			"stores on the visitor's device without a consent category (localStorage)", 2},
		{"a cookie with no consent", pageLint(`document.cookie = "a=1"`), LintLook, "without a consent category (document.cookie)", 1},
	} {
		got := Lint(c.s)
		if !saw(got, c.kind, c.want, c.line) {
			t.Errorf("%s: no %s finding %q on line %d in %+v", c.name, c.kind, c.want, c.line, got)
		}
	}
}

// What is in a comment or a string is not code, and code that does no
// harm where it runs is not a finding.
func TestTheLintReadsCommentsAndStringsAsText(t *testing.T) {
	for _, c := range []struct {
		name string
		s    Script
	}{
		{"a line comment", boxedLint(`// document.cookie and eval(x)`)},
		{"a block comment", boxedLint("/* eval(x)\n localStorage.setItem('a', 1)\n alert(1) */ var a = 1;")},
		{"a string", boxedLint(`var s = "eval(x) and document.cookie";`)},
		{"a single-quoted string", boxedLint(`var s = 'localStorage, alert(1), window.top';`)},
		{"a template", boxedLint("var t = `alert(1) el.innerHTML = x`;")},
		{"a regular expression", boxedLint(`var r = /eval\(|document\.cookie/g;`)},
		{"a field filled in", boxedLint(`out.value = 3`)},
		{"a style's top", boxedLint(`el.style.top = "3px"`)},
		{"a parent element", boxedLint(`var parent = el.parentNode; parent.appendChild(x)`)},
		{"text replaced", pageLint(`var s = str.replace("a", "b")`)},
		{"a method called eval", boxedLint(`obj.eval(1)`)},
		{"a timer given a function", boxedLint(`setTimeout(function () { go() }, 10)`)},
		{"the page's height reported", boxedLint(`window.parent.postMessage({h: 1}, location.origin)`)},
		{"a declared origin", boxedLint(`fetch("https://api.example/x")`, "https://api.example")},
		{"a host worked out", boxedLint("fetch(`https://${host}/x`)", "https://api.example")},
		{"an escaped quote", boxedLint(`var s = "a \" eval(x) \" b";`)},
	} {
		for _, f := range Lint(c.s) {
			if f.Line != 0 {
				t.Errorf("%s: %s %q on line %d", c.name, f.Kind, f.What, f.Line)
			}
		}
	}
	// The consent it declares is the one it stores under.
	s := pageLint(`localStorage.setItem('seen', 1)`)
	s.Consent = "statistics"
	for _, f := range Lint(s) {
		if strings.Contains(f.What, "consent") {
			t.Errorf("a script that declares its consent: %q", f.What)
		}
	}
}

// The same thing seen on several lines is one finding naming each, and
// what will not work comes first.
func TestTheLintSaysEachThingOnce(t *testing.T) {
	got := Lint(boxedLint("el.innerHTML = a;\nalert(1);\nel.innerHTML = b;\n\nel.innerHTML = c;"))
	if len(got) != 2 || got[0].Kind != LintCannot || got[1].Line != 1 || !slices.Equal(got[1].Also, []int{3, 5}) {
		t.Fatalf("findings: %+v", got)
	}
	if w := got[1].Where(); w != "line 1, and 3, 5" {
		t.Errorf("where: %q", w)
	}
	if w := (LintFinding{}).Where(); w != "its declaration" {
		t.Errorf("where, for the declaration: %q", w)
	}
	// Written with CR LF, as a form sends it, the lines are the same.
	if got := Lint(boxedLint("a = 1;\r\nalert(1)")); len(got) != 1 || got[0].Line != 2 {
		t.Errorf("with CR LF: %+v", got)
	}
}
