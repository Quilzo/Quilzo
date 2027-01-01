// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/analytics"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/crawl"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/experiment"
	"github.com/quilzo/quilzo/internal/listen"
	"github.com/quilzo/quilzo/internal/personalise"
	"github.com/quilzo/quilzo/internal/profile"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/search"
	"github.com/quilzo/quilzo/internal/seo"
	"github.com/quilzo/quilzo/internal/shield"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/upkeep"
)

// cmdSite serves the published site.
//
// Separate from `serve`, which is the admin, and separate on purpose. They have
// different audiences, different auth, and different exposure: the admin belongs
// on loopback behind whatever you already trust, and this is the thing you point
// the internet at. Running both on one port would mean one misconfiguration
// exposes the editing interface.
func cmdSite(root string, args []string) error {
	// A public instance's root serves only what it was sent, with its own
	// server (outpostcmd.go).
	if isPublicInstance(root) {
		return errPublicInstance(root, "serves its own page and not a site")
	}
	if len(args) > 0 {
		switch args[0] {
		case "new":
			return siteNewCmd(root, args[1:])
		case "fill":
			return siteFillCmd(root, args[1:])
		case "kinds":
			if err := noArguments(args[1:]); err != nil {
				return err
			}
			return siteKindsCmd()
		case "import":
			return siteImportCmd(root, args[1:])
		case "view":
			return siteViewCmd(root, args[1:])
		case "check":
			return siteCheckCmd(root, args[1:])
		case "try":
			return siteTryCmd(root, args[1:])
		case "scripts":
			return siteScriptsCmd(root, args[1:])
		}
		// A word that is none of them is a mistyped one, and not the flags
		// to serve: `site fil` started the public server and hung the
		// terminal on it.
		if !strings.HasPrefix(args[0], "-") {
			return errMisused{fmt.Errorf("unknown site command %q; try new, fill, kinds, import, view, check, try, scripts, or flags to serve the site", args[0])}
		}
	}
	fs := flag.NewFlagSet("site", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8081", "listen address")
	tplDir := fs.String("templates", "templates", "where page.html lives")
	apiEnable := fs.Bool("api", false,
		"serve the content API at /api/v1")
	apiWritable := fs.Bool("api-writable", false,
		"allow PUT; a read API and a write API are different products. Needs --confine=false: the confined site cannot write the draft")
	baseURL := fs.String("base-url", "",
		"absolute origin, e.g. https://example.com — required for the sitemap")
	redirectFile := fs.String("redirects", "",
		"a redirect map, as written by quilzo import, laid over the site's own")
	name := fs.String("name", "", "site name, shown when installing")
	desc := fs.String("description", "", "site description")
	envName := fs.String("env", "",
		"which environment to serve; production by default")
	asItIs := fs.Bool("as-it-is", false,
		"show one person's own pages as visitors would get them now, before they are online; on their computer only")
	index := fs.String("index", "index",
		"the page served at / — no need to rename yours")
	confine := fs.Bool("confine", true,
		"run confined: read the store, write only the site's own state (Linux, Landlock)")
	prepare := fs.Bool("prepare", false,
		"make what the confined site writes, list it, and exit: for a service manager that makes the store read-only")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	if *prepare {
		abs, err := filepath.Abs(root)
		if err != nil {
			return err
		}
		paths, err := prepareSite(abs, true)
		if err != nil {
			return err
		}
		if w.JSON(map[string]any{"writes": paths}) {
			return nil
		}
		w.Human("the site writes only these; a service manager that makes the store read-only lets it write them:\n")
		for _, p := range paths {
			w.Human("  %s\n", p)
		}
		return nil
	}
	return serveSite(root, siteFlags{addr: *addr, tplDir: *tplDir, api: *apiEnable, apiWritable: *apiWritable,
		baseURL: *baseURL, redirectFile: *redirectFile, name: *name, desc: *desc, envName: *envName,
		index: *index, confine: *confine, asItIs: *asItIs})
}

// siteFlags is what `quilzo site` was started with.
type siteFlags struct {
	addr, tplDir, baseURL, redirectFile, name, desc, envName, index string
	api, apiWritable, confine, asItIs                               bool
}

// deskBox is the letterbox of a trial where the app runs on its owner's own
// computer, and nil where it is served to everybody.
func deskBox(root string) (*public.Letterbox, error) {
	if !fileExists(deskFile(root)) {
		return nil, nil
	}
	return public.Trial()
}

// serveSite serves the public site until it is stopped. It is apart from the
// command that starts it, which knows every other `quilzo site` command, so
// that a program holding the public part alone (front_js.go) holds only that.
func serveSite(root string, f siteFlags) error {
	// What happens here is the site's to record, in its own log: it may not
	// write the admin's (agenttriggers.go).
	eventSource = event.Site
	// A writable API is refused before anything is confined: the confined
	// site cannot write the draft it writes (errWritableAPIConfined).
	if writableAPIConfined(f.api && f.apiWritable, f.confine) {
		return errWritableAPIConfined
	}
	// The public site runs confined (siteconfine.go): re-executed under
	// Landlock before it opens anything, and checked once it is.
	switch {
	case os.Getenv(siteConfinedEnv) != "":
		if err := checkSiteConfined(root); err != nil {
			return err
		}
		w.Human("%sconfined: writes only the site's own state, never the store's policy, "+
			"tokens or configuration%s\n", dim, reset)
	case f.confine:
		if err := confineSite(root); err != nil {
			return err
		}
	default:
		fmt.Fprintf(os.Stderr, "  %snot confined (--confine=false): the site can write anything "+
			"the account running it can, the store's policy and tokens included%s\n", noteYellow, noteReset)
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	// One loader for the layouts, the theme, the fonts and the stylesheet, so
	// this server, the preview, the publish gate and every export render the
	// same page against the same design.
	design, err := loadDesign(f.tplDir)
	if err != nil {
		return err
	}
	for _, note := range design.Notes {
		w.Human("%s%s%s\n", dim, note, reset)
	}

	// Which environment this server is serving. Production unless told
	// otherwise, so a store that has never configured environments behaves
	// exactly as it always did.
	envSet, eerr := loadEnvs(root)
	if eerr != nil {
		return eerr
	}
	serving := envSet.Production()
	if f.envName != "" {
		env, ok := envSet.Lookup(f.envName)
		if !ok {
			return errNotFound{fmt.Errorf("there is no environment called %q", f.envName)}
		}
		serving = env
	}
	if f.asItIs {
		// Nobody has published it, so it is for the person who makes it: on
		// their own computer, and in a store that is theirs alone.
		if host, _, herr := net.SplitHostPort(f.addr); herr != nil || !connect.Loopback(host) || !isOnePersons(root) {
			return errMisused{errors.New("--as-it-is shows pages nobody has put before visitors yet, so it is for one person's web app on their own computer")}
		}
		serving = site.Env{Name: refHere, Ref: refHere}
	}
	if !serving.Production && !f.asItIs {
		// Said loudly. A non-production environment served on a public
		// address is content somebody believed was not published yet, and the
		// mistake is silent otherwise.
		fmt.Fprintf(os.Stderr, "  %sserving the %s environment, which is not "+
			"production%s\n", noteYellow, serving.Name, noteReset)
	}

	redirects, err := servedRedirects(root, f.redirectFile)
	if err != nil {
		return err
	}

	// Counting, once for the process: the counter is what the day's totals
	// are, and every build of the site counts into it. Written every thirty
	// seconds: a crash costs at most that much of the day's totals, and the
	// totals are all there is — see internal/analytics.
	//
	// Days written before an address that is somebody's key was counted
	// under its prefix are counted again first, so a conversation's secret
	// a visitor opened last week is not still listed to whoever reads the
	// totals (public.CountedAs).
	if err := analytics.Refold(analyticsDir(root), public.CountedAs); err != nil {
		fmt.Fprintf(os.Stderr, "analytics: the days already kept could not be counted again: %v\n", err)
	}
	open := analytics.Open
	if runtime.GOOS == "js" {
		// Online the program is put away between visitors (internal/analytics/held.go).
		open = func(dir string, now func() time.Time) (*analytics.Counter, error) {
			return analytics.OpenHeld(dir, filepath.Join(siteTempDir(root), "visitors-today.json"), now)
		}
	}
	counter, cerr := open(analyticsDir(root), nil)
	if cerr == nil {
		go func() {
			for range time.Tick(30 * time.Second) {
				_ = counter.Flush()
			}
		}()
	} else {
		fmt.Fprintf(os.Stderr, "analytics are off: %v\n", cerr)
	}

	// The shield: every signal the site sees is told to its playbooks, and
	// a feature it has turned down is turned down here (internal/shield).
	sh := newShieldHost(root)
	sh.where = shield.Site

	run := siteRun{root: root, store: s, index: f.index, name: f.name, description: f.desc,
		baseURL: f.baseURL, redirectFile: f.redirectFile, ref: serving.Ref,
		redirects: redirects, counter: counter, shield: sh}
	if run.box, err = deskBox(root); err != nil {
		return err
	}
	build := run.build
	st, serr := build(design, nil)
	if serr != nil {
		return serr
	}

	live := s.GetRef(serving.Ref)
	if live == "" && !besideAdmin() {
		fmt.Fprintf(os.Stderr, "  %s%snothing is published, so every page will "+
			"404%s\n", noteYellow, "", noteReset)
		fmt.Fprintf(os.Stderr, "  %squilzo publish%s\n", noteDim, noteReset)
	}
	if live != "" {
		if raw, perr := site.PagesAt(s, live); perr == nil {
			// As readers get them: a reusable block is no result of its own.
			pages := site.WithBlocks(raw)
			st.Search = search.Build(live, pages)
			fmt.Fprintf(os.Stderr, "  %ssearch: %d terms over %d pages%s\n",
				noteDim, st.Search.Size(), len(pages), noteReset)

			// The home page is the one URL every visitor tries and the one
			// this server cannot infer. It serves whatever page is named
			// "index"; a site whose pages are called home, main or landing
			// starts cleanly, reports how many pages it indexed, and answers
			// / with a 404 — and nothing says why.
			// The same class of silence as the index warning below: without a
			// base URL the sitemap answers 404 and robots.txt no longer
			// advertises one, so a site starts cleanly and is invisible to
			// every crawler. Said at startup, because nobody checks
			// /sitemap.xml on a site they have just brought up.
			if st.BaseURL == "" {
				fmt.Fprintf(os.Stderr, "  %sno --base-url, so there is no "+
					"sitemap and robots.txt does not advertise one%s\n",
					noteYellow, noteReset)
			}
			if _, ok := pages[st.Index]; !ok {
				fmt.Fprintf(os.Stderr, "  %sno page named %q, so / will 404%s\n",
					noteYellow, st.Index, noteReset)
				names := make([]string, 0, len(pages))
				for n := range pages {
					names = append(names, n)
				}
				sort.Strings(names)
				if len(names) > 6 {
					names = names[:6]
				}
				fmt.Fprintf(os.Stderr, "  %spublished: %s%s\n",
					noteDim, strings.Join(names, ", "), noteReset)
				fmt.Fprintf(os.Stderr, "  %srename one to index, or pass "+
					"--index NAME%s\n", noteDim, noteReset)
			}
		}
	}

	// Served through the reloader, which builds the site again when its
	// settings change, when a publish moves what it serves, and on SIGHUP
	// (designreload.go), so neither a font nor a setting waits for a restart.
	reloader := newSiteReloader(root, f.tplDir, s, serving.Ref, design, st, build)
	var handler http.Handler = reloader
	hupCtx, stopHup := context.WithCancel(context.Background())
	defer stopHup()
	onHangup(hupCtx, "site", reloader.Reload)
	// And once a second without a visitor, so a publish is taken with the
	// design its check read, not with whatever templates/ holds when
	// somebody next calls.
	go reloader.Watch(hupCtx)

	if f.api {
		if contentAPI == nil {
			return errors.New("this program is the public site alone and holds no content API")
		}
		if handler, err = contentAPI(root, f, s, serving, sh, handler); err != nil {
			return err
		}
	}

	// Who each request came from is decided once, at the edge, for the
	// site, the API and everything else on this listener (internal/clientip).
	// Then the shield's guard, so a blocked source reaches nothing.
	//
	// And the security profile's gate: an address of a feature it switches
	// off is not served (profilecmd.go).
	handler = edge(root, "site.trusted_proxy", sh.guard.Wrap(shield.Site,
		profileGate(root, profile.SiteSurface, handler)))

	srv := &http.Server{Addr: f.addr, Handler: handler}

	// Federation runs alongside serving: one loop notices a publish and queues
	// the pages that changed, the other empties the queue. Both were built and
	// neither was reachable — a followed site that confirmed nothing and posted
	// nothing — until this started them. It runs only when an operator has set
	// up an actor and a sender exists to send with; otherwise it returns at
	// once and the site serves exactly as before.
	// Not with social posting switched off by the security profile, whose
	// addresses the gate above refuses as well.
	if st.Federation != nil && st.Federation.Sender != nil && profileState(root).On("social") {
		fedCtx, stopFed := context.WithCancel(context.Background())
		defer stopFed()
		go st.Federate(fedCtx, st.Federation.Sender, func(err error) {
			fmt.Fprintf(os.Stderr, "  %sfederation: %v%s\n", noteDim, err, noteReset)
		})
		fmt.Printf("  %sfederating as @%s; publishes are announced to followers%s\n",
			dim, st.Federation.Actor.Handle, reset)
	}

	// Retention, in the process that takes the submissions in. See
	// internal/upkeep: this is the one directory the public server writes to,
	// and a form that declares how long it keeps an answer had nothing
	// enforcing that until this ran.
	if job, ok := retentionJob(root); ok {
		upkeepCtx, stopUpkeep := context.WithCancel(context.Background())
		defer stopUpkeep()
		go upkeep.Run(upkeepCtx, upkeep.Every, func(j upkeep.Job, n int, err error) {
			if err != nil {
				fmt.Fprintf(os.Stderr, "  %s%s: %v%s\n", noteDim, j.Name, err, noteReset)
				return
			}
			fmt.Printf("  %sretention: removed %s past the period their form "+
				"declares%s\n", dim, count(n, "submission"), reset)
		}, job)
	}

	fmt.Printf("site on http://%s\n", f.addr)
	if line := assumedProxy(root, "site.trusted_proxy"); line != "" {
		fmt.Printf("  %s%s%s\n", dim, line, reset)
	}
	fmt.Printf("  %sserving the %s environment; drafts are not public%s\n", dim, serving.Name, reset)
	// What installing the site offers, from the site as it was built
	// (public.Install), in one line; `quilzo site check` says all of it. In
	// yellow when nothing will offer to install it, since the browser says
	// nothing.
	install := reloader.Site().Install()
	colour := dim
	if install.Stops() {
		colour = yellow
	}
	fmt.Printf("  %s%s%s\n", colour, install.Summary(), reset)
	if fp := reloader.Site().Fingerprint(); fp != "" {
		fmt.Printf("  %spublished fingerprint %s%s\n", dim, fp, reset)
	} else {
		fmt.Printf("  %snothing is published yet; run quilzo publish%s\n", yellow, reset)
	}
	// listen.Media rather than Default: this server sends video, and a
	// deadline on the whole response would cut off the reader it exists for.
	// The media route sets its own, derived from the size it is about to
	// send. See internal/listen.
	//
	// A proxy in front, and this machine, are many visitors on one address,
	// so the share of connections one source may hold is not theirs.
	lim := listen.Media()
	lim.Shared = sharedPeers(root, "site.trusted_proxy")
	lim.Stop = stopsWithInput()
	return lim.Serve(srv)
}

// licenceFrom builds the crawl terms from configuration, or nil for none.
//
// nil rather than an empty Licence when nothing is configured. An RSL document
// with no grants in it is not "no terms" — it reads as terms that permit
// nothing, and a crawler honouring it would stop indexing a site whose
// operator never made that decision.
func licenceFrom(cfg *config.Config) (*public.Licence, error) {
	permits := splitTerms(cfg.Raw("licence.permits"))
	prohibits := splitTerms(cfg.Raw("licence.prohibits"))
	attribution := strings.TrimSpace(cfg.Raw("licence.attribution"))
	contact := strings.TrimSpace(cfg.Raw("licence.contact"))
	standard := strings.TrimSpace(cfg.Raw("licence.standard"))

	if len(permits) == 0 && len(prohibits) == 0 {
		// Attribution or a contact with nothing to attach them to is a
		// half-configured licence, and publishing it would assert terms the
		// operator did not finish choosing.
		if attribution != "" || contact != "" || standard != "" {
			return nil, fmt.Errorf(
				"licence.attribution, licence.contact and licence.standard " +
					"describe terms, and no terms are set. Add " +
					"licence.permits or licence.prohibits, or unset these — " +
					"publishing a licence nobody finished choosing is worse " +
					"than publishing none")
		}
		return nil, nil
	}

	for _, t := range append(append([]string{}, permits...), prohibits...) {
		if !validCrawlUse(t) {
			return nil, fmt.Errorf(
				"%q is not an automated use this can express; the vocabulary "+
					"is search, train, ai-summarize and none", t)
		}
	}

	// A use in both lists is a contradiction, and a reader resolving it either
	// way is guessing at what the operator meant. Refused at startup, where
	// somebody is watching, rather than served to a crawler that will act on
	// whichever half it read first.
	for _, p := range permits {
		for _, q := range prohibits {
			if p == q {
				return nil, fmt.Errorf(
					"licence.permits and licence.prohibits both name %q, so "+
						"the terms contradict themselves. A crawler would "+
						"act on whichever it read first", p)
			}
		}
	}

	return &public.Licence{
		Permits: permits, Prohibits: prohibits,
		Attribution: attribution, Contact: contact, Standard: standard,
	}, nil
}

// validCrawlUse reports whether a term is one this can express.
//
// A closed list, because the value is published to third parties who act on
// it: a typo in an open list becomes a grant nobody notices, and "trian" in
// the prohibits list is a site that thinks it refused training and did not.
func validCrawlUse(s string) bool {
	switch s {
	case "search", "train", "ai-summarize", "none":
		return true
	}
	return false
}

func splitTerms(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// crawlGate builds the enforcement side of the published licence.
//
// nil when nothing is configured, which is where every deployment starts: the
// terms publish and nothing enforces them, exactly as robots.txt has always
// worked.
func crawlGate(cfg *config.Config) (*public.CrawlGate, error) {
	price := strings.TrimSpace(cfg.Raw("crawl.price"))
	raw := strings.TrimSpace(cfg.Raw("crawl.keys"))
	if price == "" && raw == "" {
		return nil, nil
	}

	var keys []crawl.Key
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, ":", 3)
		if len(parts) != 3 {
			return nil, fmt.Errorf(
				"crawl.keys entry %q is not name:keyid:publickey", entry)
		}
		key, err := crawl.ParseKey(strings.TrimSpace(parts[0]),
			strings.TrimSpace(parts[1]), strings.TrimSpace(parts[2]))
		if err != nil {
			return nil, fmt.Errorf("crawl.keys: %w", err)
		}
		keys = append(keys, key)
	}

	// A price with nobody to charge is a price nothing can collect: without a
	// key no crawler can be identified, so every request is served. Refused at
	// startup where somebody is watching, rather than looking configured and
	// doing nothing.
	if price != "" && len(keys) == 0 {
		return nil, fmt.Errorf(
			"crawl.price is set and crawl.keys is empty, so no crawler can be " +
				"identified and every request would be served anyway. Add the " +
				"keys of the crawlers you mean to charge, or unset the price")
	}
	return &public.CrawlGate{Keys: keys, Price: price}, nil
}

// servedRedirects is the redirect map the site serves: its own, which a
// site brought from elsewhere fills in, with the file given laid over it.
//
// Read strictly, because a field this does not know is a redirect that does
// something other than what the file says. `"status": 301` is what every
// other tool's redirect file looks like, and it was accepted and ignored: the
// entry served a 307 while the file said permanent, so nothing updated a
// bookmark or a search index. Found by writing one.
func servedRedirects(root, file string) (*seo.Map, error) {
	var files []string
	if file != "" {
		if !fileExists(file) {
			return nil, fmt.Errorf("%s: no such redirect map", file)
		}
		files = append(files, file)
	}
	redirects, err := siteRedirects(root, files...)
	if err != nil || len(redirects) == 0 {
		return nil, err
	}
	m, err := seo.NewMap(redirects)
	if err != nil {
		// Refused at startup rather than at request time. A redirect map with
		// a loop in it should stop the server coming up, not send visitors
		// round in circles.
		return nil, fmt.Errorf("the redirects: %w", err)
	}
	return m, nil
}

// siteRun is what one run of `quilzo site` adds to every build of the site:
// its flags, the environment it serves, the counter and the shield.
//
// A type, because the site is built again when its settings change, when a
// publish moves what it serves and on SIGHUP (designreload.go), and every
// build has to be this one: a rebuilt site that forgot --index, or the
// shield, would be a different site from the one that was started.
type siteRun struct {
	root  string
	store *store.Store
	// index, name and description are the flags of the same names.
	index, name, description string
	baseURL, redirectFile    string
	// ref is the environment being served.
	ref       string
	redirects *seo.Map
	// counter is nil when the counts could not be opened.
	counter *analytics.Counter
	shield  *shieldHost
	// box is the trial: what somebody sends in their own app, on their own
	// computer, is a try and is kept nowhere (internal/public/trial.go).
	box *public.Letterbox
}

// build makes the site from a design, keeping what the site before it held
// for its visitors (carrySiteState). prev is nil for the first.
func (run siteRun) build(d *Design, prev *public.Site) (*public.Site, error) {
	// One builder, shared with the static bundle. See sitebuild.go: the
	// server and `ipfs write` used to assemble their own idea of what this
	// site is, and the bundle's was missing the sitemap, the licence, the
	// manifest, the structured data and the provenance marking.
	st, err := siteFor(run.root, d, siteOpts{
		BaseURL: run.baseURL,
		Box:     run.box,
		Ref:     run.ref,
		Note: func(format string, a ...any) {
			fmt.Fprintf(os.Stderr, format, a...)
		},
	})
	if err != nil {
		return nil, err
	}
	run.dress(st)
	// After dress, which writes to the new site's own parts: the carried
	// ones are serving requests.
	carrySiteState(prev, st)
	return st, nil
}

// dress sets what this run adds to a site that siteFor built.
func (run siteRun) dress(st *public.Site) {
	root, s := run.root, run.store
	// Set before anything reads it. It used to be assigned forty lines below
	// the startup check that consults it, so --index was applied to the
	// server and not to the warning: passing --index home still reported that
	// / would 404, correctly serving the page it had just said was missing.
	st.Index = run.index
	// Languages, if configured. A single-language site never sees this: the
	// sitemap is byte-identical to what it was before the feature existed.
	if locales, lerr := loadLocales(root); lerr == nil && locales != nil &&
		len(locales.Locales) > 1 {
		st.Locales = locales
	}
	// The index is built from what is live, at startup, and again from the
	// live commit after each publish (public.Site.IndexLive). Building it
	// from the draft would make the search box return pages nobody has
	// published, which is a content leak however it is labelled.
	st.IndexLive = true
	if run.ref != "" {
		st.Ref = run.ref
	}
	// lastmod is derived from history, and is asked for the commit the site
	// serves: once per commit, since a commit's history never changes and a
	// publish is a different commit (public.Site.lastChanged). It walked the
	// live ref's history whatever the site served, so a site serving another
	// environment listed its pages with live's dates.
	st.LastChanged = func(head string) (map[string]time.Time, error) {
		return seo.LastChanged(s, head, 5000)
	}
	st.Redirects = run.redirects
	st.RedirectsAt = reloadingRedirects(root, run.redirectFile, run.redirects)
	st.IndexNowKey = servedIndexNowKey(root)
	if run.name != "" {
		st.Name = run.name
	}
	if d := strings.TrimSpace(run.description); d != "" {
		st.Description = d
	}
	if run.counter != nil {
		st.Analytics = run.counter
		// Read per request, so starting or stopping a test from the admin
		// takes effect on the next visitor rather than on the next restart.
		//
		// With experiments or personalisation switched off by the security
		// profile, the set is empty, and every visitor is served the same
		// page (profilecmd.go).
		st.Experiments = func() (*experiment.Set, error) {
			if !profileState(root).On("experiments") {
				return &experiment.Set{}, nil
			}
			return experiment.Load(experimentsPath(root))
		}
		st.Personalise = func() (*personalise.Set, error) {
			if !profileState(root).On("personalisation") {
				return &personalise.Set{}, nil
			}
			return personalise.Load(personalisePath(root))
		}
	}
	if sh := run.shield; sh != nil {
		st.OnSignal = sh.signal
		if st.Assistants != nil {
			st.Assistants.Takeover = sh.takeover
		}
		st.Shield = sh.feature
		st.OnViolation = sh.violation
	}
}

// siteOrigin is the site's own origin for a request, as a DPoP proof names
// it: for a request to the host site.base_url names, that address's
// scheme, which a proxy that ends TLS in front of the site takes from the
// request; for any other, the request's own. A pipeline pushing evidence
// signed its proof for https://, the site behind the proxy saw http://,
// and every push was refused as a proof for another address. Nil when no
// base address is set, which is the request's own.
func siteOrigin(base string) func(*http.Request) string {
	u, err := url.Parse(strings.TrimSpace(config.SiteBase(strings.TrimSpace(base))))
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil
	}
	scheme, host := strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	return func(r *http.Request) string {
		if strings.ToLower(r.Host) == host {
			return scheme + "://" + r.Host
		}
		own := "http"
		if r.TLS != nil {
			own = "https"
		}
		return own + "://" + r.Host
	}
}
