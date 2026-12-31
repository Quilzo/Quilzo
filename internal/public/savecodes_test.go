// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/member"
)

// Recovery codes are saved without copying twenty-four letters by hand eight
// times: the page is about them alone, a link in it saves them as a file
// where nothing runs, and copying and printing are offered where a script
// can do it.
func TestRecoveryCodesAreSavedWithoutCopyingThemByHand(t *testing.T) {
	st, _ := memberSite(t, "open")
	st.BaseURL = "https://shop.example/"
	st.Name = "Bee & Co #1"
	ada := &visitor{t: t, st: st, site: "same-origin"}
	w, out := signUp(t, ada, newDevice(t), "Ada Ōe", "")
	if w.Code != http.StatusOK {
		t.Fatalf("joining: %d %v", w.Code, out)
	}
	inFile := func(href string) string {
		t.Helper()
		data, ok := strings.CutPrefix(href, "data:text/plain;charset=utf-8,")
		words, err := url.PathUnescape(data)
		if !ok || err != nil || strings.ContainsAny(data, `"'<># `) {
			t.Fatalf("the link to the file is %q (%v)", href, err)
		}
		if !strings.HasPrefix(words, "Recovery codes of Ada Ōe for Bee & Co #1\r\nhttps://shop.example/account\r\n") {
			t.Errorf("the file does not say what the codes are for: %q", words)
		}
		return words
	}
	joined := inFile(fmt.Sprint(out["file"]))
	for i, c := range out["codes"].([]any) {
		if !strings.Contains(joined, fmt.Sprintf("\r\n%d. %s\r\n", i+1, c)) {
			t.Errorf("the file made on joining lacks code %d", i+1)
		}
	}

	w = ada.form("/account/codes", nil)
	page := w.Body.String()
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("the page with the codes may be kept")
	}
	for _, want := range []string{"<title>Save your recovery codes — Bee &amp; Co #1</title>", `tabindex="-1">Save your recovery codes</h1>`,
		"the old ones no longer work", `id="codes-copy" class="qz-button-quiet" hidden>Copy them<`, `id="codes-print" class="qz-button-quiet" hidden>Print<`,
		"choose Print in your browser's menu", `href="/account">I have saved them<`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(page, "Delete my account") || strings.Count(page, "<h1") != 1 {
		t.Error("the page is about more than the codes")
	}
	shown := regexp.MustCompile(`<li>([^<]+)</li>`).FindAllStringSubmatch(page, -1)
	link := regexp.MustCompile(`download="recovery-codes.txt" href="([^"]+)"`).FindStringSubmatch(page)
	if len(shown) != member.RecoveryCodes || link == nil {
		t.Fatalf("%d codes on the page, and the link %v", len(shown), link)
	}
	file := inFile(html.UnescapeString(link[1]))
	for _, c := range shown {
		if !strings.Contains(file, c[1]) {
			t.Errorf("the file lacks a code that is on the page")
		}
	}
	// Asked for again, the page has none.
	if again := ada.do(http.MethodGet, "/account", nil, "").Body.String(); strings.Contains(again, shown[0][1]) || strings.Contains(again, "data:text/plain") {
		t.Error("the codes are shown again")
	}
	if !strings.Contains(askCSS, ".qz-button-quiet[hidden]{display:none}") {
		t.Error("a hidden button is shown where nothing runs")
	}
}

// The script fills the same page in after joining, names it, and copies what
// the file says.
func TestAfterJoiningThePageIsAboutTheCodes(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is not installed, and CI must run this test")
		}
		t.Skip("node is not installed; CI runs this")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "account.js"), []byte(accountJS), 0o600); err != nil {
		t.Fatal(err)
	}
	harness := `const fs = require("fs"), vm = require("vm"), path = require("path");
const script = fs.readFileSync(path.join(process.argv[2], "account.js"), "utf8");
const buf = new ArrayBuffer(1), els = {}, did = {};
function el(id) {
  return { id: id, hidden: true, textContent: "", on: {}, attrs: {}, kids: [], href: "",
    addEventListener: function (type, f) { this.on[type] = f; },
    setAttribute: function (k, v) { this.attrs[k] = v; }, getAttribute: function (k) { return this.attrs[k]; },
    appendChild: function (k) { this.kids.push(k.textContent); }, focus: function () { did.focus = id; },
    querySelector: function (q) { return q === "[name=invite]" ? null : q === "[name=name]" ? { value: "Ada" } : (this[q] = this[q] || el(q)); } };
}
["account-msg", "account-h", "account-codes", "account-code-list", "codes-file", "codes-copy", "codes-print", "codes-msg", "signup-form"]
  .forEach(function (id) { els[id] = el(id); });
const other = { id: "", hidden: false };
const g = {
  URL: URL, URLSearchParams: URLSearchParams, atob: atob, btoa: btoa, PublicKeyCredential: function () {},
  document: { title: "Sign in — The shop", getElementById: function (id) { return els[id] || null; }, createElement: function () { return el("li"); },
    querySelectorAll: function (q) { return q === "main > section" ? [other, els["account-codes"]] : []; },
    body: { getAttribute: function () { return null; } } },
  location: { href: "https://shop.example/account?next=/club", origin: "https://shop.example", search: "?next=/club", hash: "" },
  print: function () { did.printed = true; },
  navigator: { clipboard: { writeText: function (s) { did.copied = s; return Promise.resolve(); } },
    credentials: { create: function () { return Promise.resolve({ id: "n", response: { clientDataJSON: buf,
      getAuthenticatorData: function () { return buf; }, getPublicKey: function () { return buf; }, getPublicKeyAlgorithm: function () { return -7; } } }); } } },
  fetch: function () { return Promise.resolve({ ok: true, json: function () { return Promise.resolve({ challenge: "AAAA", rp: {}, user: { id: "AAAA" },
    codes: ["one", "two"], file: "data:text/plain;charset=utf-8,Codes%2C%20for%20Ada%0D%0A1.%20one" }); } }); }
};
g.window = g;
vm.runInNewContext(script, g);
els["signup-form"].on.submit({ preventDefault: function () {} });
setTimeout(function () {
  els["codes-copy"].on.click();
  els["codes-print"].on.click();
  setTimeout(function () {
    process.stdout.write(JSON.stringify({ Title: g.document.title, Heading: els["account-h"].textContent, Focus: did.focus, Codes: els["account-code-list"].kids,
      Copied: did.copied, Said: els["codes-msg"].textContent, Printed: !!did.printed, Next: els["account-codes"]["a.qz-button"].href,
      Shown: !els["account-codes"].hidden && other.hidden && !els["codes-copy"].hidden && !els["codes-print"].hidden }));
  }, 100);
}, 200);
`
	if err := os.WriteFile(filepath.Join(dir, "harness.js"), []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, filepath.Join(dir, "harness.js"), dir).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got struct {
		Title, Heading, Focus, Copied, Said, Next string
		Codes                                     []string
		Printed, Shown                            bool
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got.Title != "Save your recovery codes — The shop" || got.Heading != "Save your recovery codes" || got.Focus != "account-h" ||
		strings.Join(got.Codes, " ") != "one two" || got.Copied != "Codes, for Ada\r\n1. one" || !strings.HasPrefix(got.Said, "Copied.") ||
		!got.Printed || !got.Shown || !strings.HasSuffix(got.Next, "/club") {
		t.Errorf("the page after joining: %+v", got)
	}
}
