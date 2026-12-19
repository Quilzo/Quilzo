// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package meeting

import (
	"time"
)

// A meeting as every surface shows it: the command line, the screen, the
// agent interface and the content API read this one view, so what one of
// them withholds the others withhold too.
//
// Who is reading decides what is in it. A person holding a role on the
// meetings area keeps the minutes, and reads the transcript as the
// organiser of the meeting could. A program (an agent, or an app on the
// content API) reads what was said, and the minutes drawn from it, only
// once the people in the meeting have agreed (MayRead); before that it
// sees who was there, whose answer is missing and nothing anybody said.
// And it is not told which principal each person is: that decides whose
// commitment is whose, which is a keeper's business and not a reader's.

// Reader is who a view is for.
type Reader int

const (
	// Keeper is a person with a role on the meetings area.
	Keeper Reader = iota
	// Program is an agent or an app.
	Program
)

// View is a meeting as it is shown.
type View struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Held     time.Time `json:"held"`
	Imported time.Time `json:"imported"`
	// Expires is when the meeting is deleted, by the setting meeting.keep;
	// zero when it is kept until somebody removes it.
	Expires time.Time `json:"expires,omitzero"`
	Format  string    `json:"format"`
	Setting Setting   `json:"setting"`
	Does    []Faculty `json:"does"`
	// Notice is the sentence everybody in the meeting is told.
	Notice string `json:"notice"`
	// Rule is how many people have to agree, and RuleWhy why.
	Rule    Rule   `json:"rule"`
	RuleWhy string `json:"rule_why"`
	// MayRead is whether a note-taker may read the transcript now, and
	// ReadWhy the sentence that says so or names who is missing.
	MayRead bool   `json:"may_read"`
	ReadWhy string `json:"read_why"`
	// Missing is everybody whose agreement is not on record.
	Missing []string     `json:"missing"`
	People  []PersonView `json:"people"`
	// Withheld says why what was said is not in this view, when it is not.
	Withheld    string           `json:"withheld,omitempty"`
	Spans       []SpanView       `json:"spans,omitempty"`
	Lines       []LineView       `json:"lines,omitempty"`
	Commitments []CommitmentView `json:"commitments,omitempty"`
	Coverage    Coverage         `json:"coverage"`
	// Thin says why the minutes rest on too little to rely on unread.
	Thin string `json:"thin,omitempty"`
}

// PersonView is somebody in the meeting.
type PersonView struct {
	Name string `json:"name"`
	// Is is the principal they are here, for a keeper; Linked is whether
	// anybody has said, for everybody.
	Is     string `json:"is,omitempty"`
	Linked bool   `json:"linked"`
	Where  string `json:"where,omitempty"`
	// Place is the rule where they were.
	Place Rule `json:"place"`
	// Answer is agreed, refused, withdrawn, not asked or erased.
	Answer string `json:"answer"`
	// Recorded is who recorded their answer, and when.
	Recorded string    `json:"recorded,omitempty"`
	At       time.Time `json:"at,omitzero"`
	Spans    int       `json:"spans"`
}

// SpanView is a span with its time as people read one.
type SpanView struct {
	Index       int    `json:"index"`
	Speaker     string `json:"speaker"`
	At          string `json:"at"`
	Text        string `json:"text,omitempty"`
	Quarantined bool   `json:"quarantined,omitempty"`
	Erased      bool   `json:"erased,omitempty"`
}

// LineView is a line of the minutes with the words behind it.
type LineView struct {
	Line
	Quotes []SpanView `json:"quotes"`
}

// CommitmentView is a commitment, who it waits for and where it came
// from.
type CommitmentView struct {
	Commitment
	// Owes is the principal it waits for, for a keeper; Waits is whether
	// it waits for anybody yet, for everybody.
	Owes  string `json:"owes,omitempty"`
	Waits bool   `json:"waits"`
	Why   string `json:"why"`
}

// Answer is how a person's consent stands, in a word.
func (p Person) Answer() string {
	switch {
	case !p.Erased.IsZero():
		return "erased"
	case p.Consent == nil:
		return "not asked"
	case p.Consent.Live():
		return "agreed"
	case !p.Consent.Withdrawn.IsZero():
		return "withdrawn"
	}
	return "refused"
}

// View is the meeting as who shows it to: everything for a keeper, and for
// a program what the people in it have agreed to.
func (m *Meeting) View(who Reader, keep time.Duration) View {
	rule, ruleWhy := m.Governing()
	may, readWhy := m.MayRead()
	v := View{ID: m.ID, Title: m.Title, Held: m.Held, Imported: m.Imported, Format: m.Format,
		Setting: m.Setting, Does: m.Does, Notice: m.Notice(""), Rule: rule, RuleWhy: ruleWhy,
		MayRead: may, ReadWhy: readWhy, Missing: m.Missing(), Coverage: m.Coverage()}
	if v.Missing == nil {
		v.Missing = []string{}
	}
	v.Thin = v.Coverage.Thin()
	if keep > 0 {
		v.Expires = m.Imported.Add(keep)
	}
	spoke := map[string]int{}
	for _, s := range m.Spans {
		spoke[s.Speaker]++
	}
	for _, p := range m.People {
		pv := PersonView{Name: p.Name, Linked: p.Is != "", Where: p.Where, Place: Lookup(p.Where).Rule,
			Answer: p.Answer(), Spans: spoke[p.Name]}
		if p.Consent != nil {
			pv.Recorded, pv.At = p.Consent.By, p.Consent.At
		}
		if who == Keeper {
			pv.Is = p.Is
		}
		v.People = append(v.People, pv)
	}
	if who == Program && !may {
		v.Withheld = "nothing said in this meeting, and nothing written from it, is shown to a program until " +
			"the people in it have agreed: " + readWhy
		return v
	}
	for _, s := range m.Spans {
		v.Spans = append(v.Spans, spanView(s))
	}
	for i, l := range m.Lines {
		lv := LineView{Line: l}
		for _, s := range m.Quote(i) {
			lv.Quotes = append(lv.Quotes, spanView(s))
		}
		v.Lines = append(v.Lines, lv)
	}
	for i := range m.Commitments {
		c := &m.Commitments[i]
		cv := CommitmentView{Commitment: *c, Why: m.Why(c)}
		owes := m.Owes(c)
		cv.Waits = owes != ""
		if who == Keeper {
			cv.Owes = owes
		} else {
			// Who answered it, and who handed it on, is the principal its
			// owner is: a keeper's business, as Is is.
			cv.By = ""
			cv.Errands = nil
			for _, x := range c.Errands {
				x.By = ""
				cv.Errands = append(cv.Errands, x)
			}
		}
		v.Commitments = append(v.Commitments, cv)
	}
	return v
}

func spanView(s Span) SpanView {
	return SpanView{Index: s.Index, Speaker: s.Speaker, At: Clock(s.From), Text: s.Text,
		Quarantined: s.Quarantined, Erased: s.Erased}
}

// Summary is a meeting in a list: nothing anybody said.
type Summary struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Held     time.Time `json:"held"`
	Setting  Setting   `json:"setting"`
	People   int       `json:"people"`
	Spans    int       `json:"spans"`
	Lines    int       `json:"lines"`
	MayRead  bool      `json:"may_read"`
	Missing  []string  `json:"missing"`
	Proposed int       `json:"proposed"`
	// Drafts is how many lines a note-taker proposed wait to be accepted.
	Drafts int `json:"drafts"`
}

// Summarise is a meeting as a list shows it.
func (m *Meeting) Summarise() Summary {
	may, _ := m.MayRead()
	s := Summary{ID: m.ID, Title: m.Title, Held: m.Held, Setting: m.Setting, People: len(m.People),
		Spans: len(m.Spans), Lines: len(m.Lines), MayRead: may, Missing: m.Missing(), Drafts: m.Drafts()}
	if s.Missing == nil {
		s.Missing = []string{}
	}
	for _, c := range m.Commitments {
		if c.State == Proposed && !c.Held {
			s.Proposed++
		}
	}
	return s
}
