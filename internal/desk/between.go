// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"html/template"
	"net/http"

	"github.com/quilzo/quilzo/internal/icons"
	"github.com/quilzo/quilzo/internal/logo"
	"github.com/quilzo/quilzo/internal/material"
)

//go:embed between.html
var betweenHTML string

var between = template.Must(template.New("between").Funcs(template.FuncMap{
	"icon": func(name string) template.HTML { return template.HTML(icons.SVG(name, "rounded")) }, // #nosec G203 -- the program's own drawings
	"logo": func(id string) template.HTML { return template.HTML(logo.Word(id)) },                // #nosec G203 -- the same
}).Parse(betweenHTML))

// Between answers what the window for web apps shows while the studio is not
// there: that it is coming, that it stopped, or what is wrong.
type Between struct {
	// Again opens the studio once more where the person was.
	Again func()
	// Why says in a sentence what is wrong.
	Why func() string

	key string
}

// Pages of Between.
const (
	Coming  = "wait"
	Stopped = "stopped"
	Wrong   = "wrong"
)

// Handler answers them.
func (b *Between) Handler() http.Handler {
	b.key = rand.Text()
	mux := http.NewServeMux()
	for path, kind := range map[string]string{"/desk.css": "text/css; charset=utf-8", "/quilzo-ui.woff2": "font/woff2"} {
		body := map[string][]byte{"/desk.css": styles, "/quilzo-ui.woff2": material.Font}[path]
		mux.HandleFunc("GET "+path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", kind)
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			_, _ = w.Write(body)
		})
	}
	show := func(w http.ResponseWriter, screen string) {
		v := map[string]any{"Screen": screen, "Key": b.key, "CSS": cssMark}
		if screen == Wrong && b.Why != nil {
			v["Why"] = b.Why()
		}
		var out bytes.Buffer
		if err := between.Execute(&out, v); err != nil {
			http.Error(w, "this page could not be drawn", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(out.Bytes())
	}
	for _, screen := range []string{Coming, Stopped, Wrong} {
		mux.HandleFunc("GET /"+screen, func(w http.ResponseWriter, _ *http.Request) { show(w, screen) })
	}
	mux.HandleFunc("POST /again", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
		if subtle.ConstantTimeCompare([]byte(r.PostFormValue("key")), []byte(b.key)) != 1 {
			http.Error(w, "this page is from before; close the window and open it again", http.StatusForbidden)
			return
		}
		http.Redirect(w, r, "/"+Coming, http.StatusSeeOther)
		if b.Again != nil {
			b.Again()
		}
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guard(w.Header())
		mux.ServeHTTP(w, r)
	})
}
