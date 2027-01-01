// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"errors"
	"slices"
)

// The cards under Online: what else a web app can have there, each thing with
// one switch (onlineparts.go). One that no part of the program has anything for
// is not drawn, so a person who only wants a page never meets any of it.

// onlineCard is a card as it is drawn.
type onlineCard struct {
	Title string
	// Rare is that few people have a use for it, so it is closed.
	Rare     bool
	Switches []onlineSwitch
}

// onlineSwitch is a switch as it stands now. Bad is why nobody can say.
type onlineSwitch struct {
	Key, Label, Bad string
	SwitchNow
}

// cards are all of them, in their order.
func (o *OnlineParts) cards() []struct {
	title string
	rare  bool
	all   []Switch
} {
	type card = struct {
		title string
		rare  bool
		all   []Switch
	}
	return []card{{"Write to me", false, o.Write.Switches}, {"Book me", false, o.Book.Switches}, {"Pay me", false, o.Pay.Switches},
		{"Join", false, o.Join.Switches}, {"My news", false, o.News.Switches}, {"More", true, o.More.Switches}}
}

// onlineParts are what the screens ask about it, nil where nothing goes online.
func (s *Server) onlineParts() *OnlineParts {
	if s.PagesOnline == nil {
		return nil
	}
	return s.PagesOnline.Parts
}

// onlineCards are those that have a switch.
func (s *Server) onlineCards() []onlineCard {
	parts := s.onlineParts()
	if parts == nil {
		return nil
	}
	var out []onlineCard
	for _, c := range parts.cards() {
		if len(c.all) == 0 {
			continue
		}
		card := onlineCard{Title: c.title, Rare: c.rare}
		for _, sw := range c.all {
			is := onlineSwitch{Key: sw.Key, Label: sw.Label}
			now, err := sw.Now()
			if is.SwitchNow = now; err != nil {
				is.Bad = asNotice(err.Error())
			}
			card.Switches = append(card.Switches, is)
		}
		out = append(out, card)
	}
	return out
}

// pressSwitch is the press of one.
func (s *Server) pressSwitch(ctx context.Context, key string, on bool, by Actor) (said string, err error) {
	if parts := s.onlineParts(); parts != nil {
		for _, c := range parts.cards() {
			if at := slices.IndexFunc(c.all, func(sw Switch) bool { return sw.Key == key }); at >= 0 {
				return c.all[at].Set(ctx, on, by)
			}
		}
	}
	return "", errors.New("there is no such switch")
}
