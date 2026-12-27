// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/cdp"
)

// A picture of a page of a site that is served nowhere.
//
// The browser is given no network. Every request the page makes is paused,
// as for an agent's browser (Guard), and answered here by the site's own
// handler, in this process; one for any other host is refused. So a page
// can be looked at before anybody has published it, and what is on it can
// tell nobody that it was.

const (
	// ShotHeight is how much of a page one picture shows, in pixels: about
	// what a model reads without it being made smaller first.
	ShotHeight = 1400
	// PhoneWidth is a phone's width, and DefaultWidth of cdp a desk's.
	PhoneWidth = 390
	// maxAnswer bounds one thing a page loads.
	maxAnswer = 16 << 20
)

// Shot is a picture of one part of a page.
type Shot struct {
	JPEG []byte
	// Part of Parts is which stretch of the page it is, from the top.
	Part, Parts int
}

// served answers a page's requests from a handler.
type served struct {
	h    http.Handler
	base *url.URL
}

// Shoot takes a picture of part of the page at a path of the site h serves,
// whose own address is base.
func Shoot(ctx context.Context, b *cdp.Browser, h http.Handler, base *url.URL, path string, phone bool, part int) (Shot, error) {
	page, width, end, err := drawn(ctx, b, h, base, path, phone)
	if err != nil {
		return Shot{}, err
	}
	defer end()
	var m struct {
		Content struct {
			H float64 `json:"height"`
		} `json:"cssContentSize"`
	}
	if err := page.Call(ctx, "Page.getLayoutMetrics", nil, &m); err != nil {
		return Shot{}, err
	}
	tall := min(max(int(m.Content.H), 1), MaxShot)
	shot := Shot{Parts: (tall + ShotHeight - 1) / ShotHeight}
	shot.Part = min(max(part, 1), shot.Parts)
	top := (shot.Part - 1) * ShotHeight
	var r struct {
		Data string `json:"data"`
	}
	if err := page.Call(ctx, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 72, "captureBeyondViewport": true,
		"clip": map[string]any{"x": 0, "y": top, "width": width, "height": min(ShotHeight, tall-top), "scale": 1}}, &r); err != nil {
		return Shot{}, err
	}
	shot.JPEG, err = base64.StdEncoding.DecodeString(r.Data)
	return shot, err
}

// drawn opens the page at a path of the site h serves, at a phone's width
// or a desk's, and waits until it is as it stays. end closes it.
func drawn(ctx context.Context, b *cdp.Browser, h http.Handler, base *url.URL, path string, phone bool) (page *cdp.Page, width int, end func(), err error) {
	at, err := base.Parse(path)
	if err != nil || at.Host != base.Host {
		return nil, 0, nil, errors.New("that is not a page of this site")
	}
	if page, err = b.NewPage(ctx); err != nil {
		return nil, 0, nil, err
	}
	unguard, err := (&guard{b: b, page: page, site: &served{h: h, base: base}}).start(ctx)
	if err != nil {
		return nil, 0, nil, err
	}
	end = func() {
		unguard()
		// The browser is as it was: a tab opened next is not held for a
		// guard that has gone.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = b.Call(cctx, "", "Target.setAutoAttach", map[string]any{"autoAttach": false, "waitForDebuggerOnStart": false, "flatten": true}, nil)
		_ = b.Call(cctx, "", "Target.closeTarget", map[string]any{"targetId": page.Target}, nil)
	}
	width = cdp.DefaultWidth
	if phone {
		width = PhoneWidth
	}
	for _, c := range []struct {
		method string
		params map[string]any
	}{
		{"Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": 900, "deviceScaleFactor": 1, "mobile": phone}},
		// Nothing half faded in: the page as somebody who asked for no
		// movement sees it, which is where every movement ends.
		{"Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-reduced-motion", "value": "reduce"}}}},
	} {
		if err := page.Call(ctx, c.method, c.params, nil); err != nil {
			end()
			return nil, 0, nil, err
		}
	}
	if err := page.Navigate(ctx, at.String()); err != nil {
		end()
		return nil, 0, nil, err
	}
	// What loads only when it is scrolled to, and the letters. A page whose
	// own script never settles is drawn as it is.
	settle, cancel := context.WithTimeout(ctx, 5*time.Second)
	_ = page.Run(settle, settled, nil, true, nil)
	cancel()
	return page, width, end, nil
}

const settled = `async function(){
  const wait = ms => new Promise(r => setTimeout(r, ms));
  for (let y = 0; y < Math.min(document.documentElement.scrollHeight, 16000); y += 900) { scrollTo(0, y); await wait(40); }
  scrollTo(0, 0);
  await Promise.all(Array.from(document.images, i => i.complete ? 0 : new Promise(r => { i.onload = i.onerror = r; })));
  if (document.fonts) await document.fonts.ready;
  await wait(60);
  return true;
}`

// answer answers one request a page makes, or refuses it.
func (s *served) answer(ctx context.Context, b *cdp.Browser, e cdp.Event) {
	if e.Method != "Fetch.requestPaused" {
		return
	}
	var r struct {
		RequestID string `json:"requestId"`
		Request   struct {
			URL     string            `json:"url"`
			Method  string            `json:"method"`
			Headers map[string]string `json:"headers"`
		} `json:"request"`
	}
	if json.Unmarshal(e.Params, &r) != nil {
		return
	}
	call := func(method string, params map[string]any) {
		params["requestId"] = r.RequestID
		_ = b.Call(ctx, e.SessionID, method, params, nil)
	}
	u, err := url.Parse(r.Request.URL)
	if err == nil && (u.Scheme == "data" || u.Scheme == "blob" || u.Scheme == "about") {
		// Nothing leaves: the content is already here.
		call("Fetch.continueRequest", map[string]any{})
		return
	}
	// Looked at and not used: nothing on it sends anything.
	if err != nil || u.Host != s.base.Host || u.Scheme != s.base.Scheme || !readOnly[strings.ToUpper(r.Request.Method)] {
		call("Fetch.failRequest", map[string]any{"errorReason": "BlockedByClient"})
		return
	}
	req := httptest.NewRequestWithContext(ctx, r.Request.Method, "/", nil)
	req.URL = &url.URL{Path: u.Path, RawPath: u.RawPath, RawQuery: u.RawQuery}
	req.RequestURI, req.Host = req.URL.RequestURI(), u.Host
	for k, v := range r.Request.Headers {
		// The bytes are handed over as they are, so none are packed.
		if !strings.EqualFold(k, "accept-encoding") {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	s.h.ServeHTTP(rec, req)
	if rec.Body.Len() > maxAnswer {
		call("Fetch.failRequest", map[string]any{"errorReason": "Failed"})
		return
	}
	headers := []map[string]string{}
	for k, vs := range rec.Header() {
		for _, v := range vs {
			headers = append(headers, map[string]string{"name": k, "value": v})
		}
	}
	call("Fetch.fulfillRequest", map[string]any{"responseCode": rec.Code, "responseHeaders": headers,
		"body": base64.StdEncoding.EncodeToString(rec.Body.Bytes())})
}
