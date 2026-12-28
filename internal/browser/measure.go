// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// What is wrong with a page as it is drawn, measured and not judged from a
// picture.
//
// Two things only a browser knows: whether the page is wider than the
// screen, and whether words can be told from what is painted behind them,
// by the ratio WCAG 2.2 1.4.3 asks for. Where a picture or a gradient is
// behind them no number says it, and nothing is said. What the markup alone
// shows is internal/a11y's.

// maxFlaws bounds what is said of one kind on one page.
const maxFlaws = 5

// Measure says what is wrong with the page at a path of the site h serves,
// at a phone's width or a desk's, each in a line somebody can act on.
func Measure(ctx context.Context, b *cdp.Browser, h http.Handler, base *url.URL, path string, phone bool) ([]string, error) {
	page, _, end, err := drawn(ctx, b, h, base, path, phone)
	if err != nil {
		return nil, err
	}
	defer end()
	var found []struct {
		Kind string  `json:"kind"`
		What string  `json:"what"`
		By   float64 `json:"by"`
		Need float64 `json:"need"`
	}
	if err := page.Run(ctx, measured, []any{maxFlaws}, false, &found); err != nil {
		return nil, err
	}
	screen := "a computer's screen"
	if phone {
		screen = "a phone's screen"
	}
	var out []string
	for i, f := range found {
		if i == 2*maxFlaws {
			break
		}
		what := "“" + plaintext.Clip(strings.Join(strings.Fields(plaintext.Clean(f.What)), " "), 100, "…") + "”"
		switch f.Kind {
		case "wide":
			out = append(out, fmt.Sprintf("is wider than %s: %s runs %.0f pixels off the side", screen, what, f.By))
		case "faint":
			out = append(out, fmt.Sprintf("has words that are hard to read, too close in colour to what is behind them: %s, at %.1f to 1 where %g is needed", what, f.By, f.Need))
		}
	}
	return out, nil
}

const measured = `function(most){
  const out = [], root = document.documentElement, wide = root.clientWidth;
  const short = s => (s || '').replace(/\s+/g, ' ').trim().slice(0, 100);
  const add = (kind, what, by, need) => {
    const same = out.filter(f => f.kind === kind);
    if (same.length < most && !same.some(f => f.what === what)) out.push({kind, what, by, need: need || 0});
  };
  const seen = el => el.checkVisibility({checkOpacity: true, checkVisibilityCSS: true});

  if (root.scrollWidth > wide + 1) {
    let worst = null, by = 1;
    for (const el of document.body.querySelectorAll('*')) {
      const r = el.getBoundingClientRect(), past = r.right + scrollX - wide;
      if (r.width && past >= by && seen(el)) { worst = el; by = past; }
    }
    add('wide', worst ? short(worst.innerText || worst.getAttribute('alt') || worst.getAttribute('aria-label') || worst.tagName.toLowerCase()) : 'something', Math.round(root.scrollWidth - wide));
  }

  const cv = document.createElement('canvas'); cv.width = cv.height = 1;
  const cx = cv.getContext('2d', {willReadFrequently: true}), known = new Map(), back = new Map();
  const rgba = c => {
    if (!known.has(c)) {
      cx.clearRect(0, 0, 1, 1); cx.fillStyle = '#000'; cx.fillStyle = c; cx.fillRect(0, 0, 1, 1);
      known.set(c, Array.from(cx.getImageData(0, 0, 1, 1).data));
    }
    return known.get(c);
  };
  const on = (top, under) => [0, 1, 2].map(i => (top[i] * top[3] + under[i] * (255 - top[3])) / 255);
  const light = c => {
    const f = v => (v /= 255) <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
    return 0.2126 * f(c[0]) + 0.7152 * f(c[1]) + 0.0722 * f(c[2]);
  };
  const paints = s => s.backgroundImage !== 'none' || rgba(s.backgroundColor)[3] > 0;
  // What is behind an element's words, or null when it is not one colour.
  const isPlain = (el, s) => s.backgroundImage === 'none' && s.opacity === '1' && s.filter === 'none' && s.mixBlendMode === 'normal' &&
      !['::before', '::after'].some(p => { const q = getComputedStyle(el, p); return q.content !== 'none' && q.position === 'absolute' && paints(q); });
  const behind = el => {
    if (!el) return [255, 255, 255];
    if (back.has(el)) return back.get(el);
    const s = getComputedStyle(el), own = rgba(s.backgroundColor);
    let at = null;
    if (isPlain(el, s)) {
      const under = own[3] === 255 ? [0, 0, 0] : behind(el.parentElement);
      if (under) at = on(own, under);
    }
    back.set(el, at);
    return at;
  };
  // Words lifted off the page, such as a menu laid over the opening, have
  // under them what is painted there, and not what they are inside of.
  const lifts = new Map(), lifted = el => {
    if (!el || el === root) return false;
    if (!lifts.has(el)) lifts.set(el, /absolute|fixed|sticky/.test(getComputedStyle(el).position) || lifted(el.parentElement));
    return lifts.get(el);
  };
  const painted = (el, stack) => {
    const over = [];
    for (const e of stack.slice(stack.findIndex(e => e === el || el.contains(e)))) {
      if (e !== el && el.contains(e)) continue;
      const s = getComputedStyle(e), own = rgba(s.backgroundColor);
      if (e.matches('img,video,canvas,svg') || !isPlain(e, s)) return null;
      over.push(own);
      if (own[3] === 255) break;
    }
    return over.reduceRight((under, top) => on(top, under), [255, 255, 255]);
  };
  const words = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT), range = document.createRange();
  for (let n, i = 0; (n = words.nextNode()) && i < 5000; i++) {
    const el = n.parentElement;
    if (!n.data.trim() || !el || el.closest('svg,[aria-hidden=true],[inert],:disabled,script,style,noscript,option') || !seen(el)) continue;
    const box = el.getBoundingClientRect(), s = getComputedStyle(el);
    if (box.width <= 1 || box.height <= 1 || box.right <= 0 || s.backgroundClip === 'text') continue;
    const ink = rgba(s.webkitTextFillColor || s.color);
    if (!ink[3]) continue;
    const there = () => {
      range.selectNodeContents(n);
      const r = range.getBoundingClientRect();
      return document.elementsFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    };
    const up = lifted(el);
    let under, stack;
    if (up) {
      scrollTo({top: 0, behavior: 'instant'});
      stack = there();
      if (!stack.length) { el.scrollIntoView({block: 'center', behavior: 'instant'}); stack = there(); }
      if (!stack.some(e => e === el || el.contains(e))) continue;
      under = painted(el, stack);
    } else {
      under = behind(el);
    }
    if (!under) continue;
    const two = [light(on(ink, under)), light(under)].sort((a, b) => b - a), ratio = (two[0] + 0.05) / (two[1] + 0.05);
    const size = parseFloat(s.fontSize), need = size >= 24 || size >= 18.66 && s.fontWeight >= 700 ? 3 : 4.5;
    if (ratio >= need - 0.05) continue;
    // Words with something else behind them are not judged by what is around
    // them, and words under something are not seen at all.
    if (!up) {
      el.scrollIntoView({block: 'center', behavior: 'instant'});
      stack = there();
    }
    if (!stack.some(e => e === el || el.contains(e))) continue;
    if (!up && stack.some(e => !e.contains(el) && !el.contains(e) && (e.matches('img,video,canvas,svg') || paints(getComputedStyle(e))))) continue;
    add('faint', short(n.data), Math.round(ratio * 10) / 10, need);
  }
  return out;
}`
