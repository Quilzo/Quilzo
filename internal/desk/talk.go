// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"encoding/json"
	"errors"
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
	// "done", "back", "cut", "canback", "did", "found", "away", "mine",
	// "fresh", "web" or "webwish".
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
	// More is how many more there are, Full that there may be more, and Near
	// that none has all of the words.
	More int  `json:"more,omitempty"`
	Full bool `json:"full,omitempty"`
	Near bool `json:"near,omitempty"`
	// Newest says they are those that came last, whatever they are called.
	Newest bool `json:"newest,omitempty"`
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
		return errors.New("that talk cannot be read any more")
	}
	t.ID = id
	t.Turns = t.Turns[max(0, len(t.Turns)-maxTurns):]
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
	if d.work != nil && slices.ContainsFunc(plainWords(s), func(w string) bool {
		return slices.ContainsFunc(halts, func(h string) bool { return near(w, h) })
	}) {
		d.work.stop()
		return
	}
	what, rest := understand(s, d.plan != nil)
	if d.plan != nil && strings.EqualFold(s, "Put away "+files(len(d.plan.now().Moves))) {
		what = "yes" // as it stands on the button
	}
	switch what {
	case webMake, webChange, webOnline, webOpen, webAsk, webProgram, webAgent:
		d.web(what, s)
	case "sort":
		d.look("", nil)
	case "preview":
		if d.plan != nil {
			d.again()
			return
		}
		d.look("", showOnly)
	case "some":
		d.add(turn{Say: "I look at all of them. In the list you can switch off what shall stay where it is."})
		d.look("", showOnly)
	case "twice":
		d.add(turn{Say: "What is there twice, the same to the last letter, I put into a folder of its own, “" + Copies + "”. I delete none. Let me look."})
		d.look("", showOnly)
	case "unsure":
		d.unsure()
	case "partly":
		d.add(turn{Say: "I put away what is switched on in the list. Switch off what shall stay, and then press “Put away”."})
		d.again()
	case "nothing":
		if d.plan != nil {
			d.add(turn{Say: "Shall I put them away? Then press “Put away”, or say yes."})
			d.again()
			return
		}
		d.add(turn{Say: "Nothing waits for a yes right now.", Card: "jobs"})
	case "thanks":
		d.add(turn{Say: "You are welcome.", Card: "jobs"})
	case "fine":
		d.add(turn{Say: "All right.", Card: "jobs"})
	case "sure":
		d.add(turn{Say: "Shall I put them away? Then press “Put away”, or say yes."})
		d.again()
	case "elsewhere":
		d.add(turn{Say: "I put only your " + d.o.Name + " in order. What is outside them I never touch.", Card: "jobs"})
	case "bye":
		d.add(turn{Say: "Good bye. You can close the window. Your files stay as they are now."})
	case "who":
		d.add(turn{Say: "I am Quilzo, a program on this PC. I am no person, and I understand only a few things, in English.", Card: "jobs"})
	case "safe":
		d.add(turn{Say: "Your files never leave this PC, I need no internet for them, and I delete none. Every file I move can be put back.", Card: "mine"})
	case "mine":
		d.add(turn{Say: "When I work, whether I ask first, and what I look for is set on a page of its own.", Card: "mine"})
	case "byhand":
		d.add(turn{Say: "That I cannot do. Ask me where the file is, and I show it to you in its folder. There you can do it yourself.", Card: "jobs"})
	case "bin":
		d.add(turn{Say: "I never delete a file. What you delete yourself goes to the Recycle Bin of Windows, most of the time. Open that on your desktop, press the file with the right button, and choose “Restore”.", Card: "jobs"})
	case "fresh":
		d.add(turn{Say: "A file from the last day stays where it arrived, for that is where you look for it. Its turn comes a day later. Of any other that stays, the list says why.", Card: "fresh"})
	case "new":
		d.look(alsoNew, showOnly)
	case "folders":
		d.add(turn{Say: "I leave folders as they are, with all that is in them. I put only the files away that lie in your " + d.o.Name + " themselves.", Card: "jobs"})
	case "done":
		switch {
		case d.work != nil:
			d.add(turn{Say: "Not yet. I am still at it, and it stands here when it is done."})
		case d.plan != nil:
			d.add(turn{Say: "Nothing has moved yet. Shall I put them away? Then press “Put away”, or say yes."})
			d.again()
		case d.lastMoved() != nil:
			d.add(turn{Say: "Yes. I am not doing anything right now.", Card: "did"})
		default:
			d.add(turn{Say: "I am not doing anything right now, and I have moved no file yet.", Card: "jobs"})
		}
	case "delete":
		d.add(turn{Say: "I never delete a file. Ask me where it is, and I show it to you in its folder. There you can delete it yourself.", Card: "jobs"})
	case "count":
		n, err := d.loose()
		if err != nil {
			d.can() // says why
			return
		}
		say := "There are " + files(n) + " in your " + d.o.Name + ", without those in its folders."
		if n == 1 {
			say = "There is 1 file in your " + d.o.Name + ", without those in its folders."
		}
		d.add(turn{Say: say, Card: "jobs"})
	case "folder":
		if err := d.shell("", false); err != nil {
			d.add(turn{Say: "That did not work: " + Plain(err) + ".", Card: "jobs"})
			return
		}
		d.add(turn{Say: "I open the folder."})
	case "lost":
		if d.elsewhere() {
			return
		}
		d.add(turn{Say: "I never delete a file. What I moved is written down, and can be put back.", Card: "canback"})
	case "yes":
		// A yes is to what was asked last. "Ok" after another answer is only
		// thanks, so the list is shown again.
		if !asked {
			d.again()
			return
		}
		d.do()
	case "canback":
		if d.elsewhere() {
			return
		}
		if d.lastMoved() == nil && !d.unread {
			d.add(turn{Say: "I have moved no file in this folder yet. When I do, every one can be put back.", Card: "jobs"})
			return
		}
		d.add(turn{Say: "Yes. Every file I moved can be put back where it was.", Card: "canback"})
	case "no":
		d.drop()
	case "back":
		// Only the last time: "put them back" said twice is not a wish about
		// what was done in spring.
		if r := d.lastMoved(); r != nil {
			switch {
			case r.Count(tidy.Moved) > 0:
				d.back(r.ID, nil)
			case r.Count(tidy.Back) > 0:
				d.add(turn{Say: "What I moved last is back already. What I did before that is here, and you can put any of it back:", Card: "did"})
			default:
				d.add(turn{Say: "What I moved last is no longer where I put it, so I cannot put it back.", Card: "did"})
			}
			return
		}
		if d.elsewhere() {
			return
		}
		if d.unread {
			d.add(turn{Say: "I cannot read what I wrote down about the last times, so I cannot put anything back. The files are where I put them, in the folders of your " + d.o.Name + ". Ask me for one by its name."})
			return
		}
		d.add(turn{Say: "There is nothing to put back. I have moved no file in this folder yet.", Card: "jobs"})
	case "stop":
		if d.work != nil {
			d.work.stop()
			return
		}
		d.add(turn{Say: "I am not doing anything right now, and nothing moves.", Card: "jobs"})
	case "find":
		if !d.within(words(rest)) {
			d.find(strings.Join(slices.DeleteFunc(words(rest), folderWord), " "), false)
		}
	case "did":
		d.add(turn{Card: "did"})
	case "help":
		d.add(turn{Card: "jobs"})
	default:
		// A few words that are in the names of files are a file looked for.
		if w := words(s); len(w) > 0 && len(w) < 5 && d.reach() == nil {
			if t := d.names(w); len(t.Found) > 0 && !t.Near {
				d.add(t)
				return
			}
		}
		d.add(turn{Say: "I do not understand that yet. I know a few things, in English.", Card: "jobs"})
	}
}

// lastMoved is the newest time files were moved, or none. One at which all of
// them stayed is nothing to put back.
func (d *Desk) lastMoved() *tidy.Run {
	for _, id := range d.order {
		if r := d.runs[id]; r.Count(tidy.Moved)+r.Count(tidy.Back)+r.Count(tidy.Lost) > 0 {
			return r
		}
	}
	return nil
}

// elsewhere tells whoever wants files back that they were moved while the
// folder was in another place, and says whether that is so.
func (d *Desk) elsewhere() bool {
	if d.was == "" || d.lastMoved() != nil {
		return false
	}
	d.add(turn{Say: d.before(), Card: "jobs"})
	return true
}

func (d *Desk) before() string {
	if d.was == "" {
		return ""
	}
	return "Your " + d.o.Name + " were in another place when I moved files there: " + d.was + ". Those files are in the folders I put them in, and I can put them back when your " + d.o.Name + " are there again."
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

// showOnly is what is done after a look that somebody asked to see: nothing.
// With it a look moves no file, also where nobody wants to be asked.
func showOnly(*plan) {}

// drop is "not now": nothing is remembered against anything on the list.
func (d *Desk) drop() {
	if d.work != nil {
		d.work.stop() // what is said then is what came of it
		return
	}
	if d.plan == nil {
		d.add(turn{Say: "All right. Nothing moves.", Card: "jobs"})
		return
	}
	id := d.plan.turn
	d.shut()
	d.replace(id, turn{Say: "All right, not now. Nothing has moved."})
}

// plainYes is how many of yeses are nothing but a yes.
const plainYes = 8

// What can be said without a model. Each is a word that begins an ask, or a
// whole short answer; the rest is what is asked about.
var (
	sorts   = []string{"sort", "tidy", "clean", "organise", "organize", "order", "arrange", "declutter", "categorize", "categorise"}
	finds   = []string{"find", "where", "search", "locate"}
	backs   = []string{"undo", "revert"}
	befores = []string{"restore", "unsort", "recover"}
	backAll = []string{"put them back", "put it back", "put everything back", "put all back", "put them all back", "put all of them back", "put back", "put the files back",
		"put my files back", "put all files back", "move them back", "bring them back", "bring back", "bring everything back", "undo", "undo it", "undo that", "undo this", "undo everything",
		"undo all", "revert", "revert it", "revert that"}
	halts  = []string{"stop", "halt", "wait", "cancel", "no", "don't", "dont", "nope", "abort"}
	doubts = []string{"not", "don't", "dont", "never", "no", "can", "could", "will", "would", "how", "if", "when", "why", "what", "cannot", "can't"}
	// begins are how a question begins that is written without its mark.
	begins = []string{"is", "are", "am", "does", "did", "was", "shall", "should", "has", "have", "who", "which", "where"}
	helps  = []string{"help", "hello", "hi", "hey", "namaste"}
	polite = []string{"please", "can", "could", "would", "you", "hey", "hi", "hello", "quilzo", "i", "want", "need", "to", "ok", "okay", "now", "help", "me", "and", "so", "then", "just", "do", "know"}
	no     = []string{"no", "nope", "not now", "later", "cancel", "never mind", "nevermind", "no thanks", "no thank you"}
	stops  = []string{"stop", "wait", "halt", "stop it", "please stop", "stop please", "make it stop"}
	things = []string{"downloads", "download", "folder", "everything", "all", "them", "things", "stuff", "mess", "up", "out", "now", "again", "neatly", "properly",
		"quilzo", "would", "will", "new", "ones", "here", "there", "be", "let's", "lets", "us", "we", "just",
		"by", "date", "name", "kind", "type", "year", "month", "folders", "every", "each", "one", "so", "help", "hey", "hi", "hello", "dear", "thanks", "thank", "like", "make",
		"messy", "nice", "good", "today", "right", "away", "into", "place", "places", "their", "your", "our", "chaos", "clutter", "pile"}
	fillers = []string{"a", "an", "the", "my", "me", "is", "are", "for", "of", "in", "to", "it", "that", "this", "those", "file", "files", "called", "named",
		"please", "can", "could", "you", "i", "did", "put", "from", "with", "and", "about", "some", "any", "find", "where", "search", "locate", "look", "show",
		"open", "get", "have", "do", "does", "go", "went", "moved", "s", "where's", "wheres", "on", "at", "want", "need", "see", "cant", "cannot", "t", "all", "now"}
	// kinds are what somebody may want put in order alone.
	kinds = []string{"picture", "pictures", "photo", "photos", "image", "images", "film", "films", "video", "videos", "movie", "movies", "music", "song", "songs", "bill", "bills",
		"invoice", "invoices", "receipt", "receipts", "ticket", "tickets", "pdf", "pdfs", "zip", "zips", "program", "programs", "book", "books", "screenshot", "screenshots", "document", "documents", "paper", "papers"}
	// notMine are folders Windows has beside Downloads.
	notMine = []string{"documents folder", "pictures folder", "photos folder", "music folder", "videos folder", "folder documents", "folder pictures", "folder music", "folder videos"}
	// elsewhere are places this one never touches.
	elsewhere = []string{"desktop", "computer", "pc", "laptop", "drive", "disk", "usb", "stick", "email", "emails", "mail", "mails", "inbox", "phone", "onedrive", "windows"}

	// Only a yes moves files, so a yes is made of these words and no other:
	// one of yeses, or something to do, and what may stand round it.
	yeses = []string{"yes", "yess", "yea", "yeah", "yep", "yup", "ya", "y", // which nobody says for "all right"
		"ok", "okay", "oki", "okey", "okie", "k", "sure", "fine", "alright", "agree", "agreed", "correct", "proceed"}
	does  = []string{"go", "do", "continue", "start", "please"}
	agree = append(append([]string{"now", "then", "it", "that", "this", "them", "these", "those", "all", "everything", "every", "one", "of", "file", "files", "the", "in", "order", "folders", "their",
		"away", "ahead", "on", "so", "i", "sounds", "looks", "good", "great", "right", "thanks", "thank", "you", "very", "much", "well", "just", "with", "that's", "thats", "it's", "is", "put", "move"},
		yeses...), does...)
	denials = []string{"no", "nope", "nah", "not", "don't", "dont", "never", "cancel", "stop", "wait", "later", "tomorrow", "yet", "halt", "abort", "nothing", "none", "forget"}
	// exceptions are said by somebody who wants some of a list to stay.
	exceptions = []string{"no", "except", "without", "only", "but", "leave", "keep", "skip", "not", "don't", "dont", "exclude", "besides"}

	thanks = []string{"thanks", "thank", "thx", "thankyou", "ty", "cheers", "धन्यवाद"}
	praise = []string{"good", "great", "perfect", "nice", "cool", "super", "wow", "awesome", "lovely", "wonderful", "excellent", "amazing", "right"}
	chat   = []string{"you", "very", "much", "so", "a", "lot", "for", "that", "that's", "thats", "it", "it's", "is", "was", "all", "job", "well", "done", "work", "the", "your", "help", "quilzo", "my", "friend",
		"many", "then", "i", "see", "this", "really", "again"}
	// byHand is what somebody can do with a file in its folder, and not here.
	byHand  = []string{"rename", "print", "send", "email", "mail", "copy", "share", "move", "put", "play", "run", "zip", "unzip", "extract", "convert"}
	sorted  = []string{"sorted", "tidied", "organised", "organized", "arranged", "cleaned"}
	deletes = []string{"delete", "erase", "remove", "trash", "wipe", "shred", "destroy", "empty", "bin", "deleting"}
	twice   = []string{"duplicate", "duplicates", "duplicated", "double", "doubles", "copies", "twice"}

	// What is told by a few words in a row, wherever they stand.
	asLost = []string{"my files back", "my file back", "files are gone", "file is gone", "files gone", "files are missing", "file is missing", "lost my files", "lost my file", "lost a file",
		"where are my files", "where are all my files", "where did my files go", "where did they go", "where did you put my files", "where did you put them", "where did it go", "disappeared", "vanished", "everything is gone",
		"where are they", "where is everything", "where do you put", "wrong file", "wrong files", "wrong folder", "wrong place", "a mistake", "is wrong", "was wrong",
		"is gone", "are gone", "it's gone", "its gone", "you deleted", "is empty", "are empty", "folder empty", "downloads empty",
		"wrong button", "something wrong", "by mistake", "by accident", "oops"}
	asCount = []string{"how many files", "how many are there", "how many downloads"}
	asDid   = []string{"what did you do", "what have you done", "what you did", "what i did", "what did you move", "what was moved", "what happened", "history",
		"you moved", "did you move", "files moved", "have you moved", "the log", "go wrong", "went wrong"}
	// asDidToo are so, whatever word they begin with.
	asDidToo = []string{"what you did", "everything you did", "all you did", "what you moved", "what moved", "everything you moved"}
	// asBack are said by somebody who does not like what was done.
	asBack = []string{"don't want this", "dont want this", "don't like it", "dont like it", "don't like this", "dont like this", "not what i wanted", "not what i want"}
	// asBin are of files the person deleted.
	asBin = []string{"i deleted", "deleted file", "deleted files", "deleted by mistake", "have deleted", "is the recycle bin"}
	asNew = []string{"new files", "new file", "new ones", "new one", "new downloads", "newest files", "file stay", "files stay", "file stays"}
	// asNewest are of what came last, where no word of finding stands.
	asNewest = []string{"did i download", "have i downloaded", "my last download", "my latest download", "my newest files", "my latest files", "my last files", "recent files", "recent downloads", "latest downloads"}
	asHelp   = []string{"what can you do", "what do you do", "how does this work", "how does it work", "how do you work", "what can i do", "what can i say", "what can i ask", "what should i do", "what now", "how do i use",
		"good morning", "good afternoon", "good evening", "good day", "how are you", "not understand", "don't understand", "dont understand", "am confused", "is confusing"}
	asWho  = []string{"who are you", "what are you", "what is this", "what's this", "what is quilzo", "who made you", "your name", "are you a robot", "are you human", "are you a person", "are you real", "are you ai", "are you an ai"}
	asSafe = []string{"is it safe", "is this safe", "are you safe", "my files safe", "is it private", "is this private", "my files private", "privacy", "do you send", "do you upload", "do you share", "do you sell",
		"who can see", "who sees", "spy", "a virus", "data private", "data safe", "lose anything", "lose my files", "lose a file", "if i say yes", "anything deleted", "deleted anything", "do you delete", "will you delete", "can you delete", "did you delete", "do you read my", "read my files", "reading my files", "know about me",
		"need internet", "need the internet", "without internet", "work offline"}
	asMine = []string{"every evening", "each evening", "every day", "each day", "every night", "in the evening", "evenings", "daily", "automatically", "by yourself", "without asking", "don't ask", "dont ask", "stop asking", "do not ask",
		"settings", "ask me first", "ask first", "every week", "every sunday", "every monday", "every friday", "every saturday", "options", "preferences", "your rules", "the rules", "turn off", "turn on", "switch off", "switch on", "turn it off", "turn it on", "switch it off", "switch it on", "start menu", "install", "uninstall",
		"turn you off", "switch you off", "remove you", "delete you", "delete yourself", "remove yourself", "remove quilzo", "delete quilzo", "rid of you", "rid of quilzo",
		"files alone", "it alone", "them alone", "everything alone", "everything as it is", "don't do anything", "dont do anything"}
	asPreview = []string{"what would you do", "what will you do", "what will you move", "what would you move", "the list", "preview",
		"list my files", "list the files", "list files", "show my files", "what files are here", "what files are there", "what is in my downloads", "what's in my downloads", "whats in my downloads", "look at my downloads", "check my downloads", "show me everything", "show everything"}
	asMess   = []string{"a mess", "such a mess", "is messy", "are messy", "so messy", "too many files", "full of files", "folder is full", "downloads are full", "a chaos", "in chaos"}
	asOther  = []string{"another folder", "other folder", "different folder", "change the folder", "choose a folder", "choose the folder"}
	asDone   = []string{"done", "finished", "ready", "is it done", "is it done yet", "is it finished", "is it finished yet", "is it ready", "are you done", "are you done yet", "are you finished", "are you ready", "are you still working"}
	asUnsure = []string{"you could not tell", "you cannot tell", "you can't tell", "you do not know", "you don't know", "go through them", "go through the"}
)

// understand tells what is wanted, of the few things it knows, and what
// about. open says a list is waiting for a yes.
func understand(s string, open bool) (what, rest string) {
	low := strings.ToLower(strings.TrimSpace(strings.TrimRight(s, " .!?…")))
	low = strings.NewReplacer("’", "'", "can not ", "cannot ").Replace(low)
	pw := plainWords(low)
	has := func(list []string) bool {
		for _, w := range pw {
			for _, l := range list {
				if near(w, l) {
					return true
				}
			}
		}
		return false
	}
	plain := " " + strings.Join(pw, " ") + " "
	contains := func(ss ...string) bool {
		return slices.ContainsFunc(ss, func(x string) bool { return strings.Contains(plain, " "+x+" ") })
	}
	some := func(list []string) bool {
		return slices.ContainsFunc(pw, func(w string) bool { return slices.Contains(list, w) })
	}
	every := func(lists ...[]string) bool {
		return len(pw) > 0 && !slices.ContainsFunc(pw, func(w string) bool {
			return !slices.ContainsFunc(lists, func(l []string) bool { return slices.Contains(l, w) })
		})
	}
	if !strings.ContainsFunc(low, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		if s != "" { // "?", or a face
			return "help", ""
		}
		return "", ""
	}
	// What is asked begins after "could you please".
	ask := pw
	for len(ask) > 1 && slices.Contains(polite, ask[0]) {
		ask = ask[1:]
	}
	first, last := ask[0], pw[len(pw)-1]
	asks := near(first, "find") || near(first, "search") || near(first, "locate") || strings.HasPrefix(first, "where") || contains("look for", "looking for", "cant find", "can't find", "cannot find", "not find")
	order := strings.Join(slices.DeleteFunc(slices.Clone(pw), func(w string) bool {
		return w == "please" || w == "now" || w == "again" || w == "ok" || w == "just"
	}), " ")
	doubt := strings.Contains(s, "?") || some(doubts) || slices.Contains(begins, pw[0]) || contains("do you", "do i", "do we")
	act := some(yeses) || some(does) || some([]string{"put", "move"}) && some([]string{"away", "order", "folders", "them", "all", "files", "everything"})
	// "Ok, thanks" is what is said to somebody who has told a thing.
	// "Yes, sort them" is a yes as well, and "sort them" alone looks again.
	agrees := !doubt && (every(agree) && act || some(yeses) && every(agree, sorts)) && !contains("go away", "move on") && (!some(thanks) || some(yeses[:plainYes]) || some(does))
	web := webWish(s)
	switch {
	case slices.Contains(stops, low):
		return "stop", ""
	case open && agrees:
		return "yes", ""
	case slices.Contains(no, low), open && some(denials) && every(agree, denials, sorts, []string{"anything", "any", "today", "thing", "touch", "mind", "sorting", "my", "downloads"}):
		return "no", ""
	case open && !doubt && every(agree, praise, chat) && !some(thanks):
		return "sure", ""
	case open && !asks && web == "" && !strings.Contains(s, "?") && last != "back" && !some(deletes) && (some(exceptions) || slices.Contains(yeses, pw[0])):
		return "partly", ""
	// Putting back is done at once, so only an order is one. A question, or
	// "do not", is answered.
	case web == "" && (slices.Contains(backAll, order) || len(pw) == 1 && has(backs)):
		return "back", ""
	case contains(asBin...) && !contains("you deleted"):
		return "bin", ""
	case contains(asLost...):
		return "lost", ""
	case some(twice) && every(twice, fillers, things, sorts, deletes, []string{"how", "many", "which", "same"}):
		return "twice", ""
	case contains(asCount...):
		return "count", ""
	case contains(asDidToo...):
		return "did", ""
	case contains(asNewest...):
		return "find", "newest"
	case (asks || first == "open" || first == "show") && some([]string{"downloads", "download", "folder"}) && every(fillers, []string{"downloads", "download", "folder", "here", "windows", "explorer"}):
		return "folder", ""
	case slices.Equal(words(low), []string{"settings"}):
		return "mine", ""
	case asks && len(words(low)) > 0:
		return "find", strings.Join(words(low), " ")
	// After what is looked for, so that "find the website invoice" is a file.
	case web != "":
		return web, ""
	case some(befores), contains("how it was", "as it was", "like it was", "like before", "as before"),
		contains("put them back", "put it back", "put everything back", "put all back", "put back", "move them back", "bring them back", "bring back") || has(backs),
		len(pw) > 1 && last == "back" && slices.Contains([]string{"put", "move", "bring", "get", "give", "take"}, first),
		contains(asBack...):
		return "canback", ""
	// "Did you sort my files?" is no wish to have it done.
	case contains(asDid...), first == "did" && some(sorts), some(sorted) && doubt:
		return "did", ""
	case contains(asHelp...), asks:
		return "help", ""
	case contains(asPreview...) || contains(asMess...) || slices.Contains([]string{"show me", "show", "show it", "show me please", "look", "look again", "let me see"}, strings.Join(pw, " ")):
		return "preview", ""
	case (first == "open" || first == "show" && !contains(asMine...)) && len(words(low)) > 0:
		return "find", strings.Join(words(low), " ")
	case contains(asWho...):
		return "who", ""
	case contains(asSafe...):
		return "safe", ""
	case contains(asMine...) && (first != "install" || len(words(low)) < 2 || contains("quilzo")),
		(some([]string{"don't", "dont", "never", "stop"}) || contains("do not")) && some(append([]string{"sorting", "touch", "move", "doing"}, sorts...)),
		has(sorts) && some([]string{"tomorrow", "later", "tonight", "evening", "night"}):
		return "mine", ""
	case first == "install":
		return "byhand", ""
	case some(deletes) || first == "clear" || contains("get rid", "throw away", "throw out", "throw them away", "disk is full", "pc is full", "more space", "more room", "make room", "make space", "free space", "free some space", "free up space", "up some space"):
		return "delete", ""
	case contains(asUnsure...):
		return "unsure", ""
	case contains(asNew...) && !slices.Contains(begins, pw[0]) && !some([]string{"why", "when", "how", "what", "if", "do", "not", "don't", "dont"}) && (has(sorts) || first == "also"):
		return "new", ""
	case contains(asNew...) && (has(sorts) || slices.Contains(begins, pw[0]) || slices.Contains(doubts, pw[0])):
		return "fresh", ""
	// In the words it uses itself: "put my files away", and into folders.
	case slices.Contains([]string{"put", "move", "make"}, first) && some([]string{"away", "folders"}) && every(fillers, things, []string{"put", "move", "make"}) &&
		some([]string{"file", "files", "download", "downloads", "everything", "all", "stuff", "things"}):
		return "sort", ""
	case contains("sort of", "in order to"): // which are no sorting
		return "", ""
	case has(sorts) && (some(elsewhere) || contains(notMine...)) && !some([]string{"downloads", "download"}):
		return "elsewhere", ""
	case has(sorts) && some(exceptions) && onlySorting(slices.DeleteFunc(slices.Clone(pw), func(w string) bool { return slices.Contains(exceptions, w) })):
		return "some", ""
	case has(sorts) && onlySorting(pw):
		if some(kinds) {
			return "some", ""
		}
		return "sort", ""
	case low == "downloads" || low == "my downloads":
		return "sort", ""
	case every(thanks, praise, chat, yeses) && some(thanks):
		return "thanks", ""
	case every(agree) && some(yeses[:plainYes]), contains("go ahead", "do it", "put them away", "put it away"):
		return "nothing", ""
	case every(praise, chat, yeses) && (some(praise) || some(yeses)):
		return "fine", ""
	case slices.Contains(asDone, strings.Join(pw, " ")):
		return "done", ""
	case contains("close the window", "close this window", "close you", "close this", "close it"), slices.Contains([]string{"bye", "goodbye", "good bye", "bye bye", "good night", "see you", "bye quilzo", "close", "quit", "exit", "close quilzo", "quit quilzo", "exit quilzo"}, low):
		return "bye", ""
	case len(pw) < 4 && slices.Contains(helps, pw[0]), contains("help me", "i need help"), first == "open" || first == "show":
		return "help", ""
	case some([]string{"folders"}) && (doubt || contains("folders too", "the folders")):
		return "folders", ""
	case contains(asOther...):
		return "elsewhere", ""
	case slices.Contains(byHand, first) && len(pw) > 1, (first == "make" || first == "create") && some([]string{"folder", "folders"}):
		return "byhand", ""
	}
	return "", ""
}

// onlySorting says whether nothing is spoken of but putting the folder in
// order. "Order confirmation shoes" is a file somebody looks for.
func onlySorting(ws []string) bool {
	verb, thing := false, false
	for i, w := range ws {
		known := func(list []string) bool { return slices.ContainsFunc(list, func(l string) bool { return near(w, l) }) }
		switch {
		case i == 0 && w != "order" && slices.Contains(sorts, w):
			verb = true
		case slices.Contains([]string{"short", "older", "sport", "clear", "border"}, w):
			return false // words of their own, a letter away
		case near(w, "order"):
		case known(sorts):
			verb = true
		case known(things):
			thing = true
		case w == "file" || w == "files" || slices.Contains(kinds, w):
			thing = true
		case slices.Contains(fillers, w):
		default:
			return false
		}
	}
	return verb || thing // "is it in order?" speaks of neither
}

// short is how some words are written in a hurry.
var short = map[string]string{"u": "you", "ur": "your", "r": "are", "pls": "please", "plz": "please", "wat": "what", "wot": "what"}

// plainWords are the words of a sentence without what stands around them.
func plainWords(s string) []string {
	var out []string
	for _, w := range strings.Fields(strings.ToLower(strings.ReplaceAll(s, "’", "'"))) {
		if w = strings.Trim(w, ",.!?;:'\"…"); w != "" {
			if long, ok := short[w]; ok {
				w = long
			}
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
		if n == 1 {
			return "1 byte"
		}
		return fmt.Sprintf("%d bytes", n)
	case n < 1000*1000:
		return fmt.Sprintf("%d KB", (n+500)/1000)
	case n < 1000*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/1e9)
}
