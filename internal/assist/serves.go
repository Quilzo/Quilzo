// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/plaintext"
)

// Served is a model an endpoint says it serves.
type Served struct {
	ID string `json:"id"`
	// Name is what the endpoint calls it for a person, when it says.
	Name string `json:"name,omitempty"`
	// Made is when it came out, zero when the endpoint does not say.
	Made time.Time `json:"-"`
}

// MaxServed is the most models read from one endpoint's list.
const MaxServed = 2000

// Every name here is one a route may carry (gateway's reModelN): one that
// could not be used is not offered.
var (
	reServed = lazyre.New(`^[A-Za-z0-9._:/@-]{1,200}$`)
	// Words in the name of a model that does something other than answer in
	// words, where the list does not say what each is for. In words of the
	// trade and not the names of anybody's models, which change.
	notTalk = lazyre.New(`(?i)(embed|rerank|moderation|guard|transcri|speech|audio|realtime|image|video|(^|[-_/.])(tts|asr|stt|ocr)([-_/.:]|$))`)
)

// Serves lists the models an endpoint serves that answer in words, the
// newest first where it says when each came out and in its own order
// otherwise. It is also what tells a good key from a bad one without a
// call anybody is charged for.
//
// The lists of the OpenAI protocol agree on little beside an id, so every
// field read here is one some provider gives and none is required: a
// type, a lifecycle, what comes out, what it can do.
func (h *HTTPModel) Serves(ctx context.Context) ([]Served, error) {
	at := h.BaseURL + "/models"
	switch h.Wire {
	case "", WireOpenAI:
	case WireAnthropic:
		// Twenty a page unless asked for more.
		at += "?limit=1000"
	default:
		return nil, ErrNoList
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if err := h.prepare(req); err != nil {
		return nil, err
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("asking which models it serves: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, fmt.Errorf("reading which models it serves: %w", err)
	}
	switch {
	case resp.StatusCode == http.StatusNotFound, resp.StatusCode == http.StatusMethodNotAllowed, resp.StatusCode == http.StatusNotImplemented:
		return nil, ErrNoList
	case resp.StatusCode != http.StatusOK:
		return nil, &StatusError{Code: resp.StatusCode, Body: plaintext.Clip(strings.TrimSpace(string(body)), 300, "")}
	}
	return servedIn(body)
}

// ErrNoList is an endpoint that does not say which models it serves.
var ErrNoList = errors.New("it does not say which models it serves")

func servedIn(body []byte) ([]Served, error) {
	type entry struct {
		ID           string          `json:"id"`
		Name         string          `json:"name"`
		DisplayName  string          `json:"display_name"`
		Created      json.RawMessage `json:"created"`
		CreatedAt    json.RawMessage `json:"created_at"`
		Type         string          `json:"type"`
		Lifecycle    string          `json:"lifecycle"`
		Capabilities json.RawMessage `json:"capabilities"`
		Architecture struct {
			Out []string `json:"output_modalities"`
		} `json:"architecture"`
	}
	var list []json.RawMessage
	if body = bytes.TrimSpace(body); len(body) > 0 && body[0] == '[' {
		// One host answers with the list and nothing around it.
		if json.Unmarshal(body, &list) != nil {
			return nil, ErrNoList
		}
	} else {
		var around struct {
			Data   []json.RawMessage `json:"data"`
			Models []json.RawMessage `json:"models"`
		}
		if json.Unmarshal(body, &around) != nil {
			return nil, ErrNoList
		}
		if list = around.Data; list == nil {
			list = around.Models
		}
	}
	if list == nil {
		return nil, ErrNoList
	}
	var out []Served
	seen, dated := map[string]bool{}, false
	for _, raw := range list[:min(len(list), MaxServed)] {
		var e entry
		if json.Unmarshal(raw, &e) != nil {
			// One entry in a form nobody expected is not the list's fault.
			var id struct {
				ID string `json:"id"`
			}
			if json.Unmarshal(raw, &id) != nil {
				continue
			}
			e = entry{ID: id.ID}
		}
		if !reServed.MatchString(e.ID) || seen[e.ID] || !talks(e.ID, e.Type, e.Architecture.Out, e.Capabilities) ||
			e.Lifecycle != "" && e.Lifecycle != "active" {
			continue
		}
		seen[e.ID] = true
		s := Served{ID: e.ID, Name: e.DisplayName, Made: when(e.Created)}
		if s.Name == "" {
			s.Name = e.Name
		}
		s.Name = plaintext.Clip(strings.Join(strings.Fields(s.Name), " "), 80, "…")
		if s.Name == s.ID {
			s.Name = ""
		}
		if s.Made.IsZero() {
			s.Made = when(e.CreatedAt)
		}
		dated = dated || !s.Made.IsZero()
		out = append(out, s)
	}
	if dated {
		slices.SortStableFunc(out, func(a, b Served) int { return b.Made.Compare(a.Made) })
	}
	return out, nil
}

// talks reports whether a listed model answers in words, by what the list
// says it is for and by its name where the list does not say.
func talks(id, kind string, out []string, can json.RawMessage) bool {
	switch strings.ToLower(kind) {
	case "chat", "language", "text", "code", "llm":
		return true
	case "", "model", "object":
	default:
		return false
	}
	if len(out) > 0 {
		return slices.Contains(out, "text") && !slices.Contains(out, "image") && !slices.Contains(out, "audio")
	}
	var c struct {
		Chat *bool `json:"completion_chat"`
	}
	if len(can) > 0 && json.Unmarshal(can, &c) == nil && c.Chat != nil {
		return *c.Chat
	}
	return !notTalk.MatchString(id)
}

// when reads a date as these lists give one: seconds since 1970 or RFC
// 3339. One at or before 2000 is a date nobody filled in.
func when(raw json.RawMessage) time.Time {
	var t time.Time
	var n float64
	var s string
	switch {
	case len(raw) == 0:
	case json.Unmarshal(raw, &n) == nil:
		if n > 0 && n < 1e11 {
			t = time.Unix(int64(n), 0).UTC()
		}
	case json.Unmarshal(raw, &s) == nil:
		t, _ = time.Parse(time.RFC3339, s)
	}
	if t.Year() <= 2000 {
		return time.Time{}
	}
	return t.UTC()
}
