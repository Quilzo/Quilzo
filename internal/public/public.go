// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package public serves the published site.
//
// Until now quilzo could store, review, mark and publish content and then not
// show it to anybody. `serve` was the admin. This is the half that makes it a
// website rather than a filing system.
//
// # Caching falls out of the architecture
//
// Content is immutable and addressed by the hash of its bytes, so what is read
// from it is read once for each version published, and a page drawn from it is
// drawn once for everybody who asks in the same second. A page's ETag is the
// hash of the page as drawn (drawn.go), so a change of any kind, to its words,
// the menu or the layout, is a different tag.
//
// Nothing has to be purged on publish. Publishing moves a pointer, the next
// request computes a different ETag, and every cache in the path notices on its
// own.
//
// # The Article 50 mark goes in the page
//
// The provenance record was being kept in a file on the server, which is a
// record of the mark rather than the mark. A machine-readable marking has to be
// in the thing a machine reads, so it is injected into the head of every served
// page as meta tags and a JSON-LD block. The store keeps the durable record; the
// page carries the copy that travels.
package public

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/art"
	"github.com/quilzo/quilzo/internal/experiment"
	"github.com/quilzo/quilzo/internal/personalise"
	"io"
	"maps"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/a2a"
	"github.com/quilzo/quilzo/internal/asciifold"
	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/compress"
	"github.com/quilzo/quilzo/internal/crawl"
	"github.com/quilzo/quilzo/internal/etag"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/golink"
	"github.com/quilzo/quilzo/internal/i18n"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/marking"
	"github.com/quilzo/quilzo/internal/media"
	"github.com/quilzo/quilzo/internal/menu"
	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/privacy"
	"github.com/quilzo/quilzo/internal/provenance"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/sameorigin"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/tmpl"
	"github.com/quilzo/quilzo/internal/trade"
	"github.com/quilzo/quilzo/internal/ucp"
	"github.com/quilzo/quilzo/internal/webfont"
)

// Site serves the live ref.
type Site struct {
	Store *store.Store
	// Shared renders a draft shared for review by its link's id, or says
	// there is no such link, or it has ended (shared.go). Nil shares
	// nothing.
	Shared func(id string) (string, bool)
	// Review serves review links, at /shared/SECRET/PAGE: a draft for
	// somebody outside, with notes and a verdict confirmed by mail
	// (reviewlink.go). Nil serves none.
	Review *ReviewLinks
	// Analytics counts page views and conversions without a script or a
	// cookie. Nil counts nothing.
	Analytics *analytics.Counter
	// Personalise returns the site's personalisation rules. Nil runs none.
	Personalise func() (*personalise.Set, error)
	// Experiments are the site's A/B tests. They need Analytics, which
	// assigns visitors and counts results; without it none runs.
	Experiments func() (*experiment.Set, error)
	// Assistants are the site's declared chatbots, served at /ask/NAME.
	// Nil means the route 404s.
	Assistants *Assistants
	// pageMu and pageSet memoise the decoded published set for one commit.
	// See pagecache.go for why a cache here can never be wrong and why the
	// publish window is deliberately not part of it.
	pageMu  sync.Mutex
	pageSet *pageSet
	// lastMu, lastHead and lastAt memoise LastChanged's answer for one
	// commit, for the same reason (see lastChanged).
	lastMu   sync.Mutex
	lastHead string
	lastAt   map[string]time.Time
	// Layouts is every template this site can render a page through. A page
	// names one in its own body; one that names none renders through the
	// default. Resolution happens in internal/render, which is also where the
	// accessibility gate, the preview and the export resolve it — five
	// renderers that must agree cannot be trusted to agree unless they are one
	// resolver.
	Layouts render.Layouts
	// Business is what the business behind the site says of itself once
	// (internal/business); nil when it has said nothing. A nil function is a
	// site that keeps none.
	Business func() (*business.Details, error)
	// Shop is what a shop says of itself at the foot of the pages
	// (internal/trade); nil, or nothing, where nothing is sold.
	Shop func() []trade.Row
	// Zone is the clock on the business's own wall, which its hours are on.
	// Nil is the site's (listing.Zone).
	Zone func() *time.Location
	// Links are the owner's own short links, read per request.
	Links func() (*golink.Set, error)
	// Till is the checkout an address under /buy/ leads to, by the last
	// part of its own address, and what it sells. See links.go.
	Till func(end string) (to, offer string, ok bool)
	// Reviews is what customers say about what they booked or bought; nil
	// takes and shows none.
	Reviews *Reviews
	// Name and Description describe the site to a browser installing it.
	Name        string
	Description string
	// LoadProvenance supplies the marks injected into each page.
	LoadProvenance func() (*provenance.Index, error)
	// CSP returns the header name to send and whether to send one, and
	// CSPValue returns its value. Two functions rather than a struct so this
	// package does not import the csp package, which would make the dependency
	// point the wrong way: the policy is built from content, and this is what
	// serves content.
	// Signals counts what only somebody going after this Quilzo does: see
	// signals.go. Nil counts nothing.
	Signals *SignalWatch
	// OnTrouble is told why a page could not be made, which its visitor is
	// not: for whoever runs the site or is making the page.
	OnTrouble func(err error)
	// OnSignal is told every such signal as it is seen, with what it was
	// about (the chatbot, the form, the address asked for), for the
	// shield's playbooks to count (internal/shield). Signals above records
	// it once per window; this is every one. Nil tells nobody.
	OnSignal func(kind, subject string, r *http.Request)
	// OnViolation is told each policy violation a visitor's browser
	// reports (reports.go), for the shield to count. Nil turns reporting
	// off: no endpoint is named and none answers.
	OnViolation func(v Violation, r *http.Request)
	// Shield reports whether the shield has turned a feature down:
	// "chatbot:NAME", "form:NAME", "boards", "member-records", "signup",
	// "bookings", "newsletter", "fediverse", "search-answers", "upload:ID". The level is
	// "off" or "limited" (a chatbot that quotes pages and asks no model).
	// Nil means never.
	Shield   func(target string) (level string, until time.Time, on bool)
	CSP      func() (string, bool)
	CSPValue func() string
	// Speculate is how eagerly a browser may fetch the next page: off,
	// prefetch or prerender. Empty means prefetch. See speculation.go for why
	// this is a header rather than the script element the API usually uses.
	Speculate Speculation
	// HSTS is Strict-Transport-Security's max-age. Zero sends no header.
	HSTS time.Duration

	// Ref is the store ref this site serves. Empty means the live ref, which
	// is what every deployment used before environments existed — so a Site
	// constructed without one behaves exactly as it always did.
	Ref string
	// Commit, when set, is the one commit this site serves, whatever Ref
	// names: the leak check serves the commit about to be published, which
	// no ref names yet (cmd/quilzo/leakcheck.go).
	Commit string

	// Index is the page served at "/".
	Index string
	// Search is the index over what is published. Nil means the route 404s,
	// which is the honest state for a site that has not built one — a search
	// box that returns nothing is worse than no search box.
	Search *search.Index
	// IndexLive keeps Search the index of what is published now: built
	// again, once, from the live commit when a publish has moved it since
	// (searchIndex). A server started before a page was published could
	// otherwise never find it.
	IndexLive bool
	// shelf is what is for sale, worked out once (sitetools.go).
	shelf shelf

	searchMu sync.Mutex
	// visibleIdx is the index a visitor's search is answered from: of the
	// pages they may read now, and nothing else, kept under visibleKey
	// until that set changes (visibleSearch).
	visibleMu  sync.Mutex
	visibleKey string
	visibleIdx *search.Index
	// Licence declares terms for automated crawlers under Really Simple
	// Licensing. Empty means no terms are declared, which is not the same as
	// permitting everything — it is saying nothing, and saying nothing is the
	// honest default until an operator decides.
	Licence *Licence
	// Marking is the deployment's classification scheme, or nil. When set,
	// every HTML response carries the banner at both ends and a page marked
	// above it is refused at publish — see internal/marking.
	Marking *marking.Policy
	// Security is where somebody reports a vulnerability in this site, served
	// at the address RFC 9116 fixes so nobody has to guess. Nil publishes
	// nothing rather than an empty file — see securitytxt.go.
	Security *SecurityContact
	// Federation publishes this site to the fediverse. Nil means it does not
	// federate, which is where every deployment starts: an actor id is
	// something remote servers store and keep fetching, so publishing one is
	// a commitment an operator makes deliberately.
	Federation *Federation
	// Crawl enforces those terms against crawlers that identify themselves.
	//
	// Nil means terms are published and not enforced, which is where every
	// deployment starts and is the same position robots.txt has always been
	// in. Setting it turns the declaration into a refusal with a price.
	Crawl *CrawlGate
	// Fonts are the typefaces this site serves from its own origin, at
	// /fonts/. Nil means the route 404s, which is the state of a site using the
	// built-in stacks — and the only alternative to a self-hosted face, because
	// there is deliberately no way to name a remote one.
	Fonts *webfont.Set
	// ArtColours is what the pictures that come with the program are painted
	// in (art.go), for each mood. Nil, and there are none.
	ArtColours func(mood string) art.Palette
	// Background and ThemeColour are what an installed app paints before the
	// page arrives, and what the browser tints its chrome with.
	//
	// From this site's theme. They used to be two constants — white, and the
	// shipped palette's teal — so every installed site opened on a white
	// splash screen under a title bar the colour of a product it had been
	// themed away from. Empty falls back to those constants, because a
	// deployment that has not been given a theme still needs an answer.
	Background  string
	ThemeColour string
	// BackgroundDark is Background as a reader who prefers dark has it, or
	// "" where the site is drawn in one scheme. An app's pages name both, so
	// the bar at the top of the device is the page's colour in each.
	BackgroundDark string
	// Stylesheet is served at /site.css, held in memory. Empty means the route
	// 404s rather than falling back to something: a site whose stylesheet
	// silently comes from somewhere else is a site whose appearance has an
	// owner nobody named.
	Stylesheet string
	// BaseURL is the absolute origin, needed because a sitemap must carry
	// absolute URLs and a server cannot reliably infer its own public name from
	// a request — Host is attacker-controlled, and trusting it turns the
	// sitemap into a way to make Google crawl somewhere else.
	BaseURL string
	// Redirects preserves old URLs after a migration. Nil is inert.
	Redirects *seo.Map
	// RedirectsAt, when set, is the map as it is now, so a redirect added
	// in the admin works without a restart; Redirects is not read then.
	RedirectsAt func() *seo.Map
	// IndexNowKey is the site's IndexNow key, served at /KEY.txt to show the
	// addresses it sends are its own; "" serves none.
	IndexNowKey func() string
	// Locales is the site's language configuration, when it has more than one.
	// Nil means a single-language site and nothing about this feature appears
	// in the output.
	Locales *i18n.Config
	// LastChanged supplies each page's real modification time at the commit
	// head, which is the commit the site serves. Asked once per commit
	// (lastChanged).
	LastChanged func(head string) (map[string]time.Time, error)
	// Listings resolves the queries a page embeds. Nil means a page naming one
	// fails to assemble rather than rendering without it — a listing-shaped
	// hole is not noticed until somebody asks why the table is empty.
	Listings *listing.Resolver
	// Feed names the listing served at /feed.xml and /feed.json.
	//
	// Empty means no feed is served: an empty document tells a reader this site
	// publishes nothing, which is a worse claim than having no feed at all.
	// Which things belong in a feed is a decision, and a listing is where this
	// site already writes decisions like that down — including which fields are
	// public, so a feed cannot show more than a page does.
	Feed string
	// SellsTo is the countries the shop sells to, by their two letters, for
	// the product list that has to say (products.go). Nil says none.
	SellsTo func() []string
	// OpenAIProof is the word that shows OpenAI the site is its owner's
	// (sitetools.go); "" answers nothing.
	OpenAIProof string
	// Catalogue names the listing served at /catalogue.json for shopping
	// agents. Empty means the route 404s, which is right for a site that sells
	// nothing — and is deliberately not an empty document, because "no
	// products" and "no catalogue" are different claims.
	//
	// Named here rather than chosen by the request: a caller that could pick
	// the listing would have a parameter selecting from everything declared,
	// including the ones a page embeds behind a filter somebody assumed was
	// private.
	Catalogue string
	// Events names the listing whose records are the site's events: its
	// calendar at /events.ics, each event's Event data, and what an events
	// section shows. Empty means none. See events.go.
	Events string
	// Blog names the listing whose records are the site's posts: what a
	// posts section shows, a page at a time, and each post's article data.
	// Empty means none. See posts.go.
	Blog string
	// Buy answers where a row's Buy button goes and what it charges
	// (internal/pay); nil is a site that sells nothing. BuyTag names the
	// payment links as they stand, so a page whose Buy buttons changed is
	// drawn again at once.
	Buy    func(row map[string]any) (href, price string)
	BuyTag func() string

	// UCP serves the catalogue to shopping agents over the Universal
	// Commerce Protocol, or is nil when the operator has not turned it on;
	// nil means /.well-known/ucp and /ucp/ answer nothing. It reads the
	// listing Catalogue names and offers nothing else. See ucp.go.
	UCP *ucp.Catalog

	// AgentCard builds this deployment's A2A discovery document, or is nil
	// when the operator has not turned one on. A function rather than a value
	// because the manifests it describes can change without a restart, and a
	// card that goes stale is a card that lies about what is enforced.
	AgentCard func() (a2a.Card, error)
	// Forms appends a submission, to a store that is not the content store,
	// and cannot read one back. Nil means /form/ 404s.
	Forms *Forms
	// StampKey signs the timing stamp each page carries for its forms, a
	// booking and the newsletter's sign-up (form.Stamp), so the stamp that
	// comes back is one this site gave out. Nil is a key this process
	// makes for itself, which a restart forgets.
	StampKey []byte
	// ToolsOff stops marking the site's forms as tools for visitors'
	// browser agents (WebMCP); see webmcp.go. ToolsTrial is Chrome's origin
	// trial token, sent while WebMCP is not yet on by default.
	ToolsOff   bool
	ToolsTrial string
	// IconStyle is how the icons a page names are drawn, from the theme.
	IconStyle string
	// Scheme is the colour scheme the theme draws the site in: both, dark
	// or light. Empty is both.
	Scheme string
	// Share is where the operating system's share sheet delivers, or nil.
	//
	// The one deep OS integration this product can offer without client
	// script: a manifest declaration and a form POST. See share.go.
	Share *ShareTarget
	// FilesOnly is a site made to be put online as files, where nothing
	// answers (filesonly.go).
	FilesOnly bool
	// at is the moment it is drawn as it is at (AsOf). Zero is now.
	at time.Time
	// Letterbox is what takes the forms and bookings of such a site. Nil is
	// a site that asks nobody for anything.
	Letterbox *Letterbox
	// making is what is worked out once while the files are made (ForFiles).
	making *making
	// Offline is whether the site, installed as an app, keeps the pages read
	// on a device for reading when the network is gone (offline.go).
	Offline bool
	// OfflineForms is whether a form sent to /form/ while the device is
	// offline is kept on it and sent when the connection returns
	// (offlineforms.go).
	OfflineForms bool
	// Android is the store app that opens this site full screen, which
	// /.well-known/assetlinks.json names; nil names none (assetlinks.go).
	Android *AndroidApp
	// Push is the visitors who asked for notifications (app.push); nil
	// offers none (push.go).
	Push *Push
	// Scripts is whether the scripts the site's people write run
	// (site.scripts), and ScriptApproved whether one is approved as it is,
	// by its declaration's digest; nil approves none (userscripts.go).
	Scripts        bool
	ScriptApproved func(name, digest string) bool
	// Media serves the asset library at /media/. Nil means the route 404s,
	// which is right for a deployment with no library — and was, until this
	// field existed, the behaviour of every deployment including the ones with
	// one.
	Media MediaLookup
	// Members is the site's accounts for its visitors. Nil means it has
	// none. See members.go.
	Members *Members
	// Boards is what members may write under pages. See boards.go.
	Boards *Boards
	// MemberData is the records members keep, each shown to its owner
	// alone at /my/. Nil means there are none. See memberdata.go.
	MemberData *MemberData
	// Bookings takes appointments on pages with a booking section. Nil
	// means /book/ answers 404. See booking.go.
	Bookings *Bookings
	// Newsletter signs visitors up on pages with a newsletter section, and
	// lets them leave. Nil means /newsletter/ answers 404. See newsletter.go.
	Newsletter *Newsletter

	// Live update streams, counted per address and in all. See live.go.
	liveMu sync.Mutex
	liveBy map[string]int
	liveN  int

	threadMu sync.Mutex
	threads  map[string]*threadSeen
	// drawings is the pages drawn in the last second. See drawn.go.
	drawings drawings
	// Icon is the media library id of the site's icon. Empty means none.
	// See icon.go.
	Icon string
	// IconMaskable is the media library id of the icon Android shapes to
	// its launcher's mask: a circle, a squircle. Empty means none, and the
	// icon is drawn inside a white shape. See icon.go.
	IconMaskable string
	// iconSized keeps the icon's smaller copies, by id and size, so each is
	// made once.
	iconSized sync.Map
	// IconInitial says the icon is the name's first letter.
	IconInitial bool
	// Screenshots are the media library ids of the pictures a browser's
	// install dialog shows. See screenshot.go.
	Screenshots []string
	// MediaStat reads what an asset is without reading its bytes.
	//
	// Separate from Media because a page asking which narrower copies a
	// picture has would otherwise read the whole picture to find out — for
	// every image on the page, on every request. Nil means no srcset, which is
	// the answer a deployment with no library needs anyway.
	MediaStat func(id string) (media.File, error)
	// MediaOpen streams an asset that is not a picture, so a range request
	// does not read the whole file. Nil means everything goes through Media,
	// which is what this did before and is correct for a store holding only
	// images. See MediaStream.
	MediaOpen MediaStream
	// Menus are the site's navigation, as templates see it.
	//
	// This was the whole feature's missing half. Menus could be built, were
	// validated for depth and for dangling targets, and blocked a publish that
	// would have put a link to nothing in front of readers — and no reader ever
	// saw one, because nothing put them in the render context. menu.Render had
	// no caller outside its own package. Found by building a site with a
	// navigation bar and getting a page with no navigation bar.
	//
	// Nil means templates get an empty menus map, which is right for a site
	// that has not defined any.
	Menus func() (*menu.Set, error)
}

// New returns a Site with sensible defaults.
func New(s *store.Store, layouts render.Layouts) *Site {
	return &Site{Store: s, Layouts: layouts, Index: "index", Name: "quilzo site"}
}

// Pattern is one pattern the public site serves, as its mux takes it, and
// what serves it.
type Pattern struct {
	Pattern string
	Handler http.HandlerFunc
}

// Patterns is every pattern the site serves, in the order the mux is given
// them. Handler serves exactly these, and the leak check that runs before
// every publish asks every one of them (cmd/quilzo/leakcheck.go): a
// pattern added here and not there refuses the publish, and fails a test,
// rather than going unasked.
func (st *Site) Patterns() []Pattern {
	var out []Pattern
	add := func(pattern string, h http.HandlerFunc) { out = append(out, Pattern{Pattern: pattern, Handler: h}) }
	// A subtree, where the site may have a page of the same name, "media" or
	// "board/rules": the page is what is there. The mux sends /board on to
	// /board/ unless something is served at /board itself.
	under := func(subtree string, h http.HandlerFunc) {
		add(subtree, st.orPage(h))
		add(strings.TrimSuffix(subtree, "/"), st.page)
	}
	add("/manifest.webmanifest", st.manifest)
	add("/sw.js", st.serviceWorker)
	add("/offline", st.offline)
	add(NotificationsPath, st.notifications)
	add("/push/subscribe", st.pushSubscribe)
	add("/push/unsubscribe", st.pushUnsubscribe)
	add("/push/state", st.pushState)
	add("/sitemap.xml", st.sitemap)
	add("/license.xml", st.licence)
	add(SecurityTxtPath, st.securityTxt)
	add("/.well-known/tdmrep.json", st.tdmRep)
	add(AssetLinksPath, st.assetLinks)
	add(ProofPath, st.proof)
	add("/.well-known/agent-card.json", st.agentCard)
	add("/.well-known/webfinger", st.webfinger)
	add("/@", st.actor)
	add("/@/inbox", st.inbox)
	add("/@/outbox", st.outbox)
	add("/@/followers", st.followers)
	add("/search.json", st.searchAPI)
	// And the same index, rendered. See searchpage.go: the JSON route was the
	// only way in, and reaching it needs a script this site's own policy
	// forbids.
	add("/search", st.searchPage)
	add("/catalogue.json", st.catalogue)
	add(ProductsPath, st.productList)
	add(ProductLinesPath, st.productList)
	out = append(out, st.ucpRoutes()...)
	// Both feed formats through one handler, which picks by suffix: the rows
	// and their order come from the same listing, so a reader and a program
	// cannot see different journals.
	add(atomPath, st.feed)
	add(jsonPath, st.feed)
	add("/site.css", st.stylesheet)
	under("/fonts/", st.font)
	under(art.Prefix, st.artFile)
	add("/robots.txt", st.robots)
	// The speculation rules, as a document rather than an element: this site
	// sends script-src 'none', so the usual script tag would never run.
	add(SpeculationPath, st.speculationRules)
	add("/llms.txt", st.llms)
	under("/media/", st.mediaFile)
	under("/shared/", st.shared)
	add(ReportsPath, st.reportsHandler)
	add("/favicon.ico", st.favicon)
	for _, ic := range madeIcons {
		add(ic.Path, st.iconAt(ic))
	}
	add(NativeCSSPath, st.nativeStylesheet)
	under("/form/", st.submit)
	add("/ask/", st.orPage(st.ask))
	// NLWeb: the site asked in natural language by any agent, as data. See
	// nlweb.go. Exact patterns, so they sit beside the chatbots at /ask/.
	add("GET /ask", st.orPage(st.nlwebAsk))
	add("POST /ask", st.nlwebAsk)
	add("OPTIONS /ask", st.nlwebPreflight)
	// Every method, so a GET looking for a stream is told there is none
	// rather than given a page; a page the site has at /mcp is still
	// served to whoever asks for a page (nlwebMCP).
	add("/mcp", st.nlwebMCP)
	add("/ask.css", st.askStylesheet)
	add("/agent.css", st.agentStylesheet)
	add("/ask-live.js", st.askLiveScript)
	add("GET /_component/{script}/{n}/{page...}", st.componentFrame)
	add("/_consent", st.consentPage)
	add("GET /consent.css", st.consentStylesheet)
	add("/share", st.handleShare)
	add("/account", st.account)
	add("/account/", st.account)
	add("/account.js", st.accountScript)
	under("/board/", st.post)
	// A member's own records (memberdata.go): patterns, so an address
	// under /my/ that names no collection kept for members is a page's.
	add("GET /my/{collection}", st.mine)
	add("POST /my/{collection}", st.mine)
	add("GET /my/{collection}/{id}", st.mineOne)
	add("POST /my/{collection}/{id}", st.mineOne)
	// Patterns rather than a subtree: a subtree at /book/ would send a page
	// called "book", the name a booking page is most likely to have, to
	// /book/ and away from itself.
	add("POST /book/{service}", st.book)
	add("GET /book/{file}", st.orPage(st.book))
	add("GET /book/feed/{file}", st.orPage(st.book))
	add("GET /events.ics", st.eventsCalendar)
	if st.FilesOnly {
		add("GET "+findPath, st.findIn)
	}
	if st.Letterbox != nil {
		add("GET "+herePath, st.here)
		add("GET "+lockPath, st.lock)
		add(BookingPath, st.bookingHere)
		if st.Letterbox.trial != nil {
			st.trialPatterns(add)
		}
	}
	add("POST /newsletter/subscribe", st.newsletterSubscribe)
	add("GET /go/{name}", st.orPage(st.followLink))
	add("GET /buy/{end}", st.orPage(st.goToPay))
	add("GET /how-was-it/{id}/{token}", st.howWasIt)
	add("POST /how-was-it/{id}/{token}", st.howWasIt)
	add("GET /newsletter/confirm", st.newsletterConfirm)
	add("POST /newsletter/confirm", st.newsletterConfirm)
	add("GET /newsletter/leave", st.newsletterLeave)
	add("POST /newsletter/leave", st.newsletterLeave)
	// What an app's people keep, on its own pages (appdata.go).
	add("POST /app/{collection}", st.appCreate)
	add("POST /app/{collection}/{id}", st.appChange)
	add("GET /app/{collection}/{id}/{field}", st.recordFile)
	add("GET /app.css", st.appStylesheet)
	under("/live/app/", st.appLives)
	under("/live/board/", st.live)
	add("/", st.page)
	return out
}

// Handler routes the public surface.
func (st *Site) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, p := range st.Patterns() {
		mux.HandleFunc(p.Pattern, p.Handler)
	}
	// The banner is innermost, so it wraps the handler's own output and
	// nothing else: the headers and the crawl gate go outside it, where a
	// refusal is not a page and has nothing to mark.
	//
	// Compression is outermost, so what it compresses is what is actually
	// going to be sent — after the banner has rewritten the body and after
	// the gate has decided whether there is one. See internal/compress for
	// why gzip only, why the ETag comes back weak, and why this is applied
	// here and not to the admin.
	return compress.Responses(st.securityHeaders(st.crawlGate(st.marked(st.boxed(st.counted(mux))))))
}

// orPage is a handler of the site's own that gives way to a page: what
// somebody made and published is what a reader finds at its address.
func (st *Site) orPage(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if st.Store != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			if live := st.served(); live != "" {
				if set, err := st.decoded(live); err == nil && set.bodies[strings.Trim(r.URL.Path, "/")] != nil {
					st.page(w, r)
					return
				}
			}
		}
		h(w, r)
	}
}

// OwnAddress says what the site itself answers with at the address a page
// called name would have, and nothing where the page is what is there. With
// no accounts a page may be called "account", and so for notifications and
// the share menu.
func OwnAddress(name string, accounts, push, share bool) string {
	first, _, _ := strings.Cut(name, "/")
	switch {
	case first == "account" && accounts:
		return "where people sign in"
	case name == "notifications" && push:
		return "where people turn notifications on"
	case name == "share" && share:
		return "where a phone's share menu sends things"
	case name == "offline":
		return "what a reader sees with no connection"
	case !strings.Contains(name, "."), name == "llms.txt":
		// A site may write its own llms.txt, as a page.
		return ""
	}
	for _, p := range (&Site{}).Patterns() {
		path := p.Pattern
		if _, after, ok := strings.Cut(path, " "); ok {
			path = after
		}
		if path == "/"+name {
			return "a file the site writes itself"
		}
	}
	return ""
}

// CrawlGate enforces the published licence against identified crawlers.
type CrawlGate struct {
	// Keys are the crawlers this site has been told about. A signature naming
	// a key not in here is not an identity.
	Keys []crawl.Key
	// Price is what a refused use costs — "USD 0.005". Empty refuses outright
	// rather than offering a fee.
	Price string
	// Now is a clock seam for tests.
	Now func() time.Time
}

// crawlGate refuses identified crawlers the licence does not permit.
//
// Wrapped around everything rather than added to the page handler, because a
// crawler taking the catalogue, the feed and the sitemap is taking the content
// just as surely as one taking a page — and a gate on one route is a gate
// somebody walks around.
//
// Ordinary requests pay one map lookup: the headers are absent, Verify returns
// immediately, and nothing else runs.
func (st *Site) crawlGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if st.Crawl == nil || st.Licence == nil {
			next.ServeHTTP(w, r)
			return
		}
		now := time.Now()
		if st.Crawl.Now != nil {
			now = st.Crawl.Now()
		}

		id, err := crawl.Verify(r, st.Crawl.Keys, now)
		if err != nil {
			// A signature that does not verify is refused rather than treated
			// as an unsigned request. Falling back to "serve it anyway" would
			// make a broken signature the cheapest way past the gate.
			http.Error(w, "this request is signed and the signature does not "+
				"verify: "+err.Error(), http.StatusUnauthorized)
			return
		}

		terms := crawl.Terms{
			Permits: st.Licence.Permits, Prohibits: st.Licence.Prohibits,
			Price: st.Crawl.Price, Contact: st.Licence.Contact,
			LicenceURL: st.licenceURL(),
		}
		d := crawl.Decide(id, terms)
		if d.Serve {
			next.ServeHTTP(w, r)
			return
		}

		// An offer that covers the price is served. A site that refused a
		// crawler willing to pay would be publishing a price it does not mean.
		if d.Status == http.StatusPaymentRequired {
			if ok, _ := crawl.Affordable(st.Crawl.Price, r.Header); ok {
				next.ServeHTTP(w, r)
				return
			}
		}

		for k, v := range d.Headers {
			w.Header().Set(k, v)
		}
		http.Error(w, d.Reason, d.Status)
	})
}

// licenceURL is where the terms live, absolute when the site knows its own
// name and relative otherwise.
//
// Never guessed from the request. Host is attacker-controlled, and a licence
// link built from it points wherever the caller says.
func (st *Site) licenceURL() string {
	if st.BaseURL == "" {
		return "/license.xml"
	}
	return strings.TrimSuffix(st.BaseURL, "/") + "/license.xml"
}

// stylesheet serves the site's CSS.
//
// Served from memory rather than from disk on each request, and never resolved
// against a caller-supplied path: a public server that maps a URL onto a
// filename is one traversal bug away from serving the token store. There is one
// stylesheet, read with the design when the site was built, and the route
// returns it or 404s.
func (st *Site) stylesheet(w http.ResponseWriter, r *http.Request) {
	if st.Stylesheet == "" {
		http.NotFound(w, r)
		return
	}
	// Asked for again with every page, as the page is, and answered 304 by
	// its ETag when it has not changed. It was kept for an hour, on the
	// reasoning that it changed only when the operator restarted; the site
	// now takes the design with each publish (designreload.go), and a reader
	// who had opened a page in the hour before one was handed the published
	// page over the stylesheet from before it.
	//
	// Set before the 304 too, so a browser holding a copy stored under the
	// hour takes this policy with its next answer.
	sum := sha256.Sum256([]byte(st.Stylesheet))
	tag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", tag)
	w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
	if etag.Matches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(st.Stylesheet)))
	_, _ = io.WriteString(w, st.Stylesheet)
}

// lastChanged is each page's date at the commit head, worked out once per
// commit and remembered until the site serves another.
//
// LastChanged walks back through up to five thousand commits of history and
// reads the tree of each, and the sitemap asked it on every request: about
// 11 ms for a one-page site after five hundred publishes and rising with
// every publish, on the address crawlers ask for most, which anybody may
// ask for as often as they like. The answer is a fact about the commit, as
// fixed as the commit is, so the key is the commit, as it is for the
// decoded pages (pagecache.go): a publish moves the ref, the next request
// asks with a different head, and nothing remembered for the old one can
// answer it.
//
// Under the lock, so the requests that arrive together after a publish walk
// once between them. A walk that fails is not remembered, and the sitemap
// goes without dates, as it did. The map is shared between callers, who
// only read it.
func (st *Site) lastChanged(head string) map[string]time.Time {
	if st.LastChanged == nil || head == "" {
		return nil
	}
	st.lastMu.Lock()
	defer st.lastMu.Unlock()
	if st.lastAt != nil && st.lastHead == head {
		return st.lastAt
	}
	changed, err := st.LastChanged(head)
	if err != nil {
		return nil
	}
	st.lastHead, st.lastAt = head, changed
	return changed
}

// sitemap lists the live pages with the date each last actually changed.
func (st *Site) sitemap(w http.ResponseWriter, r *http.Request) {
	if st.BaseURL == "" {
		// Refused rather than guessed from the Host header. Host is
		// attacker-controlled, and a sitemap built from it is a way to make a
		// crawler fetch somebody else's URLs believing they are yours.
		http.Error(w, "no base URL is configured, so absolute URLs cannot be "+
			"produced; run with --base-url https://example.com",
			http.StatusNotFound)
		return
	}
	live := st.served()
	if live == "" {
		http.NotFound(w, r)
		return
	}
	// Through the same accessor as everything else, so the sitemap cannot
	// advertise a page the page handler refuses to serve.
	pages, _, err := st.pages()
	if err != nil {
		http.Error(w, "the site could not be read", http.StatusInternalServerError)
		return
	}

	changed := st.lastChanged(live)

	names := make([]string, 0, len(pages))
	for name := range pages {
		names = append(names, name)
	}
	sort.Strings(names)

	base := strings.TrimSuffix(st.BaseURL, "/")
	present := map[string]bool{}
	for _, name := range names {
		present[name] = true
	}

	entries := make([]seo.Entry, 0, len(names))
	var standsFor []string
	variants := st.variants(pages)
	for _, name := range names {
		// A page that stands for records is no address of its own: each
		// record's page is, and is listed below.
		if d, ok := detailOf(pages[name]); ok {
			if d.Declared() {
				standsFor = append(standsFor, name)
			}
			continue
		}
		// Not a page that asks to be left out, nor a copy of one elsewhere,
		// nor a version of one here that a test or a rule serves.
		if !Listed(base, name, st.Index, pages[name], variants) {
			continue
		}
		loc := base + "/" + name
		if name == st.Index {
			loc = base + "/"
		}
		e := seo.Entry{Loc: loc, LastMod: changed[name]}

		// hreflang, for the languages this page genuinely exists in. Computed
		// from what is actually published rather than from what is configured,
		// because a declared language with no translation is the case that
		// sends a reader to a page that is not there.
		if st.Locales != nil {
			_, page := st.Locales.Split(name)
			for _, a := range st.alternates(page, present) {
				e.Alternates = append(e.Alternates, seo.Alternate{
					Locale: string(a.Locale), Href: a.Href})
			}
			if len(e.Alternates) < 2 {
				// One alternate is the page pointing at itself, which says
				// nothing and adds bytes to every crawl.
				e.Alternates = nil
			}
		}
		entries = append(entries, e)
	}
	var timed []string
	for _, name := range standsFor {
		more, l := st.recordEntries(base, name, pages[name], seo.MaxURLsPerSitemap-len(entries))
		entries = append(entries, more...)
		if l != nil && l.Timed() {
			timed = append(timed, l.Name)
		}
	}

	out, err := seo.Sitemap(entries)
	if err != nil {
		http.Error(w, forVisitor(err), http.StatusInternalServerError)
		return
	}
	h := w.Header()
	// A validator, which this route had none of.
	//
	// A sitemap is fetched by every search engine that indexes the site, and
	// this one served a kilobyte with no ETag and no Cache-Control at all —
	// so every crawler took all of it, every time, whatever it already had.
	//
	// The commit is the whole of what it depends on: the pages, their names,
	// and the date each last changed are all read from it, so a sitemap built
	// from one commit is the same bytes every time. Revalidated rather than
	// held, like a page, because a new page should be crawlable now and not
	// in an hour.
	// And the minute, when what it lists depends on the clock: an event's
	// page goes when the event is over, with nothing published. And the
	// variants, which a test starting or stopping changes the same way.
	if tag := st.contentTag(st.timedTag("sitemap"+variantsTag(variants), timed)); tag != "" {
		h.Set("ETag", tag)
		h.Set("Cache-Control", "public, max-age=0, must-revalidate")
		if etag.Matches(r.Header.Get("If-None-Match"), tag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	h.Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = io.WriteString(w, out)
}

// contentTag is an entity tag for a document derived from the whole published
// set.
//
// The commit is the whole of what such a document depends on, so the tag is
// that plus a name for which document it is — two routes built from the same
// commit are not the same bytes, and giving them the same tag would tell a
// cache holding one that the other had not changed.
//
// Empty when nothing is published, which the caller reads as "send no
// validator": a document with no content behind it has no version to name.
func (st *Site) contentTag(what string) string {
	commit := st.served()
	if commit == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(what + "\x00" + commit))
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

// redirected sends the response if this path has moved, and reports whether it
// did.
//
// Checked before anything else, because a redirect that only fires when the
// target does not exist is a redirect that stops working the moment somebody
// creates a page with the old name.
func (st *Site) redirected(w http.ResponseWriter, r *http.Request) bool {
	m := st.Redirects
	if st.RedirectsAt != nil {
		m = st.RedirectsAt()
	}
	rd, ok := m.Lookup(r.URL.Path)
	if !ok {
		return false
	}
	target := rd.To
	// A relative target keeps the query string, so a link with tracking
	// parameters survives the move.
	if r.URL.RawQuery != "" && !strings.Contains(target, "?") &&
		!strings.Contains(target, "://") {
		target += "?" + r.URL.RawQuery
	}
	w.Header().Set("Location", target)
	// A permanent redirect is cached by browsers effectively forever, so it is
	// worth being explicit that this is deliberate.
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(rd.Status())
	return true
}

// Licence is the terms an operator sets for automated use of their content.
//
// Really Simple Licensing, whose 1.0 specification was finalised in December
// 2025. The premise is worth stating because it is a change of shape rather
// than a new file: robots.txt says whether to crawl, and this says on what
// terms — attribution, a licence to point at, or a fee.
//
// Emitted honestly. RSL is young and enforcement depends on crawlers choosing
// to honour it, exactly as robots.txt always has. What it does is make the
// terms machine-readable and explicit, so "we never said they could" becomes a
// document with a date rather than an argument afterwards.
type Licence struct {
	// Permits says what automated use is allowed: "train", "search",
	// "ai-summarize", or "none".
	Permits []string
	// Prohibits is the same vocabulary, for what is refused.
	Prohibits []string
	// Attribution is a URL a crawler should credit.
	Attribution string
	// Contact is where to ask, which is the part that makes a refusal a
	// negotiation rather than a wall.
	Contact string
	// Standard names a well-known licence, if one applies.
	Standard string
}

// licence serves the RSL document.
//
// Refused rather than invented when nothing is configured: a licence file
// asserting terms nobody chose is worse than none, because a crawler will
// honour it and the operator never agreed to it.
func (st *Site) licence(w http.ResponseWriter, r *http.Request) {
	if st.Licence == nil {
		http.NotFound(w, r)
		return
	}
	l := st.Licence

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<rsl xmlns="https://rslstandard.org/rsl">` + "\n")
	b.WriteString(`  <content url="/">` + "\n")
	for _, p := range l.Permits {
		fmt.Fprintf(&b, "    <permits type=%q/>\n", p)
	}
	for _, p := range l.Prohibits {
		fmt.Fprintf(&b, "    <prohibits type=%q/>\n", p)
	}
	if l.Standard != "" {
		fmt.Fprintf(&b, "    <legal type=\"license\">%s</legal>\n",
			escapeXMLText(l.Standard))
	}
	if l.Attribution != "" {
		fmt.Fprintf(&b, "    <copyright>%s</copyright>\n",
			escapeXMLText(l.Attribution))
	}
	if l.Contact != "" {
		fmt.Fprintf(&b, "    <contact>%s</contact>\n", escapeXMLText(l.Contact))
	}
	b.WriteString("  </content>\n</rsl>\n")

	w.Header().Set("Content-Type", "application/rsl+xml; charset=utf-8")
	_, _ = io.WriteString(w, b.String())
}

// escapeXMLText escapes the characters that must be escaped in XML content.
//
// Hand-written rather than reached for, because the set is fixed and a licence
// document that fails to parse because somebody's company name contains an
// ampersand is a licence nothing reads.
func escapeXMLText(s string) string { return xmlTextReplacer.Replace(s) }

// Built once rather than per element of per document.
var xmlTextReplacer = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// searchAPI answers a query, for a program.
//
// This used to be the only way in, on the argument that a rendered results page
// would need the template language to "loop over something the server computed
// at request time" and that a site wanting one should fetch this — "the one
// place a published site legitimately needs a script".
//
// Both halves were wrong. The language loops over request-time data everywhere:
// a listing with a parameter is resolved from the query string on every request
// and rendered as feeds. And the script was forbidden by this site's own
// Content-Security-Policy, with no setting to open it, so the sanctioned route
// to the feature was one the product blocks.
//
// So /search renders, and this stays for what it is actually good for: a
// program asking a question and getting an answer it does not have to parse out
// of markup.
func (st *Site) searchAPI(w http.ResponseWriter, r *http.Request) {
	if st.searchIndex() == nil {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query().Get("q")
	if utf8.RuneCountInString(q) > maxQuery {
		// Bounded before tokenising. A very long query is not a search, and
		// the work of tokenising it is work somebody else chose for this
		// machine to do.
		http.Error(w, "the query is too long", http.StatusBadRequest)
		return
	}

	visible, oids, err := st.pages()
	if err != nil {
		http.Error(w, st.whyNothing(), http.StatusServiceUnavailable)
		return
	}
	results := st.searchVisible(q, visible, oids, 20)

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	// No caching. A results page cached by a proxy is a results page served to
	// somebody who searched for something else.
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"query":   q,
		"results": results,
		"count":   len(results),
	})
}

// searchVisible is a search answered only from pages a visitor may read now.
//
// The index is built from everything published, so it holds pages for
// members and pages whose publish window has not opened or has closed. Both
// the search page and the API answered from it unfiltered, and so named
// those pages — title and address — to anybody who searched for a word in
// them. Filtering the results stopped that and left the scores counting
// them: BM25 weighs a word by how many pages hold it and a page by the
// average length, and /search.json and /ask return the score, so a visible
// page's score for "merger" fell when an embargoed press release
// mentioning one was published. So a visitor's search is answered from an
// index of the visible pages alone (visibleSearch), and the filter stays
// as the guard it was.
func (st *Site) searchVisible(q string, visible map[string]any, oids map[string]string, n int) []search.Result {
	out := []search.Result{}
	idx := st.visibleSearch(visible, oids)
	if idx == nil {
		return out
	}
	for _, res := range idx.Search(q, n) {
		if _, ok := visible[res.Page]; ok {
			out = append(out, res)
		}
	}
	return out
}

// visibleSearch is the index of the pages a visitor may read now, built
// again when that set changes: a publish, or a publish window opening or
// closing. Keyed by each page's name and object id, as an assistant's
// index is (assistantIndex), so the same pages are not indexed twice. Nil
// when the site has no search.
func (st *Site) visibleSearch(visible map[string]any, oids map[string]string) *search.Index {
	full := st.searchIndex()
	if full == nil {
		return nil
	}
	names := make([]string, 0, len(visible))
	for n := range visible {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	h.Write([]byte(full.Commit))
	for _, n := range names {
		h.Write([]byte("\x00" + n + "\x00" + oids[n]))
	}
	key := hex.EncodeToString(h.Sum(nil))
	st.visibleMu.Lock()
	defer st.visibleMu.Unlock()
	if st.visibleIdx == nil || st.visibleKey != key {
		st.visibleIdx, st.visibleKey = search.Build(full.Commit, visible), key
	}
	return st.visibleIdx
}

// searchIndex is the search index to answer from. With IndexLive it is
// the index of the commit published now, built again under its own lock
// the first time it is asked for after a publish; the build is once per
// publish, not per request. With nothing published it is what there was.
func (st *Site) searchIndex() *search.Index {
	if !st.IndexLive {
		return st.Search
	}
	live := st.served()
	st.searchMu.Lock()
	defer st.searchMu.Unlock()
	if live == "" || (st.Search != nil && st.Search.Commit == live) {
		return st.Search
	}
	pages, err := site.PagesAt(st.Store, live)
	if err != nil {
		return st.Search
	}
	// As readers get them: a reusable block is no result of its own.
	st.Search = search.Build(live, site.WithBlocks(pages))
	return st.Search
}

// PermissionsPolicy is what a published page may ask the browser for.
//
// Only features Chromium recognises. "bluetooth" is not one, and naming it
// made every page of every site log an error in its visitors' consoles while
// denying nothing; the admin's own policy never named it.
const PermissionsPolicy = "camera=(), geolocation=(), payment=(), usb=(), serial=(), hid=(), " +
	"display-capture=(), microphone=(self)"

// securityHeaders for a public site.
//
// The CSP is nearly as strict as the admin's, with one difference: the service
// worker needs to be loadable, and published pages may carry images. Everything
// executable stays forbidden, which costs nothing because the template language
// cannot produce script in the first place.
func (st *Site) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()

		// The generated policy when there is one, and the old fixed policy
		// otherwise.
		//
		// The fixed one contained `img-src 'self' data: https:`, and that last
		// token permits images from every host that speaks TLS — which is
		// every host. It is what a hand-written policy decays into: widened
		// once so a page would render, never narrowed again, because narrowing
		// means knowing what the content references and nobody does. The
		// generator does: it reads the URLs out of the content and names the
		// hosts. The fallback is kept only for a server constructed without
		// one, which is a test.
		name, value := "Content-Security-Policy", defaultCSP
		if st.CSP != nil {
			if n, send := st.CSP(); send {
				name, value = n, st.CSPValue()
			} else {
				name = ""
			}
		}
		if name != "" {
			if st.OnViolation != nil {
				value = withReporting(value)
				h.Set("Reporting-Endpoints", `csp="`+ReportsPath+`"`)
			}
			h.Set(name, value)
			if st.Offline {
				allowWorker(h, OfflineScript)
			}
			if st.appFor(r) {
				allowScript(h, NativeScript)
			}
			if st.OfflineForms {
				allowWorker(h, OfflineFormsScript)
			}
		}

		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		// What a page may ask the browser for. The microphone stays for
		// this site's own pages, where a chatbot listens on the device
		// (askvoice); everything else no page here uses is switched off,
		// so nothing injected into one could ask for it either.
		h.Set("Permissions-Policy", PermissionsPolicy)
		// A window this site opens, or that opens it, shares no handle
		// with the other: no window.opener for a page elsewhere to steer.
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		st.setSpeculationHeader(w)

		// Vary, whenever this site has more than one language.
		//
		// Not cosmetic and not optional. A response that depends on
		// Accept-Language and does not say so is one a shared cache hands to
		// the next visitor in the wrong language — and the bug is invisible
		// from the origin, which is serving everybody correctly. It is found
		// by a customer in another country, weeks later, and is very hard to
		// believe.
		if st.Locales != nil && len(st.Locales.Locales) > 1 {
			h.Add("Vary", i18n.VaryHeader)
		}
		if st.HSTS > 0 {
			// Only when the operator has said this process is the edge. Set
			// wrongly on a host that later needs plain HTTP, HSTS is not
			// quickly undone — browsers remember it for the max-age whatever
			// the server later says.
			h.Set("Strict-Transport-Security",
				fmt.Sprintf("max-age=%d", int(st.HSTS.Seconds())))
		}
		next.ServeHTTP(w, r)
	})
}

// defaultCSP is what a Site with no generated policy serves.
const defaultCSP = "default-src 'none'; img-src 'self' data:; " +
	"style-src 'self' 'unsafe-inline'; script-src 'self'; manifest-src 'self'; " +
	"connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// pages returns the live content and the tree that names each page's hash:
// for a site of files alone, without what needs an answer (filesonly.go).
func (st *Site) pages() (map[string]any, map[string]string, error) {
	if m := st.making; m != nil && m.pages != nil {
		return maps.Clone(m.pages), m.hashes, nil
	}
	pages, tree, err := st.published()
	if err != nil || !st.FilesOnly {
		return pages, tree, err
	}
	out := make(map[string]any, len(pages))
	for name, body := range pages {
		out[name], _ = st.withoutAnswers(body)
	}
	// What a page says of what happens with what people do on it was true of
	// another app: of this one on the owner's computer, or as it began.
	was, now := privacy.Ours, []string(nil)
	if st.Letterbox == nil {
		was, now = privacy.OfLetterbox, privacy.Before
	} else {
		now = st.privacyNow(out)
	}
	for name, body := range out {
		out[name], _ = privacy.Retold(body, was, now)
	}
	if st.making != nil {
		st.making.pages, st.making.hashes = maps.Clone(out), tree
	}
	return out, tree, nil
}

// published is the live content as it was written.
func (st *Site) published() (map[string]any, map[string]string, error) {
	live := st.served()
	if live == "" {
		return nil, nil, fmt.Errorf("nothing is published")
	}
	// Decoded once per commit, filtered by the clock every time. See
	// pagecache.go: the decode is the expensive half and cannot go stale,
	// because the key is the content; the publish window is the cheap half and
	// must not be cached, because it depends on the time.
	set, err := st.decoded(live)
	if err != nil {
		return nil, nil, err
	}
	out, visible := set.visibleAt(st.moment())
	return out, visible, nil
}

// membersOnlyPages is the published pages for members, visible now.
func (st *Site) membersOnlyPages() (map[string]any, error) {
	live := st.served()
	if live == "" {
		return nil, fmt.Errorf("nothing is published")
	}
	set, err := st.decoded(live)
	if err != nil {
		return nil, err
	}
	out, _ := set.membersAt(st.moment())
	return out, nil
}

// memberPage is a members-only page, its object id, and whether it is one.
func (st *Site) memberPage(name string) (any, string, bool) {
	if !st.membersOn() {
		return nil, "", false
	}
	live := st.served()
	if live == "" {
		return nil, "", false
	}
	set, err := st.decoded(live)
	if err != nil {
		return nil, "", false
	}
	pages, ids := set.membersAt(st.moment())
	body, ok := pages[name]
	return body, ids[name], ok
}

func (st *Site) page(w http.ResponseWriter, r *http.Request) {
	// The mining reservation, before anything can return. A crawler that took
	// the page has been told on the response that carried it, which is the
	// point of putting it in a header rather than only in a file it might not
	// fetch.
	st.tdmHeaders(w)

	// Redirects first. One that only fires when the target is missing stops
	// working the moment somebody creates a page with the old name — which is
	// the most likely thing to happen after a migration.
	if st.redirected(w, r) {
		return
	}

	name := strings.Trim(r.URL.Path, "/")
	if name == "" {
		name = st.Index
	}

	pages, tree, err := st.pages()
	if err != nil {
		st.nothingToShow(w, r)
		return
	}
	body, ok := pages[name]
	if ok && r.Method != http.MethodGet && r.Method != http.MethodHead {
		// It was drawn in answer to any word at all, DELETE and TRACE among
		// them, as if something had been done.
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "a page is only read", http.StatusMethodNotAllowed)
		return
	}
	forMembers := false
	// A page's Markdown copy, when NAME.md is not a page of its own.
	if !ok && st.pageMarkdown(w, r, pages, name) {
		return
	}
	// The IndexNow key, at the address the notices name.
	if !ok && st.IndexNowKey != nil {
		if k := st.IndexNowKey(); k != "" && name == k+".txt" {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			_, _ = w.Write([]byte(k))
			return
		}
	}
	if !ok {
		// A page for members: served to one who is signed in, privately, and
		// to anybody else as a page saying so. Not part of pages, so nothing
		// below this — experiments, the sitemap, feeds — ever sees it.
		if mbody, oid, isMembers := st.memberPage(name); isMembers {
			if _, in := st.signedIn(r); !in {
				if a := formBack(r); a != nil {
					// Signed out while they were writing.
					st.formAlone(w, r, a)
					return
				}
				st.membersOnlyGate(w, "/"+name)
				return
			}
			body, ok, forMembers = mbody, true, true
			tree = map[string]string{name: oid}
		}
	}
	if !ok {
		// Before giving up: a two-segment path may be a record on a page that
		// declares a detail route. Tried here rather than as its own mux
		// pattern, because the base is a page name and the mux would have to
		// know every one of them at registration time.
		if st.detailRoute(w, r, pages, name) {
			return
		}
		// The site's agent interface, asked for by any method but the POST
		// it takes (nlwebMCP). Its transport has a client open GET /mcp for
		// messages from the server and requires a server with none to answer
		// 405, as the admin's endpoint does. This answered the site's HTML
		// 404, which a client takes for a server that is gone, and counted
		// the site's own address as somebody hunting for the admin's. Here,
		// after the redirects and the pages, so a page published at /mcp is
		// still served there.
		//
		// A browser asking for a page is still told there is none by the
		// site's own page (nlwebMCP), and is not counted as hunting either:
		// while the site has the tool, the address is its own.
		if r.URL.Path == "/mcp" && st.searchIndex() != nil {
			if asksFor(r, "text/html") && !asksFor(r, "text/event-stream") {
				st.notFoundPage(w, r)
				return
			}
			w.Header().Set("Allow", http.MethodPost)
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "the site's agent interface takes POST only", http.StatusMethodNotAllowed)
			return
		}
		// The site's own 404, not Go's plain-text one. This is the route a
		// visitor reaches from a stale link; the asset and JSON routes above
		// keep the plain response, because a stylesheet request answered with
		// an HTML page is worse than one answered with a string.
		//
		// Not for a page the store holds and cannot read. One page object
		// altered on disk was answered "There is nothing at this address. It
		// may have been moved or removed", which is what a page taken down
		// says, and nothing on the site said otherwise.
		if st.unreadablePage(name) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "this page cannot be shown just now", http.StatusServiceUnavailable)
			return
		}
		st.notFound(w, r)
		return
	}

	// An experiment on this page serves the variant's content at this
	// address. See experiments.go.
	// A booking whose deposit is not simply paid has a page of its own.
	if r.URL.Query().Get("booking") != "" && len(bookingsOnPage(body)) > 0 && st.toDeposit(w, r, name) {
		return
	}
	served, inExperiment, personal := name, false, false
	if forMembers {
		// No experiment and no personalisation on a members' page: both
		// choose between public pages.
	} else if v, vbody, ok, ruled := st.personalFor(r, name, pages); ok {
		// A rule decides first. An experiment on the same page is not run
		// for this visitor: their version was chosen by who they are, and
		// counting them in a random split would bias it.
		served, body, inExperiment = v, vbody, true
	} else if v, vbody, ok := st.variantFor(r, name, pages); ok {
		served, body, inExperiment = v, vbody, true
	} else {
		// No rule picked this visitor out, but one is on the page: what
		// they are served is the page for those it does not pick out.
		personal = ruled
	}

	// What the page is drawn from, as far as it can be told without drawing
	// it: whoever has the same is given the same drawing (drawn.go). Its own
	// content first. A page with listings reads records that hash says nothing
	// about, so the tree they read and the arguments they were given are in it
	// too, and so is each thing below that changes with nothing published.
	from := tree[served]
	args := firstOf(r.URL.Query())
	if names := st.readsListings(body); len(names) > 0 {
		from = st.timedTag(renderTag(from, st.dataTree(), names, args), names)
	}
	if st.BuyTag != nil && len(listing.On(body)) > 0 {
		if bt := st.BuyTag(); bt != "" {
			from += "-" + bt
		}
	}
	from = st.threadsTag(from, name, commentsOn(body))
	// The site's assistant, when it has a button on this page.
	launcher, launch := st.launcherFor(r, r.URL.Path)
	if launch {
		from += "-" + launcherTag(launcher, r.URL.Path)
	}
	// The scripts that run on it, which an approval given or taken back
	// changes with nothing published (userscripts.go); for this visitor,
	// whose consent decides the ones that need it (consent.go).
	run := st.runnableScripts()
	asked := consentAsked(run)
	visitor := visitorConsent(r, asked)
	onPage, boxed := pageScriptsFor(name, body, run, visitor, st.guarded(body))
	onPage = st.aloneOnly(onPage)
	if t := scriptsTag(onPage, boxed); t != "" {
		from += "-" + t
	}
	asks := len(st.asksOn(name, body, run)) > 0
	if asks {
		from += "-" + visitor.tag()
	}
	// A sign-up's words are the page's, and whether it takes one is not: it
	// opens when mail is set up, with no publish to change the tag.
	_, signup := newsletterSection(body)
	if signup {
		from += map[bool]string{true: "-nl1", false: "-nl0"}[st.newsletterReady()]
	}
	// A variant's canonical link names the page it is served at, which a
	// test starting or stopping changes with nothing published.
	if of, ok := st.variants(pages)[name]; ok {
		from += "-v" + variantsTag(map[string]string{name: of})
	}
	// The language it is served in and the languages it links, which a
	// translation published or taken down changes with this page untouched.
	lang := st.languageOf(name, served, pages)
	if lt := lang.tag(); lt != "" {
		from += "-l" + lt
	}
	lang.announce(w.Header())
	// Left out of search results when it asks to be, on the response a
	// crawler reads as well as in the page.
	if seo.NoIndex(body) {
		w.Header().Set("X-Robots-Tag", "noindex")
	}
	// Set on every answer, conditional ones too: a 304 replaces the policy a
	// cache stored with the page, and one without this hash would stop the
	// script the cached page carries.
	live := st.liveOn(r, body)
	if live {
		allowScript(w.Header(), liveHash)
	}
	var helps map[string]bool
	if live {
		helps = st.helpsOn(body)
	}
	if len(helps) > 0 {
		allowScript(w.Header(), fieldHash)
		allowDevice(w.Header(), helps)
	}
	reminds := live && st.remindsOn(body)
	if reminds {
		allowWorker(w.Header(), remindHash)
	}
	away := live && st.awayOn(body)
	if away {
		allowScript(w.Header(), awayHash)
		if r.Header.Get(awayHeader) == awayPage {
			if m, in := st.signedIn(r); in {
				w.Header().Set(awayWhose, appMark(m.ID))
			}
			r = r.WithContext(forDevice(r.Context()))
		}
	}
	copied := r.Header.Get(CopyHeader) != ""
	if launch && !copied {
		allowScript(w.Header(), agentHash)
		allowFrameSelf(w.Header())
	}
	allowPageScripts(w.Header(), onPage, boxed)
	// Free times change with every booking and every minute that passes,
	// and a page showing one visitor's booking is theirs alone: neither is
	// stored by anybody, and neither is answered "not modified".
	booking := len(bookingsOnPage(body)) > 0 && st.bookingsOn()
	// What an app's people keep is drawn for whoever is asking.
	keeps := len(appOn(body)) > 0 && st.memberDataOn()
	// And an app's tabs, for a member who is shown more of them.
	theirs := st.ownTabs(w, r)
	// What a page says after a sign-up is said to the one who signed up.
	signedUp := signup && (r.URL.Query().Get("newsletter") != "" || r.URL.Query().Get("newsletter_error") != "")
	shared := false
	if signedUp {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Robots-Tag", "noindex")
	} else if booking {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if r.URL.Query().Get("booking") != "" {
			w.Header().Set("X-Robots-Tag", "noindex")
		}
	} else if keeps {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Vary", "Cookie")
		w.Header().Set("Referrer-Policy", "same-origin")
		if forMembers {
			w.Header().Set("X-Robots-Tag", "noindex")
		}
	} else if forMembers {
		// One member's request, never a shared cache's. no-store rather
		// than private: a browser back button on a shared computer should
		// not show it after its member has signed out.
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Vary", "Cookie")
		w.Header().Set("X-Robots-Tag", "noindex")
	} else if inExperiment || personal || asks || theirs {
		// Private: a shared cache holding one visitor's variant would hand
		// it to everybody, which ends the experiment and ruins its data.
		//
		// And on a page a rule is on, for the visitors it does not pick out
		// too. Their answer was "public", with nothing saying it depended on
		// their language, device, referrer or the hour, so a CDN in front of
		// the site kept the first one and handed it to the French, the phone
		// and the out-of-hours visitors after it, and no rule was ever seen.
		//
		// And on a page whose scripts wait for a visitor's consent: one who
		// agreed must not be handed the page of one who did not, nor the
		// other way, which would run a script for somebody who said no.
		w.Header().Set("Cache-Control", "private, max-age=0, must-revalidate")
		if asks {
			w.Header().Add("Vary", "Cookie")
			w.Header().Add("Vary", "Sec-GPC")
		}
	} else {
		w.Header().Set("Cache-Control", "public, max-age=0, must-revalidate")
		// The same for everybody: with a query, or in a static copy, it is
		// the one asker's.
		shared = r.URL.RawQuery == "" && r.Header.Get(CopyHeader) == "" && !sentBack(r)
	}

	if names := listing.On(body); len(names) > 0 && st.Listings == nil {
		// The hole this was written to prevent, and it happened anyway: the
		// admin got a resolver and the public server did not, so a page that
		// showed its listing in preview rendered without it for readers —
		// silently, because a missing section looks like a section with
		// nothing in it. Found by publishing the page and looking at it.
		st.unassembled(w, nil, "this page could not be assembled")
		return
	}
	// A form that was not taken, to be shown again on this page.
	again, onIt := formBack(r), false
	draw := func() (string, string, error) {
		html, stamps, err := st.draw(r, name, body, tree[served], args)
		if err != nil {
			return "", "", err
		}
		html = lang.in(html)
		if again != nil {
			html, onIt = again.into(html)
		}
		html = saysPage(html, name)
		if live {
			html = insertBeforeHead(html, liveScript())
		}
		if away {
			html = insertBeforeHead(html, awayScript())
		}
		if reminds {
			html = insertBeforeHead(html, remindScript())
		}
		if len(helps) > 0 {
			html = insertBeforeHead(html, "<script>"+fieldJS+"</script>\n")
		}
		html = WithApp(html, body)
		if launch {
			html = insertBeforeHead(html, `<link rel="stylesheet" href="/agent.css">`)
			html = insertBeforeBodyEnd(html, launcherMarkup(launcher, r.URL.Path, copied))
		}
		// The question, to a visitor who has one to answer, and the way back to
		// it, to one who answered. Neither in a static copy, which asks nobody.
		if asks && !visitor.static {
			switch {
			case asked.stillAsks(visitor):
				html = insertBeforeHead(html, `<link rel="stylesheet" href="/consent.css">`)
				html = insertBeforeBodyEnd(html, consentBanner(asked, visitor, r.URL.Path))
			case visitor.chosen:
				html = insertBeforeHead(html, `<link rel="stylesheet" href="/consent.css">`)
				html = insertBeforeBodyEnd(html, consentAgain(r.URL.Path))
			}
		}
		if m := pageScriptsMarkup(onPage, boxed); m != "" {
			html = insertBeforeBodyEnd(html, m)
		}
		at := "/" + name
		if name == st.indexName() {
			at = "/"
		}
		html = st.native(r, html, at, theirs)
		html = st.annotateTools(InItsWords(html))
		return html, st.drawnTag(html, stamps), nil
	}
	var html, tag string
	if shared {
		html, tag, err = st.drawings.get(r.URL.Path+"\x00"+from, draw)
	} else {
		html, tag, err = draw()
	}
	if again != nil && (err != nil || !onIt) {
		st.formAlone(w, r, again)
		return
	}
	if err != nil {
		problem := "this page could not be assembled"
		if errors.Is(err, errTemplate) {
			problem = "template error"
		}
		st.unassembled(w, err, problem)
		return
	}
	if again != nil {
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("ETag", tag)
	}
	if !booking && !keeps && !signedUp && etag.Matches(r.Header.Get("If-None-Match"), tag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	st.originTrial(w.Header())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(html)))
	if sentBack(r) {
		w.WriteHeader(http.StatusUnprocessableEntity)
	}
	_, _ = io.WriteString(w, html)
}

// errTemplate is a layout that failed while it was being drawn through.
var errTemplate = errors.New("template error")

// draw is a page drawn through its layout, its head filled in, and the form
// stamps in it.
func (st *Site) draw(r *http.Request, name string, body any, hash string, args map[string]string) (string, []string, error) {
	// One context builder, shared with the accessibility gate, the preview and
	// every export. They used to build their own and disagree: the gate that
	// refuses a publish was judging a page with no navigation and no listings
	// in it, which is not the page anybody is served.
	from := st.sourcesFor(r)
	if membersOnly(body) {
		// The menu names the pages for members to the member it is drawn
		// for; a page for everybody names none.
		from.Theirs, _ = st.membersOnlyPages()
	}
	src, stamps := stampsIn(from)
	ctx, err := src.For(name, body, args)
	if err != nil {
		// A page whose listings cannot be resolved is a broken page, not a
		// page with an empty section. Rendering it without them would ship a
		// listing-shaped hole that nobody notices until somebody asks why the
		// table is empty. A value in the address a listing refuses is not
		// that: see unassembled.
		return "", nil, err
	}
	_, layout, err := st.Layouts.For(body)
	if err != nil {
		// A page asking for a layout this site does not have is a broken page,
		// not a page to render through something else. Rendering it through the
		// default would serve a document nobody designed with no message
		// anywhere saying so.
		return "", nil, err
	}
	// What readers are told about how the page came to say what it says,
	// for a layout that prints it (render.ShowsDisclosure): EU AI Act
	// Article 50(4). Looked up only then, so a site whose layouts never
	// show it reads no provenance for it here.
	if render.ShowsDisclosure(layout) {
		if d := st.disclosureOf(name, hash); d != "" {
			ctx["provenance"] = map[string]any{"disclosure": d}
		}
	}
	html, err := tmpl.Render(layout, ctx)
	if err != nil {
		return "", nil, fmt.Errorf("%w: %w", errTemplate, err)
	}
	return st.injectHead(html, name, hash, body), *stamps, nil
}

// unassembled answers a page that could not be built for this request.
//
// A value in the address that a listing on the page refuses, a capital
// letter or a space in a slug or a stray character, is the visitor's
// mistake: 400, naming the parameter but not repeating the value, as
// /catalogue.json already answers it. It was answered 500 "this page could
// not be assembled", which monitoring counts as the site failing, from a
// link a newsletter wrote with a capital letter. Anything else is this
// site's trouble and stays a 500. Neither is kept by any cache or answers
// to the page's ETag: the headers set for the page it was to be no longer
// describe what is sent.
func (st *Site) unassembled(w http.ResponseWriter, err error, problem string) {
	h := w.Header()
	h.Del("ETag")
	h.Del("Content-Language")
	h.Set("Cache-Control", "no-store")
	var bad *listing.BadArg
	if errors.As(err, &bad) {
		http.Error(w, "this address gives "+bad.Param+" a value this page cannot use",
			http.StatusBadRequest)
		return
	}
	if err != nil && st.OnTrouble != nil {
		st.OnTrouble(err)
	}
	http.Error(w, problem, http.StatusInternalServerError)
}

// injectHead adds the manifest link and the provenance marking.
//
// Inserted before </head> rather than asked of the template author, because a
// legal marking that depends on every template remembering to include a partial
// is a marking that will be missing from the one template nobody checked.
func (st *Site) injectHead(html, page, hash string, body any) string {
	return st.injectHeadAt(html, page, "", hash, body)
}

// injectHeadAt is injectHead for the page of one record that page draws,
// the record named by key in its address (/page/key); "" for the page
// itself.
func (st *Site) injectHeadAt(html, page, key, hash string, body any) string {
	var b strings.Builder
	b.WriteString(`<link rel="manifest" href="/manifest.webmanifest">` + "\n")
	b.WriteString(st.iconLink())
	if st.Offline {
		b.WriteString(offlineTag)
	}
	if st.OfflineForms {
		b.WriteString(offlineFormsTag)
	}

	// The catalogue, so an agent finds it without being told where to look.
	//
	// A feed nobody can discover is a feed nobody reads. Shopping agents arrive
	// at a page, not at a well-known path, so the page is where the pointer has
	// to be — the same reason the manifest link is here rather than only in a
	// file a browser might request.
	//
	// Only when one is configured. A link to a route that 404s teaches whatever
	// followed it that this site's metadata is unreliable, which is worse than
	// having none.
	if st.Catalogue != "" {
		b.WriteString(`<link rel="alternate" type="application/json" ` +
			`href="/catalogue.json" title="Product catalogue">` + "\n")
	}
	// The site's events, as a calendar to subscribe to.
	if st.Events != "" {
		b.WriteString(`<link rel="alternate" type="text/calendar" ` +
			`href="/events.ics" title="Events">` + "\n")
	}
	// The feed, for the same reason and in the same place. A reader's software
	// looks for this link in the head; a feed at an address nobody advertises
	// is a feed nobody subscribes to.
	if st.Feed != "" {
		b.WriteString(`<link rel="alternate" type="application/atom+xml" ` +
			`href="` + atomPath + `" title="` + escape(st.Name) + `">` + "\n")
		b.WriteString(`<link rel="alternate" type="application/feed+json" ` +
			`href="` + jsonPath + `" title="` + escape(st.Name) + `">` + "\n")
	}

	// Where this page lives, and whether a search engine may list it. The
	// canonical link only when the layout wrote none: a layout that names
	// one has decided.
	//
	// Looked for in the page itself, its ASCII letters folded as HTML folds
	// them. strings.ToLower of the page copied the whole of every page served
	// on a site with an address, which was 5 to 7 per cent of the CPU of
	// serving the fullest starter page once the tag searches stopped lowering
	// it, and it read rel="canonİcal", which names no canonical, as one, so
	// the page went out without its address.
	//
	// A variant names the page a test or a rule serves it at (Variants).
	pages, _, perr := st.pages()
	c := seo.Canonical(st.BaseURL, page, st.Index, body)
	if key != "" {
		c = st.recordURL(page, key)
	} else if perr == nil {
		c = st.canonicalIn(page, body, st.variants(pages))
	}
	if c != "" && asciifold.Index(html, `rel="canonical"`) < 0 {
		b.WriteString(`<link rel="canonical" href="` + escape(c) + `">` + "\n")
	}
	if seo.NoIndex(body) {
		b.WriteString(`<meta name="robots" content="noindex">` + "\n")
	}
	// Its words alone, for a reader's agent.
	if perr == nil && pages[page] != nil && page != askPageName && page != searchPageName {
		mdName := page
		if page == st.Index {
			mdName = "index"
		}
		if key != "" {
			mdName = page + "/" + url.PathEscape(key)
		}
		b.WriteString(`<link rel="alternate" type="text/markdown" href="/` + escape(mdName) + `.md">` + "\n")
	}

	// What this page is, for a reader that is not a person. Built here rather
	// than in the layout because JSON inside a script element needs JSON
	// escaping, and the renderer escapes for HTML — see structured.go.
	b.WriteString(pageStructuredData(page, body, st.Name, st.BaseURL))
	if key == "" {
		b.WriteString(st.businessLD(page, body))
	}

	if st.LoadProvenance != nil {
		if idx, err := st.LoadProvenance(); err == nil {
			if rec, ok := idx.Get(page); ok && rec.ContentHash == hash {
				if st.FilesOnly {
					rec = *rec.Nameless()
				}
				b.WriteString(rec.MetaTags())
				if ld, err := rec.JSONLD(); err == nil && rec.SourceType.RequiresDisclosure() {
					b.WriteString(`<script type="application/ld+json">` + "\n")
					b.WriteString(ld)
					b.WriteString("\n</script>\n")
				}
			}
		}
	}

	return insertBeforeHead(html, b.String())
}

// disclosureOf is the sentence a reader is shown about how page was
// written, when its provenance record is bound to hash, the content served,
// and says a model wrote some or all of it; "" otherwise. Bound as the mark
// in the head is (injectHeadAt), so the two never say different things.
func (st *Site) disclosureOf(page, hash string) string {
	if st.LoadProvenance == nil || hash == "" {
		return ""
	}
	idx, err := st.LoadProvenance()
	if err != nil {
		return ""
	}
	rec, ok := idx.Get(page)
	if !ok || rec.ContentHash != hash {
		return ""
	}
	if st.FilesOnly {
		rec = *rec.Nameless()
	}
	return rec.Disclosure()
}

// insertBeforeHead puts markup at the end of the document head.
//
// One function, because the provenance marking and the product structured data
// both need it and two copies would be two places to get the "no head" case
// wrong. Prepending when there is no head is worse than nothing — it would put
// meta tags outside the document — so the page is served as it is and the
// absence shows up in `provenance check` rather than being papered over.
//
// Found in the page itself, not in strings.ToLower of it: a Turkish title
// lowered a byte shorter for every İ, and the marking went inside </title>.
func insertBeforeHead(html, markup string) string {
	if markup == "" {
		return html
	}
	head := asciifold.Index(html, "</head>")
	if head < 0 {
		return html
	}
	return html[:head] + markup + "\n" + html[head:]
}

// firstColour is the configured colour, or the fallback when there is none.
func firstColour(configured, fallback string) string {
	if c := strings.TrimSpace(configured); c != "" {
		return c
	}
	return fallback
}

// manifest describes the site to a browser being asked to install it.
func (st *Site) manifest(w http.ResponseWriter, r *http.Request) {
	b, _ := json.MarshalIndent(st.manifestDoc(st.appFor(r)), "", "  ")
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = w.Write(b)
}

// manifestDoc is the manifest, of an app or of a site that is none, which the
// install check reads as a browser would (appcheck.go).
func (st *Site) manifestDoc(app bool) map[string]any {
	doc := map[string]any{
		// Its identity as an installed app, apart from where it starts: a
		// browser that derives one from start_url treats the app as another
		// app, installed again, the day start_url changes.
		"id":               "/",
		"name":             st.Name,
		"short_name":       shorten(st.Name),
		"description":      st.Description,
		"start_url":        "/",
		"scope":            "/",
		"display":          "standalone",
		"background_color": firstColour(st.Background, "#ffffff"),
		"theme_color":      firstColour(st.ThemeColour, "#0b5c6b"),
		// What an installed site is shown as, so it is not a letter on a
		// tile the platform chose (icon.go). It works offline only where
		// the site keeps pages for that (site.offline, offline.go).
		"icons": st.iconManifest(),
		// A link to the site opened while it is open as an app goes to the
		// window already open, rather than opening the app a second time.
		"launch_handler": map[string]any{"client_mode": []string{"navigate-existing", "auto"}},
	}
	// What the site looks like, so a browser shows its larger install
	// dialog rather than a bare prompt (screenshot.go).
	if sc := st.screenshotManifest(); len(sc) > 0 {
		doc["screenshots"] = sc
	}
	// Shortcuts, from the site's own navigation.
	//
	// What a long-press on the installed icon offers. Derived rather than
	// configured separately: the menu is already the answer to "what are the
	// important places on this site", and a second list would be one more
	// thing to keep in step with the first.
	//
	// Pages only. An external target in a shortcut sends somebody out of the
	// installed app from its own icon, which is not what they pressed it for,
	// and a heading is not a destination at all.
	if sc := st.shortcuts(app); len(sc) > 0 {
		doc["shortcuts"] = sc
	}
	// The share sheet, when the operator has pointed it at a form.
	if sh := st.shareManifest(app); sh != nil {
		doc["share_target"] = sh
	}
	if app {
		// Its bars are the page's colour, which each page says again for
		// light and for dark (native.go), and on a computer the title bar's
		// room is its own, where the system gives it.
		doc["theme_color"] = doc["background_color"]
		doc["display_override"] = []string{"window-controls-overlay", "standalone"}
	}
	return doc
}

// shortcuts builds the manifest's shortcut list from the site's menu.
//
// Four at most. The specification sets no limit and platforms quietly impose
// their own — Android shows four — so a longer list is silently truncated by
// somebody else's rule rather than by a decision here.
//
// An app's are its tabs, without the front page, which the icon itself
// opens.
func (st *Site) shortcuts(app bool) []map[string]any {
	out := make([]map[string]any, 0, 4)
	add := func(label, href string) {
		if len(out) < 4 {
			out = append(out, map[string]any{"name": label, "url": href})
		}
	}
	if app {
		first, rest := st.tabs(false)
		for _, t := range append(first, rest...) {
			if t.Href != "/" && sameorigin.Path(t.Href) {
				add(t.Label, t.Href)
			}
		}
		return out
	}
	m := st.mainMenu()
	if m == nil {
		return nil
	}
	for _, it := range m.Items {
		// Top-level pages only. A nested item is a detail of a section rather
		// than one of the four things somebody reaches for first.
		if it.Kind != menu.Page || it.Parent != "" || it.Target == "" {
			continue
		}
		if label := strings.TrimSpace(it.Label); label != "" {
			add(label, "/"+it.Target)
		}
	}
	return out
}

// serviceWorker is the worker that keeps the pages read on a device for
// when the network is lost, registered by every page of a site that reads
// offline (site.offline, offline.go); on any other site, the worker that
// removes itself and what an earlier one kept.
//
// Deliberately small and deliberately conservative. A service worker is the one
// piece of script a quilzo site ships, and a caching bug in one is uniquely
// unpleasant: it persists across reloads and serves stale content to somebody
// who cannot work out why. So it is network-first — the network wins whenever it
// answers, and the cache is only consulted when it does not.
//
// That is the opposite of the usual advice for speed, and the right trade for a
// CMS: publishing must take effect immediately, and a stale page is a worse
// failure than a slow one.
func (st *Site) serviceWorker(w http.ResponseWriter, r *http.Request) {
	js := st.workerJS()
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(js))
}

func (st *Site) offline(w http.ResponseWriter, r *http.Request) {
	// An app's own, in its look and with its tabs, all of which the worker
	// keeps. The link looks again at the address that was asked for, which
	// is the one this page is shown at.
	if st.appFor(r) {
		st.plain(w, r, http.StatusOK, plainPage{title: "You are offline", class: "qz-offline",
			text:     "This page opens when the connection is back. What you opened before may still be here.",
			linkText: "Try again"})
		return
	}
	// Plain, self-contained, and accessible: it is shown to somebody who has
	// already lost the network, so it cannot fetch anything.
	//
	// It promises only what the worker that shows it does (serviceWorker).
	// It said the page asked for "has not been visited on this device" and
	// that "pages you have already opened remain available": the worker
	// keeps no booking, conversation, search or members' page, so it shows
	// this to somebody going back to one they opened a minute ago, and on a
	// site that does not read offline nothing keeps a copy at all.
	html := `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Offline — ` + escapeText(st.Name) + `</title>
<style>body{font-family:system-ui,sans-serif;max-width:34rem;margin:4rem auto;padding:0 1rem;
line-height:1.6}h1{font-size:1.5rem}</style></head>
<body><main><h1>You are offline</h1>
<p>No copy of this page is kept on this device. Where this site keeps pages for
reading offline, it keeps the ones opened here, and never a booking, a
conversation, a search or a members' page.</p>
<p><a href="/">Try the home page</a></p></main></body></html>`
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(html))
}

func (st *Site) robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "User-agent: *\nAllow: /\n")

	// The sitemap is advertised only when there is one to advertise, and only
	// as an absolute URL.
	//
	// Both halves were wrong. The directive was emitted unconditionally, so a
	// site started without a base URL — which is the default — told every
	// crawler to fetch a sitemap that answers 404. And it was relative, which
	// the robots.txt specification does not permit for this directive: it is
	// the one field that must be absolute, because a sitemap may live on
	// another host.
	if st.BaseURL != "" {
		fmt.Fprintf(w, "\nSitemap: %s/sitemap.xml\n",
			strings.TrimRight(st.BaseURL, "/"))
	}
	// One of the channels RSL uses to advertise terms. Pointing at it from
	// robots.txt is what makes it discoverable by a crawler that already reads
	// robots.txt, which is all of them.
	if st.Licence != nil {
		if st.BaseURL != "" {
			fmt.Fprintf(w, "License: %s/license.xml\n",
				strings.TrimRight(st.BaseURL, "/"))
		} else {
			fmt.Fprintf(w, "License: /license.xml\n")
		}
		// And the same terms as Content-Signal directives, for the crawlers
		// that read robots.txt and have never heard of RSL. See
		// contentsignals.go: derived from the licence, never configured
		// separately, because a second place to write a policy is a second
		// place for it to disagree.
		contentSignals(w, &crawl.Terms{
			Permits: st.Licence.Permits, Prohibits: st.Licence.Prohibits,
		})
	}
}

// llms is a curated index for language models.
//
// Emitted because it costs a few lines, and labelled honestly because the
// evidence does not support more. Adoption sits around one site in ten, roughly
// four in ten of those files are plugin stubs, and as of early 2026 no major
// crawler — OpenAI, Google, Anthropic, Meta, Mistral — commits to reading it;
// they fetch the HTML instead. It is a community convention with no standards
// body behind it.
//
// So it is here as a cheap bet rather than a feature, and the README says the
// same. Shipping it as "AI-ready" would be selling a file nothing reads.
func (st *Site) llms(w http.ResponseWriter, r *http.Request) {
	pages, _, err := st.pages()
	if err != nil {
		http.Error(w, st.whyNothing(), http.StatusServiceUnavailable)
		return
	}
	names := make([]string, 0, len(pages))
	for n := range pages {
		names = append(names, n)
	}
	sort.Strings(names)

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "# %s\n\n", st.Name)
	if st.Description != "" {
		fmt.Fprintf(w, "> %s\n\n", st.Description)
	}
	if d, ok := st.business(); ok {
		fmt.Fprintf(w, "## About the business\n\n")
		for _, line := range strings.Split(strings.TrimSpace(d.Text(st.Name, st.today())), "\n") {
			fmt.Fprintf(w, "- %s\n", line)
		}
		fmt.Fprintf(w, "\n")
	}
	if st.searchIndex() != nil {
		fmt.Fprintf(w, "## Ask\n\n- [Ask this site in plain words](/ask?query=&streaming=false): NLWeb; "+
			"answers with the published pages that match, as schema.org objects. The same over MCP at /mcp.\n\n")
	}
	if _, ok := st.eventsListing(); ok {
		fmt.Fprintf(w, "## Events\n\n- [Every event still to come](/events.ics): an iCalendar file; "+
			"each event's own page carries schema.org Event data.\n\n")
	}
	fmt.Fprintf(w, "## Pages\n\n")
	base := strings.TrimSuffix(st.BaseURL, "/")
	variants := st.variants(pages)
	for _, n := range names {
		// What the sitemap lists, by the sitemap's rule. A page records are
		// drawn with is no page of its own (its copy was a heading or
		// nothing: /product.md, two bytes), and a page that asks to be left
		// out of search results, or copies one elsewhere, was listed here
		// for every model while the sitemap left it out. A record's page is
		// linked from the copy of the listing that shows it, and offers its
		// own copy there; a variant's is the page it is served at.
		if _, ok := detailOf(pages[n]); ok || !Listed(base, n, st.Index, pages[n], variants) {
			continue
		}
		title := n
		if m, ok := pages[n].(map[string]any); ok {
			if t, ok := m["title"].(string); ok && t != "" {
				title = t
			}
		}
		md := n
		if n == st.Index {
			md = "index"
		}
		fmt.Fprintf(w, "- [%s](/%s.md)\n", title, md)
	}
}

// shorten is the manifest's short name: what an installed site is labelled
// under its icon, where about twelve characters fit.
//
// Whole words of the name, as many as fit, and the first twelve bytes only
// when its first word alone is longer, cut where a character ends. It was
// the first twelve bytes whatever was there: "Brasserie Léon" was labelled
// "Brasserie L" and half an é, which every platform draws as U+FFFD, and
// "Sample restaurant" was labelled "Sample resta". A word with no letter or
// digit in it is not left at the end, so "Smith & Jones Ltd" is "Smith"
// rather than "Smith &".
func shorten(name string) string {
	const fits = 12
	if utf8.RuneCountInString(name) <= fits {
		return name
	}
	words := strings.Fields(name)
	kept, n := 0, 0
	for i, w := range words {
		size := utf8.RuneCountInString(w)
		if i > 0 {
			size++
		}
		if n+size > fits {
			break
		}
		n += size
		kept = i + 1
	}
	for kept > 0 && !strings.ContainsFunc(words[kept-1], func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	}) {
		kept--
	}
	if kept == 0 {
		return plaintext.Clip(strings.TrimSpace(name), fits, "")
	}
	return strings.Join(words[:kept], " ")
}

func escapeText(s string) string { return textReplacer.Replace(s) }

// Built once rather than per line of every generated document.
var textReplacer = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")

// Fingerprint is a stable identifier for the whole published site, for anything
// that wants to know whether it has changed without diffing it.
func (st *Site) Fingerprint() string {
	_, tree, err := st.pages()
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(tree))
	for n := range tree {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte(tree[n]))
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

var _ = time.Now // reserved for cache-age reporting

// ref is the store ref this site serves.
func (st *Site) ref() string {
	if st.Ref == "" {
		return site.RefLive
	}
	return st.Ref
}

// served is the commit this site serves: Commit when it is set, and
// otherwise whatever its ref names now.
func (st *Site) served() string {
	if st.Commit != "" {
		return st.Commit
	}
	return st.Store.GetRef(st.ref())
}

// sources is what a template may see on this server.
//
// Built per request rather than held, because the menus are re-read per request
// and the published page set is what menu targets are checked against — an
// entry naming a page whose expiry has passed disappears from the navigation at
// the same moment the page stops answering, rather than at the next publish.
// srcSet answers what narrower copies an asset has.
//
// Read from the library through the same lookup that serves the bytes, so a
// candidate in a srcset is a file this site will actually hand over. A site
// with no library, or a picture with no renditions, gets an empty string and
// the layout emits no attribute — which is what every page did before
// renditions existed.
func (st *Site) srcSet(id string) string {
	if st.MediaStat == nil {
		return ""
	}
	f, err := st.MediaStat(id)
	if err != nil {
		return ""
	}
	return f.SrcSet("/media")
}

// tracks answers what caption files a video has, in the shape a template
// walks.
//
// Plain maps and strings, because that is all the template language reads. The
// paths are built here rather than in the layout for the reason the srcset is:
// a layout that guessed at the address of a caption would emit a <track>
// pointing at nothing, and a track pointing at nothing is worse than none —
// a browser offers the reader a language that turns out to be empty.
func (st *Site) tracks(id string) []any {
	if st.MediaStat == nil {
		return nil
	}
	f, err := st.MediaStat(id)
	if err != nil || len(f.Tracks) == 0 {
		return nil
	}
	out := make([]any, 0, len(f.Tracks))
	for _, t := range f.Tracks {
		out = append(out, map[string]any{
			"src": "/media/" + t.ID, "lang": t.Lang,
			"label": t.Label, "kind": t.Kind, "default": t.Default,
		})
	}
	return out
}

// mediaInfo answers what a stored file is: a picture or a recording, whether
// a recording has sound, and its description. A backdrop is drawn from the
// first, and a silent recording's text alternative from the other two.
func (st *Site) mediaInfo(id string) (render.MediaInfo, bool) {
	if st.MediaStat == nil {
		return render.MediaInfo{}, false
	}
	f, err := st.MediaStat(id)
	if err != nil {
		return render.MediaInfo{}, false
	}
	sound, known := f.SoundKnown()
	return render.MediaInfo{Kind: string(f.Kind), Sound: sound, SoundKnown: known, Alt: f.Alt}, true
}

// poster answers where a still from a recording is served.
func (st *Site) poster(id string) string {
	if st.MediaStat == nil {
		return ""
	}
	f, err := st.MediaStat(id)
	if err != nil || f.Poster == "" {
		return ""
	}
	return "/media/" + f.Poster
}

// formData resolves a declared form for a template.
//
// Read from the same set the submit handler validates against, so what a page
// shows and what the server accepts cannot disagree — which is the failure that
// made a page's own copy of the field list a bad idea.
func (st *Site) formData(name string) map[string]any {
	if st.Forms == nil || st.Forms.Set == nil {
		return nil
	}
	set, err := st.Forms.Set()
	if err != nil {
		return nil
	}
	f, ok := set.Get(name)
	if !ok {
		return nil
	}
	fields := make([]render.FormField, 0, len(f.Fields))
	for _, fl := range f.Fields {
		out := render.FormField{
			Name: fl.Name, Label: fl.Label, Help: fl.Help,
			Required: fl.Required, Autocomplete: fl.Autocomplete(),
			Optional: fl.When == nil && fl.Optional(),
		}
		if fl.When != nil {
			// Not required in the markup: a hidden control that is
			// required stops the form being sent. The server requires
			// it when it is asked.
			out.Required, out.When = false, f.Words(fl.When)
		}
		switch fl.Kind {
		case form.Para:
			out.Textarea = true
		case form.Agree:
			out.Checkbox = true
		case form.Choice:
			out.Choices = fl.Choices
		case form.File:
			out.File, out.Accept = true, fl.AcceptTypes()
		default:
			out.Type = fl.Input()
			if fl.Kind == form.Number {
				out.Step = "any"
			}
		}
		fields = append(fields, out)
	}
	data := render.FormOf(f.Name, f.Label, f.Intro, f.Told(), "", fields)
	if f.StyleSheet() != "" {
		data["style"] = "/form/" + f.Name + ".css"
	}
	if f.HasFiles() {
		data["multipart"] = true
	}
	return data
}

// sources is what a template may see of the site as it is served now.
func (st *Site) sources() render.Sources {
	pages, _, err := st.pages()
	if err != nil {
		pages = nil
	}
	return st.Sources(pages)
}

// sourcesFor is sources for one request: for a static copy's (CopyHeader),
// a form's stamp is when the version being copied was made rather than when
// this page was rendered.
//
// The stamp is the time a page was served, for a form's timing check, and a
// static copy has no server to serve it or to take what its forms send. As
// the render time it made every copy of a site with a form different bytes,
// every second: `quilzo ipfs verify` told somebody a correct upload made two
// seconds earlier did not match, and content_id gave three identifiers in
// three seconds for one site, the opposite of what an identifier computed
// from the content is for.
func (st *Site) sourcesFor(r *http.Request) render.Sources {
	src := st.sources()
	if r.Header.Get(CopyHeader) != "" {
		at := time.Unix(0, 0)
		if c, err := st.Store.GetCommit(st.served()); err == nil {
			at = time.Unix(c.At, 0)
		}
		src.Now = func() time.Time { return at }
		// And unsigned: the copy's bytes are its identifier, and a key
		// is this server's, not the content's. Nothing answers its forms.
		src.Stamp = nil
	}
	// Each component as this visitor gets it: a frame for a script their
	// consent allows, a question for one it does not yet (consent.go).
	asked, _ := st.consentAsking()
	src.Component = st.componentFor(visitorConsent(r, asked))
	src.AppData = st.appDataFor(r)
	src.Booking = st.bookingFor(r)
	return src
}

// Sources is what a template may see when it renders one of pages: the one
// context, which this site serves, `quilzo render` draws, the admin's
// preview shows and both publish gates judge. Each listing, post and event
// in it is read where the site's listings read, so one built to render a
// commit is given listings at that commit's tree (renderSiteFor in
// cmd/quilzo, and the admin's own when it is not handed this).
//
// There were three. The command line's had the icon, members, buttons and
// pictures and no forms, boards, bookings, newsletter, events or posts; the
// admin's had menus, listings and pictures only. So on a page naming a form
// `quilzo render` and the gate in `quilzo publish` drew no form, the preview
// drew neither the form nor the icon a visitor gets, and no gate ever judged
// the form markup a visitor is served.
func (st *Site) Sources(pages map[string]any) render.Sources {
	src := render.Sources{Name: st.Name, IconStyle: st.IconStyle, Scheme: st.Scheme, Listings: st.Listings, Pages: pages,
		SrcSet: st.srcSet, Tracks: st.tracks, Poster: st.poster, Media: st.mediaInfo,
		Form: st.formData, Thread: st.threadData, Buy: st.buying(), Booking: st.bookingData,
		Newsletter: st.newsletterData, Events: st.eventsData, Posts: st.postsData, Stamp: st.stamp,
		Component: st.componentFor(consent{}), AppData: st.appDataSample, Business: st.businessData, Shop: st.shopRows, Reviews: st.reviewsData}
	if _, ok := st.iconFile(); ok {
		src.Icon = "/media/" + st.Icon
		src.IconInitial = st.IconInitial
	}
	src.Members = st.membersOn() && !st.FilesOnly
	if st.Menus != nil {
		if set, err := st.Menus(); err == nil {
			src.Menus = set
		}
		// A navigation that cannot be read is a site with no navigation, not a
		// page that fails to render: one unreadable file must not take the
		// whole site down when the page itself is fine.
	}
	return src
}

// offlineWorker is the worker's part that keeps pages for reading offline
// (site.offline).
const offlineWorker = `// quilzo service worker. Network-first: publishing must take effect at once,
// and a stale page is worse than a slow one.
//
// Registered by every page of this site, which keeps the pages read here
// for reading offline (site.offline).
//
// quilzo-v2, not v1: the worker that filled quilzo-v1 kept every answer, a
// booking, a conversation and a members' page among them. Activating deletes
// every cache but this one, which is how what it kept leaves the device.
const CACHE = 'quilzo-v2';
const OFFLINE = '/offline';
// What an app keeps for one person (appaway.go), and the page of it there is
// for an address when the network is gone.
const MINE = 'quilzo-mine';
let lost = () => undefined;

const keeps = (res, url) => {
  const cc = (res.headers.get('Cache-Control') || '').toLowerCase();
  return res.ok && !cc.includes('no-store') && !cc.includes('private') && url.search === '';
};

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(CACHE).then((c) => c.add(OFFLINE)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== CACHE && k !== MINE).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

self.addEventListener('fetch', (e) => {
  if (e.request.method !== 'GET') return;
  const url = new URL(e.request.url);
  if (url.origin !== self.location.origin) return;

  e.respondWith(
    fetch(e.request)
      .then((res) => {
        // An answer the site marks no-store or private (a booking with its
        // cancel link, a conversation, a shared draft, a members' page) and
        // an address with a query (one visitor's search or sign-up) are
        // that visitor's alone, and are not kept on a device the next
        // person may open.
        if (keeps(res, url)) {
          const copy = res.clone();
          caches.open(CACHE).then((c) => c.put(e.request, copy));
        }
        return res;
      })
      .catch(() =>
        caches.open(CACHE).then((c) => c.match(e.request).then((hit) => hit ||
          (e.request.mode !== 'navigate' ? Response.error() : Promise.resolve(lost(url)).then((mine) => mine || c.match(OFFLINE)))))
      )
  );
});
`

// keepNothingWorker is the worker's start on a site that keeps no pages
// but needs a worker for something else (notifications, forms that wait):
// it deletes whatever an earlier worker kept, and keeps nothing itself.
const keepNothingWorker = `// quilzo service worker. This site keeps no pages for reading offline
// (site.offline is off); the worker is here for what follows, and deletes
// what an earlier one kept on this device.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => {
  e.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});
`

// workerJS is /sw.js: one worker, made of the parts the site's features
// need, or the worker that retires itself when none needs one.
func (st *Site) workerJS() string {
	push := st.Push != nil
	if !st.Offline && !push && !st.OfflineForms {
		return retiringWorker
	}
	js := keepNothingWorker
	if st.Offline {
		js = offlineWorker
		if st.isApp() {
			js += st.nativeWorker()
			if st.memberDataOn() {
				js += st.awayWorker()
			}
		}
	}
	if st.OfflineForms {
		js += formsWorker(st.formsNeverKept())
	}
	if push {
		js += st.pushWorker()
	}
	return js
}
