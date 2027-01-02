// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Changing a page by touching it (internal/admin/change.go).
//
// The page is in a frame, drawn by the renderer readers get, with a comment
// beside each word and picture saying where it came from. It runs no script of
// its own. This one reads those comments, and does three things: it finds what
// was touched, shows it in the panel in a box with a label, and sends what was
// changed.
//
// The panel never moves and is whole without the page: it lists every part and
// every word, so somebody who does not see the page, or cannot touch a small
// thing on it, does everything there. Nothing needs a drag, a second tap, a
// long press or a fast hand, and nothing is timed.
(function () {
  "use strict";
  var root = document.querySelector("[data-live-page]");
  if (!root) return;
  var page = root.getAttribute("data-change");
  var holder = root.querySelector("[data-frame]");
  var frame = holder.querySelector("iframe");
  var panel = root.querySelector("[data-panel]");
  var heading = root.querySelector("[data-now]");
  var inside = root.querySelector("[data-in]");
  var clashes = root.querySelector("[data-trouble]");
  var offer = root.querySelector("[data-offer]");
  // For one person the page is the screen, and is drawn to fit it.
  var alone = root.classList.contains("change-alone");
  var said = root.querySelector("[data-said]");
  var kinds = root.querySelector("[data-kinds]");
  var calm = window.matchMedia("(prefers-reduced-motion: reduce)");
  var fine = window.matchMedia("(hover: hover) and (pointer: fine)");

  // What the drawn page says of itself, and what on it was found.
  var state = null, items = [], coming = null;
  // What is chosen: a part (n, -1 above the parts) and a value on it, or
  // nothing. go is where to be after the page is drawn again.
  var small = window.matchMedia("(max-width: 59.99rem) and (min-height: 34rem)"), listed = false;
  var chosen = null, go = null, typing = null, resting = false;
  // later is a drawing put off while somebody types on the page, moves counts
  // what was chosen by hand, and shownAt is the version the panel was made of.
  var later = null, moves = 0, shownAt = "";
  // Whether a mouse is in use, by what last touched the page: a computer with
  // a screen to touch has both.
  var mouse = fine.matches;

  // ---- Small things ------------------------------------------------------

  function el(tag, set, inner) {
    var e = document.createElement(tag);
    Object.keys(set || {}).forEach(function (k) {
      if (k === "text") e.textContent = set[k];
      else if (k === "class") e.className = set[k];
      else if (k === "on") Object.keys(set.on).forEach(function (ev) { e.addEventListener(ev, set.on[ev]); });
      else if (set[k] === true) e.setAttribute(k, "");
      else if (set[k] !== false && set[k] != null) e.setAttribute(k, set[k]);
    });
    [].concat(inner || []).forEach(function (i) { if (i) e.append(i); });
    return e;
  }
  // show fills the panel. What there is nothing of is left out.
  function show() {
    shownAt = state ? state.drawn : "";
    inside.replaceChildren.apply(inside, Array.prototype.filter.call(arguments, Boolean));
    stillWrong();
  }
  function icon(name) {
    var from = document.querySelector("[data-icon=" + name + "] svg");
    return from ? from.cloneNode(true) : null;
  }
  // tell says what happened, where it is seen and where it is heard. Over the
  // page, good news goes by itself: it stands beside Undo as well.
  var quiet = 0;
  // saidThere is for what stands at the box it is about: seen there, and heard.
  function saidThere() { said.classList.add("beside"); }
  // hush lets what was said go: somebody went on, and nothing of theirs is
  // waiting to be saved.
  function hush() { if (alone && !unsaved()) said.classList.add("gone"); }
  function tell(words, bad) {
    said.textContent = words;
    said.classList.toggle("bad", !!bad);
    said.classList.remove("gone", "beside");
    clearTimeout(quiet);
    if (alone && !bad) quiet = setTimeout(function () { said.classList.add("gone"); }, 7000);
    document.dispatchEvent(new CustomEvent("quilzo:told", { detail: bad ? "look" : "done" }));
    if (!calm.matches && said.animate) said.animate([{ opacity: .2, transform: "translateY(-3px)" }, { opacity: 1, transform: "none" }], { duration: 220, easing: "ease-out" });
    // With large letters the line is above what is seen: it is said below too.
    var at = said.getBoundingClientRect(), was = root.querySelector(".snack");
    if (was) was.remove();
    if (at.bottom > 0 && at.top < window.innerHeight) return;
    var snack = el("div", { "class": "snack", "aria-hidden": "true", text: words });
    root.append(snack);
    setTimeout(function () { snack.remove(); }, 6000);
  }
  function short(words, most) {
    words = (words || "").replace(/\s+/g, " ").trim();
    return words.length > most ? words.slice(0, most).trim() + "…" : words;
  }
  function doc() { try { return frame.contentDocument; } catch (e) { return null; } }

  // ---- How large the page is drawn -----------------------------------------

  // "Computer" is the page as a computer shows it, laid out at least this wide
  // and drawn smaller to fit, and "Phone" is as wide as one. What lies over the
  // page is larger by as much as the page is smaller (--qz), and a place on it
  // is a place on the screen after size times.
  var COMPUTER = 1120, PHONE = 390, size = 1, shape = "full", wide = window.matchMedia("(min-width: 60rem)");
  function toFit() {
    var w = holder.clientWidth, h = holder.clientHeight, own = w, d = doc();
    if (!alone || !w || !h) return;
    if (wide.matches) own = shape === "phone" ? Math.min(PHONE, w) : Math.max(w, Math.min(COMPUTER, w / .6));
    size = Math.min(1, w / own);
    [["--w", Math.round(own) + "px"], ["--h", Math.ceil(h / size) + "px"], ["--s", size]].forEach(function (v) { holder.style.setProperty(v[0], v[1]); });
    if (d && d.documentElement) d.documentElement.style.setProperty("--qz", 1 / size);
    place();
  }

  // ---- Reading the page ---------------------------------------------------

  var EMPTY = /^(IMG|INPUT|SOURCE|TRACK|EMBED|BR|HR|WBR|AREA|COL|LINK|META)$/;

  // marks are where the parts begin and end, in the order of the page, which is
  // asked for with every move of the pointer.
  var marks = [];
  function read(d) {
    items = [];
    marks = [];
    function inPart() { return marks.length ? marks[marks.length - 1].n : -1; }
    var walk = d.createTreeWalker(d.body, NodeFilter.SHOW_COMMENT), c, m;
    while ((c = walk.nextNode())) {
      if ((m = /^(\/?)qz-section ?(\d*)$/.exec(c.data))) marks.push({ at: c, n: m[1] ? -1 : Number(m[2]) - 1 });
      else if ((m = /^qz=page\.(.+)$/.exec(c.data))) {
        var end = c.nextSibling;
        while (end && !(end.nodeType === 8 && end.data === "/qz")) end = end.nextSibling;
        // The drawing of a small picture is made from its name, which is kept.
        if (end) items.push(/_svg$/.test(m[1]) ? { n: inPart(), path: m[1].replace(/_svg$/, ""), attr: "icon", host: c.parentElement } : { n: inPart(), path: m[1], from: c, to: end, host: c.parentElement });
      } else if ((m = /^qz@(.+)$/.exec(c.data))) {
        var before = c.previousSibling;
        var host = before && before.nodeType === 1 && EMPTY.test(before.tagName) ? before : c.parentElement;
        m[1].split(" ").forEach(function (one) {
          var at = one.indexOf("="), name = one.slice(0, at);
          if (/^(src|href|alt|poster)$/.test(name)) items.push({ n: inPart(), path: one.slice(at + 1).replace(/^page\./, ""), attr: name, host: host });
        });
      }
    }
  }

  // plainWords is whether what a text mark holds is words alone, which can be
  // typed over where they are. Prose with headings and links in it is not.
  function plainWords(it) {
    for (var n = it.from.nextSibling; n && n !== it.to; n = n.nextSibling) if (n.nodeType !== 3 && !isHole(n)) return false;
    return true;
  }

  // A place that waits to be filled in stands in brackets in the page, and is
  // drawn as a box with quiet words in it, a hole, which is pressed to write in
  // it. It keeps what it asks for (asks) and the words it is among (of).
  var GAPS = /(\[\[[^\[\]\n]{1,120}\]\])/;
  function isHole(n) { return n.nodeType === 1 && n.classList.contains("qz-blank"); }
  function soften(within) {
    var d = within.ownerDocument, walk = d.createTreeWalker(within, NodeFilter.SHOW_TEXT), found = [], n;
    while ((n = walk.nextNode())) if (n.data.indexOf("[[") >= 0 && !/^(SCRIPT|STYLE|TEXTAREA|OPTION)$/.test(n.parentElement.tagName)) found.push(n);
    found.forEach(function (n) {
      var parts = n.data.split(GAPS);
      if (parts.length > 1) n.replaceWith.apply(n, parts.map(function (w, i) {
        if (!(i % 2)) return w;
        var hole = d.createElement("span"), asks = w.slice(2, -2).trim();
        // By itself it is one box, however many lines its words take.
        hole.className = "qz-blank" + (parts.join("").trim() === w && n.parentElement.textContent.trim() === w ? " qz-own" : "");
        hole.asks = asks;
        // Within a sentence it goes on as the sentence does.
        hole.says = parts[i - 1].trim() ? asks : big(asks);
        hole.textContent = hole.says;
        return hole;
      }).filter(function (w) { return w !== ""; }));
    });
    // Whose words they are in.
    items.forEach(function (it) {
      if (it.attr || !it.from.isConnected) return;
      for (var n = it.from.nextSibling; n && n !== it.to; n = n.nextSibling) {
        if (n.nodeType !== 1) continue;
        (isHole(n) ? [n] : n.querySelectorAll(".qz-blank")).forEach(function (h) { h.of = it; });
      }
    });
  }
  function holes(asks) {
    var d = doc();
    return d && d.body ? Array.prototype.filter.call(d.querySelectorAll(".qz-blank"), function (h) { return asks.indexOf(h.asks) >= 0; }) : [];
  }
  // pour shows an answer in every place on the page that waits for it, while
  // it is written.
  function pour(asks, value) {
    holes([asks]).forEach(function (h) {
      if (!typing || typing.host !== h) h.textContent = value || h.says;
      h.classList.toggle("qz-full", !!value);
    });
  }
  // asDrawn is whether what is drawn is what is kept, to the letter, so that
  // typing on it changes what was typed and nothing else. Lines, and spaces
  // that hold words together, are kept only in a box.
  function asDrawn(it, f) {
    var says = blank(f) && !(keyOf(f) in waiting) ? f.value : showing(f);
    return plainWords(it) && wordsAt(it) === says && !/[\n\u00a0]/.test(says);
  }
  function wordsAt(it) {
    var out = "";
    for (var n = it.from.nextSibling; n && n !== it.to; n = n.nextSibling) out += isHole(n) ? "[[" + n.asks + "]]" : n.textContent;
    return out;
  }
  function range(it) {
    var r = it.host.ownerDocument.createRange();
    r.setStartAfter(it.from);
    r.setEndBefore(it.to);
    return r;
  }
  function rects(it) {
    // While it is typed over, the marks round it may be deleted with it.
    var own = it.attr ? it.host : typing && typing.it === it ? typing.host : null;
    if (!own && !it.from.isConnected) return [];
    return Array.prototype.filter.call(own ? own.getClientRects() : range(it).getClientRects(), function (r) { return r.width && r.height; });
  }

  // partAt is the part a node was drawn in, -1 for none.
  function partAt(node) {
    var at = -1;
    for (var i = 0; i < marks.length && marks[i].at.compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING; i++) at = marks[i].n;
    return at;
  }
  // around is the box round a part, or null for one that shows nothing.
  function around(n) {
    var d = doc(), from = marks.filter(function (m) { return m.n === n; })[0], box = null, c;
    if (!d || !d.body || !from || from.at.ownerDocument !== d) return null;
    var walk = d.createTreeWalker(d.body, NodeFilter.SHOW_COMMENT | NodeFilter.SHOW_ELEMENT);
    walk.currentNode = from.at;
    while ((c = walk.nextNode()) && c.data !== "/qz-section") {
      if (c.nodeType !== 1) continue;
      var r = c.getBoundingClientRect();
      if (r.width && r.height) box = box ? { left: Math.min(box.left, r.left), top: Math.min(box.top, r.top), right: Math.max(box.right, r.right), bottom: Math.max(box.bottom, r.bottom) }
        : { left: r.left, top: r.top, right: r.right, bottom: r.bottom };
    }
    return box;
  }

  // lent is whether words on the page are of something in a list, drawn here and
  // kept there. They are nobody's to write in this place.
  function lent(it) {
    var p = part(it.n);
    return !!(p && p.from) && !p.fields.some(function (f) { return f.path === it.path; });
  }

  // touched is what somebody meant by a place on the page: the words under it,
  // the picture, or the words nearest to it, because a finger is wide and not
  // every hand is steady.
  function touched(x, y, target) {
    var best = null, least = Infinity, near = null, least2 = 24, n = partAt(target), within = items.filter(function (it) { return it.n === n && !lent(it); });
    within.forEach(function (it) {
      if (it.attr) return;
      rects(it).forEach(function (r) {
        var dx = Math.max(r.left - x, 0, x - r.right), dy = Math.max(r.top - y, 0, y - r.bottom), far = Math.hypot(dx, dy) * size;
        if (far <= 3 && r.width * r.height < least) { least = r.width * r.height; best = it; }
        else if (far < least2) { least2 = far; near = it; }
      });
    });
    if (best) return best;
    // Nor are they the ones beside them on the page.
    if (part(n) && part(n).from && Array.prototype.some.call(target.childNodes, function (c) { return c.nodeType === 3 && c.data.trim(); }) && !within.some(function (it) { return it.host === target; })) return null;
    var pic = within.filter(function (it) { return (it.attr === "src" || it.attr === "poster" || it.attr === "icon") && (it.host === target || it.host.contains(target) || target.contains(it.host) && target.children.length < 3); })[0];
    if (pic) return pic;
    // Beside the words, on their own line: a short headline in the middle of a
    // wide one. Its own line comes before words that are nearer on another.
    var own = within.filter(function (it) { return !it.attr && it.host === target; });
    if (near && (!own.length || own.indexOf(near) >= 0)) return near;
    return own[0]
      || within.filter(function (it) { return it.attr === "href" && it.host.contains(target); })[0] || null;
  }

  // ---- What the page's state says -----------------------------------------

  // The page is drawn from one version and saved over later ones, so each value
  // knows which drawing its place is of, and what it is called on any of them:
  // by the name of its part where that has one.
  // runs counts how often what is in a part changed places. A box is known by
  // its part, its place in it and that: the first card after the cards were
  // moved is another one than the first card before.
  var runs = {}, wrote = {};
  function runOf(p, n) { return p ? p.id || "n" + n : ""; }
  function settleState(meta) {
    state = JSON.parse(meta);
    state.drawn = state.base;
    wrote = {};
    state.parts.forEach(function (p, n) { if (p.turned) runs[runOf(p, n)] = (runs[runOf(p, n)] || 0) + 1; });
    every(function (f, n) {
      f.at = state.drawn;
      f.n = n;
      f.id = n >= 0 && state.parts[n].id || "";
      f.run = n >= 0 && runs[runOf(state.parts[n], n)] || 0;
    });
  }
  function every(does) {
    state.top.forEach(function (f) { does(f, -1); });
    state.parts.forEach(function (p, n) { p.fields.forEach(function (f) { does(f, n); }); });
  }
  function keyOf(f) { return (f.id ? f.id + "/" + f.path.replace(/^sections\.\d+\./, "") : f.path) + (f.run ? "~" + f.run : ""); }
  function byKey(key) {
    var found = null;
    every(function (f) { if (!found && keyOf(f) === key) found = f; });
    return found;
  }
  // here is where a value is on the page as it is drawn now, "" for nowhere.
  function here(f) {
    if (f.at === state.drawn) return f.path;
    var now = byKey(keyOf(f));
    return now ? now.path : "";
  }

  function part(n) { return n >= 0 && state ? state.parts[n] : null; }
  function fieldsOf(n) { return n < 0 ? state.top : (part(n) || { fields: [] }).fields; }
  function field(path) {
    var m = /^sections\.(\d+)\./.exec(path), n = m ? Number(m[1]) : -1;
    var f = fieldsOf(n).filter(function (f) { return f.path === path; })[0];
    if (f) return f;
    if (/_(label|href)$/.test(path) && fieldsOf(n).length === 0) return null;
    // Words the layout wrote where the page has none: to be filled.
    var it = items.filter(function (i) { return i.path === path && !i.attr; })[0];
    if (!it) return null;
    var made = { path: path, label: "Words", kind: "words", value: "", now: wordsAt(it), at: state.drawn, n: n, id: n >= 0 && part(n) ? part(n).id || "" : "", run: n >= 0 && runs[runOf(part(n), n)] || 0, unlisted: true };
    // Or words of a part with more in it than is listed: what stood there is
    // read where they are saved.
    if (keyOf(made) in wrote) { made.value = wrote[keyOf(made)]; made.unlisted = false; }
    return made;
  }
  // blank is what a place left to be filled in asks for: "[[your address]]".
  // Only the owner knows it, so it is asked for and never guessed.
  function blank(f) {
    var m = /^\s*\[\[([^\]]+)\]\]\s*$/.exec(f.value || "");
    return m ? m[1] : "";
  }
  // says is a value as it is to be: as it was typed, when that is on its way.
  function says(f) {
    var w = waiting[keyOf(f)];
    return w ? w.value : f.value || "";
  }
  // asked are the blanks in words, each once.
  function asked(words) {
    var out = [];
    (words.match(/\[\[[^\[\]\n]{1,120}\]\]/g) || []).forEach(function (m) { m = m.slice(2, -2).trim(); if (out.indexOf(m) < 0) out.push(m); });
    return out;
  }
  // The opening hours are asked as one: three days, and the sentence on them is
  // made of the days. askOf is the question a blank belongs to.
  var HOURS = "your opening hours, in a sentence";
  function days() { return state.hours || []; }
  function askOf(asks) { return days().some(function (h) { return h.asks === asks; }) ? HOURS : asks; }
  function isPicture(asks) { return /^what is in the picture/.test(asks); }
  function asking(asks) { return asks === HOURS && days().length ? "When are you open?" : isPicture(asks) ? "What is in the picture?" : big(asks); }
  // blanks are what the page still waits for, each once, with where it is
  // wanted first and in how many places.
  function blanks() {
    var out = [];
    for (var n = -1; n < count(); n++) fieldsOf(n).forEach(function (f) {
      asked(says(f)).forEach(function (a) {
        a = askOf(a);
        var had = out.filter(function (b) { return b.asks === a; })[0];
        if (had) had.places++; else out.push({ n: n, path: f.path, asks: a, places: 1 });
      });
    });
    return out;
  }
  function big(words) { return words.charAt(0).toUpperCase() + words.slice(1); }
  function count() { return state.parts.length; }
  function nameOf(n) { return n < 0 ? "The top of the page" : part(n).called || part(n).name; }
  // sample is the first words of a part, to tell two of a kind apart, or what
  // kind it is when it is called by its words.
  function sample(n) {
    if (part(n) && part(n).called) return part(n).name;
    var f = fieldsOf(n).filter(function (f) { return !f.look && says(f) && (f.kind === "words" || f.kind === "long"); })[0], now = f && says(f);
    return !f ? "" : !asked(now).length ? short(now, 40) : alone ? "To fill in" : short("To fill in: " + asked(now)[0], 40);
  }
  // cardName is what a card or a row is called: by its heading, or counted.
  function cardName(p, card) {
    var says = p.titles && p.titles[card - 1] || "";
    return says && !(alone && p.fields.some(function (f) { return f.card === card && blank(f) === says; })) ? says : p.entry + " " + card;
  }

  // ---- Sending ------------------------------------------------------------

  // waiting is what was typed and is not on the page yet, by the value's name:
  // what it is to be (value), what the page was last known to say (was), what
  // it said and showed when the typing began (first, shown), what is on its way
  // (sent), and why it stays here (clash, refused). since is what was saved
  // while the page was being drawn, which that drawing may not have.
  var line = Promise.resolve(), waiting = {}, since = {}, sending = 0;

  function mark() {
    return Array.prototype.map.call(crypto.getRandomValues(new Uint8Array(12)), function (n) { return (n + 256).toString(16).slice(1); }).join("");
  }
  function pause(ms) {
    return new Promise(function (done) {
      var t = setTimeout(end, ms);
      function end() { clearTimeout(t); window.removeEventListener("online", end); done(); }
      window.addEventListener("online", end);
    });
  }
  // send asks for one change. It carries a mark of its own and is sent again,
  // the same to the letter, until it is answered: whether it was the question
  // or the answer that got lost, it is done once.
  function send(what) {
    var body = new URLSearchParams();
    Object.keys(what).forEach(function (k) { if (what[k] != null) [].concat(what[k]).forEach(function (v) { body.append(k, v); }); });
    body.set("page", page);
    body.set("base", state.base);
    body.set("press", mark());
    sending++;
    function once(tries) {
      return fetch("/change", { method: "POST", body: body, credentials: "same-origin", cache: "no-store", redirect: "manual",
        headers: { "X-Quilzo-Change": "1" } }).then(function (r) {
        if (r.type === "opaqueredirect" || r.status === 401) throw { signed: true };
        if (r.status === 403) throw { said: "You may look at this page and not change it." };
        if (r.status === 429 || r.status > 501) throw { lost: "Quilzo does not answer just now." };
        return r.json().catch(function () { throw { said: "Quilzo could not save that. What you wrote is still here. Try once more." }; });
      }, function () { throw { lost: "There is no connection.", off: true }; }).catch(function (e) {
        if (!e || !e.lost) throw e;
        tell("Not saved yet. " + (alone && e.off ? "Quilzo is not open just now. Open it again and leave this open: it is tried again by itself." : e.lost + " It is tried again by itself: leave this open."), true);
        return pause(Math.min(20000, 1500 * Math.pow(2, tries))).then(function () { return once(tries + 1); });
      });
    }
    return once(0).then(function (a) { sending--; return a; }, function (e) { sending--; throw e; });
  }
  function took(answer) {
    if (answer.error) throw answer;
    if (answer.base) state.base = answer.base;
    back(answer.undo, answer.redo);
    tell(answer.say || "Saved.");
    return answer;
  }
  function failed(e) {
    if (e && e.undo) back(e.undo, ""); // The page was taken away, and comes back with it.
    if (e && e.signed) tell(alone ? "Quilzo was started again since. What you wrote is still here. Press “Open my web app” in the Quilzo window, then change something here." : "You were signed out. What you wrote is still here. Sign in again in another tab, then change something here.", true);
    else if (e && (e.said || e.error)) tell(e.said || e.error, true);
  }
  function back(undo, redo) {
    // Both are always there, and in one place: one that comes and goes puts
    // another button under the hand that is still pressing it.
    var u = root.querySelector("[data-undo]"), r = root.querySelector("[data-redo]"), at = document.activeElement;
    u.disabled = !undo;
    u.title = undo || "";
    root.querySelector("[data-undo-what]").textContent = undo ? " " + undo : "";
    r.disabled = !redo;
    r.title = redo || "";
    root.querySelector("[data-redo-what]").textContent = redo ? " " + redo : "";
    if (at === u && !undo || at === r && !redo) heading.focus({ preventScroll: true });
  }

  // wait notes what a box holds now. Words typed back to what they were are
  // nothing to save, unless others are on their way already.
  function wait(f, shows) {
    var k = keyOf(f), w = waiting[k];
    if (!w) {
      if (shows === said0(f)) return;
      w = waiting[k] = { was: f.value || "", first: f.value || "", shown: said0(f), sent: null };
    }
    w.f = f;
    w.value = shows === w.shown ? w.first : shows;
    // The choice is not drawn again under the hand that is making it.
    if (w.clash) { if (w.yours) w.yours.textContent = showing(f) || "Nothing."; }
    else if (w.sent === null && w.value === w.was) delete waiting[k];
  }
  function showing(f) {
    var w = waiting[keyOf(f)];
    return !w ? said0(f) : w.value === w.first ? w.shown : w.value;
  }
  // cancel puts the words back that were there when somebody went into the box,
  // also when what they typed since was saved by itself.
  function cancel(f, began) {
    var k = keyOf(f), w = waiting[k];
    if (w && w.clash) { theirs(k); return said0(f); }
    if (!w) {
      if (says(f) === began.value) return said0(f);
      w = waiting[k] = { was: f.value || "", first: f.value || "", shown: said0(f), sent: null, f: f };
    }
    w.value = began.value;
    if (w.sent === null && w.value === w.was) delete waiting[k]; else keep(f);
    return began.shown;
  }
  function began(f) { return { value: says(f), shown: showing(f) }; }

  // keep sends the words of one box, in the order things were done.
  function keep(f) {
    var k = keyOf(f);
    if (k in waiting) line = line.then(function () { return put(k); });
    return line;
  }
  function put(k) {
    var w = waiting[k];
    if (!w || w.clash || w.sent !== null || w.refused === w.value) return;
    w.refused = w.why = undefined;
    w.sent = w.value;
    return send({ "do": "words", path: w.f.path, drawn: w.f.at, was: w.f.unlisted ? null : w.was, value: w.sent, redraw: w.f.redraw ? "1" : "" }).then(took).then(function (a) {
      var saved = a.now === undefined ? w.sent : a.now, more = w.value !== w.sent;
      if (alone) renamed(w.f, w.was, saved);
      w.was = w.f.value = since[k] = wrote[k] = saved;
      w.f.unlisted = false;
      every(function (f) { if (keyOf(f) === k) f.value = saved; });
      w.sent = null;
      if (!more) delete waiting[k];
      wrong(w.f, "");
      offers(a.also, k, saved);
      if (a.gone && !more) redraw({ n: w.f.n, gone: w.f.path });
      else if (a.redraw || w.f.at !== state.drawn && !byKey(k)) redraw({ key: k, quiet: true });
      if (more) return put(k);
    }).catch(function (e) {
      w.sent = null;
      failed(e);
      if (!e || !e.error) return;
      if (e.base) state.base = e.base;
      if (e.clash) {
        w.clash = e.clash;
        w.theirs = e.theirs || "";
        wrong(w.f, e.clash === "gone" ? "This part is gone. What you wrote is kept above." : changedToo);
        trouble();
      } else {
        w.refused = w.value;
        w.why = e.error;
        wrong(w.f, e.error);
      }
      if (e.redraw) redraw({ key: k, quiet: true });
    });
  }
  // renamed calls by the new words what is called by the ones that changed: a
  // part by its heading, a card by its title, a box of a table by its row.
  function renamed(f, was, now) {
    var p = part(f.n);
    if (!p || !was || !now || asked(now).length) return;
    if (/^sections\.\d+\.\w+\.title$/.test(f.path)) {
      p.called = short(now, 60);
      Array.prototype.forEach.call(inside.querySelectorAll("[data-names]"), function (e) { e.textContent = e.names(); });
      if (chosen && !chosen.path && chosen.n === f.n && !filling) heading.textContent = nameOf(f.n);
    }
    if (f.card && p.titles && p.titles[f.card - 1] === was) p.titles[f.card - 1] = short(now, 60);
    p.fields.forEach(function (g) { if (g.named && g.label.endsWith(" of " + was)) g.label = g.label.slice(0, -was.length) + now; });
  }
  function keepAll() {
    Object.keys(waiting).forEach(function (k) { keep(waiting[k].f); });
    if (answered().length) fill(filling, answered(), false);
    return line;
  }
  function unsaved() { return Object.keys(waiting).length > 0 || sending > 0 || answered().length > 0; }

  // filling is what only the owner knows and is being asked for: its questions
  // (qs), each with its box. Whatever is pressed next, what was written in a box
  // is kept.
  var filling = null, tried = {};
  // oneLine are words as a place of one line holds them.
  function oneLine(words) { return words.replace(/\s*\n\s*/g, " "); }
  function answerTo(q) { var v = q.input.value.trim(); return q.lines ? v : oneLine(v); }
  function answered() {
    return filling ? filling.qs.filter(function (q) { var v = answerTo(q); return v && v !== q.sent; }) : [];
  }
  // fill puts the answers in every place that asks for them, or leaves those
  // places out, and goes on to the next thing asked for when somebody said so.
  function fill(ask, qs, next, out) {
    var what = { "do": "fill", asks: [], value: [] };
    qs.forEach(function (q) {
      q.sent = tried[q.asks] = out ? "" : answerTo(q);
      what.asks.push(q.asks);
      what.value.push(q.sent);
    });
    if (out && ask.hours) { what.asks.push(HOURS); what.value.push(""); }
    function forget() { qs.forEach(function (q) { delete tried[q.asks]; q.kept = q.sent; }); }
    function no(e) {
      qs.forEach(function (q) { q.input.readOnly = false; });
      if (filling !== ask || !e || !e.error) return null;
      // It is written there by now, from another window or a moment ago.
      if (next && e.filled) return on([]);
      ask.why.textContent = e.error;
      ask.why.hidden = false;
      qs[0].input.setAttribute("aria-invalid", "true");
      qs[0].input.focus();
      saidThere();
      return null;
    }
    if (next) {
      // What is asked next is what comes after this on the page.
      var onPage = !!(typing && typing.q), at = chosen ? chosen.n : -1, order = blanks().map(function (b) { return b.asks; }), i = order.indexOf(askOf(qs[0].asks));
      var on = function (loose) { return { next: true, loose: loose, onPage: onPage, rest: order.slice(i + 1) }; };
      settle();
      // Saved by itself already, it is only gone on from.
      if (qs.every(function (q) { return q.kept !== undefined && q.kept === q.sent; })) { line = line.then(function () { redraw(on([])); }); return line; }
      // Until the next question is there, what is typed is for that one: it
      // would stay behind here, under a question that is answered.
      qs.forEach(function (q) { q.input.readOnly = true; });
      return act(what, function (a) {
        forget();
        // What is in a picture is asked where the picture was put, and is not
        // the beginning of everything else the page waits for.
        if (isPicture(qs[0].asks)) { var more = blanks().filter(function (b) { return isPicture(b.asks) && b.asks !== qs[0].asks; })[0]; return more ? { asks: more.asks } : { see: at }; }
        return on(a.loose);
      }, no);
    }
    line = line.then(function () { return send(what); }).then(took).then(function () { forget(); redraw({ quiet: true }); }).catch(function (e) { failed(e); no(e); });
    return line;
  }

  // offers says where else the words stood that were changed in one place, and
  // changes them there too when somebody says so.
  var offered = null;
  function offers(also, k, now) {
    if (!also) {
      // Written on and saved once more, it is the same change.
      if (offered && offered.k === k) offered.now = now;
      return;
    }
    offered = { k: k, was: also.was, now: now };
    // The table of hours is not the same words, and is changed where it stands.
    var go = also.table && el("button", { type: "button", "class": "btn-tonal", text: "Go to the table", on: { click: function () { keepAll().then(function () { location.href = "/change?page=" + encodeURIComponent(also.table); }); } } });
    var on = !also.n ? "" : also.on.length > 3 ? also.on.slice(0, 3).join(", ") + " and " + (also.on.length - 3) + " more" : also.on.length > 1 ? also.on.slice(0, -1).join(", ") + " and " + also.on[also.on.length - 1] : also.on[0];
    offer.replaceChildren(el("section", { "class": "change-offer", "aria-label": "The same words elsewhere" }, [
      on ? el("p", { text: "“" + short(also.was, 60) + "” also stands on " + on + "." }) : null,
      go ? el("p", { text: "The table of hours on " + also.called + " still says “" + short(also.was, 80) + "”" }) : null,
      el("p", { "class": "actions" }, [
        go,
        !on ? null : el("button", { type: "button", "class": "btn-tonal", text: "Change it there too", on: { click: function () { var o = offered; offers0(); heading.focus({ preventScroll: true }); keepAll(); act({ "do": "alike", was: o.was, value: o.now }, function () { return { quiet: true }; }); } } }),
        el("button", { type: "button", "class": "btn-text", text: "Leave it there", on: { click: function () { offers0(); heading.focus({ preventScroll: true }); } } })])]));
  }
  function offers0() { offered = null; offer.replaceChildren(); }

  // trouble shows what two people wrote in one place, or somebody in a place
  // that is gone. Neither is thrown away until the person here has said so. One
  // person meets themselves here, in two windows.
  var changedToo = (alone ? "This was changed in another window too." : "Somebody changed this too.") + " Choose above which stays.";
  function trouble() {
    clashes.replaceChildren.apply(clashes, Object.keys(waiting).filter(function (k) { return waiting[k].clash; }).map(function (k) {
      var w = waiting[k], gone = w.clash === "gone";
      function words(title, text) {
        return [el("h4", { text: title }), el("blockquote", { dir: "auto", text: text || "Nothing." })];
      }
      var yours = words(alone ? "What you wrote here" : "Yours", showing(w.f));
      w.yours = yours[1];
      return el("section", { "class": "notice change-clash", "aria-label": w.f.label + ": which stays?" }, [el("h3", { text: w.f.label })].concat(
        gone ? [el("p", { text: (alone ? "This part was taken away in another window" : "Somebody took this part away") + " while you were writing in it. Your words are here to copy." })]
          : [el("p", { text: alone ? "You changed this in another window while you were writing. Which stays?" : "Somebody changed this while you were writing. Which stays?" })].concat(words(alone ? "On the page now" : "Theirs, on the page now", w.theirs)),
        yours,
        el("p", { "class": "actions" }, [
          gone ? null : el("button", { type: "button", text: alone ? "Keep what I wrote here" : "Keep mine", on: { click: function () { mine(k); } } }),
          el("button", { type: "button", "class": "btn-tonal", text: gone ? "Let them go" : alone ? "Keep what is on the page" : "Keep theirs", on: { click: function () { theirs(k); heading.focus({ preventScroll: true }); } } })])));
    }));
    turn();
  }
  // refused is a box whose words could not be saved as they are, or "".
  function refused() {
    return Object.keys(waiting).filter(function (k) { return waiting[k].refused !== undefined && waiting[k].refused === waiting[k].value; })[0] || "";
  }
  // letGo gives a box back what it said, when what was written in it cannot be
  // saved and is not wanted any more.
  function letGo(k) {
    var w = waiting[k], f = w && (byKey(k) || w.f);
    if (!w) return;
    delete waiting[k];
    mirror(f, says(f));
    tell("It says what it said before.");
    anew(f);
  }
  // anew makes a box again, with what it holds now.
  function anew(f) {
    var at = document.getElementById(idOf(f)), old = at && at.closest(".change-field");
    if (!old) return;
    var now = box(f);
    old.replaceWith(now);
    now.querySelector("input,textarea,select,button").focus({ preventScroll: true });
  }
  function mine(k) {
    var w = waiting[k];
    w.was = w.f.value = w.theirs;
    w.clash = null;
    w.f.redraw = true;
    wrong(w.f, "");
    trouble();
    heading.focus({ preventScroll: true });
    if (w.value === w.was) delete waiting[k]; else keep(w.f);
  }
  function theirs(k) {
    var w = waiting[k], f = w.f, input = document.getElementById(idOf(f));
    delete waiting[k];
    if (w.clash !== "gone") {
      f.value = w.theirs;
      every(function (g) { if (keyOf(g) === k) g.value = w.theirs; });
      if (input && "value" in input) input.value = said0(f);
      mirror(f, f.value);
      tell(alone ? "The page stays as it is." : "Theirs stays.");
    } else tell("The words are let go.");
    wrong(f, "");
    trouble();
  }

  // act does something to a card or a part. What was typed goes first.
  // One press does one thing: the same again while the first is on its way, or
  // in the half second after the page came back, is a hand that shook or did
  // not see it happen. Something else waits its turn.
  var steady = 0, doing = "", going = 0;
  function act(what, then, no) {
    var same = [what["do"], what.path, what.of, what.asks, what.kind, what.block, what.to, what.pictures].join(" ");
    if (same === doing && (going || performance.now() < steady)) return line;
    doing = same;
    if (/do$/.test(what["do"])) offers0();
    keepAll();
    if (what.path && !what.drawn) what.drawn = shownAt;
    panel.setAttribute("aria-busy", "true");
    going++;
    line = line.then(function () { return send(what); }).then(took).then(function (a) {
      going--;
      redraw(then ? then(a) : { n: a.at, show: a.at >= 0 });
    }).catch(function (e) {
      going--;
      panel.removeAttribute("aria-busy");
      failed(e);
      var to = no && e ? no(e) : null;
      // The page is not what it was taken for: it is shown as it is.
      if (e && e.base) state.base = e.base;
      if (to || e && e.redraw) redraw(to || { n: chosen ? chosen.n : undefined });
    });
    return line;
  }

  // A press in the place of the last one, straight after the screen turned into
  // something else, was meant for what stood there before: hands that press
  // twice, or slowly, are not given what comes up under the second press. The
  // same button counts again soon. Another one has to have been there for a
  // while, and longest what takes something away or shows it to everybody.
  var turned = 0, came = -9999, last = { x: -99, y: -99, on: "" };
  function turn(ms) { came = performance.now(); turned = Math.max(turned, came + (ms || 700)); }
  function pressedOn(target) {
    var b = target.closest && target.closest("button,a,summary,label,select");
    return !b ? "" : b.getAttribute("data-does") || b.getAttribute("data-row") || b.localName === "button" && b.value || b.id || b.textContent;
  }
  function tooSoon(e) {
    var now = performance.now(), b = e.target.closest && e.target.closest("button");
    if (!e.detail || Math.hypot(e.clientX - last.x, e.clientY - last.y) >= 48) return false;
    if (now < turned) return true;
    // To go into a box does nothing by itself.
    if (e.target.closest && e.target.closest("input,textarea")) return false;
    return pressedOn(e.target) !== last.on && now < came + (b && (b.classList.contains("danger") || b.type === "submit") ? 2400 : 1400);
  }
  // Nor does such a press take the hand out of the box that was just opened.
  root.addEventListener("mousedown", function (e) { if (tooSoon(e)) e.preventDefault(); }, true);
  // The words beside a box press it too, by a click of their own that follows
  // it in the same place. It is the same press, and not a second one: a
  // photo could not be chosen from the computer by who was quick.
  var echo = null;
  root.addEventListener("click", function (e) {
    var same = echo && e.target === echo, label = e.target.closest && e.target.closest("label");
    echo = null;
    if (!e.detail || same) return; // By a key, which goes to what has the focus.
    if (tooSoon(e)) {
      e.preventDefault();
      e.stopPropagation();
      // Pressed again and again it waits a little longer, and never for good.
      turned = Math.min(performance.now() + 900, Math.max(turned, came + 3000));
      return;
    }
    last = { x: e.clientX, y: e.clientY, on: pressedOn(e.target) };
    if (label && label.control !== e.target) echo = label.control;
  }, true);
  // A key held down is one press.
  root.addEventListener("keydown", function (e) {
    if (e.repeat && (e.key === "Enter" || e.key === " ") && e.target.closest("button")) e.preventDefault();
  }, true);

  window.addEventListener("beforeunload", function (e) {
    if (unsaved()) { keepAll(); e.preventDefault(); }
  });
  // Whoever types and presses Publish, or a link, has that saved first and is
  // not asked by the browser whether to leave. Pressed again, they go.
  var leaving = false;
  function first(e, go, held) {
    if (leaving || !unsaved()) return;
    e.preventDefault();
    leaving = true;
    keepAll().then(function () {
      leaving = false;
      if (held && unsaved()) {
        var k = refused(), f = k && byKey(k);
        if (f) {
          choose({ n: f.n, path: f.path, whole: true }, { focus: "box" });
          tell((alone ? "Not saved: “" : "Not saved, and not published: “") + f.label + "”. " + waiting[k].why + " Write it another way or let it go, then press again.", true);
          return;
        }
        tell("Something you wrote is not saved yet. Look at it here first, then press again.", true);
        heading.focus();
        return;
      }
      leaving = true;
      go();
      setTimeout(function () { leaving = false; }, 3000);
    });
  }
  // Asked before the program marks a form as sent, which it does once.
  document.body.addEventListener("submit", function (e) {
    if (!e.defaultPrevented && !root.querySelector("dialog[open]")) first(e, function () { e.target.requestSubmit(e.submitter); }, true);
  });
  document.body.addEventListener("click", function (e) {
    var a = e.target.closest && e.target.closest("a[href]");
    if (!a || e.defaultPrevented || e.button || e.ctrlKey || e.metaKey || e.shiftKey || e.altKey || a.target || a.hasAttribute("download") || a.origin !== location.origin || a.hash && a.pathname === location.pathname) return;
    first(e, function () { location.href = a.href; });
  });

  // ---- Showing the page ----------------------------------------------------

  // The page is drawn out of sight and takes the old one's place at the same
  // height, so a change is seen to happen and nothing goes blank.
  function putOff() {
    if (!(later && !later.quiet && go && go.quiet)) later = go;
    go = null;
  }
  function goesOn() {
    var to = later;
    later = null;
    if (to) redraw(to);
  }
  function redraw(to) {
    to = to || {};
    to.moves = moves;
    // Where to be after something was done is not forgotten for words saved
    // meanwhile.
    if (!(to.quiet && go && !go.quiet)) go = to;
    if (typing || held || pulling) { putOff(); return; }
    since = {};
    var next = document.createElement("iframe"), old = frame, ask = [], on = document.activeElement.of;
    // What somebody is at, and what cannot be saved yet, is found again.
    if (chosen && chosen.path) ask.push(chosen.path);
    if (on && inside.contains(document.activeElement)) ask.push(on.path);
    Object.keys(waiting).forEach(function (k) { if (waiting[k].f.at === state.drawn) ask.push(waiting[k].f.path); });
    next.className = "coming";
    next.tabIndex = -1;
    next.setAttribute("aria-label", old.getAttribute("aria-label") || old.title);
    next.src = "/preview/" + page.split("/").map(encodeURIComponent).join("/") + "?plain=1&touch=1" + (state ? "&then=" + encodeURIComponent(state.drawn) + ask.slice(0, 20).map(function (p) { return "&at=" + encodeURIComponent(p); }).join("") : "");
    if (coming) coming.remove();
    coming = next;
    next.addEventListener("load", function () {
      if (coming !== next) return;
      coming = null;
      // Somebody began to type on the page that would go, or took hold of a
      // part of it: it waits for them.
      if (typing || held || pulling) {
        putOff();
        next.remove();
        panel.removeAttribute("aria-busy");
        return;
      }
      // Words were saved while this was drawn, in a part that is arranged
      // otherwise on it: it may be from before them, so it is drawn once more.
      if (stale(next) && oldies < 4) { oldies++; redraw(go); return; }
      oldies = 0;
      try { next.contentWindow.scrollTo({ top: old.contentWindow.scrollY, behavior: "instant" }); } catch (e) { /* nothing was drawn */ }
      old.remove();
      next.className = "";
      frame = next;
      panel.removeAttribute("aria-busy");
      // Drawn again for words saved meanwhile, nobody's press is over.
      if (!go || !go.quiet) { steady = performance.now() + 500; turn(500); }
      next.addEventListener("load", framed);
      framed();
    }, { once: true });
    holder.append(next);
    // A page that does not come back leaves the buttons usable.
    setTimeout(function () { if (coming === next || !coming && !going) panel.removeAttribute("aria-busy"); }, 8000);
  }

  var oldies = 0;
  function stale(next) {
    var saved = Object.keys(since), meta = null, turned = {};
    if (!saved.length) return false;
    try { meta = JSON.parse(next.contentDocument.querySelector('meta[name="quilzo-change"]').content); } catch (e) { return false; }
    meta.parts.forEach(function (p, n) { if (p.turned) turned[runOf(p, n)] = true; });
    return saved.some(function (k) { var n = /^sections\.(\d+)\./.exec(k); return turned[n ? "n" + n[1] : k.split("/")[0]]; });
  }
  function framed() {
    var d = doc(), meta = d && d.querySelector('meta[name="quilzo-change"]');
    if (!d || !meta) {
      // Somebody signed out, or a page that cannot be drawn as it stands.
      heading.textContent = "This page cannot be shown";
      show(el("p", { text: "Its words are all on the list. Something there is not as the page needs it." }),
        el("p", {}, el("a", { "class": "btn", href: "/change?view=list&page=" + encodeURIComponent(page), text: "Show as a list" })));
      return;
    }
    var was = state, to = go, saved = since, at = inside.contains(document.activeElement) ? document.activeElement : null, on = at && at.of;
    go = null;
    since = {};
    settleState(meta.content);
    if (was && Object.keys(saved).length) {
      state.base = was.base;
      every(function (f) { if (keyOf(f) in saved) f.value = saved[keyOf(f)]; });
    } else back(state.undo, state.redo);
    read(d);
    soften(d.body);
    listen(d);
    over = -1;
    toFit();
    if (to && to.key) {
      var one = byKey(to.key);
      to.n = one ? one.n : to.n;
      to.path = one ? one.path : "";
    }
    found();
    Object.keys(waiting).forEach(function (k) { if (!waiting[k].clash) mirror(waiting[k].f, showing(waiting[k].f)); });
    // Nothing is taken from under somebody's hands: while they are at a box or
    // a button, have written what is not saved, or chose something else since,
    // the page is new and the panel stays. Its boxes know which drawing they
    // are of, so what is typed in them goes where it was meant.
    var left_ = to && to.gone && !(chosen && (chosen.path ? chosen.path === to.gone : chosen.n === to.n));
    // Somebody went on to the next line while the one before it went: they are
    // put back in the box they are in, wherever it is now.
    var next = to && to.gone && on && on.path !== to.gone && state.moved && state.moved[on.path] || "";
    if (to && to.gone && on && on.path !== to.gone && !next) left_ = true;
    // Who answered what is asked no more goes on, whatever else there was.
    var past = to && to.next && filling && !answered().length && !blanks().some(function (b) { return filling.about.indexOf(b.asks) >= 0; }) && !document.querySelector("dialog[open]");
    if (was && to && !past && (to.quiet || left_ || to.moves !== moves || document.querySelector("dialog[open]") || hands())) {
      stay(was);
      if (to.gone) inside.querySelectorAll("input,textarea").forEach(function (e) { if (e.of && e.of.path === to.gone && e !== at) e.closest(".change-field").hidden = true; });
      return;
    }
    if (next && field(next)) {
      var from = at.selectionStart, upto = at.selectionEnd;
      choose({ n: to.n }, { drawn: true, quiet: true });
      var into = document.getElementById(idOf(field(next)));
      if (into) {
        into.focus({ preventScroll: true });
        if (from != null && into.setSelectionRange) into.setSelectionRange(from, upto);
        inSight(into.closest(".change-field"));
        return;
      }
    }
    if (to && to.next) { goOn(to.loose || [], true, to.onPage, to.rest); return; }
    if (to && to.asks) {
      var ask = blanks().filter(function (b) { return b.asks === to.asks; })[0];
      if (ask) { choose(ask, { drawn: true, focus: "box" }); if (to.show) glow(ask.n); return; }
    }
    if (!to || to.n === undefined || to.n >= count() || to.n < 0 && !to.path) {
      choose(null, { drawn: true });
      if (to && to.see !== undefined) { see(to.see); glow(to.see); }
      return;
    }
    choose({ n: to.n, path: to.path && field(to.path) ? to.path : "" }, { drawn: true, focus: to.focus || "heading" });
    if (to.focus === "box" && document.activeElement.select) document.activeElement.select();
    // Back on the button that was pressed, so that moving something three
    // places is three presses.
    var again = to.does && inside.querySelector('.change-acts [data-does="' + to.does + '"]');
    if (again) again.focus({ preventScroll: true });
    if (to.show) { see(to.n); glow(to.n); }
  }

  // found gives what could not be saved the place it has now, by which its box
  // is known when it is opened again.
  function found() {
    Object.keys(waiting).forEach(function (k) {
      var w = waiting[k], path = state.moved && w.sent === null && w.f.at !== state.drawn && state.moved[w.f.path], now = path && field(path);
      if (!now || w.clash === "gone" || w.refused === undefined && !w.clash || keyOf(now) !== k && keyOf(now) in waiting) return;
      delete waiting[k];
      now.value = w.was;
      w.f = now;
      waiting[keyOf(now)] = w;
    });
  }

  // goOn is the next thing to do for somebody who is filling the page in: a
  // sentence that lost its end, or the next thing asked for.
  function goOn(loose, drawn, onPage, rest) {
    loose = loose.filter(function (l) { return field(l.path) && says(field(l.path)).indexOf(l.says) >= 0; });
    var all = blanks(), ask = all.filter(function (b) { return rest && rest.indexOf(b.asks) >= 0; })[0] || all[0];
    if (loose.length) choose({ n: field(loose[0].path).n, path: loose[0].path, loose: loose }, { drawn: drawn, focus: "heading" });
    else choose(ask || null, { drawn: drawn, focus: ask ? "box" : "next", onPage: onPage });
  }

  function hands() {
    var at = document.activeElement;
    return (inside.contains(at) || clashes.contains(at)) && /^(INPUT|TEXTAREA|SELECT)$/.test(at.tagName) && unsaved();
  }
  // stay keeps the panel as it is over a page drawn again: what is chosen is
  // found on the new one. The list of the parts is made again, since it says
  // what is in them, with whoever was on a row of it on that row.
  function stay(was) {
    if (resting) {
      var row = document.activeElement.getAttribute("data-row");
      choose(null, { drawn: true });
      if (row) Array.prototype.some.call(inside.querySelectorAll("[data-row]"), function (b) { return b.getAttribute("data-row") === row && (b.focus({ preventScroll: true }), true); });
      return;
    }
    if (chosen && chosen.n >= 0) {
      var id = was.parts[chosen.n] && was.parts[chosen.n].id, n = -1;
      state.parts.forEach(function (p, i) { if (id && p.id === id && n < 0) n = i; });
      if (n < 0 && !id && part(chosen.n) && part(chosen.n).kind === was.parts[chosen.n].kind) n = chosen.n;
      if (chosen.path) chosen.path = n < 0 ? "" : state.moved && state.moved[chosen.path] || (part(n).turned ? "" : chosen.path.replace(/^sections\.\d+/, "sections." + n));
      chosen.n = n;
    }
    if (chosen) chosen.it = chosen.path ? itemOf(chosen.path) : null;
    // What was saved elsewhere since is in the boxes nobody is at.
    inside.querySelectorAll("input[type=text],textarea").forEach(function (e) {
      var now = e.of && !e.linked && e !== document.activeElement && !(keyOf(e.of) in waiting) && byKey(keyOf(e.of));
      if (now && e.value !== said0(now)) { e.value = said0(now); e.of.value = now.value; }
    });
    place();
  }
  // itemOf is where a value is on the page. What is in a picture is where the
  // picture is.
  function itemOf(path) { return items.filter(function (i) { return i.path === path && (!i.attr || /^(src|icon|alt)$/.test(i.attr)); })[0]; }

  // ---- Touching ------------------------------------------------------------

  function listen(d) {
    if (d.documentElement.classList.contains("qz-touch")) return;
    d.documentElement.classList.add("qz-touch");
    dress(d);
    // What is on the page is looked at here and not used: a link does not
    // leave, a form does not send. What opens and closes still does, so the
    // answer under a question can be reached.
    d.addEventListener("submit", function (e) { e.preventDefault(); }, true);
    ["pointerdown", "pointerover"].forEach(function (p) { d.addEventListener(p, function (e) { mouse = e.pointerType === "mouse"; }, true); });
    d.addEventListener("mousedown", function (e) {
      if (/^(INPUT|SELECT|TEXTAREA|BUTTON)$/.test(e.target.tagName)) e.preventDefault();
    }, true);
    d.addEventListener("dragstart", function (e) { e.preventDefault(); }, true);
    d.addEventListener("pointerdown", function (e) {
      spent = false;
      taken = e.button || !mouse || held || state.readonly || e.target.closest(".qz-grip") || typing && typing.host.contains(e.target) ? null : { x: e.clientX, y: e.clientY, on: e.target, id: e.pointerId };
    }, true);
    d.addEventListener("pointermove", function (e) {
      if (held && held.by) { held.x = e.clientX; held.y = e.clientY; }
      if (!taken || !(e.buttons & 1)) { taken = null; return; }
      if (Math.hypot(e.clientX - taken.x, e.clientY - taken.y) * size < 12) return;
      var from = taken, what = grabbed(from);
      taken = null;
      if (!what) return;
      from.on.setPointerCapture(from.id);
      lift(Object.assign(what, { x: e.clientX, y: e.clientY, by: from.on }));
    }, true);
    d.addEventListener("pointerup", function () { taken = null; if (held && held.by) drop(true); }, true);
    d.addEventListener("pointercancel", function () { taken = null; if (held && held.by) drop(false); }, true);
    d.addEventListener("click", function (e) {
      if (e.target.closest && e.target.closest(".qz-grip")) return;
      if (spent) { spent = false; e.preventDefault(); e.stopPropagation(); return; }
      if (typing && typing.host.contains(e.target)) { e.preventDefault(); return; }
      e.preventDefault();
      e.stopPropagation();
      var f = frame.getBoundingClientRect();
      last = { x: e.clientX * size + f.left, y: e.clientY * size + f.top, on: "the page" };
      var opens = e.target.closest("summary"), tab = e.target.closest("label");
      if (opens) opens.parentElement.open = true;
      if (tab && tab.control && tab.control.type === "radio") tab.control.checked = true;
      var hole = e.target.closest(".qz-blank"), it = hole && hole.of || touched(e.clientX, e.clientY, e.target);
      if (it) {
        choose({ n: partAt(it.from || it.host), path: it.path, it: it, asks: hole && hole.of && !state.readonly ? hole.asks : undefined },
          { touch: true, x: e.clientX, y: e.clientY, mouse: mouse && e.detail > 0, hole: hole });
        return;
      }
      var n = partAt(e.target);
      if (n >= 0) { choose({ n: n }, { focus: "heading" }); return; }
      elsewhere(e.target);
    }, true);
    d.addEventListener("mouseover", function (e) {
      if (!mouse || typing || held || !e.target.closest || e.target.closest(".qz-grip,.qz-ring")) return;
      var it = touched(e.clientX, e.clientY, e.target), n = partAt(e.target);
      ring("hover", it ? rects(it) : [], it ? it.path : "");
      // The handle is there as soon as the pointer is on a part.
      if (n !== over) { over = n; grips(); }
    });
    d.documentElement.addEventListener("mouseleave", function () { ring("hover", []); if (!held && over >= 0) { over = -1; grips(); } });
    d.addEventListener("dragover", carried);
    d.addEventListener("dragleave", function (e) { if (!e.relatedTarget) aimed(null); });
    d.addEventListener("drop", put_);
    d.addEventListener("keydown", keys);
    frame.contentWindow.addEventListener("resize", place);
    d.addEventListener("scroll", place, true);
    d.addEventListener("load", place, true);
  }

  // leadsTo is the page of this site a link opens, as it is called, or "".
  function pageOf(href) {
    var to = (href || "").replace(/[?#].*$/, "").replace(/^\/preview(?=\/|$)/, "").replace(/^\//, "").replace(/\/$/, "");
    if (!/^\//.test(href || "") || /^\/\//.test(href)) return null;
    return Array.prototype.filter.call(root.querySelector("[data-pick]").options, function (o) { return o.value === (to || "index"); })[0] || null;
  }
  // goThere goes to another page to change it, with what was typed here saved.
  function goThere(opt) {
    if (!opt || opt.value === page) return null;
    return el("button", { type: "button", "class": "btn-tonal change-to", on: { click: function () {
      keepAll().then(function () { location.href = "/change?page=" + encodeURIComponent(opt.value); });
    } } }, [icon("right"), "Go to this page", el("span", { text: opt.text })]);
  }
  function allParts() {
    return el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-text", text: "All parts", on: { click: function () { choose(null, { focus: true }); } } }));
  }

  // elsewhere is what is not kept on this page: what stands on every page, a
  // form, and what is written from a list or by the look of the site.
  function elsewhere(target) {
    var bar = target.closest("header,nav,footer"), block = target.closest("section,form"), form = block && (block.matches("form") ? block : block.querySelector("form"));
    var own = form && /^\/form\//.test(form.getAttribute("action") || ""), words = !bar && !own && Array.prototype.some.call(target.childNodes, function (n) { return n.nodeType === 3 && n.data.trim(); });
    // Beside everything, nothing is chosen any more.
    if (alone && !bar && !own && !words) { choose(null); return; }
    settle();
    keepAll();
    hush();
    moves++;
    turn();
    chosen = filling = null;
    resting = false;
    place();
    if (alone && bar) {
      var foot = !!target.closest("footer"), link = target.closest("a"), to = link && pageOf(link.getAttribute("href"));
      // The name of the web app stands there too, and leads to the first page.
      if (!foot && to && to.value === "index" && !link.closest("nav,ul")) {
        heading.textContent = "The name of your web app";
        show(goThere(to), el("p", { "class": "hint", text: "People see it at the top of every page." }),
          el("p", { "class": "actions" }, el("a", { "class": "btn btn-tonal", href: "/settings#s-site-name", text: "Change the name" })), allParts());
        heading.focus({ preventScroll: true });
        return;
      }
      heading.textContent = foot ? "The foot of every page" : "Links at the top";
      show(
        goThere(to),
        el("p", { "class": "hint", text: foot ? "It is kept in one place and is the same on every page." : "They are the same on every page." }),
        el("p", { "class": "actions" }, el("a", { "class": "btn btn-tonal", href: "/structure", text: foot ? "Change these links" : "Change the links at the top" })),
        allParts());
      heading.focus({ preventScroll: true });
      return;
    }
    heading.textContent = bar ? "This is on every page" : own ? "This is a form" : words ? "This is kept somewhere else" : "This is the page itself";
    show(
      words && state.each ? eachOf() : words && state.lists ? leads(SAME, state.lists) : null,
      words && (state.each || state.lists) ? null : el("p", { text: bar ? "The menu, the name and the foot of your site are changed in one place, and change on every page."
        : own ? "What it asks is kept with your forms" + (alone ? ". What people send is under Messages." : ", and what it says.")
        : words ? "These words are not written on this page. They come from a list, or from the look of your " + (alone ? "web app." : "site.") : "Touch words or a picture to change them." }),
      words && alone && !state.each && !state.lists ? changeUnder(onlyList()) : null,
      own ? el("p", {}, el("a", { "class": "btn btn-tonal", href: alone ? "/forms#your-forms" : "/forms", text: "Open your forms" })) : null,
      alone ? allParts() : wholeSite(), alone ? null : overview());
    heading.focus({ preventScroll: true });
  }

  // ---- Rings: what is chosen, drawn over the page -------------------------

  // The look of what is drawn over the page. It is put in from here, so the
  // page itself holds nothing of it and is what a visitor gets.
  // What moves by itself is still while it is being changed, and a bar that
  // stays in sight does not lie over what was chosen.
  var LOOK = "html.qz-touch *{animation:none!important}html.qz-touch header{position:static!important}html.qz-touch{cursor:default;scroll-behavior:auto!important;user-select:none}html.qz-touch a,html.qz-touch button,html.qz-touch summary,html.qz-touch label,html.qz-touch input{cursor:pointer}" +
    ".qz-ring{position:absolute;z-index:2147483000;pointer-events:none;box-sizing:border-box;border-radius:8px;outline:calc(3px*var(--qz,1)) solid #0b57d0;box-shadow:0 0 0 calc(5px*var(--qz,1)) #fff}" +
    ".qz-hover{outline:calc(2px*var(--qz,1)) dashed #0b57d0;box-shadow:none;background:rgb(11 87 208/.08)}" +
    ".qz-part{outline:calc(2px*var(--qz,1)) solid #7b4dff;outline-offset:-2px;box-shadow:inset 0 0 0 calc(4px*var(--qz,1)) #fff;border-radius:0}" +
    ".qz-glow{outline:4px solid #7b4dff;outline-offset:-4px;box-shadow:none;background:rgb(123 77 255/.14)}" +
    ".qz-lift{outline:none;box-shadow:none;background:rgb(123 77 255/.2);border-radius:0}" +
    ".qz-blank{outline:calc(1.5px*var(--qz,1)) dashed color-mix(in srgb,currentColor 60%,transparent);background:color-mix(in srgb,currentColor 7%,transparent);border-radius:.3em;padding:.05em .35em;margin:0 .1em;cursor:text!important;box-decoration-break:clone;-webkit-box-decoration-break:clone;text-decoration:none}" +
    ".qz-blank:hover{background:color-mix(in srgb,currentColor 14%,transparent)}.qz-now{outline-style:solid}" +
    ".qz-full{background:none}.qz-own{display:inline-block;max-width:100%;box-sizing:border-box}" +
    ".qz-typing{outline:none;cursor:text!important;min-width:1ch;user-select:text}" +
    ".qz-blank.qz-typing{display:inline-block;min-width:3ch;outline:calc(3px*var(--qz,1)) solid #0b57d0;box-shadow:0 0 0 calc(5px*var(--qz,1)) #fff;background:none}" +
    ".qz-blank.qz-typing:empty::before{content:attr(data-says);opacity:.75}" +
    ".qz-grip{position:absolute;z-index:2147483001;inset-inline-end:calc(8px*var(--qz,1));width:calc(44px*var(--qz,1));height:calc(44px*var(--qz,1));display:grid;place-items:center;border-radius:calc(14px*var(--qz,1));background:#7b4dff;color:#fff;font:700 calc(24px*var(--qz,1))/1 system-ui;cursor:grab;touch-action:none;user-select:none;box-shadow:0 0 0 calc(2px*var(--qz,1)) #fff,0 2px 8px rgb(0 0 0/.35)}" +
    ".qz-card{background:#0b57d0}.qz-drop{outline:calc(4px*var(--qz,1)) solid #7b4dff;outline-offset:2px;background:rgb(123 77 255/.14);box-shadow:none}" +
    ".qz-held{cursor:grabbing}.qz-carry,.qz-carry *{cursor:grabbing!important;user-select:none!important}" +
    ".qz-land{position:absolute;z-index:2147483001;inset-inline:calc(8px*var(--qz,1));height:calc(6px*var(--qz,1));border-radius:99px;background:#7b4dff;box-shadow:0 0 0 calc(2px*var(--qz,1)) #fff;pointer-events:none}" +
    ".qz-say{position:absolute;z-index:2147483002;pointer-events:none;box-sizing:border-box;max-width:min(90vw,calc(300px*var(--qz,1)));padding:calc(8px*var(--qz,1)) calc(14px*var(--qz,1));border-radius:calc(12px*var(--qz,1));background:#2b2930;color:#fff;font:500 calc(14px*var(--qz,1))/1.35 system-ui;box-shadow:0 2px 8px rgb(0 0 0/.35);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}" +
    "@media (prefers-reduced-motion:no-preference){.qz-hover,.qz-on,.qz-drop{transition:left .16s ease-out,top .16s ease-out,width .16s ease-out,height .16s ease-out}.qz-grip{animation:qz-in .16s ease-out!important}@keyframes qz-in{from{opacity:0;scale:.8}}}" +
    "@media (forced-colors:active){.qz-ring{outline-color:Highlight}.qz-blank{outline-color:CanvasText}.qz-grip,.qz-say{border:2px solid ButtonText}.qz-land{background:Highlight;forced-color-adjust:none}}";
  function dress(d) {
    try {
      var sheet = new d.defaultView.CSSStyleSheet();
      sheet.replaceSync(LOOK);
      d.adoptedStyleSheets = d.adoptedStyleSheets.concat(sheet);
    } catch (e) { /* An old browser shows no rings; the panel says what is chosen. */ }
  }

  var rings = {};
  function ring(kind, boxes, path) {
    var d = doc(), box = rings[kind];
    if (box && (box.ownerDocument !== d || !boxes.length)) { box.remove(); box = rings[kind] = null; }
    if (!d || !d.documentElement || !boxes.length) return;
    var w = d.defaultView, gap = kind === "on" || kind === "hover" ? 5 / size : 0;
    // Lines of one text are one thing.
    var r = Array.prototype.reduce.call(boxes, function (a, r) {
      return { left: Math.min(a.left, r.left), top: Math.min(a.top, r.top), right: Math.max(a.right, r.right), bottom: Math.max(a.bottom, r.bottom) };
    });
    // One ring for each kind, which goes from one thing to the next and is
    // seen to go.
    if (!box) {
      box = rings[kind] = d.createElement("div");
      box.className = "qz-ring qz-" + kind;
      box.setAttribute("aria-hidden", "true");
      d.documentElement.append(box);
    }
    var left = Math.max(0, r.left - gap);
    Object.assign(box.style, { left: left + w.scrollX + "px", top: r.top - gap + w.scrollY + "px",
      width: Math.min(r.right + gap, d.documentElement.clientWidth) - left + "px", height: r.bottom - r.top + 2 * gap + "px" });
    return box;
  }
  var placing = 0;
  function place() {
    if (placing) return;
    placing = requestAnimationFrame(function () {
      placing = 0;
      ring("hover", []);
      var box = chosen && chosen.n >= 0 ? around(chosen.n) : null;
      ring("part", box ? [box] : []);
      grips();
      // A place to be filled in has an edge of its own.
      ring("on", chosen && chosen.it && !(filling && holes(filling.about).length) ? rects(chosen.it) : []);
    });
  }
  function see(n) {
    var box = around(n), w = frame.contentWindow;
    if (n < 0) w.scrollTo({ top: 0, behavior: calm.matches ? "instant" : "smooth" });
    if (!box) return;
    if (box.top < 0 || box.top > w.innerHeight * .6) w.scrollTo({ top: w.scrollY + box.top - Math.min(80, w.innerHeight * .15), behavior: calm.matches ? "instant" : "smooth" });
  }
  // glow is the page saying "this is what changed".
  function glow(n) {
    var box = around(n);
    if (!box) return;
    ring("glow", [box]);
    var mine = rings.glow;
    rings.glow = null;
    if (!calm.matches && mine.animate) mine.animate([{ opacity: 1 }, { opacity: 1, offset: .4 }, { opacity: 0 }], { duration: 1400, easing: "ease-out", fill: "forwards" });
    setTimeout(function () { mine.remove(); }, 1500);
  }

  // ---- Dragging a part: one more way, never the only one -------------------

  // over is the part the pointer is on, and held what is being dragged. With a
  // mouse a part is pulled by anything on it as well, and a card by anything on
  // the card: taken is where the button went down, by is what was taken hold of,
  // and spent whether the press was for moving something and is not one on words.
  var held = null, over = -1, handles = {}, taken = null, spent = false, pulling = false;
  function grabbed(from) {
    var n = partAt(from.on), cards = n >= 0 ? cardsOf(n) : [], i = cards.findIndex(function (c) { return c && c.contains(from.on); });
    if (i >= 0 && cards.filter(Boolean).length > 1) {
      var p = part(n), start = "sections." + n + "." + p.kind + "." + p.list + "." + i + ".";
      return { n: n, card: { cards: cards, i: i, path: items.filter(function (it) { return !it.path.indexOf(start); })[0].path } };
    }
    return n >= 0 && count() > 1 ? { n: n } : null;
  }
  function grips() {
    var d = doc();
    if (held || !d || !d.documentElement) return;
    var n = mouse && over >= 0 && over < count() ? over : chosen && !filling ? chosen.n : -1, box = n >= 0 && !state.readonly && !(typing && typing.q) && count() > 1 ? around(n) : null;
    var top = box ? Math.max(box.top, 0) + 8 / size : 0;
    handle("part", box && box.bottom > 0 && { n: n, top: top, title: "Drag to move this part. Move up and Move down do the same." });
    // A card has one of its own while it is chosen.
    n = chosen && !state.readonly && !filling ? chosen.n : -1;
    var f = n >= 0 && chosen.path && field(chosen.path), cards = f && f.card ? cardsOf(n) : [], card = cards[f && f.card - 1];
    if (!card || cards.filter(Boolean).length < 2) { handle("card", null); return; }
    var at = card.getBoundingClientRect(), low = at.height < 72 / size, right = d.documentElement.clientWidth - at.right;
    // A row of a table has it at its end, beside what is written in it. It does
    // not lie over the handle of the part.
    var y = low ? (at.top + at.bottom) / 2 - 22 / size : at.top + 8 / size;
    right = low ? Math.max(2 / size, right - 48 / size) : right + 8 / size;
    if (box && right < 60 / size && Math.abs(y - top) < 48 / size) y = top + 48 / size;
    handle("card", { n: n, top: y, right: right, title: "Drag to move this " + part(n).entry.toLowerCase() + ". Move up and Move down do the same.", card: { cards: cards, i: f.card - 1, path: f.path } });
  }
  // handle shows one where it belongs, and is the same one wherever that is, so
  // that it is not taken away under the pointer that goes to it.
  function handle(kind, to) {
    var d = doc(), g = handles[kind];
    if (g && (!to || g.ownerDocument !== d)) { g.remove(); g = handles[kind] = null; }
    if (!to) return;
    if (!g) {
      g = handles[kind] = d.createElement("div");
      g.className = "qz-grip" + (kind === "card" ? " qz-card" : "");
      g.setAttribute("aria-hidden", "true");
      g.textContent = "⠿";
      d.documentElement.append(g);
      g.addEventListener("pointerdown", function (e) {
        if (e.button) return;
        e.preventDefault();
        g.setPointerCapture(e.pointerId);
        lift({ n: g.to.n, card: g.to.card, x: e.clientX, y: e.clientY, grip: g });
      });
      g.addEventListener("pointermove", function (e) { if (held && held.grip === g) { held.x = e.clientX; held.y = e.clientY; } });
      g.addEventListener("pointerup", function () { drop(true); });
      g.addEventListener("pointercancel", function () { drop(false); });
      g.addEventListener("lostpointercapture", function () { drop(false); });
    }
    g.to = to;
    g.title = to.title;
    g.style.top = to.top + d.defaultView.scrollY + "px";
    if (to.right !== undefined) { g.style.right = to.right + "px"; g.style.insetInlineStart = "auto"; }
  }
  // lift takes a part or a card up. Escape puts it back, wherever the keys go.
  function lift(what) {
    var d = doc();
    held = what;
    held.to = what.card ? what.card.i : what.n;
    held.drawn = state.drawn;
    held.frame = d.defaultView;
    held.frame.addEventListener("keydown", letBack, true);
    window.addEventListener("keydown", letBack, true);
    d.documentElement.classList.add("qz-carry");
    if (held.grip) held.grip.classList.add("qz-held"); else { handle("part", null); handle("card", null); }
    ring("hover", []);
    glide();
  }
  function letBack(e) {
    if (e.key !== "Escape" || !held) return;
    e.preventDefault();
    e.stopImmediatePropagation();
    spent = !!held.by;
    drop(false);
    tell("It stays where it was.");
  }
  // slots are the places between the parts, from above the first to below the
  // last: where the line goes, and which part comes after it.
  function slots() {
    var out = [], before = null, end = 0;
    for (var i = 0; i < count(); i++) {
      var b = around(i);
      if (!b) continue;
      out.push({ at: i, y: before ? (before.bottom + b.top) / 2 : b.top });
      before = b;
      end = i + 1;
    }
    if (before) out.push({ at: end, y: before.bottom });
    return out;
  }
  function nearest(y) {
    return slots().reduce(function (a, b) { return a && Math.abs(a.y - y) <= Math.abs(b.y - y) ? a : b; }, null);
  }
  // placed is a place between the parts in words.
  function placed(at, n) {
    return at === n || at === n + 1 ? "Here, where it was" : at <= 0 ? "First, above “" + nameOf(0) + "”" : (at >= count() ? "Last, below “" : "Below “") + nameOf(Math.min(at, count()) - 1) + "”";
  }
  // over the page, while something is dragged: a line where it will be, and
  // words beside the pointer. Both stay in sight.
  var signs = {};
  function sign(kind, words) {
    var d = doc(), e = signs[kind];
    if (e && (words === null || e.ownerDocument !== d)) { e.remove(); e = signs[kind] = null; }
    if (words === null || !d) return null;
    if (!e) {
      e = signs[kind] = d.createElement("div");
      e.className = "qz-" + kind;
      e.setAttribute("aria-hidden", "true");
      d.documentElement.append(e);
    }
    if (e.textContent !== words) e.textContent = words;
    return e;
  }
  function landAt(slot) {
    var w = doc().defaultView, e = sign("land", slot ? "" : null);
    if (e) e.style.top = Math.max(2 / size, Math.min(w.innerHeight - 8 / size, slot.y - 3 / size)) + w.scrollY + "px";
  }
  function sayAt(words, x, y) {
    var w = doc().defaultView, e = sign("say", words);
    if (!e) return;
    var wide = doc().documentElement.clientWidth - e.offsetWidth - 8 / size, high = w.innerHeight - e.offsetHeight - 8 / size;
    e.style.left = Math.max(8 / size, Math.min(wide, x - e.offsetWidth - 20 / size)) + w.scrollX + "px";
    e.style.top = Math.max(8 / size, Math.min(high, y + 20 / size)) + w.scrollY + "px";
  }
  // roll moves the page on by itself when something is held near its edge.
  function roll(y) {
    var w = doc().defaultView, edge = 70 / size, by = y < edge ? y - edge : y > w.innerHeight - edge ? y - w.innerHeight + edge : 0;
    if (by) w.scrollBy({ top: Math.max(-24, Math.min(24, by / 4)) / size, behavior: "instant" });
  }
  // cardsOf is what each card of a part is drawn in: the largest thing round
  // what it says that holds nothing of another card. A card that shares its
  // place with another has none, and is moved by the buttons.
  function cardsOf(n) {
    var p = part(n), own = [], start = p && p.list ? "sections." + n + "." + p.kind + "." + p.list + "." : "";
    if (!start || !(p.cards > 1)) return own;
    items.forEach(function (it) {
      if (it.path.indexOf(start)) return;
      var i = parseInt(it.path.slice(start.length), 10);
      (own[i] = own[i] || []).push(it.host);
    });
    if (own.filter(Boolean).length < 2) return [];
    return own.map(function (mine, i) {
      function shared(e) { return own.some(function (theirs, k) { return k !== i && theirs.some(function (h) { return e.contains(h); }); }); }
      var e = mine[0];
      if (shared(e)) return null;
      while (e.parentElement && !shared(e.parentElement)) e = e.parentElement;
      return e;
    });
  }
  // glide follows the hand: the line where it would land, and the page moving
  // under it at the edges. Where things are is asked anew each time, since the
  // page has moved.
  function glide() {
    if (!held) return;
    roll(held.y);
    if (held.grip) held.grip.style.top = held.y - 22 / size + held.frame.scrollY + "px";
    if (held.card) {
      var best = Infinity;
      held.card.cards.forEach(function (c, i) {
        var r = c && c.getBoundingClientRect();
        if (!r || !r.width) return;
        var far = Math.hypot(Math.max(r.left - held.x, 0, held.x - r.right), Math.max(r.top - held.y, 0, held.y - r.bottom));
        if (far < best) { best = far; held.to = i; held.box = r; }
      });
      if (held.box) ring("drop", [held.box]);
      sayAt(held.to === held.card.i ? "Here, where it was" : "In the place of “" + cardName(part(held.n), held.to + 1) + "”", held.x, held.y);
    } else {
      var slot = nearest(held.y), from = around(held.n);
      if (slot) held.to = slot.at > held.n ? slot.at - 1 : slot.at;
      ring("lift", from ? [from] : []);
      landAt(slot && held.to !== held.n ? slot : null);
      if (slot) sayAt(placed(slot.at, held.n), held.x, held.y);
    }
    requestAnimationFrame(glide);
  }
  function drop(put) {
    if (!held) return;
    var was = held, moved = was.to !== (was.card ? was.card.i : was.n);
    held = null;
    spent = spent || !!was.by && put && moved;
    was.frame.removeEventListener("keydown", letBack, true);
    window.removeEventListener("keydown", letBack, true);
    was.frame.document.documentElement.classList.remove("qz-carry");
    if (was.grip) was.grip.classList.remove("qz-held");
    sign("land", null);
    sign("say", null);
    ring("drop", []);
    ring("lift", []);
    over = -1;
    // Words that were open on the page are saved first: it is drawn again.
    if (put) left();
    if (was.card) {
      if (put && moved) act({ "do": "to", path: was.card.path, to: was.to, drawn: was.drawn }, function (a) {
        return { n: a.at, path: was.card.path.replace(/^(sections\.)\d+(\.[a-z_]+\.[a-z_]+\.)\d+/, "$1" + a.at + "$2" + was.to), show: true };
      });
      else place();
    } else if (put && moved) act({ "do": "to", path: "sections." + was.n, to: was.to, drawn: was.drawn });
    else place();
    goesOn();
  }

  // pullable lets a row of the list of parts be pulled to another place. With a
  // finger it is the handle that is pulled, for the list itself is moved with
  // one.
  function pullable(list) {
    var pull = null, line = el("li", { "class": "change-land", "aria-hidden": "true" });
    function rows() { return Array.prototype.filter.call(list.querySelectorAll("[data-n]"), function (r) { return Number(r.getAttribute("data-n")) >= 0; }); }
    function put(way) {
      var was = pull;
      pull = null;
      pulling = false;
      window.removeEventListener("keydown", back, true);
      if (!was || !was.on) return;
      line.remove();
      was.row.classList.remove("pulled");
      list.classList.remove("pulling");
      if (way && was.to !== was.n) act({ "do": "to", path: "sections." + was.n, to: was.to }, function (a) { return { see: a.at }; });
      goesOn();
    }
    function back(e) {
      if (e.key !== "Escape" || !pull || !pull.on) return;
      e.preventDefault();
      e.stopImmediatePropagation();
      put(false);
      tell("It stays where it was.");
    }
    function follow() {
      if (!pull || !pull.on) return;
      var b = panel.getBoundingClientRect(), best = Infinity, at = 0, y = 0, top = list.getBoundingClientRect().top;
      var by = pull.y < b.top + 48 ? pull.y - b.top - 48 : Math.max(0, pull.y - b.bottom + 48);
      panel.scrollTop += Math.max(-32, Math.min(32, by / 2));
      rows().forEach(function (r, i) {
        var q = r.getBoundingClientRect();
        [[q.top - 3, i], [q.bottom + 3, i + 1]].forEach(function (edge) { var far = Math.abs(edge[0] - pull.y); if (far < best) { best = far; at = edge[1]; y = edge[0]; } });
      });
      pull.to = at > pull.n ? at - 1 : at;
      line.style.top = y - top - 2 + "px";
      line.hidden = pull.to === pull.n;
      requestAnimationFrame(follow);
    }
    list.addEventListener("pointerdown", function (e) {
      var row = e.target.closest("[data-n]"), n = row ? Number(row.getAttribute("data-n")) : -1;
      if (n < 0 || e.button || count() < 2 || state.readonly || e.pointerType !== "mouse" && !e.target.closest(".change-pull")) return;
      pull = { n: n, to: n, row: row, x: e.clientX, y: e.clientY, from: e.clientY, side: e.clientX, id: e.pointerId };
      window.addEventListener("keydown", back, true);
    });
    list.addEventListener("pointermove", function (e) {
      if (!pull) return;
      pull.y = e.clientY;
      if (pull.on || Math.hypot(pull.y - pull.from, e.clientX - pull.side) < 6) return;
      pull.on = pulling = true;
      list.setPointerCapture(pull.id);
      pull.row.classList.add("pulled");
      list.classList.add("pulling");
      list.append(line);
      follow();
    });
    list.addEventListener("pointerup", function () { if (pull && pull.on) { dragged = performance.now(); put(true); } else put(false); });
    list.addEventListener("pointercancel", function () { put(false); });
    list.addEventListener("dragstart", function (e) { e.preventDefault(); });
    return list;
  }
  // A row that was pulled was not pressed.
  var dragged = -9999;

  // ---- A photo from the computer, dropped on the page -----------------------

  // aim is where a picture goes that is let go here: in the place of the picture
  // under the pointer, in the empty place of a part, or between two parts.
  function aim(x, y, target, many) {
    var best = null, least = Infinity, n = partAt(target), box = n >= 0 && around(n), slot = nearest(y);
    items.forEach(function (it) {
      var f = it.attr === "src" && field(it.path);
      if (!f || f.kind !== "picture") return;
      rects(it).forEach(function (r) {
        if (x >= r.left && x <= r.right && y >= r.top && y <= r.bottom && r.width * r.height < least) { least = r.width * r.height; best = { f: f, box: r, says: "In the place of this picture" }; }
      });
    });
    if (best && !many) return best;
    if (!many && !target.closest("header,footer")) {
      var empty = fieldsOf(n).filter(function (f) { return f.kind === "picture" && !f.look && !f.value; })[0];
      var top = n < 0 && slots()[0], host = n < 0 && target.closest("section");
      if (n < 0 && host && (!top || y < top.y)) box = host.getBoundingClientRect();
      var edge = box ? Math.min(60 / size, (box.bottom - box.top) / 4) : 0;
      if (empty && box && y > box.top + edge && y < box.bottom - edge) return { f: empty, box: box, says: n < 0 ? "The picture at the top" : "The picture of “" + nameOf(n) + "”" };
    }
    return { slot: slot || { at: 0, y: y }, says: placed(slot ? slot.at : 0, -9) };
  }
  function aimed(to, x, y) {
    ring("drop", to && to.box ? [to.box] : []);
    landAt(to && to.slot || null);
    sayAt(to ? to.says : null, x, y);
  }
  function files(e) { return Array.prototype.indexOf.call(e.dataTransfer.types, "Files") >= 0; }
  function carried(e) {
    if (!files(e)) return;
    e.preventDefault();
    if (state.readonly) { e.dataTransfer.dropEffect = "none"; return; }
    e.dataTransfer.dropEffect = "copy";
    ring("hover", []);
    roll(e.clientY);
    aimed(aim(e.clientX, e.clientY, e.target, e.dataTransfer.items.length > 1), e.clientX, e.clientY);
  }
  function put_(e) {
    if (!files(e)) return;
    e.preventDefault();
    e.stopPropagation();
    aimed(null);
    var list = photos(e.dataTransfer.files);
    if (state.readonly || !list.length) return;
    var to = aim(e.clientX, e.clientY, e.target, list.length > 1), at = state.drawn;
    left();
    settle();
    bring(list).then(function (ids) { if (ids.length) placePictures(ids, to, at); });
  }
  // photos are the pictures among files. A letter or a film is not brought in to
  // be refused afterwards.
  function photos(files) {
    var all = Array.prototype.slice.call(files), out = all.filter(function (f) { return /^image\//.test(f.type) || !f.type && /\.(jpe?g|png|gif|webp|avif|hei[cf])$/i.test(f.name); });
    var not = all.filter(function (f) { return out.indexOf(f) < 0; })[0];
    if (not) tell("“" + not.name + "” is no picture. A photo or a drawing goes here, as JPG or PNG.", true);
    return out;
  }
  // lighter is a picture that is too heavy to be taken in, made smaller here:
  // whoever has a very good camera is not asked how that is done.
  function lighter(file) {
    if (file.size < 20e6) return Promise.resolve(file);
    return createImageBitmap(file).then(function (b) {
      var by = Math.min(1, 4096 / Math.max(b.width, b.height)), c = el("canvas", { width: Math.round(b.width * by), height: Math.round(b.height * by) }), pen = c.getContext("2d");
      pen.fillStyle = "#fff";
      pen.fillRect(0, 0, c.width, c.height);
      pen.drawImage(b, 0, 0, c.width, c.height);
      b.close();
      return new Promise(function (done) { c.toBlob(done, "image/jpeg", .9); });
    }).then(function (less) { return less ? new File([less], file.name.replace(/\.\w+$/, "") + ".jpg", { type: "image/jpeg" }) : file; }, function () { return file; });
  }
  // bring takes pictures in, one after another: they are made smaller where they
  // are too large, and where they were taken is taken out of them.
  function bring(list) {
    var ids = [], wrongs = [], turnOf = Promise.resolve();
    sending++;
    panel.setAttribute("aria-busy", "true");
    list.forEach(function (file, i) {
      turnOf = turnOf.then(function () {
        tell(list.length > 1 ? "Bringing in picture " + (i + 1) + " of " + list.length + "…" : "Bringing the picture in…", false);
        var body = new FormData();
        return lighter(file).then(function (less) {
          body.append("file", less);
          body.append("later", "1");
          return fetch("/media/upload", { method: "POST", body: body, credentials: "same-origin", redirect: "manual", headers: { "X-Quilzo-Change": "1" } });
        }).then(function (r) { return r.json(); }).then(function (a) { if (a.error) throw a; if (ids.indexOf(a.id) < 0) ids.push(a.id); })
          .catch(function (a) { wrongs.push(a && a.error || "“" + file.name + "” could not be brought in. Try once more."); });
      });
    });
    return turnOf.then(function () {
      sending--;
      panel.removeAttribute("aria-busy");
      if (wrongs.length) setTimeout(function () { tell(wrongs[0], true); }, ids.length ? 1500 : 0);
      return ids;
    });
  }
  function placePictures(ids, to, drawn) {
    function then(a) { return { n: a.at, asks: a.asks, show: true }; }
    if (to.f) act({ "do": "picture", path: to.f.path, drawn: drawn, was: to.f.value || "", value: "/media/" + ids[0] }, then);
    else act({ "do": "add", path: to.slot.at > 0 ? "sections." + (to.slot.at - 1) : "", drawn: drawn, kind: "gallery", pictures: ids.join(" ") }, then);
  }
  // Dropped beside the page, a file would be opened by the browser in the place
  // of everything. There it is the picture that is chosen, if one is.
  function beside(e) { return files(e) && !e.target.closest("input[type=file]"); }
  window.addEventListener("dragover", function (e) { if (beside(e)) { e.preventDefault(); e.dataTransfer.dropEffect = state && !state.readonly ? "copy" : "none"; } });
  window.addEventListener("drop", function (e) {
    if (!beside(e)) return;
    e.preventDefault();
    var f = chosen && chosen.path && field(chosen.path), list = f && f.kind === "picture" && panel.contains(e.target) ? photos(e.dataTransfer.files).slice(0, 1) : null;
    if (!list) tell("Drop the picture on the page, where you want it.", true);
    else if (list.length) bring(list).then(function (ids) { if (ids.length) placePictures(ids, { f: f }, f.at); });
  });
  // What is on this screen is not pulled about: a picture of it would be taken
  // for a photo from the computer.
  root.addEventListener("dragstart", function (e) { if (e.target.closest && e.target.closest("img,a")) e.preventDefault(); });

  // ---- Choosing ------------------------------------------------------------

  // choose shows something in the panel: a value, a part, or every part.
  function choose(what, how) {
    how = how || {};
    var had = inside.contains(document.activeElement);
    settle();
    keepAll();
    if (!how.drawn) { moves++; turn(); hush(); }
    chosen = what;
    filling = null;
    resting = !what;
    if (!what) {
      heading.textContent = "Press what you want to change";
      var hint = el("p", { "class": "hint", text: "Press any words or picture on the page. Or choose a part here." });
      // On a telephone the page has the room until the list is asked for.
      if (small.matches && !state.readonly) show(el("details", { "class": "change-more", open: listed, on: { toggle: function () { if (listed !== this.open) turn(); listed = this.open; } } },
        [el("summary", { text: "All parts of the page" }), toFill(), eachOf(), overview(), oneMorePart(), theRest()]));
      else if (alone) show(toFill(), eachOf(), bare() ? null : el("h3", { text: "Parts of this page" }), bare() ? null : overview(), oneMorePart(), theRest());
      else show(hint, toFill(), overview(), wholeSite());
      place();
      // Who filled in the last thing here is at the button that goes on.
      var goes = how.focus === "next" && inside.querySelector("[data-row=next]");
      if (how.focus || had) (goes && goes.checkVisibility() ? goes : heading).focus({ preventScroll: true });
      return;
    }
    if (what.path && !what.it) what.it = itemOf(what.path);
    var f = what.path && field(what.path);
    // Words with a blank in them: the blank is what is asked for, and the rest
    // is written already.
    if (f && !what.asks && !what.whole && !what.loose && !state.readonly) what.asks = asked(says(f))[0];
    if (f && what.loose) showLoose(what, f); else if (f && what.asks) showAsk(what, f); else if (f) showValue(what, f); else showPart(what.n);
    place();
    panel.scrollTop = 0;
    if (!calm.matches && !how.quiet && inside.animate) inside.animate([{ opacity: 0, transform: "translateY(6px)" }, { opacity: 1, transform: "none" }], { duration: 180, easing: "ease-out" });
    if (how.quiet) return;
    // The place on the page that the question is about is written in there too.
    var hole = filling ? how.hole || holes(filling.about)[0] : null;
    if (!how.touch && (hole || what.it)) middle(hole || what.it.host);
    if (hole && (how.hole && how.mouse || how.onPage) && filling.qs.some(function (q) { return q.asks === hole.asks; })) { typeGap(hole, filling); return; }
    var box = f && (inside.querySelector("[aria-invalid=true]") || inside.querySelector("input,textarea,select,button"));
    if (how.mouse && f && !filling && !what.loose && what.it && !what.it.attr && asDrawn(what.it, f) && !state.readonly) { typeOn(what.it, f, how); return; }
    // A finger that touched words may only have meant to move them, and a
    // keyboard coming up would hide half the page: the box is there to touch.
    var on = box && (how.focus === "box" || how.touch && mouse) ? box : heading;
    on.focus({ preventScroll: true });
    if (!how.touch || mouse) inSight(on.closest(".change-field") || on);
  }
  // middle shows something in the middle of the page, and moves nothing but the
  // page: this screen has what is asked for on it.
  function middle(host) {
    var w = frame.contentWindow, b = host.getBoundingClientRect();
    w.scrollTo({ top: w.scrollY + b.top - Math.max(16, (w.innerHeight - b.height) / 2), behavior: calm.matches ? "instant" : "smooth" });
  }
  // inSight brings what was opened into the window, which with large letters is
  // shorter than the page and the panel together.
  function inSight(e) {
    var b = e.getBoundingClientRect(), p = panel.getBoundingClientRect();
    if (b.top >= Math.max(0, p.top) && b.bottom <= Math.min(window.innerHeight, p.bottom)) return;
    e.scrollIntoView({ block: "center", behavior: "instant" });
  }

  // showLoose asks about a sentence that lost a part of itself.
  function showLoose(what, f) {
    var l = what.loose[0], rest = what.loose.slice(1);
    heading.textContent = "Does this still read well?";
    show(
      el("p", { "class": "hint", text: "Something was left out of it. " + where(what.n) + "." }),
      el("blockquote", { "class": "change-ask", dir: "auto", text: l.says }),
      el("p", { "class": "actions" }, [
        l.more ? el("button", { type: "button", text: "Take the sentence away", on: { click: function () {
          var now = says(f), at = now.indexOf(l.says), before = now.slice(0, at), after = now.slice(at + l.says.length);
          // The space between two sentences goes with one of them.
          if (/[ \t]$/.test(before)) before = before.replace(/[ \t]+$/, ""); else after = after.replace(/^[ \t]+/, "");
          act({ "do": "words", path: f.path, drawn: f.at, was: f.value, value: (before + after).trim(), redraw: "1" }, function () { return { next: true, loose: rest }; });
        } } }) : null,
        el("button", { type: "button", "class": l.more ? "btn-tonal" : "", text: "Yes, keep it so", on: { click: function () { goOn(rest); } } }),
        el("button", { type: "button", "class": "btn-text", text: "Write it another way", on: { click: function () { choose({ n: what.n, path: f.path, whole: true }, { focus: "box" }); } } })]));
  }

  // showValue is one thing: what it says, and what can be done with it.
  function showValue(what, f) {
    var p = part(what.n), with_ = [f];
    // What belongs together is shown together: a button's words and where it
    // goes, a picture and its words.
    var stem = f.path.replace(/(_label|_href)$/, "");
    fieldsOf(what.n).forEach(function (o) {
      if (o.path === f.path) return;
      if (stem !== f.path && o.path.replace(/(_label|_href)$/, "") === stem || f.kind === "picture" && o.path === f.alt) with_.push(o);
    });
    var over = !f.look && what.it && what.it.host.closest("a") && items.filter(function (i) { return i.attr === "href" && i.host === what.it.host.closest("a"); })[0];
    if (over && !with_.some(function (o) { return o.path === over.path; }) && field(over.path)) with_.push(field(over.path));
    heading.textContent = f.label;
    // A link on the page is pressed to change its words, and leads on from here.
    var to = with_.filter(function (o) { return o.kind === "link"; })[0], row = f.card && p && p.list;
    show(
      naming("p", { "class": "hint" }, function () { return where(what.n); }),
      shared(p),
      to ? goThere(pageOf(says(to))) : null,
      el("div", { "class": "change-fields" }, with_.map(box)),
      el("p", { "class": "actions" }, [el("button", { type: "button", text: "Done", on: { click: function () { keepAll(); choose(null, { focus: true }); } } }),
        row ? oneMore(p, f.n, f.card) : null]),
      p ? fold("More", [smaller(f, p), el("p", { "class": "actions" }, naming("button", { type: "button", "class": "btn-tonal", on: { click: function () { choose({ n: what.n }, { focus: "heading" }); } } }, function () { return "The whole part: " + nameOf(what.n); }))], what.whole) : null);
    // One box alone is called by the heading over it.
    var only = with_.length === 1 && inside.querySelector(".change-fields label, .change-fields .change-label");
    if (only) only.classList.add("visually-hidden");
  }
  // fold keeps what is wanted now and then behind a word.
  function fold(title, inner, open) {
    return el("details", { "class": "change-fold", open: !!open, on: { toggle: function () { if (resting) restOpen = this.open; } } }, [el("summary", {}, [title, el("span", { "class": "chev" }, icon("expand_more"))])].concat(inner));
  }
  // oneMore adds a card or a row like the one it stands by, or the last, and
  // has its first words chosen to be written over.
  function oneMore(p, n, card) {
    if (state.readonly || !p.cards) return null;
    return el("button", { type: "button", "class": "btn-tonal", "data-does": "one more", on: { click: function () {
      var path = "sections." + n + "." + p.kind + "." + p.list + "." + ((card || p.cards) - 1) + ".x", first = null;
      act({ "do": "copy", path: path }, function (a) {
        var start = "sections." + a.at + "." + p.kind + "." + p.list + ".";
        fieldsOf(n).forEach(function (f) { if (!first && f.card === (card || p.cards) && !f.look && (f.kind === "words" || f.kind === "long")) first = f.path.split(".").slice(5).join("."); });
        return { n: a.at, path: start + (card || p.cards) + "." + first, focus: "box", show: true };
      });
    } } }, [icon("add"), "Add one more"]);
  }

  // smaller are the things done to less than a part: the line of a card, the
  // column of a table, the card.
  function smaller(f, p) {
    var out = el("div"), m = /\.(columns|cells)\.(\d+)$/.exec(f.path), l = !m && f.card && /^(sections\.\d+\.[a-z_]+\.[a-z_]+\.\d+\.[a-z_]+)\.(\d+)$/.exec(f.path);
    if (l) out.append(acts("This line", f.path, "line", Number(l[2]) + 1, linesIn(f.n, l[1])) || "");
    if (f.card) out.append(acts(p.titles && p.titles[f.card - 1] ? "“" + p.titles[f.card - 1] + "”" : "This " + p.entry.toLowerCase(), f.path, "card", f.card, p.cards) || "", oneMoreLine(p, f.n, f.card) || "");
    if (m) out.append(acts("This column", f.path, "column", Number(m[2]) + 1, p.columns) || "");
    return out;
  }
  // more leads to what can be done to less than a part, for somebody who uses
  // the panel and not the page: a press on the words there does the same.
  function more(f, of) {
    if (state.readonly) return null;
    var says = "Move, copy or take away: " + of;
    return el("button", { type: "button", "class": "btn-text change-more-of", title: says, "data-row": "more " + f.path, on: { click: function () { choose({ n: f.n, path: f.path, whole: true }, { focus: "heading" }); } } },
      [icon("more"), el("span", { "class": "visually-hidden", text: says })]);
  }
  function linesIn(n, list) { return fieldsOf(n).filter(function (f) { return f.path.replace(/\.\d+$/, "") === list; }).length; }
  // oneMoreLine is for a card whose kind has lines, also when this one has none.
  function oneMoreLine(p, n, card) {
    if (!p.lines || state.readonly) return null;
    var list = ["sections", n, p.kind, p.list, card - 1, p.lines].join(".");
    return el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-tonal", on: { click: function () {
      act({ "do": "line", path: list }, function (a) { return { n: a.at, path: list.replace(/^sections\.\d+/, "sections." + a.at) + "." + linesIn(n, list), focus: "box" }; });
    } } }, [icon("add"), "One more line", el("span", { "class": "visually-hidden", text: " in " + p.entry.toLowerCase() + " " + card })]));
  }

  // showAsk asks for one thing only the owner knows, beside the words it goes
  // into, or for the days of the opening hours together. What is written here is
  // seen on the page in every place it goes to, and the other way round.
  function showAsk(what, f) {
    var group = askOf(what.asks), hours = group === HOURS && days().length ? days() : null, picture = isPicture(group);
    var b = blanks().filter(function (b) { return b.asks === group; })[0] || { places: 1 }, all = !blank(f) && !hours, shows = [];
    var why = el("p", { id: "b-ask-e", "class": "hint bad", hidden: true });
    var qs = (hours || [{ asks: group, days: asking(group) }]).map(function (h, i) {
      var phone = /phone/i.test(h.asks), mail = /mail/i.test(h.asks), id = "b-ask" + (i ? "-" + i : "");
      // The box grows with what is in it, so that a sentence is read to its end.
      var input = el(hours || phone || mail ? "input" : "textarea", { id: id, type: hours || phone || mail ? "text" : null, rows: picture ? 2 : 1, "class": "grows", dir: "auto", "aria-describedby": "b-ask-h b-ask-e",
        inputmode: phone ? "tel" : mail ? "email" : null, autocomplete: phone ? "tel" : mail ? "email" : "off" });
      input.value = tried[h.asks] || "";
      input.addEventListener("input", function () {
        why.hidden = true;
        input.removeAttribute("aria-invalid");
        shows.forEach(function (m) { m.textContent = input.value || h.asks; });
        pour(h.asks, input.value);
      });
      input.addEventListener("keydown", function (e) {
        if (e.key === "Enter" && !e.isComposing && !e.shiftKey) { e.preventDefault(); ask.put(); }
        // Half an answer is not one: it is let go, and nothing is filled in.
        if (e.key === "Escape" && input.value) { e.stopPropagation(); e.preventDefault(); ask.let(q); }
      });
      var q = { asks: h.asks, label: h.days, input: input, lines: f.kind === "long" };
      return q;
    });
    var ask = { qs: qs, why: why, hours: !!hours, about: hours ? hours.map(function (h) { return h.asks; }).concat(HOURS) : [group] };
    ask.put = function () {
      var empty = qs.filter(function (q) { return !q.input.value.trim(); })[0];
      if (!empty) { fill(ask, qs, true); return; }
      // With one day written the next one is asked for, and not refused.
      if (!hours || qs.every(function (q) { return !q.input.value.trim(); })) {
        why.textContent = hours ? "Write the hours first, or leave them out." : "Write it here first, or leave it out.";
        why.hidden = false;
      }
      empty.input.focus();
    };
    ask.let = function (q) {
      delete tried[q.asks];
      q.sent = undefined;
      q.input.value = "";
      q.input.dispatchEvent(new Event("input"));
      tell("What you wrote is let go. Nothing was filled in.");
    };
    var photo = picture && fieldsOf(what.n).filter(function (o) { return o.alt === f.path; })[0], pic = photo && /^\/?media\/([0-9a-f]+)/.exec(photo.value || "");
    heading.textContent = asking(group);
    show(
      el("p", { "class": "hint", id: "b-ask-h", text: picture ? "One sentence, for people who cannot see it. “Two women laughing over a cup of tea.”"
        : hours ? "For instance “7 to 2”. Write “closed” for a day you are shut."
        : alone ? "Only you know this. Write it once: it goes everywhere it belongs."
        : "Only you know this." + (b.places > 1 ? " It goes in " + b.places + " places on this page." : "") + " " + where(what.n) + "." }),
      pic ? el("img", { "class": "change-pic", src: "/media/file/" + pic[1], alt: "" }) : null,
      el("div", { "class": "change-field" }, qs.reduce(function (out, q) {
        return out.concat(el("label", { "for": q.input.id, "class": hours ? null : "visually-hidden", text: q.label }), q.input);
      }, []).concat(why)),
      all && !picture ? el("blockquote", { "class": "change-ask", dir: "auto" }, says(f).split(GAPS).map(function (w, i) {
        if (!(i % 2)) return w;
        var asks = w.slice(2, -2).trim(), m = el("mark", { text: asks === group && qs[0].input.value || asks });
        if (asks === group) shows.push(m);
        return m;
      })) : null,
      el("p", { "class": "actions" }, [el("button", { type: "button", text: "Put it in", on: { click: ask.put } }),
        el("button", { type: "button", "class": "btn-text", text: picture ? "It is only decoration" : hours ? "Leave the hours out" : "Leave this out", on: { click: function () { qs.forEach(function (q) { q.input.value = ""; }); fill(ask, qs, true, true); } } })]),
      el("p", { "class": "actions" }, [all && !picture ? el("button", { type: "button", "class": "btn-text", text: "Change all of these words", on: { click: function () { choose({ n: what.n, path: f.path, whole: true }, { focus: "box" }); } } }) : null,
        el("button", { type: "button", "class": "btn-text", text: picture ? "Later" : "All parts", on: { click: function () { choose(null, { focus: true }); } } })]));
    filling = ask;
    qs.forEach(function (q) { if (q.input.value) pour(q.asks, q.input.value); });
    place();
  }

  function where(n) {
    return n < 0 ? "At the top of the page" : "Part " + (n + 1) + " of " + count() + ": " + nameOf(n);
  }
  // naming is a line of the panel with a part's name in it, which is another
  // one as soon as other words are written over the part.
  function naming(tag, made, names) {
    var e = el(tag, made);
    e.dataset.names = "";
    e.names = names;
    e.textContent = names();
    return e;
  }
  function shared(p) {
    return p && p.shared ? el("p", { "class": "notice", text: "This part is shown on " + p.uses + (p.uses === 1 ? " page" : " pages") + ". Its words change on all of them." }) : null;
  }

  // showPart is a part as a whole: moved, copied, taken away, and every word
  // in it in reading order.
  function showPart(n) {
    var p = part(n), fields = fieldsOf(n).filter(function (f) { return n >= 0 || !alone || !aboutIt(f); }), looks = fields.filter(function (f) { return f.look; }), card = 0, out = [];
    heading.textContent = nameOf(n);
    fields.filter(function (f) { return !f.look; }).forEach(function (f) {
      // A card of one box needs no heading that says what is in the box.
      var lone = alone && p && f.card && fields.filter(function (g) { return g.card === f.card; }).length === 1;
      if (p && f.card && f.card !== card) {
        if (card) out.push(oneMoreLine(p, n, card));
        card = f.card;
        if (!lone) out.push(el("div", { "class": "change-card" }, [el("h3", { text: cardName(p, card) }), more(f, p.titles && p.titles[card - 1] || p.entry.toLowerCase() + " " + card)]));
      }
      var one = box(f), m = p && /\.columns\.(\d+)$/.exec(f.path), l = p && p.lines && f.card && new RegExp("\\." + p.lines + "\\.(\\d+)$").exec(f.path);
      if (m || l || lone) {
        one.classList.add("change-has-more");
        one.append(more(f, lone ? p.entry.toLowerCase() + " " + card : m ? "column " + (Number(m[1]) + 1) : "line " + (Number(l[1]) + 1) + " in " + p.entry.toLowerCase() + " " + f.card) || "");
      }
      out.push(one);
    });
    if (card) out.push(oneMoreLine(p, n, card));
    if (p && p.list) out.push(el("p", { "class": "actions" }, oneMore(p, n)));
    show(
      el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-text", text: "All parts", on: { click: function () { choose(null, { focus: true }); } } })),
      el("p", { "class": "hint", text: alone && p && p.called ? "Part " + (n + 1) + " of " + count() : where(n) }),
      shared(p),
      // What is not written on the page is changed where it is kept.
      p && p.from && alone ? leads(SAME, p) : null,
      p ? acts("The whole part", "sections." + n, "part", p.first ? 1 : 2, p.last ? 1 : 3) : null,
      state.readonly ? null : el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-tonal", on: { click: function () { adding(n); } } }, [icon("add"), n < 0 ? "Add something below the top" : "Add something below this"])),
      p && p.from && !alone ? el("p", {}, ["What it shows comes from another screen. ", el("a", { href: p.from, text: "Open " + (p.screen || "it") }), "."]) : null,
      el("div", { "class": "change-fields" }, out),
      looks.length ? el("details", {}, [el("summary", {}, ["How it looks", el("span", { "class": "chev" }, icon("expand_more"))]), el("div", { "class": "change-fields" }, looks.map(box))]) : null);
  }

  // toFill is what only the owner knows and the page still waits for.
  function toFill() {
    var all = blanks(), also = state.waits || [], more = also.reduce(function (n, w) { return n + w.n; }, 0);
    if (!all.length && !also.length || state.readonly) return null;
    function calls(w) { return w.page === "index" ? "The first page" : w.called || w.page; }
    // The site is published as a whole, so what other pages ask for counts.
    function others(most) {
      return [el("p", { "class": "actions" }, also.slice(0, most).map(function (w) { return el("a", { "class": "btn btn-tonal", href: "/change?page=" + encodeURIComponent(w.page), text: calls(w) + ": " + w.n }); })),
        also.length > most ? el("p", { "class": "hint", text: also.length === most + 1 ? "And one more page." : "And " + (also.length - most) + " more pages." }) : null];
    }
    if (!all.length && alone) return el("div", { "class": "change-fill" }, [el("h3", { text: "This page is filled in" }),
      el("p", { "class": "actions" }, el("a", { "class": "btn", "data-row": "next", href: "/change?fill=1&page=" + encodeURIComponent(also[0].page), text: "Go on with “" + calls(also[0]) + "”" })),
      el("p", { "class": "hint", text: more + " more to go" + (also.length > 1 ? ", on " + also.length + " pages." : ".") })]);
    if (!all.length) return el("div", { "class": "change-fill" }, [el("h3", { text: "This page is ready. Other pages ask for things only you know" }),
      el("p", { "class": "hint", text: "Your site can be published once they are filled in or left out." })].concat(others(6)));
    var title = el("h3", { text: all.length === 1 ? "One thing only you know" : all.length + " things only you know" });
    if (alone) return el("div", { "class": "change-fill" }, [title,
      el("p", { "class": "hint", text: big(all.slice(0, 3).map(function (b) { return b.asks === HOURS && days().length ? "when you are open" : b.asks; }).join(", ")) + (all.length > 3 ? " and " + (all.length - 3) + " more." : ".") }),
      el("p", { "class": "actions" }, el("button", { type: "button", "data-row": "fill", text: all.length === 1 ? "Fill it in" : "Fill them in", on: { click: function () { choose(blanks()[0], { focus: "box" }); } } })),
      also.length ? el("p", { "class": "hint", text: "Other pages ask for " + more + " more." }) : null]);
    return el("div", { "class": "change-fill" }, [title,
      also.length ? null : el("p", { "class": "hint", text: "The site can be published once they are filled in or left out." }),
      el("ul", { "class": "change-list" }, all.slice(0, 4).map(function (b) {
        return el("li", {}, el("button", { type: "button", "class": "change-go", "data-row": "fill " + b.asks, on: { click: function () { choose(b, { focus: "box" }); } } },
          el("strong", { text: asking(b.asks) })));
      })),
      all.length > 4 ? el("p", { "class": "hint", text: "And " + (all.length - 4) + " more after these." }) : null,
      also.length ? el("p", { "class": "hint", text: "Asked for on other pages too, before the site can be published:" }) : null].concat(also.length ? others(6) : []));
  }

  // overview is every part of the page, to go to without touching it.
  // leads is the way to the screen where something is kept.
  var SAME = "What it shows is kept in one place, and is the same everywhere.";
  function leads(says, to) {
    return el("div", { "class": "change-offer" }, [el("p", { text: says }), changeUnder(to)]);
  }
  function changeUnder(to) {
    return to && el("p", { "class": "actions" }, el("a", { "class": "btn", href: to.from, text: "Change it under “" + (to.screen || "its own screen") + "”" }));
  }
  // onlyList is the part whose list the page shows. A web app with a design of
  // its own does not say on the page where a part begins, so what was pressed
  // is in none, and it can be said where it is kept when that is one place.
  function onlyList() {
    var lists = state.parts.filter(function (p) { return p.kind === "listing" && p.from; });
    return lists.length && lists.every(function (p) { return p.from === lists[0].from; }) ? lists[0] : null;
  }
  // eachOf says what a page is that stands for every thing in a list, and bare
  // is whether that is all there is on it.
  function eachOf() { return state.each ? leads("Each thing in your list has a page like this one. What it says is kept in one place, and is the same everywhere.", state.each) : null; }
  function bare() { return !!state.each && !count(); }
  function overview() {
    var list = el("ol", { "class": "change-list" });
    for (var i = -1; i < count(); i++) (function (n) {
      list.append(el("li", {}, el("button", { type: "button", "class": "change-go", "data-row": "part " + n, "data-n": n, on: {
        click: function () { if (performance.now() - dragged < 300) return; choose({ n: n }, { focus: "heading" }); see(n); },
        mouseenter: function () { var b = n >= 0 && around(n); ring("hover", b ? [b] : []); },
        mouseleave: function () { ring("hover", []); }
      } }, [el("strong", { text: nameOf(n) }), el("span", { text: sample(n) }),
        n >= 0 && count() > 1 && !state.readonly ? el("i", { "class": "change-pull", "aria-hidden": "true", title: "Drag to move it", text: "⠿" }) : null])));
    })(i);
    return pullable(list);
  }
  function oneMorePart() {
    return state.readonly ? null : el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-tonal", on: { click: function () { adding(count() - 1); } } }, [icon("add"), "Add a part"]));
  }
  // aboutIt is whether a value is about the page and not on it.
  function aboutIt(f) { return f.path === "title" || f.path === "description" || !!f.kept; }
  // theRest is what one person wants now and then: the other screens, and what
  // is said of this page elsewhere than on it.
  function theRest() {
    var a = state.about;
    if (!a) return wholeSite();
    function about(what, value) { act({ "do": "about", what: what, value: value }, function () { return { quiet: true }; }); }
    var hide = el("input", { type: "checkbox", id: "c-hidden", checked: a.hidden, disabled: !!state.readonly, on: { change: function () { about("hidden", hide.checked ? "1" : ""); } } });
    var form = a.forms && a.forms.length ? el("select", { id: "c-form", disabled: !!state.readonly, on: { change: function () { about("form", form.value); } } },
      [el("option", { value: "", text: "No form" })].concat(a.forms.map(function (f) { return el("option", { value: f.Name, text: f.Title, selected: f.Name === a.form }); }))) : null;
    function boxes(kept) { return el("div", { "class": "change-fields" }, state.top.filter(function (f) { return aboutIt(f) && !f.kept === !kept && !blank(f); }).map(box)); }
    var kept = boxes(true);
    return fold("More", [wholeSite(),
      el("h3", { text: "This page in searches" }),
      boxes(false),
      el("p", { "class": "check" }, [hide, el("label", { "for": "c-hidden", text: "Leave this page out of searches" })]),
      form ? el("div", { "class": "change-field" }, [el("label", { "for": "c-form", text: "A form at the foot of this page" }), form]) : null]
      .concat(kept.firstChild ? [el("h3", { text: "Also kept with this page" }), el("p", { "class": "hint", text: "It came with the page. Some of it is not seen on it." }), kept] : []), restOpen);
  }
  var restOpen = false;
  function wholeSite() {
    var bar = root.querySelector("[data-whole]");
    return bar ? bar.content.cloneNode(true) : null;
  }

  // acts are the things done to a part, a card, a line or a column.
  function acts(title, path, of, at, most) {
    if (state.readonly) return null;
    var id = "c-acts-" + of, right = of === "column" && doc() && getComputedStyle(doc().documentElement).direction === "rtl";
    // The four stay where they are: one that would do nothing says so, and the
    // next press of the same finger is never another button. Alone it has no
    // place to go to, and there are two.
    var goes = at > 1 || at < most || !alone;
    function button(what, name, pic, danger, off) {
      return el("button", { type: "button", "class": danger ? "btn-text danger" : "btn-tonal", "aria-describedby": id, "data-does": of + " " + what, "aria-disabled": off ? "true" : null,
        on: { click: function () {
          if (off) { tell(off); return; }
          act({ "do": what, path: path, whole: of === "part" ? "1" : "", of: /line|column/.test(of) ? of : "" }, function (a) {
            if (of === "part") return { n: a.at, show: a.at >= 0, does: "part " + what };
            if (what === "remove") return { n: a.at, show: true };
            // Follow it to where it went.
            var to = at - 1 + (what === "up" ? -1 : 1), on = path.replace(/^sections\.\d+/, "sections." + a.at);
            on = of === "card" ? on.replace(/^(sections\.\d+\.[a-z_]+\.[a-z_]+\.)\d+/, "$1" + to) : on.replace(/\d+$/, to);
            return { n: a.at, does: of + " " + what, path: on };
          });
        } } }, [icon(pic), name]);
    }
    return el("div", { "class": "change-acts", role: "group", "aria-labelledby": id }, [
      el("h3", { id: id, "class": alone && of === "part" ? "visually-hidden" : null, text: title }),
      goes ? button("up", of !== "column" ? "Move up" : right ? "Move right" : "Move left", of === "column" ? (right ? "right" : "left") : "up", false, at > 1 ? "" : "It is the first already.") : null,
      goes ? button("down", of !== "column" ? "Move down" : right ? "Move left" : "Move right", of === "column" ? (right ? "left" : "right") : "down", false, at < most ? "" : "It is the last already.") : null,
      button("copy", "Another like it", "copy"),
      button("remove", "Take it away", "remove", true)
    ]);
  }

  // ---- Boxes ----------------------------------------------------------------

  function idOf(f) { return "b-" + f.path.replace(/\./g, "-"); }
  function wrong(f, why) {
    var input = document.getElementById(idOf(f)), at = document.getElementById(idOf(f) + "-e"), to = document.getElementById(idOf(f) + "-to"), k = keyOf(f);
    if (!input || !at) return;
    // Where a button goes is a list, and often a box beside it.
    if (to && !to.parentNode.hidden) input = to;
    at.textContent = why;
    at.hidden = !why;
    if (why && input.checkVisibility()) saidThere();
    if (why) input.setAttribute("aria-invalid", "true"); else input.removeAttribute("aria-invalid");
    var go = at.parentNode.querySelector(".change-let-go"), can = why && k in waiting && waiting[k].refused !== undefined;
    if (go) go.remove();
    if (can) at.after(el("p", { "class": "actions change-let-go" }, el("button", { type: "button", "class": "btn-text", text: "Let it go", "aria-label": "Let it go: " + f.label + " says again what it said", on: { click: function () { letGo(k); } } })));
  }
  // Said again beside a box that was made again.
  function stillWrong() {
    var k = refused(), f = k && byKey(k);
    if (f) wrong(f, waiting[k].why);
  }

  function box(f) {
    var out = drawnBox(f);
    out.querySelectorAll("input,textarea,select").forEach(function (e) { e.of = f; });
    return out;
  }
  function drawnBox(f) {
    var id = idOf(f), input;
    if (f.kind === "picture") return pictureBox(f, id);
    if (f.kind === "icon") return iconBox(f, id);
    if (f.choices && f.choices.length) return choiceBox(f, id);
    if (!state.readonly && !(blank(f) && !alone) && asked(says(f)).length && !(chosen && chosen.whole)) return gapBox(f);
    if (f.kind === "link") return linkBox(f, id);
    if (f.kind === "file") return el("div", { "class": "change-field" }, [el("p", { "class": "change-label", text: f.label }), el("p", {}, el("a", { href: "/change?view=list&page=" + encodeURIComponent(page), text: "Choose it on the list" }))]);
    // For one person a line of words grows too, so that all of it is read.
    var one = f.kind === "words" && alone;
    if (f.kind === "long" || one) input = el("textarea", { id: id, rows: one ? 1 : 3, "class": one ? "grows" : null });
    else input = el("input", { id: id, type: f.kind === "day" ? "date" : "text", inputmode: f.kind === "number" ? "decimal" : false });
    // What the page shows is what the box holds, whoever wrote it; a blank is
    // an empty box that says what goes in it.
    var w = waiting[keyOf(f)], out = null;
    if (w) w.f = f;
    input.value = showing(f);
    if (blank(f)) input.placeholder = blank(f).charAt(0).toUpperCase() + blank(f).slice(1);
    input.readOnly = !!state.readonly;
    // Whatever language it is written in, it is written from its own side.
    if (f.kind === "words" || f.kind === "long") input.dir = "auto";
    input.setAttribute("aria-describedby", id + "-e");
    var late = 0, start = began(f);
    input.addEventListener("focus", function () { start = began(f); });
    input.addEventListener("input", function () {
      if (one && input.value.indexOf("\n") >= 0) input.value = oneLine(input.value);
      if (out) out.hidden = !!input.value;
      wait(f, input.value);
      mirror(f, input.value);
      clearTimeout(late);
      // An emptied box is thought about, and saved when it is left.
      if (input.value) late = setTimeout(function () { keep(f); }, 4000);
    });
    input.addEventListener("change", function () { clearTimeout(late); wait(f, input.value); keep(f); });
    input.addEventListener("keydown", function (e) {
      if (e.key === "Enter" && !e.isComposing && f.kind !== "long") { e.preventDefault(); clearTimeout(late); wait(f, input.value); keep(f); }
      if (e.key === "Escape" && (keyOf(f) in waiting || says(f) !== start.value)) {
        e.stopPropagation();
        clearTimeout(late);
        input.value = cancel(f, start);
        mirror(f, input.value || f.value);
        tell("The words are as they were.");
      }
    });
    input.addEventListener("focus", function () { if (chosen && !chosen.it) lead(f); });
    var why = w && w.clash ? changedToo : "";
    if (why) input.setAttribute("aria-invalid", "true");
    if (blank(f) && !state.readonly) out = el("p", { "class": "actions", hidden: !!input.value }, el("button", { type: "button", "class": "btn-text", text: "Leave this out", on: { click: function () {
      act({ "do": "words", path: f.path, drawn: f.at, was: f.value, value: "" }, function (a) { return { n: chosen ? chosen.n : a.at, show: true }; });
    } } }));
    return el("div", { "class": "change-field" }, [labelOf(f, id), input, el("p", { id: id + "-e", "class": "hint bad", hidden: !why, text: why }), out]);
  }
  // labelOf leaves to the ear what the heading above says: which card it is in.
  function labelOf(f, id) {
    var cut = f.card && !f.named && chosen && !chosen.path ? f.label.indexOf(", ") + 2 : 0;
    return cut < 3 ? el("label", { "for": id, text: f.label })
      : el("label", { "for": id }, [el("span", { "class": "visually-hidden", text: f.label.slice(0, cut) }), big(f.label.slice(cut))]);
  }
  // gapBox is words with something in them that only the owner knows.
  function gapBox(f) {
    // For one person it is the box that stands on the page.
    if (alone && blank(f)) return el("div", { "class": "change-field" }, el("button", { type: "button", "class": "change-gap", text: isPicture(blank(f)) ? "Say what is in the picture" : big(askOf(blank(f)) === HOURS ? "when you are open" : short(blank(f), 60)),
      on: { click: function () { choose({ n: f.n, path: f.path, asks: blank(f) }, { focus: "box" }); } } }));
    return el("div", { "class": "change-field" }, [el("p", { "class": "change-label", text: f.label }),
      blank(f) ? null : el("p", { dir: "auto" }, says(f).split(GAPS).map(function (w, i) { return i % 2 ? el("mark", { text: w.slice(2, -2).trim() }) : w; })),
      el("p", { "class": "actions" }, asked(says(f)).map(function (a) {
        return el("button", { type: "button", "class": "btn-tonal", text: isPicture(a) ? "Say what is in the picture" : "Fill in: " + short(askOf(a) === HOURS ? "when you are open" : a, 40), on: { click: function () { choose({ n: f.n, path: f.path, asks: a }, { focus: "box" }); } } });
      }).concat(blank(f) ? [] : el("button", { type: "button", "class": "btn-text", text: "Change all of these words", on: { click: function () { choose({ n: f.n, path: f.path, whole: true }, { focus: "box" }); } } })))]);
  }
  // iconBox is the small picture of a card, which has a name and is drawn in
  // the way the whole site draws them.
  function iconBox(f, id) {
    var drawn = items.filter(function (i) { return i.path === here(f) && i.attr === "icon"; })[0], pic = drawn && drawn.host.querySelector("svg");
    var name = f.value.replace(/_/g, " ");
    function save(value) { return act({ "do": "words", path: f.path, drawn: f.at, was: f.value, value: value, redraw: "1" }, function (a) { return { n: a.at, key: keyOf(f) }; }); }
    return el("div", { "class": "change-field" }, [
      el("p", { "class": "change-label", id: id + "-l", text: f.label }),
      el("p", { "class": "change-icon" }, [pic ? pic.cloneNode(true) : null, pic ? null : name || "There is none."]),
      state.readonly ? null : el("p", { "class": "actions" }, [
        el("button", { type: "button", id: id, "aria-describedby": id + "-l", text: name ? "Choose another" : "Choose one", on: { click: function () { drawing(f, save); } } }),
        name ? el("button", { type: "button", "class": "btn-text danger", text: "Take it away", on: { click: function () { save(""); } } }) : null])]);
  }
  // lead shows on the page what the box being filled in is about.
  function lead(f) {
    var at = here(f), it = items.filter(function (i) { return i.path === at && !i.attr; })[0];
    ring("on", it ? rects(it) : []);
  }
  function said0(f) { return blank(f) ? "" : f.value || f.now || ""; }
  // mirror puts the words on the page as they are typed.
  function mirror(f, value) {
    var plain = true, at = here(f);
    items.forEach(function (it) {
      if (it.path !== at || it.attr) return;
      if (!plainWords(it)) { plain = false; return; }
      if (typing && typing.it === it) return;
      while (it.from.nextSibling && it.from.nextSibling !== it.to) it.from.nextSibling.remove();
      it.to.before(it.host.ownerDocument.createTextNode(value));
      if (value.indexOf("[[") >= 0) soften(it.host);
    });
    var on = items.some(function (it) { return it.path === at; });
    // Words that were not on the page, or are drawn with headings and links,
    // are seen when the page is drawn again.
    f.redraw = !plain || !on || !value || !f.value;
    place();
  }

  // Where a button goes: a page here, a telephone, a mail address or an
  // address elsewhere, each asked for by name.
  function linkBox(f, id) {
    var w = waiting[keyOf(f)], to_ = w ? w.value : f.value;
    if (w) w.f = f;
    var start = began(f), over = false;
    var kind = /^tel:/i.test(to_) ? "tel" : /^mailto:/i.test(to_) ? "mailto" : "", v = to_.replace(/^\//, "");
    var pages = Array.prototype.map.call(root.querySelector("[data-pick]").options, function (o) { return o.value; });
    var own = pages.filter(function (n) { return to_ === "/" + n || n === "index" && to_ === "/"; })[0];
    var lost = !own && !kind && /^\/[^/]/.test(to_) && !/^\/(media|api)\//.test(to_);
    var pick = el("select", { id: id, "aria-describedby": id + "-e", disabled: state.readonly }, [
      el("option", { value: "", text: "Nowhere yet" }),
      lost ? el("option", { value: to_, text: "A page that is not there: " + to_ }) : null,
      el("optgroup", { label: "A page of yours" }, Array.prototype.filter.call(root.querySelector("[data-pick]").options, function (o) { return !o.hasAttribute("data-each") || o.value === own; }).map(function (o) { return el("option", { value: o.value === "index" ? "/" : "/" + o.value, text: o.text }); })),
      el("optgroup", { label: "Somewhere else" }, [el("option", { value: "tel", text: "Call a telephone number" }), el("option", { value: "mailto", text: "Write to a mail address" }), el("option", { value: "https", text: "Another website" })])
    ]);
    pick.value = lost ? to_ : own ? (own === "index" ? "/" : "/" + own) : kind || (v ? "https" : "");
    var more = el("input", { id: id + "-to", type: "text", autocapitalize: "off", spellcheck: "false" });
    var label = el("label", { "for": id + "-to" });
    var rest = el("div", {}, [label, more]);
    function shape() {
      var k = pick.value;
      rest.hidden = !/^(tel|mailto|https)$/.test(k);
      label.textContent = k === "tel" ? "Telephone number" : k === "mailto" ? "Mail address" : "Address of the website";
      more.inputMode = k === "tel" ? "tel" : k === "mailto" ? "email" : "url";
    }
    more.value = kind ? to_.replace(/^[a-z]+:/i, "") : own ? "" : to_;
    function set() {
      var k = pick.value, to = more.value.trim(), value = k;
      if (k === "tel") value = to ? "tel:" + to : "";
      if (k === "mailto") value = to ? "mailto:" + to : "";
      // As it was written: a page's name, a mail address or a website is told
      // apart where it is saved.
      if (k === "https") value = to;
      if (over) return;
      if (!rest.hidden && !to && !(emptied && k === had)) {
        // Another kind was chosen and nothing written: it goes where it went.
        if (says(f)) wrong(f, "Write it here. Until then the button goes where it went.");
        return;
      }
      if (!rest.hidden && !to) { pick.value = ""; shape(); }
      wait(f, value);
      keep(f);
    }
    // had is the kind it had, and emptied whether what was in its box was
    // taken out by hand: a number somebody deletes is not to be rung.
    var had = pick.value, emptied = false;
    more.linked = true;
    more.addEventListener("input", function () {
      var to = more.value.trim();
      emptied = !to;
      // Known to be unsaved from the first letter, and saved when it is whole.
      if (to) wait(f, (pick.value === "https" ? "" : pick.value + ":") + to);
    });
    var hand = pointed(pick), left = false;
    pick.addEventListener("change", function () {
      shape();
      if (!(keyOf(f) in waiting)) wrong(f, "");
      left = !hand();
      if (!rest.hidden) { more.value = ""; if (!left) more.focus(); } else if (!left) set();
    });
    pick.addEventListener("blur", function () { if (left && rest.hidden) set(); left = false; });
    pick.addEventListener("keydown", function (e) { if (e.key === "Enter" && left && rest.hidden) { e.preventDefault(); left = false; set(); } });
    more.setAttribute("aria-describedby", id + "-e");
    rest.addEventListener("keydown", function (e) {
      if (e.key !== "Escape" || !(keyOf(f) in waiting) && says(f) === start.value && !emptied) return;
      e.stopPropagation();
      e.preventDefault();
      over = true;
      if (keyOf(f) in waiting && waiting[keyOf(f)].refused !== undefined) { letGo(keyOf(f)); return; }
      cancel(f, start);
      anew(f);
      tell("It goes where it went.");
    });
    more.addEventListener("change", set);
    // Left with nothing in it, there is no change to hear of.
    more.addEventListener("blur", function () { if (!more.value.trim() && pick.value !== had) set(); });
    more.addEventListener("keydown", function (e) { if (e.key === "Enter" && !e.isComposing) { e.preventDefault(); set(); } });
    shape();
    return el("div", { "class": "change-field" }, [labelOf(f, id), pick, rest, el("p", { id: id + "-e", "class": "hint bad", hidden: true })]);
  }

  // choiceBox is for what can say only one of a few things of the site's own,
  // such as which service is booked. With the arrow keys it is chosen when the
  // list is left, for they pass by the others.
  function choiceBox(f, id) {
    var pick = el("select", { id: id, disabled: !!state.readonly, "aria-describedby": id + "-e" }, f.choices.map(function (c) { return el("option", { value: c.value, text: c.label }); }));
    pick.value = f.value || "";
    var hand = pointed(pick), left = false;
    function set() { left = false; f.redraw = true; wait(f, pick.value); keep(f); }
    pick.addEventListener("change", function () { left = !hand(); if (!left) set(); });
    pick.addEventListener("blur", function () { if (left) set(); });
    pick.addEventListener("keydown", function (e) { if (e.key === "Enter" && left) { e.preventDefault(); set(); } });
    return el("div", { "class": "change-field" }, [labelOf(f, id), pick, el("p", { id: id + "-e", "class": "hint bad", hidden: true })]);
  }

  function pictureBox(f, id) {
    var has = /^\/?media\/([0-9a-f]+)/.exec(f.value || ""), drawn = !has && f.value && items.filter(function (i) { return i.path === here(f) && i.attr === "src"; })[0];
    return el("div", { "class": "change-field" }, [
      el("p", { "class": "change-label", id: id + "-l", text: f.label }),
      has ? el("img", { "class": "change-pic", src: "/media/file/" + has[1], alt: "" }) : drawn ? el("img", { "class": "change-pic", src: drawn.host.currentSrc || drawn.host.src, alt: "" }) : el("p", { "class": "hint", text: f.value ? "The picture is at an address of its own." : "There is no picture here yet." }),
      state.readonly ? null : el("p", { "class": "actions" }, [
        el("button", { type: "button", id: id, "aria-describedby": id + "-l", on: { click: function () { picturing(f); } } }, [icon("image"), f.value ? "Change the picture" : "Choose a picture"]),
        f.value ? el("button", { type: "button", "class": "btn-text danger", text: "Take the picture away", on: { click: function () { act({ "do": "picture", path: f.path, drawn: f.at, was: f.value || "", value: "" }, function (a) { return { n: a.at, key: keyOf(f) }; }); } } }) : null
      ])
    ]);
  }

  // ---- Typing on the page itself, with a mouse and a keyboard --------------

  function typeOn(it, f, how) {
    var d = it.host.ownerDocument, host = it.host, only = true, n;
    for (n = host.firstChild; n; n = n.nextSibling) if (n !== it.from && n !== it.to && !(n.nodeType === 3 && (between(it, n) || !n.data.trim()))) only = false;
    if (!only) {
      host = d.createElement("span");
      it.from.after(host);
      while (host.nextSibling !== it.to) host.append(host.nextSibling);
    }
    host.setAttribute("contenteditable", "plaintext-only");
    if (host.contentEditable !== "plaintext-only") host.setAttribute("contenteditable", "true");
    host.setAttribute("role", "textbox");
    host.setAttribute("aria-label", f.label);
    typing = { it: it, host: host, f: f, span: !only, before: host.textContent, began: began(f) };
    host.classList.add("qz-typing");
    host.focus({ preventScroll: true });
    var s, at = d.caretPositionFromPoint ? d.caretPositionFromPoint(how.x, how.y) : null, r = null;
    if (at && host.contains(at.offsetNode)) { r = d.createRange(); r.setStart(at.offsetNode, at.offset); }
    else if (d.caretRangeFromPoint && (r = d.caretRangeFromPoint(how.x, how.y)) && !host.contains(r.startContainer)) r = null;
    if (blank(f)) { r = d.createRange(); r.selectNodeContents(host); s = d.getSelection(); s.removeAllRanges(); s.addRange(r); r = null; }
    if (r) { r.collapse(true); s = d.getSelection(); s.removeAllRanges(); s.addRange(r); }
    host.addEventListener("input", typed);
    host.addEventListener("paste", pasted);
    host.addEventListener("keydown", typedKey);
    host.addEventListener("blur", left);
    place();
  }
  // typeGap is typing into a place that waits to be filled in. What is typed is
  // in the box of the question too, from where it is saved.
  function typeGap(hole, ask) {
    var q = ask.qs.filter(function (q) { return q.asks === hole.asks; })[0], d = hole.ownerDocument;
    hole.setAttribute("contenteditable", "plaintext-only");
    if (hole.contentEditable !== "plaintext-only") hole.setAttribute("contenteditable", "true");
    hole.setAttribute("role", "textbox");
    hole.setAttribute("aria-label", q.label);
    hole.setAttribute("data-says", hole.says);
    hole.textContent = q.input.value;
    hole.classList.add("qz-typing");
    typing = { host: hole, q: q, ask: ask };
    hole.focus({ preventScroll: true });
    var r = d.createRange(), s = d.getSelection();
    r.selectNodeContents(hole);
    r.collapse(false);
    s.removeAllRanges();
    s.addRange(r);
    hole.addEventListener("input", gapTyped);
    hole.addEventListener("paste", pasted);
    hole.addEventListener("keydown", gapKey);
    hole.addEventListener("blur", settle);
    place();
  }
  function gapTyped() {
    typing.q.input.value = wordsTyped();
    // The last letter taken out may leave a line behind, and the words that say
    // what belongs here are shown where there is nothing.
    if (!wordsTyped().trim()) typing.host.textContent = "";
    typing.q.input.dispatchEvent(new Event("input"));
  }
  function gapKey(e) {
    if (e.isComposing || e.keyCode === 229) return;
    var t = typing;
    if (e.key === "Enter") {
      e.preventDefault(); e.stopPropagation();
      // Of the days of the week the next one comes, where it stands.
      var left = t.ask.qs.filter(function (q) { return !q.input.value.trim(); })[0], next = left && t.q.input.value.trim() && holes([left.asks])[0];
      if (next) { settle(); typeGap(next, t.ask); } else t.ask.put();
    }
    if (e.key === "Escape") {
      e.preventDefault(); e.stopPropagation();
      var had = t.q.input.value;
      settle();
      if (had) t.ask.let(t.q); else choose(null, {});
      heading.focus({ preventScroll: true });
    }
  }
  function between(it, n) {
    return !!(it.from.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_FOLLOWING && it.to.compareDocumentPosition(n) & Node.DOCUMENT_POSITION_PRECEDING);
  }
  function wordsTyped() { return typing.host.textContent.replace(/\u00a0/g, " ").replace(/\s*\n\s*/g, " "); }
  function typed() {
    var f = typing.f, input = document.getElementById(idOf(f)), value = wordsTyped();
    wait(f, value);
    f.redraw = !value;
    if (input) input.value = value;
    place();
  }
  function pasted(e) {
    // Words alone, whatever they were copied with.
    e.preventDefault();
    var words = (e.clipboardData.getData("text/plain") || "").replace(/\s+/g, " ");
    typing.host.ownerDocument.execCommand("insertText", false, words);
  }
  function typedKey(e) {
    if (e.isComposing || e.keyCode === 229) return;
    if (e.key === "Enter") { e.preventDefault(); e.stopPropagation(); typing.host.blur(); heading.focus({ preventScroll: true }); }
    if (e.key === "Escape") {
      e.preventDefault(); e.stopPropagation();
      var t = typing, words = cancel(t.f, t.began), input = document.getElementById(idOf(t.f));
      t.host.textContent = words || (blank(t.f) ? t.f.value : t.before);
      if (input) input.value = words;
      settle();
      tell("The words are as they were.");
      heading.focus({ preventScroll: true });
    }
  }
  function left() { if (typing) { var f = typing.f; settle(); if (f) keep(f); } }
  // settle ends typing on the page and leaves it as it was drawn.
  function settle() {
    if (!typing) return;
    var t = typing;
    typing = null;
    if (t.q) {
      [["input", gapTyped], ["paste", pasted], ["keydown", gapKey], ["blur", settle]].forEach(function (l) { t.host.removeEventListener(l[0], l[1]); });
      ["contenteditable", "role", "aria-label"].forEach(function (a) { t.host.removeAttribute(a); });
      t.host.classList.remove("qz-typing");
      t.host.textContent = t.q.input.value || t.host.says;
      place();
      goesOn();
      return;
    }
    ["input", "paste", "keydown", "blur"].forEach(function (e, i) { t.host.removeEventListener(e, [typed, pasted, typedKey, left][i]); });
    ["contenteditable", "role", "aria-label"].forEach(function (a) { t.host.removeAttribute(a); });
    t.host.classList.remove("qz-typing");
    if (t.span) {
      while (t.host.firstChild) t.host.before(t.host.firstChild);
      t.host.remove();
    } else if (t.it.from.parentNode !== t.host || t.it.to.parentNode !== t.host) {
      // Everything was deleted, the marks with it.
      t.host.replaceChildren(t.it.from, t.host.textContent, t.it.to);
    }
    place();
    goesOn();
  }

  // ---- Adding a part, and choosing a picture --------------------------------

  function dialog(title, inner) {
    var id = "c-dialog-h", from = document.activeElement, box = el("dialog", { "class": "change-dialog", "aria-labelledby": id }, [
      el("header", {}, [el("h2", { id: id, text: title }), el("button", { type: "button", "class": "btn-text", text: "Close", on: { click: function () { box.close(); } } })]), inner]);
    turn();
    box.addEventListener("close", function () { turn(); box.remove(); if (from && from.isConnected) from.focus({ preventScroll: true }); });
    box.addEventListener("click", function (e) { if (e.target === box) box.close(); });
    root.append(box);
    box.showModal();
    return box;
  }

  function adding(n) {
    var at = shownAt;
    var own = el("div", { "class": "kinds" }), far = el("div", { "class": "kinds" }), mine = el("div", { "class": "kinds" });
    Array.prototype.forEach.call(kinds.children, function (k) {
      var b = k.cloneNode(true), block = k.getAttribute("data-block");
      b.addEventListener("click", function () {
        shown.close();
        act({ "do": "add", path: n >= 0 ? "sections." + n : "", drawn: at, kind: k.getAttribute("data-kind") || "", block: block || "" });
      });
      (block ? mine : k.getAttribute("data-from") ? far : own).append(b);
    });
    var shown = dialog("What do you want to add?", el("div", { "class": "change-scroll" }, [own,
      mine.children.length ? el("h3", { text: "Parts you keep to use again" }) : null, mine.children.length ? mine : null,
      el("h3", { text: "What Quilzo keeps for you" }), el("p", { "class": "hint", text: "These show what you fill in elsewhere: your hours, your bookings, your reviews." }), far]));
  }

  // drawing chooses a small picture.
  function drawing(f, save) {
    var grid = el("div", { "class": "pics", role: "list" }), find = el("input", { id: "c-find", type: "search" }), all = [];
    function look() {
      // Found by the beginnings of words: "tea" is a cup, and "cat" no bell.
      // What somebody writes besides, "a cup of tea", does not get in the way.
      var words = find.value.toLowerCase().split(/[\s,.]+/).filter(function (w) { return w && !/^(an?|the|of|for|with|and|some|my|our)$/.test(w); });
      function hits(d, every) {
        var known = (d.words + " " + (d.also || "")).toLowerCase().split(/[\s']+/);
        return words[every ? "every" : "some"](function (w) { return known.some(function (k) { return k.indexOf(w) === 0 || w.length > 3 && w === k + "s"; }); });
      }
      var has = all.filter(function (d) { return hits(d, true); });
      if (!has.length) has = all.filter(function (d) { return hits(d, false); });
      grid.replaceChildren.apply(grid, has.map(function (d) {
        var svg = document.createElementNS("http://www.w3.org/2000/svg", "svg"), path = document.createElementNS("http://www.w3.org/2000/svg", "path");
        svg.setAttribute("viewBox", "0 -960 960 960");
        svg.setAttribute("aria-hidden", "true");
        path.setAttribute("d", d.d);
        svg.append(path);
        return el("div", { role: "listitem" }, el("button", { type: "button", "class": "pic", "aria-pressed": String(d.name === f.value), on: { click: function () { shown.close(); save(d.name); } } }, [svg, el("span", { text: d.words })]));
      }));
      if (!has.length) grid.append(el("p", { "class": "hint", text: all.length ? "There is none of that name. Try another word." : "One moment." }));
    }
    find.addEventListener("input", look);
    var shown = dialog("Choose a small picture", el("div", { "class": "change-scroll" }, [el("div", { "class": "change-field" }, [el("label", { "for": "c-find", text: "Search" }), find]), grid]));
    look();
    fetch("/change?icons=1", { credentials: "same-origin" }).then(function (r) { return r.json(); }).then(function (a) { all = a.icons; look(); })
      .catch(function () { grid.replaceChildren(el("p", { "class": "hint bad", text: "They could not be fetched. Close this and try again." })); });
  }

  function picturing(f) {
    var grid = el("div", { "class": "pics", role: "list" }), find = el("input", { id: "c-find", type: "search" });
    var file = el("input", { id: "c-file", type: "file", accept: "image/*" });
    var words = el("input", { id: "c-alt", type: "text", required: true, "aria-describedby": "c-alt-h c-pic-e" });
    var plain = el("input", { id: "c-plain", type: "checkbox" }), why = el("p", { id: "c-pic-e", "class": "hint bad", role: "alert" });
    var seen = el("img", { "class": "change-pic", alt: "" }), about = el("form", { "class": "change-new", hidden: true }, [seen,
      el("div", { "class": "change-field" }, [el("label", { "for": "c-alt", text: "What is in the picture?" }), words,
        el("p", { id: "c-alt-h", "class": "hint", text: "One sentence, for people who cannot see it. “Two women laughing over a cup of tea.”" })]),
      el("p", { "class": "check" }, [plain, el("label", { "for": "c-plain", text: "It says nothing: it is only decoration" })]), why,
      el("p", { "class": "actions" }, el("button", { type: "submit", text: "Use this picture" }))]);
    var asked = 0, address = "";
    function use(id) {
      shown.close();
      act({ "do": "picture", path: f.path, drawn: f.at, was: f.value || "", value: "/media/" + id }, function (a) { return { n: a.at, key: keyOf(f) }; });
    }
    function look() {
      var mine = ++asked;
      fetch("/change?pictures=" + encodeURIComponent(find.value), { credentials: "same-origin", cache: "no-store" }).then(function (r) { return r.json(); }).then(function (a) {
        if (mine !== asked) return;
        grid.replaceChildren.apply(grid, a.pictures.map(function (p) {
          return el("div", { role: "listitem" }, el("button", { type: "button", "class": "pic", on: { click: function () { use(p.id); } } },
            [el("img", { src: "/media/file/" + p.id, alt: p.alt || p.name, loading: "lazy", decoding: "async" }), el("span", { "aria-hidden": "true", text: short(p.alt || p.name, 40) })]));
        }));
        if (alone) { had = had || a.pictures.length > 0; own.hidden = !had; finds.hidden = !a.more && !find.value; }
        if (!a.pictures.length) grid.append(el("p", { "class": "hint", text: find.value ? "None of your pictures is called that." : "You have no pictures yet. Bring one in above." }));
        if (a.more) grid.append(el("p", { "class": "hint", text: "And " + a.more + " more. Search to find one." }));
      }).catch(function () { grid.replaceChildren(el("p", { "class": "hint bad", text: "Your pictures could not be fetched. Close this and try again." })); });
    }
    // One person sees it on the page first and is asked what is in it there.
    function atOnce(these) {
      var one = photos(these).slice(0, 1);
      shown.close();
      if (one.length) bring(one).then(function (ids) { if (ids.length) placePictures(ids, { f: f }, f.at); });
    }
    file.addEventListener("change", function () {
      if (!file.files[0]) return;
      if (alone) { atOnce(file.files); return; }
      if (address) URL.revokeObjectURL(address);
      about.hidden = false;
      why.textContent = "";
      var r = new FileReader();
      r.onload = function () { seen.src = r.result; };
      r.readAsDataURL(file.files[0]);
      words.focus();
    });
    plain.addEventListener("change", function () { words.required = !plain.checked; words.disabled = plain.checked; });
    about.addEventListener("submit", function (e) {
      e.preventDefault();
      var send = new FormData(), press = about.querySelector("button");
      send.append("file", file.files[0]);
      if (plain.checked) send.append("decorative", "1"); else send.append("alt", words.value.trim());
      press.disabled = true;
      press.textContent = "Bringing it in…";
      fetch("/media/upload", { method: "POST", body: send, credentials: "same-origin", redirect: "manual", headers: { "X-Quilzo-Change": "1" } }).then(function (r) { return r.json(); }).then(function (a) {
        if (a.error) throw a;
        use(a.id);
      }).catch(function (a) {
        press.disabled = false;
        press.textContent = "Use this picture";
        why.textContent = a && a.error || "It could not be brought in. Is there a connection? Try once more.";
      });
    });
    var late = 0;
    find.addEventListener("input", function () { clearTimeout(late); late = setTimeout(look, 250); });
    var finds = el("div", { "class": "change-field", hidden: alone }, [el("label", { "for": "c-find", text: "Search your pictures" }), find]), had = false;
    var own = el("div", { hidden: alone }, [el("h3", { text: alone ? "Or one you have here" : "Or use one of yours" }), finds, grid]);
    var into = alone ? el("label", { "class": "change-into", on: {
      dragover: function (e) { if (files(e)) { e.preventDefault(); e.stopPropagation(); into.classList.add("over"); } },
      dragleave: function () { into.classList.remove("over"); },
      drop: function (e) { e.preventDefault(); e.stopPropagation(); if (e.dataTransfer.files[0]) atOnce(e.dataTransfer.files); }
    } }, [file, icon("image"), el("strong", { text: "Choose a photo from your computer" }), el("span", { text: "or drop it here" })])
      : el("div", { "class": "change-field" }, [el("label", { "for": "c-file", text: "Bring one from this device" }), file]);
    if (alone) { file.className = "visually-hidden"; file.autofocus = true; }
    var shown = dialog(f.value ? "Change the picture" : "Choose a picture", el("div", { "class": "change-scroll" }, [into, about, own]));
    look();
  }

  // ---- The rest of the screen -----------------------------------------------

  function keys(e) {
    var box = e.target.closest && e.target.closest("input,textarea,select,[contenteditable]");
    if ((e.ctrlKey || e.metaKey) && !e.altKey && /^[zy]$/i.test(e.key) && !box) {
      e.preventDefault();
      var again = e.key.toLowerCase() === "y" || e.shiftKey;
      if (!root.querySelector(again ? "[data-redo]" : "[data-undo]").disabled) act({ "do": again ? "redo" : "undo" }, after);
    }
    if (e.key === "Escape" && filling) filling.qs.forEach(function (q) { q.input.value = ""; pour(q.asks, ""); });
    if (e.key === "Escape" && chosen && !document.querySelector("dialog[open]")) choose(chosen.path && chosen.n >= 0 ? { n: chosen.n } : null, { focus: "heading" });
  }
  function after(a) { return { see: a.at }; }
  document.addEventListener("keydown", keys);
  root.querySelector("[data-act]").addEventListener("submit", function (e) {
    e.preventDefault();
    act({ "do": e.submitter ? e.submitter.value : "undo" }, after);
  });
  // chosen by a hand that opened the list, or by keys: an arrow on a closed
  // list chooses each thing it passes, and none of those is meant yet.
  function pointed(select) {
    var by = false;
    select.addEventListener("pointerdown", function () { by = true; });
    select.addEventListener("keydown", function (e) { if (e.key !== "Enter") by = false; });
    return function () { return by; };
  }

  var pick = root.querySelector("[data-pick]");
  var open = root.querySelector("[data-go]"), opened = pointed(pick);
  open.hidden = true;
  function leave() { keepAll().then(function () { location.href = "/change?page=" + encodeURIComponent(pick.value); }); }
  pick.addEventListener("change", function () {
    if (opened()) leave(); else open.hidden = pick.value === page;
  });
  pick.addEventListener("keydown", function (e) { if (e.key === "Enter" && !open.hidden) { e.preventDefault(); leave(); } });
  open.addEventListener("click", function (e) { e.preventDefault(); leave(); });
  var widths = root.querySelector("[data-widths]");
  if (widths) {
    widths.hidden = false;
    widths.addEventListener("click", function (e) {
      var b = e.target.closest("[data-width]");
      if (!b) return;
      widths.querySelectorAll("[data-width]").forEach(function (o) { o.setAttribute("aria-pressed", String(o === b)); });
      holder.setAttribute("data-at", shape = b.getAttribute("data-width"));
      toFit();
      setTimeout(place, 300);
    });
  }
  // The keyboard of a telephone comes up over the page: the panel stays above
  // it.
  if (window.visualViewport) {
    // Enlarging the page with two fingers makes this window smaller too, and
    // that is not a keyboard: the size is counted as it was before.
    var fit = function () { document.documentElement.style.setProperty("--change-room", Math.round(window.visualViewport.height * window.visualViewport.scale) + "px"); };
    window.visualViewport.addEventListener("resize", fit);
    fit();
  }

  // refit also brings back what was just pressed, when the panel that opened for
  // it took its place on a narrow screen.
  function refit() {
    toFit();
    var at = chosen && performance.now() - came < 1500 && (filling && holes(filling.about)[0] || chosen.it && chosen.it.host), b = at && at.isConnected && at.getBoundingClientRect(), h = b && frame.contentWindow.innerHeight;
    if (b && b.height < h && (b.top < 0 || b.bottom > h)) middle(at);
  }
  if (window.ResizeObserver) new ResizeObserver(refit).observe(holder); else window.addEventListener("resize", toFit);
  toFit();
  if (alone && said.textContent && !said.classList.contains("bad")) tell(said.textContent);
  // Who goes on to the next page is asked its first question at once.
  if (alone && /[?&]fill=1&/.test(location.search)) {
    go = { next: true };
    history.replaceState(null, "", location.href.replace("fill=1&", ""));
  }
  frame.addEventListener("load", framed);
  if (doc() && doc().readyState === "complete" && doc().querySelector('meta[name="quilzo-change"]')) framed();
})();
