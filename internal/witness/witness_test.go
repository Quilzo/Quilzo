// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package witness

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A witness is a stranger's program: only an answer the protocol allows is
// taken, and one that is not is an error and never a panic or a long wait.
func TestOnlyAnAnswerTheProtocolAllowsIsTaken(t *testing.T) {
	var sent string
	status, answer := 200, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = r.Method + " " + r.URL.Path + "\n" + string(b)
		w.WriteHeader(status)
		io.WriteString(w, answer)
	}))
	defer srv.Close()
	ask := func() error {
		_, err := Ask(t.Context(), srv.Client(), srv.URL+"/", Request{Old: 3, Proof: [][]byte{{1, 2}}, Note: []byte("note\n")})
		return err
	}

	line := "\u2014 w1 AAAAAAAA\n"
	for name, c := range map[string]struct {
		status int
		answer string
	}{
		"nothing":               {200, ""},
		"not a signature":       {200, "hello\n"},
		"an unfinished line":    {200, strings.TrimSuffix(line, "\n")},
		"more than is read":     {200, strings.Repeat("x", maxAnswer+10)},
		"a server error":        {500, "went wrong\nand more"},
		"a size that is not":    {409, "many\n"},
		"a size below nothing":  {409, "-4\n"},
		"a size written oddly":  {409, "007\n"},
		"a redirect to nowhere": {302, ""},
	} {
		status, answer = c.status, c.answer
		if err := ask(); err == nil || errors.As(err, new(*Conflict)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if want := "POST /add-checkpoint\nold 3\nAQI=\n\nnote\n"; sent != want {
		t.Errorf("sent %q, not %q", sent, want)
	}

	status, answer = 409, "12\n"
	var at *Conflict
	if err := ask(); !errors.As(err, &at) || at.Size != 12 {
		t.Errorf("a witness at another size: %v", err)
	}
}
