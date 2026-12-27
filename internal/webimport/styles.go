// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package webimport

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"

	"github.com/quilzo/quilzo/internal/lazyre"
)

const (
	// maxSheets is how many of a page's style sheets are read, and
	// maxStyles how much of them together.
	maxSheets = 6
	maxStyles = 2 << 20
)

var (
	reLinkTag  = lazyre.New(`(?is)<link\b[^>]*>`)
	reStyleTag = lazyre.New(`(?is)<style\b[^>]*>(.*?)</style`)
	reRel      = lazyre.New(`(?is)\brel\s*=\s*["']?[^"'>]*\bstylesheet\b`)
	reHref     = lazyre.New(`(?is)\bhref\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

// Styles reads the style sheets of one page, as somebody's browser would to
// show it: that page, what it carries, and the sheets it links to. The
// site's robots.txt is asked first. What comes back is for reading a manner
// from (theme.ReadManner), and is not kept.
func Styles(ctx context.Context, address string, get Getter) (string, error) {
	if get == nil {
		return "", errors.New("nothing to fetch with")
	}
	home, err := url.Parse(strings.TrimSpace(address))
	if err != nil || (home.Scheme != "https" && home.Scheme != "http") || home.Host == "" || home.User != nil {
		return "", fmt.Errorf("%q is not a web address, such as https://example.com", address)
	}
	home.Fragment = ""
	if home.Path == "" {
		home.Path = "/"
	}
	c := &crawler{ctx: ctx, opt: Options{Get: get, Delay: -1}, home: home, seen: map[string]bool{}}
	c.robots = c.readRobots()
	if !c.allowed(home.Path) {
		return "", fmt.Errorf("%s asks programs not to read that page", home.Host)
	}
	page, err := get(ctx, home.String())
	if err != nil {
		return "", err
	}
	if page.Status != 200 {
		return "", fmt.Errorf("%s answered %d", home.Host, page.Status)
	}
	base := home
	if u, err := url.Parse(page.FinalURL); err == nil && u.Host != "" {
		base = u
	}
	var out strings.Builder
	add := func(css string) {
		if out.Len()+len(css) <= maxStyles {
			out.WriteString(css + "\n")
		}
	}
	read := 0
	for _, tag := range reLinkTag.FindAllString(string(page.Body), 200) {
		if read == maxSheets || !reRel.MatchString(tag) {
			continue
		}
		m := reHref.FindStringSubmatch(tag)
		if m == nil {
			continue
		}
		u, err := base.Parse(html.UnescapeString(m[1] + m[2] + m[3]))
		if err != nil || u.Scheme != "https" && u.Scheme != base.Scheme || u.User != nil {
			continue
		}
		read++
		if sheet, err := get(ctx, u.String()); err == nil && sheet.Status == 200 {
			add(string(sheet.Body))
		}
	}
	for _, m := range reStyleTag.FindAllStringSubmatch(string(page.Body), 50) {
		add(m[1])
	}
	if strings.TrimSpace(out.String()) == "" {
		return "", fmt.Errorf("%s has no style sheet that could be read", home.Host)
	}
	return out.String(), nil
}
