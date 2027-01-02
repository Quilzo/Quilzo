// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"cmp"
	"context"
	"crypto"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"github.com/quilzo/quilzo/internal/activitypub"
	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/assistant"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/httpsig"
	"github.com/quilzo/quilzo/internal/rate"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/collection"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/medialib"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webhook"
)

// One place that knows what this store publishes.
//
// # Why this is a function and not two hundred lines in the server
//
// The server built a site out of the store — the design, the listings, the
// menus, the asset library, the crawl terms, the share target, the agent card,
// the content policy — and the static bundle built its own, much smaller idea
// of the same thing. So `ipfs write` produced a copy of the site with no
// sitemap, no robots.txt, no licence, no manifest, no service worker, no
// structured data on any page and, worse, none of the provenance marking: the
// disclosure that internal/provenance exists to attach and that the copy people
// archive is exactly where it needs to be.
//
// Two builders of the same thing is how that happens, and adding the missing
// pieces to the second one would leave two builders. So there is one, and the
// bundle is rendered by asking this site for its own pages.
type siteOpts struct {
	// BaseURL is where the site will be served from. Absolute URLs — the
	// sitemap, og:url — are built from it, and without one there is no
	// sitemap at all.
	BaseURL string
	// Ref is the environment being served. Empty means production.
	Ref string
	// Commit, when set, is the one commit served, whatever Ref names: the
	// leak check serves the commit about to be published (leakcheck.go).
	Commit string
	// FilesOnly is a site made to be put online as files (finishedsite.go).
	FilesOnly bool
	// Box is where what people send goes: the letterbox beside those files, or
	// the trial on the owner's own computer (site.go). Nil has neither.
	Box *public.Letterbox
	// At is the moment its pages are made as at, for those that change with
	// the date. Zero is now.
	At time.Time
	// Note receives the diagnostics a person watching a server start wants to
	// see. Nil for callers that are not starting a server.
	Note func(format string, a ...any)
}

// oncePerMinute says why a page could not be made, and the same thing again
// no sooner than a minute later: every visit to that page finds it so.
func oncePerMinute(say func(why string)) func(error) {
	var mu sync.Mutex
	said, at := "", time.Time{}
	return func(err error) {
		why := clip(onOneLine(err.Error()), 400)
		mu.Lock()
		defer mu.Unlock()
		if now := time.Now(); why != said || now.Sub(at) >= time.Minute {
			said, at = why, now
			say(why)
		}
	}
}

func siteFor(root string, design *Design, opt siteOpts) (*public.Site, error) {
	s, err := open(root)
	if err != nil {
		return nil, err
	}
	note := opt.Note
	if note == nil {
		note = func(string, ...any) {}
	}
	// served is the ref whose pages this site serves. Its records, its
	// listings and its content policy are that ref's too: built from the
	// live site, an environment's or the draft's pages were drawn with the
	// live site's records and sent with a policy made for other pages.
	served := site.RefLive
	if strings.TrimSpace(opt.Ref) != "" {
		served = opt.Ref
	}
	servedCommit := func() string {
		if opt.Commit != "" {
			return opt.Commit
		}
		return s.GetRef(served)
	}
	st := public.New(s, design.Layouts)
	// A draft shared for review, at /shared/ID (sharecmd.go).
	st.Shared = func(id string) (string, bool) { return renderShared(root, design, id, time.Now()) }
	// And a draft for somebody outside to review, with notes and a verdict
	// confirmed by mail, under the same prefix (reviewlinkcmd.go).
	st.Review = siteReviewLinks(root, design)
	st.OnTrouble = oncePerMinute(func(why string) { note("  a page could not be made: %s\n", why) })
	st.Fonts = design.Fonts
	st.ArtColours = func(mood string) art.Palette { return art.For(design.Theme, mood) }
	st.Stylesheet = design.Stylesheet
	st.IconStyle = design.Theme.IconStyle()
	st.Scheme = design.Theme.Scheme()
	// Where each picture is cropped from, appended to the stylesheet the site
	// already serves.
	//
	// Here rather than in a template because a layout only has a path, and the
	// media record is not in scope where the image is rendered — so every
	// layout, including every one an operator wrote themselves, would have to
	// change to look it up. A rule keyed on the image's own address needs no
	// template to know anything. See internal/medialib/focus.go.
	//
	// Appended last so an operator's own stylesheet still wins on specificity
	// ties, and empty for a site where nobody has placed a point.
	if lib, lerr := openMedia(root); lerr == nil {
		if files, ferr := lib.List(); ferr == nil {
			st.Stylesheet += medialib.FocusCSS(files, "/media")
		}
	}
	// The installed app's splash and chrome, from the same tokens the
	// stylesheet is generated from — so a themed site does not open on a white
	// screen under somebody else's accent colour.
	//
	// In the scheme the site is drawn in. A dark-only site's app opened on
	// the light palette's surface under its light accent, colours no reader
	// is ever served; and a colour the site had not set was skipped, because
	// Value's second answer is whether it was set and not whether there is
	// one, so the same site with the shipped dark palette opened on white.
	if design.Theme != nil {
		dark := design.Theme.Scheme() == "dark"
		if v, _ := design.Theme.Value("surface", dark); v != "" {
			st.Background = v
		}
		if v, _ := design.Theme.Value("primary", dark); v != "" {
			st.ThemeColour = v
		}
		// An app's pages say both, so the bar a phone draws over them is the
		// page's colour in either (public/native.go).
		if design.Theme.Scheme() == "both" {
			v, _ := design.Theme.Value("surface", true)
			st.BackgroundDark = v
		}
	}
	// The configured name, which the flag overrides for one run. Keeping it in
	// configuration is what lets the accessibility gate, the preview and the
	// exports render the same page this serves.
	if n := siteName(root); n != "" {
		st.Name = n
	}
	// And its sentence, which `quilzo site --description` overrides.
	if cfg, cerr := loadConfig(root); cerr == nil {
		if d := strings.TrimSpace(cfg.Raw("site.description")); d != "" {
			st.Description = d
		}
	}
	// The flag when there is one, the configured value otherwise. A base URL
	// belongs to the site — see the setting's own note — and a bundle is built
	// long after anybody typed a flag.
	st.BaseURL = strings.TrimSpace(opt.BaseURL)
	if st.BaseURL == "" {
		if cfg, cerr := loadConfig(root); cerr == nil {
			st.BaseURL = strings.TrimSpace(cfg.Raw("site.base_url"))
		}
	}
	// Without the scheme's own port: the reference compose names the port
	// it publishes, which on 443 put :443 in every sitemap entry and
	// canonical link (config.SiteBase).
	st.BaseURL = config.SiteBase(st.BaseURL)
	// Submissions are appended to a store that is not the content store. The
	// site cannot read one back: that is the admin's job, behind
	// authentication, in a different process.
	if fs, ferr := openSubmissions(root); ferr == nil {
		st.Forms = &public.Forms{
			Set:   func() (*form.Set, error) { return loadForms(root) },
			Store: fs,
			Limit: throttle.New(throttlePolicy(mustConfig(root))),
			// Told to whoever asked to be told. See webhookcmd.go: the
			// endpoints, the signing and the retries were all here and no
			// event ever named a form, so a booking sat in a store until
			// somebody opened the admin.
			//
			// The receivers in the background: one that is slow must not be a
			// form that is slow, and the person who filled it in is owed
			// their answer whatever the receiver does. Delivery is bounded by
			// the sender's own timeout and retry count.
			Notify: func(name, id string) {
				tellOfVisitor(root, webhook.Event{Type: "submitted", Form: name, Ref: id})
			},
			Audit: func(name, source string, accepted bool) {
				outcome := audit.Success
				if !accepted {
					outcome = audit.Denied
				}
				// The form and the source, never the content. A log outliving
				// the retention period must not be where the deleted data
				// survives.
				record(root, audit.Record{
					Action: "form.submit", Resource: "/" + name,
					Outcome: outcome, Principal: source,
					Kind: audit.KindUnknown,
				})
			},
		}
	}
	// The key the timing stamps of its forms, bookings and sign-up are
	// signed with, so a stamp that comes back is one this store's site gave
	// out, whichever process serves it and across restarts. Without one
	// (a read-only store nobody prepared) the site signs with a key of its
	// own, which a restart forgets; prepareSite says so.
	st.StampKey = formStampKey(root)
	// Bookings: the setup read per request, the calendar written by the
	// site, who booked written once and read only by the admin.
	st.Bookings = publicBookings(root)
	// What the business says of itself once, read per request.
	st.Business = func() (*business.Details, error) { return businessAt(root, s, servedCommit()) }
	st.Zone = shopZone(root)
	st.Reviews = publicReviews(root)
	st.SellsTo = func() []string { return chatGPTCountries(root) }
	st.Links = func() (*golink.Set, error) { return loadGoLinks(root) }
	// The newsletter: sign-ups written by the site, never read back by it.
	st.Newsletter = publicNewsletter(root)
	// The declared assistants, served at /ask/NAME. Read per request, so one
	// declared or withdrawn from the admin or the command line takes effect
	// without a restart — withdrawing a public assistant has to be immediate.
	// Somebody going after this Quilzo in particular: hunting for the
	// admin on the public site, guessing conversation addresses, or trying
	// to inject instructions into a chatbot. Recorded once per source per
	// window for the quilzo.* rules. See internal/public/signals.go.
	st.Signals = &public.SignalWatch{Window: 10 * time.Minute,
		After: map[string]int{public.AdminHunt: 3, public.ConversationGuess: 5,
			public.ChatbotInjection: 1},
		Report: func(kind, source string, n, distinct int) {
			record(root, audit.Record{Action: "site." + kind, Resource: "/",
				Outcome: audit.Denied, Principal: source, Kind: audit.KindUnknown,
				Detail: map[string]string{"count": fmt.Sprint(n), "distinct": fmt.Sprint(distinct)}})
		}}
	guard, guardEvent, gerr := guardrailHooks(root)
	if gerr != nil {
		note("  %sguardrail off: %v%s\n", yellow, gerr, reset)
	}
	chatAct, chatAnswer := chatActSite(root)
	st.Assistants = &public.Assistants{
		Act: chatAct, Answer: chatAnswer,
		Taking:    func() bool { return chatActQueue(root).Taking(time.Now()) },
		Guardrail: guard, GuardrailEvent: guardEvent,
		Set:     func() (*assistant.Set, error) { return assistant.Load(assistantsPath(root)) },
		Handoff: handoffStore(root),
		HandoffEvent: func(action, name, id, source string) {
			recordHandoff(root, action, name, id, source, audit.KindUnknown)
			// A visitor asking for a person is something an agent may help
			// answer (a person still sends the reply): which chatbot, not
			// who or what they wrote.
			if action == "handoff.open" {
				emitEvent(root, event.Event{Type: event.HandoffRequested, Subject: name}, nil)
			}
		},
		Forms: func() (*form.Set, error) { return loadForms(root) },
		Document: func(id string) (string, string, []byte, error) {
			return assistantDocument(root, id)
		},
		Model: func(a assistant.Assistant) assistant.Model {
			m, _ := assistantModelAt(root, a)
			return m
		},
		Questions:  chatbotQuestions(mustConfig(root)),
		Unanswered: gapKeeper(root),
		Rated:      ratingKeeper(root),
		Keeps:      func() bool { return mustConfig(root).Bool("chatbot.gaps") },
		VisitorKey: func(a assistant.Assistant) []byte { return visitorKey(root, a) },
		MeaningKey: func(a assistant.Assistant) string { return meaningKey(root, a) },
		Meaning: func(a assistant.Assistant, ps []assistant.Passage) *assistant.Meaning {
			return chatbotMeaning(root, a, ps, nil)
		},
		Audit: func(name, source string, answered bool) {
			outcome := audit.Success
			if !answered {
				outcome = audit.Denied
			}
			// That a question was asked and whether it was answered. Never
			// the question: what somebody asks a site is theirs.
			record(root, audit.Record{
				Action: "assistant.ask", Resource: "/ask/" + name,
				Outcome: outcome, Principal: source, Kind: audit.KindUnknown,
			})
			// And for an agent that looks after this chatbot: which one
			// could not answer, never what it was asked.
			if !answered {
				emitEvent(root, event.Event{Type: event.ChatbotUnanswered, Subject: name}, nil)
			}
		},
	}
	// The declared listings, and one index cache for the process. Without
	// these a page that shows a query renders without it — which is what
	// happened the first time, and is invisible because an absent section
	// looks exactly like an empty one.
	if set, lerr := loadListings(root); lerr == nil {
		// Resolved per request, not captured at start-up.
		//
		// This read the live commit's tree once, here, and nothing ever
		// refreshed it. So every listing-backed route — the catalogue, the
		// feeds, the detail routes, a listing section on a page — served
		// whatever the records were when the server booted, while the pages
		// around them updated on every publish. A record added and published
		// was in the page and not in the catalogue until somebody restarted
		// the process.
		//
		// Found by giving the catalogue an ETag: the tag was keyed on the
		// live commit and the body came from the frozen tree, and a test that
		// added a record and expected the tag to move showed the two had
		// nothing to do with each other.
		st.Listings = &listing.Resolver{
			Store: s, Index: collection.NewCache(), Set: set,
			Live: func() string {
				commit := servedCommit()
				if commit == "" {
					return ""
				}
				c, cerr := s.GetCommit(commit)
				if cerr != nil {
					return ""
				}
				return c.Tree
			},
		}
	}
	// The asset library. Opened once and looked up per request: the files are
	// immutable and named by their own hash, so there is nothing to reload and
	// a cached handle cannot go stale.
	//
	// Without this an uploaded image could be stored, described and listed and
	// never appear on a page, which is what every deployment did until now.
	if lib, lerr := openMedia(root); lerr == nil {
		// Images go out carrying a signed manifest: what this site says about
		// where the picture came from, bound to the picture's own bytes.
		//
		// Attached on the way out rather than in the library, because the
		// library files everything under the hash of its own bytes and a
		// manifest changes them.
		get, _ := mediaLookup(root)
		if get == nil {
			get = lib.Get
		}
		st.Media = get
		// And the record on its own, for the pages that ask which narrower
		// copies a picture has: reading the bytes to answer that would read
		// every image on the page, on every request.
		st.MediaStat = func(id string) (media.File, error) {
			return lib.Stat(id)
		}
		// And a handle for everything that is not a picture, so a range
		// request for two bytes of a film does not read the film. Pictures
		// stay on the lookup above because that is where the manifest is
		// attached, and a manifest needs all the bytes. See
		// public.MediaStream.
		st.MediaOpen = func(id string) (media.File, io.ReadSeekCloser, error) {
			f, h, err := lib.Open(id)
			if err != nil {
				return media.File{}, nil, err
			}
			return f, h, nil
		}
	}

	// Navigation. Re-read per request rather than captured, because a menu
	// edited while the site is running should take effect the way a published
	// page does, and because the file is small.
	//
	// Without this a site could have menus defined, validated and gating its
	// publishes, and serve every page without any navigation at all.
	st.Menus = func() (*menu.Set, error) { return loadMenus(root) }

	// What one person makes in the window is an app, in their browser here and
	// in the copy of it that goes online, which is made from nowhere else.
	st.App = opt.FilesOnly || isOnePersons(root)

	// The policy is generated once, at startup, from what is live — the same
	// moment and the same content the search index is built from. Regenerating
	// per request would read every page to set a header.
	if cfg, cerr := loadConfig(root); cerr == nil {
		st.HSTS = cfg.Dur("site.hsts")
		st.Icon = strings.TrimSpace(cfg.Raw("site.icon"))
		st.IconMaskable = strings.TrimSpace(cfg.Raw("site.icon_maskable"))
		st.Screenshots = public.ScreenshotIDs(cfg.Raw("site.screenshots"))
		st.Members = siteMembers(root, cfg, st.BaseURL)
		st.Boards = siteBoards(root)
		st.MemberData = siteMemberData(root)
		st.IconInitial = cfg.Bool("site.icon_initial")
		st.ToolsOff = !cfg.Bool("site.webmcp")
		st.ToolsTrial = strings.TrimSpace(cfg.Raw("site.webmcp_trial"))
		// The deployment's classification scheme, when it has one. Refused
		// rather than ignored if it does not parse: a banner that silently
		// failed to apply is the exact outcome marking exists to prevent.
		if mp, merr := markingFrom(cfg); merr != nil {
			return nil, merr
		} else if mp != nil {
			st.Marking = mp
		}
		// Where somebody reports a problem with this site. Published only when
		// an operator has said, because a security.txt with nothing in it
		// answers the scanner that went looking and tells the person nothing.
		if contact, cerr := securityContactFrom(cfg, cmp.Or(opt.At, time.Now())); cerr != nil {
			return nil, cerr
		} else if contact != nil {
			st.Security = contact
		}
		// How eagerly a browser may fetch the next page. Refused rather than
		// ignored when it is not one of the three: a typo here is a
		// performance feature that silently does nothing, which is
		// indistinguishable from it not working.
		if spec := strings.TrimSpace(cfg.Raw("site.speculation")); spec != "" {
			if !public.Speculation(spec).Valid() {
				return nil, fmt.Errorf(
					"site.speculation is %q; it is off, prefetch or prerender",
					spec)
			}
			st.Speculate = public.Speculation(spec)
		}
		// The catalogue feed, when one is named. Validated against the
		// declared listings here rather than at request time, so a name that
		// matches nothing is reported once at startup instead of as a 404
		// nobody can explain.
		if name := cfg.Raw("site.catalogue"); name != "" {
			st.Catalogue = name
		}
		st.Goods = strings.TrimSpace(cfg.Raw(goodsKey))
		st.OpenAIProof = strings.TrimSpace(cfg.Raw("site.openai_proof"))
		// The site's events: a calendar at /events.ics, and Event data on
		// each event's page.
		st.Events = strings.TrimSpace(cfg.Raw("site.events"))
		// The site's blog: posts newest first, older ones a page at a time,
		// and an article's data on each post's page.
		st.Blog = strings.TrimSpace(cfg.Raw("site.blog"))
		// Buy buttons, from the payment links the admin keeps. The site
		// reads the book and holds no key (internal/pay).
		buy := &payReader{root: root}
		st.Buy = buy.Buy
		st.BuyTag = buy.Tag
		st.Till = buy.Till
		if st.Bookings != nil {
			st.Bookings.Deposit = buy.Deposit
		}
		// The feed, when a listing is named for it.
		if name := cfg.Raw("site.feed"); name != "" {
			st.Feed = name
		}
		// Reading offline, when the site keeps pages for it. One person's own
		// is an app, and so is one people sign in to: each opens without a
		// network unless it is told not to.
		st.Offline = cfg.Bool("site.offline") ||
			cfg.IsDefault("site.offline") && (st.App || membersMode(cfg) != "off")
		// Forms that wait for the connection, when the site lets them.
		st.OfflineForms = cfg.Bool("app.offline_forms")
		// Notifications, when the site offers them: its subscriptions and
		// the public half of its key. It sends nothing (apppush.go).
		st.Push = sitePush(root, cfg, note)
		// The store app the site links to, when one is named. A value that
		// does not check is refused when it is set; one written into the
		// file by hand is left out here, and site check says why.
		if app, aerr := androidApp(cfg); aerr == nil {
			st.Android = app
		} else {
			note("  %sno store app is linked: %v%s\n", yellow, aerr, reset)
		}
		// The scripts the site's people write, when they run at all, and
		// whether each is approved as it is, asked on every request so an
		// approval taken back stops it at once (sitescripts.go).
		st.Scripts = cfg.Bool("site.scripts")
		approved := scriptsApproved(root)
		st.ScriptApproved = func(name, digest string) bool {
			return profileState(root).On("scripts") && approved(name, digest)
		}
		// The A2A discovery document, when the operator publishes one.
		//
		// Built per request rather than once, because the manifests it
		// describes can be edited without restarting the server — and a card
		// that goes stale is a card that lies about what is enforced, which is
		// the one thing it must never do.
		// The crawl terms, when an operator has published any.
		//
		// This was the last mile of a feature that was otherwise finished:
		// RSL and TDMRep were implemented and tested, and nothing ever set
		// st.Licence, so /license.xml and /.well-known/tdmrep.json returned
		// 404 on every deployment there has ever been. Code reachable from
		// its tests and from nowhere else.
		if lic, lerr := licenceFrom(cfg); lerr != nil {
			return nil, lerr
		} else if lic != nil {
			st.Licence = lic
		}

		// Federation, when an operator has published an actor.
		//
		// A commitment rather than a setting: remote servers store the actor
		// id and keep fetching it, so turning this on is a decision and
		// turning it off later strands whoever followed.
		if fed, ferr := federationFrom(root, cfg, st.BaseURL); ferr != nil {
			return nil, ferr
		} else if fed != nil {
			st.Federation = fed
		}

		// The crawl gate, when an operator has configured one.
		//
		// Only alongside terms: enforcing a licence nobody published would
		// refuse crawlers under rules they cannot read.
		if gate, gerr := crawlGate(cfg); gerr != nil {
			return nil, gerr
		} else if gate != nil {
			if st.Licence == nil {
				return nil, fmt.Errorf(
					"crawl.price or crawl.keys is set and no licence is " +
						"published, so crawlers would be refused under terms " +
						"they cannot read. Set licence.permits and " +
						"licence.prohibits, or unset the crawl settings")
			}
			st.Crawl = gate
		}

		// The catalogue over UCP, when the operator has turned it on.
		//
		// Checked here rather than at the first request, so a setting that
		// cannot work is reported once at startup instead of as answers no
		// agent can use.
		if cfg.Bool("ucp.catalogue") {
			cat, uerr := ucpCatalogue(cfg, st)
			if uerr != nil {
				return nil, uerr
			}
			st.UCP = cat
		}

		// The share sheet, when an operator has pointed it at a form.
		//
		// Validated here rather than at the first share: a target whose form
		// has an unreachable required field refuses every share, weeks later,
		// from somebody's phone, with no error anybody sees.
		if fname := cfg.Raw("share.form"); fname != "" {
			sh := &public.ShareTarget{
				Form:       fname,
				TitleField: cfg.Raw("share.title_field"),
				TextField:  cfg.Raw("share.text_field"),
				URLField:   cfg.Raw("share.url_field"),
				// Its own limiter, not the form one. See sharePolicy: a
				// share has one fewer defence than a form, so the harder
				// limit is what replaces them — and the route's own comment
				// claimed this for some time while it shared the form's.
				Limit: throttle.New(sharePolicy(cfg)),
			}
			var required []string
			if set, ferr := loadForms(root); ferr == nil {
				if f, ok := set.Get(fname); ok {
					for _, fl := range f.Fields {
						if fl.Required {
							required = append(required, fl.Name)
						}
					}
				} else {
					note("  %sshare target names %q, which is not a "+
						"declared form%s\n", yellow, fname, reset)
				}
			}
			if verr := sh.Validate(required); verr != nil {
				note("  %sshare sheet off: %v%s\n", yellow, verr, reset)
			} else {
				st.Share = sh
				note("  %sshare sheet: shares land in the %s form%s\n",
					dim, fname, reset)
			}
		}
		if cfg.Bool("site.agent_card") && agentCard != nil {
			st.AgentCard = agentCard(root, cfg, st)
			// Said once when a server starts, since a card that does not
			// validate goes quietly unserved: the person who turned it on
			// hears why. Only then, because building one reads every agent.
			if opt.Note != nil {
				if card, cerr := st.AgentCard(); cerr == nil {
					if verr := card.Validate(); verr != nil {
						note("  %sagent card not published: %v%s\n", yellow, verr, reset)
					}
				}
			}
		}
		if live := servedCommit(); live != "" {
			if pages, perr := site.PagesAt(s, live); perr == nil {
				policy := buildCSP(cfg, pages)
				value := policy.Build()
				st.CSP = policy.Header
				st.CSPValue = func() string { return value }
				if n := len(policy.Sources.Img) + len(policy.Sources.Media) +
					len(policy.Sources.Frame); n > 0 {
					note("  %scsp: %s, %d external host(s) "+
						"named%s\n", dim, policy.Mode, n, reset)
				} else {
					note("  %scsp: %s, nothing external%s\n",
						dim, policy.Mode, reset)
				}
			}
		}
	} else {
		// Refused, as a scheme that does not parse is above. Skipping this
		// block served and bundled every page with no classification banner
		// whenever the configuration could not be read (deploymentMarking),
		// and the admin's server already refuses to start on one.
		return nil, fmt.Errorf("the configuration cannot be read, so whether "+
			"this deployment marks its pages cannot be known: %w", cerr)
	}

	// The provenance records, which decide whether a page carries its
	// disclosure marking.
	//
	// This was assigned by the server and by nothing else, so a static copy —
	// the one somebody archives, the one a regulator would be shown — went out
	// with no marking on any page while the served site carried it. Article 50
	// is about what readers receive, and a copy is received by readers.
	st.LoadProvenance = func() (*provenance.Index, error) {
		return loadProvenance(root)
	}
	if strings.TrimSpace(opt.Ref) != "" {
		st.Ref = opt.Ref
	}
	st.Commit = opt.Commit
	// Languages, if configured. A single-language site never sees this: the
	// sitemap is byte-identical to what it was before the feature existed.
	if locales, lerr := loadLocales(root); lerr == nil && locales != nil &&
		len(locales.Locales) > 1 {
		st.Locales = locales
	}
	st.Letterbox = opt.Box
	if opt.FilesOnly {
		// Nothing answers there, so nothing that would is offered, but for
		// what the letterbox takes and what a browser can do by itself.
		st.FilesOnly = true
		st.OfflineForms = false
		st.Members, st.Boards, st.MemberData, st.Newsletter = nil, nil, nil, nil
		st.Push, st.Share, st.Signals = nil, nil, nil
		st.AgentCard = nil
		if opt.Box == nil {
			st.Bookings, st.Assistants = nil, nil
		} else {
			st.Assistants = st.Assistants.Quoting()
		}
	}
	if !opt.At.IsZero() {
		st.AsOf(opt.At)
	}
	return st, nil
}

// federationFrom builds the fediverse actor, or nil when the site does not
// federate.
//
// # Why so much is refused here
//
// An actor id is permanent in a way little else is: remote servers store it,
// and every follower's copy points at it. A misconfiguration discovered later
// cannot be corrected by editing a setting, because the servers that already
// have it will not re-read it. So the checks are at startup and they refuse
// rather than warn.
func federationFrom(root string, cfg *config.Config, baseURL string) (
	*public.Federation, error) {

	handle := strings.TrimSpace(cfg.Raw("fediverse.handle"))
	if handle == "" {
		return nil, nil
	}
	if strings.TrimSpace(baseURL) == "" {
		return nil, fmt.Errorf(
			"fediverse.handle is set and no --base-url is given. Every " +
				"federated id is absolute and is stored permanently by remote " +
				"servers, so one built from a guessed hostname is a mistake " +
				"that cannot be withdrawn")
	}
	for _, r := range handle {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return nil, fmt.Errorf(
				"fediverse.handle is %q; it may hold lower-case letters, "+
					"digits and underscores only, because it becomes the "+
					"local part of an address people type", handle)
		}
	}

	pemBytes, err := atomicfile.Read(fediverseKeyPath(root))
	if err != nil {
		return nil, fmt.Errorf(
			"fediverse.handle is set and there is no signing key at %s. "+
				"Create one with `quilzo fediverse init` — remote servers "+
				"verify everything this site sends against it, and a site "+
				"that federates without one is a site nothing will accept",
			fediverseKeyPath(root))
	}

	pub, signer, err := keysFrom(pemBytes)
	if err != nil {
		return nil, err
	}

	base := strings.TrimSuffix(baseURL, "/")
	followers := activitypub.NewFollowers()
	queue := activitypub.NewQueue()
	path := fediverseFollowersPath(root)
	announcedPath := fediverseAnnouncedPath(root)
	if err := loadJSON(path, followers); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("cannot read the follower list: %w", err)
	}

	return &public.Federation{
		Actor: activitypub.Actor{
			ID: base + "/@", Handle: handle,
			Name:         siteName(root),
			Summary:      strings.TrimSpace(cfg.Raw("fediverse.summary")),
			PublicKeyPEM: pub,
			Published:    time.Now(),
		},
		Followers: followers,
		Save: func() error {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			return saveJSON(path, followers)
		},

		// Who this site will not hear from. Read per request rather than
		// captured, so `quilzo fediverse block` takes effect without a
		// restart — a block is an answer to something happening now.
		Blocked: func(actor string) bool {
			list, err := loadBlocklist(root)
			if err != nil {
				// Unreadable is not "nobody is blocked". A file that will not
				// parse is a list somebody wrote and this cannot honour, and
				// carrying on as though it were empty is the direction that
				// silently undoes their decision.
				return true
			}
			return list.Blocks(actor)
		},
		Refuses: func() (func(string) bool, error) {
			list, err := loadBlocklist(root)
			if err != nil {
				return nil, err
			}
			return list.Blocks, nil
		},
		OnBlocked: func(actor, activity string) {
			record(root, audit.Record{
				Action: "fediverse.refused", Resource: "/",
				Outcome: audit.Denied, Principal: actor,
				Kind:   audit.KindUnknown,
				Detail: map[string]string{"activity": activity},
			})
		},

		// The announcement marker: the last commit whose changed pages were
		// delivered. Persisted so a restart resumes from where it left off
		// rather than treating every page as newly published — which, on a
		// site with followers, would repost the whole catalogue on every
		// deploy.
		Announced: func() string {
			var m struct {
				Commit string `json:"commit"`
			}
			_ = loadJSON(announcedPath, &m)
			return m.Commit
		},
		RecordAnnounced: func(commit string) error {
			if err := os.MkdirAll(filepath.Dir(announcedPath), 0o700); err != nil {
				return err
			}
			return saveJSON(announcedPath, struct {
				Commit string `json:"commit"`
			}{commit})
		},

		// The queue, and the sender that empties it.
		//
		// Without these the site is followable and silent: a Follow is
		// recorded and never confirmed, so the remote server shows it pending
		// for ever, and a published page reaches nobody. Both were built and
		// neither was wired, which is the failure this project has a
		// source-walking test for — and the test only walked public.Site's own
		// fields, so a nested struct's were invisible to it.
		Queue: queue,
		Deliver: func(inbox string, activity map[string]any) {
			if err := queue.Enqueue([]string{inbox}, activity); err != nil {
				// Logged rather than returned: this runs while a remote server
				// waits on a Follow, and refusing the follow because the queue
				// is full would be the wrong answer to a full queue.
				fmt.Fprintf(os.Stderr,
					"could not queue a reply to %s: %v\n", inbox, err)
			}
		},

		// Fetching a remote actor is the one request this protocol cannot
		// avoid making to a URL a stranger named: the signature on an inbound
		// activity can only be checked against the key of whoever sent it, and
		// that key lives on their server.
		//
		// So it goes through the same client every other outbound request
		// uses, with its connect-time address check. A federation package that
		// built its own HTTP client would be a second place for that check to
		// be forgotten, and the first place anybody would forget it.
		Fetch: fediverseFetcher(base+"/@#main-key", signer),

		// The sender that empties the queue: it signs each delivery over a
		// body digest and POSTs it through the same address-checked client as
		// every other outbound request. Built here, where the signing key
		// already is, rather than in the serve path where it would have to be
		// re-derived.
		Sender: &public.Signer{
			KeyID: base + "/@#main-key",
			Key:   signer,
			Post: func(req *http.Request) (int, error) {
				return fetch.For("federation").DoChecked(req)
			},
		},
	}, nil
}

func fediverseKeyPath(root string) string {
	return filepath.Join(root, "fediverse-key.pem")
}

func fediverseFollowersPath(root string) string {
	return filepath.Join(root, "fediverse", "followers.json")
}

func fediverseAnnouncedPath(root string) string {
	return filepath.Join(root, "fediverse", "announced.json")
}

// publicPEMFrom derives the published half of the signing key.
//
// Derived rather than stored separately, so the two cannot disagree. A public
// key file that drifted from the private one would produce a site whose
// signatures nothing accepts, with no error anywhere to explain why.
func keysFrom(privatePEM []byte) (string, crypto.Signer, error) {
	block, _ := pem.Decode(privatePEM)
	if block == nil {
		return "", nil, fmt.Errorf("the signing key is not a PEM block")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		k, rerr := x509.ParsePKCS1PrivateKey(block.Bytes)
		if rerr != nil {
			return "", nil, fmt.Errorf("the signing key cannot be parsed: %w", err)
		}
		key = k
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return "", nil, fmt.Errorf("the signing key is a %T and cannot sign", key)
	}
	der, err := x509.MarshalPKIXPublicKey(signer.Public())
	if err != nil {
		return "", nil, fmt.Errorf("cannot render the public key: %w", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{
		Type: "PUBLIC KEY", Bytes: der,
	})), signer, nil
}

// fediverseFetcher retrieves a remote actor document.
//
// # Two things a naive fetch gets wrong
//
// The same URL serves a web page to a person and an actor document to a
// server, chosen on Accept. A fetch that does not ask gets HTML, which fails
// later as "not an actor" while succeeding at the HTTP level — quiet enough
// to lose an afternoon to.
//
// And a large part of the fediverse runs authorized fetch, where an unsigned
// GET for an actor is answered 401. mastodon.social does. So the request this
// server makes to verify somebody else's signature is itself signed, which is
// circular-sounding and is how the protocol works: their server verifies ours
// against the key in our actor document, which they can fetch unsigned because
// this server does not require authorized fetch of its own.
//
// # The limit, stated
//
// The signature is RFC 9421, which Mastodon has verified since 4.5. A server
// old enough to accept only draft-cavage-http-signatures will answer 401 and a
// follow from it will not complete. Supporting the draft as well is a second
// wire format for a shrinking set of servers, and it is a decision worth
// making on evidence rather than in advance.
func fediverseFetcher(keyID string, signer crypto.Signer) func(string) ([]byte, error) {
	return func(raw string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		res, err := fetch.For("federation").GetSigned(ctx, raw,
			"application/activity+json, application/ld+json",
			func(r *http.Request) error {
				return httpsig.Sign(r, keyID, httpsig.RSAPKCS1SHA256, signer,
					[]string{"@method", "@authority", "@path"}, time.Now())
			})
		if err != nil {
			return nil, err
		}
		return res.Body, nil
	}
}

// chatbotQuestions is the chatbots' allowance per visitor, from the
// configuration (chatbot.questions.*).
func chatbotQuestions(c *config.Config) *rate.Limiter {
	return rate.PerHour(c.Int("chatbot.questions.per_hour"), c.Int("chatbot.questions.burst"))
}

// securityContactFrom is the security contact the settings declare, nil
// when they declare none: the site's security.txt, and the public
// instance's (outpostcmd.go).
func securityContactFrom(cfg *config.Config, now time.Time) (*public.SecurityContact, error) {
	contact := strings.TrimSpace(cfg.Raw("security.contact"))
	if contact == "" {
		return nil, nil
	}
	// A year from this month, and not from this second: what goes online as
	// files is the same until something in it changed.
	expires := time.Date(now.UTC().Year()+1, now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	if raw := strings.TrimSpace(cfg.Raw("security.expires")); raw != "" {
		when, perr := time.Parse("2006-01-02", raw)
		if perr != nil {
			return nil, fmt.Errorf(
				"security.expires is %q; it wants a date like "+
					"2027-01-31", raw)
		}
		expires = when
	}
	return &public.SecurityContact{
		Contact:         splitList(contact),
		Expires:         expires,
		Policy:          strings.TrimSpace(cfg.Raw("security.policy")),
		Acknowledgments: strings.TrimSpace(cfg.Raw("security.acknowledgments")),
		Encryption:      strings.TrimSpace(cfg.Raw("security.encryption")),
	}, nil
}

// siteInstall is what a browser offers somebody installing the site, for
// the Design screen: from the site as it is built to serve, so the screen
// says what `quilzo site check` says, from the manifest the site sends.
//
// It read the settings into a site of its own, which had no menus, no
// share sheet and no address: a second account of the site that could not
// say what stopped an install.
func siteInstall(root string, design func() *Design) func() public.Install {
	return func() public.Install {
		st, err := siteFor(root, design(), siteOpts{})
		if err != nil {
			return public.Install{Findings: []public.AppFinding{{
				Says: "the site cannot be built to check it: " + err.Error(), Stops: true}}}
		}
		return installOf(root, st)
	}
}

// installOf is what a browser offers somebody installing it. What one person
// makes here is installed from the address it has online, which is not in the
// settings.
func installOf(root string, st *public.Site) public.Install {
	if st.App && st.BaseURL == "" {
		if k, err := loadPages(root); err == nil {
			st.BaseURL = k.Site
		}
	}
	return st.Install()
}
