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
  }
  function icon(name) {
    var from = document.querySelector("[data-icon=" + name + "] svg");
    return from ? from.cloneNode(true) : null;
  }
  // tell says what happened, where it is seen and where it is heard.
  function tell(words, bad) {
    said.textContent = words;
    said.classList.toggle("bad", !!bad);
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

  // ---- Reading the page ---------------------------------------------------

  var EMPTY = /^(IMG|INPUT|SOURCE|TRACK|EMBED|BR|HR|WBR|AREA|COL|LINK|META)$/;

  function read(d) {
    items = [];
    var walk = d.createTreeWalker(d.body, NodeFilter.SHOW_COMMENT), c, m;
    while ((c = walk.nextNode())) {
      if ((m = /^qz=page\.(.+)$/.exec(c.data))) {
        var end = c.nextSibling;
        while (end && !(end.nodeType === 8 && end.data === "/qz")) end = end.nextSibling;
        // The drawing of a small picture is made from its name, which is kept.
        if (end) items.push(/_svg$/.test(m[1]) ? { path: m[1].replace(/_svg$/, ""), attr: "icon", host: c.parentElement } : { path: m[1], from: c, to: end, host: c.parentElement });
      } else if ((m = /^qz@(.+)$/.exec(c.data))) {
        var before = c.previousSibling;
        var host = before && before.nodeType === 1 && EMPTY.test(before.tagName) ? before : c.parentElement;
        m[1].split(" ").forEach(function (one) {
          var at = one.indexOf("="), name = one.slice(0, at);
          if (/^(src|href|alt|poster)$/.test(name)) items.push({ path: one.slice(at + 1).replace(/^page\./, ""), attr: name, host: host });
        });
      }
    }
  }

  // plainWords is whether what a text mark holds is words alone, which can be
  // typed over where they are. Prose with headings and links in it is not.
  function plainWords(it) {
    for (var n = it.from.nextSibling; n && n !== it.to; n = n.nextSibling) if (n.nodeType !== 3) return false;
    return true;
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
    for (var n = it.from.nextSibling; n && n !== it.to; n = n.nextSibling) out += n.textContent;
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
    var d = node.ownerDocument, at = -1, c;
    var walk = d.createTreeWalker(d.body, NodeFilter.SHOW_COMMENT);
    while ((c = walk.nextNode())) {
      if (!(c.compareDocumentPosition(node) & Node.DOCUMENT_POSITION_FOLLOWING)) break;
      var m = /^qz-section (\d+)$/.exec(c.data);
      if (m) at = Number(m[1]) - 1;
      else if (c.data === "/qz-section") at = -1;
    }
    return at;
  }
  // around is the box round a part, or null for one that shows nothing.
  function around(n) {
    var d = doc(), c, on = false, box = null;
    if (!d || !d.body) return null;
    var walk = d.createTreeWalker(d.body, NodeFilter.SHOW_COMMENT | NodeFilter.SHOW_ELEMENT);
    while ((c = walk.nextNode())) {
      if (c.nodeType === 8) {
        if (c.data === "qz-section " + (n + 1)) on = true;
        else if (on && c.data === "/qz-section") break;
      } else if (on) {
        var r = c.getBoundingClientRect();
        if (r.width && r.height) box = box ? { left: Math.min(box.left, r.left), top: Math.min(box.top, r.top), right: Math.max(box.right, r.right), bottom: Math.max(box.bottom, r.bottom) }
          : { left: r.left, top: r.top, right: r.right, bottom: r.bottom };
      }
    }
    return box;
  }

  // touched is what somebody meant by a place on the page: the words under it,
  // the picture, or the words nearest to it, because a finger is wide and not
  // every hand is steady.
  function touched(x, y, target) {
    var best = null, least = Infinity, near = null, least2 = 24;
    items.forEach(function (it) {
      if (it.attr) return;
      rects(it).forEach(function (r) {
        var dx = Math.max(r.left - x, 0, x - r.right), dy = Math.max(r.top - y, 0, y - r.bottom), far = Math.hypot(dx, dy);
        if (far <= 3 && r.width * r.height < least) { least = r.width * r.height; best = it; }
        else if (far < least2) { least2 = far; near = it; }
      });
    });
    if (best) return best;
    var pic = items.filter(function (it) { return (it.attr === "src" || it.attr === "poster" || it.attr === "icon") && (it.host === target || it.host.contains(target) || target.contains(it.host) && target.children.length < 3); })[0];
    if (pic) return pic;
    if (near && partAt(near.from) === partAt(target)) return near;
    // Beside the words, on their own line: a short headline in the middle of a
    // wide one.
    return items.filter(function (it) { return !it.attr && it.host === target; })[0]
      || items.filter(function (it) { return it.attr === "href" && it.host.contains(target); })[0] || null;
  }

  // ---- What the page's state says -----------------------------------------

  // The page is drawn from one version and saved over later ones, so each value
  // knows which drawing its place is of, and what it is called on any of them:
  // by the name of its part where that has one.
  function settleState(meta) {
    state = JSON.parse(meta);
    state.drawn = state.base;
    every(function (f, n) {
      f.at = state.drawn;
      f.n = n;
      f.id = n >= 0 && state.parts[n].id || "";
    });
  }
  function every(does) {
    state.top.forEach(function (f) { does(f, -1); });
    state.parts.forEach(function (p, n) { p.fields.forEach(function (f) { does(f, n); }); });
  }
  function keyOf(f) { return f.id ? f.id + "/" + f.path.replace(/^sections\.\d+\./, "") : f.path; }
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
    return it ? { path: path, label: "Words", kind: "words", value: "", now: wordsAt(it), at: state.drawn, n: n, id: n >= 0 && part(n) ? part(n).id || "" : "" } : null;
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
  // blanks are what the page still waits for, each once, with where it is
  // wanted first and in how many places.
  function blanks() {
    var out = [];
    for (var n = -1; n < count(); n++) fieldsOf(n).forEach(function (f) {
      asked(says(f)).forEach(function (a) {
        var had = out.filter(function (b) { return b.asks === a; })[0];
        if (had) had.places++; else out.push({ n: n, path: f.path, asks: a, places: 1 });
      });
    });
    return out;
  }
  function big(words) { return words.charAt(0).toUpperCase() + words.slice(1); }
  function count() { return state.parts.length; }
  function nameOf(n) { return n < 0 ? "The top of the page" : part(n).name; }
  // sample is the first words of a part, to tell two of a kind apart.
  function sample(n) {
    var f = fieldsOf(n).filter(function (f) { return !f.look && says(f) && (f.kind === "words" || f.kind === "long"); })[0], now = f && says(f);
    return f ? short(asked(now).length ? "To fill in: " + asked(now)[0] : now, 40) : "";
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
    Object.keys(what).forEach(function (k) { if (what[k] != null) body.set(k, what[k]); });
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
      }, function () { throw { lost: "There is no connection." }; }).catch(function (e) {
        if (!e || !e.lost) throw e;
        tell("Not saved yet. " + e.lost + " It is tried again by itself: leave this open.", true);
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
    if (e && e.signed) tell("You were signed out. What you wrote is still here. Sign in again in another tab, then change something here.", true);
    else if (e && (e.said || e.error)) tell(e.said || e.error, true);
  }
  function back(undo, redo) {
    var u = root.querySelector("[data-undo]"), r = root.querySelector("[data-redo]");
    u.disabled = !undo;
    root.querySelector("[data-undo-what]").textContent = undo || "";
    r.hidden = !redo;
    root.querySelector("[data-redo-what]").textContent = redo || "";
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
    if (w.clash) trouble();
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
    w.refused = undefined;
    w.sent = w.value;
    return send({ "do": "words", path: w.f.path, drawn: w.f.at, was: w.was, value: w.sent, redraw: w.f.redraw ? "1" : "" }).then(took).then(function (a) {
      var saved = a.now === undefined ? w.sent : a.now, more = w.value !== w.sent;
      w.was = w.f.value = since[k] = saved;
      every(function (f) { if (keyOf(f) === k) f.value = saved; });
      w.sent = null;
      if (!more) delete waiting[k];
      wrong(w.f, "");
      if (a.gone && !more) redraw({ n: w.f.n, gone: w.f.path });
      else if (a.redraw) redraw({ key: k, quiet: true });
      if (more) return put(k);
    }).catch(function (e) {
      w.sent = null;
      failed(e);
      if (!e || !e.error) return;
      if (e.base) state.base = e.base;
      if (e.clash) {
        w.clash = e.clash;
        w.theirs = e.theirs || "";
        wrong(w.f, e.clash === "gone" ? "This part is gone. What you wrote is kept above." : "Somebody changed this too. Choose above which stays.");
        trouble();
      } else {
        w.refused = w.value;
        wrong(w.f, e.error);
      }
      if (e.redraw) redraw({ key: k, quiet: true });
    });
  }
  function keepAll() {
    Object.keys(waiting).forEach(function (k) { keep(waiting[k].f); });
    if (answered()) fill(filling, answered(), false);
    return line;
  }
  function unsaved() { return Object.keys(waiting).length > 0 || sending > 0 || !!answered(); }

  // filling is what only the owner knows and is being asked for, with its box.
  // Whatever is pressed next, what was written in the box is kept.
  var filling = null, tried = {};
  function answered() {
    var v = filling ? filling.input.value.trim() : "";
    return v && v !== filling.sent ? v : "";
  }
  // fill puts it in every place on the page that asks for it, and goes on to
  // the next thing asked for when somebody said so.
  function fill(ask, value, next) {
    var what = { "do": "fill", asks: ask.asks, value: value };
    ask.sent = value;
    tried[ask.asks] = value;
    function no(e) {
      if (filling !== ask) return;
      ask.why.textContent = e.error;
      ask.why.hidden = false;
      ask.input.setAttribute("aria-invalid", "true");
      ask.input.focus();
    }
    if (next) return act(what, function () { delete tried[ask.asks]; return { next: true }; }, no);
    line = line.then(function () { return send(what); }).then(took).then(function () { delete tried[ask.asks]; redraw({ quiet: true }); }).catch(function (e) { failed(e); no(e); });
    return line;
  }

  // trouble shows what two people wrote in one place, or somebody in a place
  // that is gone. Neither is thrown away until the person here has said so.
  function trouble() {
    clashes.replaceChildren.apply(clashes, Object.keys(waiting).filter(function (k) { return waiting[k].clash; }).map(function (k) {
      var w = waiting[k], gone = w.clash === "gone";
      function words(title, text) {
        return [el("h4", { text: title }), text ? el("blockquote", { dir: "auto", text: text }) : el("p", { "class": "hint", text: "Nothing." })];
      }
      return el("section", { "class": "notice change-clash", "aria-label": w.f.label + ": which stays?" }, [el("h3", { text: w.f.label })].concat(
        gone ? [el("p", { text: "Somebody took this part away while you were writing in it. Your words are here to copy." })]
          : [el("p", { text: "Somebody changed this while you were writing. Which stays?" })].concat(words("Theirs, on the page now", w.theirs)),
        words("Yours", showing(w.f)),
        el("p", { "class": "actions" }, [
          gone ? null : el("button", { type: "button", text: "Keep mine", on: { click: function () { mine(k); } } }),
          el("button", { type: "button", "class": "btn-tonal", text: gone ? "Let them go" : "Keep theirs", on: { click: function () { theirs(k); heading.focus({ preventScroll: true }); } } })])));
    }));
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
      tell("Theirs stays.");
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
    var same = what["do"] + (/^(words|picture|fill)$/.test(what["do"]) ? what.path || what.asks : "");
    if (same === doing && (going || performance.now() < steady)) return line;
    doing = same;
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
      if (no && e && e.error) no(e);
      // The page is not what it was taken for: it is shown as it is.
      if (e && e.base) state.base = e.base;
      if (e && e.redraw) redraw({ n: chosen ? chosen.n : undefined });
    });
    return line;
  }

  // A press in the place of the last one, straight after the panel turned into
  // something else, was meant for what stood there before: hands that press
  // twice are not given what comes up under the second.
  var turned = 0, last = { x: 0, y: 0 };
  function turn(ms) { turned = Math.max(turned, performance.now() + (ms || 700)); }
  root.addEventListener("click", function (e) {
    if (!e.detail) return; // By a key, which goes to what has the focus.
    if (performance.now() < turned && Math.hypot(e.clientX - last.x, e.clientY - last.y) < 48) {
      e.preventDefault();
      e.stopPropagation();
      turn();
      return;
    }
    last = { x: e.clientX, y: e.clientY };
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
  function redraw(to) {
    to = to || {};
    to.moves = moves;
    // Where to be after something was done is not forgotten for words saved
    // meanwhile.
    if (!(to.quiet && go && !go.quiet)) go = to;
    if (typing) { putOff(); return; }
    since = {};
    var next = document.createElement("iframe"), old = frame;
    next.className = "coming";
    next.tabIndex = -1;
    next.setAttribute("aria-label", old.getAttribute("aria-label") || old.title);
    next.src = "/preview/" + page.split("/").map(encodeURIComponent).join("/") + "?plain=1&touch=1";
    if (coming) coming.remove();
    coming = next;
    next.addEventListener("load", function () {
      if (coming !== next) return;
      coming = null;
      // Somebody began to type on the page that would go: it waits for them.
      if (typing) {
        putOff();
        next.remove();
        panel.removeAttribute("aria-busy");
        return;
      }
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
    setTimeout(function () { if (coming === next || !coming) panel.removeAttribute("aria-busy"); }, 8000);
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
    var was = state, to = go, saved = since;
    go = null;
    since = {};
    settleState(meta.content);
    if (was && Object.keys(saved).length) {
      state.base = was.base;
      every(function (f) { if (keyOf(f) in saved) f.value = saved[keyOf(f)]; });
    } else back(state.undo, state.redo);
    read(d);
    listen(d);
    if (to && to.key) {
      var one = byKey(to.key);
      to.n = one ? one.n : to.n;
      to.path = one ? one.path : "";
    }
    Object.keys(waiting).forEach(function (k) { if (!waiting[k].clash) mirror(waiting[k].f, showing(waiting[k].f)); });
    // Nothing is taken from under somebody's hands: while they are at a box or
    // a button, have written what is not saved, or chose something else since,
    // the page is new and the panel stays. Its boxes know which drawing they
    // are of, so what is typed in them goes where it was meant.
    var left_ = to && to.gone && !(chosen && (chosen.path ? chosen.path === to.gone : chosen.n === to.n));
    if (was && to && (to.quiet || left_ || to.moves !== moves || document.querySelector("dialog[open]") || hands())) {
      stay(was);
      return;
    }
    if (to && to.next) {
      var ask = blanks()[0];
      choose(ask || null, { drawn: true, focus: ask ? "box" : true });
      return;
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
      if (chosen.path) chosen.path = n < 0 ? "" : chosen.path.replace(/^sections\.\d+/, "sections." + n);
      chosen.n = n;
    }
    if (chosen) chosen.it = chosen.path ? itemOf(chosen.path) : null;
    place();
  }
  function itemOf(path) { return items.filter(function (i) { return i.path === path && (!i.attr || i.attr === "src" || i.attr === "icon"); })[0]; }

  // ---- Touching ------------------------------------------------------------

  function listen(d) {
    if (d.documentElement.classList.contains("qz-touch")) return;
    d.documentElement.classList.add("qz-touch");
    dress(d);
    // What is on the page is looked at here and not used: a link does not
    // leave, a form does not send. What opens and closes still does, so the
    // answer under a question can be reached.
    d.addEventListener("submit", function (e) { e.preventDefault(); }, true);
    d.addEventListener("pointerdown", function (e) { mouse = e.pointerType === "mouse"; }, true);
    d.addEventListener("mousedown", function (e) {
      if (/^(INPUT|SELECT|TEXTAREA|BUTTON)$/.test(e.target.tagName)) e.preventDefault();
    }, true);
    d.addEventListener("click", function (e) {
      if (e.target.closest && e.target.closest(".qz-grip")) return;
      if (typing && typing.host.contains(e.target)) { e.preventDefault(); return; }
      e.preventDefault();
      e.stopPropagation();
      var f = frame.getBoundingClientRect();
      last = { x: e.clientX + f.left, y: e.clientY + f.top };
      var opens = e.target.closest("summary"), tab = e.target.closest("label");
      if (opens) opens.parentElement.open = true;
      if (tab && tab.control && tab.control.type === "radio") tab.control.checked = true;
      var it = touched(e.clientX, e.clientY, e.target);
      if (it) {
        choose({ n: partAt(it.from || it.host), path: it.path, it: it }, { touch: true, x: e.clientX, y: e.clientY, mouse: mouse && e.detail > 0 });
        return;
      }
      var n = partAt(e.target);
      if (n >= 0) { choose({ n: n }, { focus: "heading" }); return; }
      elsewhere(e.target);
    }, true);
    d.addEventListener("mouseover", function (e) {
      if (!mouse || typing) return;
      var it = e.target.closest && !e.target.closest(".qz-grip,.qz-ring") && touched(e.clientX, e.clientY, e.target);
      ring("hover", it ? rects(it) : [], it ? it.path : "");
    });
    d.addEventListener("mouseleave", function () { ring("hover", []); });
    d.addEventListener("keydown", keys);
    frame.contentWindow.addEventListener("resize", place);
    d.addEventListener("scroll", place, true);
    d.addEventListener("load", place, true);
  }

  // elsewhere is what is not kept on this page: what stands on every page, a
  // form, and what is written from a list or by the look of the site.
  function elsewhere(target) {
    settle();
    keepAll();
    moves++;
    turn();
    chosen = filling = null;
    resting = false;
    place();
    var bar = target.closest("header,nav,footer"), block = target.closest("section,form"), form = block && (block.matches("form") ? block : block.querySelector("form"));
    var own = form && /^\/form\//.test(form.getAttribute("action") || ""), words = !bar && !own && Array.prototype.some.call(target.childNodes, function (n) { return n.nodeType === 3 && n.data.trim(); });
    heading.textContent = bar ? "This is on every page" : own ? "This is a form" : words ? "This is kept somewhere else" : "This is the page itself";
    show(
      el("p", { text: bar ? "The menu, the name and the foot of your site are changed in one place, and change on every page."
        : own ? "What it asks, and what it says, is kept with your forms."
        : words ? "These words are not written on this page. They come from a list, or from the look of your site." : "Touch words or a picture to change them." }),
      own ? el("p", {}, el("a", { "class": "btn btn-tonal", href: "/forms", text: "Open your forms" })) : null,
      wholeSite(), overview());
    heading.focus({ preventScroll: true });
  }

  // ---- Rings: what is chosen, drawn over the page -------------------------

  // The look of what is drawn over the page. It is put in from here, so the
  // page itself holds nothing of it and is what a visitor gets.
  // What moves by itself is still while it is being changed, and a bar that
  // stays in sight does not lie over what was chosen.
  var LOOK = "html.qz-touch *{animation:none!important}html.qz-touch header{position:static!important}html.qz-touch{cursor:default}html.qz-touch a,html.qz-touch button,html.qz-touch summary,html.qz-touch label,html.qz-touch input{cursor:pointer}" +
    ".qz-ring{position:absolute;z-index:2147483000;pointer-events:none;box-sizing:border-box;border-radius:8px;outline:3px solid #0b57d0;box-shadow:0 0 0 5px #fff}" +
    ".qz-hover{outline:2px dashed #0b57d0;box-shadow:none;background:rgb(11 87 208/.08)}" +
    ".qz-part{outline:2px solid #7b4dff;outline-offset:-2px;box-shadow:inset 0 0 0 4px #fff;border-radius:0}" +
    ".qz-glow{outline:4px solid #7b4dff;outline-offset:-4px;box-shadow:none;background:rgb(123 77 255/.14)}" +
    ".qz-typing{outline:none;cursor:text!important;min-width:1ch}" +
    ".qz-grip{position:absolute;z-index:2147483001;inset-inline-end:8px;width:44px;height:44px;display:grid;place-items:center;border-radius:12px;background:#7b4dff;color:#fff;font:700 24px/1 system-ui;cursor:grab;touch-action:none;user-select:none;box-shadow:0 0 0 2px #fff,0 2px 8px rgb(0 0 0/.35)}" +
    ".qz-held{cursor:grabbing}" +
    ".qz-land{position:absolute;z-index:2147483001;inset-inline:0;height:6px;border-radius:3px;background:#7b4dff;box-shadow:0 0 0 2px #fff;pointer-events:none}" +
    "@media (prefers-reduced-motion:no-preference){.qz-hover,.qz-on,.qz-land{transition:left .16s ease-out,top .16s ease-out,width .16s ease-out,height .16s ease-out}}" +
    "@media (forced-colors:active){.qz-ring{outline-color:Highlight}.qz-grip{border:2px solid ButtonText}.qz-land{background:Highlight;forced-color-adjust:none}}";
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
    var w = d.defaultView, gap = kind === "on" || kind === "hover" ? 5 : 0;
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
      grip(box);
      ring("on", chosen && chosen.it ? rects(chosen.it) : []);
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

  var held = null;
  function grip(box) {
    var d = doc(), was = d && d.querySelector(".qz-grip");
    if (held) return;
    if (was) was.remove();
    if (!box || state.readonly || count() < 2 || !mouse) return;
    var g = d.createElement("div");
    g.className = "qz-grip";
    g.setAttribute("aria-hidden", "true");
    g.title = "Drag to move this part. Move up and Move down do the same.";
    g.textContent = "⠿";
    g.style.top = Math.max(box.top, 0) + d.defaultView.scrollY + 8 + "px";
    d.documentElement.append(g);
    g.addEventListener("pointerdown", function (e) {
      e.preventDefault();
      g.setPointerCapture(e.pointerId);
      held = { n: chosen.n, y: e.clientY, to: chosen.n, line: d.createElement("div"), at: 0, drawn: state.drawn };
      held.line.className = "qz-land";
      g.classList.add("qz-held");
      glide();
    });
    g.addEventListener("pointermove", function (e) { if (held) held.y = e.clientY; });
    g.addEventListener("pointerup", function () { drop(true); });
    g.addEventListener("pointercancel", function () { drop(false); });
  }
  // glide follows the hand: the line where it would land, and the page moving
  // under it at the edges.
  function glide() {
    if (!held) return;
    var d = doc(), w = d.defaultView, best = Infinity;
    if (held.y < 60) w.scrollBy(0, -12);
    else if (held.y > w.innerHeight - 60) w.scrollBy(0, 12);
    for (var i = 0; i < count(); i++) {
      var b = around(i);
      if (!b) continue;
      [[b.top, i], [b.bottom, i + 1]].forEach(function (edge) {
        var far = Math.abs(edge[0] - held.y);
        if (far < best) { best = far; held.at = edge[0]; held.to = edge[1] > held.n ? edge[1] - 1 : edge[1]; }
      });
    }
    held.line.style.top = held.at + w.scrollY - 2 + "px";
    if (!held.line.isConnected) d.documentElement.append(held.line);
    requestAnimationFrame(glide);
  }
  function drop(put) {
    if (!held) return;
    var was = held;
    held = null;
    was.line.remove();
    if (put && was.to !== was.n) act({ "do": "to", path: "sections." + was.n, to: was.to, drawn: was.drawn });
    else place();
  }

  // ---- Choosing ------------------------------------------------------------

  // choose shows something in the panel: a value, a part, or every part.
  function choose(what, how) {
    how = how || {};
    settle();
    keepAll();
    if (!how.drawn) { moves++; turn(); }
    chosen = what;
    filling = null;
    resting = !what;
    if (!what) {
      heading.textContent = "Touch what you want to change";
      var hint = el("p", { "class": "hint", text: "Touch any words or picture on the page. Or choose a part here." });
      // On a telephone the page has the room until the list is asked for.
      if (small.matches && !state.readonly) show(el("details", { "class": "change-more", open: listed, on: { toggle: function () { listed = this.open; } } },
        [el("summary", { text: "All parts of the page" }), toFill(), overview(), wholeSite()]));
      else show(hint, toFill(), overview(), wholeSite());
      place();
      if (how.focus) heading.focus({ preventScroll: true });
      return;
    }
    if (what.path && !what.it) what.it = itemOf(what.path);
    var f = what.path && field(what.path);
    // Words with a blank in them: the blank is what is asked for, and the rest
    // is written already.
    if (f && !what.asks && !what.whole && !state.readonly && !blank(f)) what.asks = asked(says(f))[0];
    if (f && what.asks) showAsk(what, f); else if (f) showValue(what, f); else showPart(what.n);
    place();
    panel.scrollTop = 0;
    if (!calm.matches && !how.quiet && inside.animate) inside.animate([{ opacity: 0, transform: "translateY(6px)" }, { opacity: 1, transform: "none" }], { duration: 180, easing: "ease-out" });
    if (how.quiet) return;
    if (!how.touch && what.it) what.it.host.scrollIntoView({ block: "center", behavior: calm.matches ? "instant" : "smooth" });
    var box = f && inside.querySelector("input,textarea,select,button");
    if (how.mouse && f && !filling && what.it && !what.it.attr && asDrawn(what.it, f) && !state.readonly) { typeOn(what.it, f, how); return; }
    // A finger that touched words may only have meant to move them, and a
    // keyboard coming up would hide half the page: the box is there to touch.
    if (box && (how.focus === "box" || how.touch && mouse)) box.focus({ preventScroll: true });
    else heading.focus({ preventScroll: true });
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
    show(
      el("p", { "class": "hint", text: where(what.n) }),
      shared(p),
      el("div", { "class": "change-fields" }, with_.map(box)),
      el("p", { "class": "actions" }, el("button", { type: "button", text: "Done", on: { click: function () { keepAll(); choose(null, { focus: true }); } } })),
      p ? smaller(f, p) : null,
      p ? el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-tonal", text: "The whole part: " + p.name, on: { click: function () { choose({ n: what.n }, { focus: "heading" }); } } })) : null);
  }

  // smaller are the things done to less than a part: the line of a card, the
  // column of a table, the card.
  function smaller(f, p) {
    var out = el("div"), m = /\.(columns|cells)\.(\d+)$/.exec(f.path), l = !m && f.card && /^(sections\.\d+\.[a-z_]+\.[a-z_]+\.\d+\.[a-z_]+)\.(\d+)$/.exec(f.path);
    if (l) out.append(acts("This line", f.path, "line", Number(l[2]) + 1, linesIn(f.n, l[1])) || "");
    if (m) out.append(acts("This column", f.path, "column", Number(m[2]) + 1, p.columns) || "");
    if (f.card) out.append(acts("This " + p.entry.toLowerCase(), f.path, "card", f.card, p.cards) || "", oneMoreLine(p, f.n, f.card) || "");
    return out;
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
  // into.
  function showAsk(what, f) {
    var b = blanks().filter(function (b) { return b.asks === what.asks; })[0] || { places: 1 }, all = !blank(f), long = !all && f.kind === "long";
    var phone = /phone/i.test(what.asks), mail = /mail/i.test(what.asks), shows = [];
    var input = el(long ? "textarea" : "input", { id: "b-ask", type: long ? null : "text", rows: long ? 3 : null, dir: "auto", "aria-describedby": "b-ask-h b-ask-e",
      inputmode: phone ? "tel" : mail ? "email" : null, autocomplete: phone ? "tel" : mail ? "email" : "off" });
    var why = el("p", { id: "b-ask-e", "class": "hint bad", hidden: true });
    input.value = tried[what.asks] || "";
    var ask = { asks: what.asks, input: input, why: why };
    function put() {
      if (input.value.trim()) { fill(ask, input.value.trim(), true); return; }
      why.textContent = "Write it here first, or leave it out.";
      why.hidden = false;
      input.focus();
    }
    input.addEventListener("input", function () {
      why.hidden = true;
      input.removeAttribute("aria-invalid");
      shows.forEach(function (m) { m.textContent = input.value || what.asks; });
    });
    input.addEventListener("keydown", function (e) { if (e.key === "Enter" && !e.isComposing && !long) { e.preventDefault(); put(); } });
    heading.textContent = big(what.asks);
    show(
      el("p", { "class": "hint", id: "b-ask-h", text: "Only you know this." + (b.places > 1 ? " It goes in " + b.places + " places on this page." : "") + " " + where(what.n) + "." }),
      el("div", { "class": "change-field" }, [el("label", { "for": "b-ask", text: big(what.asks) }), input, why]),
      all ? el("blockquote", { "class": "change-ask", dir: "auto" }, says(f).split(/(\[\[[^\[\]\n]{1,120}\]\])/).map(function (w, i) {
        if (!(i % 2)) return w;
        var asks = w.slice(2, -2).trim(), m = el("mark", { text: asks === what.asks && input.value || asks });
        if (asks === what.asks) shows.push(m);
        return m;
      })) : null,
      el("p", { "class": "actions" }, [el("button", { type: "button", text: "Put it in", on: { click: put } }),
        el("button", { type: "button", "class": "btn-text", text: "Leave this out", on: { click: function () { input.value = ""; fill(ask, "", true); } } })]),
      el("p", { "class": "actions" }, [all ? el("button", { type: "button", "class": "btn-text", text: "Change all of these words", on: { click: function () { choose({ n: what.n, path: f.path, whole: true }, { focus: "box" }); } } }) : null,
        el("button", { type: "button", "class": "btn-text", text: "All parts", on: { click: function () { choose(null, { focus: true }); } } })]));
    filling = ask;
  }

  function where(n) {
    return n < 0 ? "At the top of the page" : "Part " + (n + 1) + " of " + count() + ": " + part(n).name;
  }
  function shared(p) {
    return p && p.shared ? el("p", { "class": "notice", text: "This part is shown on " + p.uses + (p.uses === 1 ? " page" : " pages") + ". Its words change on all of them." }) : null;
  }

  // showPart is a part as a whole: moved, copied, taken away, and every word
  // in it in reading order.
  function showPart(n) {
    var p = part(n), fields = fieldsOf(n), looks = fields.filter(function (f) { return f.look; }), card = 0, out = [];
    heading.textContent = nameOf(n);
    fields.filter(function (f) { return !f.look; }).forEach(function (f) {
      if (p && f.card && f.card !== card) {
        if (card) out.push(oneMoreLine(p, n, card));
        card = f.card;
        out.push(el("h3", { text: p.entry + " " + card }));
      }
      out.push(box(f));
    });
    if (card) out.push(oneMoreLine(p, n, card));
    show(
      el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-text", text: "All parts", on: { click: function () { choose(null, { focus: true }); } } })),
      el("p", { "class": "hint", text: where(n) }),
      shared(p),
      p ? acts("The whole part", "sections." + n, "part", p.first ? 1 : 2, p.last ? 1 : 3) : null,
      state.readonly ? null : el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-tonal", on: { click: function () { adding(n); } } }, [icon("add"), n < 0 ? "Add something below the top" : "Add something below this"])),
      p && p.from ? el("p", {}, ["What it shows comes from another screen. ", el("a", { href: p.from, text: "Open " + (p.screen || "it") }), "."]) : null,
      el("div", { "class": "change-fields" }, out),
      looks.length ? el("details", {}, [el("summary", {}, ["How it looks", el("span", { "class": "chev" }, icon("expand_more"))]), el("div", { "class": "change-fields" }, looks.map(box))]) : null);
  }

  // toFill is what only the owner knows and the page still waits for.
  function toFill() {
    var all = blanks();
    if (!all.length || state.readonly) return null;
    return el("div", { "class": "change-fill" }, [
      el("h3", { text: all.length === 1 ? "One thing only you know" : all.length + " things only you know" }),
      el("p", { "class": "hint", text: "The page can be published once they are filled in or taken away." }),
      el("ul", { "class": "change-list" }, all.slice(0, 4).map(function (b) {
        return el("li", {}, el("button", { type: "button", "class": "change-go", "data-row": "fill " + b.asks, on: { click: function () { choose(b, { focus: "box" }); } } },
          el("strong", { text: big(b.asks) })));
      })),
      all.length > 4 ? el("p", { "class": "hint", text: "And " + (all.length - 4) + " more after these." }) : null]);
  }

  // overview is every part of the page, to go to without touching it.
  function overview() {
    var list = el("ol", { "class": "change-list" });
    for (var i = -1; i < count(); i++) (function (n) {
      list.append(el("li", {}, el("button", { type: "button", "class": "change-go", "data-row": "part " + n, on: {
        click: function () { choose({ n: n }, { focus: "heading" }); see(n); },
        mouseenter: function () { var b = n >= 0 && around(n); ring("hover", b ? [b] : []); },
        mouseleave: function () { ring("hover", []); }
      } }, [el("strong", { text: nameOf(n) }), el("span", { text: sample(n) })])));
    })(i);
    return list;
  }
  function wholeSite() {
    var bar = root.querySelector("[data-whole]");
    return bar ? bar.content.cloneNode(true) : null;
  }

  // acts are the things done to a part, a card, a line or a column.
  function acts(title, path, of, at, most) {
    if (state.readonly) return null;
    var id = "c-acts-" + of, right = of === "column" && doc() && getComputedStyle(doc().documentElement).direction === "rtl";
    // The four stay where they are: one that would do nothing says so, and the
    // next press of the same finger is never another button.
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
      el("h3", { id: id, text: title }),
      button("up", of !== "column" ? "Move up" : right ? "Move right" : "Move left", of === "column" ? (right ? "right" : "left") : "up", false, at > 1 ? "" : "It is the first already."),
      button("down", of !== "column" ? "Move down" : right ? "Move left" : "Move right", of === "column" ? (right ? "left" : "right") : "down", false, at < most ? "" : "It is the last already."),
      button("copy", "Another like it", "copy"),
      button("remove", "Take it away", "remove", true)
    ]);
  }

  // ---- Boxes ----------------------------------------------------------------

  function idOf(f) { return "b-" + f.path.replace(/\./g, "-"); }
  function wrong(f, why) {
    var input = document.getElementById(idOf(f)), at = document.getElementById(idOf(f) + "-e");
    if (!input || !at) return;
    at.textContent = why;
    at.hidden = !why;
    if (why) input.setAttribute("aria-invalid", "true"); else input.removeAttribute("aria-invalid");
  }

  function box(f) {
    var id = idOf(f), input;
    if (f.kind === "picture") return pictureBox(f, id);
    if (f.kind === "icon") return iconBox(f, id);
    if (f.choices && f.choices.length) return choiceBox(f, id);
    if (!state.readonly && !blank(f) && asked(says(f)).length && !(chosen && chosen.whole)) return gapBox(f);
    if (f.kind === "link") return linkBox(f, id);
    if (f.kind === "file") return el("div", { "class": "change-field" }, [el("p", { "class": "change-label", text: f.label }), el("p", {}, el("a", { href: "/change?view=list&page=" + encodeURIComponent(page), text: "Choose it on the list" }))]);
    if (f.kind === "long") input = el("textarea", { id: id, rows: 3 });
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
      if (out) out.hidden = !!input.value;
      wait(f, input.value);
      mirror(f, input.value);
      clearTimeout(late);
      // An emptied box is thought about, and saved when it is left.
      if (input.value) late = setTimeout(function () { keep(f); }, 4000);
    });
    input.addEventListener("change", function () { clearTimeout(late); wait(f, input.value); keep(f); });
    input.addEventListener("keydown", function (e) {
      if (e.key === "Enter" && !e.isComposing && input.tagName === "INPUT") { e.preventDefault(); clearTimeout(late); wait(f, input.value); keep(f); }
      if (e.key === "Escape" && (keyOf(f) in waiting || says(f) !== start.value)) {
        e.stopPropagation();
        clearTimeout(late);
        input.value = cancel(f, start);
        mirror(f, input.value || f.value);
        tell("The words are as they were.");
      }
    });
    input.addEventListener("focus", function () { if (chosen && !chosen.it) lead(f); });
    // Said again in a box that was made again.
    var why = w && w.refused !== undefined && w.refused === w.value ? "This could not be saved as it is." : w && w.clash ? "Somebody changed this too. Choose above which stays." : "";
    if (why) input.setAttribute("aria-invalid", "true");
    if (blank(f) && !state.readonly) out = el("p", { "class": "actions", hidden: !!input.value }, el("button", { type: "button", "class": "btn-text", text: "Leave this out", on: { click: function () {
      act({ "do": "words", path: f.path, drawn: f.at, was: f.value, value: "" }, function (a) { return { n: chosen ? chosen.n : a.at, show: true }; });
    } } }));
    return el("div", { "class": "change-field" }, [labelOf(f, id), input, el("p", { id: id + "-e", "class": "hint bad", hidden: !why, text: why }), out]);
  }
  // labelOf leaves to the ear what the heading above says: which card it is in.
  function labelOf(f, id) {
    var cut = f.card && chosen && !chosen.path ? f.label.indexOf(", ") + 2 : 0;
    return cut < 3 ? el("label", { "for": id, text: f.label })
      : el("label", { "for": id }, [el("span", { "class": "visually-hidden", text: f.label.slice(0, cut) }), big(f.label.slice(cut))]);
  }
  // gapBox is words with something in them that only the owner knows.
  function gapBox(f) {
    return el("div", { "class": "change-field" }, [el("p", { "class": "change-label", text: f.label }),
      el("p", { dir: "auto" }, says(f).split(/(\[\[[^\[\]\n]{1,120}\]\])/).map(function (w, i) { return i % 2 ? el("mark", { text: w.slice(2, -2).trim() }) : w; })),
      el("p", { "class": "actions" }, asked(says(f)).map(function (a) {
        return el("button", { type: "button", "class": "btn-tonal", text: "Fill in: " + short(a, 40), on: { click: function () { choose({ n: f.n, path: f.path, asks: a }, { focus: "box" }); } } });
      }).concat(el("button", { type: "button", "class": "btn-text", text: "Change all of these words", on: { click: function () { choose({ n: f.n, path: f.path, whole: true }, { focus: "box" }); } } })))]);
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
    var kind = /^tel:/i.test(to_) ? "tel" : /^mailto:/i.test(to_) ? "mailto" : "", v = to_.replace(/^\//, "");
    var pages = Array.prototype.map.call(root.querySelector("[data-pick]").options, function (o) { return o.value; });
    var own = pages.filter(function (n) { return to_ === "/" + n || n === "index" && to_ === "/"; })[0];
    var lost = !own && !kind && /^\/[^/]/.test(to_) && !/^\/(media|api)\//.test(to_);
    var pick = el("select", { id: id, "aria-describedby": id + "-e", disabled: state.readonly }, [
      el("option", { value: "", text: "Nowhere yet" }),
      lost ? el("option", { value: to_, text: "A page that is not there: " + to_ }) : null,
      el("optgroup", { label: "A page of yours" }, pages.map(function (n) { return el("option", { value: n === "index" ? "/" : "/" + n, text: n === "index" ? "The first page" : n }); })),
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
      if (k === "https") value = !to || /^(https?:|\/|#)/i.test(to) ? to : "https://" + to;
      if (rest.hidden === false && !to) return;
      wait(f, value);
      keep(f);
    }
    var hand = pointed(pick), left = false;
    pick.addEventListener("change", function () {
      shape();
      left = !hand();
      if (!rest.hidden) { more.value = ""; if (!left) more.focus(); } else if (!left) set();
    });
    pick.addEventListener("blur", function () { if (left && rest.hidden) set(); left = false; });
    pick.addEventListener("keydown", function (e) { if (e.key === "Enter" && left && rest.hidden) { e.preventDefault(); left = false; set(); } });
    more.addEventListener("change", set);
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
  function left() { if (typing) { var f = typing.f; settle(); keep(f); } }
  // settle ends typing on the page and leaves it as it was drawn.
  function settle() {
    if (!typing) return;
    var t = typing;
    typing = null;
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
    if (later) { var to = later; later = null; redraw(to); }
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
      var words = find.value.trim().toLowerCase(), has = all.filter(function (d) { return d.words.toLowerCase().indexOf(words) >= 0 || d.name.indexOf(words) >= 0; });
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
        if (!a.pictures.length) grid.append(el("p", { "class": "hint", text: find.value ? "None of your pictures is called that." : "You have no pictures yet. Bring one in above." }));
        if (a.more) grid.append(el("p", { "class": "hint", text: "And " + a.more + " more. Search to find one." }));
      }).catch(function () { grid.replaceChildren(el("p", { "class": "hint bad", text: "Your pictures could not be fetched. Close this and try again." })); });
    }
    file.addEventListener("change", function () {
      if (!file.files[0]) return;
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
    var shown = dialog(f.value ? "Change the picture" : "Choose a picture", el("div", { "class": "change-scroll" }, [
      el("div", { "class": "change-field" }, [el("label", { "for": "c-file", text: "Bring one from this device" }), file]), about,
      el("h3", { text: "Or use one of yours" }),
      el("div", { "class": "change-field" }, [el("label", { "for": "c-find", text: "Search your pictures" }), find]), grid]));
    look();
  }

  // ---- The rest of the screen -----------------------------------------------

  function keys(e) {
    var box = e.target.closest && e.target.closest("input,textarea,select,[contenteditable]");
    if ((e.ctrlKey || e.metaKey) && !e.altKey && /^[zy]$/i.test(e.key) && !box) {
      e.preventDefault();
      var again = e.key.toLowerCase() === "y" || e.shiftKey;
      if (!root.querySelector(again ? "[data-redo]" : "[data-undo]")[again ? "hidden" : "disabled"]) act({ "do": again ? "redo" : "undo" }, after);
    }
    if (e.key === "Escape" && held) { drop(false); return; }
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
      holder.setAttribute("data-at", b.getAttribute("data-width"));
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

  frame.addEventListener("load", framed);
  if (doc() && doc().readyState === "complete" && doc().querySelector('meta[name="quilzo-change"]')) framed();
})();
