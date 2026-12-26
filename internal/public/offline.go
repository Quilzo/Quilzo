// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package public

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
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
// runs, so no other worker can be registered. A site people sign in to is an
// app, whose own script registers it (native.go), and reads offline unless
// its owner said not to. Inline and by hash for the
// reason the static assistant's script is (askstatic.go): a hash names
// these bytes and nothing else, where script-src 'self' would let any
// script file the site came to carry run on every page.
//
// Off, which is the default, /sw.js is a worker that removes itself and
// what it kept, so a device on which an earlier worker ran is cleared by
// the next visit rather than serving that worker's copies for ever.

// offlineJS registers the worker. One statement, so its hash is the only
// thing a reviewer has to check.
const offlineJS = `if("serviceWorker"in navigator)navigator.serviceWorker.register("/sw.js")`

// OfflineScript is offlineJS's source expression for script-src.
var OfflineScript = hashSource(offlineJS)

// hashSource names a script by its bytes, for script-src.
func hashSource(js string) string {
	sum := sha256.Sum256([]byte(js))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// offlineTag is the element a page carries when it reads offline.
const offlineTag = "<script>" + offlineJS + "</script>\n"

// allowOffline lets a page run offlineJS and register a worker from this
// site, in whichever policy header the site sends.
func allowOffline(h http.Header) {
	allowWorker(h, OfflineScript)
}

// allowWorker lets a page run the script source names, and that script
// register a worker from this site.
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
