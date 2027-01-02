// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// Reading offline (site.offline): the site, installed as an app, opens the
// pages already read on the device when the network is gone.
//
// A service worker runs only once a page registers it, which takes a
// script, and this site runs none (script-src 'none'). So the worker at
// /sw.js went unregistered on every site, and the offline mode the site
// offered was the browser's error page.
//
// With site.offline on, every page carries one script, offlineJS, which
// registers /sw.js and does nothing else, and the policy allows exactly
// those bytes by their hash, and workers from this site. No other script
// runs, so no other worker can be registered. Inline and by hash for the
// reason the static assistant's script is (askstatic.go): a hash names
// these bytes and nothing else, where script-src 'self' would let any
// script file the site came to carry run on every page.
//
// What one person makes here is an app, and so is a site people sign in to
// (native.go): each reads offline unless its owner said not to.
//
// Off, which is the default for any other, /sw.js is a worker that removes
// itself and what it kept, so a device on which an earlier worker ran is
// cleared by the next visit rather than serving that worker's copies for
// ever.

// offlineJS registers the worker, once the page is there: what the worker
// fetches by itself waits for what somebody came for. One statement, so its
// hash is the only thing a reviewer has to check.
const offlineJS = `if(self==top&&"serviceWorker"in navigator)addEventListener("load",function(){navigator.serviceWorker.register("/sw.js")})`

// OfflineScript is offlineJS's source expression for script-src.
var OfflineScript = hashSource(offlineJS)

// hashSource names a script by its bytes, for script-src.
func hashSource(js string) string {
	sum := sha256.Sum256([]byte(js))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// offlineTag is the element a page carries when it reads offline.
const offlineTag = "<script>" + offlineJS + "</script>\n"

// goOnJS is on the page for no connection: it asks for the address the page is
// shown at, past the worker, which answers no HEAD, when the device says that
// its line is back and every ten seconds, and opens it once anybody answers.
const goOnJS = `(function(){function look(){fetch(location.href,{method:"HEAD",cache:"no-store"}).then(function(){location.reload()},function(){})}` +
	`addEventListener("online",look);setInterval(look,10000)})()`

var goOnHash = hashSource(goOnJS)

// BuildHeader names the version of the site an answer is of. Where its pages
// are files, whoever puts them there says it on each of them, by this name
// (internal/cloudput).
const BuildHeader = "X-Build"

// build is that for the site as it is served now: its pages and its look.
func (st *Site) build() string {
	sum := sha256.New()
	_, _ = sum.Write([]byte(st.served() + "\x00" + st.Stylesheet))
	return hex.EncodeToString(sum.Sum(nil)[:6])
}

// orderPage is where somebody orders, and sees afterwards what became of it.
const orderPage = "/order"

// neverKept are the pages somebody opens with a secret behind the #, which
// show what is true at that moment or nothing.
var neverKept = []string{BookingPath, orderPage}

//go:embed offlineworker.js
var offlineWorkerJS string

// keepingWorker is the worker's part that keeps pages for reading offline
// (site.offline). The one before it kept each answer as it came, so a page
// stood beside the style of another version, and a booking was kept with the
// secret of whoever had opened it.
func (st *Site) keepingWorker() string {
	first, _ := json.Marshal(st.firstKept())
	never, _ := json.Marshal(neverKept)
	return strings.NewReplacer("KEEP_FIRST", string(first), "KEEP_NEVER", string(never)).Replace(reNotes.ReplaceAllString(offlineWorkerJS, ""))
}

// reNotes are the notes in the worker, which are for who reads it here.
var reNotes = lazyre.New(`(?m)^ *//.*\n`)

// allowWorker lets a page run the script source names, and that script
// register a worker from this site, in whichever policy header the site
// sends.
func allowWorker(h http.Header, source string) {
	allowScript(h, source)
	for _, name := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
		cur := h.Get(name)
		if cur == "" || strings.Contains(cur, "worker-src") {
			continue
		}
		h.Set(name, cur+"; worker-src 'self'")
	}
}

// retiringWorker is /sw.js while the site does not read offline: it
// deletes what any earlier worker kept, and unregisters itself.
const retiringWorker = `// quilzo service worker, retiring. This site does not keep pages for
// reading offline (site.offline is off), so this worker deletes what an
// earlier one kept on this device and unregisters itself.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.map((k) => caches.delete(k))))
      .then(() => self.registration.unregister())
  );
});
`
