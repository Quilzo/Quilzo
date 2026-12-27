// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"context"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/designer"
	"github.com/quilzo/quilzo/internal/feature"
)

// sendWith posts a conversation's form with a file beside the words, as the
// page does.
func sendWith(t *testing.T, srv *Server, tok, path, file string, body []byte, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		_ = w.WriteField(k, v)
	}
	f, err := w.CreateFormFile("design_file", file)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(body)
	_ = w.Close()
	r := httptest.NewRequest(http.MethodPost, path, &b)
	r.Header.Set("Content-Type", w.FormDataContentType())
	r.Header.Set("Authorization", "Bearer "+tok)
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	out := httptest.NewRecorder()
	srv.Handler().ServeHTTP(out, r)
	return out
}

// wireDesigns reads a file that is brought as the program does.
func wireDesigns(srv *Server) {
	srv.Features = &FeatureHooks{Design: func(_ context.Context, _, name string, body []byte, _ string) (*feature.OwnDesign, error) {
		if name == "" {
			return nil, nil
		}
		return designer.Brought(name, body)
	}}
}

// A design somebody brings is followed: the look is decided for it, saved
// with its own style rules, taken back whole and put back whole.
func TestADesignBroughtToTheConversationIsFollowed(t *testing.T) {
	srv, tok := admins(t, "dana")
	seedPages(t, srv, map[string]any{"index": map[string]any{"title": "Home"}})
	b := bench(t, srv, `{"say":"A new look it is.","look":{"redesign":"like the style sheet I sent"}}`,
		`{"idea":"ink on warm paper","style":"atelier","colour":"#7a1f3d","tokens":{"font-display":"quilzo-serif"},"css":".hero h1{max-width:9ch}"}`)
	look, layer := map[string]string{"icons": "sharp", "radius": "10px"}, ".card{padding:var(--space-4)}"
	srv.DesignSet = &Design{
		Tokens:    func() (map[string]string, error) { return maps.Clone(look), nil },
		Save:      func(next map[string]string) error { look = maps.Clone(next); return nil },
		Layer:     func() (string, error) { return layer, nil },
		SaveLayer: func(css string) error { layer = css; return nil },
	}
	wireDesigns(srv)
	was, wasLayer := maps.Clone(look), layer
	w := sendWith(t, srv, tok["dana"], "/assist", "theirs.css", []byte("body{color:#123456;font-family:Lora}"),
		map[string]string{"mode": "change", "asked": "Make it look like this"})
	at := strings.TrimPrefix(w.Header().Get("Location"), "/assist/")
	if w.Code != http.StatusSeeOther || at == "" {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	talk := b.wait(t, "dana", at)
	turn := talk.Last()
	if turn.State != buildchat.Done || turn.Look == nil {
		t.Fatalf("%+v", turn)
	}
	if b.m.times() != 2 || !strings.Contains(b.m.asked[1], "Lora") || !strings.Contains(b.m.asked[1], "like the style sheet I sent") {
		t.Errorf("the design was decided without what was brought: %q", b.m.asked)
	}
	now, nowLayer := maps.Clone(look), layer
	if look["style"] != "atelier" || look["font-display"] != "quilzo-serif" || look["icons"] != "sharp" || look["radius"] == "10px" ||
		!strings.Contains(layer, "max-width") || strings.Contains(layer, "space-4") {
		t.Errorf("saved %v with %q", look, layer)
	}
	page := get(t, srv, "/assist/"+talk.ID, tok["dana"]).Body.String()
	if !strings.Contains(strings.ToLower(page), "ink on warm paper") {
		t.Errorf("the screen does not say what the look is, and the turn does: %v", turn.Look.Words)
	}
	b.act(t, talk, tok["dana"], "do=undo&n=1")
	if !maps.Equal(look, was) || layer != wasLayer {
		t.Errorf("taken back to %v with %q", look, layer)
	}
	b.act(t, talk, tok["dana"], "do=redo&n=1")
	if !maps.Equal(look, now) || layer != nowLayer {
		t.Errorf("put back to %v with %q", look, layer)
	}
}

// What is not a design is refused before a model is asked anything.
func TestWhatIsNotADesignIsRefused(t *testing.T) {
	srv, tok := admins(t, "dana")
	b := bench(t, srv, `{"say":"x"}`)
	wireDesigns(srv)
	designFake(srv, map[string]string{})
	for name, body := range map[string]string{"a.exe": "MZ", "a.svg": "<svg><script/></svg>", "a.css": "nothing here", "a.png": "not a picture"} {
		w := sendWith(t, srv, tok["dana"], "/assist", name, []byte(body), map[string]string{"mode": "change", "asked": "Like this"})
		if at := w.Header().Get("Location"); strings.HasPrefix(at, "/assist/") {
			t.Errorf("%s started a conversation", name)
		}
	}
	if b.m.times() != 0 {
		t.Error("a model was asked")
	}
}
