// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/cdp"
	"github.com/quilzo/quilzo/internal/public"
)

// Whether the installed app works by touch, as `quilzo site check` says it:
// the site's pages laid out by a browser as a phone lays them out, and
// measured there, not guessed from the markup.
//
// Three things, each a reason a person with a phone cannot use a page:
//
//   - a control smaller than 24 by 24 CSS pixels, which WCAG 2.2 asks of
//     a target (2.5.8, level AA). Its exceptions are kept: a link inside
//     a sentence, and a small target with nothing else within a circle 24
//     pixels across centred on it. A control whose label is the size is
//     measured with its label, since pressing the label presses it.
//   - a control shown only while a pointer hovers over something, which a
//     finger cannot do: a rule for :hover that shows what is hidden, with
//     no rule for :focus-within or :focus that shows it too.
//   - a page a person cannot zoom: a viewport that turns zoom off or
//     limits it below twice (WCAG 1.4.4), or no viewport at all, which a
//     phone lays out 980 pixels wide and shrinks.
//
// The browser is the one agents browse with (quilzo browser install, or
// browser.path), started for the check and ended after it, with a profile
// of its own made for it and removed. It reaches nothing but the site,
// which is served to it from this process on this machine's loopback, and
// what it is asked is this program's own function, run in a world of its
// own beside the page (cdp.Page.Run). Without a browser, the line says so.

// touchWidth and touchHeight are the phone the pages are laid out for,
// in CSS pixels: a common Android phone's screen.
const (
	touchWidth  = 412
	touchHeight = 915
	// touchMin is WCAG 2.2's minimum target, in CSS pixels.
	touchMin = 24
	// touchPages is the most pages a check lays out.
	touchPages = 8
	// touchShown is the most small targets a page reports.
	touchShown = 20
)

// touchReport is the line, and what is behind it.
type touchReport struct {
	// Checked is false when no browser could be had; Why says why.
	Checked bool   `json:"checked"`
	Why     string `json:"why,omitempty"`
	// OK is that every page checked works by touch.
	OK    bool        `json:"ok"`
	Pages []touchPage `json:"pages"`
}

// touchPage is what one page was found to be.
type touchPage struct {
	Path string `json:"path"`
	// Problem is why it could not be laid out, such as a status.
	Problem string `json:"problem,omitempty"`
	// Viewport is what stops zoom, or "".
	Viewport string `json:"viewport,omitempty"`
	// Small are the targets below 24 by 24 pixels.
	Small []touchTarget `json:"small"`
	// More is how many small targets there were past those listed.
	More int `json:"more,omitempty"`
	// Hover are the rules that show controls only on hover.
	Hover []string `json:"hover_only"`
}

// touchTarget is one small target, by a selector that finds it.
type touchTarget struct {
	Selector string  `json:"selector"`
	Width    float64 `json:"width"`
	Height   float64 `json:"height"`
}

func (p touchPage) fails() bool {
	return p.Problem == "" && (p.Viewport != "" || len(p.Small) > 0 || len(p.Hover) > 0)
}

// Line is the report in one line.
func (t *touchReport) Line() string {
	if !t.Checked {
		return "not checked: " + t.Why
	}
	if t.OK {
		return fmt.Sprintf("works by touch on %s laid out for a phone", plural(len(t.Pages), "the page",
			fmt.Sprintf("the %d pages", len(t.Pages))))
	}
	small, hover, zoom := 0, 0, 0
	for _, p := range t.Pages {
		small += len(p.Small) + p.More
		hover += len(p.Hover)
		if p.Viewport != "" {
			zoom++
		}
	}
	var parts []string
	if small > 0 {
		parts = append(parts, fmt.Sprintf("%d %s smaller than %d by %d pixels", small,
			plural(small, "target", "targets"), touchMin, touchMin))
	}
	if hover > 0 {
		parts = append(parts, fmt.Sprintf("%d %s shown only on hover", hover, plural(hover, "control", "controls")))
	}
	if zoom > 0 {
		parts = append(parts, fmt.Sprintf("%s that cannot be zoomed", plural(zoom, "a page", fmt.Sprintf("%d pages", zoom))))
	}
	return "not by touch: " + strings.Join(parts, ", ")
}

// touchPaths are the app's own places: where it starts and its shortcuts.
func touchPaths(m public.AppManifest) []string {
	paths := []string{"/"}
	if m.StartURL != "" && m.StartURL != "/" {
		paths[0] = m.StartURL
	}
	for _, s := range m.Shortcuts {
		if len(paths) == touchPages {
			break
		}
		if strings.HasPrefix(s.URL, "/") && !strings.HasPrefix(s.URL, "//") && !slices.Contains(paths, s.URL) {
			paths = append(paths, s.URL)
		}
	}
	return paths
}

// checkTouch lays the site's pages out in the browser at path, as a
// phone does, and measures them. An empty path is no browser, said so.
func checkTouch(ctx context.Context, browserExe, why string, site http.Handler, paths []string) *touchReport {
	if browserExe == "" {
		return &touchReport{Why: why}
	}
	report, err := touchIn(ctx, browserExe, site, paths)
	if err != nil {
		return &touchReport{Why: "the browser could not lay the pages out: " + err.Error()}
	}
	return report
}

func touchIn(ctx context.Context, exe string, site http.Handler, paths []string) (*touchReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	srv := httptest.NewServer(site)
	defer srv.Close()
	profile, err := os.MkdirTemp("", "qztouch-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(profile)
	b, err := cdp.Launch(ctx, cdp.Options{Path: exe, Profile: filepath.Join(profile, "p"),
		Width: touchWidth, Height: touchHeight, Stderr: io.Discard,
		Env: []string{"HOME=" + profile, "TMPDIR=" + profile, "LANG=C.UTF-8"},
		// Nothing but the site, which is on this machine's loopback.
		Args: []string{"--host-resolver-rules=MAP * ~NOTFOUND , EXCLUDE 127.0.0.1"}})
	if err != nil {
		return nil, err
	}
	defer b.Close()
	p, err := b.NewPage(ctx)
	if err != nil {
		return nil, err
	}
	// A phone: its width, its pixels, a touch screen, and a viewport
	// meta tag honoured as a phone honours it.
	if err := p.Call(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": touchWidth, "height": touchHeight, "deviceScaleFactor": 2.625, "mobile": true}, nil); err != nil {
		return nil, err
	}
	if err := p.Call(ctx, "Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil); err != nil {
		return nil, err
	}
	report := &touchReport{Checked: true, OK: true, Pages: []touchPage{}}
	for _, path := range paths {
		page := touchPage{Path: path, Small: []touchTarget{}, Hover: []string{}}
		status, err := pageStatus(site, path)
		switch {
		case err != nil:
			page.Problem = err.Error()
		case status != http.StatusOK:
			page.Problem = fmt.Sprintf("the site answers %d", status)
		default:
			if err := p.Navigate(ctx, srv.URL+path); err != nil {
				return nil, err
			}
			var found struct {
				Viewport string        `json:"viewport"`
				Small    []touchTarget `json:"small"`
				Hover    []string      `json:"hover"`
			}
			if err := p.Run(ctx, touchProbe, []any{touchMin}, false, &found); err != nil {
				return nil, err
			}
			page.Viewport = found.Viewport
			if len(found.Small) > touchShown {
				page.More = len(found.Small) - touchShown
				found.Small = found.Small[:touchShown]
			}
			if found.Small != nil {
				page.Small = found.Small
			}
			if found.Hover != nil {
				page.Hover = found.Hover
			}
		}
		if page.fails() {
			report.OK = false
		}
		report.Pages = append(report.Pages, page)
	}
	return report, nil
}

// pageStatus is what the site answers for path, asked in this process, so a
// page that is not there is said to be so and not measured as an error
// page.
func pageStatus(site http.Handler, path string) (int, error) {
	if !strings.HasPrefix(path, "/") {
		return 0, errors.New("not a path on the site")
	}
	rec := httptest.NewRecorder()
	site.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, nil
}

// touchProbe measures a page as it is laid out. Run in an isolated world
// beside the page (cdp.Page.Run), so nothing the page defines changes what
// it does, and it changes nothing on the page. min is the smallest target,
// in CSS pixels.
const touchProbe = `function (min) {
  const out = {viewport: "", small: [], hover: []};
  const meta = document.querySelector('meta[name="viewport"]');
  if (!meta) {
    out.viewport = "no viewport meta tag, so a phone lays the page out 980 pixels wide and shrinks it";
  } else {
    const c = (meta.getAttribute("content") || "").toLowerCase().replace(/\s+/g, "");
    const kv = {};
    for (const part of c.split(/[,;]/)) {
      const i = part.indexOf("=");
      if (i > 0) kv[part.slice(0, i)] = part.slice(i + 1);
    }
    if (kv["user-scalable"] === "no" || kv["user-scalable"] === "0") {
      out.viewport = "the viewport sets user-scalable=" + kv["user-scalable"] + ", which stops zoom";
    } else if (kv["maximum-scale"] !== undefined && parseFloat(kv["maximum-scale"]) < 2) {
      out.viewport = "the viewport sets maximum-scale=" + kv["maximum-scale"] + ", which stops zoom at less than twice";
    } else if (kv["width"] !== "device-width") {
      out.viewport = "the viewport does not set width=device-width, so the page is not laid out for the phone";
    }
  }

  const controls = "a[href],button,input:not([type=hidden]),select,textarea,summary,[role=button],[role=link]," +
    "[role=checkbox],[role=radio],[role=switch],[role=tab],[role=menuitem],[role=option],[tabindex]:not([tabindex='-1'])";
  const shown = (e) => {
    const s = getComputedStyle(e);
    return s.visibility !== "hidden" && s.display !== "none" && parseFloat(s.opacity) > 0;
  };
  const targets = [];
  for (const e of document.querySelectorAll(controls)) {
    if (e.closest("[hidden],[inert],[aria-hidden=true]")) continue;
    const r = e.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0 || !shown(e)) continue;
    // Pressing a control's label presses the control, so the target is
    // the larger of the two.
    let box = {x: r.left, y: r.top, w: r.width, h: r.height};
    if (e.labels && e.labels.length) {
      for (const l of e.labels) {
        const lr = l.getBoundingClientRect();
        if (lr.width * lr.height > box.w * box.h) box = {x: lr.left, y: lr.top, w: lr.width, h: lr.height};
      }
    }
    targets.push({e, box});
  }
  const words = (e) => (e.textContent || "").replace(/\s+/g, " ").trim();
  // A link inside a sentence: inline, with words of its own around it.
  const inSentence = (e) => {
    if (e.tagName !== "A" || getComputedStyle(e).display !== "inline") return false;
    const p = e.parentElement;
    return !!p && words(p).length > words(e).length + 1;
  };
  const small = targets.filter((t) => (t.box.w < min || t.box.h < min) && !inSentence(t.e));
  const centre = (b) => ({x: b.x + b.w / 2, y: b.y + b.h / 2});
  const near = (c, b) => {
    const dx = Math.max(b.x - c.x, 0, c.x - (b.x + b.w));
    const dy = Math.max(b.y - c.y, 0, c.y - (b.y + b.h));
    return Math.hypot(dx, dy) < min / 2;
  };
  // WCAG's spacing exception: a circle 24 pixels across, centred on the
  // small target, that meets no other target and no other small target's
  // circle.
  const crowded = (t) => {
    const c = centre(t.box);
    for (const o of targets) {
      if (o === t || o.e.contains(t.e) || t.e.contains(o.e)) continue;
      if (near(c, o.box)) return true;
      if (small.includes(o)) {
        const oc = centre(o.box);
        if (Math.hypot(oc.x - c.x, oc.y - c.y) < min) return true;
      }
    }
    return false;
  };
  const selector = (e) => {
    const parts = [];
    for (let n = e; n && n.nodeType === 1 && parts.length < 5; n = n.parentElement) {
      if (n.id) { parts.unshift("#" + CSS.escape(n.id)); break; }
      let s = n.tagName.toLowerCase();
      if (s === "html" || s === "body") break;
      if (n.classList.length) s += "." + CSS.escape(n.classList[0]);
      const p = n.parentElement;
      if (p) {
        const same = Array.from(p.children).filter((x) => x.tagName === n.tagName);
        if (same.length > 1) s += ":nth-of-type(" + (same.indexOf(n) + 1) + ")";
      }
      parts.unshift(s);
    }
    return parts.join(" > ");
  };
  for (const t of small) {
    if (crowded(t)) {
      out.small.push({selector: selector(t.e), width: Math.round(t.box.w * 10) / 10, height: Math.round(t.box.h * 10) / 10});
    }
  }

  // Rules for :hover that show something hidden with a control in it, and
  // no rule for :focus-within or :focus that shows it as well.
  const rules = [];
  const walk = (list) => {
    for (const r of list) {
      if (r.selectorText !== undefined) rules.push(r);
      else if (r.cssRules) walk(r.cssRules);
    }
  };
  for (const sheet of document.styleSheets) {
    try { walk(sheet.cssRules); } catch (_) {}
  }
  const reveals = (st) => (st.display && st.display !== "none") || st.visibility === "visible" ||
    (st.opacity !== "" && parseFloat(st.opacity) > 0) || st.maxHeight || st.height || st.transform || st.clip || st.left;
  const focusable = (sel) => rules.some((r) => r.selectorText.split(",").some((x) => {
    const y = x.trim().replace(/:focus-within|:focus-visible|:focus/g, "");
    return y !== x.trim() && y === sel;
  }));
  for (const r of rules) {
    if (!reveals(r.style)) continue;
    for (const sel of r.selectorText.split(",").map((s) => s.trim())) {
      if (!sel.includes(":hover")) continue;
      const bare = sel.replace(/:hover/g, "");
      let hidden = false;
      try {
        for (const e of document.querySelectorAll(bare)) {
          const holds = e.matches(controls) || e.querySelector(controls);
          if (holds && (!shown(e) || e.getBoundingClientRect().height === 0)) { hidden = true; break; }
        }
      } catch (_) { continue; }
      if (hidden && !focusable(bare) && !out.hover.includes(sel)) out.hover.push(sel);
    }
  }
  return out;
}`
