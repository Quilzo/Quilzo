// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"time"

	"github.com/quilzo/quilzo/internal/auth"
)

// Review links on the Review screen: the drafts shown to somebody outside
// with `quilzo review link`, and what they said of them.
//
// Each live link, for whom and until when, the commit it shows and whether
// the draft has moved since; then every note and verdict, newest first, and
// whether each was confirmed. A note never is: anybody holding the link may
// leave one. A verdict is, by the code mailed to the address the link was
// made for. A verdict given on a commit the draft has moved on from says
// so. None of it counts toward the approvals publishing needs, which are
// for this store's own people, and the screen says that too.

// OutsideReview is the review links and what was left on them.
type OutsideReview struct {
	Links   []OutsideLink  `json:"links"`
	Entries []OutsideEntry `json:"entries"`
}

// OutsideLink is one link, as the team sees it: never its address, and
// never the whole of the address it was made for.
type OutsideLink struct {
	ID      string    `json:"id"`
	For     string    `json:"for"`
	Email   string    `json:"email_masked"`
	By      string    `json:"by"`
	Pages   []string  `json:"pages"`
	Commit  string    `json:"commit"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	Revoked time.Time `json:"revoked,omitzero"`
	Live    bool      `json:"live"`
	// Changed says the draft's copy of the link's pages is no longer what
	// the link shows.
	Changed bool `json:"changed"`
}

// OutsideEntry is a note, or a verdict, left through a link.
type OutsideEntry struct {
	At   time.Time `json:"at"`
	Link string    `json:"link"`
	// For is whom the link was made for; Name is the name the entry was
	// given under.
	For  string `json:"for"`
	Name string `json:"name"`
	// What is "note", "approved" or "asked for changes".
	What    string `json:"what"`
	Page    string `json:"page"`
	Section string `json:"section,omitempty"`
	Text    string `json:"text,omitempty"`
	// Confirmed is a verdict confirmed by the mailed code; Waiting one
	// chosen and waiting for it, which is not recorded until it is.
	Confirmed bool   `json:"confirmed"`
	Waiting   bool   `json:"waiting,omitempty"`
	Email     string `json:"email_masked,omitempty"`
	Commit    string `json:"commit"`
	// Earlier is a verdict on a commit the draft has moved on from, and
	// Changed says the pages it covers have changed since.
	Earlier bool `json:"earlier,omitempty"`
	Changed bool `json:"changed,omitempty"`
}

// outsideReviewFor is the review links and their entries as p may see
// them: those about pages p may read, and how many more there are.
func (s *Server) outsideReviewFor(p principal) (OutsideReview, int, string) {
	if s.OutsideReview == nil {
		return OutsideReview{}, 0, ""
	}
	all, err := s.OutsideReview()
	if err != nil {
		return OutsideReview{}, 0, err.Error()
	}
	var shown OutsideReview
	hidden := 0
	for _, l := range all.Links {
		ok := true
		for _, page := range l.Pages {
			ok = ok && s.allows(p, auth.ActView, pageResource(page))
		}
		if !ok {
			hidden++
			continue
		}
		shown.Links = append(shown.Links, l)
	}
	for _, e := range all.Entries {
		if !s.allows(p, auth.ActView, pageResource(e.Page)) {
			hidden++
			continue
		}
		shown.Entries = append(shown.Entries, e)
	}
	return shown, hidden, ""
}
