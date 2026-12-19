// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package codescan

import (
	"strings"
	"testing"
)

func scan(kind Kind, body string) []Finding {
	return Scan([]Input{{Name: "x", Kind: kind, Body: body}})
}

func has(f []Finding, rule string) *Finding {
	for i := range f {
		if f[i].Rule == rule {
			return &f[i]
		}
	}
	return nil
}

// -- what it must find --------------------------------------------------------

func TestItFindsTheWaysAValueBecomesScript(t *testing.T) {
	for _, tc := range []struct {
		rule string
		kind Kind
		body string
	}{
		{"xss.raw-output", Template, `<div>{% raw page.body_html %}</div>`},
		{"xss.event-handler", Template, `<img src=x onerror="steal()">`},
		{"xss.script-in-content", Content, `Hello <script>alert(1)</script>`},
		{"xss.javascript-url", Content, `<a href="javascript:alert(1)">x</a>`},
		{"xss.srcdoc", Template, `<iframe srcdoc="<script>x</script>">`},
		{"xss.dangerous-sink", Template, `el.innerHTML = value`},
		{"template.autoescape-off", Template, `{{ value | safe }}`},
	} {
		if has(scan(tc.kind, tc.body), tc.rule) == nil {
			t.Errorf("%s did not fire on: %s", tc.rule, tc.body)
		}
	}
}

func TestItFindsCredentials(t *testing.T) {
	for _, tc := range []struct {
		rule string
		body string
	}{
		{"secret.private-key", "-----BEGIN RSA PRIVATE KEY-----"},
		{"secret.quilzo-token", "token: qz_6zukocv7ecidrejjyojgsdn7ekl3w2v3qph3ef6ylsm6usaqbtdq"},
		{"secret.cloud-key", "aws: AKIAIOSFODNN7EXAMPLE"},
		{"secret.cloud-key", "gh: ghp_16CharsAndThenSomeMoreCharacters1234"},
		{"secret.cloud-key", "openai: sk-proj-Ab3_kL9-mN2pQ7rS1tU4vW8xY0zA5bC6dE"},
		{"secret.cloud-key", "anthropic: sk-ant-api03-Zx9_Yw8-Vu7tS6rQ5pO4nM3lK2jI1hG0f"},
		{"secret.connection-string", "postgres://admin:hunter2ButLonger@db.internal/app"},
		{"secret.assignment", `api_key = "9f8Xq2LmR7vT4wZ1pK6nD3sB5yH0jC8e"`},
	} {
		if has(scan(Config, tc.body), tc.rule) == nil {
			t.Errorf("%s did not fire on: %s", tc.rule, tc.body)
		}
	}
}

func TestItFindsInternalAddressesInContent(t *testing.T) {
	for _, body := range []string{
		"See http://169.254.169.254/latest/meta-data/",
		"http://localhost:8080/admin",
		"https://10.1.2.3/internal",
	} {
		if has(scan(Content, body), "network.internal-url") == nil {
			t.Errorf("no finding for %q", body)
		}
	}
}

// -- what it must NOT find ----------------------------------------------------
//
// This half matters more. A scanner that cries wolf is a scanner somebody
// disables in CI, and then it finds nothing at all.

func TestPlaceholdersAreNotCredentials(t *testing.T) {
	for _, body := range []string{
		`api_key = "your-api-key-here"`,
		`secret: "changeme-please-change-me"`,
		`token = "{{ env.API_TOKEN }}"`,
		`password = "<redacted for the docs>"`,
		`api_key = "EXAMPLE_KEY_DO_NOT_USE"`,
		`secret = "${VAULT_SECRET}"`,
		`token = "short"`,
	} {
		if f := has(scan(Config, body), "secret.assignment"); f != nil {
			t.Errorf("a placeholder was reported as a credential: %s", body)
		}
	}
}

// An article about HTML is not an XSS finding. This is the distinction that
// decides whether a content scanner is usable at all on a CMS, whose entire
// purpose is storing text about things.
func TestProseAboutMarkupIsNotAFinding(t *testing.T) {
	body := "To embed a video, paste the URL into the field. Avoid onclick " +
		"handlers and never use innerHTML with untrusted values."
	f := scan(Content, body)
	for _, x := range f {
		if strings.HasPrefix(x.Rule, "xss.") && x.Rule != "xss.dangerous-sink" {
			t.Errorf("prose produced %s: %s", x.Rule, x.Excerpt)
		}
	}
}

// A template legitimately containing the word "script" in text is fine; only
// an actual tag in a *content field* is a finding.
func TestATemplateMayMentionScriptTags(t *testing.T) {
	if has(scan(Template, `<p>Use the &lt;script&gt; tag carefully</p>`),
		"xss.script-in-content") != nil {
		t.Error("escaped markup in a template was reported")
	}
}

// A layout carrying a script tag is a finding, as a handler in one is: it
// scanned clean, because the script rule looked at content fields alone.
// Structured data is data and is not one.
func TestAScriptInALayoutIsAFinding(t *testing.T) {
	for _, body := range []string{
		`<script src="https://cdn.example/widget.js"></script>`,
		`<SCRIPT>track()</SCRIPT>`,
		`<script type="module" src="/app.js">`,
	} {
		if has(scan(Template, body), "xss.script-in-template") == nil {
			t.Errorf("%s in a layout was not found", body)
		}
	}
	for _, body := range []string{
		`<script type="application/ld+json">{"@type":"Organization"}</script>`,
		`<script type='application/json' id="data">{}</script>`,
		`<p>Use the &lt;script&gt; tag carefully</p>`,
	} {
		if f := has(scan(Template, body), "xss.script-in-template"); f != nil {
			t.Errorf("%s in a layout was reported: %s", body, f.Excerpt)
		}
	}
	if has(scan(Content, `<script>x()</script>`), "xss.script-in-template") != nil {
		t.Error("the layout rule reported a content field, which its own rule reports")
	}
}

// -- the secret is never printed ----------------------------------------------

// Printing the secret copies it into the CI log, which is read by more people
// than the file it came from and kept longer.
func TestACredentialIsNeverEchoedBack(t *testing.T) {
	secret := "9f8Xq2LmR7vT4wZ1pK6nD3sB5yH0jC8e"
	f := scan(Config, `api_key = "`+secret+`"`)
	if len(f) == 0 {
		t.Fatal("nothing found")
	}
	for _, x := range f {
		if strings.Contains(x.Excerpt, secret) {
			t.Errorf("the scanner printed the credential it found: %s", x.Excerpt)
		}
		if !strings.Contains(x.Excerpt, "redacted") {
			t.Errorf("the excerpt does not show it was redacted: %q", x.Excerpt)
		}
	}
	// The same for tokens matched as a whole rather than as an assignment.
	f = scan(Config, "qz_6zukocv7ecidrejjyojgsdn7ekl3w2v3qph3ef6ylsm6usaqbtdq")
	for _, x := range f {
		if strings.Contains(x.Excerpt, "qz_6zuk") {
			t.Errorf("a token was echoed: %s", x.Excerpt)
		}
	}
}

// -- shape --------------------------------------------------------------------

func TestEveryFindingSaysWhatToDo(t *testing.T) {
	for _, r := range Rules() {
		if len(r.Detail) < 25 {
			t.Errorf("%s does not explain itself", r.ID)
		}
		if len(r.Fix) < 10 {
			t.Errorf("%s has no fix; a finding nobody can act on is noise", r.ID)
		}
		if r.Pattern == nil {
			t.Errorf("%s has no pattern", r.ID)
		}
		if !strings.Contains(r.ID, ".") {
			t.Errorf("%s is not namespaced", r.ID)
		}
	}
}

func TestFindingsAreOrderedWorstFirst(t *testing.T) {
	f := Scan([]Input{
		{Name: "a", Kind: Content, Body: "http://example.com/x"},
		{Name: "b", Kind: Content, Body: "<script>alert(1)</script>"},
	})
	if len(f) < 2 {
		t.Fatalf("%d findings", len(f))
	}
	if f[0].Severity != Critical {
		t.Errorf("the worst finding is not first: %s", f[0].Severity)
	}
	if Worst(f) != Critical {
		t.Errorf("Worst reported %s", Worst(f))
	}
	if n := len(AtLeast(f, High)); n != 1 {
		t.Errorf("AtLeast(High) returned %d", n)
	}
}

func TestFindingsCarryTheLineNumber(t *testing.T) {
	f := scan(Content, "clean\nclean\n<script>alert(1)</script>")
	if len(f) == 0 {
		t.Fatal("nothing found")
	}
	if f[0].Line != 3 {
		t.Errorf("reported line %d, want 3", f[0].Line)
	}
}

func TestSecretSpansCoverTheWholeCredential(t *testing.T) {
	key := "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjEAAAAA\n-----END OPENSSH PRIVATE KEY-----"
	text := "before " + key + " after; and AKIAIOSFODNN7EXAMPLE; and password = \"hunter2hunter2hunter2X9\" nope"
	spans := SecretSpans(text)
	found := map[string]bool{}
	for _, s := range spans {
		found[text[s[0]:s[1]]] = true
	}
	if !found[key] || !found["AKIAIOSFODNN7EXAMPLE"] {
		t.Fatalf("%v", found)
	}
	if len(SecretSpans("api_key = example")) != 0 {
		t.Fatal("a placeholder value was taken for a key")
	}
}

// Every secret Quilzo makes is found, not only a person's token: the push
// secret for the identity provider's stream, the provisioning token, an
// app's refresh token and authorization code, and an enrolment link's
// secret. Each, pasted into a page or a chat, was neither flagged nor
// masked, because the rule knew qz_ alone, and all but the enrolment
// secret are written in an alphabet it did not read. The whole of each is
// covered, so a mask leaves none of it; a client id, which is public, is
// not one.
func TestItFindsEverySecretQuilzoMakes(t *testing.T) {
	const b64 = "Zx9-Yw8_Vu7tS6rQ5pO4nM3lK2jI1hG0fEd-CbA9_xY"          // 32 bytes, base64url
	const b32 = "mfrggzdfmztwq2lknnwg23tpobyxe43uov3ho6dzpiyteyzrgm3d" // 32 bytes, lowercase base32
	for _, secret := range []string{"qzsig_" + b64, "qzscim_" + b64, "qzrt_" + b64, "qzac_" + b64, "qzenrol_" + b32} {
		text := "here it is: Bearer " + secret + ", keep it safe"
		if has(scan(Content, text), "secret.quilzo-secret") == nil {
			t.Errorf("not found: %s", secret[:8])
		}
		covered := false
		for _, s := range SecretSpans(text) {
			covered = covered || text[s[0]:s[1]] == secret
		}
		if !covered {
			t.Errorf("the mask does not cover all of %s: %v", secret[:8], SecretSpans(text))
		}
	}
	if spans := SecretSpans("the app is qzc_0123456789abcdef"); len(spans) != 0 {
		t.Errorf("a client id was taken for a secret: %v", spans)
	}
}

// An inline handler was answered with "move the behaviour into a script file
// served from this origin", and the site serves no script of anybody's: the
// media library refuses .js, no route serves one, and the policy is
// script-src 'none'. Advice nobody can follow sent people looking for a way
// to upload JavaScript; the advice is what the site can do instead.
func TestScanAdvisesOnlyWhatTheSiteCanServe(t *testing.T) {
	f := has(scan(Template, `<button onclick="buy()">Buy</button>`), "xss.event-handler")
	if f == nil {
		t.Fatal("an inline handler was not found")
	}
	if !strings.Contains(f.Fix, "no script") || !strings.Contains(f.Fix, "a link, a form") {
		t.Errorf("the advice for an inline handler: %s", f.Fix)
	}
	for _, r := range Rules() {
		fix := strings.ToLower(r.Fix)
		for _, impossible := range []string{"script file", "served from this origin", ".js"} {
			if strings.Contains(fix, impossible) {
				t.Errorf("%s advises %q, which the site can never serve: %s", r.ID, impossible, r.Fix)
			}
		}
	}
}
