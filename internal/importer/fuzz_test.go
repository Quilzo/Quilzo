// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package importer

import (
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/store"
)

var when = time.Unix(1786000000, 0)

// Import takes a file exported by somebody else's CMS, which means the bytes
// come from outside and the parse happens before anything validates them.
func FuzzImport(f *testing.F) {
	f.Add(`<?xml version="1.0"?><rss xmlns:content="http://purl.org/rss/1.0/modules/content/"><channel><item><title>a</title><link>http://x/a</link><content:encoded>hi</content:encoded></item></channel></rss>`)
	f.Add("---\ntitle: a\n---\nbody")
	f.Add(`[{"title":"a","body":"b","path":"/a"}]`)
	f.Add(`<rss><channel><item><title>`)
	f.Add("---\n---\n")
	f.Add(`<!DOCTYPE r [<!ENTITY x SYSTEM "file:///etc/passwd">]><rss>&x;</rss>`)
	// A post with no slug at a nested address, which is named by the address.
	f.Add(`<rss><channel><item><link>wp:/0/0</link></item></channel></rss>`)

	f.Fuzz(func(t *testing.T, src string) {
		src4, ok := Detect([]byte(src))
		if !ok {
			return
		}
		res, err := Import(src4, strings.NewReader(src), when)
		if err != nil {
			return
		}
		for _, p := range res.Pages {
			// A page name becomes a key in the store and a URL, so it must be
			// one the store holds: segments of letters, digits, dot, dash and
			// underscore, each starting with a letter or digit, which no
			// traversal, backslash or NUL gets through. A slash between
			// segments is allowed, as the store allows it: a WordPress post
			// with no slug is named by its link's path, so /2019/05/hello
			// keeps its address and needs no redirect. This said no slash at
			// all, which no reader of an export has held since names came
			// from links, and the fuzzer found the first nested link.
			if err := store.CheckPath(p.Name); err != nil {
				t.Errorf("imported a page the store does not hold: %v", err)
			}
			for _, v := range p.Fields {
				str, ok := v.(string)
				if !ok {
					continue
				}
				if contains(lower(str), "<script") {
					t.Errorf("a script tag survived the import: %q", str)
				}
				if contains(lower(str), "javascript:") {
					t.Errorf("a javascript: URL survived: %q", str)
				}
			}
		}
	})
}

func lower(s string) string {
	b := []byte(s)
	for i := range b {
		if b[i] >= 'A' && b[i] <= 'Z' {
			b[i] += 32
		}
	}
	return string(b)
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
