// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/agent"
	"github.com/quilzo/quilzo/internal/agentmodel"
	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/buildchat"
	"github.com/quilzo/quilzo/internal/dataclass"
	"github.com/quilzo/quilzo/internal/house"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/section"
	"github.com/quilzo/quilzo/internal/untrusted"
)

// A turn answered with tools.
//
// The model works in one conversation until what was asked for is done: it
// reads, changes the copy, is told at once what the checks found, uses the
// page as a visitor would, looks things up, and hears what the person adds
// meanwhile. The tools are buildchat's; what each may do is decided here,
// by the same code the single answer goes through (take, try, finish), so
// neither way reaches further than the other.
//
// It ends: a model is asked at most buildchat.MaxCalls times, a turn has a
// clock, and a gateway's budget is a gateway's budget. One that ends early,
// by the person's hand or by a limit, does not throw the work away. What
// was changed by then is held for the person to look at.

// toolTurn is a turn being answered with tools.
type toolTurn struct {
	r *turnRun
	// turn is the turn's own context, and ctx the one a model is asked
	// under, which accepts what has been read by then.
	turn, ctx context.Context
	req       assist.ChatRequest
	has       buildchat.Has
	out       *errand
	// misses are the edits that could not be made and have not been put
	// right on the same page since.
	misses []buildchat.Miss
	// same counts calls that were made before, word for word, and circles
	// the rounds in a row in which nothing else was called.
	same    map[string]int
	circles int
	// away is what tools brought back and is not sent any more, by the name
	// it is read again by (buildchat.Shorten).
	away map[string]string
	// proved says the copy was used as its visitors will since it was last
	// changed.
	proved bool
	// ended says a tool ended the turn: a plan was sent.
	ended bool
}

const (
	// maxTogether is how many tools one answer may call.
	maxTogether = 16
	// maxShown bounds what one page or skill is shown as.
	maxShown = 60 << 10
	// maxSame is how often one call may be made word for word, with nothing
	// changed between.
	maxSame = 3
	// maxCircles is how many rounds in a row a model may ask only for what
	// it was refused for asking before.
	maxCircles = 2
	// maxAgain is how often in a turn a model is asked again for an answer
	// that was empty or cut off.
	maxAgain = 2
)

// loop answers the turn with tools. took is false when this model takes
// none, and nothing has been done.
func (r *turnRun) loop(ctx context.Context) (took bool, err error) {
	if !assist.Converses(r.m) {
		return false, nil
	}
	s := r.s.Assist
	l := &toolTurn{r: r, turn: ctx, ctx: ctx, same: map[string]int{}, away: map[string]string{}}
	l.has = buildchat.Has{Mode: r.t.Mode, Try: s.Try != nil, See: s.See != nil && takesPictures(r.m) && (s.Sees == nil || s.Sees()),
		Abilities: r.facts.Abilities, Skills: len(r.facts.Skills) > 0, Install: r.facts.MayInstall, Connect: len(r.facts.Services) > 0}
	l.req.Tools = buildchat.Tools(l.has)
	l.req.ToolChoice = "auto"
	ask := buildchat.Ask{Facts: r.facts, Pages: r.mine, Talk: r.talk, Turn: &r.t, Opened: r.named(), Tools: true}
	l.req.Messages = []assist.ChatMessage{inTalk("system", buildchat.ToolPrompt(section.Kinds())), inTalk("user", ask.Request())}
	r.tools = l
	defer l.close()

	r.step("Thinking")
	mends, again, most := 0, 0, buildchat.MaxCalls
	// undo goes back to what there was before another model was asked, and
	// had is how much was wrong with that.
	var undo func()
	had := 0
	for calls := 1; ; calls++ {
		last := calls == most || l.circles >= maxCircles
		if last {
			l.req.ToolChoice = "none"
			l.hear("This is the last thing you can say in this turn, and no tool can be called any more. Tell the person what is done and what is left.")
			why := "one request is worked on for so long and no longer. Ask me to carry on, and I go on from here"
			if l.circles >= maxCircles {
				why = "I kept trying the same thing, and it kept coming to nothing. Say it in other words, or ask for one part of it"
			}
			r.refused = append(r.refused, "whatever is left of it: "+why)
		}
		reply, err := l.asked()
		if err != nil {
			if calls == 1 && assist.Unfit(err) {
				r.tools = nil
				return false, nil
			}
			if undo != nil && l.turn.Err() == nil {
				// The first model had finished: what it made stands.
				undo()
				r.noHelp(err)
				return true, l.finish()
			}
			return true, err
		}
		said := buildchat.Spoken(reply.Message.Text())
		among := false
		if len(reply.Message.ToolCalls) == 0 {
			if spoken, alone := buildchat.SpokenCalls(l.req.Tools, reply.Message.Text()); alone && spoken != nil {
				reply.Message.ToolCalls, reply.Message.Content, said = spoken, nil, ""
			} else {
				among = spoken != nil
			}
		}
		if len(reply.Message.ToolCalls) == 0 || last {
			if said != "" {
				l.req.Messages = append(l.req.Messages, inTalk("assistant", said))
			}
			if last {
				still, err := l.still()
				if err != nil {
					return true, err
				}
				if r.t.Say = said; undo != nil && len(still) > had {
					undo()
				}
				return true, l.finish()
			}
			if l.heard() {
				continue
			}
			if ask := noAnswer(reply, said, among); ask != "" && again < maxAgain {
				again++
				l.hear(ask)
				continue
			}
			// The model says it is done. Whether it is, is not its to say.
			still, err := l.still()
			if err != nil {
				return true, err
			}
			r.t.Say, r.t.Mended = said, mends > 0 && len(still) == 0
			if len(still) > 0 && mends < buildchat.MaxMends {
				keep, misses := *r, slices.Clone(l.misses)
				if mends++; mends == buildchat.MaxMends && r.help() {
					most, had = min(most, calls+buildchat.MaxHelp), len(still)
					undo = func() { r.back(keep); l.misses = misses }
				}
				r.step("Putting right what the check found")
				l.hear("Not finished yet. This is still wrong:\n" + whatFound(still) +
					"Put it right. If it cannot be, say to the person plainly what is left.")
				continue
			}
			if undo != nil && len(still) > had {
				undo()
			}
			return true, l.finish()
		}

		// What is past the most is not kept in the conversation either: some
		// thousands of calls are more messages than a model is sent.
		more := len(reply.Message.ToolCalls) - maxTogether
		if more > 0 {
			reply.Message.ToolCalls = reply.Message.ToolCalls[:maxTogether]
		}
		msg := reply.Message
		msg.Role = "assistant"
		msg.ToolCalls = tidy(msg.ToolCalls, calls, l.req.Messages)
		l.req.Messages = append(l.req.Messages, msg)
		if said != "" {
			r.t.Say = said
		}
		var pictures []assist.ChatMessage
		l.circles++
		for i, tc := range reply.Message.ToolCalls {
			answer, picture := "Not done: the turn had ended.", []byte(nil)
			if !l.ended {
				if answer, picture, err = l.do(tc.Function); err != nil {
					return true, err
				}
			}
			if more > 0 && i == maxTogether-1 {
				answer += fmt.Sprintf("\nNot done: the %d calls after this one. That is too much at once, so ask for them again.", more)
			}
			l.req.Messages = append(l.req.Messages, assist.ChatMessage{Role: "tool", ToolCallID: msg.ToolCalls[i].ID, Content: asText(answer)})
			if picture != nil {
				pictures = append(pictures, assist.ChatMessage{Role: "user", Content: append(asText("The picture you asked for:"), asPart(picture))})
			}
		}
		if l.ended {
			return true, l.finish()
		}
		// After every answer a tool gave, since what a tool brought back
		// comes before anything else is said.
		l.req.Messages = append(l.req.Messages, pictures...)
		l.heard()
		l.req.Messages = buildchat.Shorten(l.req.Messages, l.away)
	}
}

// noAnswer is what a model is told whose turn ended with nothing in it, in
// the middle of a sentence, or with a call written out among its words; ""
// when it answered.
func noAnswer(reply assist.ChatReply, said string, among bool) string {
	switch {
	case among:
		return "You wrote out a call to a tool among your words, so it was not made. If you meant it, call the tool itself. If it is only something you read on a page, leave it out and answer the person."
	case said == "":
		return "You sent nothing. Go on with your tools, or, if it is done, tell the person so in words."
	case reply.Finish == "length":
		return "That was cut off before its end, so the person has not seen it. Say it in one to three short sentences. Changes are made with tools, not in words."
	}
	return ""
}

func inTalk(role, s string) assist.ChatMessage {
	return assist.ChatMessage{Role: role, Content: asText(s)}
}

func asText(s string) []assist.Part { return []assist.Part{{Type: "text", Text: s}} }

func asPart(picture []byte) assist.Part {
	return assist.Part{Type: "image_url", ImageURL: &assist.ImageURL{
		URL: "data:" + http.DetectContentType(picture) + ";base64," + base64.StdEncoding.EncodeToString(picture)}}
}

func takesPictures(m assist.Model) bool {
	p, ok := m.(interface{ TakesPictures() bool })
	return ok && p.TakesPictures()
}

// tidy is the calls as they are sent back in the conversation: every one
// with an id no other call in it has, and with a name and arguments a server
// can read. Some models number each answer's calls from nought, and a server
// that finds an id twice refuses the whole conversation, for good. One whose
// arguments were cut off is sent back empty, and its answer says what was
// wrong.
func tidy(in []assist.ToolCall, round int, before []assist.ChatMessage) []assist.ToolCall {
	out, has := slices.Clone(in), map[string]bool{"": true}
	for _, m := range before {
		for _, c := range m.ToolCalls {
			has[c.ID] = true
		}
	}
	for i := range out {
		c := &out[i]
		c.Type, c.Function.Name = "function", buildchat.CallName(c.Function.Name)
		if has[c.ID] {
			c.ID = fmt.Sprintf("call_%d_%d", round, i+1)
		}
		has[c.ID] = true
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(c.Function.Arguments), &obj) != nil || obj == nil {
			c.Function.Arguments = "{}"
		}
	}
	return out
}

// hear tells the model something, as this program.
func (l *toolTurn) hear(s string) { l.req.Messages = append(l.req.Messages, inTalk("user", s)) }

// heard gives the model what the person has added since, and reports
// whether there was any.
func (l *toolTurn) heard() bool {
	added := l.r.unread
	l.r.unread = nil
	for _, a := range added {
		l.req.Messages = append(l.req.Messages, inTalk("user", "The person adds:\n"+a))
	}
	return len(added) > 0
}

// asked asks the model for its next move. A busy server is asked again, one
// that does not answer in its time once more, and one that will not take a
// picture or this much of a conversation is sent less, once each.
func (l *toolTurn) asked() (assist.ChatReply, error) {
	r := l.r
	limit := r.s.Assist.Timeout
	if limit <= 0 {
		limit = AssistTimeout
	}
	less, late, doing := false, false, r.doing
	for try := 0; ; try++ {
		ctx, cancel := context.WithTimeout(l.ctx, limit)
		reply, cost, err := assist.Conversed(ctx, r.m, l.req)
		cancel()
		l.out.spend(reply.Usage, cost)
		r.t.TokensIn += reply.Usage.In
		r.t.TokensOut += reply.Usage.Out
		r.cost += cost
		if err == nil {
			r.t.Asks++
			r.t.Model = reply.Model
			// What the person added is taken with the next step.
			r.step(doing)
			return reply, nil
		}
		if cerr := l.ctx.Err(); cerr != nil {
			return reply, cerr
		}
		switch {
		case l.req.Images() > 0 && !less && (assist.Unfit(err) || !assist.Passing(err)):
			less, l.has.See = true, false
			l.req.Messages = buildchat.NoPictures(l.req.Messages)
			l.req.Tools = buildchat.Tools(l.has)
		case assist.Unfit(err) && !less && len(l.req.Messages) > 4:
			short := buildchat.ShortenTo(l.req.Messages, l.away, l.req.TextLen()/2)
			if less = true; (assist.ChatRequest{Messages: short}).TextLen() >= l.req.TextLen() {
				return reply, err
			}
			l.req.Messages = short
		case errors.Is(err, context.DeadlineExceeded) && !late:
			late = true
			r.step("The model did not answer. Asking once more")
		case assist.Passing(err) && try < len(assist.Waits):
			if r.s.Desk == nil {
				r.step("The model is busy. Asking again")
			} else if isAway(err) && try > 1 {
				// Nobody is there, and the person who waits can look why.
				return reply, err
			} else {
				r.step("It has too much to do, or has some trouble. Asking again in a while")
			}
			select {
			case <-time.After(assist.Waits[try]):
			case <-l.ctx.Done():
				return reply, l.ctx.Err()
			}
			r.step(doing) // It is asked again now, and may be long at it.
		default:
			return reply, err
		}
	}
}

// do does what a tool was called for, and answers with what the model is
// told. An error ends the turn.
func (l *toolTurn) do(call assist.FunctionCall) (string, []byte, error) {
	r := l.r
	if err := l.turn.Err(); err != nil {
		return "", nil, err
	}
	// The same thing asked for again, with nothing changed since, comes to
	// the same: told twice, and refused after, so that a model that goes
	// round in circles does not do it at the person's expense. One that was
	// wrong is counted too: it is wrong each time.
	call.Name = buildchat.CallName(call.Name)
	key := call.Name + "\x00" + call.Arguments
	if l.same[key]++; l.same[key] > maxSame {
		return "Not done: you have asked for exactly this before, and nothing has changed since. It will not come out differently. Do it another way, or finish and say what could not be done.", nil, nil
	}
	l.circles = 0
	call = l.meantSkill(call)
	c, err := buildchat.ReadCall(l.req.Tools, call.Name, call.Arguments)
	if err != nil {
		return "Not done: " + err.Error(), nil, nil
	}
	a := c.Answer
	left := ""
	if a != nil && len(a.Left) > 0 {
		left = "\nNot read, and so not done: " + strings.Join(a.Left, "; ") + "."
	}
	switch call.Name {
	case buildchat.ToolRead:
		return l.read(a.Read) + left, nil, nil
	case buildchat.ToolFind:
		r.step("Looking for “" + plaintext.Clip(c.Words, 60, "…") + "”")
		found, more := buildchat.Find(r.next, c.Words)
		if len(found) == 0 {
			return "Those words are on no page.", nil, nil
		}
		if more > 0 {
			found = append(found, fmt.Sprintf("and %d more places", more))
		}
		return untrusted.Fence("the site", strings.Join(found, "\n"), untrusted.NewMark()), nil, nil
	case buildchat.ToolTry:
		return l.tryPage(c)
	case buildchat.ToolSee:
		return l.see(c)
	case buildchat.ToolUse:
		if len(a.Use) == 0 {
			return "Not done: say what to do." + left, nil, nil
		}
		said, err := l.use(a.Use[0])
		return said, nil, err
	case buildchat.ToolSkill:
		r.step("Reading the skill " + plaintext.Clip(a.Skill, 80, "…"))
		return r.skill(strings.Trim(a.Skill, "/ ")).Words(), nil, nil
	case buildchat.ToolSteps:
		r.t.Steps = c.Steps
		if i := slices.IndexFunc(c.Steps, func(x buildchat.Step) bool { return x.State == buildchat.StepDoing }); i >= 0 {
			r.step(c.Steps[i].What)
		} else {
			r.step(r.doing)
		}
		return "The person sees it.", nil, nil
	case buildchat.ToolPlan:
		if len(a.Plan) == 0 {
			return "Not done: the plan is empty." + left, nil, nil
		}
		if r.changed() {
			return "Not done: you have changed something already, so finish that.", nil, nil
		}
		r.t.Plan, l.ended = a.Plan, true
		if a.Say != "" {
			r.t.Say = a.Say
		}
		return "The person sees it.", nil, nil
	case buildchat.ToolConnect:
		was := len(r.refused)
		r.wants(a.Connect)
		if no := r.refused[was:]; len(no) > 0 {
			left += "\nNot done: " + strings.Join(no, "; ") + "."
		}
		if len(r.t.Connect) == 0 {
			return "Nothing is left to connect." + left, nil, nil
		}
		return "The person gets a button for it when you finish. Finish by saying what it is for." + left, nil, nil
	case buildchat.ToolKeep:
		if a.Keep == nil {
			return "Not done." + left, nil, nil
		}
		r.t.Keep = a.Keep
		return "The person reads it when you finish, and turns it on.", nil, nil
	case buildchat.ToolRule:
		if a.Rule == nil {
			return "Not done." + left, nil, nil
		}
		if err := r.s.ruleKnown(r.p, a.Rule.Rule, house.Rule{}); err != nil {
			return "Not done: " + err.Error() + ".", nil, nil
		}
		r.t.Rule = a.Rule
		return "The person reads it when you finish, and keeps it.", nil, nil
	}
	said, err := l.change(call.Name, a)
	return said + left, nil, err
}

// read shows pages as they are in the copy.
func (l *toolTurn) read(names []string) string {
	if len(names) == 0 {
		return "Not done: name a page."
	}
	l.r.step("Reading " + nameList(names))
	var b strings.Builder
	for _, n := range names {
		n = strings.Trim(n, "/ ")
		if was, ok := l.away[n]; ok {
			b.WriteString(was + "\n")
			continue
		}
		body, ok := l.r.next[n]
		if !ok {
			b.WriteString("There is no page " + quoted(n) + ".\n")
			continue
		}
		j, err := json.Marshal(body)
		if err != nil {
			continue
		}
		b.WriteString(untrusted.Fence("page "+n, plaintext.Clip(string(j), maxShown, "… [the rest is not shown; ask with find for a part of it]"), untrusted.NewMark()))
	}
	return b.String()
}

func quoted(s string) string {
	return "“" + plaintext.Clip(strings.Join(strings.Fields(s), " "), 80, "…") + "”"
}

func nameList(names []string) string {
	if len(names) > 3 {
		return fmt.Sprintf("%s and %d more pages", strings.Join(names[:2], ", "), len(names)-2)
	}
	return plaintext.Clip(strings.Join(names, ", "), 120, "…")
}

// changed reports whether the turn has changed anything so far.
func (r *turnRun) changed() bool {
	return len(buildchat.Diff(r.mine, r.next)) > 0 || !r.look.Empty() || len(r.menus) > 0 || len(r.pkg) > 0
}

// change makes a change to the copy, tries the site with it, and answers
// with what became of it.
func (l *toolTurn) change(name string, a *buildchat.Answer) (string, error) {
	r := l.r
	r.step(changing(name, a))
	// What nothing came of is as it was, so that one look nobody can read
	// or one menu entry that goes nowhere is said once and not for ever.
	look, menus, pkg, refused := r.look, r.menus, r.pkg, len(r.refused)
	next, tried, was := r.next, r.tried, r.t
	r.wrong, r.made, r.on, r.count = nil, nil, nil, 0
	l.proved = false
	r.take(a)
	var said []string
	if fresh := r.menus[len(menus):]; len(fresh) > 0 {
		pages, _ := r.whole()
		kept, left := r.fitting(menus, fresh, pages)
		r.menus = kept
		for _, w := range left {
			said = append(said, "Not done: "+w)
		}
	}
	trouble, err := r.try(l.turn)
	if err != nil {
		// Not tried, so not made: what was tried before it stands.
		r.look, r.menus, r.pkg, r.next, r.tried = look, menus, pkg, next, tried
		r.t.Look, r.t.Menus, r.t.Offer = was.Look, was.Menus, was.Offer
		return "", err
	}
	if name == buildchat.ToolLook && !a.Look.Empty() && r.t.Look == nil {
		r.look, r.t.Look = look, was.Look
	}
	if name == buildchat.ToolPackage && len(r.pkg) > 0 && r.t.Offer != nil && r.t.Offer.Invalid != "" {
		r.pkg, r.t.Offer = pkg, was.Offer
	}
	if len(r.menus) != len(menus) || r.look != look || !bytes.Equal(r.pkg, pkg) || !reflect.DeepEqual(r.next, next) {
		clear(l.same)
	}

	l.misses = slices.DeleteFunc(l.misses, func(m buildchat.Miss) bool { return r.on[m.Page] })
	l.misses = append(l.misses, r.wrong...)
	if len(a.Edits) > 0 {
		said = append(said, fmt.Sprintf("%d of %d made.", r.count, len(a.Edits)))
	}
	for _, w := range r.refused[refused:] {
		said = append(said, "Not allowed, and not done: "+w)
	}
	var found []string
	for _, w := range trouble {
		found = append(found, "Wrong: "+w)
	}
	for _, f := range r.tried.Found {
		if !f.Fix {
			found = append(found, "For the person to know: "+f.Page+": "+f.Detail)
		}
	}
	if len(found) > 0 {
		said = append(said, "Trying it found this. Put right each line that begins with Wrong.\n"+whatFound(found))
	}
	switch name {
	case buildchat.ToolMenus:
		if r.t.Menus != nil {
			if set, err := buildchat.MenusFrom(r.t.Menus.After); err == nil {
				pages, _ := r.whole()
				said = append(said, "The menus are now:\n"+untrusted.Fence("the menus", buildchat.MenuLines(set, pages), untrusted.NewMark()))
			}
		}
	case buildchat.ToolPackage:
		if len(r.pkg) > 0 && len(trouble) == 0 {
			said = append(said, "The person reads what it does when you finish, and adds it. Until then it is not on the site, so its pages and forms cannot be tried.")
		}
	}
	if len(trouble) == 0 && len(r.wrong) == 0 {
		said = append(said, "Nothing else is wrong with the site.")
	}
	return strings.Join(said, "\n"), nil
}

// whatFound is what the checks found, for the model. It quotes the pages, so
// it is data as they are, and never in the person's voice.
func whatFound(found []string) string {
	return untrusted.Fence("what the check found", strings.Join(found, "\n"), untrusted.NewMark())
}

// changing is what a change is doing, for the person.
func changing(name string, a *buildchat.Answer) string {
	switch name {
	case buildchat.ToolLook:
		return "Changing the look"
	case buildchat.ToolMenus:
		return "Changing the menu"
	case buildchat.ToolPackage:
		return "Putting together something new for the site"
	}
	var pages []string
	for _, e := range a.Edits {
		if !slices.Contains(pages, e.Page) {
			pages = append(pages, e.Page)
		}
	}
	return "Changing " + nameList(pages)
}

// fitting is the changes to the menus that fit, each tried after the ones
// before it, and what was wrong with the others.
func (r *turnRun) fitting(had, fresh []buildchat.MenuEdit, pages map[string]any) (kept []buildchat.MenuEdit, left []string) {
	kept = slices.Clone(had)
	if r.s.Structure == nil || r.s.Structure.Menus == nil {
		return append(kept, fresh...), nil
	}
	set, err := r.s.Structure.Menus()
	if err != nil {
		return append(kept, fresh...), nil
	}
	_, _, before := buildchat.ApplyMenus(set, kept, pages)
	for _, e := range fresh {
		_, _, after := buildchat.ApplyMenus(set, append(slices.Clone(kept), e), pages)
		if len(after) > len(before) {
			left = append(left, after[len(after)-1])
			continue
		}
		kept = append(kept, e)
	}
	return kept, left
}

// still is what is wrong with the copy as it stands, once it has been used
// as its visitors will.
func (l *toolTurn) still() ([]string, error) {
	var out []string
	for _, m := range l.misses {
		out = append(out, m.String())
	}
	if l.proved {
		return append(out, l.r.tried.toFix()...), nil
	}
	found, err := l.r.prove(l.turn)
	l.proved = err == nil
	return append(out, found...), err
}

// tryPage uses a page of the copy as a visitor would.
func (l *toolTurn) tryPage(c *buildchat.Call) (string, []byte, error) {
	r := l.r
	if _, ok := r.next[c.Page]; !ok {
		return "Not done: there is no page " + quoted(c.Page) + ".", nil, nil
	}
	r.step("Trying " + c.Page + " as a visitor would")
	pages, _ := r.whole()
	saw, err := r.s.Assist.Try(pages, c.Page, c.Do, r.p.actor(), r.t.Model)
	if err != nil {
		return "It could not be tried: " + plaintext.Clip(err.Error(), 600, "…"), nil, nil
	}
	if !slices.Contains(r.t.Tried, c.Page) {
		r.t.Tried = append(r.t.Tried, c.Page)
	}
	return untrusted.Fence("the page", plaintext.Clip(saw, maxShown, "…"), untrusted.NewMark()), nil, nil
}

// see takes a picture of a page of the copy.
func (l *toolTurn) see(c *buildchat.Call) (string, []byte, error) {
	r := l.r
	if _, ok := r.next[c.Page]; !ok {
		return "Not done: there is no page " + quoted(c.Page) + ".", nil, nil
	}
	r.step("Looking at " + c.Page)
	pages, _ := r.whole()
	picture, err := r.s.Assist.See(l.turn, pages, c.Page, c.Width == "phone", c.Part)
	if cerr := l.turn.Err(); cerr != nil {
		return "", nil, cerr
	}
	if err != nil {
		return "No picture could be taken: " + plaintext.Clip(err.Error(), 600, "…"), nil, nil
	}
	said := "The picture follows."
	if picture.Parts > 1 {
		said = fmt.Sprintf("The picture follows: part %d of %d of the page, from the top.", picture.Part, picture.Parts)
	}
	return said, picture.Image, nil
}

// meantSkill is a call to use a skill, or a file of one, as the call that
// opens it. A small model takes the two for one thing.
func (l *toolTurn) meantSkill(call assist.FunctionCall) assist.FunctionCall {
	var u buildchat.Use
	if call.Name != buildchat.ToolUse || json.Unmarshal([]byte(call.Arguments), &u) != nil {
		return call
	}
	do := strings.Trim(u.Do, "/ ")
	if !slices.ContainsFunc(l.r.facts.Skills, func(s buildchat.SkillLine) bool {
		return do == s.Name || strings.HasPrefix(do, s.Name+"/")
	}) {
		return call
	}
	args, err := json.Marshal(map[string]string{"skill": do})
	if err != nil {
		return call
	}
	return assist.FunctionCall{Name: buildchat.ToolSkill, Arguments: string(args)}
}

// use has something looked up or done.
func (l *toolTurn) use(u buildchat.Use) (string, error) {
	r := l.r
	if r.s.Assist.Work == nil || !slices.ContainsFunc(r.facts.Abilities, func(a buildchat.Ability) bool { return a.Do == u.Do }) {
		return "Not done: " + quoted(u.Do) + " is not one of the abilities in the request.", nil
	}
	if why := r.s.ended(r.p); why != "" {
		return "Not done: " + why + ".", nil
	}
	if l.out == nil {
		l.out = newErrand(l.turn, r, assist.Usage{In: r.t.TokensIn, Out: r.t.TokensOut}, r.cost)
	}
	seen, floor, why := l.out.do(u)
	if err := l.turn.Err(); err != nil {
		return "", err
	}
	if floor != "" {
		l.ctx = dataclass.WithFloor(l.turn, dataclass.Fixed(floor))
	}
	said := ""
	if len(seen) > 0 {
		said = strings.TrimSpace(agentmodel.Observed(seen, untrusted.NewMark(), func(int) int { return buildchat.MaxOneSeen }))
		r.read = append(r.read, said)
	}
	if why != "" {
		said += "\nNothing more can be looked up or done in this turn: " + why
	}
	if said = strings.TrimSpace(said); said == "" {
		said = "Nothing came back."
	}
	// It may have changed what an earlier look would show, but not what was
	// asked for here before.
	maps.DeleteFunc(l.same, func(call string, _ int) bool { return !strings.HasPrefix(call, buildchat.ToolUse+"\x00") })
	return said, nil
}

// close ends what was being looked up, and keeps what is known of it.
func (l *toolTurn) close() {
	if l.out == nil {
		return
	}
	w := l.out.end()
	l.out = nil
	r := l.r
	r.t.Run, r.t.Waits = w.Run, nil
	r.t.Did, r.t.Class, r.private = w.Did, dataclass.Max(r.t.Class, w.Class), w.Private
}

// finish ends the turn as the model left it.
func (l *toolTurn) finish() error {
	r := l.r
	l.close()
	r.refused = uniq(r.refused)
	r.missed = nil
	for _, m := range l.misses {
		r.missed = append(r.missed, m.String())
	}
	if r.changed() {
		if r.t.Say == "" {
			r.t.Say = "It is done. Look at it beside this, and tell me what to change."
		}
		return r.finish(l.turn)
	}
	r.t.LeftOut = append(slices.Clone(r.refused), r.missed...)
	r.answered()
	return nil
}

func uniq(in []string) []string {
	var out []string
	for _, s := range in {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// keepPart holds what was changed before a turn ended early, for the person
// to look at, and reports whether there was any.
func (r *turnRun) keepPart(ctx context.Context, err error) bool {
	if r.tools == nil || !r.changed() {
		return false
	}
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled):
		r.partly = "you stopped it before it was done"
	case errors.Is(err, context.DeadlineExceeded):
		r.partly = "it ran out of time before it was done"
	default:
		r.partly = "it ended before it was done: " + plaintext.Clip(strings.TrimSuffix(err.Error(), "."), 600, "…")
	}
	r.t.Say = "This is as far as I came."
	l := r.tools
	l.turn = context.WithoutCancel(ctx)
	return l.finish() == nil
}

// errand is the run a turn's look-ups are done by, while the turn goes on:
// started by the first of them, and given the next when there is one. The
// run is the runner's (Assist.Work), which asks what to do next; this is
// what it asks.
type errand struct {
	next chan buildchat.Use
	back chan cameBack
	done chan struct{}
	w    Worked
	err  error
	had  int
	over bool

	mu   sync.Mutex
	used assist.Usage
	cost int64
}

type cameBack struct {
	seen  []agent.Observation
	floor dataclass.Class
}

func newErrand(ctx context.Context, r *turnRun, used assist.Usage, cost int64) *errand {
	e := &errand{next: make(chan buildchat.Use), back: make(chan cameBack), done: make(chan struct{}), used: used, cost: cost}
	w := Work{By: r.p.actor(), Talk: r.talk.ID, Turn: r.t.N, Asked: r.t.Asked, Given: r.given,
		Reads: r.t.Mode != buildchat.Change, Model: r.m, Doing: r.step, Waits: r.waits,
		Spent: func() (assist.Usage, int64) {
			e.mu.Lock()
			defer e.mu.Unlock()
			u, c := e.used, e.cost
			e.used, e.cost = assist.Usage{}, 0
			return u, c
		},
		Next: func(ctx context.Context, seen []agent.Observation) (buildchat.Use, bool, error) {
			select {
			case e.back <- cameBack{slices.Clone(seen), dataclass.Floor(ctx)}:
			case <-ctx.Done():
				return buildchat.Use{}, false, ctx.Err()
			}
			select {
			case u, more := <-e.next:
				return u, more, nil
			case <-ctx.Done():
				return buildchat.Use{}, false, ctx.Err()
			}
		}}
	go func() {
		defer close(e.done)
		e.w, e.err = r.s.Assist.Work(ctx, w)
	}()
	// The first thing it asks is what to do.
	select {
	case <-e.back:
	case <-e.done:
		e.over = true
	}
	return e
}

// spend adds what asking the model used to the run's.
func (e *errand) spend(u assist.Usage, cost int64) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.used.In, e.used.Out, e.cost = e.used.In+u.In, e.used.Out+u.Out, e.cost+cost
}

// do does one thing, and answers with what came back and the class of what
// has been read by then, or why the run is over.
func (e *errand) do(u buildchat.Use) (seen []agent.Observation, floor dataclass.Class, why string) {
	if !e.over {
		select {
		case e.next <- u:
			// The run answers or ends; the turn's own end ends it too.
			select {
			case b := <-e.back:
				seen, floor = b.seen[min(e.had, len(b.seen)):], b.floor
				e.had = len(b.seen)
				return seen, floor, ""
			case <-e.done:
			}
		case <-e.done:
		}
		e.over = true
	}
	why = e.w.Stopped
	if why == "" && e.err != nil {
		why = e.err.Error()
	}
	if why == "" {
		why = "it has ended"
	}
	return nil, e.w.Class, plaintext.Clip(why, 400, "…")
}

func (e *errand) end() Worked {
	if !e.over {
		close(e.next)
		e.over = true
	}
	<-e.done
	return e.w
}
