// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webimport

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTheStylesOfAPage(t *testing.T) {
	var asked []string
	web := map[string]string{
		"https://a.example/robots.txt": "User-agent: *\nDisallow: /private\n",
		"https://a.example/": `<link rel="icon" href="/i.png"><link rel=stylesheet href=/a.css><link href="https://cdn.example/b.css?x=1&amp;y=2" rel="preload stylesheet">
<link rel="stylesheet" href="javascript:alert(1)"><link rel="stylesheet" href="http://a.example/plain.css"><link rel="stylesheet" href="https://u:p@a.example/c.css"><style>i{color:#010203}</style>`,
		"https://a.example/a.css":           "a{color:#111111}",
		"https://cdn.example/b.css?x=1&y=2": "b{color:#222222}",
	}
	get := func(_ context.Context, raw string) (*Fetched, error) {
		asked = append(asked, raw)
		b, ok := web[raw]
		if !ok {
			return nil, errors.New("not there")
		}
		return &Fetched{FinalURL: raw, Status: 200, Body: []byte(b)}, nil
	}
	css, err := Styles(context.Background(), "https://a.example", get)
	if err != nil || !strings.Contains(css, "#111111") || !strings.Contains(css, "#222222") || !strings.Contains(css, "#010203") {
		t.Errorf("%v %q", err, css)
	}
	if n := len(asked); n != 4 {
		t.Errorf("%d asked: %q", n, asked)
	}
	for _, bad := range []string{"", "file:///etc/passwd", "a.example", "https://u:p@a.example/", "https://a.example/private/x", "https://b.example/"} {
		if _, err := Styles(context.Background(), bad, get); err == nil {
			t.Errorf("%q was read", bad)
		}
	}
}
