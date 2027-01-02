// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/handoff"
)

// enquiriesOver keeps them in all, and sends into sent.
func enquiriesOver(all map[string]*Enquiry, sent *[]string, mail bool) *Enquiries {
	return &Enquiries{
		List: func() ([]Enquiry, error) {
			var out []Enquiry
			for _, e := range all {
				out = append(out, *e)
			}
			return out, nil
		},
		Get: func(name, id string) (Enquiry, error) {
			if e, ok := all[id]; ok && e.Form == name {
				return *e, nil
			}
			return Enquiry{}, form.ErrNoSubmission
		},
		Draft: func(e Enquiry, _ Actor) (string, []string, error) {
			return "Hello " + e.Who + ",\n\nWe open at nine.", []string{"Contact"}, nil
		},
		Reply: func(e Enquiry, text string, by Actor) error {
			if strings.Contains(text, "fail") {
				return errors.New("it was not sent: the mail server is away")
			}
			if text != "" {
				*sent = append(*sent, e.From+"|"+text)
			}
			all[e.ID].Replies = append(all[e.ID].Replies, form.Reply{By: by.Name, At: time.Now().Unix(), Text: text})
			return nil
		},
		Mail: func() (bool, string) { return mail, "hello@harts.example" },
	}
}

func anEnquiry(id, who, said string, ago time.Duration) *Enquiry {
	return &Enquiry{Submission: form.Submission{ID: id, Form: "contact", At: time.Now().Add(-ago).Unix()}, About: "Contact us",
		From: strings.ToLower(who) + "@example.com", Who: who, Said: said, Lines: []EnquiryLine{{"Message", said}}}
}

func TestEverybodyWaitingIsInOneList(t *testing.T) {
	srv, token := setup(t)
	store, talkID, _ := wireInbox(t, srv)
	sent := []string{}
	all := map[string]*Enquiry{
		"e1": anEnquiry("e1", "Ann", "Do you open on <b>Sundays</b>?", 3*time.Hour),
		"e2": anEnquiry("e2", "Ben", "A quote for a garden", 50*time.Hour),
	}
	srv.Inbox.Enquiries = enquiriesOver(all, &sent, true)

	page := get(t, srv, "/inbox", token).Body.String()
	whole(t, page)
	ben, ann, talk := strings.Index(page, "A quote for a garden"), strings.Index(page, "Do you open on"), strings.Index(page, "/inbox/help/"+talkID)
	if ben < 0 || !(ben < ann && ann < talk) || !strings.Contains(page, "3</strong> waiting") || strings.Contains(page, "<b>Sundays") {
		t.Errorf("the longest wait is not on top: %d %d %d", ben, ann, talk)
	}
	one := get(t, srv, "/inbox/enquiry/contact/e1", token)
	whole(t, one.Body.String())
	if body := one.Body.String(); one.Header().Get("Cache-Control") != "no-store" || !strings.Contains(body, "ann@example.com") || !strings.Contains(body, "goes to hello@harts.example") {
		t.Error("the enquiry does not say who gets the answer, and where theirs goes")
	}
	act := func(v url.Values) (int, string) {
		t.Helper()
		v.Set("form", "contact")
		if v.Get("id") == "" {
			v.Set("id", "e1")
		}
		if e := all[v.Get("id")]; e != nil && v.Get("seen") == "" {
			v.Set("seen", strconv.Itoa(len(e.Replies)))
		}
		w := postForm(t, srv, "/inbox/enquiry", token, v.Encode())
		return w.Code, w.Body.String()
	}
	if _, body := act(url.Values{"do": {"suggest"}}); !strings.Contains(body, "We open at nine.") || len(sent) != 0 {
		t.Error("a suggestion is not in the box, or was sent")
	}
	if code, body := act(url.Values{"do": {"send"}, "text": {" "}}); code != http.StatusOK || !strings.Contains(body, "Write an answer first") {
		t.Errorf("nothing was written, and: %d", code)
	}
	if _, body := act(url.Values{"do": {"send"}, "text": {"fail\r\nmy long answer"}}); !strings.Contains(body, "my long answer") || !strings.Contains(body, "is away") {
		t.Error("an answer that did not go is lost")
	}
	if code, _ := act(url.Values{"do": {"send"}, "text": {"We do,\r\nfrom ten."}}); code != http.StatusSeeOther || len(sent) != 1 || sent[0] != "ann@example.com|We do,\nfrom ten." {
		t.Errorf("sending: %d %q", code, sent)
	}
	// Whoever had the page open from before is shown that it was answered, with
	// their own words still in the box.
	if code, body := act(url.Values{"do": {"send"}, "seen": {"0"}, "text": {"From nine."}}); code != http.StatusOK || len(sent) != 1 || !strings.Contains(body, "From nine.") || !strings.Contains(body, "from ten.") {
		t.Errorf("answered twice: %d %q", code, sent)
	}
	if code, _ := act(url.Values{"do": {"done"}, "id": {"e2"}, "text": {"half written"}}); code != http.StatusSeeOther || len(sent) != 1 || all["e2"].Waiting() {
		t.Errorf("answered another way: %d %q", code, sent)
	}
	if page := get(t, srv, "/inbox", token).Body.String(); !strings.Contains(page, "1</strong> waiting") {
		t.Error("those answered still wait")
	}
	if code, _ := act(url.Values{"do": {"send"}, "id": {"nobody"}, "text": {"x"}}); code != http.StatusNotFound {
		t.Errorf("one there is none of: %d", code)
	}
	if code, _ := act(url.Values{"do": {"else"}}); code != http.StatusBadRequest {
		t.Errorf("an action there is none of: %d", code)
	}

	// With no mail it is answered from their own program, with the job's
	// draft in it.
	e := anEnquiry("e3", "Cat", "Hours?", time.Hour)
	e.Notes = []form.Note{{By: "replies", Label: "Draft reply", Text: "From nine.", Reply: true}}
	all["e3"] = e
	srv.Inbox.Enquiries = enquiriesOver(all, &sent, false)
	if body := get(t, srv, "/inbox/enquiry/contact/e3", token).Body.String(); !strings.Contains(body, "mailto:cat%40example.com?subject=Re%3A%20Contact%20us&amp;body=From%20nine.") || strings.Contains(body, `value="send"`) {
		t.Error("no way to answer without mail")
	}
	_ = store
	_ = handoff.Visitor
}
