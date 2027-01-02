// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/feature"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/mcp"
	"github.com/quilzo/quilzo/internal/newsletter"
	"github.com/quilzo/quilzo/internal/spend"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/webimport"
)

// The site crew, for an agent. An agent can build a whole site from a
// description, bring one in by its address, or write any feature as a
// package, and each waits as a proposal for a person to read and install:
// an agent may draft a package and may not install one. Once installed, it
// can fill in the blanks with facts the person gave it, and those pages are
// marked as an agent's words.

// mcpSiteImportPages bounds a read started over MCP, whose clients give up
// on a tool that takes minutes.
const mcpSiteImportPages = 30

func registerSiteOps(srv *mcp.Server, root string, caller *Caller) {
	refuse := func(err error) (any, error) { return nil, &mcp.Refusal{Reason: err.Error()} }
	str := func(a map[string]any, k string) string { v, _ := a[k].(string); return strings.TrimSpace(v) }
	_, agent := proposingAgent(caller)
	// proposed is what an agent is told about a proposal: enough to tell
	// the person what to read, and what happens next.
	proposed := func(pr proposal, p *feature.Package, extra map[string]any) (any, error) {
		card := p.MakeCard()
		out := map[string]any{
			"proposal": pr.ID, "package": pr.Name, "version": pr.Version, "title": card.Title,
			"risk": card.Risk, "approvers": card.Approvers, "card": card, "notes": pr.Notes,
			"next": "A person reads it and installs it on the Make screen (Proposed for you), or with " +
				"`quilzo feature proposals`. It is not installed until they do.",
		}
		for k, v := range extra {
			out[k] = v
		}
		b, err := mcpJSON(out)
		return string(b), err
	}

	srv.Register(mcp.Operation{
		Name: "site_design_guide", NeedsRole: "reader",
		Summary: "how to decide a site's look before building it: the steps, the styles, the pictures and what CSS may hold",
		Detail: "Read it before site_build or feature_propose when the look matters, and when somebody shows you a design of " +
			"their own to follow. It ends with the JSON object that site_build takes as look.",
		Keywords: []string{"design", "look", "style", "css", "theme", "beautiful", "brand"},
	}, func(context.Context, map[string]any) (any, error) {
		return feature.DesignPrompt(designSkill(root)...), nil
	})

	srv.Register(mcp.Operation{
		Name: "site_build", NeedsRole: "author", Writes: true,
		Summary: "build a whole website from a description, as a proposal for a person to install",
		Detail: "Pages, menus, a contact form, a question box, a privacy page written from what the forms " +
			"collect, and a look. A fact the description does not give (a price, an address, opening hours) is " +
			"left as a [[blank]] rather than made up. Kinds: business, product, restaurant, portfolio, community, " +
			"event, or app for something people sign in to; read from the description when not given. Nothing is installed: a person reads the " +
			"proposal and decides.",
		Args: map[string]string{
			"description": "what the site is for, in a sentence or two",
			"name":        "what the site is called",
			"kind":        "optional: business, product, restaurant, portfolio, community, event or app (something people sign in to)",
			"style":       "optional: " + strings.Join(theme.Styles, ", "),
			"colour":      "optional main colour, as #rrggbb",
			"look":        "optional: the look you decided, as one JSON object; ask site_design_guide first for what it holds",
			"css":         "optional: the text of a style sheet whose manner to follow (colours, kind of letters, corners); it is read from and not served",
			"scheme":      "optional: both (the default), dark or light; dark draws the site dark for every reader",
		},
		Keywords: []string{"website", "site", "build", "create", "new site", "landing", "homepage", "make"},
		Required: []string{"description"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		ctx, cancel := drafting(ctx)
		defer cancel()
		brief := feature.SiteBrief{Description: str(a, "description"), Name: str(a, "name"),
			Kind: str(a, "kind"), Style: str(a, "style"), Colour: str(a, "colour"), Scheme: str(a, "scheme")}
		if css := str(a, "css"); css != "" {
			brief.Own = &feature.OwnDesign{Manner: theme.ReadManner(css), From: "a style sheet"}
		}
		var left []string
		if look := a["look"]; look != nil && look != "" {
			// The caller is a model itself, so it does the designing. What it
			// decided is held to what a model's look is held to here.
			raw, ok := look.(string)
			if !ok {
				b, err := json.Marshal(look)
				if err != nil {
					return refuse(err)
				}
				raw = string(b)
			}
			d, notes, err := feature.ReadDesign(raw)
			if err != nil {
				return refuse(err)
			}
			brief.Design, left = d, notes
		}
		built, err := buildSite(ctx, root, brief, false, agent)
		if err != nil {
			return refuse(err)
		}
		pr, p, err := proposeFeature(root, built.Body, "a site built from a description", append(left, built.Notes...), caller)
		if err != nil {
			return refuse(err)
		}
		return proposed(pr, p, map[string]any{"to_fill": built.Fill, "not_built": built.NotBuilt})
	})

	srv.Register(mcp.Operation{
		Name: "site_import", NeedsRole: "author", Writes: true,
		Summary: "bring a live website in by its address, as a proposal for a person to install",
		Detail: "Reads the site politely (robots.txt obeyed, that host only, private addresses refused): its " +
			"pages as a hero and sections, its menus, its name and colour, and redirects so its old addresses " +
			"keep working. Scripts and forms are left behind and named in the notes. Pictures stay behind too: " +
			"nothing an agent brings is kept before a person decides, and a person keeps them by bringing the " +
			"site in from the Make screen. Reads at most 30 pages here; `quilzo site import` reads more.",
		Args: map[string]string{
			"address": "the site's home page, https://…",
			"name":    "optional: what the site is called, when not what it calls itself",
			"pages":   "optional: how many pages to read, at most 30",
		},
		Types:    map[string]string{"pages": "number"},
		Keywords: []string{"import", "migrate", "move", "bring", "wix", "squarespace", "wordpress", "website"},
		Required: []string{"address"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		pages := mcpSiteImportPages
		if n, ok := a["pages"].(float64); ok && n >= 1 && n < float64(pages) {
			pages = int(n)
		}
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		// No pictures: they would be in the media library, which the public
		// site serves by their hash, before anybody decided to keep them.
		b, s, err := importSite(ctx, root, str(a, "address"), str(a, "name"), pages, false, agent)
		if err != nil {
			return refuse(err)
		}
		for i, n := range b.Notes {
			if n == webimport.NotePicturesLeftOut {
				b.Notes[i] = "pictures stay behind when an agent brings a site in, since nothing it brings is kept " +
					"before a person decides; bring the site in from Make › Bring your site, or with quilzo site " +
					"import, to keep the ones it describes"
			}
			// How many pages this call reads, not how many any door does.
			// The importer's note named its own most, 400: an agent that had
			// read the 30 it may was told to ask for up to 400, asked, was
			// given the same 30 without a word, and the same note again.
			if strings.HasPrefix(n, webimport.NoteMorePages) {
				if len(s.Pages) < mcpSiteImportPages {
					b.Notes[i] = fmt.Sprintf("%s; ask for more with pages, up to the %d an import over the agent "+
						"interface reads", webimport.NoteMorePages, mcpSiteImportPages)
				} else {
					b.Notes[i] = fmt.Sprintf("%s: %d is the most an import over the agent interface reads, and a person "+
						"reads more by bringing the site in from Make › Bring your site, or with quilzo site import",
						webimport.NoteMorePages, mcpSiteImportPages)
				}
			}
		}
		body, err := json.MarshalIndent(b.Package, "", "  ")
		if err != nil {
			return nil, err
		}
		pr, p, err := proposeFeature(root, body, "a site brought from "+s.Home.Host, b.Notes, caller)
		if err != nil {
			return refuse(err)
		}
		return proposed(pr, p, map[string]any{"read": len(s.Pages), "redirects": len(b.Redirects)})
	})

	srv.Register(mcp.Operation{
		Name: "propose_feature", NeedsRole: "author", Writes: true,
		Summary: "propose a feature package you wrote (types, forms, pages, menus, chatbots…) for a person to install",
		Detail: "The package is checked as an install would check it, and kept for a person to read on the Make " +
			"screen. Its pages are marked as a model's words when installed. `quilzo feature example` shows " +
			"the format; a bookings block (as `quilzo booking example` prints) sets how the site takes " +
			"appointments, for pages with a booking section.",
		Args:     map[string]string{"package": "the package, as a JSON object"},
		Types:    map[string]string{"package": "any"},
		Keywords: []string{"feature", "package", "propose", "form", "booking", "directory", "install"},
		Required: []string{"package"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		raw, ok := a["package"]
		if !ok {
			return refuse(errNoPackage)
		}
		body, err := json.Marshal(raw)
		if err != nil {
			return nil, err
		}
		p, _, err := readFeatureBytes(root, body, "")
		// In words this call can follow. The refusal was the command line's,
		// "give the publisher's keys with --keys head.pub.json": a flag this
		// call does not have, for a file an agent cannot give.
		if errors.Is(err, errSignedPackage) {
			return refuse(errors.New("this package is signed, and a signature is checked against its publisher's " +
				"keys when a person installs the package: propose it without its signature, or leave it to a person " +
				"to install"))
		}
		if err != nil {
			return refuse(err)
		}
		// A style layer is CSS served on every page. One a model wrote is
		// held to what the site builder holds its own to: it can arrange and
		// colour, and it cannot hide, cover or add a word, so the privacy
		// notice stays where a visitor finds it.
		if why := layerRefused(p.Site); why != "" {
			return refuse(errors.New("its style layer: " + why))
		}
		// Written by a model, so its pages say so once installed.
		by, _ := proposingAgent(caller)
		if err := rememberBuilt(root, p, by); err != nil {
			return nil, err
		}
		pr, p, err := proposeFeature(root, body, "a feature an agent wrote", nil, caller)
		if err != nil {
			return refuse(err)
		}
		return proposed(pr, p, nil)
	})

	srv.Register(mcp.Operation{
		Name: "booking_times", NeedsRole: "reader",
		Summary: "the site's bookable services and their free times, as visitors see them",
		Detail: "What the public booking pages offer: each service with its length, price and deposit, and the free times " +
			"in the site's time zone. Who booked is not here; a person reads that on the Bookings screen. To change " +
			"the hours or services, propose a package with a bookings block (propose_feature).",
		Args:     map[string]string{"days": "optional: how many days ahead, at most 31; 7 by default"},
		Types:    map[string]string{"days": "number"},
		Keywords: []string{"booking", "appointment", "availability", "free", "times", "calendar", "slots"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		setup, err := loadBookingSetup(root)
		if err != nil {
			return refuse(err)
		}
		if setup == nil {
			return `{"bookings":false,"note":"this site takes no bookings"}`, nil
		}
		// As many as asked for, up to the most: a number over it was read
		// as no number, so two months of free times asked for were a
		// week's, and an agent told a visitor nothing was free after it.
		days := 7
		if n, ok := a["days"].(float64); ok && n >= 1 {
			days = int(min(n, 31))
		}
		book, err := openBookings(root)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		busy, err := book.Window(setup, now)
		if err != nil {
			return nil, err
		}
		type day struct {
			Date  string   `json:"date"`
			Times []string `json:"times"`
		}
		type service struct {
			Name    string `json:"name"`
			Title   string `json:"title"`
			Minutes int    `json:"minutes"`
			Price   string `json:"price,omitempty"`
			Deposit string `json:"deposit,omitempty"`
			Free    []day  `json:"free"`
		}
		var out []service
		horizon := now.AddDate(0, 0, days).Format("2006-01-02")
		for _, sv := range setup.Services {
			free, err := booking.Free(setup, sv, busy, now)
			if err != nil {
				return refuse(err)
			}
			entry := service{Name: sv.Name, Title: sv.Title, Minutes: sv.Minutes, Price: sv.Price}
			if sv.Deposit > 0 {
				entry.Deposit = spend.Display(sv.Deposit, setup.Currency, "")
			}
			for _, d := range free {
				if d.Date > horizon {
					break
				}
				var times []string
				for _, sl := range d.Slots {
					times = append(times, sl.Label)
				}
				entry.Free = append(entry.Free, day{Date: d.Date, Times: times})
			}
			out = append(out, entry)
		}
		say := map[string]any{"bookings": true, "zone": setup.Zone, "paused": setup.Paused, "days": days, "services": out}
		if setup.DepositTerms != "" {
			say["deposit_terms"] = setup.DepositTerms
		}
		if why := depositsWait(root, setup); why != "" {
			say["deposits_not_asked"] = why
		}
		// Somebody may have booked online since: the times are as this
		// computer knew them then.
		if at := lastLooked(root, featureDesignDir); at != nil {
			say["online_last_looked"] = at
		}
		b, err := mcpJSON(say)
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "upcoming_events", NeedsRole: "reader",
		Summary: "the site's events still to come, as its events page lists them",
		Detail: "Each event's title, date, time, venue, price and status, from the listing site.events names, " +
			"in date order. To add one, write a record to the events collection (write_record); to set events " +
			"up on a site, propose the package `quilzo events example` prints (propose_feature).",
		Keywords: []string{"events", "calendar", "whats", "on", "upcoming", "dates", "gigs", "classes"},
	}, func(context.Context, map[string]any) (any, error) {
		rows, name, err := upcomingEvents(root)
		if err != nil {
			return refuse(err)
		}
		if name == "" {
			return `{"events":false,"note":"this site has no events listing (site.events)"}`, nil
		}
		type event struct {
			ID, Title, Date, Time, EndDate, Until, Venue, Online, Price, Status string `json:",omitempty"`
		}
		out := []event{}
		for _, r := range rows {
			str := func(k string) string { v, _ := r[k].(string); return v }
			id, _ := r["id"].(string)
			out = append(out, event{ID: id, Title: str("title"), Date: str("date"), Time: str("time"),
				EndDate: str("end_date"), Until: str("until"), Venue: str("venue"), Online: str("online"),
				Price: str("price"), Status: str("status")})
		}
		b, err := mcpJSON(map[string]any{"events": true, "listing": name, "zone": listing.Zone().String(),
			"upcoming": out})
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "newsletter_status", NeedsRole: "reader",
		Summary: "how many have subscribed to the newsletter, the issues sent and proposed, and what stands in the way of one",
		Detail: "Counts and issues only: the addresses are not here, and are read by a person on the Newsletter " +
			"screen. A page takes sign-ups with a newsletter section; to send one, write the issue as a page, " +
			"publish it, and propose it with propose_issue.",
		Keywords: []string{"newsletter", "mailing", "list", "subscribers", "issue", "email", "campaign"},
	}, func(context.Context, map[string]any) (any, error) {
		list, err := openNewsletter(root)
		if err != nil {
			return refuse(err)
		}
		counts, err := list.Count()
		if err != nil {
			return nil, err
		}
		issues, err := list.Issues()
		if err != nil {
			return nil, err
		}
		type shown struct {
			ID      string `json:"id"`
			Page    string `json:"page"`
			Subject string `json:"subject"`
			State   string `json:"state"`
			Sent    int    `json:"sent,omitempty"`
			To      int    `json:"to,omitempty"`
		}
		out := []shown{}
		for _, is := range issues {
			if is.State == newsletter.Sending && !issueSending(is.ID) {
				is.State = newsletter.Stopped
			}
			out = append(out, shown{ID: is.ID, Page: is.Page, Subject: is.Subject, State: is.State,
				Sent: is.Sent, To: is.To})
		}
		b, err := mcpJSON(map[string]any{"subscribed": counts.Subscribed, "waiting": counts.Waiting,
			"left": counts.Left, "issues": out, "problems": newsletterProblems(root)})
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "propose_issue", NeedsRole: "author", Writes: true,
		Summary: "propose a published page as the next newsletter issue, for a person to send",
		Detail: "The page must be published and readable by anybody. The issue waits on the Newsletter screen, " +
			"where a person sends themselves a test and then sends it; mail to everybody on the list cannot be " +
			"taken back, so an agent never sends it.",
		Args: map[string]string{"page": "the published page's name", "subject": "optional: the subject; the page's " +
			"title by default", "note": "optional: a line for the person deciding, such as why now"},
		Keywords: []string{"newsletter", "issue", "propose", "send", "email", "campaign"},
		Required: []string{"page"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		page, _ := a["page"].(string)
		subject, _ := a["subject"].(string)
		note, _ := a["note"].(string)
		is, err := proposeIssue(root, strings.TrimSpace(page), subject, note, caller)
		if err != nil {
			return refuse(err)
		}
		b, err := mcpJSON(map[string]any{"issue": is.ID, "subject": is.Subject, "state": is.State,
			"next": "a person sends it from the Newsletter screen after reading a test"})
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "propose_notification", NeedsRole: "author", Writes: true,
		Summary: "draft a notification to the people who asked for them, for a person to send",
		Detail: "A title, an optional line, and the page of this site it opens. The draft waits on the Newsletter " +
			"screen and in quilzo app push, where a person signed in with a passkey sends it or dismisses it; it " +
			"reaches everybody who asked at once and cannot be taken back, so an agent never sends one.",
		Args: map[string]string{"title": "the notification's title, 80 characters at most",
			"body": "optional: its line, 240 characters at most", "url": "optional: the page it opens, like /opening-hours",
			"note": "optional: a line for the person deciding, such as why now"},
		Keywords: []string{"notification", "push", "notify", "alert", "app", "propose", "draft"},
		Required: []string{"title"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		if err := noBlanks(a); err != nil {
			return nil, err
		}
		title, _ := a["title"].(string)
		body, _ := a["body"].(string)
		page, _ := a["url"].(string)
		note, _ := a["note"].(string)
		d, err := draftPush(root, caller, title, body, page, note)
		if err != nil {
			return refuse(err)
		}
		b, err := mcpJSON(map[string]any{"draft": d.ID, "title": d.Title, "state": d.State,
			"next": "a person sends it from the Newsletter screen or with quilzo app push send --draft " + d.ID})
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "site_blanks", NeedsRole: "reader",
		Summary: "what the draft's pages still need filled in, and the pages each is on",
		Detail: "The facts a site package left blank rather than made up. A page holding one is not " +
			"published until it is filled in.",
		Keywords: []string{"blanks", "fill", "missing", "site", "facts", "todo"},
	}, func(context.Context, map[string]any) (any, error) {
		known, err := builderBlanks(root)
		if err != nil {
			return nil, err
		}
		pages, err := draftPages(root)
		if err != nil {
			return nil, err
		}
		// The pages the caller may read, as list_pages has them: every page
		// each blank is on was named, a page a deny kept from them included.
		if pages, err = visiblePages(root, caller, pages); err != nil {
			return nil, err
		}
		whats, on := siteBlanks(pages, known)
		b, err := mcpJSON(map[string]any{"blanks": whats, "on": on})
		return string(b), err
	})

	srv.Register(mcp.Operation{
		Name: "site_fill", NeedsRole: "author", Writes: true,
		Summary: "fill in blanks with facts the person gave you",
		Detail: "Each value goes into every page that blank is on. Only facts the person told you or that you " +
			"read from a source they pointed you to; a blank you cannot fill stays a blank, which keeps its " +
			"page from being published. Filled pages are marked as an agent's words.",
		Args:     map[string]string{"values": "object of blank (as site_blanks names it) to value"},
		Types:    map[string]string{"values": "object"},
		Keywords: []string{"fill", "blanks", "address", "hours", "price", "site"},
		Required: []string{"values"},
	}, func(ctx context.Context, a map[string]any) (any, error) {
		raw, _ := a["values"].(map[string]any)
		values := map[string]string{}
		for k, v := range raw {
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" {
				continue
			}
			values[k] = s
		}
		if len(values) == 0 {
			return refuse(errNoValues)
		}
		n, changed, err := fillSite(root, values, agent)
		if err != nil {
			return nil, draftRefusal(err)
		}
		b, err := mcpJSON(map[string]any{"filled": n, "pages": changed,
			"next": "The pages are in the draft, marked as an agent's words; a person publishes them."})
		return string(b), err
	})
}

var (
	errNoPackage = errors.New("no package given")
	errNoValues  = errors.New("no values given; site_blanks lists what there is to fill in")
)

// layerRefused is why a proposed site's own CSS may not be used, "" when it
// may.
func layerRefused(s *feature.Site) string {
	if s == nil || strings.TrimSpace(s.Layer) == "" {
		return ""
	}
	over, err := s.Look()
	if err != nil {
		return err.Error()
	}
	th, _ := theme.New(over, nil)
	var why []string
	for _, f := range theme.CheckWritten(s.Layer, th) {
		if f.Blocking {
			why = append(why, f.Detail)
		}
	}
	return strings.Join(why, "; ")
}
