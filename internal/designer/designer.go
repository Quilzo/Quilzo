// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package designer has a model decide how a site looks, by the skill for it
// and after the design somebody brings, if they bring one.
//
// It is one question, asked again once when the CSS in the answer was
// refused. What comes back has been through feature.Design.Settle, so a
// caller may use it as it is.
package designer

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/dtcg"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/theme"
)

// Skill is the skill it works by, and what is read of it before it starts.
const Skill = "design-like-a-studio"

// Files are the parts of the skill given to the model with the question.
var Files = []string{Skill, Skill + "/page-shapes.md", Skill + "/judging.md"}

const (
	// MaxFile is how large a design file may be.
	MaxFile = 8 << 20
	// pictureSide is how wide a picture is sent: enough to read a layout by.
	pictureSide = 1400
	maxTokens   = 8000
)

// Decided is a look and how it came about.
type Decided struct {
	Design *feature.Design
	Notes  []string
	// Model answered, and Used is what it took.
	Model string
	Used  assist.Usage
	Cost  int64
}

// Decide asks for a look. how is the skill's text, as the site has it.
func Decide(ctx context.Context, m assist.Model, how []string, b feature.SiteBrief, start *feature.Package) (Decided, error) {
	var out Decided
	system, asked := feature.DesignPrompt(how...), feature.DesignRequest(b, start)
	talk := []assist.ChatMessage{{Role: "system", Content: text(system)}, {Role: "user", Content: text(asked)}}
	if b.Own != nil && len(b.Own.Picture) > 0 {
		if !takesPictures(m) {
			return out, errors.New("the model in use here cannot be shown a picture. Choose one that reads pictures, or describe the design in words")
		}
		talk[1].Content = append(talk[1].Content, picture(b.Own.Picture))
	}
	for try := range 2 {
		answer, err := out.ask(ctx, m, talk)
		if err != nil {
			if try > 0 {
				return out, nil // the first answer stands, without its CSS
			}
			return out, err
		}
		d, notes, err := feature.ReadDesign(answer)
		if err != nil {
			if out.Design != nil {
				return out, nil
			}
			if try > 0 {
				return out, err
			}
			talk = append(talk, said(answer), assist.ChatMessage{Role: "user",
				Content: text("That could not be read: " + err.Error() + ". Answer again with the one JSON object.")})
			continue
		}
		if out.Design == nil || len(d.Refused) == 0 {
			out.Design, out.Notes = d, notes
		}
		if len(d.Refused) == 0 {
			break
		}
		talk = append(talk, said(answer), assist.ChatMessage{Role: "user", Content: text(
			"Its css was refused, because " + strings.Join(d.Refused, "; ") + ". Answer again with the whole object, and css that keeps to the rules.")})
	}
	return out, nil
}

func (d *Decided) ask(ctx context.Context, m assist.Model, talk []assist.ChatMessage) (string, error) {
	if !assist.Converses(m) {
		// One that takes a prompt is asked in one.
		var user strings.Builder
		for _, t := range talk[1:] {
			user.WriteString(t.Role + ": " + textOf(t) + "\n\n")
		}
		if len(talk) == 2 {
			user.Reset()
			user.WriteString(textOf(talk[1]))
		}
		answer, model, used, cost, err := assist.Answered(ctx, m, textOf(talk[0]), user.String())
		d.add(model, used, cost)
		return answer, err
	}
	reply, cost, err := assist.Conversed(ctx, m, assist.ChatRequest{Messages: talk, MaxTokens: maxTokens})
	if err != nil {
		return "", err
	}
	model := reply.Model
	if model == "" {
		model = assist.ServedBy(m)
	}
	d.add(model, reply.Usage, cost)
	return textOf(reply.Message), nil
}

func (d *Decided) add(model string, u assist.Usage, cost int64) {
	if model != "" {
		d.Model = model
	}
	d.Used = Sum(d.Used, u)
	d.Cost += cost
}

// Sum is what two answers took together. It is what a provider reported only
// when it reported both.
func Sum(a, b assist.Usage) assist.Usage {
	if a == (assist.Usage{}) {
		return b
	}
	return assist.Usage{In: a.In + b.In, Out: a.Out + b.Out, CacheRead: a.CacheRead + b.CacheRead,
		CacheWrite: a.CacheWrite + b.CacheWrite, Reported: a.Reported && b.Reported}
}

func text(s string) []assist.Part { return []assist.Part{{Type: "text", Text: s}} }

func said(s string) assist.ChatMessage {
	return assist.ChatMessage{Role: "assistant", Content: text(s)}
}

func textOf(m assist.ChatMessage) string {
	var b strings.Builder
	for _, p := range m.Content {
		b.WriteString(p.Text)
	}
	return b.String()
}

func picture(p []byte) assist.Part {
	return assist.Part{Type: "image_url", ImageURL: &assist.ImageURL{
		URL: "data:" + http.DetectContentType(p) + ";base64," + base64.StdEncoding.EncodeToString(p)}}
}

func takesPictures(m assist.Model) bool {
	p, ok := m.(interface{ TakesPictures() bool })
	return ok && p.TakesPictures()
}

// Brought reads a design somebody brings in a file: a picture of it, its
// style sheet, or a file of design tokens. A picture is drawn again, so that
// nothing the camera or the program wrote into it goes any further.
func Brought(name string, body []byte) (*feature.OwnDesign, error) {
	if len(body) > MaxFile {
		return nil, fmt.Errorf("the design is larger than %d MB", MaxFile>>20)
	}
	short := plaintext.Clip(plaintext.Clean(filepath.Base(name)), 60, "…")
	out := &feature.OwnDesign{From: short}
	if ext := strings.ToLower(filepath.Ext(name)); ext == ".css" || ext == ".json" || ext == ".tokens" {
		if ext == ".css" {
			out.Manner = theme.ReadManner(string(body))
		} else {
			f, err := dtcg.Parse(body)
			if err != nil {
				return nil, fmt.Errorf("%s is not a file of design tokens: %w", short, err)
			}
			out.Manner = theme.TokenManner(f)
		}
		if out.Manner.Empty() {
			return nil, fmt.Errorf("no colour, typeface or corner could be read from %s", short)
		}
		return out, nil
	}
	format, _, err := media.Identify(name, body)
	if err != nil || !media.IsPicture(format) {
		return nil, fmt.Errorf("%s is not a design this can read: bring a PNG or JPEG picture, a .css file, or a .json file of design tokens", short)
	}
	drawn, err := media.Plain(format, body, pictureSide)
	if err != nil {
		return nil, fmt.Errorf("%s could not be opened: %w", short, err)
	}
	out.Picture = drawn.Body
	return out, nil
}
