// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package form

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
)

// What came from elsewhere: written on a page that is online as a file, kept
// locked by its letterbox (internal/letterbox), and fetched by this computer.
//
// It was accepted there without anybody reading it, so nothing is refused
// here. What a form would not have taken is kept, and said to be junk, since
// whoever wrote it was told that it was sent.

// Version names a form as it is now: another question, or another word in
// one, makes another version.
func (f *Form) Version() string {
	b, _ := json.Marshal(f) // words and numbers, which always encode
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

// Letter is such a message, unlocked.
type Letter struct {
	ID, Form string
	// Ver is the version of the form it was written on.
	Ver    string
	Values map[string]string
	// Trap is what was typed into the box nobody sees (Honeypot), and Took
	// how long the form was open, in milliseconds.
	Trap string
	Took int64
	// At is when it was sent, and Came when it was fetched.
	At, Came time.Time
}

// Arrived makes it a submission. f is the form as it was in that version, nil
// when that is not known here: what was answered is then kept as it came.
func Arrived(f *Form, l Letter) Submission {
	if l.At.After(l.Came) {
		l.At = l.Came // of two clocks that are apart, this one counts here
	}
	out := Submission{Form: l.Form, Values: map[string]string{}}
	refused := (*Refused)(nil)
	if f != nil {
		then := *f
		// Somebody may have written it a moment before the form was closed.
		then.Closed = false
		took, err := acceptAll(&then, l.Values, nil, "", l.At, nil, false)
		if !errors.As(err, &refused) && err == nil {
			out.Values = took.Values
		} else {
			for _, fl := range f.Fields {
				if v := readable(l.Values[fl.Name]); v != "" {
					out.Values[fl.Name] = v
				}
			}
		}
	} else {
		for name, v := range l.Values {
			if v = readable(v); v != "" && reName.MatchString(name) && name != Honeypot && len(out.Values) < MaxFields {
				out.Values[name] = v
			}
		}
	}
	out.ID, out.Ver, out.At, out.Came = l.ID, l.Ver, l.At.Unix(), l.Came.Unix()
	switch {
	case strings.TrimSpace(l.Trap) != "":
		out.Junk = "The box that people do not see was filled in."
	case l.Took < MinFillSeconds*1000:
		out.Junk = "It was sent faster than a person can write it."
	case refused != nil && len(refused.Problems) > 0:
		out.Junk = "The answer to “" + f.labelOf(refused.Problems[0].Field) + "” is not one the form takes."
	}
	return out
}

func (f *Form) labelOf(field string) string {
	for _, fl := range f.Fields {
		if fl.Name == field && fl.Label != "" {
			return fl.Label
		}
	}
	return field
}

// readable is an answer without what would break out of wherever it is shown
// later, for one that check would refuse.
func readable(v string) string {
	v = strings.ReplaceAll(strings.ReplaceAll(v, "\r\n", "\n"), "\r", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, v))
}

// Since is when the keeping of a submission counts from: from when it was
// fetched, where it was, so that nothing is deleted before somebody could
// read it.
func (s Submission) Since() int64 { return max(s.At, s.Came) }

// PutMany writes submissions that carry no files, and answers with those that
// were not there before and are now. That is all of them when it returns without
// an error; when it does not, the same ones can be given again.
func (st *Store) PutMany(list []Submission) ([]Submission, error) {
	st.files.Lock()
	defer st.files.Unlock()
	var (
		files []atomicfile.One
		fresh []Submission
		seen  = map[string]bool{}
	)
	for _, s := range list {
		p, err := st.path(s.Form, s.ID)
		if err != nil {
			return nil, err
		}
		if _, err := os.Stat(p); err == nil || seen[p] {
			continue
		}
		seen[p] = true
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return nil, err
		}
		body, err := json.MarshalIndent(s, "", "  ")
		if err != nil {
			return nil, err
		}
		files, fresh = append(files, atomicfile.One{Path: p, Data: append(body, '\n')}), append(fresh, s)
	}
	if err := writeMany(files, 0o600); err != nil {
		there := fresh[:0]
		for i, s := range fresh {
			if _, serr := os.Stat(files[i].Path); serr == nil {
				there = append(there, s)
			}
		}
		return there, err
	}
	return fresh, nil
}

// writeMany is a variable, so that a test can end it halfway.
var writeMany = atomicfile.WriteMany

// IDs are the submissions kept for a form, without reading any.
func (st *Store) IDs(form string) (map[string]bool, error) {
	entries, err := os.ReadDir(filepath.Join(st.dir, form))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && reID.MatchString(id) {
			out[id] = true
		}
	}
	return out, nil
}

// Others are the names of forms that are gone and have messages still.
func (st *Store) Others(forms *Set) ([]string, error) {
	entries, err := os.ReadDir(st.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() || !reName.MatchString(e.Name()) {
			continue
		}
		if forms != nil {
			if _, there := forms.Get(e.Name()); there {
				continue
			}
		}
		ids, err := st.IDs(e.Name())
		if err != nil {
			return nil, err
		}
		if len(ids) > 0 {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// LongestKept is how long a message is kept whose form nobody knows any more:
// as long as any form may keep one. That is not for ever, and never less than
// whoever sent it was told.
func LongestKept() time.Duration {
	return (&Form{RetentionDays: MaxRetentionDays}).Retention()
}

// ExpireOthers deletes what those have that is due, by the form as it was
// when it was sent, and LongestKept where sent does not know it.
func (st *Store) ExpireOthers(forms *Set, sent func(ver string) *Form, now time.Time) (int, error) {
	names, err := st.Others(forms)
	if err != nil {
		return 0, err
	}
	known := map[string]time.Duration{"": LongestKept()}
	n := 0
	defer func() { st.erased(n) }()
	for _, name := range names {
		gone, err := st.expire(name, func(s Submission) time.Duration {
			keep, ok := known[s.Ver]
			if !ok {
				keep = LongestKept()
				if f := sent(s.Ver); f != nil {
					keep = f.Retention()
				}
				known[s.Ver] = keep
			}
			return keep
		}, now)
		n += gone
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
