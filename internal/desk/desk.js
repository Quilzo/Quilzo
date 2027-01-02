// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// The page works without this. With it, what is pressed changes the page in
// place: only the parts that are different are put in, so what somebody has
// opened stays open, and what they are writing stays written.
'use strict';
(() => {
  const body = document.body;
  const at = () => body.dataset.at;
  let waiting = null, last = 0, held = false;

  // A button that is being pressed is not changed under the finger, and the
  // second click of a double click is no second wish.
  for (const [on, off] of [['pointerdown', 'pointerup'], ['keydown', 'keyup']]) {
    addEventListener(on, e => { held = !!e.target.closest?.('button') && (on === 'pointerdown' || e.key === ' '); }, true);
    addEventListener(off, () => { setTimeout(() => { held = false; }, 0); }, true);
  }
  addEventListener('pointercancel', () => { held = false; }, true);
  // The browser counts anew when the button was drawn anew, so this counts.
  let once = { t: -1e9 };
  addEventListener('click', e => {
    if (!e.detail || !e.target.closest?.('button')) return; // a key, or no button
    const twice = e.timeStamp - once.t < 450 && Math.hypot(e.clientX - once.x, e.clientY - once.y) < 12;
    once = { t: e.timeStamp, x: e.clientX, y: e.clientY };
    if (twice) { e.preventDefault(); e.stopPropagation(); }
  }, true);
  const letGo = async () => { while (held) await new Promise(ok => setTimeout(ok, 40)); };

  const opened = root => new Set([...root.querySelectorAll('details[open][id]')].map(d => d.id));
  const focused = () => {
    const e = document.activeElement;
    if (!e || e === body || e.id === 'text') return null;
    return { id: e.id, name: e.getAttribute('aria-label') || e.textContent, article: e.closest('article')?.id };
  };

  // put takes what is new from a page and gives the parts that came.
  function put(html, asked) {
    const next = new DOMParser().parseFromString(html, 'text/html');
    if (!next.body.dataset.at) throw new Error('not a page');
    const open = opened(document), had = focused(), scroll = document.getElementById('scroll');
    const keep = root => { for (const d of root.querySelectorAll('details[id]')) if (open.has(d.id)) d.open = true; };
    const came = [];
    document.title = next.title;

    const side = next.getElementById('side'), old = document.getElementById('side');
    const logo = old.querySelector('.name'), mood = next.body.dataset.mood || '';
    for (const c of [...side.children]) if (c.classList.contains('name')) c.replaceWith(logo.cloneNode(true));
    if (side.innerHTML !== old.innerHTML) old.replaceChildren(...side.childNodes);
    if (mood !== (body.dataset.mood || '')) feel(mood);
    body.dataset.v = next.body.dataset.v;
    body.toggleAttribute('data-busy', next.body.hasAttribute('data-busy'));

    const thread = document.getElementById('thread'), fresh = next.getElementById('thread');
    if (thread && fresh) {
      const main = document.getElementById('main');
      main.className = next.getElementById('main').className;
      const hello = document.getElementById('hello');
      if (hello && !next.getElementById('hello')) hello.remove();
      if (!hello && next.getElementById('hello')) { thread.before(next.getElementById('hello')); scroll.scrollTop = 0; }
      else if (hello && next.getElementById('hello') && hello.innerHTML !== next.getElementById('hello').innerHTML) hello.replaceChildren(...next.getElementById('hello').childNodes);
      const have = new Map([...thread.children].map(a => [a.id, a]));
      let before = null;
      for (const a of [...fresh.children]) {
        const o = have.get(a.id);
        have.delete(a.id);
        if (!o) {
          a.classList.add('new'); keep(a);
          before ? before.after(a) : thread.prepend(a);
          came.push(a); before = a;
        } else if (o.dataset.kind === 'work' && a.dataset.kind === 'work') {
          // Only the count changes: the button stays the same button.
          const was = o.querySelectorAll('.work p, .work .quiet'), now = a.querySelectorAll('.work p, .work .quiet');
          if (was[0].firstChild.data !== now[0].firstChild.data) was[0].firstChild.data = now[0].firstChild.data;
          if (was[1].textContent !== now[1].textContent) was[1].textContent = now[1].textContent;
          before = o;
        } else if (o.innerHTML !== a.innerHTML) {
          keep(a);
          if (o.dataset.kind !== a.dataset.kind) came.push(a);
          o.replaceWith(a); before = a;
        } else before = o;
      }
      for (const gone of have.values()) gone.remove();
    } else if (next.getElementById('paper')) {
      const paper = next.getElementById('paper');
      keep(paper);
      if (paper.innerHTML !== document.getElementById('paper').innerHTML) document.getElementById('paper').replaceWith(paper);
      const note = document.getElementById('note'), said = next.getElementById('note').textContent;
      if (note.textContent !== said) note.textContent = said;
    }

    if (had && (!document.activeElement || document.activeElement === body)) {
      const all = [...document.querySelectorAll('main button, main a, main summary, main input')];
      const same = (had.id && document.getElementById(had.id)) ||
        all.find(e => (e.getAttribute('aria-label') || e.textContent) === had.name && e.closest('article')?.id === had.article);
      const then = same || came.at(-1)?.querySelector('h3, button') || document.getElementById('text') || document.querySelector('main h1');
      if (then) { if (/^H\d$/.test(then.tagName)) then.tabIndex = -1; then.focus({ preventScroll: true }); }
    }
    if (came.length && scroll) {
      const a = came.at(-1), calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
      requestAnimationFrame(() => {
        const tall = a.offsetHeight > scroll.clientHeight * .8;
        (asked && came.length > 1 && !tall ? a : came[0]).scrollIntoView({ block: tall ? 'start' : 'end', behavior: calm ? 'auto' : 'smooth' });
      });
    }
    if (body.hasAttribute('data-busy')) wait();
  }

  function feel(mood) {
    body.dataset.mood = mood;
    const w = document.querySelector('.name .word');
    if (!w) return;
    w.setAttribute('class', 'word');
    void w.getBoundingClientRect();
    if (mood) w.setAttribute('class', 'word ' + mood);
  }
  // While work goes on, the point reads along the word again and again.
  document.addEventListener('animationend', e => {
    if (e.animationName === 'word-read-x' && body.dataset.mood === 'work') feel('work');
  });

  async function wait() {
    if (waiting) return;
    waiting = new AbortController();
    const mine = ++last;
    try {
      const r = await fetch('/wait?v=' + body.dataset.v + '&at=' + encodeURIComponent(at()), { signal: waiting.signal });
      const html = await r.text();
      await letGo();
      waiting = null;
      if (r.ok && mine === last) put(html, false);
    } catch (e) {
      waiting = null;
      if (e.name !== 'AbortError') setTimeout(look, 1000);
    }
  }

  async function look() {
    try {
      const mine = last, r = await fetch(at(), { headers: { 'X-Part': '1' } }), html = await r.text();
      await letGo();
      if (r.ok && mine === last) put(html, false); // not over something newer
    } catch { /* the window is closing */ }
  }

  document.addEventListener('submit', async e => {
    const form = e.target;
    if (form.method !== 'post') return;
    e.preventDefault();
    if (form.dataset.sent) return; // and what was written meanwhile stays written
    const by = e.submitter, data = new URLSearchParams(new FormData(form, by));
    const text = form.id === 'ask' && document.getElementById('text'), said = text && text.value;
    if (text) {
      if (!said.trim()) { text.focus(); return; }
      text.value = '';
    }
    form.dataset.sent = '1';
    waiting?.abort(); waiting = null; last++;
    const path = new URL(form.action).pathname;
    try {
      const r = await fetch(path, { method: 'POST', body: data, headers: { 'X-Part': '1' } });
      if (r.status === 403) { location.reload(); return; }
      const html = await r.text();
      if (!r.ok) throw new Error(html);
      if ((path === '/new' || path === '/talk') && at() !== '/') { location.assign('/'); return; }
      put(html, true);
      if (path === '/new') document.getElementById('text')?.focus();
    } catch {
      if (text && !text.value) text.value = said; // it was not heard, so it is not lost
      setTimeout(look, 300);
    } finally { delete form.dataset.sent; }
  });

  // Something may have been done while nobody was looking: behind the window of
  // the web app this page is not hidden, and the app may be made by now.
  document.addEventListener('visibilitychange', () => { if (!document.hidden && !waiting) look(); });
  addEventListener('focus', () => { if (!waiting) look(); });

  const s = document.getElementById('scroll');
  if (s && at() === '/' && document.getElementById('thread')?.children.length) s.scrollTop = s.scrollHeight;
  if (body.hasAttribute('data-busy')) wait();
})();
