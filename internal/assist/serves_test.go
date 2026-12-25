// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package assist

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func ids(s []Served) string {
	var out []string
	for _, m := range s {
		out = append(out, m.ID)
	}
	return strings.Join(out, " ")
}

// A provider's own list says which models a key may use. Each of these is
// a form some provider answers in.
func TestTheModelsAnEndpointServes(t *testing.T) {
	for _, c := range []struct{ name, body, want string }{
		{"dated in seconds, newest first", `{"object":"list","data":[{"id":"old-1","created":1600000000},{"id":"new-2","created":1800000000},{"id":"mid","created":1700000000}]}`, "new-2 mid old-1"},
		{"dated in words, and one on its way out", `{"data":[{"type":"model","id":"b","created_at":"2026-01-01T00:00:00Z","lifecycle":"active"},
			{"type":"model","id":"gone","created_at":"2026-05-01T00:00:00Z","lifecycle":"deprecated"},
			{"type":"model","id":"a","created_at":"2026-03-01T00:00:00Z","lifecycle":"active","capabilities":{"thinking":{"supported":true}}}],"has_more":false}`, "a b"},
		{"undated keeps its own order", `{"data":[{"id":"z"},{"id":"a"}]}`, "z a"},
		{"no list around it, and kinds", `[{"id":"talk","type":"chat"},{"id":"paint","type":"image"},{"id":"vec","type":"embedding"}]`, "talk"},
		{"by what it can do", `{"data":[{"id":"talk","capabilities":{"completion_chat":true}},{"id":"reads","capabilities":{"completion_chat":false}}]}`, "talk"},
		{"by what comes out", `{"data":[{"id":"o/talk","architecture":{"output_modalities":["text"]}},{"id":"o/paint","architecture":{"output_modalities":["image","text"]}}]}`, "o/talk"},
		{"by name when nothing else says", `{"data":[{"id":"text-embedding-3"},{"id":"x-tts"},{"id":"gpt-image"},{"id":"plain"},{"id":"attsy"}]}`, "plain attsy"},
		{"a name no route could carry", `{"data":[{"id":"a b"},{"id":"\u0000"},{"id":""},{"id":"ok"},{"id":"ok"}]}`, "ok"},
		{"one entry in no form", `{"data":[7,{"id":"ok","created":{"odd":1}},{"id":"two","type":5}]}`, "ok two"},
		{"serves none", `{"data":[]}`, ""},
	} {
		got, err := servedIn([]byte(c.body))
		if err != nil || ids(got) != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, ids(got), err, c.want)
		}
	}
	for _, body := range []string{"", "<html>", `{"error":"x"}`, `"x"`, "[", "null"} {
		if got, err := servedIn([]byte(body)); !errors.Is(err, ErrNoList) {
			t.Errorf("%q is taken for a list: %v %v", body, got, err)
		}
	}
}

func TestAskingWhichModelsAnEndpointServes(t *testing.T) {
	var asked *http.Request
	code := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"data":[{"id":"m","display_name":"Em  the\nmodel"}]}`))
	}))
	defer srv.Close()
	h := &HTTPModel{BaseURL: srv.URL + "/v1", APIKey: "k", Client: srv.Client(), Wire: WireAnthropic,
		Auth: "header:x-api-key", Headers: map[string]string{"anthropic-version": "v"}}
	got, err := h.Serves(t.Context())
	if err != nil || len(got) != 1 || got[0].Name != "Em the model" {
		t.Fatalf("%+v %v", got, err)
	}
	if asked.Method != http.MethodGet || asked.URL.String() != "/v1/models?limit=1000" ||
		asked.Header.Get("X-Api-Key") != "k" || asked.Header.Get("Anthropic-Version") != "v" || asked.Header.Get("Authorization") != "" {
		t.Errorf("asked %s %s %v", asked.Method, asked.URL, asked.Header)
	}
	code = http.StatusUnauthorized
	var se *StatusError
	if _, err := h.Serves(t.Context()); !errors.As(err, &se) || se.Code != 401 {
		t.Errorf("a refused key: %v", err)
	}
	code = http.StatusNotFound
	if _, err := h.Serves(t.Context()); !errors.Is(err, ErrNoList) {
		t.Errorf("an endpoint with no list: %v", err)
	}
	h.Host = "elsewhere.example"
	asked = nil
	if _, err := h.Serves(t.Context()); err == nil || asked != nil {
		t.Errorf("the key went to a host the provider's profile does not name: %v", err)
	}
	h.Host, h.Wire = "", WireBedrockConverse
	if _, err := h.Serves(t.Context()); !errors.Is(err, ErrNoList) || asked != nil {
		t.Errorf("a protocol with no such list was asked: %v", err)
	}
}
