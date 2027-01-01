// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The card: what is written is kept by itself, and the page beside it shows it.
// Without this script the same boxes are one form with a button under it.
(function () {
  "use strict";
  var root = document.querySelector("[data-card]");
  if (!root) return;
  var form = root.querySelector("#card-form"), said = root.querySelector("[data-said]"), frame = root.querySelector("[data-page]");
  var undo = root.querySelector("[data-undo]"), undoWhat = root.querySelector("[data-undo-what]");
  form.classList.add("ready");
  form.querySelectorAll("button[hidden]:not([data-done])").forEach(function (b) { b.hidden = false; });

  function say(words, bad) { said.textContent = words || ""; said.classList.toggle("bad", !!bad); }

  // One thing is sent at a time, and what is written meanwhile goes after it.
  var busy = false, waiting = new Set(), timer = 0;
  function partOf(el) { return el.closest(".shopcard-part"); }
  function keep(el, now) {
    waiting.add(partOf(el));
    clearTimeout(timer);
    timer = setTimeout(send, now ? 0 : 800);
  }
  function post(body) {
    return fetch("/found/do", { method: "POST", body: body, credentials: "same-origin", headers: { "X-Quilzo-Change": "1" } })
      .then(function (r) { return r.json(); });
  }
  function fields(part) {
    var body = new URLSearchParams();
    part.querySelectorAll("input[name], select[name], textarea[name]").forEach(function (f) {
      if (f.disabled || f.type === "radio" && !f.checked) return;
      body.append(f.name, f.value);
    });
    return body;
  }
  function send() {
    if (busy || !waiting.size) return;
    var part = waiting.values().next().value;
    waiting.delete(part);
    var rows = lines(), body = fields(part);
    busy = true;
    post(body).then(function (a) {
      var beside = mark(part, a);
      if (a.error) { say(beside ? "This is not kept yet." : a.error, !beside); return; }
      took(a, part.hasAttribute("data-sells") ? rows : null);
      if (a.changed) { say(a.say); show(part.dataset.at); }
    }).catch(function () { say("That could not be kept. Look whether Quilzo is still open, and write it once more.", true); })
      .then(function () { busy = false; if (waiting.size) send(); });
  }
  // mark says beside the box which one is wrong.
  function mark(part, a) {
    part.querySelectorAll("[aria-invalid]").forEach(function (f) { f.removeAttribute("aria-invalid"); f.removeAttribute("aria-errormessage"); });
    part.querySelectorAll(".shopcard-wrong").forEach(function (w) { w.remove(); });
    if (!a.error) return false;
    var f = a.field && part.querySelector('[name="' + a.field + '"]:not([disabled])');
    if (!f) return false;
    var wrong = document.createElement("p");
    wrong.className = "shopcard-wrong";
    wrong.id = "card-wrong-" + a.field;
    wrong.textContent = a.error;
    f.setAttribute("aria-invalid", "true");
    f.setAttribute("aria-errormessage", wrong.id);
    (f.closest(".field, li") || part).append(wrong);
    return true;
  }
  function took(a, rows) {
    undo.disabled = !a.undo;
    undoWhat.textContent = a.undo || "";
    // Each line learns which one it is by now.
    if (rows && a.places) rows.forEach(function (row, i) { row.querySelector('[name="row-at"]').value = a.places[i]; });
    if (a.hours) form.querySelectorAll("[data-hours] [name]").forEach(function (f) {
      var key = f.name.replace("day-", "");
      if (f !== document.activeElement && a.hours[key] && f.value && !f.disabled) f.value = a.hours[key];
    });
  }

  // The page beside it stays where somebody is reading, and is the one that
  // shows what they write.
  function show(page) {
    if (!page) return;
    var to = "/preview/" + page + "?plain=1&waits=1", at = frame.contentWindow, y = 0;
    try { if (at.location.pathname === "/preview/" + page) y = at.scrollY; } catch (_) { }
    frame.onload = function () {
      frame.onload = null;
      soften();
      if (y) { frame.contentWindow.scrollTo(0, y); return; }
      reveal();
    };
    at.location.replace(to);
  }
  // soften draws what is still open as a quiet box of words, and not in the
  // signs it is kept with.
  function soften() {
    var d = frame.contentDocument;
    if (!d || !d.body) return;
    try {
      var sheet = new d.defaultView.CSSStyleSheet();
      sheet.replaceSync(".qz-open{outline:1.5px dashed color-mix(in srgb,currentColor 45%,transparent);border-radius:.3em;padding:.05em .35em;margin:0 .1em;opacity:.7;box-decoration-break:clone;-webkit-box-decoration-break:clone}");
      d.adoptedStyleSheets = d.adoptedStyleSheets.concat(sheet);
    } catch (_) { /* An old browser shows the words without the box. */ }
    var walk = d.createTreeWalker(d.body, 4), all = [], n;
    while ((n = walk.nextNode())) if (n.data.indexOf("[[") >= 0 && !/^(SCRIPT|STYLE|OPTION|TEXTAREA)$/.test(n.parentElement.tagName)) all.push(n);
    all.forEach(function (n) {
      n.replaceWith.apply(n, n.data.split(/(\[\[[^\[\]\n]{1,120}\]\])/).map(function (words) {
        if (words.slice(0, 2) !== "[[") return words;
        var box = d.createElement("span");
        box.className = "qz-open";
        box.textContent = words.slice(2, -2);
        return box;
      }));
    });
  }
  if (frame.contentDocument && frame.contentDocument.readyState === "complete" && frame.contentDocument.URL !== "about:blank") soften();
  else frame.addEventListener("load", soften, { once: true });

  function reveal() {
    var part = document.activeElement && partOf(document.activeElement);
    var find = part && (part.hasAttribute("data-sells") ? "table, .plan" : part.hasAttribute("data-hours") ? ".business-hours, .business-waits" : ".business, .business-waits");
    var el = find && frame.contentDocument && frame.contentDocument.querySelector(find);
    if (el) el.scrollIntoView({ block: "center" });
  }
  form.addEventListener("focusin", function (e) {
    var part = partOf(e.target);
    if (!part || !part.dataset.at) return;
    try { if (frame.contentWindow.location.pathname === "/preview/" + part.dataset.at) { reveal(); return; } } catch (_) { }
    show(part.dataset.at);
  });

  form.addEventListener("input", function (e) {
    if (e.target.matches("[data-part]:not([data-whole]):not([type=radio])")) keep(e.target, false);
  });
  form.addEventListener("change", function (e) { if (e.target.matches("[data-part]")) keep(e.target, true); });
  form.addEventListener("submit", function (e) { e.preventDefault(); });
  window.addEventListener("pagehide", function () {
    clearTimeout(timer);
    waiting.forEach(function (part) { navigator.sendBeacon("/found/do", fields(part)); });
  });
  root.querySelector(".shopcard-undo").addEventListener("submit", function (e) {
    e.preventDefault();
    post(new URLSearchParams({ "do": "undo" })).then(function (a) {
      if (a.error) { say(a.error, true); return; }
      // Every box may say something else now.
      location.replace("/found?m=" + encodeURIComponent(a.say));
    }).catch(function () { say("That could not be taken back. Press it once more.", true); });
  });

  // What is sold.
  var list = form.querySelector("[data-lines]");
  function lines() { return list ? Array.prototype.slice.call(list.querySelectorAll("[data-line]")) : []; }
  function name(row) { return row.querySelector('[name="row-name"]'); }
  function price(row) { return row.querySelector('[name="row-price"]'); }
  function oneMore(after) {
    var row = form.querySelector("[data-line-new]").content.firstElementChild.cloneNode(true);
    row.querySelectorAll("button[hidden]").forEach(function (b) { b.hidden = false; });
    if (after) after.after(row); else list.append(row);
    return row;
  }
  function picture(row, at, alt) {
    row.querySelector('[name="row-image"]').value = at;
    row.querySelector('[name="row-alt"]').value = alt || "";
    var img = row.querySelector("[data-photo-now]");
    if (!img) return;
    img.hidden = !at;
    if (at) img.src = at; else img.removeAttribute("src");
    img.parentElement.classList.toggle("has", !!at);
  }
  function bring(row, file) {
    if (!file) return;
    say("Bringing the picture in…");
    var body = new FormData();
    body.append("file", file);
    body.append("later", "1");
    fetch("/media/upload", { method: "POST", body: body, credentials: "same-origin", redirect: "manual", headers: { "X-Quilzo-Change": "1" } })
      .then(function (r) { return r.json(); }).then(function (a) {
        if (a.error) { say(a.error, true); return; }
        picture(row, "/media/" + a.id, a.alt || name(row).value);
        keep(row, true);
      }).catch(function () { say("“" + file.name + "” could not be brought in. Try once more.", true); });
  }
  function move(row, by) {
    var to = by < 0 ? row.previousElementSibling : row.nextElementSibling;
    if (!to) return;
    if (by < 0) to.before(row); else to.after(row);
    say("“" + (name(row).value || "This line") + "” is number " + (lines().indexOf(row) + 1) + " now.");
    keep(row, true);
  }
  if (list) {
    form.querySelector("[data-add]").addEventListener("click", function () { name(oneMore()).focus(); });
    list.addEventListener("click", function (e) {
      var row = e.target.closest("[data-line]"), b = e.target.closest("button");
      if (!row || !b) return;
      if (b.hasAttribute("data-up")) { move(row, -1); b.focus(); }
      if (b.hasAttribute("data-down")) { move(row, 1); b.focus(); }
      if (b.hasAttribute("data-drop")) {
        var next = row.nextElementSibling || row.previousElementSibling || oneMore(row);
        row.remove();
        name(next).focus();
        keep(list, true);
      }
    });
    list.addEventListener("keydown", function (e) {
      if (e.key !== "Enter" || e.isComposing || !e.target.matches('[name="row-name"], [name="row-price"]')) return;
      e.preventDefault();
      var row = e.target.closest("[data-line]");
      if (e.target.name === "row-name" && !price(row).value) { price(row).focus(); return; }
      name(row.nextElementSibling || oneMore(row)).focus();
    });
    list.addEventListener("change", function (e) { if (e.target.matches("[data-photo]")) { bring(e.target.closest("[data-line]"), e.target.files[0]); e.target.value = ""; } });
    list.addEventListener("paste", function (e) {
      var text = e.clipboardData && e.clipboardData.getData("text/plain");
      if (!text || !/[\n\t]/.test(text.trim())) return;
      e.preventDefault();
      take(text, e.target.closest("[data-line]"));
    });
    list.addEventListener("dragover", function (e) { if (e.dataTransfer && Array.prototype.indexOf.call(e.dataTransfer.types, "Files") >= 0) e.preventDefault(); });
    list.addEventListener("drop", function (e) {
      var row = e.target.closest("[data-line]");
      if (!row || !e.dataTransfer.files.length || !row.querySelector("[data-photo]")) return;
      e.preventDefault();
      bring(row, e.dataTransfer.files[0]);
    });
    carry();

    var pasting = form.querySelector("[data-pasting]"), box = form.querySelector("#card-paste");
    form.querySelector("[data-paste]").addEventListener("click", function () { pasting.hidden = false; box.focus(); });
    form.querySelector("[data-paste-not]").addEventListener("click", function () { pasting.hidden = true; form.querySelector("[data-paste]").focus(); });
    form.querySelector("[data-paste-take]").addEventListener("click", function () { if (box.value.trim()) take(box.value, null); });
  }
  // take reads a pasted list and puts a line for each of it, in the empty ones
  // first.
  function take(text, from) {
    post(new URLSearchParams({ "do": "read", text: text })).then(function (a) {
      var got = a.lines || [], rows = lines(), at = from ? rows.indexOf(from) : 0, last = null;
      got.forEach(function (n) {
        while (at < rows.length && (name(rows[at]).value.trim() || price(rows[at]).value.trim())) at++;
        last = at < rows.length ? rows[at++] : oneMore();
        name(last).value = n.name;
        price(last).value = n.price;
      });
      if (!last) { say("There is nothing in it that reads like a list.", true); return; }
      form.querySelector("[data-pasting]").hidden = true;
      box.value = "";
      name(last).focus();
      keep(list, true);
    }).catch(function () { say("The list could not be read. Press it once more.", true); });
  }
  // carry has a line follow the mouse or a finger by its handle.
  function carry() {
    list.addEventListener("pointerdown", function (e) {
      var grip = e.target.closest("[data-drag]");
      if (!grip || e.button) return;
      e.preventDefault();
      var row = grip.closest("[data-line]"), moved = false;
      grip.setPointerCapture(e.pointerId);
      row.classList.add("carried");
      function over(m) {
        var on = lines().filter(function (r) { var b = r.getBoundingClientRect(); return r !== row && m.clientY > b.top && m.clientY < b.bottom; })[0];
        if (!on) return;
        moved = true;
        var b = on.getBoundingClientRect();
        if (row.compareDocumentPosition(on) & Node.DOCUMENT_POSITION_FOLLOWING) { if (m.clientY > b.top + b.height / 2) on.after(row); }
        else if (m.clientY < b.top + b.height / 2) on.before(row);
      }
      function end() {
        grip.removeEventListener("pointermove", over);
        row.classList.remove("carried");
        if (moved) keep(row, true);
      }
      grip.addEventListener("pointermove", over);
      grip.addEventListener("pointerup", end, { once: true });
      grip.addEventListener("pointercancel", end, { once: true });
    });
  }

  // When it is open.
  var hours = form.querySelector("[data-hours]");
  if (hours) {
    hours.querySelector("[data-split]").addEventListener("click", function (e) {
      var all = hours.querySelector("[data-weekdays]"), was = all.querySelector("input");
      hours.querySelectorAll("[data-each]").forEach(function (d) {
        var f = d.querySelector("input");
        d.hidden = false;
        f.disabled = false;
        if (!f.value) f.value = was.value;
      });
      all.hidden = was.disabled = true;
      e.target.hidden = true;
      hours.querySelector("[data-each] input").focus();
    });
    var days = hours.querySelector("[data-days]");
    hours.querySelectorAll("[data-spare]").forEach(function (d) { d.remove(); });
    hours.querySelector("[data-add-day]").addEventListener("click", function () {
      var row = hours.querySelector("[data-day-new]").content.firstElementChild.cloneNode(true);
      row.querySelectorAll("button[hidden]").forEach(function (b) { b.hidden = false; });
      days.append(row);
      row.querySelector("input").focus();
    });
    days.addEventListener("click", function (e) {
      var b = e.target.closest("[data-drop-day]");
      if (!b) return;
      b.closest("[data-day]").remove();
      hours.querySelector("[data-add-day]").focus();
      keep(days, true);
    });
  }

  // Whom somebody goes to decides what is asked of where they are.
  function goes() {
    var on = form.querySelector("[data-goes]:checked");
    form.querySelectorAll("[data-only]").forEach(function (f) {
      var shown = !on || f.dataset.only.split(" ").indexOf(on.value) >= 0;
      f.hidden = !shown;
      f.querySelector("input, select").disabled = !shown;
    });
  }
  form.addEventListener("change", function (e) { if (e.target.matches("[data-goes]")) goes(); });
  goes();
}());
