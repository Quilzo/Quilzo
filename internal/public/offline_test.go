// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
	"testing"
)

var reInlineScript = regexp.MustCompile(`<script>([^<]*)</script>`)

// The site offered /sw.js as its offline mode, and no page registered it:
// registering takes a script, and the site's policy runs none. A visitor
// who lost the network got the browser's error. With site.offline on,
// each page carries the one script that registers the worker, the policy
// allows exactly its bytes, and nothing else may run.
func TestASiteThatReadsOfflineRegistersItsWorker(t *testing.T) {
	st, _ := setup(t)
	st.Offline = true
	w := get(st, "/about", nil)
	page := w.Body.String()
	m := reInlineScript.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no page registers the worker:\n%s", page)
	}
	sum := sha256.Sum256([]byte(m[1]))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	policy := w.Header().Get("Content-Security-Policy")
	script := regexp.MustCompile(`script-src[^;]*`).FindString(policy)
	if script != "script-src "+hash {
		t.Errorf("the policy allows %q; the page's script is %s", script, hash)
	}
	if !strings.Contains(policy, "worker-src 'self'") {
		t.Errorf("the policy does not allow the site's worker: %s", policy)
	}
	if !strings.Contains(m[1], `register("/sw.js")`) {
		t.Errorf("the script is %q", m[1])
	}
	if js := get(st, "/sw.js", nil).Body.String(); !strings.Contains(js, "fetch(e.request)") {
		t.Errorf("the worker it registers does not keep pages:\n%s", js)
	}
	// A page with a script of its own keeps both.
	h := w.Header().Clone()
	allowLiveScript(h, "n0nce")
	if s := regexp.MustCompile(`script-src[^;]*`).FindString(h.Get("Content-Security-Policy")); !strings.Contains(s, hash) ||
		!strings.Contains(s, "'nonce-n0nce'") {
		t.Errorf("a page's own script took the worker's place: %s", s)
	}
}

// Off, which is the default, the site runs no script, and the worker a
// device kept from when it was on removes itself and what it kept, rather
// than serving its copies for as long as the device keeps it.
func TestASiteThatDoesNotReadOfflineRetiresItsWorker(t *testing.T) {
	st, _ := setup(t)
	w := get(st, "/about", nil)
	if strings.Contains(w.Body.String(), "serviceWorker") {
		t.Error("a page registers the worker on a site that does not read offline")
	}
	if p := w.Header().Get("Content-Security-Policy"); strings.Contains(p, "worker-src") || strings.Contains(p, "sha256") {
		t.Errorf("the policy was widened: %s", p)
	}
	js := get(st, "/sw.js", nil).Body.String()
	if !strings.Contains(js, "caches.delete(k)") || !strings.Contains(js, "self.registration.unregister()") ||
		strings.Contains(js, "c.put(") {
		t.Errorf("the worker does not retire:\n%s", js)
	}
}

// An installed site is one app whatever its start address, and a link to
// it opened while it is open goes to the window already open.
func TestTheManifestNamesTheAppAndItsWindow(t *testing.T) {
	st, _ := setup(t)
	var doc map[string]any
	if err := json.Unmarshal(get(st, "/manifest.webmanifest", nil).Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["id"] != "/" {
		t.Errorf("id %v", doc["id"])
	}
	lh, _ := doc["launch_handler"].(map[string]any)
	if modes, _ := lh["client_mode"].([]any); len(modes) == 0 || modes[0] != "navigate-existing" {
		t.Errorf("launch_handler %v", doc["launch_handler"])
	}
}
