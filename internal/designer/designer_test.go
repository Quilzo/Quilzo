// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package designer

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/feature"
)

// scripted answers with what it is given, one answer a call.
type scripted struct {
	answers []string
	asked   []assist.ChatRequest
	seesNot bool
}

func (s *scripted) Name() string        { return "scripted" }
func (s *scripted) TakesPictures() bool { return !s.seesNot }
func (s *scripted) Complete(context.Context, string, string) (string, error) {
	return "", errors.New("asked as a prompt")
}
func (s *scripted) Chat(_ context.Context, r assist.ChatRequest) (assist.ChatReply, error) {
	s.asked = append(s.asked, r)
	if len(s.asked) > len(s.answers) {
		return assist.ChatReply{}, errors.New("no more answers")
	}
	return assist.ChatReply{Message: assist.ChatMessage{Role: "assistant", Content: text(s.answers[len(s.asked)-1])},
		Usage: assist.Usage{In: 10, Out: 5, Reported: true}}, nil
}

const (
	good = `{"idea":"a drawing on a wall","style":"studio","colour":"#1f5c4a","css":".hero h1{max-width:9ch}"}`
	bad  = `{"idea":"a drawing on a wall","style":"studio","colour":"#1f5c4a","css":".site-footer{display:none}"}`
)

func start() *feature.Package {
	return &feature.Package{Site: &feature.Site{Name: "x"}, Pages: []feature.Page{{Name: "contact"}}}
}

func TestALookRefusedIsAskedForOnceMore(t *testing.T) {
	brief := feature.SiteBrief{Description: "joinery"}
	for name, c := range map[string]struct {
		answers []string
		asks    int
		css     bool
		fails   bool
	}{
		"right at once":           {[]string{good}, 1, true, false},
		"refused, then right":     {[]string{bad, good}, 2, true, false},
		"refused twice":           {[]string{bad, bad}, 2, false, false},
		"refused, then no answer": {[]string{bad}, 2, false, false},
		"refused, then nonsense":  {[]string{bad, "sorry"}, 2, false, false},
		"nonsense, then right":    {[]string{"sorry", good}, 2, true, false},
		"nonsense twice":          {[]string{"sorry", "sorry"}, 2, false, true},
		"nothing answers":         {nil, 1, false, true},
	} {
		m := &scripted{answers: c.answers}
		got, err := Decide(context.Background(), m, []string{"how"}, brief, start())
		if (err != nil) != c.fails || len(m.asked) != c.asks {
			t.Errorf("%s: %v after %d", name, err, len(m.asked))
			continue
		}
		if !c.fails && (got.Design == nil || (got.Design.CSS != "") != c.css || got.Design.Style != "studio") {
			t.Errorf("%s: %+v", name, got.Design)
		}
		if n := min(len(c.answers), c.asks); got.Used.In != 10*n {
			t.Errorf("%s: %d tokens counted for %d answers", name, got.Used.In, n)
		}
	}
}

// A picture is drawn again before it goes anywhere, and goes to no model
// that cannot be shown one.
func TestAPictureOfADesign(t *testing.T) {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 3000, 1500)), nil); err != nil {
		t.Fatal(err)
	}
	// A comment after the start of the file, as a camera or a program leaves.
	secret := "GPS 27.7172N 85.3240E"
	body := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(secret) + 2)}, secret...)
	body = append(body, b.Bytes()[2:]...)
	own, err := Brought("../../wall.jpg", body)
	if err != nil {
		t.Fatal(err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(own.Picture))
	if err != nil || cfg.Width > pictureSide || bytes.Contains(own.Picture, []byte("GPS")) || own.From != "wall.jpg" {
		t.Errorf("%v %+v %q", err, cfg, own.From)
	}
	m := &scripted{answers: []string{good}}
	brief := feature.SiteBrief{Description: "x", Own: own}
	if _, err := Decide(context.Background(), m, nil, brief, start()); err != nil {
		t.Fatal(err)
	}
	if c := m.asked[0].Messages[1].Content; len(c) != 2 || !strings.HasPrefix(c[1].ImageURL.URL, "data:image/") {
		t.Errorf("%d parts", len(c))
	}
	blind := &scripted{answers: []string{good}, seesNot: true}
	if _, err := Decide(context.Background(), blind, nil, brief, start()); err == nil || len(blind.asked) != 0 {
		t.Errorf("a model that cannot see was asked: %v", err)
	}
}

func TestWhatCanBeBrought(t *testing.T) {
	var p bytes.Buffer
	_ = png.Encode(&p, image.NewRGBA(image.Rect(0, 0, 8, 8)))
	if o, err := Brought("a.css", []byte("body{color:#123456;font-family:Lora}")); err != nil || o.Manner.Body != "Lora" {
		t.Errorf("%v", err)
	}
	if o, err := Brought("a.png", p.Bytes()); err != nil || len(o.Picture) == 0 {
		t.Errorf("%v", err)
	}
	for name, b := range map[string][]byte{"a.css": []byte("nothing here"), "a.json": []byte("{"), "a.exe": []byte("MZ"),
		"a.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`), "a.jpg": []byte("not one"), "b.css": make([]byte, MaxFile+1)} {
		if _, err := Brought(name, b); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
}
