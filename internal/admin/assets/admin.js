// Quilzo admin: the one script.
//
// Everything here is an addition. Every screen works with it switched off,
// because a browser that blocks it, a policy that forbids it, or a person who
// disabled scripts should lose speed, not features.
//
// It does these things:
//
//   * a command palette, opened with Ctrl+K (⌘K on a Mac) or the button in
//     the search box, which jumps to any screen in the navigation by typing
//     part of its name, and offers to search for anything else;
//   * "/" moves to the search box, as it does on most sites people use;
//   * the menu control collapses the menu to a rail and back at once,
//     rather than by loading the page again. The form it submits is the
//     same one, so the choice is kept the same way, and without the script
//     it still works;
//   * on the rail, pointing at a section opens its flyout after a moment
//     and moving away closes it, as Gmail's does. Clicking, Enter and
//     Escape work without the script; this only adds the pointer;
//   * a menu longer than the window opens scrolled to the current screen;
//   * on a phone, a table of four columns or more reads as a stack of cards,
//     each value under its column's name, instead of hiding the columns
//     that matter past the edge of the screen. Without the script the table
//     scrolls sideways, with a shadow at the edge that says it does;
//   * on a run's page taken over, a click on the live picture presses there;
//   * in the editor, the preview beside the form shows what is typed a
//     moment after typing stops, by pressing the form's own preview button;
//     and what is typed and not saved is kept for the tab, offered back
//     after a reload, and leaving with it unsaved asks first;
//   * in the assistant, a message is sent without leaving the page, the
//     answer is shown as it comes, the draft beside it shows the change, and
//     somebody can point at a place on it instead of describing it;
//   * a screen about something that changes (what waits, what runs, what
//     came in) is brought up to date while it is open, without moving
//     anything somebody is about to press or losing what they typed;
//   * somebody who says their hours for the first time finds the clock of
//     their own computer in the box for it, to look at and to change;
//   * a form that saves is sent once: a second click while the first is on
//     its way does nothing. Without the script the second is sent, and a
//     new record's form is saved once all the same, by the server.
//
// The palette is a native <dialog> with the ARIA combobox pattern: the
// input owns a listbox, arrow keys move the active option, Enter opens it,
// Escape closes. It reads the destinations from the navigation already on
// the page, so it can never offer a screen this person may not open.
(function () {
  "use strict";

  var mac = /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);

  // The parts of the screen that are brought up to date, as the server drew
  // them: before anything below adds to them. See "What a screen is about".
  var drawn = {};
  document.querySelectorAll("[data-fresh][id]").forEach(function (part) { drawn[part.id] = part.innerHTML; });

  function destinations() {
    var out = [];
    document.querySelectorAll(".navgroup").forEach(function (group) {
      var heading = group.parentNode.querySelector("h2");
      var section = heading ? heading.textContent.trim() : "";
      group.querySelectorAll(".nav a[href]").forEach(function (a) {
        var name = a.textContent.trim();
        out.push({ label: name, section: section, href: a.getAttribute("href") });
        // The screens beside it, which the menu does not list.
        JSON.parse(a.getAttribute("data-others") || "[]").forEach(function (o) {
          out.push({ label: o[0], section: section + " › " + name, href: o[1] });
        });
      });
    });
    return out;
  }

  // Letters in order, not necessarily together: "fw" finds Frameworks.
  // A match at the start of a word ranks first, then a match anywhere.
  function score(label, query) {
    var l = label.toLowerCase(), q = query.toLowerCase().trim();
    if (!q) return 1;
    if (l.indexOf(q) === 0) return 4;
    if (l.indexOf(" " + q) >= 0) return 3;
    if (l.indexOf(q) >= 0) return 2;
    var i = 0;
    for (var c = 0; c < l.length && i < q.length; c++) {
      if (l[c] === q[i]) i++;
    }
    return i === q.length ? 1 : 0;
  }

  var dialog, input, list, items = [], active = -1;

  function build() {
    dialog = document.createElement("dialog");
    dialog.className = "palette";
    dialog.setAttribute("aria-label", "Go to a screen");

    var label = document.createElement("label");
    label.className = "visually-hidden";
    label.htmlFor = "palette-input";
    label.textContent = alone ? "What are you looking for?" : "Go to a screen, or search";

    input = document.createElement("input");
    input.id = "palette-input";
    input.type = "text";
    input.autocomplete = "off";
    input.spellcheck = false;
    input.placeholder = alone ? "What are you looking for?" : "Go to a screen, or search…";
    input.setAttribute("role", "combobox");
    input.setAttribute("aria-expanded", "true");
    input.setAttribute("aria-controls", "palette-list");
    input.setAttribute("aria-autocomplete", "list");

    list = document.createElement("ul");
    list.id = "palette-list";
    list.setAttribute("role", "listbox");
    list.setAttribute("aria-label", "Screens");

    var hint = document.createElement("p");
    hint.className = "palette-hint";
    hint.textContent = "↑ ↓ to move · Enter to open · Esc to close";

    dialog.appendChild(label);
    dialog.appendChild(input);
    dialog.appendChild(list);
    dialog.appendChild(hint);
    document.body.appendChild(dialog);

    input.addEventListener("input", render);
    input.addEventListener("keydown", keys);
    list.addEventListener("click", function (e) {
      var li = e.target.closest("li[role=option]");
      if (li) go(Number(li.dataset.index));
    });
    dialog.addEventListener("click", function (e) {
      if (e.target === dialog) dialog.close();
    });
  }

  // One person's computer knows everyday words: "price" and "telephone" lead
  // to where they are changed, a moment after typing them (deskfind.go).
  var alone = document.body.hasAttribute("data-alone"), asked, places = [], placesFor = "";
  function askPlaces(q) {
    clearTimeout(asked);
    if (!q || q === placesFor) return;
    asked = setTimeout(function () {
      fetch("/find?few=1&q=" + encodeURIComponent(q)).then(function (r) { return r.ok ? r.json() : []; }).then(function (found) {
        if (input.value.trim() !== q) return;
        places = found; placesFor = q;
        render();
      }).catch(function () { /* the search below is still there */ });
    }, 120);
  }

  function render() {
    var q = input.value, first = alone && placesFor === q.trim() ? places : [];
    var all = destinations().map(function (d) {
      return { d: d, s: Math.max(score(d.label, q), score(d.section, q) > 2 ? 1 : 0) };
    }).filter(function (x) { return x.s > (alone && q.trim() ? 1 : 0) && !first.some(function (f) { return f.href === x.d.href; }); });
    all.sort(function (a, b) { return b.s - a.s; });
    items = first.concat(all.slice(0, 12).map(function (x) { return x.d; }));
    if (alone) askPlaces(q.trim());
    if (q.trim()) {
      items.push({ label: "Search for “" + q.trim() + "”", section: "Search",
                   href: "/find?q=" + encodeURIComponent(q.trim()) });
    }
    list.textContent = "";
    items.forEach(function (d, i) {
      var li = document.createElement("li");
      li.id = "palette-opt-" + i;
      li.setAttribute("role", "option");
      li.dataset.index = String(i);
      var name = document.createElement("span");
      name.className = "palette-name";
      name.textContent = d.label;
      var where = document.createElement("span");
      where.className = "palette-where";
      where.textContent = d.section;
      li.appendChild(name);
      li.appendChild(where);
      list.appendChild(li);
    });
    move(items.length ? 0 : -1);
  }

  function move(i) {
    active = i;
    list.querySelectorAll("[role=option]").forEach(function (li, n) {
      li.setAttribute("aria-selected", n === i ? "true" : "false");
      if (n === i) li.scrollIntoView({ block: "nearest" });
    });
    if (i >= 0) input.setAttribute("aria-activedescendant", "palette-opt-" + i);
    else input.removeAttribute("aria-activedescendant");
  }

  function keys(e) {
    if (e.key === "ArrowDown") { e.preventDefault(); move(Math.min(active + 1, items.length - 1)); }
    else if (e.key === "ArrowUp") { e.preventDefault(); move(Math.max(active - 1, 0)); }
    else if (e.key === "Enter" && active >= 0) { e.preventDefault(); go(active); }
  }

  function go(i) {
    var d = items[i];
    if (!d) return;
    // Closed first: a page left with a modal dialog open makes the
    // cross-fade between pages give up, with an error in the console.
    dialog.close();
    if (d.outside) { window.open(d.href, "_blank", "noopener"); return; }
    window.location.assign(d.href);
  }

  function open() {
    if (!dialog) build();
    input.value = "";
    render();
    dialog.showModal();
    input.focus();
  }

  // One person presses the box at the top, and it helps from the first letter.
  // Reached with the keyboard it is a box like any other.
  var box = alone && document.getElementById("findq");
  if (box) box.addEventListener("click", function () {
    open();
    input.value = box.value;
    input.select();
    render();
  });

  // The name somebody is writing stands on the picture of their page at once
  // (build.html). The picture is a page of this program's own, so its words
  // can be changed from here.
  var naming = document.querySelector(".build-name input[name=name]"), pictured = naming && document.querySelector(".build-pick iframe"), named;
  function putName() {
    var page = pictured.contentDocument, heading = page && page.querySelector("h1");
    if (!heading) return;
    if (!named || named.page !== page) {
      named = { page: page, was: heading.textContent.trim(), at: [] };
      for (var n, all = page.createTreeWalker(page.body, NodeFilter.SHOW_TEXT); (n = all.nextNode());) if (n.data.trim() === named.was) named.at.push(n);
    }
    named.at.forEach(function (n) { n.data = naming.value.trim() || named.was; });
  }
  if (pictured) {
    naming.addEventListener("input", putName);
    pictured.addEventListener("load", putName);
  }

  // Ctrl+Z presses the Undo on the screen, where there is one and nobody is
  // writing.
  document.addEventListener("keydown", function (e) {
    var undo = document.querySelector("[data-takes-back]");
    if (!undo || !(e.ctrlKey || e.metaKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== "z" || e.target.closest("input, textarea, select")) return;
    e.preventDefault();
    undo.click();
  });

  document.addEventListener("keydown", function (e) {
    var typing = /^(INPUT|TEXTAREA|SELECT)$/.test(document.activeElement.tagName) ||
      document.activeElement.isContentEditable;
    if ((e.ctrlKey || e.metaKey) && !e.altKey && e.key.toLowerCase() === "k") {
      e.preventDefault();
      open();
    }
  });

  document.querySelectorAll("form.navtoggle").forEach(function (form) {
    form.addEventListener("submit", function (e) {
      if (!window.fetch) return;
      e.preventDefault();
      var to = form.elements.to, button = form.querySelector("button");
      var hide = to.value === "hidden";
      var menu = document.getElementById("sitenav");
      if (menu && menu.matches && menu.matches(":popover-open")) menu.hidePopover();
      fetch(form.action, { method: "POST", body: new URLSearchParams(new FormData(form)),
        credentials: "same-origin", redirect: "manual" }).then(function (r) {
        if (r.type !== "opaqueredirect" && !r.ok) throw new Error(String(r.status));
        document.body.classList.toggle("nav-hidden", hide);
        to.value = hide ? "shown" : "hidden";
        button.setAttribute("aria-expanded", hide ? "false" : "true");
        var tip = (hide ? "Expand" : "Collapse") + " the menu";
        if (button.dataset.tip) button.dataset.tip = tip; else button.title = tip;
      }).catch(function () { form.submit(); });
    });
  });

  // The rail opens the menu beside the button that was used, with that
  // section open and the others closed, so the panel is that section.
  var menu = document.getElementById("sitenav"), from = null;
  function place(btn) {
    var r = menu.getBoundingClientRect(), b = btn.getBoundingClientRect();
    if (Math.abs(r.left - (b.right + 4)) <= 2 && r.top >= 0 && r.bottom <= innerHeight) return;
    menu.style.positionArea = "none";
    menu.style.left = (b.right + 4) + "px";
    menu.style.top = Math.max(8, Math.min(b.top, innerHeight - r.height - 8)) + "px";
  }
  function section(btn) {
    from = btn;
    document.querySelectorAll(".railitem.open").forEach(function (o) { o.classList.remove("open"); });
    btn.classList.add("open");
    menu.querySelectorAll(".navgroup").forEach(function (g) {
      g.open = g.getAttribute("data-section") === btn.getAttribute("data-section");
      // Nothing here folds the one section away and leaves the panel empty.
      g.querySelector("summary").tabIndex = -1;
    });
    menu.classList.add("one-section");
  }
  // While it is one section, its heading does not fold it away.
  if (menu) menu.addEventListener("click", function (e) {
    if (menu.classList.contains("one-section") && e.target.closest("summary")) e.preventDefault();
  });
  if (menu && menu.showPopover) {
    var opening, closing;
    var hovering = function (e) { return e.pointerType === "mouse" && document.body.classList.contains("nav-hidden"); };
    document.querySelectorAll(".railitem").forEach(function (btn) {
      btn.addEventListener("click", function () { section(btn); });
      btn.addEventListener("pointerenter", function (e) {
        if (!hovering(e)) return;
        clearTimeout(closing);
        opening = setTimeout(function () {
          section(btn);
          if (menu.matches(":popover-open")) { menu.style.left = menu.style.top = ""; menu.style.positionArea = ""; menu.hidePopover(); }
          menu.showPopover({ source: btn });
        }, 150);
      });
      btn.addEventListener("pointerleave", function (e) { if (hovering(e)) leave(); });
    });
    menu.addEventListener("pointerenter", function () { clearTimeout(closing); });
    menu.addEventListener("pointerleave", function (e) { if (hovering(e)) leave(); });
    function leave() {
      clearTimeout(opening);
      closing = setTimeout(function () {
        if (menu.matches(":popover-open") && !menu.contains(document.activeElement)) menu.hidePopover();
      }, 300);
    }
    menu.addEventListener("toggle", function (e) {
      if (e.newState === "open" && from && document.body.classList.contains("nav-hidden")) place(from);
      if (e.newState === "closed") {
        menu.style.left = menu.style.top = ""; menu.style.positionArea = "";
        menu.classList.remove("one-section");
        menu.querySelectorAll(".navgroup > summary").forEach(function (s) { s.removeAttribute("tabindex"); });
        document.querySelectorAll(".railitem.open").forEach(function (o) { o.classList.remove("open"); });
      }
    });
  }

  // Plain tooltips, as Material draws them: a control's title shown after
  // a moment of pointing, or at once on keyboard focus, below it (above
  // when there is no room), gone on leaving or Escape. Taken from the
  // title so the browser's own does not appear as well; screen readers
  // already hear each control's name, so the tooltip is hidden from them.
  var tooltip = null, tipping;
  function tipShow(el) {
    if (!tooltip) {
      tooltip = document.createElement("div");
      tooltip.className = "tooltip";
      tooltip.setAttribute("popover", "manual");
      tooltip.setAttribute("aria-hidden", "true");
      document.body.appendChild(tooltip);
    }
    if (!tooltip.showPopover) return;
    tooltip.textContent = el.dataset.tip;
    // A tooltip is never worth an error: one the browser will not show
    // now (another popover opening or closing) is simply not shown.
    if (!tooltip.matches(":popover-open")) {
      try { tooltip.showPopover(); } catch (e) { return; }
    }
    var r = el.getBoundingClientRect(), t = tooltip.getBoundingClientRect();
    var left = Math.max(8, Math.min(r.left + r.width / 2 - t.width / 2, innerWidth - t.width - 8));
    var top = r.bottom + 4;
    if (top + t.height > innerHeight - 8) top = r.top - t.height - 4;
    tooltip.style.left = left + "px";
    tooltip.style.top = top + "px";
  }
  function tipHide() {
    clearTimeout(tipping);
    if (tooltip && tooltip.matches(":popover-open")) tooltip.hidePopover();
  }
  // Signing out a session nobody is using (session.idle). The server
  // decides; the page tells it somebody is here — a key, a click, a
  // scroll — at most every half minute, warns a minute before the end so
  // a person who is reading can stay, and afterwards offers to sign in
  // again with their passkey without leaving the page, so nothing on it
  // is lost. Only the person the page was theirs carries on with it.
  (function () {
    var meta = document.querySelector('meta[name="quilzo-idle"]');
    var idle = meta ? parseInt(meta.content, 10) * 1000 : 0;
    if (!(idle > 0)) return;
    var whoMeta = document.querySelector('meta[name="quilzo-who"]');
    var who = whoMeta ? whoMeta.content : "";
    var told = Date.now(), used = told, warning = null, ended = false;
    function close() {
      if (warning) { warning.close(); warning.remove(); warning = null; }
    }
    function tell() {
      if (ended) return;
      told = Date.now();
      fetch("/session/alive", { method: "POST", credentials: "same-origin", cache: "no-store" })
        .then(function (r) { if (r.status === 401) signedOut(); }, function () {});
      close();
    }
    function bytes(s) {
      s = s.replace(/-/g, "+").replace(/_/g, "/");
      while (s.length % 4) { s += "="; }
      var raw = atob(s), out = new Uint8Array(raw.length);
      for (var i = 0; i < raw.length; i++) { out[i] = raw.charCodeAt(i); }
      return out;
    }
    function text(buffer) {
      var b = new Uint8Array(buffer), s = "";
      for (var i = 0; i < b.length; i++) { s += String.fromCharCode(b[i]); }
      return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
    }
    function post(url, body) {
      return fetch(url, { method: "POST", credentials: "same-origin", cache: "no-store",
        headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) })
        .then(function (r) {
          return r.json().then(function (d) {
            if (!r.ok) { throw new Error(d.error || d.detail || "that did not work"); }
            return d;
          });
        });
    }
    // The session has ended: say so, and offer the passkey, in place.
    function signedOut() {
      if (ended) return;
      ended = true;
      close();
      warning = document.createElement("dialog");
      warning.className = "idle-warn";
      warning.setAttribute("aria-labelledby", "idle-warn-title");
      var h = document.createElement("h2");
      h.id = "idle-warn-title";
      h.textContent = "Signed out";
      var p = document.createElement("p");
      p.textContent = "Nobody used the admin for " + Math.round(idle / 60000) + " minutes, so you were signed out, " +
        "as your organisation requires. Sign in again with your passkey to carry on here: nothing on this page is lost.";
      var said = document.createElement("p");
      said.setAttribute("role", "status");
      var again = document.createElement("button");
      again.type = "button";
      again.textContent = "Use my passkey";
      var other = document.createElement("a");
      other.href = "/signin?e=idle";
      other.className = "btn-text";
      other.textContent = "Sign in another way";
      again.addEventListener("click", function () {
        again.disabled = true;
        said.textContent = "Waiting for your device…";
        var challenge = null;
        post("/signin/passkey/challenge").then(function (start) {
          challenge = start.challenge;
          return navigator.credentials.get({ publicKey: { challenge: bytes(start.challenge),
            rpId: start.rpId, userVerification: "required", timeout: 120000 } });
        }).then(function (c) {
          if (!c) { throw new Error("no passkey was offered"); }
          return post("/signin/passkey/verify", { id: c.id, challenge: challenge, expect: who,
            clientDataJSON: text(c.response.clientDataJSON),
            authenticatorData: text(c.response.authenticatorData),
            signature: text(c.response.signature) });
        }).then(function (done) {
          // A sign-in held back for its person to confirm goes there.
          if (done.next && done.next.indexOf("/signin/verify") === 0) { location.href = done.next; return; }
          ended = false;
          told = used = Date.now();
          if (!done.notice) { close(); return; }
          said.textContent = done.notice;
          again.textContent = "Carry on";
          again.disabled = false;
          again.onclick = close;
          other.remove();
        }).catch(function (err) {
          again.disabled = false;
          said.textContent = err && err.message ? err.message : "that did not work";
        });
      });
      // Not dismissed by Escape: behind it is a page that can no longer
      // save, and the two ways out are the ones offered.
      warning.addEventListener("cancel", function (e) { e.preventDefault(); });
      warning.append(h, p, said);
      if (window.PublicKeyCredential) { warning.append(again); }
      warning.append(other);
      document.body.append(warning);
      warning.showModal();
      (window.PublicKeyCredential ? again : other).focus();
    }
    function use() {
      used = Date.now();
      if (used - told > 30000) tell();
    }
    ["keydown", "pointerdown", "wheel", "touchstart", "input"].forEach(function (ev) {
      document.addEventListener(ev, use, { passive: true, capture: true });
    });
    function warn() {
      warning = document.createElement("dialog");
      warning.className = "idle-warn";
      warning.setAttribute("aria-labelledby", "idle-warn-title");
      var h = document.createElement("h2");
      h.id = "idle-warn-title";
      h.textContent = "Still there?";
      var p = document.createElement("p");
      p.textContent = "Nobody has used the admin for a while, so in a minute you will be signed out, as your organisation requires.";
      var stay = document.createElement("button");
      stay.type = "button";
      stay.textContent = "Stay signed in";
      stay.addEventListener("click", tell);
      warning.append(h, p, stay);
      document.body.append(warning);
      warning.showModal();
      stay.focus();
    }
    setInterval(function () {
      if (ended) return;
      var now = Date.now(), left = idle - (now - told);
      // Use the throttle held back is told before it could matter.
      if (used > told && (now - told > 30000 || left <= 60000)) { tell(); return; }
      // Past the end, and a moment more, the server signs the session out
      // on the next request, which this makes, and the page offers to
      // sign in again where it is.
      if (left <= -2000) {
        fetch("/session/alive", { method: "POST", credentials: "same-origin", cache: "no-store" })
          .then(function (r) { if (r.status === 401) { signedOut(); } else { told = Date.now(); } },
            function () {});
        return;
      }
      if (left <= 60000 && !warning) warn();
    }, 5000);
  })();

  // Copy buttons: hidden until the clipboard can be written (it needs a
  // secure context), so without it the text is still there to select.
  document.querySelectorAll("button[data-copy]").forEach(function (btn) {
    var src = document.getElementById(btn.getAttribute("data-copy"));
    var said = document.getElementById(btn.getAttribute("data-copied") || "");
    if (!src || !navigator.clipboard || !window.isSecureContext) return;
    btn.hidden = false;
    btn.addEventListener("click", function () {
      navigator.clipboard.writeText(src.value || src.textContent).then(function () {
        if (said) said.textContent = "Copied.";
      }, function () {
        if (said) said.textContent = "Could not copy; select the text instead.";
      });
    });
  });

  // An identifier too long for its column, and a status too long for the
  // screen, end in an ellipsis (style.css, "no word broken in two"). The
  // whole of it is shown on pointing, and on focus, so it can be read
  // without being selected.
  var clipped = "td code, th code, .tag, .pill, .chip, .chip-small, .wf-band, .wf-word, .wf-tag, .wf-task";
  function dress(part) {
    part.querySelectorAll(clipped).forEach(function (c) {
      if (c.scrollWidth > c.clientWidth + 1 && !c.title) {
        c.title = c.textContent;
        c.tabIndex = 0;
      }
    });

    // A frame's title is its name, for whoever hears the screen. Taken for a
    // hint it was drawn over the page somebody was working on, and the frame
    // was left with no name.
    part.querySelectorAll("iframe[title]").forEach(function (f) {
      f.setAttribute("aria-label", f.title);
      f.removeAttribute("title");
    });

    part.querySelectorAll("header.bar [title], .iconbutton[title], .rowmenu-open[title], svg [data-tip], [tabindex][title]").forEach(function (el) {
      if (el.hasAttribute("title")) {
        el.dataset.tip = el.getAttribute("title");
        el.removeAttribute("title");
      }
      el.addEventListener("pointerenter", function (e) {
        if (e.pointerType !== "mouse") return;
        clearTimeout(tipping);
        tipping = setTimeout(function () { tipShow(el); }, 500);
      });
      el.addEventListener("pointerleave", tipHide);
      // Once the focus has settled, not while it moves. Escape on a menu
      // gives focus back to its button while the browser is still closing
      // the menu, and showing the tooltip then threw ("Invalid to show a
      // popover during another show operation") and showed nothing.
      el.addEventListener("focus", function () {
        clearTimeout(tipping);
        tipping = setTimeout(function () {
          if (document.activeElement === el && el.matches(":focus-visible")) tipShow(el);
        }, 0);
      });
      el.addEventListener("blur", tipHide);
      el.addEventListener("click", tipHide);
    });

    // Tables that become cards on a phone (style.css, table.stacks): each
    // cell is labelled with its column's heading, spans included, so a
    // value never appears without the name of what it is. A cell across
    // several columns has no one heading and is given none. A table can opt
    // out with data-nostack; one with fewer than four columns needs no help.
    part.querySelectorAll(".table-wrap table").forEach(function (t) {
      if (t.hasAttribute("data-nostack") || !t.tHead) return;
      var row = t.tHead.rows[t.tHead.rows.length - 1];
      if (!row || row.cells.length < 4) return;
      var names = [];
      Array.prototype.forEach.call(row.cells, function (c) {
        var name = c.textContent.trim();
        for (var i = 0; i < (c.colSpan || 1); i++) names.push(name);
      });
      Array.prototype.forEach.call(t.tBodies, function (body) {
        Array.prototype.forEach.call(body.rows, function (tr) {
          var at = 0;
          Array.prototype.forEach.call(tr.cells, function (cell) {
            var name = names[at] || "";
            if (name && cell.tagName === "TD" && cell.colSpan === 1 && !cell.hasAttribute("data-label")) cell.setAttribute("data-label", name);
            at += cell.colSpan || 1;
          });
        });
      });
      t.classList.add("stacks");
    });
  }
  dress(document);
  document.addEventListener("keydown", function (e) { if (e.key === "Escape") tipHide(); });

  // The current screen's item, in view. A menu longer than the window
  // scrolls inside itself, and a screen low in it — Automations, Sign-ins —
  // opened with its own item below the fold. Only the menu moves, never the
  // page, and only when the item is not already showing.
  var navbox = document.querySelector(".sidenav > .navgroups");
  var here = navbox && navbox.querySelector(".nav a[aria-current]");
  if (here && navbox.scrollHeight > navbox.clientHeight) {
    var nb = navbox.getBoundingClientRect(), hb = here.getBoundingClientRect();
    if (hb.bottom > nb.bottom || hb.top < nb.top) {
      navbox.scrollTop += hb.top - nb.top - (nb.height - hb.height) / 2;
    }
  }

  // The clock of this computer, where nobody has said which one yet. The
  // server cannot name it on every system, and a wrong one books everybody
  // for another time.
  var clock = document.querySelector("input[data-zone-here]");
  if (clock) { clock.defaultValue = Intl.DateTimeFormat().resolvedOptions().timeZone || clock.defaultValue; }

  // The current tab, in view, where they are too many for the window.
  var tab = document.querySelector('.tabs a[aria-current="page"]');
  if (tab) {
    var strip = tab.closest(".tabs");
    if (tab.offsetLeft + tab.offsetWidth > strip.clientWidth) {
      strip.scrollLeft = tab.offsetLeft - (strip.clientWidth - tab.offsetWidth) / 2;
    }
  }

  // A run's page taken over (agent_run.html): a click on the live picture
  // presses there, in the picture's own pixels, which are the page's; text
  // and keys are posted without leaving the page, and the picture follows.
  // Without this, text and keys are posted by the form and the page comes
  // back; only pressing a point needs it.
  document.querySelectorAll(".takeover").forEach(function (box) {
    var page = box.querySelector("img.takeover-page");
    var form = box.querySelector("form.takeover-form");
    if (!page || !form) return;
    page.setAttribute("data-live", "");
    var hint = box.querySelector("[data-takeover-hint]");
    if (hint) hint.hidden = false;
    function send(body) {
      fetch(form.action, {method: "POST", body: new URLSearchParams(body), credentials: "same-origin"})
        .then(function () {
          setTimeout(function () {
            page.src = page.src.split("?")[0] + "?t=" + Date.now();
          }, 400);
        });
    }
    page.addEventListener("click", function (e) {
      var r = page.getBoundingClientRect();
      if (!r.width || !r.height || !page.naturalWidth) return;
      var b = new FormData(form);
      b.delete("text");
      b.set("x", Math.round((e.clientX - r.left) / r.width * page.naturalWidth));
      b.set("y", Math.round((e.clientY - r.top) / r.height * page.naturalHeight));
      send(b);
    });
    form.addEventListener("submit", function (e) {
      e.preventDefault();
      var b = new FormData(form);
      if (e.submitter && e.submitter.name) b.set(e.submitter.name, e.submitter.value);
      send(b);
      var t = form.querySelector('input[name="text"]');
      if (t) t.value = "";
    });
  });

  // The editor's live preview: a moment after typing stops, the form is
  // posted into the preview frame by its own "Show in the preview" button,
  // which renders what was typed and saves nothing. Without the script the
  // button does the same when pressed; this only presses it.
  document.querySelectorAll("form[data-live-preview]").forEach(function (form) {
    var button = form.querySelector("[data-preview-now]");
    if (!button || typeof form.requestSubmit !== "function") return;
    var timer = 0;
    var later = function () {
      clearTimeout(timer);
      timer = setTimeout(function () { form.requestSubmit(button); }, 700);
    };
    form.addEventListener("input", later);
    form.addEventListener("change", later);
  });

  // What is typed and not saved is kept for this tab (sessionStorage, gone
  // when the tab closes), so a reload or a slip of a link does not lose it:
  // the page offers it back. Leaving with something unsaved asks first.
  // Saving lets it go; showing it in the preview does not.
  document.querySelectorAll("form[data-live-preview]").forEach(function (form) {
    var base = form.querySelector('input[name="__base"]');
    var key = "quilzo-unsaved:" + location.pathname + ":" + (base ? base.value : "");
    var dirty = false;
    var snapshot = function () {
      var d = {};
      new FormData(form).forEach(function (v, k) {
        if (k.indexOf("__") !== 0 || k === "__form" || k === "__message") d[k] = String(v);
      });
      return d;
    };
    var keep = function () {
      dirty = true;
      try { sessionStorage.setItem(key, JSON.stringify(snapshot())); } catch (e) { /* full, or refused */ }
    };
    form.addEventListener("input", keep);
    form.addEventListener("change", keep);
    form.addEventListener("submit", function (e) {
      if (e.submitter && e.submitter.hasAttribute("data-preview-now")) return;
      dirty = false;
      try { sessionStorage.removeItem(key); } catch (err) { /* nothing kept */ }
    });
    window.addEventListener("beforeunload", function (e) {
      if (dirty) { e.preventDefault(); e.returnValue = ""; }
    });
    var saved = null;
    try { saved = JSON.parse(sessionStorage.getItem(key) || "null"); } catch (e) { saved = null; }
    if (!saved) return;
    var now = snapshot();
    var differs = Object.keys(saved).some(function (k) { return saved[k] !== now[k]; });
    if (!differs) return;
    var note = document.createElement("div");
    note.className = "notice warn";
    note.setAttribute("role", "status");
    var p = document.createElement("p");
    p.textContent = "You typed changes here earlier that were not saved. ";
    var put = document.createElement("button");
    put.type = "button";
    put.className = "btn tonal";
    put.textContent = "Put them back";
    var drop = document.createElement("button");
    drop.type = "button";
    drop.className = "btn-text";
    drop.textContent = "Let them go";
    p.appendChild(put);
    p.appendChild(drop);
    note.appendChild(p);
    form.parentNode.insertBefore(note, form);
    put.addEventListener("click", function () {
      Array.prototype.forEach.call(form.elements, function (el) {
        if (!el.name || !(el.name in saved) && el.type !== "checkbox") return;
        if (el.type === "checkbox") el.checked = el.name in saved && saved[el.name] === el.value;
        else if (el.type === "radio") el.checked = saved[el.name] === el.value;
        else el.value = saved[el.name];
      });
      note.remove();
      dirty = true;
      var b = form.querySelector("[data-preview-now]");
      if (b && typeof form.requestSubmit === "function") form.requestSubmit(b);
    });
    drop.addEventListener("click", function () {
      try { sessionStorage.removeItem(key); } catch (e) { /* nothing kept */ }
      note.remove();
    });
  });

  // A long form whose every button saves what was typed: leaving it by any
  // other way asks first.
  document.querySelectorAll("form[data-unsaved]").forEach(function (form) {
    // One that was refused comes back with what was typed in it.
    var dirty = form.getAttribute("data-unsaved") === "yes";
    form.addEventListener("input", function () { dirty = true; });
    form.addEventListener("submit", function () { dirty = false; });
    window.addEventListener("beforeunload", function (e) {
      if (dirty) { e.preventDefault(); e.returnValue = ""; }
    });
  });

  // Connecting a model: once there is a key, the provider's own list of
  // what it may use fills the choice. With this off the server takes the
  // first of that list.
  document.querySelectorAll("[data-model-connect]").forEach(function (box) {
    var who = box.querySelector("[name=service]"), key = box.querySelector("[name=key]"), model = box.querySelector("[name=model]");
    var keyField = box.querySelector("[data-key]"), modelField = box.querySelector("[data-model]"), said = box.querySelector("[data-said]");
    var asking = 0, asked = "";

    function chosen() { return who.options[who.selectedIndex]; }
    function here() { return chosen().hasAttribute("data-here"); }

    // Where what is written goes, as the provider itself says.
    function goes() {
      if (here()) return "Nothing you write leaves this computer.";
      var where = chosen().getAttribute("data-where"), trains = chosen().getAttribute("data-trains");
      return where ? "Processed in: " + where + ". Used to train models: " + trains + "." : "";
    }

    function clear() {
      asking++;
      asked = "";
      model.replaceChildren();
      modelField.hidden = true;
      keyField.hidden = here();
      said.textContent = goes();
      said.classList.remove("bad");
    }

    function ask() {
      if (!who.value || !here() && !key.value.trim() || asked === who.value + " " + key.value) return;
      var mine = ++asking;
      asked = who.value + " " + key.value;
      said.textContent = "Asking " + chosen().text + " what it has…";
      said.classList.remove("bad");
      fetch("/models/offers", { method: "POST", credentials: "same-origin", cache: "no-store",
        body: new URLSearchParams({ service: who.value, key: key.value }) })
        .then(function (r) { if (!r.ok) throw new Error(String(r.status)); return r.json(); })
        .then(function (got) {
          if (mine !== asking) return;
          if (got.problem) {
            asked = "";
            said.textContent = got.problem;
            said.classList.add("bad");
            return;
          }
          model.replaceChildren.apply(model, got.models.map(function (m) {
            return new Option(m.name ? m.name + " (" + m.id + ")" : m.id, m.id);
          }));
          modelField.hidden = false;
          said.textContent = goes();
        }).catch(function () {
          if (mine !== asking) return;
          asked = "";
          said.textContent = goes();
        });
    }

    who.addEventListener("change", function () { clear(); if (here() || key.value) ask(); });
    key.addEventListener("change", ask);
    key.addEventListener("paste", function () { setTimeout(ask, 0); });
    if (!model.options.length) clear();
  });

  // The assistant: a conversation beside the draft it changes. The server
  // answers every request with the turns as HTML, the same as the page has
  // without the script; nothing is put together here.
  document.querySelectorAll("[data-talk]").forEach(function (talk) {
    var home = talk.getAttribute("data-talk");
    var log = talk.querySelector(".talk-turns");
    var say = talk.querySelector("form[data-say]");
    var stop = talk.querySelector("form[data-stop]");
    var send = say.querySelector("[data-send]");
    var box = say.querySelector("textarea");
    var pageField = say.querySelector("[data-page]");
    var marksField = say.querySelector("[data-marks]");
    var pointed = say.querySelector("[data-pointed]");
    var only = say.querySelector("[data-only]");
    var pick = talk.querySelector("[data-page-pick]");
    var holder = talk.querySelector("[data-frame]");
    var pointButton = talk.querySelector("[data-point]");
    var frame = holder.querySelector("iframe");
    var marks = [], pointing = false, lit = null, asking = 0, coming = null, drag = null;

    function turns() { return log.querySelector(".turns"); }
    function busy() { return turns().hasAttribute("data-busy"); }
    function address(page) { return "/preview/" + page.split("/").map(encodeURIComponent).join("/") + "?plain=1&points=1"; }

    // What each turn has made of the draft, so the page beside is drawn
    // again when that changes and not otherwise.
    function made() {
      var all = {};
      log.querySelectorAll("[data-made]").forEach(function (t) { all[t.id] = t.getAttribute("data-made"); });
      return all;
    }

    function names() { return Array.prototype.map.call(pick.options, function (o) { return o.value; }); }

    // The pages there are now, after a change that may have added or taken
    // away some. Returns the ones that were not there before.
    function pages() {
      var list = log.querySelector("[data-pages]"), had = names(), at = pick.value;
      if (!list) return [];
      var said = {}, now = Array.prototype.map.call(list.children, function (li) { said[li.textContent] = li.title; return li.textContent; });
      if (now.join("\n") !== had.join("\n")) {
        pick.replaceChildren.apply(pick, now.map(function (n) { return new Option(said[n] || n, n); }));
        pick.value = now.indexOf(at) >= 0 ? at : now.indexOf("index") >= 0 ? "index" : now[0] || "";
      }
      return now.filter(function (n) { return had.indexOf(n) < 0; });
    }

    // The page is drawn out of sight and then takes the old one's place, at
    // the same scroll when it is the same page.
    function show(page) {
      if (!page) return;
      var next = document.createElement("iframe"), old = frame;
      next.className = "coming";
      next.title = "The draft of " + page;
      next.src = address(page);
      if (coming) coming.remove();
      coming = next;
      next.addEventListener("load", function () {
        if (coming !== next) return;
        coming = null;
        var top = old && pageField.value === page ? old.contentWindow.scrollY : 0;
        next.contentWindow.scrollTo({ top: top, behavior: "instant" });
        holder.querySelectorAll(":scope > :not(.coming)").forEach(function (was) { was.remove(); });
        next.className = "";
        frame = next;
        pageField.value = page;
        pick.value = page;
        next.addEventListener("load", framed);
        framed();
      }, { once: true });
      holder.appendChild(next);
    }

    function put(html) {
      var had = made(), open = {}, was = busy();
      log.querySelectorAll("details[open]").forEach(function (d) {
        var t = d.closest(".turn");
        if (t) open[t.id + d.className] = true;
      });
      var low = log.scrollHeight - log.scrollTop - log.clientHeight < 120;
      var next = new DOMParser().parseFromString(html, "text/html").querySelector(".turns");
      if (!next) return;
      log.replaceChildren(document.adoptNode(next));
      log.querySelectorAll("details").forEach(function (d) {
        var t = d.closest(".turn");
        if (t && open[t.id + d.className]) d.open = true;
      });
      if (low) log.scrollTop = log.scrollHeight;
      if (low && log.lastElementChild.lastElementChild) log.lastElementChild.lastElementChild.scrollIntoView({ block: "nearest" });
      stop.hidden = !busy();
      if (was && !busy()) document.dispatchEvent(new CustomEvent("quilzo:told", { detail: log.querySelector(".turn:last-child .bad") ? "look" : "done" }));
      else if (!was && busy()) document.dispatchEvent(new CustomEvent("quilzo:told", { detail: "work" }));
      var fresh = pages(), is = made(), at = "";
      Object.keys(is).forEach(function (id) { if (is[id] !== (had[id] || "")) at = id; });
      if (!at) return;
      var on = document.getElementById(at).getAttribute("data-shows");
      show(names().indexOf(on) >= 0 ? on : fresh.indexOf("index") >= 0 ? "index" : fresh[0] || pick.value);
    }

    // Asked with the version on the page, the server answers when there is
    // another; a request that fails is tried again, less and less often.
    function follow(tries) {
      if (!busy()) return;
      var mine = ++asking;
      fetch(home + "/turns?has=" + encodeURIComponent(turns().getAttribute("data-version")), { headers: { "X-Quilzo-Turns": "1" } })
        .then(function (r) { if (!r.ok) throw new Error(String(r.status)); return r.text(); })
        .then(function (html) { if (mine === asking) { put(html); follow(0); } })
        .catch(function () {
          if (mine !== asking) return;
          if (tries > 6) { location.reload(); return; }
          setTimeout(function () { follow(tries + 1); }, 500 * Math.pow(2, tries));
        });
    }

    // A stroke at the start names a skill: the ones that fit what is typed
    // after it are offered above the box, and a press writes the name in.
    var picks = say.querySelector("[data-picks]");
    function offer() {
      var typed = /^\s*\/([a-z0-9-]*)$/i.exec(box.value), any = false;
      picks.querySelectorAll("[data-skill]").forEach(function (b) {
        b.hidden = !typed || b.getAttribute("data-skill").indexOf(typed[1].toLowerCase()) < 0;
        any = any || !b.hidden;
      });
      picks.hidden = !any;
    }
    if (picks) {
      box.addEventListener("input", offer);
      picks.addEventListener("click", function (e) {
        var b = e.target.closest("[data-skill]");
        if (!b) return;
        box.value = "/" + b.getAttribute("data-skill") + " ";
        offer();
        box.focus();
      });
    }

    function post(form, button) {
      var body = new FormData(form);
      if (button && button.name) body.set(button.name, button.value);
      if (form.enctype !== "multipart/form-data") body = new URLSearchParams(body);
      asking++;
      return fetch(home, { method: "POST", body: body, headers: { "X-Quilzo-Turns": "1" } }).then(function (r) {
        if (!r.ok) throw new Error(String(r.status));
        return r.text().then(function (html) {
          put(html);
          follow(0);
          return r.headers.get("X-Quilzo-Refused") !== "1";
        });
      });
    }

    talk.addEventListener("submit", function (e) {
      var form = e.target, button = e.submitter;
      if (form !== say && form !== stop && !log.contains(form) || form.hasAttribute("data-leaves") || form.hasAttribute("data-ceremony")) return;
      e.preventDefault();
      // What is sent while an answer is coming is added to it. What was
      // pointed at stays, for the next thing asked.
      var added = busy();
      if (form === say) marksField.value = marks.length && !added ? JSON.stringify(marks) : "";
      if (button) button.disabled = true;
      post(form, button).then(function (ok) {
        if (form === say && ok) {
          box.value = "";
          say.querySelectorAll(".talk-design input").forEach(function (f) { f.value = ""; });
          if (!added) clearMarks();
          log.scrollTop = log.scrollHeight;
          box.focus();
        }
      }).catch(function () {
        // The ordinary way, which says what went wrong on a page of its own.
        var hidden = document.createElement("input");
        hidden.type = "hidden";
        if (button && button.name) { hidden.name = button.name; hidden.value = button.value; form.appendChild(hidden); }
        form.submit();
      }).then(function () { if (button) button.disabled = false; });
    });

    // Enter sends and Shift with Enter starts a line, and an Enter that ends
    // a word being composed is neither.
    box.addEventListener("keydown", function (e) {
      if (e.key !== "Enter" || e.shiftKey || e.isComposing || e.keyCode === 229) return;
      e.preventDefault();
      if (box.value.trim() && !send.disabled) say.requestSubmit(send);
    });

    pick.addEventListener("change", function () { show(pick.value); });

    // Back from connecting what was asked for: what was asked goes on, as a
    // press of Carry on would have it. Once: that turn is no longer the last.
    var carry = log.querySelector("form[data-carry]");
    if (carry && !busy()) carry.requestSubmit(carry.querySelector("button"));

    var widths = talk.querySelector("[data-widths]");
    widths.hidden = false;
    widths.addEventListener("click", function (e) {
      var b = e.target.closest("[data-width]");
      if (!b) return;
      widths.querySelectorAll("[data-width]").forEach(function (o) { o.setAttribute("aria-pressed", String(o === b)); });
      holder.setAttribute("data-at", b.getAttribute("data-width"));
    });

    // Pointing. The draft is a page of this site, so what is under the
    // pointer can be read; the server is told where it was and the words
    // there, and looks up for itself what that is.
    var kinds = { A: "link", BUTTON: "button", IMG: "picture", PICTURE: "picture", SVG: "picture", VIDEO: "video",
      UL: "list", OL: "list", LI: "list", FORM: "form", INPUT: "field", SELECT: "field", TEXTAREA: "field", LABEL: "field",
      TABLE: "table", TD: "table", TH: "table", NAV: "menu", SECTION: "section", P: "text", SPAN: "text",
      H1: "heading", H2: "heading", H3: "heading", H4: "heading", H5: "heading", H6: "heading" };

    // The section a thing on the page was drawn by, 0 for none: the last
    // mark before it whose end is after it.
    function sectionOf(node) {
      var doc = node.ownerDocument, at = 0, c;
      var walk = doc.createTreeWalker(doc.body, NodeFilter.SHOW_COMMENT);
      while ((c = walk.nextNode())) {
        if (!(c.compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING)) break;
        var m = /^qz-section (\d+)$/.exec(c.data);
        if (m) at = Number(m[1]);
        else if (c.data === "/qz-section") at = 0;
      }
      return at;
    }

    function unlight() {
      if (lit) { lit.style.outline = lit.qzOutline || ""; lit = null; }
    }

    function clearMarks() {
      marks = [];
      marksField.value = "";
      only.querySelector("input").checked = false;
      drawMarks();
    }

    function drawMarks() {
      pointed.textContent = "";
      marks.forEach(function (m, i) {
        var chip = document.createElement("button");
        chip.type = "button";
        chip.className = "chip";
        chip.textContent = (m.quote ? "“" + m.quote.slice(0, 40) + (m.quote.length > 40 ? "…" : "") + "”" : m.what || "this place");
        chip.setAttribute("aria-label", "Remove what you pointed at: " + chip.textContent);
        chip.addEventListener("click", function () { marks.splice(i, 1); drawMarks(); });
        pointed.appendChild(chip);
      });
      pointed.hidden = only.hidden = !marks.length;
    }

    function setPointing(on) {
      if (drag && drag.el) drag.el.remove();
      drag = null;
      pointing = on;
      pointButton.setAttribute("aria-pressed", String(on));
      holder.toggleAttribute("data-pointing", on);
      if (!on) unlight();
      try { frame.contentDocument.documentElement.style.cursor = on ? "crosshair" : ""; } catch (e) { /* not drawn yet */ }
    }

    function wordsOf(el) {
      return (el.innerText || el.alt || el.getAttribute("aria-label") || el.value || "").replace(/\s+/g, " ").trim();
    }

    function mark(at, what, words) {
      if (marks.length < 8) marks.push({ page: pageField.value, at: at, what: what, quote: words.slice(0, 240) });
    }

    function marked() {
      drawMarks();
      setPointing(false);
      box.focus();
    }

    function markAt(el) {
      mark(sectionOf(el), kinds[el.tagName.toUpperCase()] || "section", wordsOf(el));
      marked();
    }

    // A box drawn round several things marks them together, once for each
    // section it is over.
    function markIn(doc, r) {
      var by = {}, order = [], took = [];
      doc.body.querySelectorAll("h1,h2,h3,h4,h5,h6,p,a,button,img,li,td,th,label,input,select,textarea,blockquote,figcaption").forEach(function (el) {
        var q = el.getBoundingClientRect(), x = q.left + q.width / 2, y = q.top + q.height / 2;
        if (!q.width || x < r.left || x > r.right || y < r.top || y > r.bottom) return;
        if (took.some(function (t) { return t.contains(el); })) return;
        took.push(el);
        var at = sectionOf(el);
        if (!by[at]) { by[at] = []; order.push(at); }
        by[at].push(wordsOf(el));
      });
      order.forEach(function (at) { mark(at, "area", by[at].filter(Boolean).join(" / ")); });
      if (order.length) marked();
    }

    function rect(d) {
      return { left: Math.min(d.x, d.x2), right: Math.max(d.x, d.x2), top: Math.min(d.y, d.y2), bottom: Math.max(d.y, d.y2) };
    }

    // Every page the frame shows: which one it is, and what pointing does.
    function framed() {
      var doc, at;
      try { doc = frame.contentDocument; at = frame.contentWindow.location; } catch (e) { return; }
      if (!doc || at.pathname.indexOf("/preview/") !== 0) return;
      var page = decodeURIComponent(at.pathname.slice("/preview/".length));
      if (page && names().indexOf(page) >= 0) {
        pick.value = page;
        pageField.value = page;
      }
      // A link followed inside the page loses the part of the address that
      // makes it this preview.
      if (at.search.indexOf("points=1") < 0 && page) { show(page); return; }
      setPointing(pointing);
      doc.addEventListener("mouseover", function (e) {
        if (!pointing || drag || !e.target.style) return;
        unlight();
        lit = e.target;
        lit.qzOutline = lit.style.outline;
        lit.style.outline = "3px solid #0b57d0";
      });
      doc.addEventListener("mousedown", function (e) {
        if (!pointing || e.button) return;
        e.preventDefault();
        drag = { x: e.clientX, y: e.clientY, x2: e.clientX, y2: e.clientY, el: null };
      }, true);
      doc.addEventListener("mousemove", function (e) {
        if (!drag) return;
        if (!e.buttons) {
          // Let go outside the page, which it was never told.
          if (drag.el) drag.el.remove();
          drag = null;
          return;
        }
        drag.x2 = e.clientX;
        drag.y2 = e.clientY;
        if (!drag.el && Math.abs(drag.x2 - drag.x) + Math.abs(drag.y2 - drag.y) > 12) {
          unlight();
          drag.el = doc.createElement("div");
          Object.assign(drag.el.style, { position: "fixed", zIndex: "2147483647", pointerEvents: "none",
            border: "3px solid #0b57d0", borderRadius: "8px", background: "rgba(11, 87, 208, .12)" });
          doc.body.appendChild(drag.el);
        }
        if (drag.el) {
          var r = rect(drag);
          Object.assign(drag.el.style, { left: r.left + "px", top: r.top + "px", width: r.right - r.left + "px", height: r.bottom - r.top + "px" });
        }
      }, true);
      doc.addEventListener("click", function (e) {
        var was = drag;
        drag = null;
        if (!pointing) return;
        e.preventDefault();
        e.stopPropagation();
        unlight();
        if (was && was.el) {
          was.el.remove();
          markIn(doc, rect(was));
        } else {
          markAt(e.target);
        }
      }, true);
      doc.addEventListener("keydown", function (e) {
        if (!pointing) return;
        if (e.key === "Escape") { setPointing(false); pointButton.focus(); }
        if (e.key === "Enter" && doc.activeElement && doc.activeElement !== doc.body) {
          e.preventDefault();
          markAt(doc.activeElement);
        }
      }, true);
    }
    pointButton.hidden = false;
    pointButton.addEventListener("click", function () { if (frame) setPointing(!pointing); });
    talk.addEventListener("keydown", function (e) { if (e.key === "Escape" && pointing) setPointing(false); });
    if (frame) {
      frame.addEventListener("load", framed);
      if (frame.contentDocument && frame.contentDocument.readyState === "complete") framed();
    }

    log.scrollTop = log.scrollHeight;
    follow(0);
  });

  // A route's form shows the fields its provider takes: a cloud's
  // parameters, and a role for one that signs with AWS. Without the
  // script every field shows, each saying which providers take it.
  document.querySelectorAll("select[name=provider]").forEach(function (sel) {
    var form = sel.form;
    if (!form) return;
    var fields = form.querySelectorAll("[data-param-for]");
    var show = function () {
      var opt = sel.options[sel.selectedIndex];
      var id = sel.value, cloud = opt ? opt.getAttribute("data-cloud") : "";
      var hints = {};
      (opt && opt.getAttribute("data-hints") || "").split("|").forEach(function (kv) {
        var i = kv.indexOf("=");
        if (i > 0) hints[kv.slice(0, i)] = kv.slice(i + 1);
      });
      fields.forEach(function (f) {
        var takes = f.getAttribute("data-param-for").split(" ");
        f.hidden = !(id && (takes.indexOf(id) >= 0 || (takes.indexOf("aws-identity") >= 0 && cloud === "aws")));
        var input = f.querySelector("input"), help = f.querySelector("[data-param-help]");
        var name = input && input.name.indexOf("param_") === 0 ? input.name.slice(6) : "";
        if (name && hints[name]) {
          input.placeholder = hints[name] +
            ((cloud === "aws" && name === "region") || (cloud === "google" && name === "project") ?
              " (empty is this machine's own)" : "");
        }
        if (help) help.hidden = true;
      });
    };
    sel.addEventListener("change", show);
    show();
  });

  // What a screen is about, as it changes (live.go). The page carries the
  // address of a stream that says "changed"; it then asks for itself again
  // and puts in the parts marked data-fresh that differ. Everything shown is
  // what the screen's own address answers, through every check it makes.
  //
  // Two things it never does. What somebody typed, ticked, opened or
  // selected is not taken from them: that part waits until they have let go
  // of it, and says that there is something newer. And nothing moves under
  // a hand: a part with something to press waits while the pointer is on it,
  // a press just after a part has moved does nothing, and a part where
  // something is agreed to with a passkey changes only when asked.
  (function () {
    var meta = document.querySelector('meta[name="quilzo-live"]');
    if (!meta || !window.EventSource || !Object.keys(drawn).length) return;
    var address = meta.content, stream = null, over = false;
    var asked = 0, timer = 0, asking = false, again = false;
    var newer = {}, settling = 0, moved = 0, bar = null;
    var said = document.createElement("p");
    said.className = "visually-hidden";
    said.setAttribute("role", "status");
    document.getElementById("main").append(said);

    // Only while the page can be seen: a browser allows a site six
    // connections at once, and one held by every tab left the seventh
    // waiting for ever.
    function listen() {
      if (stream || over || document.hidden) return;
      stream = new EventSource(address);
      stream.addEventListener("changed", soon);
      stream.addEventListener("error", function () {
        if (!stream || stream.readyState !== EventSource.CLOSED) return;
        // Refused: the page asks for itself now and then instead.
        stream = null;
        setTimeout(function () { soon(); listen(); }, 30000);
      });
    }
    function deaf() {
      if (stream) stream.close();
      stream = null;
    }
    document.addEventListener("visibilitychange", function () { if (document.hidden) deaf(); else listen(); });
    window.addEventListener("pagehide", deaf);
    window.addEventListener("pageshow", listen);

    // The address of this screen, without the message it was opened with.
    function plain() {
      var at = new URL(location.href);
      ["m", "e", "fs"].forEach(function (p) { at.searchParams.delete(p); });
      at.hash = "";
      return at.href;
    }
    function soon() {
      if (timer || over || document.hidden) return;
      timer = setTimeout(ask, Math.max(0, asked + 2000 - Date.now()));
    }
    function ask() {
      timer = 0;
      if (asking) { again = true; return; }
      asking = true;
      asked = Date.now();
      fetch(plain(), { headers: { "X-Quilzo-Live": "1" }, credentials: "same-origin", cache: "no-store", redirect: "manual" })
        .then(function (r) {
          // Signed out, or not theirs to see any more: left as it is, for
          // the next thing they press to say so.
          if (r.type === "opaqueredirect" || (r.status >= 400 && r.status < 500 && r.status !== 429)) { over = true; deaf(); return ""; }
          if (!r.ok) throw new Error(String(r.status));
          return r.text();
        })
        .then(function (html) {
          asking = false;
          if (html) put(new DOMParser().parseFromString(html, "text/html"));
          if (again) { again = false; soon(); }
        })
        .catch(function () { asking = false; setTimeout(soon, 10000); });
    }

    // How long ago something was is not a change.
    function still(html) { return html.replace(/\b(just now|(an?|\d+) \w+ ago)\b/g, ""); }

    function put(page) {
      var next = page.querySelector('meta[name="quilzo-live"]');
      if (next) address = next.content;
      document.title = page.title;
      // What agrees with a passkey, and what takes a browser over, only a
      // page that is loaded can bring.
      var load = page.getElementById("approval-ceremony") && !document.getElementById("approval-ceremony");
      Object.keys(drawn).forEach(function (id) {
        var part = page.getElementById(id);
        if (!part || !document.getElementById(id)) return;
        if (still(part.innerHTML) === still(drawn[id])) { delete newer[id]; return; }
        newer[id] = { part: part, load: load || part.querySelector("script,.takeover"), since: newer[id] ? newer[id].since : Date.now() };
      });
      settle();
    }

    // A part with data-fresh-still keeps its buttons where they are when it is
    // drawn again, so a pointer that rests on it or a button that has the
    // keyboard holds nothing up, unless it is being pressed.
    function inUse(part) {
      var at = document.activeElement, chosen = window.getSelection(), still = part.hasAttribute("data-fresh-still");
      return !!(at && part.contains(at) && at.matches(still ? "input,select,textarea" : "input,select,textarea,button") ||
        part.querySelector(":popover-open,[aria-busy=true]") ||
        part.querySelector(still ? "button:active" : "form,button") && part.matches(":hover") ||
        chosen && !chosen.isCollapsed && part.contains(chosen.anchorNode) || typed(part));
    }
    function typed(part) {
      return Array.prototype.some.call(part.querySelectorAll("input,textarea"), function (f) {
        return f.checked !== f.defaultChecked || f.type !== "file" && f.value !== f.defaultValue || f.type === "file" && f.files.length;
      });
    }
    function settle() {
      clearTimeout(settling);
      var left = false, wanted = false;
      Object.keys(newer).forEach(function (id) {
        var now = document.getElementById(id), n = newer[id];
        var agrees = now.querySelector("form[data-ceremony]");
        if (!agrees && !inUse(now)) {
          if (!n.load) { swap(now, n.part); return; }
          if (!typed(document)) { location.replace(plain()); return; }
        }
        left = true;
        if (agrees || n.load || Date.now() - n.since > 3000) wanted = true;
      });
      offer(wanted);
      if (left) settling = setTimeout(settle, 1000);
    }

    // What says there is something newer than the part that waits.
    function offer(wanted) {
      if (!wanted) { if (bar) bar.remove(); bar = null; return; }
      if (bar) return;
      bar = document.createElement("div");
      bar.className = "notice fresh-bar";
      bar.setAttribute("role", "status");
      var text = document.createElement("span"), show = document.createElement("button");
      text.textContent = "This has changed since you opened it.";
      show.type = "button";
      show.className = "btn-tonal";
      show.textContent = "Show what is new";
      show.addEventListener("click", function () {
        if (Object.keys(newer).some(function (id) { return newer[id].load || document.getElementById(id).querySelector("form[data-ceremony]"); })) {
          location.replace(plain());
          return;
        }
        Object.keys(newer).forEach(function (id) { swap(document.getElementById(id), newer[id].part); });
        offer(false);
      });
      bar.append(text, show);
      document.getElementById("main").append(bar);
    }

    // A row is known by its own name or where it leads, and something that
    // opens by the row it is in and what it is called.
    function row(r) { var a = r.querySelector("a[href]"); return r.id || (a ? a.getAttribute("href") : ""); }
    function name(d) { var r = d.closest("tr,li"), s = d.querySelector("summary"); return (r ? row(r) : "") + "|" + (s ? s.textContent.trim() : ""); }

    function swap(now, next) {
      var opened = {}, there = {}, fresh = 0;
      now.querySelectorAll("details[open]").forEach(function (d) { opened[name(d)] = true; });
      now.querySelectorAll("tr,li").forEach(function (r) { there[row(r)] = true; });
      var at = document.activeElement;
      var on = at && now.contains(at) ? at.id || at.getAttribute("href") : "";
      drawn[now.id] = next.innerHTML;
      delete newer[now.id];
      now.replaceChildren.apply(now, Array.prototype.slice.call(document.importNode(next, true).childNodes));
      moved = Date.now();
      now.querySelectorAll("details").forEach(function (d) { if (opened[name(d)]) d.open = true; });
      now.querySelectorAll("tr,li").forEach(function (r) {
        if (!row(r) || there[row(r)]) return;
        r.classList.add("is-new");
        fresh++;
      });
      if (on) {
        now.querySelectorAll("[id],a[href]").forEach(function (el) {
          if (on && (el.id === on || el.getAttribute("href") === on)) { el.focus({ preventScroll: true }); on = ""; }
        });
      }
      dress(now);
      var says = next.getAttribute("data-fresh-says") || "";
      if (says && says !== now.getAttribute("data-fresh-says")) {
        now.setAttribute("data-fresh-says", says);
        said.textContent = says;
      } else if (fresh && (says || !document.querySelector("[data-fresh-says]"))) {
        // Where another part says in words what came, a number of rows would
        // only talk over it, and count what is probably junk.
        said.textContent = fresh + " new.";
      }
    }
    document.addEventListener("click", function (e) {
      if (e.detail > 0 && Date.now() - moved < 400 && e.target.closest && e.target.closest("[data-fresh]:not([data-fresh-still])")) {
        e.preventDefault();
        e.stopPropagation();
      }
    }, true);

    // What a run's browser shows now, looked at again while it works.
    setInterval(function () {
      if (document.hidden) return;
      document.querySelectorAll("img[data-live-picture]").forEach(function (img) {
        var next = new Image();
        next.onload = function () { if (img.isConnected) img.src = next.src; };
        next.src = img.src.split("?")[0] + "?t=" + Date.now();
      });
    }, 2000);

    listen();
  })();

  // Back on the button that was pressed. A press that saves draws the screen
  // again from its top, and somebody who works by keyboard, by switch or
  // enlarged had to find their way down again for each. What happened is said
  // where they are too, when the message is out of their sight.
  (function () {
    var KEEP = "quilzo-pressed", last = null, main = document.getElementById("main");
    if (!main) return;
    // By the words that are seen: those only heard may say its place, which is
    // what the press changed.
    function named(b) {
      var c = b.cloneNode(true);
      c.querySelectorAll(".visually-hidden, .sr").forEach(function (h) { h.remove(); });
      return b.name + "=" + b.value + "|" + c.textContent.replace(/\s+/g, " ").trim().slice(0, 80);
    }
    // A form is known by what it is about: a part by its name, or, before it
    // has one, by its place, which the press moves.
    function at(form, going, placed) {
      var held = {};
      form.querySelectorAll("input[type=hidden]").forEach(function (i) { if (i.name !== "base") held[i.name] = i.value; });
      if (held.id && !placed) delete held.at; else if ("at" in held) {
        delete held.id;
        if (going) held.at = +held.at + ({ up: -1, down: 1 }[held["do"]] || 0);
      }
      return form.getAttribute("action") + "|" + Object.keys(held).sort().map(function (k) { return k + "=" + held[k]; }).join("&");
    }
    main.addEventListener("submit", function (e) {
      if (e.defaultPrevented || String(e.target.method).toLowerCase() !== "post" || !e.submitter) return;
      try { sessionStorage.setItem(KEEP, JSON.stringify({ path: location.pathname, form: at(e.target, true), name: named(e.submitter), when: Date.now() })); } catch (x) { /* Nowhere to remember it. */ }
    });
    try { last = JSON.parse(sessionStorage.getItem(KEEP)); sessionStorage.removeItem(KEEP); } catch (x) { /* Nothing remembered. */ }
    if (!last || last.path !== location.pathname || Date.now() - last.when > 30000 || location.hash || document.querySelector("[autofocus]")) return;
    var said = main.querySelector('.notice[role="alert"], .notice[role="status"]'), wrong = main.querySelector('[aria-invalid="true"]');
    if (said && said.classList.contains("bad")) {
      if (!wrong) said.tabIndex = -1;
      (wrong || said).focus();
      return;
    }
    // The same button of the same form, or the only one of its name.
    function those(f) { return Array.prototype.filter.call(f.querySelectorAll("button"), function (b) { return named(b) === last.name && b.offsetParent && !b.disabled; }); }
    var back = null;
    Array.prototype.some.call(main.querySelectorAll('form[method="post"]'), function (f) { return (at(f) === last.form || at(f, false, true) === last.form) && (back = those(f)[0]); });
    if (!back && those(main).length === 1) back = those(main)[0];
    if (!back) { if (said) { said.tabIndex = -1; said.focus(); } return; }
    back.focus({ preventScroll: true });
    back.scrollIntoView({ block: "center", behavior: "instant" });
    if (!said || said.getBoundingClientRect().bottom > 0) return;
    var snack = document.createElement("div");
    snack.className = "snack";
    snack.setAttribute("aria-hidden", "true");
    snack.textContent = said.textContent.replace(/\s+/g, " ").trim();
    document.body.append(snack);
    setTimeout(function () { snack.remove(); }, 8000);
  })();

  // What is wrong in a box that is folded away is opened, or the browser has
  // nothing to show and a press on Save does nothing.
  document.addEventListener("invalid", function (e) {
    for (var d = e.target.closest("details"); d; d = d.parentElement.closest("details")) d.open = true;
  }, true);

  // The menu over the screen closes when the keyboard leaves it, so nobody is
  // on a button they cannot see behind it.
  (function () {
    var menu = document.getElementById("sitenav");
    if (menu && menu.hidePopover) document.addEventListener("focusin", function (e) {
      if (!menu.contains(e.target) && menu.matches(":popover-open")) menu.hidePopover();
    });
  })();

  // A picture without a description is stopped here, where the file is still
  // chosen, and not after it was sent.
  (function () {
    var alt = document.getElementById("m-alt"), dec = document.getElementById("m-dec"), file = alt && alt.form.querySelector("input[type=file]");
    if (!alt || !dec || !file) return;
    function need() { alt.required = !dec.checked && !!file.files.length && /^image\//.test(file.files[0].type); }
    file.addEventListener("change", need);
    dec.addEventListener("change", need);
  })();

  // ---- The word in the bar tells --------------------------------------------
  //
  // hello, once for each visit; done and look, as the message this screen was
  // opened with is good or bad; and whatever a script says happened, with
  // document.dispatchEvent(new CustomEvent("quilzo:told", {detail: "done"})).
  // It says nothing the words on the screen do not.
  var word = document.querySelector(".bar .word"), TOLD = ["hello", "done", "look", "work"];
  function told(what) {
    if (!word || TOLD.indexOf(what) < 0) return;
    TOLD.forEach(function (t) { word.classList.remove(t); });
    word.getBoundingClientRect();
    word.classList.add(what);
  }
  if (word) word.addEventListener("animationend", function () {
    if (!word.getAnimations({ subtree: true }).some(function (a) { return a.playState === "running"; })) TOLD.forEach(function (t) { word.classList.remove(t); });
  });
  document.addEventListener("quilzo:told", function (e) { told(e.detail); });
  var first = false;
  try { first = !sessionStorage.getItem("quilzo-hello"); sessionStorage.setItem("quilzo-hello", "1"); } catch (e) { /* No room to remember: no greeting. */ }
  if (first) {
    document.documentElement.classList.add("waking");
    setTimeout(function () { document.documentElement.classList.remove("waking"); }, 1200);
    told("hello");
  } else if (/[?&](m|e)=/.test(location.search)) {
    told(document.querySelector("main .notice.bad") ? "look" : "done");
  }

  // A number counts to itself, once, where a screen is opened to read numbers.
  // What a screen reader finds is the number from the start.
  if (matchMedia("(prefers-reduced-motion: no-preference)").matches) document.querySelectorAll(".stats-row dd, .view-figure").forEach(function (dd) {
    var m = /^\s*(\d{1,3}(?:,\d{3})+|\d+)\s*$/.exec(dd.textContent), to = m && +m[1].replace(/,/g, "");
    if (!to || to < 5 || dd.children.length) return;
    var said = document.createElement("span"), seen = document.createElement("span"), from = performance.now(), commas = m[1].indexOf(",") > 0, was = dd.textContent;
    said.className = "visually-hidden"; said.textContent = m[1]; seen.setAttribute("aria-hidden", "true");
    dd.replaceChildren(said, seen);
    (function step(now) {
      var k = Math.min(1, Math.max(0, now - from) / 700), n = Math.round(to * (1 - Math.pow(1 - k, 3)));
      if (k >= 1) { dd.textContent = was; return; }
      seen.textContent = commas ? n.toLocaleString("en-US") : String(n);
      requestAnimationFrame(step);
    })(from);
  });

  // A form that saves, sent once. Asked last, so a form whose own handler
  // sends it some other way (and prevents this) is left to that handler; a
  // form that posts into a frame or another tab leaves this page where it
  // is, and is left alone too. One still here a while later (a download,
  // an answer that never came) may be sent again, as may one the history
  // brings back.
  document.addEventListener("submit", function (e) {
    var form = e.target;
    if (e.defaultPrevented || !form || String(form.method).toLowerCase() !== "post") return;
    var target = (e.submitter && e.submitter.getAttribute("formtarget")) || form.getAttribute("target") || "";
    if (target && target !== "_self") return;
    if (form.dataset.sending) { e.preventDefault(); return; }
    form.dataset.sending = "1";
    form.setAttribute("aria-busy", "true");
    // Only what takes a while is seen to be begun.
    setTimeout(function () { if (form.dataset.sending) told("work"); }, 400);
    setTimeout(function () { release(form); }, 8000);
  });
  function release(form) {
    delete form.dataset.sending;
    form.removeAttribute("aria-busy");
  }
  window.addEventListener("pageshow", function (e) {
    if (e.persisted) document.querySelectorAll("form[data-sending]").forEach(release);
  });

  // The shortcut, shown where people look for search, in their platform's
  // spelling. Only once the script is running, since it is what makes it work.
  document.querySelectorAll("[data-palette]").forEach(function (b) {
    b.hidden = false;
    var k = b.querySelector("kbd");
    if (k) k.textContent = mac ? "⌘K" : "Ctrl K";
    b.addEventListener("click", open);
  });
})();
