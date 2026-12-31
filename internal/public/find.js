// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0
//
// The search of a site that is files alone, done in the visitor's browser.
// Every word has to be somewhere on a page, as on the server. Nothing typed
// leaves the browser, and everything reaches the page through textContent.
(function () {
  "use strict";
  var form = document.querySelector('form[action^="/search"]');
  if (!form) return;
  var box = form.querySelector('[name="q"]');
  var most = 20;

  function plain(s) {
    return s.normalize("NFD").replace(/\p{M}/gu, "").toLowerCase()
      .replace(/ß/g, "ss").replace(/ı/g, "i").replace(/ø/g, "o").replace(/ł/g, "l").replace(/æ/g, "ae");
  }
  function el(name, words, kind) {
    var e = document.createElement(name);
    if (words) e.textContent = words;
    if (kind) e.className = kind;
    return e;
  }
  // The part of a text around the first word that is in it.
  function around(texts, words) {
    for (var i = 0; i < texts.length; i++) {
      var parts = texts[i].split(" ");
      for (var j = 0; j < parts.length; j++) {
        var p = plain(parts[j]);
        if (words.some(function (w) { return p.indexOf(w) >= 0; })) {
          var from = Math.max(0, j - 12), to = Math.min(parts.length, j + 18);
          return (from > 0 ? "… " : "") + parts.slice(from, to).join(" ") + (to < parts.length ? " …" : "");
        }
      }
    }
    return "";
  }

  var out = el("div");
  var says = el("p", "", "muted");
  says.setAttribute("role", "status");
  var list = el("ul", "", "results");
  list.setAttribute("role", "list");
  out.append(says, list);
  form.after(out);

  function show(q, pages) {
    var words = plain(q).split(/[^\p{L}\p{N}]+/u).filter(Boolean);
    var found = [];
    list.replaceChildren();
    if (!words.length) { says.textContent = ""; return; }
    pages.forEach(function (p) {
      var title = plain(p.title), text = plain(p.words.join(" ")), score = 0;
      var all = words.every(function (w) {
        var n = text.split(w).length - 1, t = title.indexOf(w) >= 0;
        score += (t ? 5 : 0) + Math.min(n, 5);
        return t || n > 0;
      });
      if (all) found.push({ p: p, score: score });
    });
    found.sort(function (a, b) { return b.score - a.score || (a.p.title < b.p.title ? -1 : 1); });
    says.textContent = found.length ? found.length + (found.length === 1 ? " page" : " pages") + " for “" + q + "”."
      : "Nothing matched “" + q + "”. Every word has to appear somewhere on a page, so fewer words find more.";
    found.slice(0, most).forEach(function (f) {
      var li = el("li"), h = el("h3"), a = el("a", f.p.title), s = around(f.p.words, words);
      a.href = f.p.at;
      h.append(a);
      li.append(h);
      if (s) li.append(el("p", s));
      list.append(li);
    });
  }

  var pages;
  function look(q) {
    q = q.trim().slice(0, 200);
    if (!q) { show("", []); return; }
    pages = pages || fetch("/find.json").then(function (r) {
      if (!r.ok) throw new Error();
      return r.json();
    });
    pages.then(function (all) { show(q, all); }, function () {
      pages = null;
      says.textContent = "The search did not answer. Try again.";
    });
  }
  form.addEventListener("submit", function (e) {
    e.preventDefault();
    history.replaceState(null, "", "/search?q=" + encodeURIComponent(box.value));
    look(box.value);
  });
  box.value = new URLSearchParams(location.search).get("q") || "";
  look(box.value);
})();
