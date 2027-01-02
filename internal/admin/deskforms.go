// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/site"
)

// A form, as one person makes and changes it by hand. They know it by its
// title and its questions by their words; the short names a page and a file
// know both by are made here and shown nowhere.

// deskAnswers are what people can answer with, in the order the screen offers
// them.
var deskAnswers = []form.Kind{form.Line, form.Para, form.Email, form.Number, form.Date, form.Choice, form.Agree}

// maxShortName is how long a short name is made. The words of a question may
// be twice as long, and "What would you like us to write on the cake?" was
// refused for it.
const maxShortName = 40

// takenInside are short names a page of the program's own uses in every form:
// a question of that name was sent with the other's answer in it.
var takenInside = []string{form.Honeypot, form.StampField, "form_page"}

// shortName is a short name for a title that no other has. One with no Latin
// letter in it, as every title in Nepali is, is known by its number.
func shortName(title, kind string, n int, taken func(string) bool) string {
	name := latinName(title)
	name = strings.TrimRight(name[:min(len(name), maxShortName)], "_")
	if name == "" {
		name = kind + "_" + strconv.Itoa(n)
	}
	for base, i := name, 2; slices.Contains(takenInside, name) || taken(name); i++ {
		name = base + "_" + strconv.Itoa(i)
	}
	return name
}

// sameWords is whether two titles are one to whoever reads them.
func sameWords(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), " "), strings.Join(strings.Fields(b), " "))
}

// readDeskForm puts the short names of the form and the question into what was
// sent, and says what is missing, in the words of the screen. again is that
// the question is there and is changed.
func readDeskForm(r *http.Request, set *form.Set) (name string, again bool, problem string) {
	name = strings.TrimSpace(r.FormValue("form"))
	f, there := set.Get(name)
	title := strings.TrimSpace(r.FormValue("label"))
	switch {
	case name != "" && !there:
		return "", false, formGone
	case there:
	case title == "":
		return "", false, "Give the form a title."
	default:
		for i := range set.Forms {
			if sameWords(set.Forms[i].Label, title) {
				return "", false, "There is a form of that title already. Choose it in the list, or give this one another title."
			}
		}
		name = shortName(title, "form", len(set.Forms)+1, func(s string) bool { _, ok := set.Get(s); return ok })
	}
	asks, asked := strings.TrimSpace(r.FormValue("field_label")), ""
	var fields []form.Field
	if there {
		fields = f.Fields
	}
	for _, fl := range fields {
		if sameWords(fl.Label, asks) {
			asked, again = fl.Name, true
		}
	}
	if asked == "" {
		asked = shortName(asks, "question", len(fields)+1, func(s string) bool {
			return slices.ContainsFunc(fields, func(fl form.Field) bool { return fl.Name == s })
		})
	}
	r.Form.Set("field", asked)
	fl := formFieldFromRequest(r)
	switch {
	case asks == "":
		problem = "Write the question."
	case !slices.Contains(deskAnswers, fl.Kind):
		problem = "Choose what people answer with."
	case fl.Kind == form.Choice && len(fl.Choices) == 0:
		problem = "Write what they can choose, with a comma between: small, large."
	case !there && strings.TrimSpace(r.FormValue("notice")) == "":
		problem = "Write what you do with what they send. People read it before they send anything."
	case !again && len(fields) >= form.MaxFields:
		problem = fmt.Sprintf("A form can have at most %d questions. Take one away first.", form.MaxFields)
	}
	return name, again, problem
}

// notKept says why a form was not kept: to a team in the words of the check,
// and to one person what to do.
func (s *Server) notKept(err error) string {
	if s.Desk == nil {
		return err.Error()
	}
	return plainOr(err, "That was not kept, because something else was saved at the same moment. Do it once more.")
}

const formGone = "That form is not here any more."

// deskFormLess takes a question off a form, or the whole form away.
func (s *Server) deskFormLess(w http.ResponseWriter, r *http.Request, p principal, set *form.Set) {
	name := r.FormValue("form")
	f, ok := set.Get(name)
	if !ok {
		s.formRedirect(w, r, "", formGone)
		return
	}
	title, said := formTitle(f, name), ""
	if r.FormValue("do") == "without" {
		i := slices.IndexFunc(f.Fields, func(fl form.Field) bool { return fl.Name == r.FormValue("field") })
		switch {
		case i < 0:
			s.formRedirect(w, r, "", "That question is not there any more.")
			return
		case len(f.Fields) == 1:
			s.formRedirect(w, r, "", "It is the only question of this form. Add another one first, or take the whole form away.")
			return
		}
		asked := f.Fields[i]
		f.Fields = slices.Delete(slices.Clone(f.Fields), i, i+1)
		// What was asked only on its answer is asked of everybody now.
		for i := range f.Fields {
			if f.Fields[i].When != nil && f.Fields[i].When.Field == asked.Name {
				f.Fields[i].When = nil
			}
		}
		said = "“" + asked.Label + "” is not asked any more. What people answered before is still under their messages."
	} else {
		// One that a page has stays: a page would have a place with no form.
		// What was only kept to go online, and is not, nobody sees.
		for _, on := range []struct{ ref, says string }{
			{site.RefDraft, "“" + title + "” is on the page “%s”. Take it off there first: open that page under Change it by hand, press “More”, and choose “No form”."},
			{site.RefLive, "People still see it on the page “%s”. Put the change online first, and then take it away."}} {
			if page := s.pageWith(on.ref, name); page != "" && (on.ref == site.RefDraft || s.sentByItself() != NotOnline) {
				s.formRedirect(w, r, "", fmt.Sprintf(on.says, s.called(page)))
				return
			}
		}
		set.Forms = slices.DeleteFunc(slices.Clone(set.Forms), func(g form.Form) bool { return g.Name == name })
		said = "“" + title + "” is taken away. What people sent with it stays here until its day comes."
	}
	if f, ok := set.Get(name); ok {
		if err := f.Validate(); err != nil {
			s.formRedirect(w, r, "", "That question cannot be taken away while the others need it. Take the whole form away, and make it once more.")
			return
		}
	}
	if err := s.Forms.Save(set); err != nil {
		s.formRedirect(w, r, "", s.notKept(err))
		return
	}
	s.auditPub(p, "form.save", "/", map[string]string{"form": name, "less": r.FormValue("do")})
	s.formRedirect(w, r, said, "")
}

// pageWith is the first page of a version that has a form on it, "" for none.
func (s *Server) pageWith(ref, name string) string {
	commit := s.Store.GetRef(ref)
	if commit == "" {
		return ""
	}
	pages, err := site.PagesAt(s.Store, commit)
	if err != nil {
		return ""
	}
	var on []string
	for page, body := range pages {
		if m, ok := body.(map[string]any); ok && m["form"] == name {
			on = append(on, page)
		}
	}
	if len(on) == 0 {
		return ""
	}
	return slices.Min(on)
}

// deskSheet is what people sent with a form, as a spreadsheet: the questions
// over it in their own words, and the time on this computer's clock. It had
// the short names over it, which for questions in Nepali are numbers, a time
// of Greenwich, and letters that Excel showed as others.
func deskSheet(f *form.Form, subs []form.Submission) []byte {
	var buf bytes.Buffer
	buf.WriteString("\ufeff") // what Excel knows the letters by
	w := csv.NewWriter(&buf)
	w.UseCRLF = true
	asked, more := map[string]bool{}, map[string]bool{}
	head := []string{"When it was sent"}
	for _, fl := range f.Fields {
		asked[fl.Name] = true
		head = append(head, csvSafe(fl.Label))
	}
	for _, one := range subs {
		for name, v := range one.Values {
			if !asked[name] && v != "" {
				more[name] = true
			}
		}
	}
	also := slices.Sorted(maps.Keys(more))
	for _, name := range also {
		head = append(head, csvSafe(wordsOf(name)+" (not asked now)"))
	}
	_ = w.Write(head)
	for _, one := range subs {
		row := []string{time.Unix(one.At, 0).Format("2006-01-02 15:04")}
		for _, fl := range f.Fields {
			v := one.Values[fl.Name]
			if fl.Sensitive && v != "" {
				v = "Private. Read it under Messages."
			}
			row = append(row, csvSafe(v))
		}
		for _, name := range also {
			row = append(row, csvSafe(one.Values[name]))
		}
		_ = w.Write(row)
	}
	w.Flush()
	return buf.Bytes()
}
