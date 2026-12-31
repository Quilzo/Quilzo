// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/pay"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
)

// Bring a friend (internal/letters/friend.go): the page that the thank-you
// letter offers to pass on, by one of the owner's own links.

// friendTitle is what the link is for, as Links and Analytics show it.
const friendTitle = "Bring a friend"

// friendSet is what changes about it: nil leaves a piece as it was.
type friendSet struct{ words, to, code *string }

func setFriend(root string, on bool, set friendSet, caller *Caller) error {
	s, err := loadLetters(root)
	if err != nil {
		return err
	}
	var f *letters.Friend
	if on {
		f = &letters.Friend{}
		if s.Friend != nil {
			*f = *s.Friend
		}
		if set.words != nil {
			f.Words = strings.Join(strings.Fields(*set.words), " ")
		}
		if f.Words == letters.FriendWords {
			f.Words = ""
		}
		if set.code != nil {
			f.Code = pay.CleanCode(*set.code)
		}
		if f.Code != "" && set.code != nil {
			if _, ok := codeNow(root, f.Code); !ok {
				return fmt.Errorf("%s is not a code anybody can use; make it under Payments first", f.Code)
			}
		}
		if err := mayChangeLetters(root, caller); err != nil {
			return err
		}
		// The link it had, so that one passed on last month still counts.
		name, to := "", "/"
		if s.Friend != nil {
			if all, err := loadGoLinks(root); err == nil {
				if had, ok := all.Get(s.Friend.Link); ok {
					name, to = had.Name, had.To
				}
			}
		}
		if set.to != nil {
			to = cmp.Or(strings.TrimSpace(*set.to), "/")
		}
		l, err := addGoLink(root, name, friendTitle, to, caller)
		if err != nil {
			return err
		}
		f.Link = l.Name
	}
	return changeLetters(root, "letters.friend", map[string]string{"on": strconv.FormatBool(on)}, caller, func(s letters.Setup) (letters.Setup, error) {
		s.Friend = f
		return s, s.Validate()
	})
}

// codeNow is a voucher code somebody can use now.
func codeNow(root, code string) (pay.Voucher, bool) {
	codes, err := codesNow(root)
	if err != nil {
		return pay.Voucher{}, false
	}
	for _, v := range codes {
		if v.Code == pay.CleanCode(code) {
			return v, true
		}
	}
	return pay.Voucher{}, false
}

// passOn is what the letter says, nothing when its link is gone. A code that
// has ended is left out: a friend sent to a checkout with a dead code is worse
// than one sent with none.
func (p *postman) passOn(time.Time) letters.PassOn {
	f := p.setup.Friend
	if f == nil {
		return letters.PassOn{}
	}
	all, err := loadGoLinks(p.root)
	if err != nil {
		return letters.PassOn{}
	}
	l, ok := all.Get(f.Link)
	if !ok {
		return letters.PassOn{}
	}
	at, err := goLinkAddress(p.root, l)
	if err != nil {
		return letters.PassOn{}
	}
	out := letters.PassOn{Words: f.Said(), Href: at}
	if v, ok := codeNow(p.root, f.Code); ok && f.Code != "" {
		out.Offer = "The code " + v.Code + " takes " + v.Off() + " for them"
		if !v.Until.IsZero() {
			out.Offer += ", until " + v.Until.Add(-time.Second).In(siteZone(p.root)()).Format("2 January")
		}
		out.Offer += "."
	}
	return out
}

func friendNow(root string, s letters.Setup) admin.FriendNow {
	now := admin.FriendNow{Words: letters.FriendWords}
	if codes, err := codesNow(root); err == nil {
		for _, v := range codes {
			now.Codes = append(now.Codes, v.Code)
		}
	}
	f := s.Friend
	if f == nil {
		return now
	}
	now.On, now.Words, now.Code = true, f.Said(), f.Code
	if p, err := writing(root); err == nil {
		said := p.passOn(time.Now())
		now.Address, now.Offer = said.Href, said.Offer
	}
	if links, err := goLinksNow(root, 90); err == nil {
		for _, l := range links.Links {
			if l.Name == f.Link {
				now.To, now.Came = l.To, l.Came
			}
		}
	}
	switch {
	case now.Address == "":
		now.Problem = "The letter says nothing of it: its link was removed, or the site has no address yet. Save it again to put that right."
	case f.Code != "" && now.Offer == "":
		now.Problem = "The code " + f.Code + " has ended, so the letter leaves it out."
	case f.Code != "" && onlyBooks(root, now.To):
		now.Problem = "The code " + f.Code + " takes something off what is sold at a Buy button, and " + now.To + " has none: a booking and its deposit take no code. Pass on a page that sells, or give no code."
	case !s.Sends(letters.Thanks):
		now.Problem = "The thank-you letter does not go, so nobody reads this."
	}
	return now
}

func friendCmd(root string, args []string, caller *Caller) error {
	pos, flags := leadingArgs(args, 1)
	fs := flag.NewFlagSet("letters friend", flag.ContinueOnError)
	to := fs.String("to", "/", "the page to pass on")
	code := fs.String("code", "", "a voucher code for the friend")
	words := fs.String("words", "", "what it says")
	if err := parseFlags(fs, flags, &pos, 1); err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "on" && pos[0] != "off" || pos[0] == "off" && fs.NFlag() > 0 {
		return errMisused{errors.New(lettersUsage)}
	}
	var set friendSet
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "words":
			set.words = words
		case "to":
			set.to = to
		case "code":
			set.code = code
		}
	})
	if err := setFriend(root, pos[0] == "on", set, caller); err != nil {
		return err
	}
	if pos[0] == "off" {
		w.Human("The thank-you letter no longer says it.\n")
		return nil
	}
	w.Human("The thank-you letter ends with it from now on. quilzo go counts who comes by it.\n")
	if s, err := loadLetters(root); err == nil {
		if why := friendNow(root, s).Problem; why != "" {
			w.Human("%s%s%s\n", yellow, why, reset)
		}
	}
	return nil
}

// onlyBooks says whether a page takes bookings and sells nothing.
func onlyBooks(root, path string) bool {
	s, err := openEncrypted(root)
	if err != nil {
		return false
	}
	u, uerr := url.Parse(path)
	pages, err := site.PagesAt(s, site.RefLive)
	if err != nil || uerr != nil {
		return false
	}
	body, _ := site.ExpandBlocks(pages[cmp.Or(strings.Trim(u.Path, "/"), "index")], pages)
	return len(public.BookedOn(body)) > 0 && len(listing.On(body)) == 0
}
