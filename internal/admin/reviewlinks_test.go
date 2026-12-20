// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// Review lists each live review link, and every note and verdict left
// through one, newest first, saying which were confirmed, which was given
// on an earlier draft, and that none of it counts toward publishing.
func TestReviewListsReviewLinksNotesAndVerdicts(t *testing.T) {
	srv, token := setup(t)
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	srv.OutsideReview = func() (OutsideReview, error) {
		return OutsideReview{
			Links: []OutsideLink{{ID: "ffeeddccbbaa99887766554433221100", For: "Ana Client", Email: "a…@client.example",
				By: "editor", Pages: []string{"about", "index"}, Commit: "c0ffee0123456789", Expires: at.Add(48 * time.Hour),
				Live: true, Changed: true}},
			Entries: []OutsideEntry{
				{At: at.Add(2 * time.Hour), Link: "ffeeddcc", For: "Ana Client", Name: "Ana Client", What: "approved",
					Page: "about", Confirmed: true, Email: "a…@client.example", Commit: "c0ffee0123456789",
					Earlier: true, Changed: true},
				{At: at.Add(time.Hour), Link: "ffeeddcc", For: "Ana Client", Name: "Ana Client", What: "note",
					Page: "about", Section: "section 2, prose", Text: "<b>Twenty</b> per cent, not ten.",
					Commit: "c0ffee0123456789"},
			},
		}, nil
	}
	body := get(t, srv, "/review", token).Body.String()
	for _, want := range []string{
		"Review links", "does not count toward the approvals publishing needs",
		"Ana Client", "a…@client.example", "about, index", "c0ffee012345", "the draft has changed since",
		"confirmed by the code mailed to a…@client.example",
		"given on commit c0ffee012345, an earlier draft; its pages have changed since",
		"not confirmed: anybody holding the link may leave a note",
		"&lt;b&gt;Twenty&lt;/b&gt; per cent, not ten.", "on about, section 2, prose",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("Review does not show %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<b>Twenty</b>") {
		t.Error("a reviewer's note is shown unescaped")
	}
	if strings.Index(body, " approved ") > strings.Index(body, " note ") {
		t.Error("the entries are not newest first")
	}

	// Unreadable is said, not shown as no links.
	srv.OutsideReview = func() (OutsideReview, error) { return OutsideReview{}, errors.New("review-links.json: bad") }
	if body := get(t, srv, "/review", token).Body.String(); !strings.Contains(body, "The review links could not be read") {
		t.Errorf("an unreadable file is not said:\n%s", body)
	}
	// And with none, nothing is said of them.
	srv.OutsideReview = func() (OutsideReview, error) { return OutsideReview{}, nil }
	if body := get(t, srv, "/review", token).Body.String(); strings.Contains(body, "Review links") {
		t.Error("Review shows a section for review links when there are none")
	}
}
