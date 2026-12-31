// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/mailaddr"
	"github.com/quilzo/quilzo/internal/register"
)

// Who goes by a name, and what is kept about a person in words: for the
// admin's screen and for the page they are handed (personcmd.go).

// storeTitles is each store in the words of whoever runs the site.
var storeTitles = map[string]string{
	"forms": "Sent through a form", "conversations": "Conversations", "bookings": "Bookings", "reviews": "Reviews",
	"newsletter": "Newsletter", "meetings": "Meetings", "memberdata": "Kept in your app", "members": "Account on the site",
	"register": "Security records",
}

// folded is text as it is compared when somebody looks for a name: lower
// case, and without the marks somebody typing it may leave out.
func folded(s string) string {
	var b strings.Builder
	for _, r := range s {
		if spelled, ok := asciifold.Spell(r); ok {
			b.WriteString(spelled)
			continue
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// digitsOf is a telephone number without what people put between its digits.
func digitsOf(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
}

// namedBy is a test for text that holds every word typed, or the telephone
// number: a number is compared by its last nine digits, since the front is
// written with a zero, with the country, or not at all.
func namedBy(typed string) (func(string) bool, error) {
	words := strings.Fields(folded(typed))
	if utf8.RuneCountInString(strings.Join(words, "")) < 2 {
		return nil, errMisused{errors.New("type at least two letters of the name")}
	}
	if d := digitsOf(typed); len(d) >= 5 && !strings.ContainsFunc(typed, unicode.IsLetter) {
		d = strings.TrimLeft(d[max(0, len(d)-9):], "0")
		return func(s string) bool { return strings.Contains(digitsOf(s), d) }, nil
	}
	return func(s string) bool {
		if s == "" {
			return false
		}
		s = folded(s)
		for _, w := range words {
			if !strings.Contains(s, w) {
				return false
			}
		}
		return true
	}, nil
}

// personNamed is somebody a name found: their address, the names it goes
// with, and in how many things it was seen.
type personNamed struct {
	Address string   `json:"address"`
	Names   []string `json:"names"`
	Things  int      `json:"things"`
}

// maxNamed is how many people one name lists: more is a name too short to
// tell anybody by.
const maxNamed = 50

// personNamedBy is everybody a name or a telephone number finds, by their
// addresses, and what goes by it and has none. It looks where a name is
// kept: forms, conversations, bookings, the newsletter, accounts and the
// subject map.
func personNamedBy(root, typed string) (people []personNamed, nameless []personHeld, err error) {
	is, err := namedBy(typed)
	if err != nil {
		return nil, nil, err
	}
	at := map[string]*personNamed{}
	saw := func(addr, name string) {
		n := at[addr]
		if n == nil {
			n = &personNamed{Address: addr, Names: []string{}}
			at[addr] = n
		}
		n.Things++
		if name = clip(onOneLine(name), 80); name != "" && !slices.Contains(n.Names, name) && len(n.Names) < 3 {
			n.Names = append(n.Names, name)
		}
	}

	set, err := loadForms(root)
	if err != nil {
		return nil, nil, err
	}
	subs, err := eachSubmission(root)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range subs {
		hit, name, addr := false, "", ""
		for _, k := range slices.Sorted(maps.Keys(s.Values)) {
			v := s.Values[k]
			if a, ok := mailaddr.Normal(v); ok && addr == "" {
				addr = a
			}
			if is(v) {
				hit = true
				if name == "" && !strings.Contains(v, "@") {
					name = nameIn(v)
				}
			}
		}
		if f, ok := set.Get(s.Form); ok {
			if a, ok := mailaddr.Normal(f.From(s)); ok {
				addr = a
			}
			if n := f.Who(s); n != "" {
				name = nameIn(n)
			}
		}
		switch {
		case !hit:
		case addr != "":
			saw(addr, name)
		default:
			nameless = append(nameless, personHeld{Store: "forms", What: "something sent through the form " + s.Form, Ref: s.Form + "/" + s.ID,
				At: time.Unix(s.At, 0).UTC()})
		}
	}

	talks, err := handoffStore(root).List()
	if err != nil {
		return nil, nil, err
	}
	for _, c := range talks {
		if !talkNames(c, is) {
			continue
		}
		addr := ""
		talkNames(c, func(s string) bool { addr = mailIn(s); return addr != "" })
		if addr != "" {
			saw(addr, "")
			continue
		}
		nameless = append(nameless, personHeld{Store: "conversations", What: "a conversation where the name was said", Ref: c.Assistant + "/" + c.ID,
			At: c.Opened.UTC()})
	}

	if _, err := os.Stat(bookingsDir(root)); err == nil {
		book, err := openBookings(root)
		if err != nil {
			return nil, nil, err
		}
		all, err := book.AllDetails()
		if err != nil {
			return nil, nil, err
		}
		for _, d := range all {
			if !is(d.Name) && !is(d.Phone) {
				continue
			}
			if a, ok := mailaddr.Normal(d.Email); ok {
				saw(a, d.Name)
				continue
			}
			nameless = append(nameless, personHeld{Store: "bookings", What: "a booking for " + d.Service, Ref: d.ID, At: d.At.UTC()})
		}
	}

	if _, err := os.Stat(newsletterDir(root)); err == nil {
		l, err := openNewsletter(root)
		if err != nil {
			return nil, nil, err
		}
		all, err := l.All()
		if err != nil {
			return nil, nil, err
		}
		for _, s := range all {
			// Somebody who gave no name is found by the front of their
			// address, which is often one.
			if front, _, _ := strings.Cut(s.Email, "@"); is(s.Name) || is(front) {
				saw(s.Email, s.Name)
			}
		}
	}

	r, err := openRegister(root)
	if err != nil {
		return nil, nil, err
	}
	accounts, err := siteAccounts(root)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range accounts {
		if !is(a.name) {
			continue
		}
		if a.subject != "" {
			if who, err := r.Side().Who(a.subject); err == nil {
				if addr, ok := mailaddr.Normal(who.Name); ok {
					saw(addr, a.name)
					continue
				}
			}
		}
		nameless = append(nameless, personHeld{Store: "members", What: "the account of " + onOneLine(a.name), Ref: a.id, At: a.joined})
	}

	for _, n := range at {
		people = append(people, *n)
	}
	sort.Slice(people, func(i, j int) bool {
		if people[i].Things != people[j].Things {
			return people[i].Things > people[j].Things
		}
		return people[i].Address < people[j].Address
	})
	sort.SliceStable(nameless, func(i, j int) bool { return nameless[i].At.After(nameless[j].At) })
	return people, nameless, nil
}

// nameIn is a name out of an answer that may be a whole letter: nothing when
// it is too long to be one.
func nameIn(s string) string {
	if utf8.RuneCountInString(s) > 60 || strings.Contains(s, "\n") {
		return ""
	}
	return s
}

// mailIn is the first address written in a text.
func mailIn(s string) string {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("<>()[],;:\"", r) }) {
		if a, ok := mailaddr.Normal(strings.TrimRight(w, ".!?")); ok {
			return a
		}
	}
	return ""
}

// personNamedFor is personNamedBy for a caller, written down as every look
// is, without the name.
func personNamedFor(root, typed string, caller *Caller) ([]personNamed, []personHeld, error) {
	if err := personCaller(root, caller, auth.ActGrant); err != nil {
		return nil, nil, err
	}
	people, nameless, err := personNamedBy(root, typed)
	if err != nil {
		return nil, nil, err
	}
	return people, nameless, recordE(root, caller.auditRecord("person.find", "/", audit.Success,
		map[string]string{"asked": "by name", "people": strconv.Itoa(len(people))}))
}

func personFindName(root, typed string, caller *Caller) error {
	if strings.Contains(typed, "@") {
		_, err := personAddress(typed)
		return err
	}
	people, nameless, err := personNamedFor(root, typed, caller)
	if err != nil {
		return err
	}
	if people == nil {
		people = []personNamed{}
	}
	if nameless == nil {
		nameless = []personHeld{}
	}
	if w.JSON(map[string]any{"name": typed, "people": people, "without_address": nameless}) {
		return nil
	}
	if len(people) == 0 && len(nameless) == 0 {
		w.Human("  nobody was found by that name; ask them for the address they used\n")
		return nil
	}
	for _, p := range people {
		w.Human("  %s%s%s  %s, %s\n", bold, onOneLine(p.Address), reset, strings.Join(p.Names, ", "), count(p.Things, "thing"))
	}
	for _, h := range nameless {
		w.Human("  %-13s %s %s%s%s, with no address\n", h.Store, h.What, dim, onOneLine(h.Ref), reset)
	}
	if len(people) > 0 {
		w.Human("  %severything about one of them: quilzo person find ADDRESS%s\n", dim, reset)
	}
	return nil
}

// siteAccount is an account on the site, as this file needs it.
type siteAccount struct {
	id, name, subject string
	joined            time.Time
}

func siteAccounts(root string) ([]siteAccount, error) {
	if _, err := os.Stat(membersDir(root)); err != nil {
		return nil, nil
	}
	store, err := openMembers(root)
	if err != nil {
		return nil, err
	}
	all, err := store.List()
	if err != nil && len(all) == 0 {
		return nil, err
	}
	var out []siteAccount
	for _, m := range all {
		out = append(out, siteAccount{m.ID, m.Name, m.Subject, m.Created.UTC()})
	}
	return out, nil
}

// -- in words ----------------------------------------------------------------

// saidFirst is the order of what a thing says, the parts most looked for
// first, and saidLabel what each is called. Anything else goes by its own
// name, after these.
var saidFirst = []string{"name", "email", "phone", "service", "about", "meeting", "title", "start", "day", "stars", "words", "note", "asked",
	"messages", "answers", "posts"}

var saidLabel = map[string]string{
	"email": "Mail address", "phone": "Telephone", "start": "When", "note": "Their note", "booked": "Booked on", "sent_from": "Sent from",
	"answered": "You answered", "notes": "Your notes", "made_through": "Booked through", "agreed_to": "Said yes to", "how": "Joined by",
	"asked": "First asked the chatbot", "words": "Their words", "said": "Said", "stars": "Stars out of five", "last_seen": "Last seen",
	"unused_recovery_codes": "Spare codes not used", "signed_in_from": "Signed in from", "is": "Known as", "text": "Text", "by": "By", "at": "At",
	"sessions": "Signed in on now", "base64": "", "sha256": "", "media": "Kind of file", "account": "Account number", "ID": "Number",
}

func saidAs(key string) string {
	if l, ok := saidLabel[key]; ok {
		return l
	}
	return upperFirst(strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(key)))
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if n == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

// fileCopy is a file a thing holds: its name, and what is in it when it was
// small enough to carry.
type fileCopy struct {
	Name string
	Data template.URL
}

// saidIn is what a thing says, a line for each part, and the files with it.
// The values are read as they are written out, so that a store that keeps one
// thing more is shown without a word here.
func saidIn(h personHeld) (says []admin.PersonSaid, files []fileCopy) {
	b, err := json.Marshal(h.Values)
	if err != nil {
		return nil, nil
	}
	var v map[string]any
	if json.Unmarshal(b, &v) != nil {
		return nil, nil
	}
	if held, ok := v["files"].([]any); ok {
		for _, one := range held {
			f, _ := one.(map[string]any)
			name, _ := f["name"].(string)
			if name == "" {
				name = "file"
			}
			c := fileCopy{Name: name}
			if data, ok := f["base64"].(string); ok {
				c.Data = template.URL("data:application/octet-stream;base64," + data) // #nosec G203 -- base64 this program made
			}
			files = append(files, c)
		}
		delete(v, "files")
	}
	if data, ok := v["base64"].(string); ok {
		files = append(files, fileCopy{Name: "file", Data: template.URL("data:application/octet-stream;base64," + data)}) // #nosec G203 -- as above
	}
	return saidOf(v), files
}

func saidOf(v map[string]any) (says []admin.PersonSaid) {
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	place := func(k string) int {
		if i := slices.Index(saidFirst, k); i >= 0 {
			return i
		}
		return len(saidFirst)
	}
	sort.Slice(keys, func(i, j int) bool {
		if a, b := place(keys[i]), place(keys[j]); a != b {
			return a < b
		}
		return keys[i] < keys[j]
	})
	for _, k := range keys {
		label := saidAs(k)
		if label == "" {
			continue
		}
		switch x := v[k].(type) {
		case map[string]any:
			// The answers of a form are the thing itself.
			if k == "answers" {
				says = append(says, saidOf(x)...)
				continue
			}
			if t := asSentence(x); t != "" {
				says = append(says, admin.PersonSaid{Label: label, Text: t})
			}
		case []any:
			var plain []string
			for _, one := range x {
				m, ok := one.(map[string]any)
				if !ok {
					plain = append(plain, scalar(one))
					continue
				}
				says = append(says, saidLine(label, m))
			}
			if t := strings.Join(plain, "\n"); t != "" {
				says = append(says, admin.PersonSaid{Label: label, Text: t})
			}
		default:
			if t := scalar(x); t != "" {
				says = append(says, admin.PersonSaid{Label: label, Text: t})
			}
		}
	}
	return says
}

// saidLine is one of several: a message by who said it, anything else as a
// sentence.
func saidLine(label string, m map[string]any) admin.PersonSaid {
	text, ok := m["text"].(string)
	if !ok {
		return admin.PersonSaid{Label: label, Text: asSentence(m)}
	}
	if by := scalar(m["by"]); by == "them" {
		label = "They wrote"
	} else if by != "" {
		label = by + " wrote"
	}
	if at := momentOf(m["at"]); at != "" {
		label += ", " + at
	}
	return admin.PersonSaid{Label: label, Text: text}
}

func asSentence(m map[string]any) string {
	var parts []string
	for _, s := range saidOf(m) {
		parts = append(parts, s.Label+": "+s.Text)
	}
	return strings.Join(parts, "; ")
}

// momentOf is a time as a person reads it, from the ways the stores write
// one, and nothing for what is not a time.
func momentOf(v any) string {
	switch x := v.(type) {
	case string:
		if t, err := time.Parse(time.RFC3339, x); err == nil && t.Year() > 1 {
			return t.Format("2 January 2006, 15:04")
		}
	case float64:
		if x > 1e9 {
			return time.Unix(int64(x), 0).UTC().Format("2 January 2006, 15:04")
		}
	}
	return ""
}

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		if t, err := time.Parse(time.RFC3339, x); err == nil {
			if t.Year() <= 1 {
				return ""
			}
			return momentOf(x)
		}
		return x
	case float64:
		if x == 0 {
			return ""
		}
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		if x {
			return "Yes"
		}
	}
	return ""
}

// -- the page they are handed --------------------------------------------------

const personPageSource = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="robots" content="noindex">
<title>What is kept about {{.Address}}</title>
<style>
body { font: 1.05rem/1.5 system-ui, sans-serif; max-width: 46rem; margin: 2rem auto; padding: 0 1rem; color: #1b1b1f; background: #fff; }
h2 { margin-top: 2.5rem; border-bottom: 1px solid #767680; }
section > div { margin: 1.5rem 0; }
dt { font-weight: 600; margin-top: .5rem; }
dd { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
.why { color: #46464f; }
</style>
</head>
<body>
<h1>What is kept about {{.Address}}</h1>
<p>{{with .Site}}Made by {{.}} on{{else}}Made on{{end}} {{.Exported.Format "2 January 2006"}}. It holds everything {{if .Site}}they keep{{else}}that is kept{{end}} about this address: what it is, why it is kept and for how long.</p>
{{range .Stores}}<section>
<h2>{{.Title}}</h2>
{{range .Things}}<div>
<h3>{{.What}}</h3>
{{if .Says}}<dl>{{range .Says}}<dt>{{.Label}}</dt><dd>{{.Text}}</dd>{{end}}</dl>{{end}}
{{range .Files}}<p>File: {{if .Data}}<a href="{{.Data}}" download="{{.Name}}">{{.Name}}</a>{{else}}{{.Name}}, too large to put here. Ask for it.{{end}}</p>{{end}}
<p class="why">{{if not .At.IsZero}}Since {{.At.Format "2 January 2006"}}. {{end}}Kept {{.Kept}}{{with .Until}}, so until {{.Format "2 January 2006"}}{{end}}. Why: {{.Why}}.</p>
</div>{{end}}
</section>{{else}}<p>Nothing.</p>{{end}}
<h2>What this does not hold</h2>
<ul>{{range .Notes}}<li>{{.}}</li>{{end}}</ul>
</body>
</html>
`

// page is the file for the person to read, one page with everything in it.
func (d personExported) page(site string) ([]byte, error) {
	t, err := template.New("person").Parse(personPageSource)
	if err != nil {
		return nil, err
	}
	type thing struct {
		What, Kept, Why string
		At              time.Time
		Until           *time.Time
		Says            []admin.PersonSaid
		Files           []fileCopy
	}
	type part struct {
		Title  string
		Things []thing
	}
	var stores []part
	last := ""
	for _, h := range d.Held {
		// One that could not be read may be somebody else's, so it is not
		// handed to them.
		if h.Unread {
			continue
		}
		if h.Store != last {
			stores, last = append(stores, part{Title: storeTitles[h.Store]}), h.Store
		}
		says, files := saidIn(h)
		p := &stores[len(stores)-1]
		p.Things = append(p.Things, thing{upperFirst(h.What), h.Kept, strings.TrimRight(onOneLine(h.Why), ". "), h.At, h.Until, says, files})
	}
	var b bytes.Buffer
	err = t.Execute(&b, map[string]any{"Address": d.Address, "Site": strings.TrimSpace(site), "Exported": d.Exported, "Stores": stores, "Notes": d.Notes})
	return b.Bytes(), err
}

// -- the admin's screen --------------------------------------------------------

// asThing is a held thing as the screen shows it.
func asThing(h personHeld) admin.PersonThing {
	says, files := saidIn(h)
	t := admin.PersonThing{What: h.What, Kept: h.Kept, Why: strings.TrimRight(onOneLine(h.Why), ". "), At: h.At, Says: says, Unread: h.Unread}
	if h.Until != nil {
		t.Until = *h.Until
	}
	for _, f := range files {
		t.Files = append(t.Files, f.Name)
	}
	switch h.Store {
	case "forms":
		t.Href, t.On = "/forms", "Forms"
	case "conversations":
		t.Href, t.On = "/inbox", "Inbox"
	case "bookings":
		t.Href, t.On = "/bookings", "Bookings"
	case "members":
		t.Href, t.On = "/members", "Members"
	}
	return t
}

// onePersonHooks is the admin's screen over the same functions as the
// command.
func onePersonHooks(root string, signedIn func(admin.Actor) *Caller) *admin.OnePerson {
	// asked is the address and the caller, checked, for each of them.
	asked := func(typed string, by admin.Actor) (string, *Caller, error) {
		addr, err := personAddress(typed)
		if err != nil {
			return "", nil, err
		}
		c := signedIn(by)
		return addr, c, personCaller(root, c, auth.ActGrant)
	}
	return &admin.OnePerson{
		Named: func(typed string, by admin.Actor) (admin.PeopleNamed, error) {
			var out admin.PeopleNamed
			people, nameless, err := personNamedFor(root, typed, signedIn(by))
			if err != nil {
				return out, err
			}
			out.More = max(0, len(people)-maxNamed)
			for _, p := range people[:len(people)-out.More] {
				out.People = append(out.People, admin.PersonNamed{Address: p.Address, Names: p.Names, Things: p.Things})
			}
			for _, h := range nameless[:min(len(nameless), maxNamed)] {
				out.Nameless = append(out.Nameless, asThing(h))
			}
			return out, nil
		},
		Kept: func(typed string, by admin.Actor) (admin.PersonKept, error) {
			var out admin.PersonKept
			addr, c, err := asked(typed, by)
			if err != nil {
				return out, err
			}
			kept, err := personGather(root, addr, true)
			if err != nil {
				return out, err
			}
			counts, all := personTotals(kept)
			detail := personDetail(root, addr, counts)
			detail["values"] = "true"
			if err := recordE(root, c.auditRecord("person.find", "/", audit.Success, detail)); err != nil {
				return out, err
			}
			out = admin.PersonKept{Address: addr, All: all, Notes: personNotes()}
			names := map[string]bool{}
			for _, k := range kept {
				if len(k.held) == 0 {
					continue
				}
				st := admin.PersonStore{Key: k.store, Title: storeTitles[k.store]}
				for _, h := range k.held {
					t := asThing(h)
					for _, s := range t.Says {
						if s.Label == "Name" {
							names[folded(strings.TrimSpace(s.Text))] = true
						}
					}
					st.Things = append(st.Things, t)
				}
				out.Stores = append(out.Stores, st)
			}
			accounts, err := siteAccounts(root)
			if err != nil {
				return out, err
			}
			for _, a := range accounts {
				if a.subject == "" {
					out.Accounts = append(out.Accounts, admin.PersonAccount{ID: a.id, Name: a.name, Joined: a.joined.Format("2 January 2006"),
						Same: names[folded(strings.TrimSpace(a.name))]})
				}
			}
			sort.SliceStable(out.Accounts, func(i, j int) bool { return out.Accounts[i].Same && !out.Accounts[j].Same })
			return out, nil
		},
		Take: func(typed string, data bool, by admin.Actor) ([]byte, error) {
			addr, c, err := asked(typed, by)
			if err != nil {
				return nil, err
			}
			doc, err := personTaken(root, addr)
			if err != nil {
				return nil, err
			}
			if len(doc.Held) == 0 {
				return nil, fmt.Errorf("nothing is kept about %s, so there is nothing to download", addr)
			}
			body, err := doc.data()
			if !data {
				body, err = doc.page(siteName(root))
			}
			if err != nil {
				return nil, err
			}
			// Written down before it is handed over: a copy nobody can see
			// was taken is worse than one that was not.
			return body, recordE(root, c.auditRecord("person.export", "/", audit.Success, personDetail(root, addr, doc.Counts)))
		},
		Erase: func(typed, basis string, by admin.Actor) (admin.PersonGone, error) {
			var out admin.PersonGone
			if !slices.Contains(register.ErasureBasis("").Values(), basis) {
				return out, errors.New("say why it has to go")
			}
			addr, c, err := asked(typed, by)
			if err != nil {
				return out, err
			}
			if err := auditReady(root); err != nil {
				return out, err
			}
			kept, err := personGather(root, addr, false)
			if err != nil {
				return out, err
			}
			if _, all := personTotals(kept); all == 0 {
				return out, nil
			}
			g := eraseKept(root, addr, kept, register.ErasureBasis(basis), c)
			for _, e := range g.Erased {
				if e.Waits != nil {
					out.Waits, out.Alone = "/register/approvals/item/"+string(e.Waits.Erasure), e.Waits.Yours
				}
				if e.Erased > 0 {
					out.Erased = append(out.Erased, admin.PersonErased{Title: storeTitles[e.Store], N: e.Erased})
				}
			}
			for _, s := range g.Failed {
				out.Failed = append(out.Failed, storeTitles[s])
			}
			for _, h := range g.Unread {
				out.Unread = append(out.Unread, asThing(h))
			}
			// The one thing left that can fail is writing down that it was
			// done, and then nobody is told it went well.
			if g.err != nil && len(g.Failed) == 0 {
				return out, fmt.Errorf("it was erased, and the audit log could not take it down: %w", g.err)
			}
			return out, nil
		},
		Link: func(typed, account string, by admin.Actor) error {
			addr, c, err := asked(typed, by)
			if err != nil {
				return err
			}
			_, err = linkPerson(root, addr, strings.TrimSpace(account), c)
			return err
		},
	}
}
