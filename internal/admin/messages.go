// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lookout"
	"github.com/quilzo/quilzo/internal/mailaddr"
)

// Messages, for one person at their own computer: everything people wrote, in
// one list, what is new first. A team reads its post form by form (forms.go);
// one person wants to know who wrote.

// deskMessage is one message as it is read.
type deskMessage struct {
	Form, ID string
	// Title is the form it came by, and Gone that there is none of that name
	// any more.
	Title string
	Gone  bool
	// At is when it was written, and New that it came since somebody looked.
	At  int64
	New bool
	// Junk is why it is probably junk, and "" for a letter like any other.
	Junk string
	// Who is whoever wrote, for the names of the buttons, and Reply opens
	// the person's own mail program on an answer.
	Who, Reply string
	Answers    []deskAnswered
}

// deskAnswered is one question of it and what was written there.
type deskAnswered struct {
	Label, Says string
	// Private is not shown until it is asked for.
	Private bool
	// File is the name of the question whose file it is.
	File string
	// Also is an answer to a question that is not on the form any more.
	Also bool
}

// deskForm is one form as the screen lists it, and a choice of what to read.
type deskForm struct {
	Name, Title string
	Count, Days int
	// Gone is the choice for forms that are not there any more.
	Gone, On, Closed bool
}

// alsoSent is the choice that shows what came by forms that are gone. No form
// can have a name with this mark in it.
const alsoSent = "*"

// messagesRead is every message as it was last read, at a version of the
// folders they are in. Each is a file of its own, every screen under Customers
// counts them, and opening some thousands each time is a wait.
type messagesRead struct {
	mu      sync.Mutex
	version string
	all     []form.Submission
}

// allMessages is everything that came, by every form that is there and every
// one that was, the newest first. Where a part cannot be read it is the rest,
// and the error. Nobody changes what it answers with.
func (s *Server) allMessages() ([]form.Submission, error) {
	if s.Forms == nil || s.Forms.Store == nil || s.Forms.Load == nil {
		return nil, nil
	}
	if s.Look == nil {
		return s.readMessages()
	}
	version, settled := lookout.Stamp(s.Look("messages")...)
	m := &s.messages
	m.mu.Lock()
	defer m.mu.Unlock()
	if settled && m.version == version {
		return m.all, nil
	}
	all, err := s.readMessages()
	m.version, m.all = "", nil
	if err == nil && settled {
		m.version, m.all = version, all
	}
	return all, err
}

func (s *Server) readMessages() ([]form.Submission, error) {
	set, err := s.Forms.Load()
	if err != nil {
		return nil, err
	}
	others, problem := s.Forms.Store.Others(set)
	var out []form.Submission
	for _, name := range append(set.Names(), others...) {
		sent, err := s.Forms.Store.List(name)
		if err != nil {
			problem = err
			continue
		}
		out = append(out, sent...)
	}
	slices.SortStableFunc(out, func(a, b form.Submission) int { return cmp.Compare(b.At, a.At) })
	return out, problem
}

// deskMessages is the screen.
func (s *Server) deskMessages(w http.ResponseWriter, r *http.Request, p principal, set *form.Set) {
	q := r.URL.Query()
	data := map[string]any{"Nav": "forms", "Title": "Messages", "Principal": p, "Message": q.Get("m"), "Error": q.Get("e"),
		"Query": strings.TrimSpace(q.Get("q")), "PagePath": "/forms", "CanErase": s.allows(p, auth.ActGrant, "/"),
		"Kinds": []form.Kind{form.Line, form.Para, form.Email, form.Number, form.Date, form.Choice, form.Agree}, "Online": s.answersOnline(),
		"Here": backWithin(r.URL.RequestURI(), "/forms")}
	all, err := s.allMessages()
	if err != nil && data["Error"] == "" {
		data["Error"] = "Some of what people sent could not be read: " + asNotice(err.Error())
	}
	since, wanted := s.newSince(r, p, "forms", true), q.Get("f")
	needle := strings.ToLower(data["Query"].(string))

	count, junk := map[string]int{}, []deskMessage{}
	var fresh, before []deskMessage
	for _, one := range all {
		f, known := set.Get(one.Form)
		of := one.Form
		if !known {
			of = alsoSent
		}
		if needle != "" && !wrote(one, needle) || wanted != "" && wanted != of {
			if one.Junk == "" {
				count[of]++
			}
			continue
		}
		m := deskMessageOf(f, one)
		switch m.New = m.Junk == "" && arrived(one).After(since); {
		case m.Junk != "":
			junk = append(junk, m)
			continue
		case m.New && needle == "":
			fresh = append(fresh, m)
		default:
			before = append(before, m)
		}
		count[of]++
	}
	// What is new stands before the rest, and is counted with it: the pages
	// turn through both.
	list := slices.Concat(fresh, before)
	page := paginate(r, len(list), PageSize)
	from, to := page.slice(len(list))
	cut := min(max(len(fresh), from), to)
	data["New"], data["Before"], data["Paging"], data["Total"] = list[from:cut], list[cut:to], page, len(list)
	data["Junk"], data["JunkMore"] = junk[:min(len(junk), PageSize)], max(0, len(junk)-PageSize)
	data["JunkCount"] = len(junk)
	data["Card"] = s.answersFor(p, "forms", s.freshTo(r, p, "forms", all))
	data["Forms"], data["Chosen"] = deskForms(set, count, wanted), wanted
	s.render(w, r, "forms.html", data)
}

// deskForms are the choices of what to read: each form, and what came by those
// that are gone when something did.
func deskForms(set *form.Set, count map[string]int, wanted string) []deskForm {
	var out []deskForm
	for _, name := range set.Names() {
		f, _ := set.Get(name)
		out = append(out, deskForm{Name: name, Title: formTitle(f, name), Count: count[name], Days: int(f.Retention() / (24 * time.Hour)),
			Closed: f.Closed, On: wanted == name})
	}
	if count[alsoSent] > 0 || wanted == alsoSent {
		out = append(out, deskForm{Name: alsoSent, Title: "Also sent", Count: count[alsoSent], Gone: true, On: wanted == alsoSent})
	}
	return out
}

func formTitle(f *form.Form, name string) string {
	if f != nil && strings.TrimSpace(f.Label) != "" {
		return f.Label
	}
	return wordsOf(name)
}

// wrote is whether something somebody looks for is in what was written.
func wrote(one form.Submission, needle string) bool {
	for _, v := range one.Values {
		if strings.Contains(strings.ToLower(v), needle) {
			return true
		}
	}
	return false
}

// deskMessageOf puts what was written under the questions it answers. An older
// page asked other questions, and the answers to those are kept and shown after
// the rest.
func deskMessageOf(f *form.Form, one form.Submission) deskMessage {
	m := deskMessage{Form: one.Form, ID: one.ID, Title: formTitle(f, one.Form), Gone: f == nil, At: one.At, Junk: one.Junk}
	asked := map[string]bool{}
	if f != nil {
		m.Who = f.Who(one)
		m.Reply = writeTo(f.From(one), m.Title)
		named := m.Who == ""
		for _, fl := range f.Fields {
			asked[fl.Name] = true
			if !named && !fl.Sensitive && one.Values[fl.Name] == m.Who {
				named = true // it stands above the rest, and is not said twice
				continue
			}
			if a := (deskAnswered{Label: fl.Label, Says: one.Values[fl.Name], Private: fl.Sensitive, File: fileOf(one, fl.Name)}); a.Says != "" || a.File != "" {
				m.Answers = append(m.Answers, a)
			}
		}
	}
	var rest []string
	for name, v := range one.Values {
		if !asked[name] && v != "" {
			rest = append(rest, name)
		}
	}
	slices.Sort(rest)
	for _, name := range rest {
		if f == nil && m.Reply == "" {
			m.Reply = writeTo(one.Values[name], m.Title)
		}
		m.Answers = append(m.Answers, deskAnswered{Label: wordsOf(name), Says: one.Values[name], Also: f != nil})
	}
	return m
}

// writeTo opens the person's own mail program on a letter to somebody, and is
// "" for what is no address: a stranger wrote it.
func writeTo(to, about string) string {
	if !mailaddr.Valid(to) {
		return ""
	}
	return mailLink(to, about, "")
}

func fileOf(one form.Submission, field string) string {
	if slices.ContainsFunc(one.Files, func(ref form.FileRef) bool { return ref.Field == field }) {
		return field
	}
	return ""
}

// deleteJunk deletes what is probably junk, all of it that is there now.
func (s *Server) deleteJunk(w http.ResponseWriter, r *http.Request, p principal) {
	all, err := s.allMessages()
	gone := 0
	for _, one := range all {
		if one.Junk == "" {
			continue
		}
		if e := s.Forms.Store.Delete(one.Form, one.ID); e != nil {
			err = e
			continue
		}
		gone++
	}
	if gone > 0 {
		s.auditPub(p, "submission.delete", "/", map[string]string{"junk": strconv.Itoa(gone)})
	}
	if err != nil {
		s.formRedirect(w, r, "", "Not all of it could be deleted: "+asNotice(err.Error()))
		return
	}
	s.formRedirect(w, r, s.alsoThere(p, counted(gone, "message is", "messages are")+" deleted.", thereToo), "")
}

// backWithin is the address a form came from, where it is one of the screen at
// path, without what was said there.
func backWithin(from, path string) string {
	u, err := url.Parse(from)
	if err != nil || u.Scheme != "" || u.Host != "" || u.Path != path {
		return path
	}
	q := u.Query()
	for _, k := range append(slices.Clone(flashParams), flashSig) {
		q.Del(k)
	}
	if len(q) == 0 {
		return path
	}
	return path + "?" + q.Encode()
}

// thereToo is what is said of something deleted here that lies online as well.
const thereToo = "Online the locked copy goes with the next look."
