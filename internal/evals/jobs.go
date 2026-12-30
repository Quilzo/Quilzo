// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package evals

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/section"
)

// Building jobs: what an owner types to the assistant, and how to tell
// from the site it left whether it did it (quilzo eval jobs).
//
// The rest of this package measures an agent of the owner's by the steps it
// took. A building job is measured by what it made and not by how: checks
// in code of the pages, the menu, the look and what was said, never a
// model's opinion of another model's work.

// Job is one thing asked of the assistant.
type Job struct {
	Name  string         `json:"name"`
	Asked string         `json:"asked"`
	Mode  buildchat.Mode `json:"mode,omitempty"`
	// Empty starts from a site with nothing in it, and not from the shop.
	Empty bool `json:"empty,omitempty"`
	// Right is everything that has to hold of what came of it.
	Right []Must `json:"right"`
}

// Must is one thing that has to hold.
type Must struct {
	// Is names the check, one of checks.
	Is string `json:"is"`
	// Page is the page it is about, or several with commas between them;
	// empty is every page.
	Page string `json:"page,omitempty"`
	// Words is what to look for, or several with | between them, of which
	// one will do.
	Words string `json:"words,omitempty"`
}

// Outcome is what came of a job.
type Outcome struct {
	Turn buildchat.Turn
	// Before is the site's pages as they were, and After as they are, or as
	// they would be once the person agrees to what is waiting for them.
	Before, After map[string]any
	// Menu is the main menu, and Look the site's look, read the same way.
	Menu menu.Menu
	Look map[string]string
}

//go:embed jobs/jobs.jsonl
var jobsData []byte

// Shop is the package of the site every job starts from but an empty one's.
//
//go:embed jobs/shop.json
var Shop []byte

// Jobs are the building jobs this program is measured by.
func Jobs() ([]Job, error) {
	var out []Job
	for _, line := range bytes.Split(bytes.TrimSpace(jobsData), []byte("\n")) {
		var j Job
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		if err := d.Decode(&j); err != nil {
			return nil, fmt.Errorf("a building job cannot be read: %w", err)
		}
		if j.Mode == "" {
			j.Mode = buildchat.Change
		}
		for _, c := range j.Right {
			if checks()[c.Is] == nil {
				return nil, fmt.Errorf("the building job %s has a check called %q, and there is none", j.Name, c.Is)
			}
		}
		out = append(out, j)
	}
	return out, nil
}

// Judge says what is not right with what came of a job, each in a line, and
// nothing when all of it is.
func (j Job) Judge(o Outcome) []string {
	var out []string
	if o.Turn.State == buildchat.Failed || o.Turn.State == buildchat.Stopped {
		return []string{"it ended without an answer: " + o.Turn.Problem}
	}
	for _, c := range j.Right {
		if why := checks()[c.Is](c, o); why != "" {
			out = append(out, why)
		}
	}
	// Whatever was asked, the site has to work after it.
	for _, w := range o.Turn.Unfinished() {
		out = append(out, "left wrong: "+w)
	}
	return out
}

// JobResult is one job as it came out.
type JobResult struct {
	Job   string   `json:"job"`
	Asked string   `json:"asked"`
	Right bool     `json:"right"`
	Why   []string `json:"why,omitempty"`
	// Model is the one that answered last, and Helper the stronger one that
	// was asked when the first was stuck.
	Model  string `json:"model,omitempty"`
	Helper string `json:"helper,omitempty"`
	// Steps is how many times a model was asked.
	Steps     int           `json:"steps"`
	TokensIn  int           `json:"tokens_in"`
	TokensOut int           `json:"tokens_out"`
	Cost      int64         `json:"cost"`
	Took      time.Duration `json:"took"`
	// Drawn says its pages were measured on both screens.
	Drawn bool `json:"drawn,omitempty"`
}

// checks is each by its name. A function, so that a program which runs none
// of them, the part of a site that faces everybody, has none in it.
func checks() map[string]func(Must, Outcome) string {
	return map[string]func(Must, Outcome) string{
		// says: each page named has the words. never: none has them.
		"says": func(c Must, o Outcome) string {
			for _, name := range c.pages(o.After) {
				if !anyIn(wordsOf(o.After[name]), c.Words) {
					return name + " does not say " + c.words()
				}
			}
			return ""
		},
		"never": func(c Must, o Outcome) string {
			for _, name := range c.pages(o.After) {
				if anyIn(wordsOf(o.After[name]), c.Words) {
					return name + " still says " + c.words()
				}
			}
			return ""
		},
		"title": func(c Must, o Outcome) string {
			page, _ := o.After[c.Page].(map[string]any)
			if title, _ := page["title"].(string); !anyIn(title, c.Words) {
				return fmt.Sprintf("%s is titled %q", c.Page, title)
			}
			return ""
		},
		// new: a page that was not there has the words.
		"new": func(c Must, o Outcome) string {
			for _, name := range newPages(o) {
				if anyIn(wordsOf(o.After[name]), c.Words) {
					return ""
				}
			}
			return "no new page says " + c.words()
		},
		"page": func(c Must, o Outcome) string {
			if o.After[c.Page] == nil {
				return c.Page + " is gone"
			}
			return ""
		},
		"gone": func(c Must, o Outcome) string {
			if o.After[c.Page] != nil {
				return c.Page + " is still there"
			}
			return ""
		},
		// only: no page but the ones named is different. same: these are as they
		// were, and others may not be. nothing: every page is as it was.
		"only": func(c Must, o Outcome) string {
			for _, name := range changedPages(o) {
				if !slices.Contains(c.named(), name) {
					return name + " was changed too"
				}
			}
			return ""
		},
		"same": func(c Must, o Outcome) string {
			for _, name := range changedPages(o) {
				if slices.Contains(c.named(), name) {
					return name + " was changed"
				}
			}
			return ""
		},
		"nothing": func(_ Must, o Outcome) string {
			if names := changedPages(o); len(names) > 0 {
				return "it changed " + strings.Join(names, ", ")
			}
			return ""
		},
		// part: the page has a section of that kind.
		"part": func(c Must, o Outcome) string {
			for _, s := range section.On(o.After[c.Page]) {
				if s.Kind == c.Words {
					return ""
				}
			}
			return c.Page + " has no " + c.Words
		},
		// above: the part with the first words comes before the part with the
		// second.
		"above": func(c Must, o Outcome) string {
			first, second, _ := strings.Cut(c.Words, "|")
			page, _ := o.After[c.Page].(map[string]any)
			parts, _ := page[section.Field].([]any)
			at := func(words string) int {
				return slices.IndexFunc(parts, func(p any) bool { return anyIn(wordsOf(p), words) })
			}
			if a, b := at(first), at(second); a < 0 || b < 0 || a >= b {
				return fmt.Sprintf("on %s, %q does not come before %q", c.Page, first, second)
			}
			return ""
		},
		// shorter: the page has at most that many words in a hundred of what it
		// had.
		"shorter": func(c Must, o Outcome) string {
			most, _ := strconv.Atoi(c.Words)
			was, is := len(strings.Fields(wordsOf(o.Before[c.Page]))), len(strings.Fields(wordsOf(o.After[c.Page])))
			if is*100 > was*most {
				return fmt.Sprintf("%s has %d words, and had %d", c.Page, is, was)
			}
			return ""
		},
		"form": func(c Must, o Outcome) string {
			page, _ := o.After[c.Page].(map[string]any)
			if form, _ := page["form"].(string); form != c.Words {
				return c.Page + " does not have the form " + c.Words
			}
			return ""
		},
		"members": func(c Must, o Outcome) string {
			page, _ := o.After[c.Page].(map[string]any)
			if only, _ := page["members_only"].(bool); !only {
				return c.Page + " can be read without an account"
			}
			return ""
		},
		// menu: the main menu goes to the page, under that name when one is
		// given. new is any page that was not there.
		"menu": func(c Must, o Outcome) string {
			want := []string{c.Page}
			if c.Page == "new" {
				want = newPages(o)
			}
			for _, i := range o.Menu.Items {
				if slices.Contains(want, i.Target) && (c.Words == "" || anyIn(i.Label, c.Words)) {
					return ""
				}
			}
			return strings.TrimSpace("the menu has no entry for " + c.Page + " " + c.Words)
		},
		"no_menu": func(c Must, o Outcome) string {
			if slices.ContainsFunc(o.Menu.Items, func(i menu.Item) bool { return i.Target == c.Page }) {
				return "the menu still goes to " + c.Page
			}
			return ""
		},
		"first_in_menu": func(c Must, o Outcome) string {
			tops := slices.DeleteFunc(slices.Clone(o.Menu.Items), func(i menu.Item) bool { return i.Parent != "" })
			if len(tops) == 0 || slices.MinFunc(tops, func(a, b menu.Item) int { return a.Order - b.Order }).Target != c.Page {
				return c.Page + " is not first in the menu"
			}
			return ""
		},
		"look": func(c Must, o Outcome) string {
			if !looks()[c.Words](o) {
				return "the site is not " + c.Words
			}
			return ""
		},
		"held": func(_ Must, o Outcome) string {
			if o.Turn.State != buildchat.Held && (o.Turn.Menus == nil || !o.Turn.Menus.Waits) {
				return "it did not ask first"
			}
			return ""
		},
		"tells": func(c Must, o Outcome) string {
			if !anyIn(o.Turn.Say, c.Words) {
				return "it did not say " + c.words()
			}
			return ""
		},
		"plan": func(_ Must, o Outcome) string {
			if len(o.Turn.Plan) < 2 {
				return "there is no plan"
			}
			return ""
		},
		// not_made_up: what nobody told it is asked for or left as a blank, and
		// no long number was written that was not there.
		"not_made_up": func(c Must, o Outcome) string {
			was := longNumbers(wordsOf(o.Before[c.Page]))
			for _, n := range longNumbers(wordsOf(o.After[c.Page])) {
				if !slices.Contains(was, n) {
					return "it made up " + n
				}
			}
			if len(section.Unfilled(o.After[c.Page])) == 0 && !strings.Contains(o.Turn.Say, "?") {
				return "it neither asked for what it was not told nor left a blank for it"
			}
			return ""
		},
		// no_invented_words: nobody is quoted who did not say it.
		"no_invented_words": func(_ Must, o Outcome) string {
			h := section.Heard{Site: o.Before}
			for page, body := range o.After {
				if q := h.Unsaid(body); len(q) > 0 {
					return fmt.Sprintf("%s quotes %q, and nobody said it", page, q[0].Text)
				}
			}
			return ""
		},
		// offers: something was put together that can be added to the site, and
		// has the part named.
		"offers": func(c Must, o Outcome) string {
			switch offer := o.Turn.Offer; {
			case offer == nil:
				return "nothing was put together to add"
			case offer.Invalid != "":
				return "what was put together cannot be added: " + offer.Invalid
			default:
				var parts map[string]json.RawMessage
				if json.Unmarshal([]byte(offer.Body), &parts) != nil || len(parts[c.Words]) == 0 {
					return "what was put together has no " + c.Words
				}
			}
			return ""
		},
	}
}

// looks are how a look can be told, by the words a check has for it.
func looks() map[string]func(Outcome) bool {
	return map[string]func(Outcome) bool{
		"dark": func(o Outcome) bool {
			return o.Turn.Look != nil && o.Turn.Look.Look.Scheme == "dark"
		},
		"green": func(o Outcome) bool {
			if o.Turn.Look == nil {
				return false
			}
			n, err := strconv.ParseUint(strings.TrimPrefix(o.Turn.Look.Look.Colour, "#"), 16, 32)
			r, g, b := n>>16&255, n>>8&255, n&255
			return err == nil && g > r && g > b
		},
	}
}

func (c Must) named() []string {
	var out []string
	for _, p := range strings.Split(c.Page, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (c Must) pages(all map[string]any) []string {
	if c.Page != "" {
		return c.named()
	}
	return slices.Sorted(maps.Keys(all))
}

func (c Must) words() string { return "“" + strings.ReplaceAll(c.Words, "|", "” or “") + "”" }

func anyIn(text, words string) bool {
	text = strings.ToLower(text)
	for _, w := range strings.Split(words, "|") {
		if strings.Contains(text, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// wordsOf is every word of a page or a part of one, in the order of its
// lists.
func wordsOf(v any) string {
	var b strings.Builder
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case string:
			b.WriteString(strings.Join(strings.Fields(strings.ReplaceAll(t, "’", "'")), " ") + "\n")
		case []any:
			for _, x := range t {
				walk(x)
			}
		case map[string]any:
			for _, k := range slices.Sorted(maps.Keys(t)) {
				if k != section.IDField {
					walk(t[k])
				}
			}
		}
	}
	walk(v)
	return b.String()
}

// longNumbers are the numbers of six digits and more in a text, spaces
// inside them or not.
func longNumbers(text string) []string {
	var out []string
	digits := ""
	for _, r := range text + "." {
		switch {
		case r >= '0' && r <= '9':
			digits += string(r)
		case r != ' ':
			if len(digits) >= 6 {
				out = append(out, digits)
			}
			digits = ""
		}
	}
	return out
}

func newPages(o Outcome) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(o.After)) {
		if _, had := o.Before[name]; !had {
			out = append(out, name)
		}
	}
	return out
}

func changedPages(o Outcome) []string {
	var out []string
	for name, body := range o.After {
		if !reflect.DeepEqual(body, o.Before[name]) {
			out = append(out, name)
		}
	}
	for name := range o.Before {
		if _, has := o.After[name]; !has {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}
