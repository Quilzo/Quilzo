// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// "Remind me on this device", on the page of an app that keeps something with
// a day in it. Nothing is asked of the browser before it is pressed.
(function (d, n) {
  "use strict";
  var phone = /iPhone|iPad/.test(n.userAgent) && !n.standalone, on = false, busy = false;
  var can = "serviceWorker" in n && "PushManager" in window && "Notification" in window;
  if (!can && !phone) {
    return;
  }
  if (d.readyState === "loading") {
    d.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }

  function start() {
    d.addEventListener("app:drawn", function () { show(); });
    d.addEventListener("click", function (e) {
      var b = e.target.closest && e.target.closest("[data-app-remind] button");
      if (b && !busy) {
        press(b.closest("[data-app-remind]"));
      }
    });
    if (!can) {
      show("On an iPhone or iPad, add this app to the Home Screen first and open it from there.");
      return;
    }
    n.serviceWorker.getRegistration().then(function (r) {
      return r && r.pushManager.getSubscription();
    }).then(function (x) {
      return x && state(x.endpoint);
    }).then(function (s) {
      on = !!s && s.mine;
      show();
    }, function () { show(); });
  }

  function show(says) {
    d.querySelectorAll("[data-app-remind]").forEach(function (p) {
      var b = p.querySelector("button"), t = p.querySelector("[data-app-remind-says]");
      p.hidden = false;
      b.disabled = busy || !can;
      b.textContent = on ? "Stop reminding me here" : "Remind me on this device";
      if (says) {
        t.textContent = says;
      } else if (can && Notification.permission === "denied") {
        b.disabled = true;
        t.textContent = "This browser refuses this app's notifications; that is changed in its settings.";
      }
    });
  }

  function post(to, what) {
    return fetch(to, { method: "POST", credentials: "same-origin", headers: { "Content-Type": "application/json" }, body: JSON.stringify(what) }).then(function (r) {
      return r.ok ? r : r.text().then(function (t) { throw new Error(t.trim() || "the site answered " + r.status); });
    });
  }
  function state(endpoint) {
    return post("/push/state", { endpoint: endpoint }).then(function (r) { return r.json(); });
  }
  function key(t) {
    var raw = atob(t.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((t.length + 3) % 4)), out = new Uint8Array(raw.length);
    for (var i = 0; i < raw.length; i++) {
      out[i] = raw.charCodeAt(i);
    }
    return out;
  }

  function press(p) {
    busy = true;
    show();
    n.serviceWorker.register("/sw.js").then(function () { return n.serviceWorker.ready; }).then(function (r) {
      return r.pushManager.getSubscription().then(function (x) {
        if (on && x) {
          return post("/push/unsubscribe", { endpoint: x.endpoint, mine: true }).then(function () { return state(x.endpoint); }).then(function (s) {
            on = false;
            return s.news || x.unsubscribe();
          }).then(function () { return "This device does not remind you any more."; });
        }
        return r.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: key(p.dataset.key) }).then(function (s) {
          var j = s.toJSON();
          return post("/push/subscribe", { endpoint: j.endpoint, keys: j.keys, mine: true });
        }).then(function () {
          on = true;
          return "This device reminds you from now on, until you sign out here.";
        });
      });
    }).then(function (says) {
      busy = false;
      show(says);
    }, function (err) {
      busy = false;
      show("That did not work: " + err.message);
    });
  }
})(document, navigator);
