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
  var said = root.querySelector("[data-said]");
  var kinds = root.querySelector("[data-kinds]");
  var calm = window.matchMedia("(prefers-reduced-motion: reduce)");
  var fine = window.matchMedia("(hover: hover) and (pointer: fine)");

  // What the drawn page says of itself, and what on it was found.
  var state = null, items = [], coming = null;
  // What is chosen: a part (n, -1 above the parts) and a value on it, or
  // nothing. go is where to be after the page is drawn again.
  var small = window.matchMedia("(max-width: 59.99rem) and (min-height: 34rem)"), listed = false;
  var chosen = null, go = null, typing = null;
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
        if (end) items.push({ path: m[1], from: c, to: end, host: c.parentElement });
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
    var pic = items.filter(function (it) { return (it.attr === "src" || it.attr === "poster") && (it.host === target || it.host.contains(target) || target.contains(it.host) && target.children.length < 3); })[0];
    if (pic) return pic;
    if (near && partAt(near.from) === partAt(target)) return near;
    return items.filter(function (it) { return it.attr === "href" && it.host.contains(target); })[0] || null;
  }

  // ---- What the page's state says -----------------------------------------

  function part(n) { return n >= 0 && state ? state.parts[n] : null; }
  function fieldsOf(n) { return n < 0 ? state.top : (part(n) || { fields: [] }).fields; }
  function field(path) {
    var m = /^sections\.(\d+)\./.exec(path), n = m ? Number(m[1]) : -1;
    var f = fieldsOf(n).filter(function (f) { return f.path === path; })[0];
    if (f) return f;
    if (/_(label|href)$/.test(path) && fieldsOf(n).length === 0) return null;
    // Words the layout wrote where the page has none: to be filled.
    var it = items.filter(function (i) { return i.path === path && !i.attr; })[0];
    return it ? { path: path, label: "Words", kind: "words", value: "", now: wordsAt(it) } : null;
  }
  // blank is what a place left to be filled in asks for: "[[your address]]".
  // Only the owner knows it, so it is asked for and never guessed.
  function blank(f) {
    var m = /^\s*\[\[([^\]]+)\]\]\s*$/.exec(f.value || "");
    return m ? m[1] : "";
  }
  function blanks() {
    var out = [];
    for (var n = -1; n < count(); n++) fieldsOf(n).forEach(function (f) {
      if (!f.look && /\[\[[^\]]+\]\]/.test(f.value)) out.push({ n: n, path: f.path, asks: (/\[\[([^\]]+)\]\]/.exec(f.value))[1] });
    });
    return out;
  }
  function count() { return state.parts.length; }
  function nameOf(n) { return n < 0 ? "The top of the page" : part(n).name; }
  // sample is the first words of a part, to tell two of a kind apart.
  function sample(n) {
    var f = fieldsOf(n).filter(function (f) { return !f.look && f.value && (f.kind === "words" || f.kind === "long"); })[0];
    return f ? short(blank(f) ? "To fill in: " + blank(f) : f.value, 40) : "";
  }

  // ---- Sending ------------------------------------------------------------

  var line = Promise.resolve(), waiting = {}, away = false;

  function post(what) {
    var body = new URLSearchParams(what);
    body.set("page", page);
    body.set("base", state.base);
    return fetch("/change", { method: "POST", body: body, credentials: "same-origin", cache: "no-store", redirect: "manual",
      headers: { "X-Quilzo-Change": "1" } }).then(function (r) {
      if (r.type === "opaqueredirect" || r.status === 401) { away = true; throw { signed: true }; }
      if (r.status === 403) throw { said: "You may look at this page and not change it." };
      return r.json().catch(function () { throw { said: "Quilzo could not save that. Nothing was changed. Try once more." }; });
    }, function () { throw { lost: true }; });
  }
  function took(answer) {
    if (answer.base) state.base = answer.base;
    if (answer.base || answer.undo !== undefined && !answer.error) back(answer.undo, answer.redo);
    if (answer.error) { tell(answer.error, true); throw answer; }
    tell(answer.say || "Saved.");
    return answer;
  }
  function failed(e) {
    if (e && e.signed) {
      tell("You were signed out. What you wrote is still here. Sign in again in another tab, then change something here.", true);
    } else if (e && e.lost) {
      tell("Not saved yet: there is no connection. It is tried again by itself.", true);
    } else if (e && e.said) {
      tell(e.said, true);
    }
  }
  function back(undo, redo) {
    var u = root.querySelector("[data-undo]"), r = root.querySelector("[data-redo]");
    u.disabled = !undo;
    root.querySelector("[data-undo-what]").textContent = undo || "";
    r.hidden = !redo;
    root.querySelector("[data-redo-what]").textContent = redo || "";
  }

  // keep sends the words of one box, once, in the order things were done.
  function keep(f) {
    if (!(f.path in waiting)) return line;
    function again(tries) {
      if (!(f.path in waiting)) return;
      var value = waiting[f.path];
      return post({ "do": "words", path: f.path, value: value, redraw: f.redraw ? "1" : "" }).then(function (a) {
        if (waiting[f.path] === value) delete waiting[f.path];
        f.value = value;
        took(a);
        wrong(f, "");
        if (a.redraw) redraw({ n: chosen ? chosen.n : -1, path: f.path, quiet: true });
      }).catch(function (e) {
        failed(e);
        if (e && e.lost) {
          return new Promise(function (done) { setTimeout(done, Math.min(20000, 1500 * Math.pow(2, tries))); }).then(function () { return again(tries + 1); });
        }
        if (e && e.error) { delete waiting[f.path]; wrong(f, e.error); }
      });
    }
    line = line.then(function () { return again(0); });
    return line;
  }
  function keepAll() {
    Object.keys(waiting).forEach(function (path) { var f = field(path); if (f) keep(f); });
    return line;
  }
  // act does something to a card or a part. What was typed goes first.
  // One press does one thing: a second while the first is on its way, or in the
  // half second after the page came back, is a hand that shook or did not see
  // it happen, and what it would hit is another part by then.
  var steady = 0;
  function act(what, then) {
    if (panel.getAttribute("aria-busy") === "true" || performance.now() < steady) return line;
    keepAll();
    panel.setAttribute("aria-busy", "true");
    line = line.then(function () { return post(what); }).then(took).then(function (a) {
      redraw(then ? then(a) : { n: a.at, show: a.at >= 0 });
    }).catch(function (e) { panel.removeAttribute("aria-busy"); failed(e); });
    return line;
  }
  window.addEventListener("beforeunload", function (e) {
    if (Object.keys(waiting).length) { keepAll(); e.preventDefault(); }
  });
  window.addEventListener("online", keepAll);

  // ---- Showing the page ----------------------------------------------------

  // The page is drawn out of sight and takes the old one's place at the same
  // height, so a change is seen to happen and nothing goes blank.
  function redraw(to) {
    go = to || null;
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
      try { next.contentWindow.scrollTo({ top: old.contentWindow.scrollY, behavior: "instant" }); } catch (e) { /* nothing was drawn */ }
      old.remove();
      next.className = "";
      frame = next;
      panel.removeAttribute("aria-busy");
      steady = performance.now() + 500;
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
    state = JSON.parse(meta.content);
    back(state.undo, state.redo);
    read(d);
    listen(d);
    var to = go;
    go = null;
    if (!to || to.n === undefined || to.n >= count() || to.n < 0 && !to.path) { choose(null); return; }
    choose({ n: to.n, path: to.path && field(to.path) ? to.path : "" }, { quiet: to.quiet, focus: !to.quiet && "heading" });
    // Back on the button that was pressed, so that moving something three
    // places is three presses.
    var again = to.does && inside.querySelector(".change-acts [data-does=" + to.does + "]");
    if (again) again.focus({ preventScroll: true });
    if (to.show) { see(to.n); glow(to.n); }
  }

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

  // elsewhere is what stands on every page and is changed once for all.
  function elsewhere(target) {
    settle();
    chosen = null;
    place();
    var bar = target.closest("header,nav,footer");
    heading.textContent = bar ? "This is on every page" : "This is the page itself";
    show(
      el("p", { text: bar ? "The menu, the name and the foot of your site are changed in one place, and change on every page." : "Touch words or a picture to change them." }),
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
    ".qz-grip{position:absolute;z-index:2147483001;inset-inline-start:8px;width:44px;height:44px;display:grid;place-items:center;border-radius:12px;background:#7b4dff;color:#fff;font:700 24px/1 system-ui;cursor:grab;touch-action:none;user-select:none;box-shadow:0 0 0 2px #fff,0 2px 8px rgb(0 0 0/.35)}" +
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
      held = { n: chosen.n, y: e.clientY, to: chosen.n, line: d.createElement("div"), at: 0 };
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
    if (put && was.to !== was.n) act({ "do": "to", path: "sections." + was.n, to: was.to });
    else place();
  }

  // ---- Choosing ------------------------------------------------------------

  // choose shows something in the panel: a value, a part, or every part.
  function choose(what, how) {
    how = how || {};
    settle();
    keepAll();
    chosen = what;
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
    if (what.path && !what.it) what.it = items.filter(function (i) { return i.path === what.path && (!i.attr || i.attr === "src"); })[0];
    var f = what.path && field(what.path);
    if (f) showValue(what, f); else showPart(what.n);
    place();
    panel.scrollTop = 0;
    if (!calm.matches && !how.quiet && inside.animate) inside.animate([{ opacity: 0, transform: "translateY(6px)" }, { opacity: 1, transform: "none" }], { duration: 180, easing: "ease-out" });
    if (how.quiet) return;
    if (!how.touch && what.it) what.it.host.scrollIntoView({ block: "center", behavior: calm.matches ? "instant" : "smooth" });
    var box = f && inside.querySelector("input,textarea,select,button");
    if (how.mouse && f && what.it && !what.it.attr && plainWords(what.it) && !state.readonly) { typeOn(what.it, f, how); return; }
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
      f.card && p ? acts("This " + p.entry.toLowerCase(), f.path, false, f.card, p.cards) : null,
      p ? el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-tonal", text: "The whole part: " + p.name, on: { click: function () { choose({ n: what.n }, { focus: "heading" }); } } })) : null);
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
        card = f.card;
        out.push(el("h3", { text: p.entry + " " + card }));
      }
      out.push(box(f));
    });
    show(
      el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-text", text: "All parts", on: { click: function () { choose(null, { focus: true }); } } })),
      el("p", { "class": "hint", text: where(n) }),
      shared(p),
      p ? acts("The whole part", "sections." + n, true, p.first ? 1 : 2, p.last ? 1 : 3) : null,
      state.readonly ? null : el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-tonal", on: { click: function () { adding(n); } } }, [icon("add"), n < 0 ? "Add something below the top" : "Add something below this"])),
      p && p.from ? el("p", {}, ["What it shows is kept elsewhere. ", el("a", { href: p.from, text: "Open that" }), "."]) : null,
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
        return el("li", {}, el("button", { type: "button", "class": "change-go", on: { click: function () { choose({ n: b.n, path: b.path }, { focus: "box" }); } } },
          el("strong", { text: b.asks.charAt(0).toUpperCase() + b.asks.slice(1) })));
      })),
      all.length > 4 ? el("p", { "class": "hint", text: "And " + (all.length - 4) + " more after these." }) : null]);
  }

  // overview is every part of the page, to go to without touching it.
  function overview() {
    var list = el("ol", { "class": "change-list" });
    for (var i = -1; i < count(); i++) (function (n) {
      list.append(el("li", {}, el("button", { type: "button", "class": "change-go", on: {
        click: function () { choose({ n: n }, { focus: "heading" }); if (n >= 0) see(n); else frame.contentWindow.scrollTo({ top: 0, behavior: calm.matches ? "instant" : "smooth" }); },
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

  // acts are the things done to a card or a part. A button that would do
  // nothing is not offered.
  function acts(title, path, whole, at, of) {
    if (state.readonly) return null;
    var id = "c-acts-" + (whole ? "part" : "card");
    // The four stay where they are: one that would do nothing says so, and the
    // next press of the same finger is never another button.
    function button(what, name, pic, danger, off) {
      return el("button", { type: "button", "class": danger ? "btn-text danger" : "btn-tonal", "aria-describedby": id, "data-does": what, "aria-disabled": off ? "true" : null,
        on: { click: function () {
          if (off) { tell(off); return; }
          act({ "do": what, path: path, whole: whole ? "1" : "" }, whole ? function (a) {
            return { n: a.at, show: a.at >= 0, does: what };
          } : function (a) {
            // Follow the card to where it went.
            var by = what === "up" ? -1 : what === "remove" ? -1 : 1, to = at - 1 + by;
            if (what === "remove") return { n: a.at, show: true };
            return { n: a.at, does: what, path: path.replace(new RegExp("(\\.[a-z_]+\\.)" + (at - 1) + "(\\.|$)"), "$1" + to + "$2"), show: false };
          });
        } } }, [icon(pic), name]);
    }
    return el("div", { "class": "change-acts", role: "group", "aria-labelledby": id }, [
      el("h3", { id: id, text: title }),
      button("up", "Move up", "up", false, at > 1 ? "" : "It is the first already."),
      button("down", "Move down", "down", false, at < of ? "" : "It is the last already."),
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
    if (f.kind === "link") return linkBox(f, id);
    if (f.kind === "file") return el("div", { "class": "change-field" }, [el("p", { "class": "change-label", text: f.label }), el("p", {}, el("a", { href: "/change?view=list&page=" + encodeURIComponent(page), text: "Choose it on the list" }))]);
    if (f.kind === "long") input = el("textarea", { id: id, rows: 3 });
    else input = el("input", { id: id, type: f.kind === "day" ? "date" : "text", inputmode: f.kind === "number" ? "decimal" : false });
    // What the page shows is what the box holds, whoever wrote it; a blank is
    // an empty box that says what goes in it.
    input.value = said0(f);
    if (blank(f)) input.placeholder = blank(f).charAt(0).toUpperCase() + blank(f).slice(1);
    input.readOnly = !!state.readonly;
    // Whatever language it is written in, it is written from its own side.
    if (f.kind === "words" || f.kind === "long") input.dir = "auto";
    input.setAttribute("aria-describedby", id + "-e");
    var late = 0;
    input.addEventListener("input", function () {
      wait(f, input.value);
      mirror(f, input.value);
      clearTimeout(late);
      late = setTimeout(function () { keep(f); }, 4000);
    });
    input.addEventListener("change", function () { clearTimeout(late); wait(f, input.value); keep(f); });
    input.addEventListener("keydown", function (e) {
      if (e.key === "Enter" && !e.isComposing && input.tagName === "INPUT") { e.preventDefault(); wait(f, input.value); keep(f); }
      if (e.key === "Escape" && f.path in waiting) {
        e.stopPropagation();
        clearTimeout(late);
        delete waiting[f.path];
        input.value = said0(f);
        mirror(f, f.value || f.now || "");
        tell("The words are as they were.");
      }
    });
    input.addEventListener("focus", function () { if (chosen && !chosen.it) lead(f); });
    return el("div", { "class": "change-field" }, [el("label", { "for": id, text: f.label }), input, el("p", { id: id + "-e", "class": "hint bad", hidden: true }),
      blank(f) && !state.readonly ? el("p", { "class": "actions" }, el("button", { type: "button", "class": "btn-text", text: "Leave this out", on: { click: function () {
        act({ "do": "words", path: f.path, value: "" }, function (a) { return { n: chosen ? chosen.n : a.at, show: true }; });
      } } })) : null]);
  }
  // lead shows on the page what the box being filled in is about.
  function lead(f) {
    var it = items.filter(function (i) { return i.path === f.path && !i.attr; })[0];
    ring("on", it ? rects(it) : []);
  }
  function said0(f) { return blank(f) ? "" : f.value || f.now || ""; }
  function wait(f, value) {
    if (value === said0(f)) delete waiting[f.path];
    else waiting[f.path] = value;
  }
  // mirror puts the words on the page as they are typed.
  function mirror(f, value) {
    var plain = true;
    items.forEach(function (it) {
      if (it.path !== f.path || it.attr) return;
      if (!plainWords(it)) { plain = false; return; }
      if (typing && typing.it === it) return;
      while (it.from.nextSibling && it.from.nextSibling !== it.to) it.from.nextSibling.remove();
      it.to.before(it.host.ownerDocument.createTextNode(value));
    });
    var on = items.some(function (it) { return it.path === f.path; });
    // Words that were not on the page, or are drawn with headings and links,
    // are seen when the page is drawn again.
    f.redraw = !plain || !on || !value || !f.value;
    place();
  }

  // Where a button goes: a page here, a telephone, a mail address or an
  // address elsewhere, each asked for by name.
  function linkBox(f, id) {
    var kind = /^tel:/i.test(f.value) ? "tel" : /^mailto:/i.test(f.value) ? "mailto" : "", v = f.value.replace(/^\//, "");
    var pages = Array.prototype.map.call(root.querySelector("[data-pick]").options, function (o) { return o.value; });
    var here = pages.filter(function (n) { return f.value === "/" + n || n === "index" && f.value === "/"; })[0];
    var pick = el("select", { id: id, "aria-describedby": id + "-e", disabled: state.readonly }, [
      el("option", { value: "", text: "Nowhere yet" }),
      el("optgroup", { label: "A page of yours" }, pages.map(function (n) { return el("option", { value: n === "index" ? "/" : "/" + n, text: n === "index" ? "The first page" : n }); })),
      el("optgroup", { label: "Somewhere else" }, [el("option", { value: "tel", text: "Call a telephone number" }), el("option", { value: "mailto", text: "Write to a mail address" }), el("option", { value: "https", text: "Another website" })])
    ]);
    pick.value = here ? (here === "index" ? "/" : "/" + here) : kind || (v ? "https" : "");
    var more = el("input", { id: id + "-to", type: "text", autocapitalize: "off", spellcheck: "false" });
    var label = el("label", { "for": id + "-to" });
    var rest = el("div", {}, [label, more]);
    function shape() {
      var k = pick.value;
      rest.hidden = !/^(tel|mailto|https)$/.test(k);
      label.textContent = k === "tel" ? "Telephone number" : k === "mailto" ? "Mail address" : "Address of the website";
      more.inputMode = k === "tel" ? "tel" : k === "mailto" ? "email" : "url";
    }
    more.value = kind ? f.value.replace(/^[a-z]+:/i, "") : here ? "" : f.value;
    function set() {
      var k = pick.value, to = more.value.trim(), value = k;
      if (k === "tel") value = to ? "tel:" + to.replace(/[^\d+*#]/g, "") : "";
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
    return el("div", { "class": "change-field" }, [el("label", { "for": id, text: f.label }), pick, rest, el("p", { id: id + "-e", "class": "hint bad", hidden: true })]);
  }

  function pictureBox(f, id) {
    var has = /^\/?media\/([0-9a-f]+)/.exec(f.value || "");
    return el("div", { "class": "change-field" }, [
      el("p", { "class": "change-label", id: id + "-l", text: f.label }),
      has ? el("img", { "class": "change-pic", src: "/media/file/" + has[1], alt: "" }) : el("p", { "class": "hint", text: f.value ? "The picture is at an address of its own." : "There is no picture here yet." }),
      state.readonly ? null : el("p", { "class": "actions" }, [
        el("button", { type: "button", id: id, "aria-describedby": id + "-l", on: { click: function () { picturing(f); } } }, [icon("image"), f.value ? "Change the picture" : "Choose a picture"]),
        f.value ? el("button", { type: "button", "class": "btn-text danger", text: "Take the picture away", on: { click: function () { act({ "do": "picture", path: f.path, value: "" }, function (a) { return { n: chosen ? chosen.n : a.at, path: f.path }; }); } } }) : null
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
    typing = { it: it, host: host, f: f, span: !only, before: host.textContent };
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
      var t = typing;
      delete waiting[t.f.path];
      t.host.textContent = t.before;
      var input = document.getElementById(idOf(t.f));
      if (input) input.value = said0(t.f);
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
  }

  // ---- Adding a part, and choosing a picture --------------------------------

  function dialog(title, inner) {
    var id = "c-dialog-h", from = document.activeElement, box = el("dialog", { "class": "change-dialog", "aria-labelledby": id }, [
      el("header", {}, [el("h2", { id: id, text: title }), el("button", { type: "button", "class": "btn-text", text: "Close", on: { click: function () { box.close(); } } })]), inner]);
    box.addEventListener("close", function () { box.remove(); if (from && from.isConnected) from.focus({ preventScroll: true }); });
    box.addEventListener("click", function (e) { if (e.target === box) box.close(); });
    root.append(box);
    box.showModal();
    return box;
  }

  function adding(n) {
    var own = el("div", { "class": "kinds" }), far = el("div", { "class": "kinds" }), mine = el("div", { "class": "kinds" });
    Array.prototype.forEach.call(kinds.children, function (k) {
      var b = k.cloneNode(true), block = k.getAttribute("data-block");
      b.addEventListener("click", function () {
        shown.close();
        act({ "do": "add", path: n >= 0 ? "sections." + n : "", kind: k.getAttribute("data-kind") || "", block: block || "" });
      });
      (block ? mine : k.getAttribute("data-from") ? far : own).append(b);
    });
    var shown = dialog("What do you want to add?", el("div", { "class": "change-scroll" }, [own,
      mine.children.length ? el("h3", { text: "Parts you keep to use again" }) : null, mine.children.length ? mine : null,
      el("h3", { text: "What Quilzo keeps for you" }), el("p", { "class": "hint", text: "These show what you fill in elsewhere: your hours, your bookings, your reviews." }), far]));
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
      act({ "do": "picture", path: f.path, value: "/media/" + id }, function (a) { return { n: chosen ? chosen.n : a.at, path: f.path }; });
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
  function after(a) { return { n: a.at }; }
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
