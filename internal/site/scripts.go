// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/quilzo/quilzo/internal/store"
)

// Scripts a site's own people write, each with a declaration.
//
// The template language cannot execute anything, and a site carried no
// script but this program's own. A calculator, a map, a configurator or a
// marketing tag had nowhere to go, so whoever needed one left. A script is
// now a page of the draft marked "script", which says what it is for,
// where it runs, where it may connect and which consent it needs, beside
// its code:
//
//	{"title": "Repayments", "script": {"purpose": "works out monthly repayments",
//	  "runs": "boxed", "inputs": ["rate"], "code": "..."}}
//
// A vendor's script is the same, with the address it is a copy of (from):
// Quilzo fetches the copy when a person asks, it is approved and served
// from the site like any other, and a vendor's change is noticed by a
// daily check and held for a person, never served on its own. A script
// that loads more code (a tag manager) names where from (loads): that
// code is the vendor's to change, nobody here approves it, the inventory
// says so, and two administrators approve the loader.
//
// It is saved, reviewed, published and rolled back with everything else,
// and never served as a page. It runs only when the site's scripts are
// switched on and a person approved this declaration as it is, by digest
// (cmd/quilzo/sitescripts.go); a change to the code, or to anything it
// declares, needs approving again. The content policy of each page is
// made from the declarations of what runs on it, so nothing undeclared
// runs and nothing declared reaches a host it did not name.
//
// Boxed, the default, runs in a frame of its own at an opaque origin: no
// cookies, no session, nothing of the page, no forms, no popups. It gets
// the inputs its section passes in, of those it declares, and nothing else. On the page, a script
// can read and change the page, so it is approved by two people.

// ScriptField marks a page as a script.
const ScriptField = "script"

// How a script runs.
const (
	Boxed  = "boxed"
	OnPage = "page"
)

// The consent a script needs before it is sent to a visitor. Necessary is
// none: a script the page cannot do its job without.
const Necessary = "necessary"

// Consents are the purposes a visitor is asked about, as consent tools
// name them.
var Consents = []string{Necessary, "preferences", "statistics", "marketing"}

// MaxScript is the most code and style a script may hold. A tag a vendor
// ships is rarely over 150 KiB; past this it is a program, not a script.
const MaxScript = 256 << 10

// Script is a script's declaration, as the page holds it.
type Script struct {
	Purpose string `json:"purpose"`
	// Runs is Boxed or OnPage.
	Runs string `json:"runs"`
	// On names the pages a script on the page is added to: a page's name,
	// NAME/* for the pages under it, or * for every page. A boxed script is
	// placed by a component section instead.
	On []string `json:"on,omitempty"`
	// Connects is the origins it may fetch from, https only.
	Connects []string `json:"connects,omitempty"`
	// From is the https address the code is a copy of, for a vendor's
	// script: quilzo site scripts fetch takes the copy into the draft, and
	// the vendor's copy is checked against it each day.
	From string `json:"from,omitempty"`
	// Loads is the origins it loads more code from, https only. That code
	// is not pinned: it is whatever those origins serve when it loads.
	Loads []string `json:"loads,omitempty"`
	// Consent is one of Consents; necessary when empty.
	Consent string `json:"consent,omitempty"`
	// Module runs it as a module.
	Module bool   `json:"module,omitempty"`
	Code   string `json:"code"`
	// Style is a boxed script's own stylesheet.
	Style string `json:"style,omitempty"`
	// Inputs are the names of the inputs a boxed script takes from the
	// component section that places it (Component.Inputs).
	Inputs []string `json:"inputs,omitempty"`
}

// IsScript reports whether a page is a script.
func IsScript(body any) bool {
	m, ok := body.(map[string]any)
	if !ok {
		return false
	}
	_, ok = m[ScriptField].(map[string]any)
	return ok
}

// WithoutScripts is a commit's pages by name and object id (PageIDsAt)
// without the scripts. A script is code: it has no language, and nothing
// that asks which pages want a translation is asking about one.
func WithoutScripts(s *store.Store, ids map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	for name, id := range ids {
		var body any
		if err := s.GetBlob(id, &body); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if !IsScript(body) {
			out[name] = id
		}
	}
	return out, nil
}

// Unlisted reports whether a page is never served as a page of its own:
// a block, shown where pages reuse it, or a script, run where it is
// declared.
func Unlisted(body any) bool { return IsBlock(body) || IsScript(body) }

// ScriptOf reads a page's script declaration.
func ScriptOf(body any) (Script, error) {
	var s Script
	m, ok := body.(map[string]any)
	if !ok {
		return s, fmt.Errorf("not a script")
	}
	raw, ok := m[ScriptField].(map[string]any)
	if !ok {
		return s, fmt.Errorf("not a script")
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return s, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return s, fmt.Errorf("the script's declaration: %w", err)
	}
	if s.Runs == "" {
		s.Runs = Boxed
	}
	if s.Consent == "" {
		s.Consent = Necessary
	}
	s.Code, s.Style = BrowserText(s.Code), BrowserText(s.Style)
	return s, s.Validate()
}

// BrowserText is text with its line breaks as a browser's parser leaves
// them, before it hashes an inline script against the content policy:
// CR LF and CR alone each a LF. Code saved from a form, whose line
// breaks a browser sends as CR LF, was hashed as written and blocked by
// its own page's policy. A line break inside JavaScript's strings and
// templates is read the same either way.
func BrowserText(text string) string {
	if !strings.Contains(text, "\r") {
		return text
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

// InlineHazard is what stops code being served inline, or "": a closing
// tag ends the element early, and the rest is read as markup; a comment
// opener changes how the browser finds the end; a NUL is replaced by the
// parser, so the code it hashes is not the code approved. Nothing else
// in code is read differently inside a script element.
func InlineHazard(code string) string {
	lower := strings.ToLower(code)
	switch {
	case strings.Contains(lower, "</script"):
		return "</script"
	case strings.Contains(lower, "<!--"):
		return "<!--"
	case strings.Contains(code, "\x00"):
		return "a NUL character"
	}
	return ""
}

// Validate says what is wrong with a declaration, the first thing.
func (s Script) Validate() error {
	if strings.TrimSpace(s.Purpose) == "" {
		return fmt.Errorf("a script says what it is for (purpose)")
	}
	if strings.TrimSpace(s.Code) == "" {
		if s.From != "" {
			return fmt.Errorf("a vendor's script has no code until its copy is fetched: quilzo site scripts fetch, " +
				"or Take the vendor's copy on the Scripts screen")
		}
		return fmt.Errorf("a script has code")
	}
	if len(s.Code)+len(s.Style) > MaxScript {
		return fmt.Errorf("a script's code and style are at most %d KiB, and these are %d", MaxScript>>10, (len(s.Code)+len(s.Style))>>10)
	}
	// Served inline, where its hash is what the content policy allows.
	if h := InlineHazard(s.Code); h != "" {
		if s.From != "" {
			return fmt.Errorf("the code from %s contains %s, so it cannot be served inline, where its hash is what "+
				"the page allows: run it from the vendor instead, as a script that loads it (loads)", s.From, h)
		}
		return fmt.Errorf("a script's code may not contain %s; in a string, write < as \\x3c", h)
	}
	if strings.Contains(strings.ToLower(s.Style), "</style") {
		return fmt.Errorf("a script's style may not contain </style")
	}
	switch s.Runs {
	case Boxed:
		if len(s.On) > 0 {
			return fmt.Errorf("a boxed script is placed by a component section, so it names no pages (on)")
		}
	case OnPage:
		if len(s.On) == 0 {
			return fmt.Errorf("a script on the page names the pages it runs on (on): a page, NAME/* or *")
		}
		if s.Style != "" || len(s.Inputs) > 0 {
			return fmt.Errorf("style and inputs are a boxed script's; a script on the page has the page's")
		}
		for _, on := range s.On {
			if err := checkOn(on); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("a script runs %q or %q, not %q", Boxed, OnPage, s.Runs)
	}
	if !slices.Contains(Consents, s.Consent) {
		return fmt.Errorf("a script's consent is one of %s, not %q", strings.Join(Consents, ", "), s.Consent)
	}
	for _, c := range append(slices.Clone(s.Connects), s.Loads...) {
		if _, err := ConnectOrigin(c); err != nil {
			return err
		}
	}
	if s.From != "" {
		if _, err := VendorURL(s.From); err != nil {
			return err
		}
	}
	for _, in := range s.Inputs {
		if in == "" || strings.ContainsAny(in, " \t\r\n") {
			return fmt.Errorf("%q is not the name of an input", in)
		}
	}
	return nil
}

func checkOn(on string) error {
	if on == "*" {
		return nil
	}
	name := strings.TrimSuffix(on, "/*")
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "*") ||
		strings.ContainsAny(name, " \t\r\n?#") || strings.Contains(name, "..") {
		return fmt.Errorf("%q is not a page a script runs on: a page's name, NAME/* or *", on)
	}
	return nil
}

// ConnectOrigin is an origin a script may connect to, as the content
// policy names it: https, a host, a port when one is given, nothing else.
func ConnectOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" ||
		strings.ContainsAny(u.Host, "*;' ") {
		return "", fmt.Errorf("%q is not an origin a script may reach: https://HOST, nothing after it", raw)
	}
	// What this returns goes into a content policy, where a quote would end
	// a source expression and begin another. The check above refuses one;
	// this keeps the value from holding one whatever the check becomes.
	return strings.ReplaceAll("https://"+strings.ToLower(u.Host), "'", ""), nil
}

// RunsOn reports whether a script on the page runs on the named page.
func (s Script) RunsOn(page string) bool {
	if s.Runs != OnPage {
		return false
	}
	for _, on := range s.On {
		switch {
		case on == "*":
			return true
		case strings.HasSuffix(on, "/*"):
			if strings.HasPrefix(page, strings.TrimSuffix(on, "*")) {
				return true
			}
		case on == page:
			return true
		}
	}
	return false
}

// Names reports whether a script on the page names page itself, rather
// than taking it in with * or NAME/*.
func (s Script) Names(page string) bool {
	return s.Runs == OnPage && slices.Contains(s.On, page)
}

// Digest is what a person approves: the whole declaration, code and all,
// so a change to any of it is a different script.
func (s Script) Digest() string {
	c := s
	c.On, c.Connects, c.Inputs, c.Loads = sortedCopy(s.On), sortedCopy(s.Connects), sortedCopy(s.Inputs), sortedCopy(s.Loads)
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return "sha256-" + base64.StdEncoding.EncodeToString(sum[:])
}

// NeedsTwo reports whether approving the script takes two administrators:
// one on the page reads what visitors type there, and one that loads code
// runs what nobody here approved.
func (s Script) NeedsTwo() bool { return s.Runs == OnPage || len(s.Loads) > 0 }

// LoadOrigins is the origins of what it loads, as script-src takes them.
func (s Script) LoadOrigins() []string {
	var out []string
	for _, l := range s.Loads {
		if o, err := ConnectOrigin(l); err == nil {
			out = append(out, o)
		}
	}
	return out
}

// VendorURL checks the address a vendor's script is copied from: https,
// a host, and nothing that makes two readers disagree about which host
// (userinfo), nor a fragment, which no server is sent.
func VendorURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, fmt.Errorf("a vendor's script is copied from an https address with a host and no fragment, not %q", raw)
	}
	return u, nil
}

// CodeHash is the code's source expression in a content policy.
func (s Script) CodeHash() string { return HashSource(s.Code) }

// HashSource is an inline script's or style's hash, as script-src takes it.
func HashSource(text string) string {
	sum := sha256.Sum256([]byte(text))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func sortedCopy(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	sort.Strings(out)
	return out
}

// ComponentKind is the section that places a boxed script on a page:
//
//	{"component": {"script": "repayments", "title": "Work out your repayments",
//	               "inputs": {"rate": "4.5"}, "fallback": "Call us for a quote."}}
//
// Title names the frame for somebody who cannot see it. Inputs are what the
// section passes in, of the names the script declares; fallback is what the
// page says where the script does not run.
const ComponentKind = "component"

// Component is one component section.
type Component struct {
	// Index is the section's place among the page's sections, from 0.
	Index  int
	Script string
	Title  string
	Inputs map[string]any
}

// ComponentsOn is every component section on a page, in order.
func ComponentsOn(body any) []Component {
	m, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	secs, _ := m["sections"].([]any)
	var out []Component
	for i, sec := range secs {
		sm, ok := sec.(map[string]any)
		if !ok {
			continue
		}
		c, ok := sm[ComponentKind].(map[string]any)
		if !ok {
			continue
		}
		name, _ := c["script"].(string)
		title, _ := c["title"].(string)
		inputs, _ := c["inputs"].(map[string]any)
		out = append(out, Component{Index: i, Script: name, Title: title, Inputs: inputs})
	}
	return out
}

// InputsFor is what a boxed script is given from its section: the inputs
// it declares, and nothing else.
func (s Script) InputsFor(c Component) map[string]any {
	out := map[string]any{}
	for _, in := range s.Inputs {
		if v, ok := c.Inputs[in]; ok {
			out[in] = v
		}
	}
	return out
}
