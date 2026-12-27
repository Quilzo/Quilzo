// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package oauthas

import (
	"net/url"
	"testing"
)

// An app that asks to sign in says who it is in a document of its own. One
// that is taken is answered over https or on this machine and nowhere else,
// and only at an address it named.
func FuzzParseDocument(f *testing.F) {
	const id = "https://app.example/client.json"
	f.Add([]byte(`{"client_id":"`+id+`","client_name":"App","redirect_uris":["https://app.example/back","http://127.0.0.1/back"]}`), "http://127.0.0.1:8123/back")
	f.Add([]byte(`{"client_id":"`+id+`","client_name":"App","redirect_uris":["http://localhost/a"],"client_uri":"javascript:1"}`), "http://localhost@evil.example/a")
	f.Add([]byte(`{"client_id":"`+id+`","client_name":"A\u202eB","redirect_uris":["https:\\\\a"]}`), "https://a")
	f.Fuzz(func(t *testing.T, body []byte, asked string) {
		c, err := ParseDocument(id, body)
		if err != nil {
			return
		}
		named := map[string]bool{}
		for _, r := range c.RedirectURIs {
			u, err := url.Parse(r)
			if err != nil || u.User != nil || u.Fragment != "" || u.Scheme != "https" && (u.Scheme != "http" || !Loopback(u.Hostname())) {
				t.Errorf("%q was taken as a place to answer", r)
				continue
			}
			named[u.Hostname()] = true
		}
		if c.URI != "" {
			if u, err := url.Parse(c.URI); err != nil || u.Scheme != "https" {
				t.Errorf("%q is linked to", c.URI)
			}
		}
		if u, err := url.Parse(asked); RedirectMatches(c.RedirectURIs, asked) && (err != nil || !named[u.Hostname()] || u.User != nil) {
			t.Errorf("%q is answered at %q", c.RedirectURIs, asked)
		}
	})
}
