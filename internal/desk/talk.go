// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/tidy"
)

// A talk is kept as what was said and which run a card is about, and never
// as a copy of what the run did: the card is drawn from the log each time,
// so the button to put a file back is right however old the talk is.

// turn is one thing said, by the person or by Quilzo.
type turn struct {
	ID  int    `json:"id"`
	You string `json:"you,omitempty"`
	Say string `json:"say,omitempty"`
	// Card is what is shown with it: "jobs", "off", "work", "plan", "unsure",
	// "done", "back", "cut", "canback", "found", "web" or "webwish".
	Card string `json:"card,omitempty"`
	Run  string `json:"run,omitempty"`
	One  int    `json:"one,omitempty"` // the one file put back, counted from one
	Find string `json:"find,omitempty"`
	// Found are the names found, inside the folder.
	Found []string `json:"found,omitempty"`
	// Inside says the papers were read as well.
	Inside bool `json:"inside,omitempty"`
	// Read is how many papers that was, Unread how many held no words this
	// can read, and Short that it was stopped before the end.
	Read   int  `json:"read,omitempty"`
	Unread int  `json:"unread,omitempty"`
	Short  bool `json:"short,omitempty"`
}

type talk struct {
	ID    string    `json:"id"`
	At    time.Time `json:"at"`
	Turns []turn    `json:"turns"`
}

const (
	maxSaid  = maxWish // what a person can say at once, in letters
	maxTurns = 400     // in one talk; the oldest go first
	maxTalks = 12      // shown beside the talk
)

// add puts a turn at the end and keeps the talk. The lock is held.
func (d *Desk) add(t turn) int {
	d.last++
	t.ID = d.last

	d.talk.Turns = append(d.talk.Turns, t)
	if n := len(d.talk.Turns); n > maxTurns {
		d.talk.Turns = slices.Clone(d.talk.Turns[n-maxTurns:])
	}
	d.touch()
	d.keep()
	return t.ID
}

// has says whether a turn is in the talk that is open.
func (d *Desk) has(id int) bool {
	return slices.ContainsFunc(d.talk.Turns, func(t turn) bool { return t.ID == id })
}

// replace puts a turn in the place of another, or at the end when that one
// is gone: a new talk may have begun since.
func (d *Desk) replace(id int, t turn) {
	for i := range d.talk.Turns {
		if d.talk.Turns[i].ID == id {
			t.ID = id
			d.talk.Turns[i] = t
			d.touch()
			d.keep()
			return
		}
	}
	d.add(t)
}

// keep saves the talk. One that cannot be saved is a talk still.
func (d *Desk) keep() {
	if d.talk.ID == "" {
		said := false
		for _, t := range d.talk.Turns {
			said = said || t.You != "" || t.Run != ""
		}
		if !said {
			return
		}
		d.talk.ID = d.talk.At.UTC().Format("20060102-150405.000")
	}
	b, err := json.Marshal(d.talk)
	if err != nil {
		return
	}
	dir := filepath.Join(d.o.State, "talks")
	if os.MkdirAll(dir, 0o700) == nil {
		_ = atomicfile.Write(filepath.Join(dir, d.talk.ID+".json"), b, 0o600)
	}
}

var talkID = lazyre.New(`^\d{8}-\d{6}\.\d{3}$`)

// open shows a talk from before. The lock is held.
func (d *Desk) open(id string) error {
	if !talkID.MatchString(id) {
		return os.ErrNotExist
	}
	b, err := atomicfile.Read(filepath.Join(d.o.State, "talks", id+".json"))
	if err != nil {
		return err
	}
	var t talk
	if err := json.Unmarshal(b, &t); err != nil {
		return err
	}
	t.ID = id
	t.Turns = slices.DeleteFunc(t.Turns, func(t turn) bool { return t.Card == "unsure" })
	for i := range t.Turns {
		if t.Turns[i].Card == "work" {
			t.Turns[i] = turn{ID: t.Turns[i].ID, Say: "This was cut off here."}
		}
	}
	d.leave()
	// Numbers are given anew: those of an earlier start are used again now.
	for i := range t.Turns {
		d.last++
		t.Turns[i].ID = d.last
	}
	d.talk, d.plan = t, nil
	d.touch()
	return nil
}

// fromBefore are the last talks, newest first, each with what it began with.
type fromBefore struct{ ID, Title, When string }

func (d *Desk) talks() []fromBefore {
	es, _ := os.ReadDir(filepath.Join(d.o.State, "talks"))
	var ids []string
	for _, e := range es {
		if id := strings.TrimSuffix(e.Name(), ".json"); talkID.MatchString(id) && id != d.talk.ID {
			ids = append(ids, id)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	var out []fromBefore
	for _, id := range ids[:min(len(ids), maxTalks)] {
		b, err := atomicfile.Read(filepath.Join(d.o.State, "talks", id+".json"))
		var t talk
		if err != nil || json.Unmarshal(b, &t) != nil {
			continue
		}
		title := "A talk"
		for _, u := range t.Turns {
			if u.You != "" {
				if title = u.You; len([]rune(title)) > 120 {
					title = string([]rune(title)[:120]) + "…"
				}
				break
			}
		}
		out = append(out, fromBefore{id, title, day(t.At, d.o.Now())})
	}
	return out
}

// day is a time as somebody says it.
func day(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	at := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	switch days := int(at(now).Sub(at(t)).Hours() / 24); {
	case days == 0:
		return "today at " + t.Format("15:04")
	case days == 1:
		return "yesterday at " + t.Format("15:04")
	case days > 1 && days < 7:
		return t.Format("Monday") + " at " + t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("2 January")
	}
	return t.Format("2 January 2006")
}

// said does what the person asks in words. The lock is held.
func (d *Desk) said(s string) {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > maxSaid {
		s = string(r[:maxSaid])
	}
	if s == "" {
		return
	}
	asked := d.asksForYes()
	d.add(turn{You: s})
	// While files move, whatever sounds like stop is stop.
	if d.work != nil && slices.ContainsFunc(plainWords(s), func(w string) bool { return slices.Contains(halts, w) }) {
		d.work.stop()
		return
	}
	what, rest := understand(s, d.plan != nil)
	switch what {
	case webMake, webChange, webOnline, webOpen, webAsk, webProgram, webAgent:
		d.web(what, s)
	case "sort":
		d.look(false, nil)
	case "yes":
		// A yes is to what was asked last. "Ok" after another answer is only
		// thanks, so the list is shown again.
		if !asked {
			d.again()
			return
		}
		d.do()
	case "canback":
		d.add(turn{Say: "Yes. Every file I moved can be put back where it was.", Card: "canback"})
	case "no":
		d.drop()
	case "back":
		// Only the last time: "put them back" said twice is not a wish about
		// what was done in spring.
		if len(d.order) > 0 {
			if r := d.runs[d.order[0]]; r.Count(tidy.Moved) > 0 {
				d.back(r.ID, nil)
				return
			}
			d.add(turn{Say: "What I moved last is back already. What I did before that is here, and you can put any of it back:", Card: "did"})
			return
		}
		if d.unread {
			d.add(turn{Say: "I cannot read what I wrote down about the last times, so I do not know."})
			return
		}
		d.add(turn{Say: "There is nothing to put back. I have not moved any file yet."})
	case "stop":
		if d.work != nil {
			d.work.stop()
			return
		}
		d.add(turn{Say: "I am not doing anything right now."})
	case "find":
		d.find(rest, false)
	case "did":
		d.add(turn{Card: "did"})
	case "help":
		d.add(turn{Card: "jobs"})
	default:
		// A few words that are in the names of files are a file looked for.
		if w := words(s); len(w) > 0 && len(w) < 5 {
			if found := d.names(w); len(found) > 0 {
				d.add(turn{Card: "found", Find: strings.Join(w, " "), Found: found})
				return
			}
		}
		d.add(turn{Say: "I do not understand that yet.", Card: "jobs"})
	}
}

// asksForYes says whether the last thing Quilzo said was the list, or the end
// of the questions that belong to it.
func (d *Desk) asksForYes() bool {
	if d.plan == nil || len(d.talk.Turns) == 0 {
		return false
	}
	t := d.talk.Turns[len(d.talk.Turns)-1]
	return t.ID == d.plan.turn || t.Card == "unsure" && d.plan.at >= len(d.plan.asked)
}

// again shows the open list once more, at the end of the talk.
func (d *Desk) again() {
	d.replace(d.plan.turn, turn{Say: d.plan.said()})
	d.plan.turn = d.add(turn{Card: "plan"})
}

// drop is "not now": nothing is remembered against anything on the list.
func (d *Desk) drop() {
	if d.work != nil {
		d.work.stop() // what is said then is what came of it
		return
	}
	if d.plan == nil {
		d.add(turn{Say: "All right."})
		return
	}
	id := d.plan.turn
	d.shut()
	d.replace(id, turn{Say: "All right, not now. Nothing has moved."})
}

// What can be said without a model. Each is a word that begins an ask, or a
// whole short answer; the rest is what is asked about.
var (
	sorts   = []string{"sort", "tidy", "clean", "organise", "organize", "order", "arrange", "declutter", "declutter"}
	finds   = []string{"find", "where", "search", "locate"}
	backs   = []string{"undo", "revert"}
	backAll = []string{"put them back", "put it back", "put everything back", "put all back", "put them all back", "put all of them back", "put back", "put the files back",
		"put my files back", "put all files back", "move them back", "bring them back", "bring back", "bring everything back", "undo", "undo it", "undo that", "undo this", "undo everything",
		"undo all", "revert", "revert it", "revert that"}
	halts  = []string{"stop", "halt", "wait", "cancel", "no", "don't", "dont", "nope", "abort"}
	doubts = []string{"not", "don't", "dont", "never", "no", "can", "could", "will", "would", "how", "if", "when", "why", "what", "cannot", "can't"}
	helps  = []string{"help", "hello", "hi", "hey", "namaste"}
	yes    = []string{"yes", "ok", "okay", "yeah", "yep", "sure", "please", "go", "do it", "go on", "go ahead", "put them away", "put away", "yes please", "put them in order"}
	no     = []string{"no", "nope", "not now", "later", "cancel", "never mind", "nevermind", "no thanks", "no thank you"}
	stops  = []string{"stop", "wait", "halt", "stop it"}
	things = []string{"downloads", "download", "folder", "everything", "all", "them", "things", "stuff", "mess", "up", "out", "now", "again", "neatly", "properly",
		"quilzo", "papers", "documents", "computer", "would", "will", "new", "ones", "here", "there", "be", "let's", "lets", "us", "we", "just"}
	fillers = []string{"a", "an", "the", "my", "me", "is", "are", "for", "of", "in", "to", "it", "that", "this", "those", "file", "files", "called", "named",
		"please", "can", "could", "you", "i", "did", "put", "from", "with", "and", "about", "some", "any", "find", "where", "search", "locate", "look", "show",
		"open", "get", "have", "do", "does", "go", "went", "s", "where's", "wheres", "on", "at", "want", "need", "see"}
)

// understand tells what is wanted, of the few things it knows, and what
// about. open says a list is waiting for a yes.
func understand(s string, open bool) (what, rest string) {
	low := strings.ToLower(strings.TrimSpace(strings.TrimRight(s, " .!?…")))
	low = strings.ReplaceAll(low, "’", "'")
	ws := strings.Fields(low)
	has := func(list []string) bool {
		for _, w := range ws {
			for _, l := range list {
				if near(strings.Trim(w, ",.!?;:'\""), l) {
					return true
				}
			}
		}
		return false
	}
	contains := func(ss ...string) bool {
		for _, x := range ss {
			if strings.Contains(" "+low+" ", " "+x+" ") {
				return true
			}
		}
		return false
	}
	asks := len(ws) > 0 && (near(ws[0], "find") || near(ws[0], "search") || near(ws[0], "locate") || strings.HasPrefix(ws[0], "where") || contains("look for", "looking for"))
	pw := plainWords(low)
	order := strings.Join(slices.DeleteFunc(slices.Clone(pw), func(w string) bool {
		return w == "please" || w == "now" || w == "again" || w == "ok" || w == "just"
	}), " ")
	doubt := strings.Contains(s, "?") || slices.ContainsFunc(pw, func(w string) bool { return slices.Contains(doubts, w) })
	agrees := len(pw) > 0 && slices.Contains([]string{"yes", "yeah", "yep", "ok", "okay", "sure"}, pw[0])
	web := webWish(s)
	switch {
	case slices.Contains(stops, low):
		return "stop", ""
	case open && (slices.Contains(yes, low) || agrees && !doubt):
		return "yes", ""
	case slices.Contains(no, low):
		return "no", ""
	case asks && len(words(low)) > 0:
		return "find", strings.Join(words(low), " ")
	// After what is looked for, so that "find the website invoice" is a file.
	case web != "":
		return web, ""
	// Putting back is done at once, so only an order is one. A question, or
	// "do not", is answered.
	case slices.Contains(backAll, order) || len(ws) == 1 && has(backs):
		return "back", ""
	case contains("put them back", "put it back", "put everything back", "put all back", "put back", "move them back", "bring them back", "bring back") || has(backs):
		return "canback", ""
	case contains("what did you do", "what have you done", "what you did", "history"):
		return "did", ""
	case contains("what can you do", "what do you do", "how does this work", "what can i do", "what can i say"):
		return "help", ""
	case asks:
		return "help", ""
	case has(sorts) && onlySorting(ws):
		return "sort", ""
	case low == "downloads" || low == "my downloads":
		return "sort", ""
	case len(ws) > 0 && len(ws) < 4 && slices.Contains(helps, strings.Trim(ws[0], ",.!?")):
		return "help", ""
	case len(ws) > 1 && (ws[0] == "show" || ws[0] == "open"):
		if w := words(low); len(w) > 0 {
			return "find", strings.Join(w, " ")
		}
	}
	return "", ""
}

// onlySorting says whether nothing is spoken of but putting the folder in
// order. "Order confirmation shoes" is a file somebody looks for.
func onlySorting(ws []string) bool {
	verb, thing := false, false
	for i, w := range ws {
		w = strings.Trim(w, ",.!?;:'\"")
		known := func(list []string) bool { return slices.ContainsFunc(list, func(l string) bool { return near(w, l) }) }
		switch {
		case i == 0 && w != "order" && slices.Contains(sorts, w):
			return true
		case slices.Contains([]string{"short", "older", "sport", "clear", "border"}, w):
			return false // words of their own, a letter away
		case near(w, "order"):
		case known(sorts):
			verb = true
		case known(things):
			thing = true
		case w == "file" || w == "files":
			thing = true
		case w == "" || slices.Contains(fillers, w):
		default:
			return false
		}
	}
	return verb || thing // "is it in order?" speaks of neither
}

// plainWords are the words of a sentence without what stands around them.
func plainWords(s string) []string {
	var out []string
	for _, w := range strings.Fields(strings.ToLower(strings.ReplaceAll(s, "’", "'"))) {
		if w = strings.Trim(w, ",.!?;:'\"…"); w != "" {
			out = append(out, w)
		}
	}
	return out
}

// words are the words that say which file, without those that only ask.
func words(s string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	}) {
		if !slices.Contains(fillers, w) && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// near says whether a word is another with at most one slip of the hand:
// a letter too many, too few, wrong, or two the wrong way round. Short words
// have to be right, since a slip there makes another word.
func near(w, want string) bool {
	if w == want {
		return true
	}
	a, b := []rune(w), []rune(want)
	if len(b) < 4 || len(a) < 4 || len(a) > len(b)+1 || len(b) > len(a)+1 || a[0] != b[0] {
		return false
	}
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	ra, rb := a[i:], b[i:]
	eq := func(x, y []rune) bool { return slices.Equal(x, y) }
	switch {
	case len(ra) == len(rb):
		return eq(ra[1:], rb[1:]) && len(b) > 4 || len(ra) > 1 && ra[0] == rb[1] && ra[1] == rb[0] && eq(ra[2:], rb[2:])
	case len(ra) > len(rb):
		return eq(ra[1:], rb)
	}
	return eq(ra, rb[1:])
}

// sizes is a size as somebody says it.
func size(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d bytes", n)
	case n < 1000*1000:
		return fmt.Sprintf("%d KB", (n+500)/1000)
	case n < 1000*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/1e9)
}
