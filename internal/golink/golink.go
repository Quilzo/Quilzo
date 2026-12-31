// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package golink is an owner's own links: one for the poster in the window,
// one for the card, one for the listing on the map, each a short address on
// their own site that leads to a page of it.
//
// The page is the same whichever was used. What differs is that the owner
// learns which of them brings people who buy (internal/analytics), and can
// send the poster's readers somewhere else next month without printing it
// again.
//
// A link leads to this site and nowhere else. One that could lead anywhere
// would let whoever may add a link send the owner's customers to a page that
// only looks like theirs, from an address that is.
package golink

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/sheet"
)

// Bounds on the links.
const (
	MaxLinks = 200
	MaxTitle = 60
	MaxTo    = 300
	MaxName  = 30
)

// Path is where the site answers them.
const Path = "/go/"

// Link is one.
type Link struct {
	// Name is its address, after /go/. It is on paper, so it never changes.
	Name string `json:"name"`
	// Title is what the owner calls it: "Poster in the window".
	Title string `json:"title"`
	// To is where it leads: a path on this site.
	To   string    `json:"to"`
	Made time.Time `json:"made"`
}

// Set is every link of a site.
type Set struct {
	Links []Link `json:"links"`
}

// ErrNone is said of a link there is none of.
var ErrNone = errors.New("there is no such link")

// Get is a link by its name, however it was typed off a poster.
func (s *Set) Get(name string) (Link, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if s != nil {
		for _, l := range s.Links {
			if l.Name == name {
				return l, true
			}
		}
	}
	return Link{}, false
}

// Add makes a link, or changes what one is called and where it leads. The
// name is made from the title when none is given.
func (s *Set) Add(name, title, to string, now time.Time) (Link, error) {
	l := Link{Title: strings.Join(strings.Fields(plaintext.Clean(title)), " "), Made: now.UTC().Truncate(time.Second)}
	if l.Title == "" {
		return l, errors.New("say what the link is for, such as: Poster in the window")
	}
	if len([]rune(l.Title)) > MaxTitle {
		return l, fmt.Errorf("what it is for is at most %d characters", MaxTitle)
	}
	var err error
	if l.To, err = Lead(to); err != nil {
		return l, err
	}
	given := strings.TrimSpace(name) != ""
	if l.Name = strings.ToLower(strings.TrimSpace(name)); !given {
		l.Name = strings.Trim(plaintext.Clip(sheet.Slug(l.Title), MaxName, ""), "-")
		if l.Name == "" {
			l.Name = "link"
		}
	}
	if !validName(l.Name) {
		return l, fmt.Errorf("a link's address is small letters, digits and dashes, at most %d of them", MaxName)
	}
	for i, was := range s.Links {
		if given && was.Name == l.Name {
			l.Made = was.Made
			s.Links[i] = l
			return l, nil
		}
	}
	if len(s.Links) >= MaxLinks {
		return l, fmt.Errorf("there are %d links already, which is as many as are kept: remove one nobody uses", MaxLinks)
	}
	for base, n := l.Name, 2; ; n++ {
		if _, taken := s.Get(l.Name); !taken {
			break
		}
		l.Name = fmt.Sprintf("%s-%d", strings.Trim(plaintext.Clip(base, MaxName-4, ""), "-"), n)
	}
	s.Links = append(s.Links, l)
	return l, nil
}

// Remove takes a link away. Whatever it is printed on leads nowhere then.
func (s *Set) Remove(name string) error {
	for i, l := range s.Links {
		if l.Name == name {
			s.Links = append(s.Links[:i:i], s.Links[i+1:]...)
			return nil
		}
	}
	return ErrNone
}

// Lead is a place on this site, tidied, or why it is not one.
func Lead(to string) (string, error) {
	to = strings.TrimSpace(to)
	if to == "" {
		to = "/"
	}
	if len(to) > MaxTo {
		return "", fmt.Errorf("where it leads is at most %d characters", MaxTo)
	}
	away := errors.New("a link leads to a page of this site, such as /book. For another site, put a link on a page")
	if strings.Contains(to, "://") || strings.HasPrefix(to, "//") || strings.ContainsAny(to, "\\\r\n\t\x00") {
		return "", away
	}
	if !strings.HasPrefix(to, "/") {
		to = "/" + to
	}
	u, err := url.Parse(to)
	if err != nil || u.IsAbs() || u.Host != "" || strings.HasPrefix(u.Path, "//") {
		return "", away
	}
	if strings.HasPrefix(u.Path+"/", Path) {
		return "", errors.New("a link cannot lead to another link")
	}
	// As it is kept: a letter outside English is nine characters of it.
	if to = u.String(); len(to) > MaxTo {
		return "", fmt.Errorf("where it leads is at most %d characters, once its letters are written as an address has them", MaxTo)
	}
	return to, nil
}

// Parse reads the links as they are kept, leaving out nothing silently.
func Parse(b []byte) (*Set, error) {
	s := &Set{}
	if err := json.Unmarshal(b, s); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, l := range s.Links {
		to, err := Lead(l.To)
		if err != nil || to != l.To || !validName(l.Name) || seen[l.Name] {
			return nil, fmt.Errorf("the link %q is not one this site made", l.Name)
		}
		seen[l.Name] = true
	}
	sort.SliceStable(s.Links, func(i, j int) bool { return s.Links[i].Made.After(s.Links[j].Made) })
	return s, nil
}

func validName(s string) bool {
	return s != "" && len(s) <= MaxName && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz0123456789-") == "" && s[0] != '-'
}
