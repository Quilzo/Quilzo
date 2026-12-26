// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"strings"
	"testing"
)

// Markup that can run is found, each way it can be written.
func TestMarkupThatCanRunIsFound(t *testing.T) {
	for name, src := range map[string]string{
		"a script element":     `<p>hello</p><script>alert(1)</script>`,
		"a script reference":   `<script src="https://evil.example/x.js"></script>`,
		"a self-closing one":   `<script src="/x.js"/>`,
		"one never closed":     `<SCRIPT>alert(1)`,
		"an inline handler":    `<button onclick="alert(1)">go</button>`,
		"a handler with quote": `<img src="/a.png" onerror='alert(1)'>`,
		"a handler with none":  `<img src=/a.png onerror=alert(1)>`,
		"a javascript url":     `<a href="javascript:alert(1)">click</a>`,
		"a vbscript url":       `<a href="vbscript:msgbox">click</a>`,
		"a data url":           `<a href="data:text/html,<b>x">click</a>`,
	} {
		if len(executableMarkup(src)) == 0 {
			t.Errorf("%s: nothing is found in %q, which can execute", name, src)
		}
	}
}

// An ordinary template is not accused of anything.
//
// A detector that fires on the templates people actually write is a detector
// that gets taken out again, so the negative case is worth as much as the
// positive ones. Every string here is markup this renderer is expected to
// carry.
func TestOrdinaryMarkupIsNotExecutable(t *testing.T) {
	for name, src := range map[string]string{
		"a page":              `<h1>{{ page.title }}</h1><p>{{ page.body }}</p>`,
		"a loop":              `{% for p in pages %}<a href="/{{ p.name }}">{{ p.title }}</a>{% end %}`,
		"an ordinary link":    `<a href="https://example.com/reading">a link out</a>`,
		"a relative link":     `<a href="/shop">the shop</a>`,
		"an image":            `<img src="/media/cloth.avif" alt="indigo cloth">`,
		"a stylesheet":        `<link rel="stylesheet" href="/site.css">`,
		"a word with on":      `<p>the online workshop is on Monday</p>`,
		"an element named on": `<p data-one="1" data-only="2">x</p>`,
		"noscript":            `<noscript><p>no script needed</p></noscript>`,
		"a description":       `<p>Use onclick handlers? This site does not.</p>`,
	} {
		t.Run(name, func(t *testing.T) {
			if found := executableMarkup(src); len(found) > 0 {
				t.Errorf("ordinary markup reported as executable: %v\n  in: %s",
					found, src)
			}
		})
	}
}

// One script element is one finding.
//
// A complete <script>...</script> matches both the paired pattern and the
// looser open-tag one. Reporting it twice would name a second construct the
// caller does not have, and the message a reviewer reads is the whole value of
// refusing rather than stripping.
func TestACompleteScriptElementIsReportedOnce(t *testing.T) {
	found := executableMarkup(`<script>alert(1)</script>`)
	if len(found) != 1 {
		t.Fatalf("want 1 finding, got %d: %v", len(found), found)
	}
	if !strings.Contains(found[0], "<script> element") {
		t.Errorf("the finding does not name a script element: %q", found[0])
	}
}
