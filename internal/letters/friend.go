// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letters

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Bring a friend: a line at the end of the thank-you letter with a page to
// pass on.
//
// People who were glad they came are who sends the next customer, and a
// letter the day after is when they are asked. The link is one of the owner's
// own, counted like the one on their poster, so they learn how many come by
// it and never who sent whom: a list of who knows whom is personal data about
// people who agreed to nothing, and nobody needs it to bake more bread.

// Friend is what the letter says of it.
type Friend struct {
	// Words are the owner's, or the usual ones when empty.
	Words string `json:"words,omitempty"`
	// Link is the name of the owner's link that is passed on, and Code a
	// voucher code for whoever comes by it.
	Link string `json:"link"`
	Code string `json:"code,omitempty"`
}

// MaxFriend bounds the words.
const MaxFriend = 300

// FriendWords are the usual words.
const FriendWords = "Know somebody who would like this too? Pass this on to them:"

func (f *Friend) validate() error {
	switch {
	case f == nil:
		return nil
	case f.Link == "":
		return errors.New("bring a friend needs a page to pass on")
	case len([]rune(f.Words)) > MaxFriend:
		return fmt.Errorf("bring a friend: at most %d letters", MaxFriend)
	case strings.ContainsFunc(f.Words, unicode.IsControl):
		return errors.New("bring a friend is one paragraph, with nothing in it that cannot be sent")
	}
	return nil
}

// Said is the words as they are sent.
func (f Friend) Said() string {
	if w := strings.Join(strings.Fields(f.Words), " "); w != "" {
		return w
	}
	return FriendWords
}

// PassOn is it ready for a letter: what is said, the address, and what the
// one who comes gets.
type PassOn struct{ Words, Href, Offer string }
