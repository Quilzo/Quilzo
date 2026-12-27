// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// What waits on this device to be added to an app, on the page it is added
// from: each with when it was written and whether the site refused it, to be
// put right or taken back. The worker keeps and sends them (appaway.go).
(function (d, n) {
  "use strict";
  var sw = n.serviceWorker, last = null, tries = 0, timer;
  if (!sw) {
    return;
  }
  if (d.readyState === "loading") {
    d.addEventListener("DOMContentLoaded", start);
  } else {
    start();
  }

  function parts() {
    return Array.from(d.querySelectorAll("[data-app-away]")).filter(function (app) { return app.querySelector("[data-app-waits]"); });
  }
  function who() {
    var p = d.querySelector("[data-app-who]");
    return p ? p.getAttribute("data-app-who") : "";
  }
  function ask(what, once) {
    sw.ready.then(function (r) {
      if (r.active) {
        r.active.postMessage({ qz: what, who: who(), once: once });
      }
    });
  }
  function start() {
    sw.addEventListener("message", function (e) {
      var m = e.data || {};
      if (m.qz === "away-ask") {
        ask("away");
      } else if (m.qz === "away" && m.who === who()) {
        told(m);
      } else if (m.qz === "away-open") {
        open(m);
      }
    });
    addEventListener("online", function () { tries = 0; ask("away"); });
    d.addEventListener("app:drawn", function () {
      draw();
      if (last && last.items.length) {
        ask("away"); // One put right and sent no longer waits.
      }
    });
    d.addEventListener("app:away", function (e) {
      var app = d.getElementById(e.detail.id);
      say(app, e.detail.kept ? "Kept on this device. It is sent when there is a connection." : e.detail.why);
      if (e.detail.kept) {
        var form = app.querySelector("form.qz-app-form[data-app-send]");
        form.reset();
        again(form, "");
        tries = 0;
        ask("away");
      }
    });
    var sent = sessionStorage.getItem("app-sent");
    if (sent && !d.querySelector("[data-app-kept]")) {
      sessionStorage.removeItem("app-sent");
      parts().forEach(function (app) { say(app, sent); });
    }
    addEventListener("online", back);
    back();
    ask("away");
  }

  // back leaves the page this device kept once there is a connection: asked
  // for again, unless somebody is writing on it.
  function back() {
    var note = d.querySelector("[data-app-kept]");
    if (!note) {
      return;
    }
    fetch(location.pathname, { cache: "no-store", credentials: "same-origin" }).then(function (r) {
      if (!r.ok) {
        return;
      }
      if (!Array.from(d.querySelectorAll(".qz-app-form [name]")).some(function (f) {
        return f.type !== "hidden" && (f.type === "checkbox" ? f.checked : f.value) && f.tabIndex >= 0 && f.tagName !== "SELECT";
      })) {
        location.reload();
        return;
      }
      note.textContent = "There is a connection again. ";
      var a = el("a", "", "Show what is here");
      a.href = location.href;
      note.append(a);
    }, function () {});
  }

  function told(m) {
    last = m;
    draw();
    if (m.sent) {
      var says = m.sent === 1 ? "What you added without a connection has been sent." : m.sent + " that you added without a connection have been sent.";
      if (d.querySelector("[data-app-kept]")) {
        sessionStorage.setItem("app-sent", says);
        back();
      } else {
        // What the page shows is asked for again, with what was sent in it.
        parts().forEach(function (app) { d.dispatchEvent(new CustomEvent("app:again", { detail: { id: app.id, says: says } })); });
      }
    }
    clearTimeout(timer);
    var left = m.items.some(function (w) { return !w.refused; });
    if (left && m.stop !== "signin" && n.onLine) {
      timer = setTimeout(ask, [3e3, 1e4, 3e4][tries++] || 6e4, "away");
    }
  }

  function el(name, cls, text) {
    var x = d.createElement(name);
    if (cls) {
      x.className = cls;
    }
    if (text) {
      x.textContent = text;
    }
    return x;
  }
  function button(text, once, f) {
    var b = el("button", "btn btn-tonal", text);
    b.type = "button";
    b.addEventListener("click", function () { f(once); });
    return b;
  }

  function draw() {
    if (!last) {
      return;
    }
    parts().forEach(function (app) {
      var room = app.querySelector("[data-app-waits]");
      if (!room) {
        return;
      }
      var items = last.items.filter(function (w) { return w.path === app.getAttribute("data-app-away"); });
      room.textContent = "";
      room.hidden = !items.length && !(last.others && !who());
      if (!who() && last.others) {
        room.append(el("p", "notice", (last.others === 1 ? "Something waits" : last.others + " things wait") + " on this device to be sent. Sign in to send " + (last.others === 1 ? "it." : "them.")));
        return;
      }
      if (!items.length) {
        return;
      }
      room.append(el("h3", "qz-app-waiting-says", items.length === 1 ? "On this device, not sent yet" : items.length + " on this device, not sent yet"));
      var list = el("ul", "qz-app-cards");
      list.setAttribute("role", "list");
      items.forEach(function (w) {
        var card = el("li", "card qz-app-card");
        card.append(el("h3", "qz-app-title", w.called || "Without a name"));
        var by = el("p", "qz-app-meta");
        var at = el("time", "muted", new Date(w.at).toLocaleString(d.documentElement.lang || undefined, { dateStyle: "medium", timeStyle: "short" }));
        at.dateTime = new Date(w.at).toISOString();
        by.append(at, " ", el("span", "chip", w.refused ? "Not taken" : "Waits"));
        card.append(by);
        if (w.refused) {
          card.append(el("p", "", w.refused));
        }
        var acts = el("p", "qz-app-acts");
        if (w.refused) {
          acts.append(button("Put it right", w.once, function (once) { ask("away-open", once); }), " ");
        }
        acts.append(button("Take it back", w.once, function (once) {
          if (confirm("This has not been sent. Remove it from this device?")) {
            ask("away-drop", once);
          }
        }));
        card.append(acts);
        list.append(card);
      });
      room.append(list);
    });
  }

  function say(app, text) {
    var said = app && app.querySelector("[data-app-said]");
    if (said) {
      said.textContent = text;
    }
  }

  function again(form, once) {
    var was = form.querySelector("[name=app-again]");
    if (was) {
      was.remove();
    }
    if (once) {
      var i = el("input");
      i.type = "hidden";
      i.name = "app-again";
      i.value = once;
      form.prepend(i);
    }
  }

  // One the site refused, back in the form it was written in.
  function open(m) {
    parts().forEach(function (app) {
      var form = app.querySelector("form.qz-app-form[data-app-send]");
      if (!form || app.getAttribute("data-app-away") !== m.path) {
        return;
      }
      form.reset();
      m.sent.forEach(function (p) {
        var f = p[0].indexOf("app-") ? form.querySelector('[name="' + CSS.escape(p[0]) + '"]') : null;
        if (!f) {
          return;
        }
        if (p[1] instanceof File) {
          var files = new DataTransfer();
          files.items.add(p[1]);
          f.files = files.files;
        } else if (f.type === "checkbox") {
          f.checked = true;
        } else {
          f.value = p[1];
        }
      });
      again(form, m.once);
      form.closest("details").open = true;
      var first = form.querySelector("input:not([type=hidden]):not([tabindex]),select,textarea");
      if (first) {
        first.focus();
      }
    });
  }
})(document, navigator);
