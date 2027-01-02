// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Command quilzo is the engine under Quilzo, the program for Windows that one
// person uses on their own computer (cmd/quilzo-pc): the command line, the
// admin, the assistant, the public site and the interface for agents, in one
// program. The window shows the part of it that one person needs.
//
// The command line came first and that ordering was deliberate. A CMS whose
// primitives only exist behind a web UI cannot be scripted, reviewed in a pull
// request, or driven by an assistant without pretending to be a browser.
// Building the interface on a complete command line keeps every action
// available to a person, a script and an agent on equal terms — which is now a
// property the test suite asserts rather than an intention, because the gap
// between the three had grown to twenty-six capabilities before anybody counted.
package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/compliance"
	"github.com/quilzo/quilzo/internal/egress"
	"github.com/quilzo/quilzo/internal/ext"
	"github.com/quilzo/quilzo/internal/listing"
	"github.com/quilzo/quilzo/internal/profile"

	"github.com/quilzo/quilzo/internal/a11y"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/out"
	"github.com/quilzo/quilzo/internal/render"
	"github.com/quilzo/quilzo/internal/schema"
	"github.com/quilzo/quilzo/internal/site"
	"github.com/quilzo/quilzo/internal/store"
	"github.com/quilzo/quilzo/internal/theme"
	"github.com/quilzo/quilzo/internal/tmpl"
)

const defaultRoot = ".quilzo"

// Colours are resolved at startup from whether stdout is a terminal, so piping
// or capturing output yields clean text. They were unconditional constants
// before, which put escape codes into every captured demo in this project's
// own history.
var (
	bold, dim, green, yellow, red, reset string
	w                                    *out.Writer

	// The colours for what is written to stderr, which are stderr's: a
	// warning or a progress line written with stdout's colours put escape
	// codes into a log file whenever stdout was a terminal and stderr was
	// not, as in `quilzo serve 2>>serve.log` (out.Writer.Notes).
	noteBold, noteDim, noteGreen, noteYellow, noteRed, noteReset string

	// flagToken holds a --token given anywhere on the command line.
	//
	// Set by the global pass in main, which also removes it, so every
	// subcommand accepts it and none has to declare it. Read through
	// tokenFromArgs so the one authorisation call site did not have to change.
	flagToken string
)

func overrideNote(forced bool, reason string) string {
	if !forced {
		return ""
	}
	return reason
}

// errBlocked marks a refusal by a gate rather than a failure of the command.
type errBlocked struct{ error }

func (e errBlocked) Unwrap() error { return e.error }

// version is what this binary says it is. A release build sets it with
// -ldflags -X (Makefile, release.yml, Dockerfile), which works only on a
// variable initialised to a constant, so it stays one; a binary from
// `go install github.com/quilzo/quilzo/cmd/quilzo@v0.3.0` has no such flag,
// and the init below reads its module version instead (version.go).
var version = "dev"

func init() { version = moduleVersion(version, debug.ReadBuildInfo) }

func usage() { fmt.Print(fullHelp()) }

// lockPatience is how long a command waits for a lock another process
// holds: QUILZO_LOCK_WAIT when it is set, a length of time as every other
// is written (config.ParseDuration), and half a minute when it is not.
// Zero waits for as long as it takes, as every command did before.
func lockPatience(v string) (time.Duration, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 30 * time.Second, nil
	}
	if v == "0" {
		return 0, nil
	}
	d, err := config.ParseDuration(v)
	if err != nil || d < 0 {
		return 0, errMisused{fmt.Errorf("QUILZO_LOCK_WAIT is %q; it is a length of time, like 30s or 5m, or 0 to wait for as long as it takes", v)}
	}
	return d, nil
}

// usageText is the whole surface, because `--help` is how an agent discovers
// a CLI. The measured advantage of a CLI over a tool-schema protocol is that
// nothing is loaded until it is needed — which only works if asking is
// complete when it happens. Half a help page is a schema with holes in it.
//
// A constant rather than a literal inside usage(), so that `quilzo CMD
// --help` can answer with the lines about CMD (commandhelp.go).
//
// It opens with the README's sentence about what Quilzo is, and a test
// holds it there, because this sentence was out of date twice. What is
// true of the content store is said under its own heading.
const usageText = `quilzo: the engine under Quilzo, which is a program for Windows, for one person:
        you say or press what you want, it makes your own web app on your own
        computer, one button puts it online, and on a phone it feels like an app.

content (immutable, and publishing moves a pointer; templates cannot execute anything)
  quilzo start                             everything: makes the store the first time, runs the admin and the site, and opens it
  quilzo start [--addr HOST:PORT] [--site-addr HOST:PORT] [--name YOU] [--open=false]
  quilzo start --from FILE.qzb             the same, from a copy of everything (Transfer), in an empty folder
  quilzo init [--admin NAME]               create a content store, and its first administrator
  quilzo init [--solution NAMES]           what it is for: websites, agents, security; asked when it is not said
  quilzo init [--profile security]         the security install: the security solution alone
  quilzo init [--profile public --pin FILE]   a public instance, which serves only what the internal one sends it
  quilzo add NAME=FILE.json [...]          stage pages into a draft
  quilzo add ... --based-on ID --merge     keep both edits unless you collided
  quilzo find WORDS                        a page, screen, setting, type or file
  quilzo diff                              what differs between live and draft
  quilzo log [--ref draft|live]            commit history
  quilzo render PAGE TEMPLATE [-o FILE]    render a page
  quilzo verify                            re-hash every object

leaving (there is no lock-in here, and this is how it is proved)
  quilzo export markdown --to DIR          Hugo, Astro, Eleventy, Jekyll
  quilzo export wxr --to DIR               WordPress reads this natively
  quilzo export json --to DIR              lossless; this tool re-imports it
  quilzo export ro-crate --licence URI     a deposit: markdown plus checksums
  quilzo siem ocsf|cef|jsonl --envelope F  the audit log, still verifiable
  quilzo siem verify FILE --envelope F     check a JSON Lines export was not altered
  quilzo siem stream status|key|send       the audit log as it is written, in signed batches to siem.stream.url:
                                           how far it has gone (status, the default), the keys to check it, or send now

importing
  quilzo import FILE [--from wordpress]    bring in another CMS's export
  quilzo media add FILE --alt "..."        check and store an upload
  quilzo media add FILE --decorative       one that needs no description
  quilzo media get https://... --alt "..." fetch one, checked at connect time
  quilzo media list                        what is stored, and its path
  quilzo media remove ID                   take one out; refused if in use
  quilzo media replace OLD NEW             a newer picture, everywhere the old one was
  quilzo media renditions                  narrower copies, for phones
  quilzo media formats                     what is accepted, and what is not
  quilzo media origin ID --source-type T   declare how a picture was made
  quilzo media focus ID --at top-left      which part survives a crop
  quilzo media edit ID --crop 16:9        derive a crop; the original stays
  quilzo media generate "..." --alt "..."  ask a model; marked as generated
  quilzo media captions VIDEO FILE --lang en  a video with sound will not publish without; a silent one needs its description
  quilzo media transcribe VIDEO --lang en --author WHO  a model drafts them; you attach
  quilzo media speak "text" --voice V --author WHO  read aloud; marked as a synthetic voice
  quilzo media film "prompt" --author WHO [--aspect 9:16]  a video from a prompt; marked as generated
  quilzo media verify [ID]                check every manifest, ours and theirs
  quilzo form list | expire | erase VALUE [--yes]   forms, retention and erasure
  quilzo listing list | run NAME           declared queries a page can show
  quilzo terms list | check                the controlled vocabularies
  quilzo menu list | check                 navigation, each entry by its id, and whether it resolves
  quilzo menu add NAME | remove NAME ITEM-ID   edit it; a broken target is refused
  quilzo ipfs id                           what the permanent web will call this site
  quilzo ipfs write -o site                render it for 'ipfs add -r'
  quilzo ipfs write --base-path /d2       ...to live in a subdirectory
  quilzo ipfs verify CID                   check what a pinning service claimed

templates and design
  quilzo demo                              a whole example application, in one go
  quilzo demo remove [--yes]               take it back out; anything changed stays
  quilzo template list | show NAME         ready-made starting points
  quilzo template use NAME [--dir DIR]     write it, its theme and sample content
  quilzo template layouts [--dir DIR]      which layouts a page may name: those that ship, and the site's own,
                                            saying which of those do not parse
  quilzo theme show | tokens               what the design is set to, and the knobs
  quilzo theme unset TOKEN                 put one back to the default
  quilzo theme generate COLOUR             a whole palette from one colour
  quilzo theme set TOKEN VALUE             change one, refused if unreadable
  quilzo theme check | fonts | css         contrast, typefaces, generated CSS
  quilzo theme font add FILE [--name N]    a .ttf or .otf made into a WOFF and checked, or a .woff
                                            or .woff2 checked, then served from this origin; N is
                                            Family-400-700, and without it the file's own name with
                                            the weight and style a .ttf, .otf or .woff declares
                                            (--force replaces one of that name)
  quilzo theme styles                      the looks: classic, expressive, glass, editorial, bold, soft, business, neon
                                           (and the corner choice, round or chamfer, and the scheme, both, dark or light)
  quilzo theme set scheme dark             draw the site in one scheme, checked in that one; light, or both (the default)
  quilzo theme set scrim-strength 90%      the veil over a backdrop picture or video, checked against the worst picture
  quilzo theme layer [set FILE | unset]    CSS of your own over the generated stylesheet, every colour a token,
                                           url() only to /media/ and /fonts/; theme check says what it refuses
  quilzo theme apply STARTER               take a starter's palette, keep your layout
  quilzo theme import FILE --list          what a design token file holds
  quilzo theme import FILE --set T=PATH    fill this site's tokens from it
  quilzo theme export [--out FILE]         this site's tokens, as design tokens
      --tailwind                           or as a Tailwind CSS v4 @theme stylesheet
  quilzo section kinds                     what a page can be built out of
  quilzo section list [PAGE]               the sections on a page, in order
  quilzo section add PAGE KIND             add one, with content that renders
  quilzo section move PAGE N up|down       reorder without editing JSON
  quilzo section remove PAGE N             take one out
  quilzo section fields PAGE N             what is editable inside one
  quilzo section set PAGE N path=value     change what a section says
  quilzo section item add PAGE N LIST      add an entry to a list inside one
  quilzo section backdrop PAGE N|hero ID   a picture or a silent video behind it; --off takes it away
  quilzo section block PAGE [--off]        make a page a reusable block, shown where pages reuse it
  quilzo section reuse PAGE BLOCK [--at N] show a block's sections on a page
  quilzo section blocks                    every block, and the pages that reuse it

sharing a screen
  quilzo screen cost --width 1920          what a shared screen costs, losslessly; the codec's figures alone
  quilzo annotate follow --scroll 128      marks drawn on a shared screen keep to the content as it scrolls

connected apps
  quilzo apps list                         apps connected to the agent interface, and what may connect
  quilzo apps allow|disallow HOST          let apps published from HOST ask people to connect; disallow ends theirs
  quilzo apps register NAME --redirect URI an app that cannot publish its own metadata; prints its client_id
  quilzo apps unregister ID | disconnect ID   remove a registered app, or end one connection
  quilzo apps receipt CONNECTION [-o FILE] every call an app made through one connection, with proofs and a signed head
  quilzo apps could CONNECTION OP [PAGE]   could the app do it, and why: asked of the code that admits its calls

the shield (Quilzo defends itself)
  quilzo shield status | list [--all]      what Quilzo is doing to protect itself, its playbooks, and what ended
  quilzo self check | verify | vex         known flaws in this build, decided by what is linked; is the binary itself
  quilzo self update vulndb.zip            a newer Go vulnerability database, read offline
  quilzo self kev FILE.json                which advisories are known to be exploited (CISA KEV)
  quilzo shield lift ID|all [--mistake]    end a protection now; the way out of anything the shield does
  quilzo shield block|slow p_…|CIDR|AS64500 --where site --for 1h --reason "…"   refuse, or give a small budget
  quilzo shield feature chatbot:help|forms|api|… [--level limited] --for 1h --reason "…"
  quilzo shield lockdown|freeze --for 6h --reason "…"   admin to passkeys and SSO; no publishing
  quilzo shield pause AGENT --for 24h --reason "…"   an agent does not run
  quilzo shield cut ROUTE | suspend TOKEN-ID|gr_… | quarantine MEDIA-ID --for 6h --reason "…"   a model route, one credential or app connection, one upload
  quilzo shield playbook mode NAME act|watch|off --why "…"   proposed; a second administrator approves
  quilzo shield dry-run [NAME] [--days 30] what the playbooks would have done over the history
  quilzo shield hold --why "…" | release --why "…"   every playbook to watching, and back
  quilzo shield decoy add --where "CI variable"   plant a token that opens nothing and tells on its holder
  quilzo shield trust add CIDR | judge ID mistake|right | repair

auditors
  quilzo engagement open ID --firm ...     engage a firm, scoped and with an end date
  quilzo engagement list                   who has access to what, and until when
  quilzo engagement issue ID -o FILE       one file: evidence, proofs and a signed head
  quilzo engagement check FILE --keys K    verify one, touching nothing here

groups of companies
  quilzo entity tree                       the structure, and who is accountable where
  quilzo entity report [SCOPE]             every control across every company in scope
  quilzo entity relies CO ON CONTROL       record why a parent's control counts here

frameworks
  quilzo framework list                    which frameworks have requirements loaded
  quilzo framework status NAME             where every requirement stands, and why
  quilzo framework adopt NAME              what it would take to add one
  quilzo framework map CONTROL REQ REL     record a relationship, with its rationale
  quilzo framework relations               the five, and what each one means

assurance
  quilzo assurance report                  what the evidence shows over a period, and what it does not
  quilzo assurance show CONTROL            every piece, and the days nobody can speak to
  quilzo assurance record CONTROL OUTCOME  add evidence, into the audit chain as well
  quilzo assurance controls                what this organisation says it does

this program
  quilzo --version                         version, copyright and licence
  quilzo -V                                the same, shorter
  quilzo --help | help                     this list

languages
  quilzo lang init en | add fr             a site in more than one language
  quilzo lang status                       which locales exist, and which is source
  quilzo lang check                        which translations are stale or missing
  quilzo lang translated PAGE LOCALE       record what it was translated from
  quilzo lang translate PAGE --to fr       draft it in fr: the memory first, then the site's model
  quilzo lang translate --all [--to fr]    draft every page missing or stale
  quilzo lang review PAGE fr               a person read the translation as it is, and it may publish
  quilzo lang reviewer fr NAME | --none    whose review every fr page publishes after
  quilzo lang glossary keep NAME           a name no translation changes
  quilzo lang glossary set WORD --locale fr --as MOT  the one translation of a word
  quilzo lang memory [forget ID]           the approved sentences a translation reuses

a whole site (one package: pages, menus, forms, a question box, a privacy page, the look)
  quilzo site new "…" [--name N] [--install]   build it from a sentence; a model writes the words when one is allowed
      --kind K --colour #rrggbb --style S     what kind of site, and how it looks (quilzo site kinds)
      --no-model -o FILE --take-site          the builder's own start; where to write it; over a hand-made site
  quilzo site kinds                        business, product, restaurant, portfolio, community, event, app
  quilzo site fill ["WHAT=VALUE" …]        list the [[blanks]] only you can fill in, or fill them; none is published
  quilzo site import https://… [--install] bring a live site in: its pages, menus, pictures and look, and redirects
      --pages N --name N --no-pictures -o FILE   how much to read (robots.txt is obeyed); what to call it
  quilzo site import EXPORT [--install]    or from what it exported: WordPress or Squarespace .xml, Ghost .json,
                                           or a folder or .zip of Markdown or pages; its posts become the blog
      --site https://…                     where it was, which a Ghost export needs for its pictures
  quilzo site view [PATH] [--draft]        a page as a visitor gets it, as an outline with what is wrong on it
  quilzo site check                        whether it installs as an app, what stops it, and what each platform gives
      --no-touch                           without laying its pages out in a browser to see if they work by touch
  quilzo site try [PATH] [--draft]         use it as a visitor or (--as) a member would, in a copy thrown away after:
      --fill NAME=VALUE --press NAME       each step in order, a field by its name or reference, a button or a link
  quilzo site scripts [--draft]            the scripts its people wrote: where each runs, what it reaches, who approved it
  quilzo site scripts show NAME [--draft]  one script's declaration and code
  quilzo site scripts approve NAME         as the draft has it; one on the page, or that loads code, waits for a second administrator
      --digest D                           only if it is still the one you read with show
  quilzo site scripts revoke NAME          it stops at once, published or not
  quilzo site scripts fetch NAME           take the vendor's copy (its from) into the draft, to read and approve
  quilzo site scripts check                each published vendor's copy against the vendor's, now; the server does it daily
  quilzo site scripts watch                each page with Buy buttons fetched from site.base_url as a browser gets it,
                                            against the page the site sends, now; the server does it daily
  quilzo site scripts evidence [-o DIR]    what can run on the pages with Buy buttons, who approved each, and each
                                            script's record as a proof bundle (PCI DSS 6.4.3, 11.6.1, where they apply)

payments (the catalogue sold through the provider's own checkout; no card or order is kept here)
  quilzo pay status                        on or off, products for sale, links selling, the last sync
  quilzo pay enable stripe [--ship-to GB,IE] [--done "…"]   a second administrator approves it
                                           the key: quilzo secret set stripe < key.txt (a restricted key)
  quilzo pay sync                          a payment link for each published price; runs after every publish
  quilzo pay orders [--limit N]            the latest paid checkouts, read from the provider and not kept
  quilzo pay voucher                       the voucher codes buyers can type at the checkout, and how often each was used
  quilzo pay voucher add CODE --off 10% [--until 2027-01-31] [--most N]   --off 5.00 --in GBP takes an amount off
  quilzo pay voucher stop CODE             nobody can use it any more
  quilzo pay disable                       off at once, and every link retired

business (who and where you are, said once for every page and for search engines; and what to do to be found)
  quilzo business show                     what the business says of itself
  quilzo business set KEY=VALUE ...        change some of it: name, kind, reach, street, town, country, phone, hours,
                                           special (holidays), map and more; with none it lists them all
  quilzo business check                    what stands between the site and its customers, the most useful first
  quilzo business off                      forget the details; no page shows them

letters (what customers get by themselves after they book or buy: booked, the day before, cancelled, paid, thank you)
  quilzo letters show                      what each says, whether it goes, and how many went
  quilzo letters on | off                  send them, for what is booked and bought from then on and visits to come, or stop
  quilzo letters set KIND [--subject TEXT] [--words TEXT] [--stop | --send] [--usual]   change one
  quilzo letters friend on [--to /PAGE] [--code CODE] [--words TEXT] | off   a page to pass on, in the thank-you letter
  quilzo letters test ADDRESS              send yourself all of them
  quilzo letters send                      send what is due now; the admin server does this by itself

next (the one thing most worth doing this week, with its reason in your own figures)
  quilzo next                              this week's; the same until Monday
  quilzo next skip                         not for you: left out for three months, and the next one instead

go (a link for each poster, card or listing, with its code to print, and what came of each)
  quilzo go list [--days N]                each, with who came by it and who booked, wrote or went to pay
  quilzo go add TITLE [--to /page] [--name NAME]   make one, or with --name change what one is called and opens
  quilzo go code NAME FILE.svg|FILE.png    its code, to print
  quilzo go remove NAME                    whatever it is printed on leads nowhere then

reviews (what customers say about what they booked or bought, each by a link sent for it)
  quilzo reviews list                      the average, and each with your answer
  quilzo reviews answer ID TEXT            answer one, on the site under it; empty text takes your answer away
  quilzo reviews hide ID --because WHY   private, abuse or advert: its words stay off the page, which says why; its stars count
  quilzo reviews unhide ID                 show its words again

bookings (appointments on the site: one calendar, its hours, its services; who booked is never on the site)
  quilzo booking example                   a setup to start from: time zone, weekly hours, closed dates, services
  quilzo booking setup [FILE]              show how the site takes bookings, or set it; a page offers times with
                                           a booking section naming a service
  quilzo booking list [--days N] [--past N]   who booked what, when
  quilzo booking add SERVICE DATE TIME --name NAME [--phone N] [--email A] [--note TEXT]
                                           write down a booking somebody made by telephone or in person
  quilzo booking block DATE FROM-TO|all-day [--why TEXT]   a time nobody can book; cancel its ID to open it again
  quilzo booking cancel ID [--erase] [--yes]   cancel for the site; --erase forgets who booked as well
  quilzo booking missed ID [--undo]        nobody came, so nobody is asked how it was
  quilzo booking paid ID                   its deposit came another way, so it is kept
  quilzo booking returned ID               you gave its deposit back, where it was paid
  quilzo booking pause | resume            stop and start taking new bookings
  quilzo booking feed [--off]              a calendar address for your phone: times and services, never names

blog (posts newest first, each on its own page; site.blog names the listing, and the feed follows it)
  quilzo blog [list]                       the newest posts, as the site lists them
  quilzo blog setup                        add a blog: a type, its posts, a blog page, a page for each post,
                                           and the site's feed at /feed.xml when it has none
  quilzo blog example                      that feature as a package, to edit and install

events (what is on: dates and times on the site's clock, site.timezone; gone from the list when over)
  quilzo events [list]                     what is still to come, as the site lists it
  quilzo events setup                      add events: a type, its records, an events page, a page for each,
                                           and a calendar visitors subscribe to at /events.ics
  quilzo events import FILE|URL [--dry-run]   bring a calendar's events in (.ics, or the address Google, Outlook
                                           or Apple publish it at); each time a repeating one happens, a year either
                                           side; private ones left out; brought again, changed not doubled
  quilzo events example                    that feature as a package, to edit and install

mail (the server your letters go out by: sign-up links, codes, newsletters and alerts; any that gives SMTP settings)
  quilzo mail show                         where mail goes out, and what is wrong with it
  quilzo mail set HOST[:PORT] --from ADDRESS [--user NAME < password.txt]   587 unless said; always encrypted
  quilzo mail test ADDRESS                 send one letter, and say what the server said if it would not
  quilzo mail off                          forget the server and its password; nothing is sent after

newsletter (a mailing list: each address confirms by mail first, and leaves with one click; never read by the site)
  quilzo newsletter [status]               how many are subscribed, waiting and gone, and what stops sending
  quilzo newsletter list [--all]           the confirmed addresses; --all adds those waiting to confirm
  quilzo newsletter add ADDRESS            mail an address the link a sign-up gets; it joins when it says yes
  quilzo newsletter remove ADDRESS|ID [--yes]   take it off and delete it; it is kept from being imported back
  quilzo newsletter import FILE --agreed "…"   a list exported from Mailchimp, Substack, Ghost and others
  quilzo newsletter export [FILE]          the confirmed list as CSV, for any other newsletter service
  quilzo newsletter test PAGE --to ADDRESS [--subject S]   one copy of a published page as an issue
  quilzo newsletter send PAGE [--subject S] --yes   send it to every confirmed address, once each
  quilzo newsletter send --issue ID --yes  send one an agent proposed, or carry on with one that stopped
  quilzo newsletter issues                 what was sent, how far it got, and what agents propose
  quilzo newsletter dismiss ISSUE          set aside an issue an agent proposed

notifications (Web Push, to the browsers that asked on the site's /notifications page; on with app.push)
  quilzo app push                          how many asked, how many went in the last day, and the drafts waiting
  quilzo app push send --title T           send one to everybody who asked; a person only, three a day
      --body B --url /page                 its line, and the page of the site it opens
      --draft ID                           send a draft, its words replaced by any given here
      --force --reason "…"                 past the day's limit, with why
  quilzo app push draft --title T          write one for a person to send; agents may: --body, --url, --note
  quilzo app push dismiss ID               set a draft aside

features (one package of blocks, installed as one decision)
  quilzo feature example > FILE.json       a complete package to edit: a lab sample tracker
  quilzo feature ready [NAME]              the packages it ships ready made; with NAME, that one, to read and install
  quilzo feature draft "…" [-o FILE]       a model drafts a package from a sentence; content blocks only
  quilzo feature from FILE.csv [-o FILE]   a package from a spreadsheet or JSON list, and its rows to import
  quilzo feature check FILE [--keys K]     what it would store, show, send and change; installs nothing
  quilzo feature install FILE [--keys K] [--rows R]   install it; personal data or sending waits for a second person
                                           a package with a "site" block is a whole site: its name, layouts and look
                                           (--templates DIR; --take-site over a site somebody set up by hand)
  quilzo feature approve ID [--surface HASH]   the second person: shows the install and its hash, approves it typed back
  quilzo feature decline ID
  quilzo feature pending | list | show NAME   what is waiting, and what is installed
  quilzo feature proposals [--dismiss ID]  what agents drafted for you to read and install (site_build, site_import)
  quilzo feature remove | rollback NAME    take it back, or go back a version
  quilzo feature export NAME [--sign]      the installed package, signed with the log's keys
  quilzo feature capture NAME --page P ... a package from blocks that already exist

research (every number linked to the code that produced it, every citation real)
  quilzo research new NAME --question "…"  start a project
  quilzo research add NAME FILE… [--to D]  put code and data in it
  quilzo research plan NAME PLAN.md        the analysis plan; once registered, changes are amendments (--why)
  quilzo research register NAME            seal the plan before the data is analysed, signed
  quilzo research ideas NAME [--count N | --play]   hypotheses a model proposes, judged in pairs both ways round
  quilzo research ideas NAME --verdict ID --outcome supported|refuted|inconclusive [--claim C]…   your verdict, once it ran
  quilzo research run NAME SCRIPT [--input F]… [--idea ID]   Python, R or Julia in a box with no network
  quilzo research rerun NAME RUN           run it again on the same code and inputs: does it reproduce?
  quilzo research claim NAME [VALUE…] --run RUN   pin a computation's numbers as claims
  quilzo research search "WORDS"           find works in OpenAlex
  quilzo research cite NAME doi:…|pmid:…|arxiv:…   add a work only if an open index has it
  quilzo research quote NAME KEY "…"       a passage a sentence citing it rests on
  quilzo research write NAME REPORT.md     the report: {{claim}} for numbers, [@key] for citations
  quilzo research check NAME               every number linked, every citation supporting its sentence
  quilzo research report NAME [-o FILE]    the report with references and where each number came from
  quilzo research list | show NAME

content types
  quilzo ext list | add | remove | pin | test   run your own code, sandboxed
  quilzo records collections               what data this application holds
  quilzo records list NAME [--where k=v]   query records
  quilzo records add NAME field=value      write one
  quilzo records import NAME FILE          write many, in one commit: an Excel workbook, a CSV, a JSON list or a
                                           calendar; rows matched to records by id or page link (--key FIELD|none),
                                           columns to fields by name (--map 'Heading=field'), --dates dmy|mdy,
                                           --skip-bad, --dry-run, --no-pictures
  quilzo records export NAME [-o FILE]     every record as a spreadsheet (--format json for JSON, --excel for
                                           Excel), which import brings back as the same records
  quilzo records get NAME ID               read one
  quilzo records delete NAME ID            take one out
  quilzo type example > FILE.json          a definition you can edit
  quilzo type add FILE.json                define a type: flat fields, no regex
  quilzo type list | show NAME             what exists, and its address
  quilzo type stub NAME > FILE.json        a blank record of that shape
  quilzo type bind PAGE TYPE               the page must satisfy the type
  quilzo type unbind PAGE                  it no longer has to
  quilzo type bind-collection NAME TYPE    every record in a collection must satisfy it
  quilzo type check                        validate every bound page

working together
  quilzo lock PAGE [--note "..."]          advisory claim, expires in 30 min
  quilzo lock list | release PAGE          who is working on what
  quilzo checked set PAGE [--every 168h]   record that a page is still right
  quilzo checked list | due | clear        when each page was last confirmed
  quilzo checked own PAGE WHO | disown    whose job a page is
  quilzo note add PAGE "..."               say what is wrong with a page
  quilzo note list | resolve | remove      the remarks, and finishing with one
  quilzo skill list | show NAME            how the assistant goes about kinds of work
  quilzo skill add FOLDER|ZIP|https://...  bring one, in the open SKILL.md format; it is off until read
  quilzo skill on | asked NAME --read HASH let it pick this one, or use it only when it is named
  quilzo skill off | remove NAME           stop using one, or take it away
  quilzo rule list | remove ID             what every agent here always or never does, and what holds it
  quilzo rule add "WORDS" [--never KIND] [--ask KIND] [--leave PAGE] [--never-say WORDS] [--most 5/day:TOOL]
  quilzo review status                     who has agreed to the current draft
  quilzo review approve [--surface HASH] [--note "..."]   shows the draft and its hash; agrees to it typed back; authors cannot
  quilzo review require N                  how many approvals a publish needs
  quilzo review link [PAGE...] [--all] --for NAME --email ADDRESS [--until 7d]   the draft for somebody outside: notes, and a verdict confirmed by mail
  quilzo review links                      who each link is for, until when, and whether the draft has changed since
  quilzo review unlink ID                  end a review link at once

publishing
  quilzo env list                          what is where, and what is waiting
  quilzo env add staging --before production
  quilzo env promote staging production    a pointer move; into production, checked as publish is
  quilzo env diff staging production       what would change
  quilzo env remove NAME                   take one out of the pipeline
  quilzo publish [COMMIT]                  move live to the draft
  quilzo schedule add 48h | list | run     publish later, as you, checked again then; serve publishes on time
  quilzo schedule cancel ID                call one off before it fires
  quilzo rollback [--steps N]              back to a version that was live before
  quilzo a11y [--ref REF]                  accessibility check, blocking publish

the assistant
  quilzo assist "..." --author WHO         propose changes; marks what it writes
  quilzo assistant add NAME --title T      declare a chatbot that answers from the site; again, change what it names
  quilzo assistant action NAME ACTION      what it may offer to do: a link, a form, or an agent it asks
  quilzo assistant ask NAME "question"     try it, with its sources and what was removed
  quilzo assistant eval NAME CASES.jsonl   measure it, including what it should refuse
  quilzo assistant gaps NAME [--check] [--close KEY]
                                          what it could not answer, grouped, when chatbot.gaps keeps it
  quilzo assistant embed [NAME]             embed the site's passages now, for chatbot.embeddings
  quilzo assistant list | remove NAME
  quilzo inbox list | show WHICH            everybody waiting: form enquiries, and visitors who asked a chatbot for a person
  quilzo inbox reply WHICH "text"           answer one, an enquiry by mail; inbox close ends it
  quilzo member list | show ID              the site's accounts (site.members turns them on)
  quilzo member disable | enable | remove ID [--yes]   stop one signing in, or erase it
  quilzo member roles ID [ROLE,ROLE]       what somebody is here, such as manager, for the rules of your apps
  quilzo member invite [--people N] [--note T] | invites | revoke-invite HASH   sign-up by invitation
  quilzo board list | add NAME --title T --moderation pre|post | remove NAME   where members may write
  quilzo board held | recent | approve ID | delete ID    moderate what they wrote
  quilzo analytics [--days N]              views, visitors, where buyers came from, conversions; no cookie
  quilzo experiment add NAME --page P --variant b=PAGE --goal G   an A/B test, no script or cookie
  quilzo experiment start|stop|remove NAME
  quilzo experiment list                   every test, running or not
  quilzo experiment report NAME            results, and a verdict only when there is one
  quilzo personalise add NAME --page P --variant V --when campaign=X   by what the request says
  quilzo personalise enable|disable|remove NAME
  quilzo personalise test PAGE [--campaign X --language L --device phone]
  quilzo personalise list                  every rule, in the order they are tried
  quilzo decide set FILE.json              declare typed questions with a confidence gate
  quilzo decide ask NAME STATE             answer them; under the threshold, a person decides
  quilzo decide eval NAME CASES.jsonl      how often it is right alone, which is what earns deciding alone
  quilzo decide recheck [NAME [ID [right | Q=A...]]]   look again at a share of what it decided alone
  quilzo decide list | remove NAME
  quilzo gateway status                    model routes, and what each caller spent today
  quilzo gateway route add|remove NAME     where model calls go, in fallback order, and what a million tokens cost there
  quilzo gateway providers [ID]            the model providers a route can name, what each keeps, and how to add one
  quilzo gateway budget CALLER             calls a minute, characters or tokens a day, money a day or a month
  quilzo gateway currency USD              the currency prices and money budgets are in
  quilzo fediverse init                    a signing key, so the site can federate
  quilzo fediverse status | followers      whether it federates, and who follows
  quilzo fediverse block HOST [--yes]      refuse an instance, and drop its follows
  quilzo fediverse unblock | blocked       take one back, or see the list
  quilzo provenance backfill [--dry-run]   mark content published before records existed
  quilzo provenance check [--ref REF]      who or what wrote each page
  quilzo provenance set PAGE --source T    record provenance by hand
  quilzo provenance review PAGE [--note N] you read a model's page and answer for publishing it

access
  quilzo oidc configure --issuer ... --client-id ...   sign in with an IdP
  quilzo oidc configure --provider google --domain D   sign in with Google Workspace
  quilzo oidc configure --provider microsoft --tenant T   sign in with Microsoft Entra
  quilzo oidc status                       whether an IdP is configured, and which
  quilzo oidc check                        talk to the provider, report what it offers
  quilzo saml add NAME --metadata F --url U --preset okta   sign in with a SAML IdP
  quilzo saml add ... --fingerprint SHA256  trust its key, once you have checked it
  quilzo saml list | show NAME | metadata NAME | presets | remove NAME
  quilzo network                           what this may connect to, and whether
  quilzo marking                           the classification scheme, if any
  quilzo serve [--profile public] [--intake=false]   on a public instance: the page, the head feed, security.txt
  quilzo transfer record DIR --approved-by WHO   paperwork for carrying an export
  quilzo transfer verify DIR               check what arrived is what left
  quilzo move OLD NEW [--dry-run]          a page and everything under it
  quilzo links [PAGE] [--from] [--broken]  what points at what
  quilzo auth grant WHO ROLE [--on PATH]   reader | author | publisher | admin
  quilzo auth grant WHO JOB [--for 30d]    analyst | compliance | support | auditor (must end) | internal-audit
  quilzo auth grant ... --until 2026-12-31 access that ends by itself
  quilzo auth grant ... --guest --for 30d  somebody from outside, for a time: reads or drafts, and nothing else
  quilzo scim status | token [--revoke]     provisioning from Okta, Entra and others
  quilzo scim map GROUP ROLE|JOB | unmap GROUP   what each of their groups means here
  quilzo signals connect --provider oidc|saml:NAME --client-id ID | --jwks U [--issuer U] [--audience A]
                                           the IdP's security events end its sessions here;
                                           the client secret is read from QUILZO_SIGNALS_SECRET
  quilzo signals status | off              what the stream did, or turn it off; denies it added stay
  quilzo scim map GROUP auditor --until 2026-12-31   a job granted for a time, until a day
  quilzo geo status | help | network add PREFIX NAME --kind office|vpn ... | network remove PREFIX   where sign-ins come from
  quilzo auth deny WHO ROLE [--on PATH]    a deny wins wherever it sits
  quilzo auth explain WHO [ACTION] [--on PATH]   why someone can or cannot do a thing
  quilzo auth revoke WHO ROLE [--on PATH]  take a grant back
  quilzo auth elevate ROLE --why "..."     your access raised for hours (--for 1h, --on PATH); another administrator decides, and it ends by itself
  quilzo auth cover WHO --by DEPUTY --until DAY  a deputy holds WHO's permissions while they are away, until the day
  quilzo auth enrol WHO [--for 24h]        a one-time link that adds their passkey (--revoke ends it)
  quilzo auth unlock WHO                   let them sign in again after a lockout
  quilzo auth recover                      break-glass when every admin token is lost
  quilzo auth list | roles
  quilzo token issue NAME --principal WHO  an API credential, shown once
      --models                             it reaches the model gateway at /v1 and nothing else
  quilzo token exchange                    trade a stored token for a short session
  quilzo token delegate AGENT [--role R --on PATH --for 720h]   let an agent act for you: checked as you and as it
  quilzo token keygen FILE | proof --key FILE --url URL   a program's key, and a DPoP proof
  quilzo token list | revoke ID | stale
  quilzo access review start               review the access Quilzo grants: by hand, by group, by token
  quilzo access review items [--json]      what to decide, dormant and privileged first
  quilzo access review decide ITEM keep|revoke [--why TEXT]   a revoke applies at once; keeping privileged access needs --why
  quilzo access review close               refused while anything is undecided; writes the AC-2 evidence
  quilzo spend grant AGENT --currency USD --per 50 --budget 500 --payee P --purpose WHY | list | revoke ID | receipts
                                           what an agent may pay, within limits a person sets, and what it paid
  quilzo evolve run --program F --evaluator F [--input F]... [--eval-input F]...
                                           search over programs, against an evaluator they cannot reach
  quilzo trust add NAME --github OWNER/REPO --as WHO --role ROLE | list | remove NAME
                                           CI jobs exchange their identity token, no stored secret

encryption at rest
  quilzo vault status                      whether objects are sealed on disk
  quilzo vault enable                      seal new objects; prints the key once
  quilzo vault rotate                      a new key, active from now on
  quilzo vault rewrap                      move what is there onto it
      QUILZO_KEY / _KEY_FILE / _KEY_COMMAND  where the key comes from
  quilzo secret set NAME < file            keep a credential an agent uses, sealed
  quilzo redirect list | add FROM TO [--temporary] | remove FROM   old addresses sent where their pages are now
  quilzo share PAGE [--days 7] | list | revoke ID
                                           a link to a draft page for somebody with no account
  quilzo backup key | create FILE | verify FILE | restore FILE --into DIR
                                           the whole store, encrypted, checked; daily with backup.dir
  quilzo secret list | remove NAME         what is kept, by name; never the value
  quilzo connect providers | provider add NAME --template google --client-id ID
                                           where people may connect their own accounts
  quilzo connect provider discover NAME https://SERVER/mcp   a remote MCP server's sign-in, found from what it publishes
  quilzo connect start NAME | list | revoke NAME
                                           your account there, for agents acting for you

compliance evidence
  quilzo compliance summary                what a procurement questionnaire asks
  quilzo compliance sbom [FILE]            CycloneDX 1.6, derived from the build
  quilzo compliance crypto                 every algorithm, and its post-quantum
                                            status, checked against the source
  quilzo compliance controls               NIST 800-53 coverage, from the rules
  quilzo compliance site [--statement]     what the law asks of the published site,
                                            and a draft accessibility statement
  quilzo compliance implementation [AC-7]  how Quilzo implements each NIST control, and who does the rest
  quilzo compliance component [-o FILE]    the same as an OSCAL component definition, for a governance tool
  quilzo compliance pledge                 where Quilzo stands on each goal of CISA's Secure by Design pledge
  quilzo compliance ssp --impact moderate  a draft OSCAL system security plan for this deployment
  quilzo compliance ksi [-o FILE]          what Quilzo shows for each FedRAMP 20x Key Security Indicator
  quilzo compliance ai-act [--days N]      the EU AI Act's deployer duties, each with what the agents did as evidence
  quilzo compliance ai-act pages           each page a model wrote: disclosed, reviewed, and whether it would publish
  quilzo compliance iso42001 [--days N]    ISO/IEC 42001 Annex A, as a statement of applicability with evidence
  quilzo compliance aibom [FILE]           an AI bill of materials, CycloneDX 1.6: models, agents, data, services
  quilzo compliance acr                    an accessibility conformance report
  quilzo policy show | params              the organisation's NIST parameters, declared and in effect
  quilzo policy propose ac-12_odp="8 hours" --reason "…"   a change, approved by a second administrator
  quilzo policy approve | decline | withdraw ID
  quilzo pending [list] | show | decline | withdraw | redeem ID   privileged changes, approved by a second administrator
  quilzo pending approve ID [--surface HASH]   shows the change and its hash; approves it typed back
  quilzo policy import ssp.json --reason "…" | export   OSCAL in (profile, SSP, component), OSCAL out

agents and integrations
  quilzo agent templates                    archetypes to start an agent from, and when to use each
  quilzo agent template [list|save FILE|remove KIND]   archetypes of this store's own, which new --kind knows
  quilzo agent capabilities                 everything an agent may be declared to do, by where it happens
  quilzo agent new NAME --does "WHAT IT IS FOR" [--skill NAME] [--can OPERATION] [--kind KIND]
                                           declare an agent: what it may do, and the skills it works by
  quilzo agent connect NAME [--kind KIND] > NAME.env   an agent built elsewhere: its key for the model
                                           gateway alone, and the settings OpenAI's and Anthropic's SDKs read
  quilzo agent draft "what it is for" [-o F] a model drafts a declaration; the checker says what it could do; nothing is saved
  quilzo agent declare FILE                save a declaration written out, checked again on the way in
  quilzo agent check NAME --against FILE   first, the calls its last 30 days of runs made, decided again under FILE
  quilzo agent watch NAME FILE             then FILE watched beside it: each run says what it would have stopped, and
                                           nothing is stopped; quilzo agent declare FILE puts it in force
  quilzo agent list | show NAME | check     what is declared, and whether it still validates
  quilzo agent sponsor NAME PERSON         who answers for it, a person who works here; it stops when they no longer can
  quilzo agent renew NAME [--for 2160h]    another stretch before it has to be renewed
  quilzo agent rules NAME                  the rules its declaration puts on its calls, such as a refund of at most 500,
                                           and where each count stands; release RUN STEP --why R uncounts one not done
  quilzo agent prove NAME                  what its declaration lets it do, worked out: can a refund go out twice for one
                                           order, or above 500; the calls that show it, or the rules that stop it
  quilzo agent narrow NAME [--limits] [-o FILE]   what it holds that no run of the last 30 days used, and its declaration
                                           without that; --keep NAME leaves something in
  quilzo agent sends NAME [grant TOOL --why R | revoke TOOL]   what it sends from runs nobody started without
                                           a person deciding each call; a grant waits for a second administrator
  quilzo agent trigger NAME [add|remove N] what starts it on its own: an event, or --every 24h --at 07:30
  quilzo agent trigger events              the events an agent can start from
  quilzo agent receipt RUN [-o FILE]       every action of a run from the log, as a proof bundle
  quilzo agent verify-receipt FILE [--keys head.pub.json]   the same check as quilzo proof verify
  quilzo agent run NAME                    a model chooses, inside the manifest
  quilzo agent run NAME --program "goal"   its own program decides, in a box: the run's interface,
                                           a model through the gateway, its hosts through a proxy
  quilzo agent run NAME --model --page P "goal"   a pipeline reads page P; its reader's claims quote it,
                                           code finds each quote, a checker sees only those words,
                                           and its writer acts on the claims that stood
  quilzo agent run NAME --model --file DIGEST "goal"   a pipeline holding evidence_text reads a sealed
                                           file; what it reads for a declared field is kept as a
                                           reading, found again in the file by code (evidence readings)
  quilzo agent backends                    where programs can run here, and what each box enforces
  quilzo agent could NAME [--model|--program] [--as P] OP [PAGE] | tool:T | host:H   could a run do it, and why
  quilzo memory list [--agent A] [--held]  what agents remember about you (anybody, for an administrator)
  quilzo memory confirm|delete ID          let a held memory be recalled, or remove one
  quilzo memory edit ID TEXT               rewrite what is remembered about you, as you say it
  quilzo memory history AGENT KEY [--about P]   what a fact was, and when it changed
  quilzo memory forget [--about P] [--yes]   every agent forgets you (or P, for an administrator)
  quilzo memory receipt [--about P] [-o F] what was forgotten, deleted or rewritten about you, proved
  quilzo agent program NAME [--backend B] [--read DIR] [--env K=V] -- COMMAND   what its program is,
                                          pinned to the file as it is now
  quilzo agent program NAME --pin          pin its program again, once the changed file is reviewed
  quilzo browser status | install | find  the browser agents use, fetching the pinned one, or
                                          finding the Chrome or Chromium this machine has
  quilzo browser grant NAME [--read H,..] [--write H,..] [--ops O,..] [--daily N] [--pictures] | --off
                                          the governed browser offered to an outside agent at /mcp/browser/NAME
  quilzo cell status                     whether this machine can run a desktop cell, and what it would restore
  quilzo cell warm --socket API.SOCK [--snapshot PATH] [--memory PATH]
                                          snapshot a running cell as the warm one every session restores
  quilzo desktop status | consent        whether a person's own desktop can be reached, and asking them for it
  quilzo agent runs [NAME] | trace RUN     the runs that are kept, and one step by step
  quilzo agent cost [--by agent|person|goal|day]  what runs cost, in tokens and money
  quilzo agent earned NAME [--reset]       which kinds of action it runs without asking, and why
  quilzo agent lessons NAME                what it learnt from its mistakes, tried, adopted or retired
  quilzo agent lessons reflect RUN         a model writes a candidate lesson from a run that went wrong
  quilzo agent lessons try NAME ID [--k N] its evaluations with and without the lesson, under its model
  quilzo agent lessons adopt|retire NAME ID   adopt one that helped, for that model; or retire one
  quilzo agent credential issue|list|revoke|verify|keys   signed credentials other vendors' agents present
  quilzo eval keep RUN-ID [--finishes --uses a,b --avoids c]   a kept run as a test case
  quilzo eval run AGENT [--k 3] [--model] [--attempts N]   every case k times, and with instructions planted
  quilzo eval cases AGENT | show AGENT | add AGENT --goal G ... | remove AGENT CASE
  quilzo eval add PIPELINE --goal G --page NAME [--claims-has "a | b"] [--claims-never "c"]   a pipeline's case names what it reads
  quilzo eval seed AGENT | import AGENT FILE   the seed set for its kind, or a set from a file
  quilzo eval jobs [JOB]...           34 jobs, building and advice, done by the assistant with your model, each on a site that is thrown away
  quilzo approvals                         everything waiting for you to decide, and the command for each
  quilzo agent approve RUN STEP [--surface HASH]   show the action a run is waiting on with its hash; with it, let it go ahead
  quilzo agent answer RUN STEP NAME=VALUE  answer the decider's question a run is waiting on
  quilzo agent decline RUN STEP            refuse it; the run carries on without
  quilzo agent stop RUN                    stop a run that is going on, wherever it is
  quilzo agent workspace NAME [--clear] [--yes]   where an agent's workspace is and how big; --clear empties it
  quilzo agent resume RUN                  continue a run that was cut off
  quilzo agent replay RUN STEP             run it again from after a step, as a new run
  quilzo agent probe < question.json       ask the gate: would this agent be
                                            allowed to do this? JSON in, JSON out
  quilzo agents                            what models have been doing, and
                                            which are not accepting refusals
  quilzo integrations list|tools|call      outside systems this install may reach
  quilzo integrations import FILE [--uses A,B]   an OpenAPI 3 document, an MCP registry server.json or an A2A agent card, declared switched off
  quilzo integrations undelivered [--dismiss N | --resend KEY [--checked]]
                                            writes agents made that did not get through, kept to settle
                                            or to send again with their key
  quilzo integrations template [NAME]      a calendar or issues, with each person's connected account, or a social
                                            media aggregator at the host you name, switched off
  quilzo integrations pin NAME [TOOL...]   approve what a tool is; a server's change to it is refused until pinned again
  quilzo integrations gateway NAME --role R [--daily N] [--ask T,...] | --off
                                           offer an MCP server to other systems' agents through Quilzo, checked and recorded
  quilzo integrations held                 calls through the gateway waiting for a person
  quilzo integrations approve ID [--surface HASH]   shows the whole call and its hash; approves it typed back
  quilzo integrations decline ID           somebody other than the person it acts for decides
  quilzo rights [REF]                      image licences: expired, lapsing, undeclared
  quilzo brand init                        claim rules: what needs substantiating
  quilzo brand list | check                what this shop may not say unbacked
  quilzo brand check --text "..."          check a sentence you have not saved
  quilzo peer add NAME https://host        replicate from another Quilzo store
  quilzo peer pull NAME                    fetch its objects; lands in quarantine
  quilzo peer list | adopt NAME | remove   what is paired, and making it the draft
  quilzo webhook add https://...           tell another system when you
                                            publish, or when a form arrives
  quilzo webhook list | remove URL | test  signed, timestamped, replay-proof

security posture
  quilzo config show | list                everything settable, and its default
  quilzo config explain KEY                what it is for, and what it costs
  quilzo config set KEY VALUE              --accept-risk "why" if it weakens
  quilzo config unset KEY                  put one back to the default
  quilzo posture scan [--min SEV]          continuous misconfiguration check
  quilzo posture rules | explain RULE      what is checked, and why it matters
  quilzo posture frameworks [ID]           FedRAMP, ISO 27001, SOC 2, GDPR, EU AI Act and more, read off the checks
  quilzo posture suppress ID --reason ...  accept a risk, for at most 90 days

interface
  quilzo serve [--addr HOST:PORT]          the admin, on loopback by default
      --open                                 open it in a browser; the page
                                             carries a web manifest, so the
                                             browser can install it as a
                                             desktop application
      /playground                            try the API against your own store
      without a restart                      templates/ is read again when it
                                             changes, and on SIGHUP
  quilzo site  [--addr HOST:PORT]          the published site, PWA-installable, confined (--prepare for systemd)
      --api                                 content API at /api/v1, read-only
      --api-writable                        allow PUT; every write needs If-Match,
                                            or If-None-Match: * to create a page.
                                            Needs --confine=false: the confined site
                                            cannot write the draft, so it refuses this
      --base-url https://example.com        needed for /sitemap.xml and /feed.xml
      --redirects redirects.json            keep old URLs working after a move
      without a restart                     settings are read again when they change,
                                            the design with each publish, and both on
                                            SIGHUP (systemctl reload); the rate limits
                                            and the fediverse still wait for one
  quilzo studio [--addr HOST:PORT]         record the screen into the library
  quilzo studio --templates=DIR            the admin for one person at this computer, run by the Quilzo window
  quilzo audit [DIR]                       templates that disable escaping
  quilzo scan [--fail-on SEV]              XSS, injection and leaked secrets
  quilzo scan --rules                      what is checked, and why
  quilzo csp                               the policy your content implies

log transparency
  quilzo logd                              the log writer, run as its own account
      --log-dir DIR                         the directory it owns: the log, head.key, head.pub.json
                                            as its own account, it signs every head and receipt,
                                            and the CMS never holds the key
      --sign-gid GROUPS                     only accounts connecting as these groups may ask it
                                            to sign (--sign-uid UIDS by uid); records still come
                                            from every account --allow-uid lets submit
  quilzo logd status                       whether the separation is in force, and who signs heads
  quilzo auditlog dir                      where the log is, and whether it is separate
  quilzo auditlog verify                   recompute the chain over every entry, and
                                            check the log against the heads saved here
  quilzo auditlog show SEQ                 one entry, in full
  quilzo auditlog export -o FILE           the whole log, as it is stored
  quilzo auditlog head --save              a commitment to every entry so far
  quilzo auditlog verify-head FILE         check a saved commitment's signatures, and
                                            that the log here still holds it
  quilzo auditlog prove SEQ                one entry is in the log, in ~20 hashes
  quilzo proof publish COMMIT [-o FILE]    every publish of a commit, as a proof bundle: the records,
                                            each with its proof, and a head signed with the log's keys
  quilzo proof install FEATURE             every install of one feature package
  quilzo proof approval HASH               one approval, by the hash of what was approved
  quilzo proof decision COMMIT             one write to the register, by its commit or receipt
  quilzo proof script NAME                 one of the site's scripts: approvals, copies, vendor checks
  quilzo proof verify FILE [--keys head.pub.json]   check any bundle or receipt, against keys you were
                                            given; scripts/verify/verify.py checks one without Quilzo
      --witness VKEY [--quorum N]           and the cosignatures of the witnesses you rely on
  quilzo proof stamp FILE [--tsa URL]      an RFC 3161 timestamp on a bundle's head, by anybody
                                            holding it; verify.py --tsa-ca checks it
  quilzo auditlog consistency              nothing before a published head moved
      --head FILE                           against a head kept off this machine
                                            (auditlog head --json), checked by --keys FILE
  quilzo auditlog witness [list]           the witnesses asked to cosign this log's heads
  quilzo auditlog witness add NAME URL VKEY [VKEY ...] [--reach RANGE]
                                            ask a witness that speaks c2sp.org/tlog-witness
  quilzo auditlog witness remove NAME      stop asking one
  quilzo auditlog witness vkey             this log's checkpoint key, which a witness is given
  quilzo auditlog witness run              sign a head and have every witness cosign it, each
                                            only if it extends the last that witness cosigned;
                                            the server does it hourly, when the log has grown
  quilzo timestamp stamp | list | export   RFC 3161 proof of when you published

  quilzo mcp [--list]                      the agent interface, over stdio

online (a web app you put online from the Quilzo window; a command only looks, or asks you there)
  quilzo online [status]                   where it is, when this computer last looked, what is new, what waits for you
  quilzo online look                       what would go online now, and what stops it (then it ends with 3)
  quilzo online fetch                      bring the messages and bookings that wait there to this computer, now
  quilzo online test                       send a message the way a visitor does, and see it arrive
  quilzo online put [--why TEXT]           ask to put it online. Open Quilzo and press Yes
  quilzo online back [N] [--why TEXT]      ask to go back: N as status lists them, 1 is the one before
  quilzo online down [--why TEXT]          ask to take it off the internet
  quilzo online auto on|off [--why TEXT]   ask that Put the change online sends it at once, or shows it to you first
  quilzo online pause|resume [--why TEXT]  ask to take no bookings for now, or to take them again
  quilzo online backup [--why TEXT]        ask for a copy of everything
  quilzo __sandbox --allow DIR -- CMD       run CMD confined to DIR. Not a
                                            command you type: this program
                                            re-executes itself as this to put
                                            an extension in a Landlock sandbox,
                                            and it is listed because anything
                                            dispatched and undocumented ships
                                            for nobody
  quilzo __agentbox                         an agent program's box's first process
  quilzo __agentbox-exec SPEC               the shim that confines itself and
                                            becomes the program. Neither is a
                                            command you type; both are listed
                                            for the same reason as __sandbox
  quilzo version                           what this binary is

global
  --root DIR    store location (default .quilzo)
  --json        machine-readable output; stdout carries one document
  --token TOKEN who you are, for this command; else ~/.quilzo/token (kept
                0600), else QUILZO_TOKEN, read in that order
  NO_COLOR      suppress colour (also off automatically when not a terminal)
  QUILZO_LOCK_WAIT  how long a command waits for a store another command is
                writing, saying so after a second (default 30s; 0 waits on)
  -             standard output, as the FILE or -o FILE of a command that
                prints when given none; standard input, as the page of add
                NAME=- and the FILE of records import, records add --from
                and newsletter import
  --yes         go ahead with an erasure that cannot be undone; at a terminal,
                one asked without it only says what it would erase, and from
                a script (standard input not a terminal) it goes ahead

exit codes
  0 success · 1 failed · 2 misused · 3 refused by a gate · 4 not found
  5 a required dependency was missing

A gate refusing (3) is not the command failing (1). Branch on the code rather
than on the wording, which is free to improve.
`

// commandLine is the program as it is run from a terminal or a service.
func commandLine() {
	compliance.Version = version
	ownWhatIsMade()
	if len(os.Args) < 2 {
		if openedByClick() {
			os.Exit(clicked("127.0.0.1:8080", os.Stdin, os.Stdout, openWindow, startHere))
		}
		usage()
		os.Exit(2)
	}
	// --json is global rather than per-command, because a caller scripting this
	// should not have to remember which subcommands happen to support it.
	args := os.Args[1:]
	jsonMode := false
	filtered := args[:0]
	for i, a := range args {
		// What follows "--" is a program's own command line, as it is for the
		// --root and --token below.
		if a == "--" {
			filtered = append(filtered, args[i:]...)
			break
		}
		if a == "--json" {
			jsonMode = true
			continue
		}
		filtered = append(filtered, a)
	}
	args = filtered

	w = out.New(jsonMode)
	// An answer under --json that could not be written is a failure, however
	// the command that wrote it ended. The writer said so on stderr and the
	// command returned nil, so this exited 0 with nothing on stdout, and a
	// script took the empty output for its answer. Deferred, so a command
	// that returns from main once it has answered, as `version` does, is held
	// to it too; a failure already leaves through os.Exit, which skips this.
	defer func() {
		if w.Failed() {
			os.Exit(out.ExitFailure)
		}
	}()
	bold, dim = w.Bold(), w.Dim()
	green, yellow, red, reset = w.Green(), w.Yellow(), w.Red(), w.Reset()
	n := w.Notes()
	noteBold, noteDim, noteGreen = n.Bold(), n.Dim(), n.Green()
	noteYellow, noteRed, noteReset = n.Yellow(), n.Red(), n.Reset()

	root, rootSaid := defaultRoot, false
	// A tiny hand-rolled global flag pass, so `--root` and `--token` work
	// before the subcommand as well as after it.
	//
	// --token is here because it was read globally and removed nowhere. The
	// authorisation check picked it out of the raw arguments, then handed the
	// same arguments to the subcommand's own flag set — which rejected an
	// undeclared flag. Seven of eighty-one flag sets declared it, so `publish
	// --token X` worked and `add --token X` exited 1 with "flag provided but
	// not defined: -token".
	//
	// The command that mattered most was the one printing the advice. Every
	// refusal in this program ends "Present one with --token,
	// ~/.quilzo/token, or QUILZO_TOKEN", and for `quilzo add` on a store with
	// access control the first of those three could not be done at all.
	//
	// Stripping it here makes the sentence true everywhere, and the seven
	// local declarations are gone rather than left to shadow it.
	//
	// It stops at "--". What follows is the command line of a program the
	// command runs, and was read as Quilzo's: `agent program bot -- tool
	// --root /data` looked for the agent in /data, and the program's own
	// `--token X` became the caller's credential and was gone from the
	// program's line. helpAsked stops there too.
	//
	// Either flag with nothing after it is a command line that is wrong,
	// and said to be: `quilzo --root` was "there is no "--root" command",
	// `quilzo log --root` went on in .quilzo, and `quilzo --root=` printed
	// the help and nothing else.
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		switch args[i] {
		case "--root", "--root=":
			if args[i] == "--root=" || i+1 == len(args) {
				w.Error(fmt.Errorf("--root needs a directory: quilzo --root DIR COMMAND"))
				os.Exit(out.ExitUsage)
			}
		case "--token", "--token=":
			if args[i] == "--token=" || i+1 == len(args) {
				w.Error(fmt.Errorf("--token needs a token: quilzo --token TOKEN COMMAND"))
				os.Exit(out.ExitUsage)
			}
		}
		if args[i] == "--root" && i+1 < len(args) {
			root, rootSaid = args[i+1], true
			i++
			continue
		}
		if v, ok := strings.CutPrefix(args[i], "--root="); ok {
			root, rootSaid = v, true
			continue
		}
		if args[i] == "--token" && i+1 < len(args) {
			flagToken = args[i+1]
			i++
			continue
		}
		if v, ok := strings.CutPrefix(args[i], "--token="); ok {
			flagToken = v
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		// As a command's page is (usagePage): `quilzo --json` wrote the whole
		// help to stdout, which carries one document under --json.
		if err := usagePage(fullHelp(), nil); err != nil {
			w.Error(err)
		}
		os.Exit(out.ExitUsage)
	}

	cmd, cmdArgs := rest[0], rest[1:]
	// Every spelling a command's flag set answers as help (isHelpFlag) is
	// help here too: `quilzo log -help` was the help and `quilzo -help` was
	// "there is no "-help" command".
	if isHelpFlag(cmd) {
		cmd = "--help"
	}
	// Before anything asks about the store, since this decides which one.
	if !rootSaid && !isStore(root) && aboutAStore(cmd, cmdArgs) {
		if theirs, ok := personsStore(); ok {
			root = theirs
		}
	}
	designBeside(root)
	invoked.cmd, invoked.args, invoked.root, invoked.rootSaid = cmd, cmdArgs, root, rootSaid
	if cmd == "start" && !helpAsked(cmdArgs) && !helpAfter(cmd, cmdArgs) && !startsFromCopy(cmdArgs) {
		err := noneYet(rootSaid, besideWindow(), root)
		if err == nil {
			err = goToStart(rootSaid)
		}
		if err != nil {
			w.Error(err)
			os.Exit(exitCode(err))
		}
	}

	// A command waiting for a lock another process holds says so, and gives
	// up after QUILZO_LOCK_WAIT (atomicfile.WaitPolicy). Not a server: its
	// dispatchers hold their locks for as long as they run, and a second
	// server on the store waiting its turn is how they take turns.
	if n, _ := lookupNeed(cmd, cmdArgs); !n.server {
		patience, err := lockPatience(os.Getenv("QUILZO_LOCK_WAIT"))
		if err != nil {
			w.Error(err)
			os.Exit(out.ExitUsage)
		}
		atomicfile.SetWaitPolicy(atomicfile.WaitPolicy{Patience: patience, Notice: func(path string) {
			fmt.Fprintf(os.Stderr, "waiting for %s, which another process using this store holds "+
				"(one still running, stopped with Ctrl-Z, or stuck)...\n", path)
		}})
	}

	// A command that has left Quilzo is said to have left, before help, the
	// store or authorisation is asked anything about it (movedout.go).
	if movedOut[cmd] {
		w.Error(errMovedOut(cmd))
		os.Exit(out.ExitUsage)
	}

	// Help for a command is answered before anything is moved, opened or
	// authorised, and without running it: commandhelp.go says what running it
	// did. A command that parses its flags first is let through after the
	// lines, to list them; anything else stops here.
	asked := false
	if _, known := lookupNeed(cmd, cmdArgs); known && helpAfter(cmd, cmdArgs) &&
		!strings.HasPrefix(cmd, "__") {
		commandHelp(cmd, cmdArgs[1:])
		return
	}
	if _, known := lookupNeed(cmd, cmdArgs); known && helpAfterSub(cmd, cmdArgs) &&
		!strings.HasPrefix(cmd, "__") {
		commandHelp(cmd, cmdArgs[:1])
		return
	}
	// Not for help itself, which answers `help --help` with its own lines
	// below. The version is asked like any command: `quilzo version --help`
	// went to the version, which takes nothing, and its flag set's "flag:
	// help requested" was all it said, exit 1.
	if _, known := lookupNeed(cmd, cmdArgs); known && helpAsked(cmdArgs) &&
		!strings.HasPrefix(cmd, "__") && cmd != "help" && cmd != "--help" {
		asked = true
		commandHelp(cmd, cmdArgs)
		if !helpGoesToTheCommand(cmd, cmdArgs) {
			return
		}
	}

	// A --root that holds no store is refused here, once, for every command
	// but init and the few that are not about a store (storeless), before
	// anything below reads it or makes it.
	//
	// open refuses one, and that covered the commands that open a store. The
	// rest read its files for themselves and answered of nothing: `token
	// list` of a mistyped --root said "no tokens", `scan` of an unmounted
	// volume "0 finding(s)" and `vault status` that the objects are stored in
	// the clear, each exit 0; `member invite` made the directory and wrote
	// an invitation into it, and `studio` started its server there. Asked
	// here for the reason authorisation is: a command inherits it, including
	// the one added next year. Help is answered wherever it is asked, and a
	// command nobody has is said to be that, below.
	if _, known := lookupNeed(cmd, cmdArgs); known && !asked && !runsWithoutAStore(cmd, cmdArgs) {
		if err := needStore(root); err != nil {
			w.Error(err)
			os.Exit(exitCode(err))
		}
	}

	// State the public site writes used to sit at the store's root, and is
	// kept in directories of its own now so the site can be confined to them
	// (sitestate.go). Moved by whichever command runs first; a move that
	// fails is said, and the commands go on with what is where.
	if err := moveSiteState(root); err != nil {
		fmt.Fprintf(os.Stderr, "%s%v%s\n", noteYellow, err, noteReset)
	}

	// What one person's studio needs to open, before the first of it is read.
	if cmd == "studio" && forOneDesk(cmdArgs) {
		writable(root)
		if mended := mendSmall(root); len(mended) > 0 {
			record(root, audit.Record{Action: "store.mended", Resource: "/", Outcome: audit.Success, Principal: "quilzo studio",
				Kind: audit.KindService, Verified: true, Detail: map[string]string{"files": strings.Join(mended, " ")}})
		}
	}

	// The network boundary, applied once for every command before any of them
	// runs.
	//
	// Here rather than in the two servers, because an isolated deployment is
	// not only a running site: `import`, `fediverse`, `auditlog witness` and
	// the chat bots all reach the network from the command line, and a
	// boundary that only the server honoured would be one somebody steps over
	// by running a command.
	//
	// A configuration that does not load still says the mode where it can,
	// and one that cannot say holds the command offline and says so. The
	// mode used to be read only from a configuration that loaded, and the
	// default, open, taken otherwise: one unknown key, a value of the wrong
	// type or a file cut off by a full disk ran every command at an offline
	// deployment with the network on. The command still runs, because
	// refusing to would make an unrelated fault look like a network policy;
	// it runs without the network, which is what the file may have said.
	if m, merr := configuredNetworkMode(root); merr != nil {
		_ = egress.SetMode(egress.Offline)
		fmt.Fprintf(os.Stderr, "%s%v%s\n", noteYellow, merr, noteReset)
	} else if m != "" {
		if serr := egress.SetMode(egress.Mode(m)); serr != nil {
			fmt.Fprintf(os.Stderr,
				"network.mode is %q; it is open or offline\n", m)
			os.Exit(2)
		}
	}

	// The site's clock, for what is upcoming and when an event's times are.
	listing.SetZone(siteZone(root))

	// Authorisation happens here, once, for every command. See privilege.go
	// for why it is a table rather than a call at the top of each one.
	if cmd != "help" && cmd != "-h" && cmd != "--help" {
		if err := authoriseCommand(root, cmd, cmdArgs); errors.Is(err, errHelpOnly) {
			// Help for somebody who may not run the command, and nothing
			// else: letting it through to the command ran the command.
			if !asked {
				usage()
			}
			fmt.Fprintf(os.Stderr, "\n%s%v%s\n", noteYellow, err, noteReset)
			return
		} else if err != nil {
			// A refusal by the access policy is a gate refusing, 3, and a
			// command nobody has is a command line that was wrong, 2: both
			// exited 1 here, as though the command had run and failed.
			w.Error(err)
			os.Exit(exitCode(err))
		}
	}

	// The security profile, asked once for every command as authorisation
	// is: a command of a feature it switches off is refused before it
	// runs, with the line that switches the feature back on.
	if err := profileRefuses(root, cmd); err != nil {
		w.Error(err)
		os.Exit(exitCode(err))
	}

	var err error
	switch cmd {
	case "start":
		err = cmdStart(root, cmdArgs)
	case "init":
		err = runInit(root, cmdArgs)
	case "add":
		err = cmdAdd(root, cmdArgs)
	case "checked":
		err = cmdChecked(root, cmdArgs)
	case "note", "notes":
		err = cmdNote(root, cmdArgs)
	case "skill":
		err = cmdSkill(root, cmdArgs)
	case "rule":
		err = cmdRule(root, cmdArgs)
	case "find":
		err = cmdFind(root, cmdArgs)
	case "links":
		err = cmdLinks(root, cmdArgs)
	case "move":
		err = cmdMove(root, cmdArgs)
	case "diff":
		if err = noArguments(cmdArgs); err == nil {
			err = cmdDiff(root)
		}
	case "publish":
		err = cmdPublish(root, cmdArgs)
	case "rollback":
		err = cmdRollback(root, cmdArgs)
	case "log":
		err = cmdLog(root, cmdArgs)
	case "render":
		err = cmdRender(root, cmdArgs)
	case "audit":
		err = cmdAudit(cmdArgs)
	case "auditlog":
		err = cmdAuditLog(root, cmdArgs)
	case "assist":
		err = cmdAssist(root, cmdArgs)
	case "fediverse":
		err = cmdFediverse(root, cmdArgs)
	case "provenance", "prov":
		err = cmdProvenance(root, cmdArgs)
	case "network":
		err = cmdNetwork(root, cmdArgs)
	case "marking":
		err = cmdMarking(root, cmdArgs)
	case "transfer":
		err = cmdTransfer(root, cmdArgs)
	case "compliance":
		err = cmdCompliance(root, cmdArgs)
	case "agents":
		err = cmdAgents(root, cmdArgs)
	case "agent":
		err = cmdAgent(root, cmdArgs)
	case "peer":
		err = cmdPeer(root, cmdArgs)
	case "brand":
		err = cmdBrand(root, cmdArgs)
	case "rights":
		err = cmdRights(root, cmdArgs)
	case "integrations", "integration":
		err = cmdIntegrations(root, cmdArgs)
	// The literal rather than sandboxCmd, because the test that keeps the
	// privilege table honest reads this switch from the source and cannot
	// resolve a constant.
	case "__sandbox":
		err = cmdSandbox(cmdArgs)
	case "memory":
		err = cmdMemory(root, cmdArgs)
	case "__agentbox":
		cmdAgentbox()
	case "__agentbox-exec":
		err = cmdAgentboxShim(cmdArgs)
	case "webhook", "webhooks":
		err = cmdWebhook(root, cmdArgs)
	case "logd":
		if len(cmdArgs) > 0 && cmdArgs[0] == "status" {
			if err = noArguments(cmdArgs[1:]); err == nil {
				err = cmdLogdStatus(root)
			}
		} else {
			err = cmdLogd(root, cmdArgs)
		}
	case "schedule":
		err = cmdSchedule(root, cmdArgs)
	case "lang", "locales":
		err = cmdLang(root, cmdArgs)
	case "oidc":
		err = cmdOIDC(root, cmdArgs)
	case "saml":
		err = cmdSAML(root, cmdArgs)
	case "eval":
		err = cmdEval(root, cmdArgs)
	case "vault":
		err = cmdVault(root, cmdArgs)
	case "secret":
		err = cmdSecret(root, cmdArgs)
	case "connect":
		err = cmdConnect(root, cmdArgs)
	case "backup":
		err = cmdBackup(root, cmdArgs)
	case "redirect":
		err = cmdRedirect(root, cmdArgs)
	case "share":
		err = cmdShare(root, cmdArgs)
	case "browser":
		err = cmdBrowser(root, cmdArgs)
	case "cell":
		err = cmdCell(root, cmdArgs)
	case "desktop":
		err = cmdDesktop(root, cmdArgs)
	case "lock", "locks":
		err = cmdLock(root, cmdArgs)
	case "review":
		err = cmdReview(root, cmdArgs)
	case "export":
		err = cmdExport(root, cmdArgs)
	case "siem":
		if len(cmdArgs) > 0 && cmdArgs[0] == "verify" {
			err = cmdSiemVerify(root, cmdArgs[1:])
		} else if len(cmdArgs) > 0 && cmdArgs[0] == "stream" {
			err = cmdSiemStream(root, cmdArgs[1:])
		} else {
			err = cmdSiem(root, cmdArgs)
		}
	case "import":
		err = cmdImport(root, cmdArgs)
	case "media":
		err = cmdMedia(root, cmdArgs)
	case "form", "forms":
		err = cmdForms(root, cmdArgs)
	case "listing", "listings":
		err = cmdListings(root, cmdArgs)
	case "terms", "taxonomy":
		err = cmdTerms(root, cmdArgs)
	case "menu", "menus":
		err = cmdMenus(root, cmdArgs)
	case "ipfs":
		err = cmdIPFS(root, cmdArgs)
	case "demo":
		err = cmdDemo(root, cmdArgs)
	case "template", "templates":
		err = cmdTemplate(root, cmdArgs)
	case "theme":
		err = cmdTheme(root, cmdArgs)
	case "section", "sections":
		err = cmdSection(root, cmdArgs)
	case "assistant":
		err = cmdAssistant(root, cmdArgs)
	case "inbox":
		err = cmdInbox(root, cmdArgs)
	case "member":
		err = cmdMember(root, cmdArgs)
	case "scim":
		err = cmdSCIM(root, cmdArgs)
	case "access":
		err = cmdAccess(root, cmdArgs)
	case "signals":
		err = cmdSignals(root, cmdArgs)
	case "geo":
		err = cmdGeo(root, cmdArgs)
	case "board":
		err = cmdBoard(root, cmdArgs)
	case "gateway":
		err = cmdGateway(root, cmdArgs)
	case "decide":
		err = cmdDecide(root, cmdArgs)
	case "analytics":
		err = cmdAnalytics(root, cmdArgs)
	case "experiment":
		err = cmdExperiment(root, cmdArgs)
	case "personalise":
		err = cmdPersonalise(root, cmdArgs)
	case "assurance":
		err = cmdAssurance(root, cmdArgs)
	case "framework":
		err = cmdFramework(root, cmdArgs)
	case "entity":
		err = cmdEntity(root, cmdArgs)
	case "engagement":
		err = cmdEngagement(root, cmdArgs)
	case "proof":
		err = cmdProof(root, cmdArgs)
	case "screen":
		err = cmdScreen(cmdArgs)
	case "annotate":
		err = cmdAnnotate(cmdArgs)
	case "shield":
		err = cmdShield(root, cmdArgs)
	case "apps":
		err = cmdApps(root, cmdArgs)
	case "self":
		err = cmdSelf(root, cmdArgs)
	case "policy":
		err = cmdPolicy(root, cmdArgs)
	case "pending":
		err = cmdPending(root, cmdArgs)
	case "posture":
		err = cmdPosture(root, cmdArgs)
	case "type", "types":
		err = cmdTypes(root, cmdArgs)
	case "mcp":
		err = cmdMCP(root, cmdArgs)
	case "online":
		err = cmdOnline(root, cmdArgs)
	case "timestamp", "stamp":
		err = cmdTimestamp(root, cmdArgs)
	case "studio":
		err = cmdStudio(root, cmdArgs)
	case "site":
		err = cmdSite(root, cmdArgs)
	case "serve":
		err = cmdServe(root, cmdArgs)
	case "auth":
		err = cmdAuth(root, cmdArgs)
	case "token":
		err = cmdToken(root, cmdArgs)
	case "trust":
		err = cmdTrust(root, cmdArgs)
	case "spend":
		err = cmdSpend(root, cmdArgs)
	case "evolve":
		err = cmdEvolve(root, cmdArgs)
	case "a11y":
		err = cmdA11y(root, cmdArgs)
	case "records", "record":
		err = cmdRecords(root, cmdArgs)
	case "env", "environments":
		err = cmdEnv(root, cmdArgs)
	case "ext", "extensions":
		err = cmdExt(root, cmdArgs)
	case "feature":
		err = cmdFeature(root, cmdArgs)
	case "pay":
		err = cmdPay(root, cmdArgs)
	case "booking":
		err = cmdBooking(root, cmdArgs)
	case "letters":
		err = cmdLetters(root, cmdArgs)
	case "next":
		err = cmdNext(root, cmdArgs)
	case "go":
		err = cmdGo(root, cmdArgs)
	case "reviews":
		err = cmdReviews(root, cmdArgs)
	case "business":
		err = cmdBusiness(root, cmdArgs)
	case "mail":
		err = cmdMail(root, cmdArgs)
	case "newsletter":
		err = cmdNewsletter(root, cmdArgs)
	case "app":
		err = cmdApp(root, cmdArgs)
	case "events":
		err = cmdEvents(root, cmdArgs)
	case "blog":
		err = cmdBlog(root, cmdArgs)
	case "research":
		err = cmdResearch(root, cmdArgs)
	case "scan":
		err = cmdScan(root, cmdArgs)
	case "csp":
		err = cmdCSP(root, cmdArgs)
	case "config":
		err = cmdConfig(root, cmdArgs)
	case "verify":
		if err = noArguments(cmdArgs); err == nil {
			err = cmdVerify(root)
		}
	case "approvals":
		err = cmdApprovals(root, cmdArgs)
	// --version and --help as well as the subcommands.
	//
	// The GNU Coding Standards ask for both as options, and the reason is not
	// ceremony: a script or a packaging tool checking a program's version
	// tries `--version` and nothing else. `quilzo version` printed the same
	// string and was unreachable to everything that looks for it.
	case "version", "--version", "-V":
		// It takes nothing, as the commands that go through noArguments do.
		if err = noArguments(cmdArgs); err != nil {
			break
		}
		if w.JSON(map[string]any{"name": "quilzo", "version": version,
			"go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH,
			"license": "Apache-2.0"}) {
			return
		}
		fmt.Printf("quilzo %s\n", version)
		// -V is "the same, shorter", as the help says: the version alone,
		// for a script that reads one line. It printed all four.
		if cmd == "-V" {
			break
		}
		fmt.Println("Copyright (C) 2026 Rashik Adhikari")
		fmt.Println("Licensed under the Apache License, Version 2.0 " +
			"<https://www.apache.org/licenses/LICENSE-2.0>.")
		fmt.Println("There is NO WARRANTY, to the extent permitted by law.")
	case "help", "-h", "--help":
		// `quilzo help oidc` is the lines about oidc, as `quilzo oidc --help`
		// is; it printed the whole help, which has the answer somewhere in
		// six hundred lines.
		if len(cmdArgs) > 0 && movedOut[cmdArgs[0]] {
			w.Error(errMovedOut(cmdArgs[0]))
			os.Exit(out.ExitUsage)
		}
		// A word that is no command is said to be none, as it is without
		// help in front of it: `quilzo help zzz` printed every command and
		// exited 0, as though zzz were one of them.
		if len(cmdArgs) > 0 {
			if _, known := lookupNeed(cmdArgs[0], cmdArgs[1:]); !known {
				err = unknownCommand(cmdArgs[0])
				break
			}
			commandHelp(cmdArgs[0], cmdArgs[1:])
		} else {
			usage()
		}
	default:
		// A security module's command, registered from the module's own
		// file (modules.go) rather than written into this switch.
		if m, ok := moduleCommand(cmd); ok {
			err = m.run(root, cmdArgs)
			break
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
	// What the command started in the background, a message to the
	// security contact or the payment links brought up to date after a
	// publish, is finished before it exits, or given up on after half a
	// minute rather than hanging.
	if !finishBackground(30 * time.Second) {
		fmt.Fprintln(os.Stderr, "what this command started in the background was still running after 30s and was abandoned; the audit log has what happened")
	}
	// The flag set listed the flags it was asked for, and that is the answer,
	// not a failure: "flag: help requested" and exit 1 told a script asking
	// whether the command exists that it does not.
	if asked && errors.Is(err, flag.ErrHelp) {
		err = nil
	}
	if err != nil {
		err = overInTheirWords(root, cmd, nearestSubcommand(err))
		w.Error(err)
		// A gate refusing is a different outcome from the command breaking, and
		// a caller branching on exit status should be able to tell which.
		os.Exit(exitCode(err))
	}
}

// open is the one place any command gets a store, which is why encryption is
// wired here: every command inherits it, including the ones added next year by
// somebody who has not read this file.
//
// It refuses a root that holds no store. It made one wherever it was pointed,
// by whichever command came first, so a nightly `backup create` of a volume
// that was not mounted wrote a backup of nothing and said "backed up and
// checked", and `verify` of a mistyped --root said "0 object(s) intact" of
// the empty store it had just made there. A check that cannot fail on the
// wrong directory is how an empty backup is found on the day it is needed.
// Only init makes a store (makeStore).
func open(root string) (*store.Store, error) {
	if err := needStore(root); err != nil {
		return nil, err
	}
	return makeStore(root)
}

// errNoStore is a --root that holds no store. It exits 4, "not found".
var errNoStore = errors.New("no store")

// needStore refuses a root that is not a store, saying how one is made.
// main asks it of every command not listed as storeless. open asks again,
// and so do the commands that read a store's files without opening it, as
// `auth list` and `auditlog verify` do, for a caller that is not main.
//
// A root it cannot look into is said to be that. Asked only whether objects/
// could be found, a store its caller may not read answered as an empty
// directory does, and somebody who had left off `sudo -u quilzo` was told to
// make a store where one already was.
func needStore(root string) error {
	fi, err := os.Stat(filepath.Join(root, "objects"))
	if err == nil && fi.IsDir() {
		return nil
	}
	// Nothing is at a path that runs through a file, says Windows, and init
	// could make nothing there.
	for up := root; errors.Is(err, os.ErrNotExist) && filepath.Dir(up) != up; {
		up = filepath.Dir(up)
		if fi, uerr := os.Stat(up); uerr == nil {
			if !fi.IsDir() {
				err = fmt.Errorf("%s is a file, not a folder", up)
			}
			break
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the store at %s cannot be looked into: %w", root, err)
	}
	if err := noneYet(invoked.rootSaid, besideWindow(), root); err != nil {
		return err
	}
	return fmt.Errorf("%w at %s; quilzo --root %s init makes one", errNoStore, root, root)
}

// storeless is the commands that are not about a store, by the command and
// subcommand the help spells them with, or the command alone for its bare
// form. They run where --root holds none; every other command is refused
// there before it reads or makes anything (main).
//
// A list of what is let through, so a command added tomorrow is refused on
// the wrong directory until somebody says it need not be. The other way
// round was how it stood: only the commands that open a store refused, and
// the hundred that read its files for themselves answered of a mistyped
// --root that there were no tokens, no credentials kept and no findings.
//
// What is here says nothing of a store. It describes this build, which the
// release asks of the binary in a checkout with no store in it; or it lists
// what ships in every copy; or it works on a file its own line names, as a
// restore does on the day the store is gone.
var storeless = map[string]bool{
	// The log's writer runs as an account that cannot reach the store, in a
	// container the store is not mounted in. `logd status`, which compares
	// the two, is the store owner's and is not here.
	"logd": true,

	// This build: its bill of materials, its algorithms and its controls.
	"compliance": true, "compliance summary": true, "compliance sbom": true,
	"compliance crypto": true, "compliance controls": true,
	"compliance implementation": true, "compliance pledge": true,

	// A file the line names: a backup read or restored, a key made, and a
	// receipt or a transfer checked by somebody who was sent it.
	"backup key": true, "backup verify": true, "backup restore": true,
	"token keygen": true, "token proof": true,
	"agent verify-receipt": true, "proof verify": true, "proof stamp": true, "transfer verify": true,
	// A declaration and its calls on standard input, and nothing of a store.
	"agent probe": true,

	// What ships in every copy: the roles, the rules, the formats, the
	// layouts and the examples to start from.
	"auth roles":  true,
	"config list": true, "config explain": true,
	"policy params": true,
	"posture rules": true, "posture explain": true,
	"framework relations": true,
	"media":               true, "media formats": true,
	"section kinds": true, "site kinds": true,
	"template": true, "template list": true, "template show": true, "template layouts": true,
	"type example": true, "feature example": true,
	"blog example": true, "booking example": true, "events example": true,

	// The design is the templates directory's, beside the store, and these
	// read it and write nothing.
	"theme": true, "theme show": true, "theme tokens": true, "theme check": true,
	"theme fonts": true, "theme css": true, "theme export": true, "theme styles": true,
}

// storelessWhole is the commands that run without a store whatever follows
// them, having no subcommand that is about one.
//
// init and start, which make the store; init says of a word after it where a
// store goes. The demonstrations and the calculators, which the dispatch hands no
// root to, and `audit`, which reads a directory of templates. `auditlog`
// asks for itself, since a log copied out stands without its store
// (cmdAuditLog); its `dir` does not stand without one, and is not let
// through (runsWithoutAStore).
var storelessWhole = map[string]bool{
	"init": true, "start": true,
	"audit": true, "auditlog": true,
	"annotate": true, "screen": true,
}

// runsWithoutAStore reports whether a command runs where --root holds no
// store: help and the version, the shims this program runs itself as, and
// what the two lists above name.
func runsWithoutAStore(cmd string, args []string) bool {
	if helpOrVersion[cmd] || strings.HasPrefix(cmd, "__") {
		return true
	}
	// The studio makes the store it is about, as start does (onedesk.go).
	if cmd == "studio" && forOneDesk(args) {
		return true
	}
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	// `auditlog dir` is the one of auditlog's that is the store's: it says
	// and sets where the store's log is kept. Let through with the rest,
	// `auditlog dir /srv/audit` of a mistyped --root made the directory,
	// began a log and a key in it, and said the log had moved, of a store
	// that was not there.
	if cmd == "auditlog" && len(args) > 0 && args[0] == "dir" {
		return false
	}
	return storelessWhole[cmd] || storeless[helpKey(cmd, args)]
}

// makeStore opens the store at root, making it if it is not there: init's,
// and open's once it has found one.
//
// It is where a store made in a container's own layer is said (ephemeral.go).
// init said so and nothing else did: `docker run --rm IMAGE demo` with no
// volume said "Marginalia is installed" and exited 0 into the layer --rm
// then deleted, the same store made and lost without a word.
func makeStore(root string) (*store.Store, error) {
	made := !isStore(root)
	s, err := openEncrypted(root)
	if err == nil && made {
		warnContainerLayer(root)
	}
	return s, err
}

// reorder moves flags ahead of positional arguments.
//
// Go's flag package stops parsing at the first non-flag argument, so
// `add index=home.json -m "msg"` treats -m as a filename. That is the natural
// order to type and the CLI has to accept it, so flags are lifted out first.
// `valued` names the flags that consume the following argument; a boolean flag
// must not swallow the token after it.
func reorder(args []string, valued map[string]bool) []string {
	flags, positional := splitFlags(args, valued)
	return append(flags, positional...)
}

// splitFlags separates the flags, and the values they consume, from the
// positional arguments.
//
// Pulled out of reorder because the privilege gate needs the positional
// arguments too: it has to know which page a command is about before the
// command has parsed anything, so that a grant or a deny scoped to part of the
// site is enforced here as well as in the browser.
//
// One function rather than two readings of the same arguments. A second copy
// of "which flags take a value" would drift, and a drifted copy reads as a
// page name the word the command reads as a flag value — which authorises one
// resource and acts on another, and a check on the wrong resource is not a
// check.
func splitFlags(args []string, valued map[string]bool) (flags, positional []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positional = append(positional, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if n, _, hasEq := strings.Cut(name, "="); hasEq {
			_ = n
			continue // --flag=value carries its own value
		}
		if valued[name] && i+1 < len(args) {
			flags = append(flags, args[i+1])
			i++
		}
	}
	return flags, positional
}

// runInit is `quilzo init [--admin NAME] [--solution NAMES | --profile
// security|public]`.
//
// The line is read before anything is made. `quilzo init mysite`, as git
// takes a directory, made ./.quilzo and said so, and the store was not where
// the next command, `quilzo --root mysite serve`, looked for it.
func runInit(root string, args []string) error {
	opts, err := initFlags(args)
	if err != nil {
		return err
	}
	if opts.profile == profile.Public {
		return initPublicInstance(root, opts.pin)
	}
	if isPublicInstance(root) {
		return errPublicInstance(root, "has no administrator and no content of its own")
	}
	created := !isStore(root)
	if err := cmdInit(root); err != nil {
		return err
	}
	// What it is for before the administrator, so the first thing a person
	// is shown in the admin is the installation as it is meant to run.
	if !opts.said && asksWhatFor(root, created) {
		if opts.solutions, err = askWhatFor(os.Stdin); err != nil {
			return err
		}
	}
	if len(opts.solutions) > 0 || opts.said && fileExists(profilePath(root)) {
		if err := applySolutionsAtInit(root, opts.solutions, created); err != nil {
			return err
		}
	}
	return initAdmin(root, args, created)
}

// isStore reports whether root already holds a store: its objects, which
// opening a store makes before anything else is written there.
//
// It was whether the directory existed, asked twice, and in a container the
// directory always does: the image makes /srv/store so that a volume mounted
// on it is seeded with the right owner, and a mount point is a directory
// before anything is in it. So init there said "reusing /srv/store" of the
// store it was making, and gave it an upgraded installation's grace -- two
// weeks in which a token alone reached the admin -- instead of two factors
// from its first day.
func isStore(root string) bool {
	fi, err := os.Stat(filepath.Join(root, "objects"))
	return err == nil && fi.IsDir()
}

func cmdInit(root string) error {
	// main builds the writer; a test calling this first has not.
	if w == nil {
		w = out.New(false)
	}
	existed := isStore(root)
	s, err := makeStore(root)
	if err != nil {
		return err
	}
	if !existed {
		w.Human("created %s\n", s.Root())
		w.Human("  %scontent is immutable and addressed by hash; publishing "+
			"moves a pointer%s\n", dim, reset)
	} else {
		w.Human("reusing %s\n", s.Root())
		// open said it of a store it made; of one that was there, this does.
		warnContainerLayer(root)
	}
	return nil
}

// addValued names the flags `add` takes that consume the argument after them.
//
// A package-level table rather than a literal at the call site, because the
// privilege gate parses the same arguments to find out which pages are being
// written. The two have to agree about where the flags stop or they disagree
// about which word is a page.
var addValued = map[string]bool{
	"m": true, "author": true, "remove": true, "based-on": true,
}

// removePages takes the comma-separated names out of pages, unless
// anything left still uses one of them: a menu entry, a page reusing it as a
// block, a reference field or a type binding. The browser's rule, from the
// same function (site.PointingAt); this checked only for blocks, so a page
// the browser refused to delete was deleted from the terminal, leaving its
// menu entry pointing at nothing and every later publish refused. What names
// a page that is going too does not stop it, so two pages that name each
// other can go together.
func removePages(root string, pages map[string]any, list string) error {
	var names []string
	going := map[string]bool{}
	for _, name := range strings.Split(list, ",") {
		if name = strings.TrimSpace(name); name != "" && !going[name] {
			going[name] = true
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	remaining := make(map[string]any, len(pages))
	for k, v := range pages {
		if !going[k] {
			remaining[k] = v
		}
	}
	menus, err := loadMenus(root)
	if err != nil {
		return err
	}
	types, err := schema.Load(root)
	if err != nil {
		return err
	}
	for _, name := range names {
		if blockers := site.PointingAt(name, remaining, menus, types); len(blockers) > 0 {
			return fmt.Errorf("%s is still used by %s. Remove those first, or "+
				"they become links to a page that is not there",
				name, strings.Join(blockers, ", "))
		}
	}
	for _, name := range names {
		delete(pages, name)
	}
	return nil
}

func cmdAdd(root string, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	msg := fs.String("m", "edit", "commit message")
	// Empty by default, filled from the resolved caller below. The literal
	// "cli" was recorded as the author of every commit, which made a conflict
	// report that "cli" had changed the draft — true and useless.
	author := fs.String("author", "", "who to credit when the words are somebody else's; "+
		"the change is recorded as yours whatever this names")
	remove := fs.String("remove", "", "comma-separated page names to drop")
	basedOn := fs.String("based-on", "",
		"the draft commit this edit was made against; refuses if it has moved")
	merge := fs.Bool("merge", false,
		"with --based-on: merge instead of refusing, unless you and they "+
			"changed the same field")
	if err := parseOnce(fs, reorder(args, addValued)); err != nil {
		return err
	}
	if *merge && *basedOn == "" {
		// Refused rather than ignored. Without a base there is nothing to
		// merge against, and a flag that quietly does nothing is worse than
		// one that is not there — somebody would believe their write had been
		// merged when it had simply overwritten.
		return fmt.Errorf(
			"--merge needs --based-on: without the commit you were editing " +
				"there is nothing to merge against, and this would silently " +
				"overwrite instead")
	}
	// A person's change cannot say a machine wrote it (collab.PersonsMessage).
	if err := collab.PersonsMessage(*msg); err != nil {
		return err
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	// The commit every page below is read from, which is what this edit is
	// made against whether or not --based-on says so (SaveDraftOver).
	parent := s.GetRef(site.RefDraft)
	if parent == "" {
		parent = s.GetRef(site.RefLive)
	}
	pages := map[string]any{}
	if parent != "" {
		if pages, err = site.PagesAt(s, parent); err != nil {
			return err
		}
	}

	piped := false
	// Which of the pages it writes were there before, for the provenance
	// of a script an agent's token writes (markAgentScripts).
	had := map[string]bool{}
	for _, spec := range fs.Args() {
		name, path, ok := strings.Cut(spec, "=")
		if !ok {
			return errMisused{fmt.Errorf("expected NAME=FILE.json, got %q", spec)}
		}
		// NAME=- is the page piped in. Standard input is read once, so a
		// second would be an empty page.
		if path == stdio {
			if piped {
				return errMisused{fmt.Errorf("only one page can be read from standard input (%s)", spec)}
			}
			piped = true
		}
		body, err := readInput(path, 64<<20)
		if err != nil {
			return fmt.Errorf("cannot read %s: %w", path, err)
		}
		var v any
		if err := json.Unmarshal(body, &v); err != nil {
			return fmt.Errorf("%s is not valid JSON: %w", path, err)
		}
		if _, ok := pages[name]; ok {
			had[name] = true
		}
		pages[name] = v
	}
	if err := removePages(root, pages, *remove); err != nil {
		return err
	}

	// Content types are checked before anything is stored. Refusing the write
	// is the point: the store is immutable, so an invalid page that lands in it
	// is in the history for good, and "fix it in the next commit" leaves the
	// broken one addressable forever.
	// Extensions run before the type gate, so a transform produces content
	// that is then validated like anything else. An extension whose output
	// skipped validation would be a way to store what an author cannot.
	for name := range pages {
		fields, ok := pages[name].(map[string]any)
		if !ok {
			continue
		}
		out, xerr := runExtensions(root, ext.OnTransform, name, fields)
		if xerr != nil {
			return xerr
		}
		if _, xerr = runExtensions(root, ext.OnValidate, name, out); xerr != nil {
			return xerr
		}
		pages[name] = out
	}

	// Each page as it is to be written, in the language it is written in
	// (writeLimits), which the gate could not ask before the files were read.
	caller := resolveCaller(root, "")
	for _, name := range changedNames(fs.Args()) {
		if why := writeLimits(root, caller, name, pages[name]); why != "" {
			return errBlocked{fmt.Errorf("%s: %s", name, why)}
		}
	}

	types, err := gateWrite(root, pages)
	if err != nil {
		return err
	}

	// Recorded as the caller's, and --author naming somebody else credits
	// them in the message (recordedAs): recorded under the name given, dana's
	// change was lee's to every rule about who may approve it.
	who, message := caller.recordedAs(*author, *msg)
	changed := changedNames(fs.Args())
	var cid string
	var merged collab.Merged
	switch {
	case *merge:
		cid, merged, err = site.MergeDraftFrom(s, pages, message, who, *basedOn)
	case *basedOn != "":
		cid, err = site.SaveDraftFrom(s, pages, message, who, *basedOn)
	default:
		// No base named, and still one read: the draft the pages above came
		// from. This wrote them back with an empty base, which takes whatever
		// the draft is by then as the parent, so ten adds run at once left
		// two of their ten pages in the draft and all ten said they had
		// written theirs. Merged with whatever landed since, as --merge does,
		// because an add that touched nothing anybody else did has nothing
		// to be refused for.
		cid, merged, err = site.SaveDraftOver(s, pages, message, who, parent)
	}
	if err != nil {
		// A refused write is worth recording. Somebody tried to save over
		// somebody else's edit, and the fact that the store stopped them is
		// exactly the sort of thing a log exists to preserve.
		reason := "conflict"
		if *merge || *basedOn == "" {
			// Named apart in the log, because they are different events. A
			// refused save means the ref moved; a refused merge means two
			// people disagreed about a specific field, and only the second
			// needs somebody to decide something.
			reason = "merge-conflict"
		}
		record(root, caller.auditRecord("content.add", "/", audit.Denied,
			map[string]string{
				"pages":  strings.Join(changed, ","),
				"reason": reason,
			}))
		return conflictError(err, changed)
	}
	// The validation record is written after the content, so a crash between
	// the two leaves a page with no record rather than a record for a page that
	// was never stored. Unrecorded reads as unvalidated, which is the safe way
	// round.
	if err := types.Keep(nil); err != nil {
		return err
	}
	if err := markAgentScripts(root, s, cid, caller, who, pages, changed, had); err != nil {
		return fmt.Errorf("the draft was saved and the script an agent wrote is not marked as a model's (%w). "+
			"Do not approve it until quilzo provenance check is clean", err)
	}
	// The most ordinary write in the program, and it recorded nothing. AU-3
	// wants who did what; a log that holds every grant and no content change
	// answers a much narrower question than anyone reading it will assume.
	record(root, caller.auditRecord("content.add", "/", audit.Success,
		map[string]string{
			"commit": short(cid),
			"pages":  strings.Join(changed, ","),
			"author": who,
		}))
	// The draft's pages as written, which after a merge includes what landed
	// while this was working, not only what it read.
	written := len(pages)
	if merged.Pages != nil {
		written = len(merged.Pages)
	}
	// The commit under --json, which is what a script adding pages needs
	// next, for --based-on and for review. It answered nothing, exit 0.
	if w.JSON(map[string]any{"commit": cid, "pages": changed, "draft_pages": written,
		"kept_theirs": merged.TookTheirs, "kept_mine": merged.TookMine}) {
		return nil
	}
	w.Human("draft %s  %d page(s)\n", short(cid), written)
	sayClaims(claimsByOthers(root, caller.Name, append(changed, strings.Split(*remove, ",")...)))
	if message != *msg {
		w.Human("  %srecorded as yours, %s; %s is credited in its message%s\n",
			dim, who, strings.TrimSpace(*author), reset)
	}
	// What the merge took from each side, on success as well as on failure. A
	// merge reported only when it fails is a merge nobody trusts: silence
	// after one reads as "nothing happened", and something did.
	if len(merged.TookTheirs) > 0 {
		w.Human("\n  %smerged with %d change(s) made while you were working%s\n",
			dim, len(merged.TookTheirs), reset)
		for _, t := range merged.TookTheirs {
			w.Human("    %skept theirs: %s%s\n", dim, t, reset)
		}
		for _, t := range merged.TookMine {
			w.Human("    %skept yours:  %s%s\n", dim, t, reset)
		}
	}
	return nil
}

func cmdDiff(root string) error {
	s, err := open(root)
	if err != nil {
		return err
	}
	// One person's own pages are compared with the ones they kept last, and
	// not with what visitors got of those.
	live, draft := keptThere(s), s.GetRef(site.RefDraft)
	one := isOnePersons(root)
	if w.Mode == out.JSON {
		doc := map[string]any{"live": live, "draft": draft, "changes": []any{}}
		if draft != "" && live != draft {
			changes, err := readableDiff(root, s, live, draft)
			if err != nil {
				return err
			}
			rows := make([]map[string]any, 0, len(changes))
			for _, c := range changes {
				row := map[string]any{"kind": c.Kind, "path": c.Path}
				if fields, ferr := site.FieldChanges(s, c); ferr == nil && fields != nil {
					row["fields"] = fields
				}
				rows = append(rows, row)
			}
			doc["changes"] = rows
		}
		w.JSON(doc)
		return nil
	}
	if draft == "" {
		if one {
			w.Human("There is no web app yet.\n")
			return nil
		}
		fmt.Println("no draft")
		return nil
	}
	if live == draft {
		if one {
			w.Human("Nothing is new since you kept it last.\n")
			return nil
		}
		fmt.Println("draft matches live")
		return nil
	}
	changes, err := readableDiff(root, s, live, draft)
	if err != nil {
		return err
	}
	if len(changes) == 0 {
		fmt.Println("no content differences")
		return nil
	}
	colour := map[string]string{"added": green, "removed": red, "modified": yellow}
	for _, c := range changes {
		fmt.Printf("  %s%-9s%s %s\n", colour[c.Kind], c.Kind, reset, onOneLine(c.Path))
		// What changed inside it, which is what somebody approving it has
		// to read: the name alone was all this said.
		if c.Kind == "modified" {
			if fields, ferr := site.FieldChanges(s, c); ferr == nil {
				fmt.Print(fieldChangesText(fields, "      "))
			}
		}
	}
	switch {
	case !one:
		fmt.Printf("\n  %d change(s) between live and draft\n", len(changes))
	case live == "":
		w.Human("\n  %s, and nothing was put online yet.\n", count(len(changes), "change"))
	default:
		w.Human("\n  %s since you kept it last.\n", count(len(changes), "change"))
	}
	return nil
}

// readableDiff is what differs between two commits, of what the caller may
// read: the pages theirs to view, as the agent interface's diff answers.
//
// A reader may run `quilzo diff` (privilege.go), and it named every changed
// page. Once it showed what changed inside each, a reader denied a page was
// shown that page's words, before and after, by the command the deny was
// meant to hold against. A page out of reach is left out, as every list of
// pages they are shown leaves it out. What is not a page, the records under
// data, has no fields shown and is the whole site's, which the command
// itself asks about.
func readableDiff(root string, s *store.Store, from, to string) ([]site.Change, error) {
	changes, err := site.Diff(s, from, to)
	if err != nil {
		return nil, err
	}
	caller := resolveCaller(root, "")
	may, err := pageCheck(root, caller, auth.ActView)
	if err != nil {
		return nil, err
	}
	// The records are the whole site's: shown to whoever may read it, now
	// that somebody who may read only part of it may run this as well.
	whole := authorise(root, caller, auth.ActView, "/") == nil
	kept := changes[:0]
	for _, c := range changes {
		id := c.After
		if id == "" {
			id = c.Before
		}
		if tree := s.IsTree(id); (tree && whole) || (!tree && may(c.Path)) {
			kept = append(kept, c)
		}
	}
	return kept, nil
}

// fieldChangesText is a page's changed fields as lines of text, each
// indented by indent: the field's name, then what it said ("- ") and says
// now ("+ "), or for text of many lines, only the lines that differ. For a
// terminal, so the page's words go through forTerminal.
func fieldChangesText(fields []site.FieldChange, indent string) string {
	var b strings.Builder
	line := func(op, text string) {
		for _, l := range strings.Split(text, "\n") {
			b.WriteString(indent + "  " + op + " " + forTerminal(l) + "\n")
		}
	}
	for _, f := range fields {
		b.WriteString(indent + onOneLine(f.Field) + "\n")
		if f.Lines != nil {
			for _, l := range f.Lines {
				if l.Op != " " {
					line(l.Op, l.Text)
				}
			}
			continue
		}
		if f.Before != "" {
			line("-", f.Before)
		}
		if f.After != "" {
			line("+", f.After)
		}
	}
	return b.String()
}

// checkAccessibility renders every page in a commit and reports what fails.
//
// Rendering is required rather than inspecting the content, because what a
// reader receives is the rendered page. Content that looks fine and a template
// that drops the alt attribute produce an inaccessible site, and only the output
// shows it.
func checkAccessibility(root string, s *store.Store, commitID, tplDir string) ([]*a11y.Report, error) {
	_, reports, err := checkAccessibilityOf(root, s, commitID, tplDir)
	return reports, err
}

// checkAccessibilityOf is checkAccessibility, and the design it judged, for a
// publish to record as the one its gate passed (markDesignPublished) rather
// than reading templates/ again once every gate has run, by when it may hold
// a palette saved past the gate.
func checkAccessibilityOf(root string, s *store.Store, commitID, tplDir string) (*Design, []*a11y.Report, error) {
	pages, err := site.PagesAt(s, commitID)
	if err != nil {
		return nil, nil, err
	}
	// The whole design, loaded exactly as the public server loads it. A gate
	// that read one file while the server read a directory would be judging a
	// different site — and the interesting failures are the quiet direction:
	// a page rendered through the wrong layout looks fine to a checker.
	design, err := loadDesign(tplDir)
	if err != nil {
		// No layouts means nothing renders, so there is nothing to judge. Say
		// so rather than reporting a clean result over an empty check.
		return nil, nil, fmt.Errorf("nothing to render against: %w", err)
	}
	// Rendered the way the site serves them. Checking a page with its
	// navigation and its listings missing is checking a different document,
	// and it fails in both directions: a link that is only empty because the
	// name was not supplied blocks a publish, and a genuine failure inside a
	// menu is never seen.
	src := sourcesFor(root, s, commitID, siteName(root), pages)
	src.IconStyle = design.Theme.IconStyle()
	src.Scheme = design.Theme.Scheme()
	rendered := map[string]string{}
	var extra []*a11y.Report

	// A page asking for a layout this site does not have is a blocking failure
	// of its own. It used to be impossible to express, so it would have been
	// either a silent fallback to the default — a page nobody designed — or a
	// 500 for a reader. Named here, before anything is published.
	for page, layout := range design.Layouts.Missing(pages) {
		extra = append(extra, a11y.Blocker(page, "layout-not-found", "",
			fmt.Sprintf("this page asks for the %q layout, which this site does "+
				"not have. It would not render for a reader at all. Layouts "+
				"available: %s", layout,
				strings.Join(design.Layouts.Names(), ", "))))
	}

	// Colour contrast, which this program used to list under what it does not
	// check on the grounds that it lives in a stylesheet the tool cannot see.
	// The tool generates the stylesheet now, so the excuse expired: a ratio is
	// arithmetic over two hex values, and a theme that puts text below 4.5:1
	// against its own background is refused with both numbers named.
	if !design.OwnStylesheet {
		for _, f := range design.Theme.Check() {
			if !f.Blocking {
				continue
			}
			extra = append(extra, a11y.Blocker("theme", "theme-contrast",
				f.Criterion, f.Detail))
		}
	}

	// The words over a backdrop, judged against the worst picture its veil
	// could cover — for the pages that have one, and no others.
	var backdrop []theme.Finding
	if !design.OwnStylesheet {
		backdrop = design.Theme.CheckBackdrop()
	}

	for name, body := range pages {
		ctx, cerr := src.For(name, body, nil)
		if cerr != nil {
			return nil, nil, fmt.Errorf("assembling %s: %w", name, cerr)
		}
		_, layout, lerr := design.Layouts.For(body)
		if lerr != nil {
			// Already reported above as a blocking finding for this page.
			// Rendering it through something else to have something to check
			// would be checking a document nobody is served.
			continue
		}
		out, err := tmpl.Render(layout, ctx)
		if err != nil {
			return nil, nil, fmt.Errorf("rendering %s: %w", name, err)
		}
		rendered[name] = out
		if render.HasBackdrop(ctx["page"]) {
			for _, f := range backdrop {
				if f.Blocking {
					extra = append(extra, a11y.Blocker(name, "backdrop-contrast", f.Criterion, f.Detail))
				}
			}
		}
	}
	// Whether a recording has sound is the library's answer, recorded when it
	// was added: a silent one owes a description rather than captions, and
	// only a silent one may be a backdrop.
	return design, append(a11y.CheckAllWith(rendered, a11y.Options{Sound: mediaSound(root)}), extra...), nil
}

func cmdPublish(root string, args []string) error { return publishLine(root, args, true) }

// publishLine is `quilzo publish ARGS`, answering --json with what is live
// when answer is set: false where a publication is one step of a command
// that answers for itself, as `demo remove` does, which would otherwise
// write two documents.
func publishLine(root string, args []string, answer bool) error {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	force := fs.Bool("force-inaccessible", false,
		"publish despite blocking accessibility failures, and record that you did")
	reason := fs.String("reason", "", "why the override is justified (required with --force-inaccessible, "+
		"--force-unmarked and --no-a11y-check)")
	tplDir := fs.String("templates", "templates", "where page.html lives")
	skip := fs.Bool("no-a11y-check", false, "skip the check entirely (needs --reason, and is recorded)")
	forceUnmarked := fs.Bool("force-unmarked", false,
		"publish pages that declare no provenance (needs --reason)")
	// One commit, and the flags on either side of it. Parsing stopped at the
	// commit, so `publish COMMIT --no-a11y-check` ran the check it was told
	// to skip, and a second word was dropped.
	var pos []string
	if err := parseFlags(fs, args, &pos, 1); err != nil {
		return err
	}
	return publishAs(root, pos, resolveCaller(root, flagToken), publishFlags{
		force: *force, reason: *reason, tplDir: *tplDir, skip: *skip, forceUnmarked: *forceUnmarked,
		answer: answer,
	})
}

// publishFlags are publish's options, for a publish that did not come from
// its command line: one somebody scheduled.
//
// answer is whether what is live is the answer under --json: for `quilzo
// publish`, and not for a publication made as a step of `env promote`,
// `demo remove` or a schedule, whose command answers for itself.
type publishFlags struct {
	force, skip, forceUnmarked, answer bool
	reason, tplDir                     string
	// promoted is a publication env promote planned, past the environments
	// before production in order or skipping one on purpose.
	promoted bool
}

// beforeLiveMoves, when set, is called after every check a publish makes has
// passed and before live moves. The tests set it to land a save in exactly
// that gap (publishrace_test.go); nothing else does.
var beforeLiveMoves func()

// publishAs publishes on caller's authority, checked here: every gate, the
// freeze and dual authorisation run for whoever caller is, which is the
// point of a scheduled publish going through it.
func publishAs(root string, args []string, caller *Caller, opts publishFlags) error {
	force, reason, tplDir, skip, forceUnmarked := &opts.force, &opts.reason, &opts.tplDir, &opts.skip, &opts.forceUnmarked
	if *tplDir == "" {
		*tplDir = "templates"
	}
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{"reason": "authorisation"}))
		return err
	}
	// The shield froze publishing. Here too, so a scheduled publish or a
	// script does not go round it; `quilzo rollback` still works, and
	// `quilzo shield lift` ends the freeze.
	if err := refuseWhileFrozen(root); err != nil {
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{"reason": "frozen"}))
		return err
	}

	s, err := open(root)
	if err != nil {
		return err
	}
	target := ""
	if len(args) > 0 {
		target = args[0]
	}
	// The draft, read once: every gate below is asked about this commit and
	// this commit is what goes live. Each of them read the draft again, and
	// so did site.Publish(s, ""), so a save landing between the checks and
	// the publish went live with none of them having seen it.
	if target == "" {
		target = s.GetRef(site.RefDraft)
	}
	// Nothing drafted is said as that, before any gate runs: a gate asked
	// to examine no commit answered "not an object id", which sent a first
	// publish off looking for a broken image.
	if target == "" {
		if isOnePersons(root) {
			return errors.New("there is no web app yet. Open Quilzo and make one")
		}
		return fmt.Errorf("there is nothing to publish: no page has been " +
			"drafted yet. quilzo add NAME=FILE.json drafts one")
	}
	// One person's pages keep their open questions, and what visitors get of
	// them is what every gate below is asked about.
	if target, err = visitorsOf(root, s, target); err != nil {
		return err
	}
	// Past the environment before production by promotion only, which
	// plans the move itself and lets one be skipped on purpose.
	if !opts.promoted {
		if err := unstagedPublish(root, s, target); err != nil {
			record(root, caller.auditRecord("publish", "/", audit.Denied,
				map[string]string{"reason": "unstaged"}))
			return err
		}
	}
	// Each page the publish would change, asked about its own path: a deny
	// of publishing on /legal is not seen by a check on "/".
	if err := mayPublishChanges(root, s, caller, target); err != nil {
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{"reason": "authorisation"}))
		return err
	}
	// Every check about the content, run here and by every other surface.
	//
	// They used to be five blocks in this function, and only this function:
	// classification, image rights, references, arrangement and claims were
	// enforced on the command line and nowhere else, while "already expired"
	// and "a menu entry pointing at nothing" were enforced in the browser and
	// not here. internal/gate has the table and the demo that proves it.
	//
	// All of them before the two that can be waived, rather than interleaved
	// with them. Nothing in this set takes an override, so a draft that is
	// going to be refused is refused before anybody is asked to justify a
	// waiver for something else — and before two colleagues are asked to
	// approve it.
	if refused, advice, gerr := contentGates(root, s, target, *tplDir).Run(); gerr != nil {
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{"reason": "a gate could not run",
				"detail": gerr.Error()}))
		return errBlocked{gerr}
	} else if refused != nil {
		for _, f := range advice {
			w.Human("  %s%s%s\n", dim, f.String(), reset)
		}
		for _, f := range refused.Findings {
			w.Human("  %s%s%s\n", yellow, f.String(), reset)
		}
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{"reason": refused.Check.Name,
				"count": fmt.Sprintf("%d", len(refused.Findings))}))
		return errBlocked{fmt.Errorf("%s", refused.Check.Refusal(len(refused.Findings)))}
	} else {
		for _, f := range advice {
			w.Human("  %s%s%s\n", dim, f.String(), reset)
		}
	}

	// AI Act Article 50, on the surface a pipeline actually uses.
	//
	// README says "publishing an unmarked AI-generated page is refused, not
	// warned about", flatly and without naming a surface. It was true of the
	// admin and of the agent interface and had never been true here — the one
	// interface a deployment script drives. `quilzo publish && deploy` shipped
	// unmarked generated content with status zero, which is the shape of every
	// other failure this program was built to refuse.
	//
	// Overridable, and that is a correction rather than a weakening.
	//
	// The first version of this gate had no override, on the reasoning that a
	// store with nothing AI-written is unaffected. That reasoning was wrong
	// and one live publish showed it: unmarkedAt returns pages with no
	// provenance record at all, which on a fresh store is every page a person
	// has just written by hand. It refused the first publish of a
	// hand-authored site, which is not what Article 50 asks of anybody.
	//
	// So it blocks and can be overridden, exactly as the admin screen does,
	// and the override is recorded. Being stricter here than the interface
	// most people use would not have made the claim truer; it would have made
	// the command line the one nobody could use.
	//
	// The way to satisfy it rather than override it is `quilzo provenance set`
	// for new content, or `quilzo provenance backfill` for a store that
	// predates the records.
	unmarked, uerr := unmarkedAt(root, s, target)
	if uerr != nil {
		// A gate that cannot run must not exit like a gate that passed. The
		// accessibility gate below says this at length; the reasoning is the
		// same one and it is not weaker for being a legal obligation rather
		// than an ethical one.
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{
				"reason": "provenance check could not run",
				"detail": uerr.Error(),
			}))
		return errBlocked{fmt.Errorf(
			"the provenance check could not run, so publishing would claim a "+
				"check that did not happen: %v", uerr)}
	}
	if len(unmarked) > 0 && !*forceUnmarked {
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{
				"reason": "unmarked content",
				"pages":  fmt.Sprintf("%d", len(unmarked)),
			}))
		return errBlocked{fmt.Errorf(
			"%d page(s) have no provenance and cannot be published: %s\n"+
				"  say who or what wrote each:\n"+
				"    quilzo provenance set PAGE --source humanEdits --author WHO\n"+
				"    (or trainedAlgorithmicMedia, compositeWithTrainedAlgorithmicMedia,\n"+
				"     algorithmicMedia — the IPTC digitalSourceType names)\n"+
				"  for a store that predates the records: quilzo provenance backfill\n"+
				"  or publish anyway: --force-unmarked --reason \"...\"",
			len(unmarked), strings.Join(unmarked, ", "))}
	}
	if len(unmarked) > 0 && *forceUnmarked && strings.TrimSpace(*reason) == "" {
		return errBlocked{fmt.Errorf(
			"--force-unmarked needs --reason: the override is recorded, and " +
				"an override with no reason records only that somebody wanted " +
				"one")}
	}
	// What this publish waived, for its record, as the browser's names it.
	// The command line recorded the accessibility override and nothing
	// else, so a publish of pages with no provenance, let through on a
	// stated reason, read in the log the same as one of marked pages.
	var waived []string
	if len(unmarked) > 0 && *forceUnmarked {
		waived = append(waived, "unmarked-ai")
	}

	// The gate runs before the pointer moves. ATAG Part B asks that the tool
	// help authors produce accessible content, and a report printed after
	// publishing helps nobody — the inaccessible page is already being served.
	//
	// publish.require_a11y is the same decision made once instead of per
	// command, which is what its own text in the settings table says it is —
	// and nothing read it, so the sentence was false and `quilzo config set
	// publish.require_a11y false` reported success and changed nothing.
	//
	// Only the off value does anything here. A setting left at its default
	// cannot turn the check on, because the check is already on; turning it
	// off is a weakening, which is why the table attaches a Weaker rule to it
	// and asks for a written reason before it is accepted.
	required := true
	if cfg, cerr := loadConfig(root); cerr == nil && cfg != nil {
		required = cfg.Bool("publish.require_a11y")
	}
	if !required {
		// Recorded, because a configured skip is still a skip and the audit
		// log is where "this publication was not checked" has to be legible.
		// --no-a11y-check records the same thing per command; this records it
		// per publication, which is the point of moving the decision. With
		// the flag as well, too: this was written only without it, and the
		// publish record named only a skip the setting had not already made,
		// so the two together left no trace that nothing was checked.
		record(root, caller.auditRecord("publish", "/", audit.Success,
			map[string]string{
				"a11y": "not checked",
				"why":  "publish.require_a11y is off",
			}))
		w.Human("  %saccessibility not checked: publish.require_a11y is "+
			"off%s\n", yellow, reset)
	}
	// --no-a11y-check is a waiver of a blocking gate like the others, so it
	// takes a reason and is recorded with it. It needed nothing: one flag
	// put a video with sound and no captions live, a page the gate calls
	// unusable for someone, while --force-inaccessible beside it asked for a
	// written reason, and afterwards the publish read in the log the same
	// as one that had been checked.
	if required && *skip {
		if strings.TrimSpace(*reason) == "" {
			record(root, caller.auditRecord("publish", "/", audit.Denied,
				map[string]string{"reason": "accessibility check skipped with no reason"}))
			return errBlocked{fmt.Errorf(
				"--no-a11y-check needs --reason: skipping the check is recorded, " +
					"and a skip with no reason is indistinguishable from not " +
					"knowing the check exists")}
		}
		waived = append(waived, "a11y-check")
		w.Human("  %saccessibility not checked: %s%s\n", yellow, *reason, reset)
	}
	// The design the gate judged, which is the one this publish records as
	// passed; nil when no gate looked at it.
	var checked *Design
	if required && !*skip {
		judged, reports, cerr := checkAccessibilityOf(root, s, target, *tplDir)
		checked = judged
		if cerr != nil {
			// A gate that cannot run must not exit like a gate that passed.
			//
			// This printed "accessibility check skipped" and published, with
			// status zero. In a pipeline that is a green build: `quilzo
			// publish && deploy` deploys, and a typo in --templates means the
			// check never runs again and nothing ever says so. Absence read as
			// a claim, which is the failure this whole program is arranged to
			// avoid.
			//
			// Refusing here rather than guessing whether the template is
			// missing on purpose. A headless store that renders elsewhere is a
			// real case, and --no-a11y-check is how it says so — once, in the
			// pipeline, deliberately, and recorded in the audit log as a
			// choice somebody made.
			record(root, caller.auditRecord("publish", "/", audit.Denied,
				map[string]string{
					"reason": "accessibility check could not run",
					"detail": cerr.Error(),
				}))
			//
			// A store with no templates at all is where an import leaves
			// somebody: their pages are in, and nothing renders them. It
			// said "create the template", and the command that writes one
			// was not named.
			fix := "  create the template, point --templates at it, or pass " +
				"--no-a11y-check --reason \"...\" if this store is not what " +
				"renders the pages"
			var none errUnavailable
			if errors.As(cerr, &none) {
				fix = "  this store has no templates yet: `quilzo template use article --no-content` writes one " +
					"without touching your pages (`quilzo template list` shows the others);\n" +
					"  or point --templates at yours, or pass --no-a11y-check --reason \"...\" if this " +
					"store is not what renders the pages"
			}
			return errBlocked{fmt.Errorf(
				"the accessibility check could not run, so publishing would "+
					"claim a check that did not happen: %v\n%s", cerr, fix)}
		} else if n := a11y.BlockingCount(reports); n > 0 {
			if w.Mode != out.JSON {
				printA11y(reports)
			}
			if !*force {
				// A refusal is an audit event in its own right. AU-3 wants the
				// outcome, and "someone tried to publish inaccessible content"
				// is exactly the sort of attempt a log exists to preserve.
				record(root, caller.auditRecord("publish", "/", audit.Denied,
					map[string]string{
						"reason":   "accessibility",
						"blocking": fmt.Sprintf("%d", n),
					}))
				return fmt.Errorf(
					"%d blocking accessibility failure(s); this content is unusable "+
						"for someone.\nFix them, or publish with --force-inaccessible "+
						"--reason \"...\" to record the decision", n)
			}
			if strings.TrimSpace(*reason) == "" {
				return fmt.Errorf(
					"--force-inaccessible needs --reason. An override without a stated " +
						"justification is indistinguishable from not checking")
			}
			waived = append(waived, "accessibility")
			w.Human("  %soverriding %d blocking failure(s): %s%s\n",
				yellow, n, *reason, reset)
		}
	}

	// Dual authorization, last of the gates, because it is the one about people
	// rather than about content. A change that fails the accessibility or
	// provenance checks should be told that first — asking two colleagues to
	// approve something the tool is going to refuse anyway wastes their time
	// and teaches them the approval is a formality.
	//
	// A policy that cannot be read refuses, as the machine interface does.
	// This was `perr == nil && ...`, so a damaged or unreadable approval.json
	// switched the gate off for this command and for every scheduled publish
	// behind it, which is the shape the other gates above were cured of.
	pol, perr := loadApprovalPolicy(root)
	if perr != nil {
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{"reason": "the approval policy could not be read",
				"detail": perr.Error()}))
		return errBlocked{fmt.Errorf("the approval policy could not be read, so "+
			"publishing would claim a check that did not happen: %v\n"+
			"  repair %s, or remove it to fall back to the settings", perr,
			approvalPolicyPath(root))}
	}
	if pol.Required > 0 || pol.RequireHumanForAI {
		// The approvals of what is being published, which is the draft
		// unless a commit was named (see proposalFor).
		prop, _, cerr := proposalFor(root, s, target)
		if cerr != nil {
			record(root, caller.auditRecord("publish", "/", audit.Denied,
				map[string]string{"reason": "the approval check could not run",
					"detail": cerr.Error()}))
			return errBlocked{fmt.Errorf("the approval check could not run, so "+
				"publishing would claim a check that did not happen: %v", cerr)}
		}
		d := pol.Evaluate(*prop, kindOfPrincipal(root), time.Now())
		if !d.Allowed {
			record(root, caller.auditRecord("publish", "/", audit.Denied,
				map[string]string{
					// "proposal" and not "content": Append refuses
					// any key containing "content" and refuses the
					// whole record with it, so every publish blocked
					// by dual authorisation went unrecorded — the one
					// gate whose entire purpose is that somebody
					// later can see it was tried.
					"reason":     "dual-authorization",
					"have":       fmt.Sprintf("%d", d.Have),
					"need":       fmt.Sprintf("%d", d.Need),
					"proposal":   prop.Content,
					"author":     prop.Author,
					"authorkind": prop.AuthorKind,
				}))
			return errBlocked{fmt.Errorf("%s\n  quilzo review status",
				d.Reason)}
		}
		w.Human("  %s%s%s\n", green, d.Reason, reset)
	}

	if beforeLiveMoves != nil {
		beforeLiveMoves()
	}
	// The design the gates above passed is what the site takes with this
	// publish, a change to it alone included, recorded before the pages
	// move so the site reads the two together (designreload.go).
	designChanged, undoDesign, derr := markDesignPublished(root, *tplDir, designDigest(checked))
	var moved errDesignMoved
	if errors.As(derr, &moved) {
		record(root, caller.auditRecord("publish", "/", audit.Denied,
			map[string]string{"reason": "the design changed after it was checked"}))
		return errBlocked{derr}
	}
	if derr != nil {
		w.Human("  %s%v%s\n", yellow, derr, reset)
	}
	pub, err := site.Publish(s, target)
	if err != nil {
		undoDesign()
		return err
	}
	pagesMoved := len(pub.Changes) > 0 || pub.Previous != pub.Published
	if !pagesMoved && !designChanged {
		if opts.answer && w.JSON(map[string]any{"commit": pub.Published, "previous": pub.Previous, "changes": []string{}, "already_live": true}) {
			return nil
		}
		if isOnePersons(root) {
			w.Human("Nothing is new. %s\n", keptHere(root))
			return nil
		}
		w.Human("already live\n")
		return nil
	}
	detail := map[string]string{
		"commit":   short(pub.Published),
		"changes":  fmt.Sprintf("%d", len(pub.Changes)),
		"override": overrideNote(*force, *reason),
	}
	if designChanged {
		detail["design"] = "changed"
	}
	if len(waived) > 0 {
		detail["waived"] = strings.Join(waived, ",")
		detail["reason"] = *reason
	}
	if !required || *skip {
		detail["a11y"] = "not checked"
	}
	record(root, caller.auditRecord("publish", "/", audit.Success, detail))
	keepToGoBackTo(root, *tplDir, s, caller)
	if !pagesMoved {
		// Only the design: the pages were live already, and nothing a
		// pointer could go back to has moved. Under --json it says so as
		// one document, as every other publish answers.
		if opts.answer && w.JSON(map[string]any{"commit": pub.Published, "previous": pub.Previous, "changes": []string{}, "design": "changed"}) {
			return nil
		}
		if isOnePersons(root) {
			w.Human("%s\n", keptHere(root))
			return nil
		}
		w.Human("the design is live now; the pages were live already (%s)\n", onOneLine(short(pub.Published)))
		return nil
	}

	// Told after the fact, never before, and a failure here never blocks. A
	// receiver being down is not a reason to stop publishing — making it one
	// hands anybody who can take an endpoint offline the ability to stop the
	// site being updated.
	var changed []string
	for _, c := range pub.Changes {
		changed = append(changed, c.Path)
	}
	fireWebhooks(root, "published", pub.Published, changed)
	// What is live now under --json, which a deployment script needs to
	// record and to roll back to. It answered nothing, exit 0.
	if opts.answer && w.JSON(map[string]any{"commit": pub.Published, "previous": pub.Previous, "changes": changed}) {
		syncPayAfterLive(root, caller)
		return nil
	}
	if isOnePersons(root) {
		w.Human("%s\n", keptHere(root))
		syncPayAfterLive(root, caller)
		return nil
	}
	w.Human("live is now %s  (%d change(s))\n", onOneLine(short(pub.Published)), len(pub.Changes))
	if designChanged {
		w.Human("  %sand the design changed since the last publish, which the site takes with it%s\n", dim, reset)
	}
	syncPayAfterLive(root, caller)
	if pub.Previous != "" {
		w.Human("  %sprevious %s is still stored; `quilzo rollback` moves the "+
			"pointer back%s\n", dim, short(pub.Previous), reset)
	}
	// Said plainly because it is the one thing a pointer cannot fix.
	w.Human("  %srolling back restores the content, not the fact that it was "+
		"published%s\n", dim, reset)
	return nil
}

func cmdRollback(root string, args []string) error {
	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	steps := fs.Int("steps", 1, "how many earlier publications to go back")
	if err := parseFlags(fs, reorder(args, map[string]bool{"steps": true}), nil, 0); err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	rollBack := site.Rollback
	if isOnePersons(root) {
		rollBack = func(s *store.Store, steps int) (site.Publication, error) {
			return rollbackWhole(root, s, steps, caller)
		}
	}
	pub, err := rollBack(s, *steps)
	if err != nil {
		record(root, caller.auditRecord("rollback", "/", audit.Denied,
			map[string]string{"steps": fmt.Sprintf("%d", *steps),
				"reason": err.Error()}))
		return err
	}
	// Rollback changes what the public is served and recorded nothing, which
	// made it the quietest way to change the live site in the whole program.
	record(root, caller.auditRecord("rollback", "/", audit.Success,
		map[string]string{
			"from":  short(pub.Previous),
			"to":    short(pub.Published),
			"steps": fmt.Sprintf("%d", *steps),
		}))
	var reverted []string
	for _, c := range pub.Changes {
		reverted = append(reverted, c.Path)
	}
	fireWebhooks(root, "rolled-back", pub.Published, reverted)
	// As publish answers: this printed its prose under --json too.
	if w.JSON(map[string]any{"commit": pub.Published, "previous": pub.Previous, "reverted": reverted}) {
		syncPayAfterLive(root, caller)
		return nil
	}
	if isOnePersons(root) {
		w.Human("It is the one from before again. What you had is under What people saw before. %s\n", onlineAfter(root))
		syncPayAfterLive(root, caller)
		return nil
	}
	w.Human("live is now %s  (%d change(s) reverted)\n",
		short(pub.Published), len(pub.Changes))
	syncPayAfterLive(root, caller)
	w.Human("  %srolled back from %s, which is still stored and can be "+
		"published again%s\n", dim, short(pub.Previous), reset)
	return nil
}

func cmdLog(root string, args []string) error {
	fs := flag.NewFlagSet("log", flag.ContinueOnError)
	ref := fs.String("ref", site.RefDraft, "which ref to walk")
	limit := fs.Int("limit", 20, "how many commits")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	head := s.GetRef(*ref)
	if head == "" {
		return errNotFound{fmt.Errorf("no ref %q", *ref)}
	}
	if err := mayReadRegisterAt(root, s, *ref); err != nil {
		return err
	}
	live := s.GetRef(site.RefLive)
	hist, err := readableHistory(root, s, head, *limit)
	if err != nil {
		return err
	}
	if w.Mode == out.JSON {
		rows := make([]map[string]any, 0, len(hist))
		for _, h := range hist {
			rows = append(rows, map[string]any{"id": h.ID, "author": h.Commit.Author,
				"message": h.Commit.Message, "live": h.ID == live})
		}
		w.JSON(map[string]any{"ref": *ref, "commits": rows})
		return nil
	}
	for _, h := range hist {
		mark := ""
		if h.ID == live {
			mark = green + " ← live" + reset
		}
		fmt.Printf("  %s  %-10s %s%s\n", short(h.ID), h.Commit.Author, h.Commit.Message, mark)
	}
	return nil
}

// readableHistory is the commits a log shows the caller: the whole history
// to whoever may read the whole site, and to somebody who may read only part
// of it the commits that changed pages of that part and nothing else.
//
// A commit's message and author say what it changed, and its changes are
// the whole site's when they reach a page out of the caller's reach or the
// records, so a commit that touched one is left out whole rather than shown
// with its message. As many commits as were asked for are shown when there
// are that many among the last twenty times as many, which is as far back
// as it looks.
func readableHistory(root string, s *store.Store, head string, limit int) ([]struct {
	ID     string
	Commit store.Commit
}, error) {
	caller := resolveCaller(root, "")
	// A credential limited to some content types or languages is let read
	// "/", which is no one type or language, and may still not read the
	// whole site: shown the whole history, a token issued `--types policy`
	// was listed each commit to the product page that diff leaves out.
	if authorise(root, caller, auth.ActView, "/") == nil && !caller.Limits.LimitsContent() &&
		!deniedReadingSomewhere(root, caller) {
		return s.History(head, limit)
	}
	may, err := pageCheck(root, caller, auth.ActView)
	if err != nil {
		return nil, err
	}
	// Bounded, so a long history with little of it readable is not walked
	// to its first commit, each with a diff.
	all, err := s.History(head, limit*20)
	if err != nil {
		return nil, err
	}
	kept := all[:0]
	for _, h := range all {
		if len(kept) == limit {
			break
		}
		parent := ""
		if len(h.Commit.Parents) > 0 {
			parent = h.Commit.Parents[0]
		}
		changes, err := site.Diff(s, parent, h.ID)
		if err != nil {
			return nil, err
		}
		readable := len(changes) > 0
		for _, c := range changes {
			id := c.After
			if id == "" {
				id = c.Before
			}
			if s.IsTree(id) || !may(c.Path) {
				readable = false
				break
			}
		}
		if readable {
			kept = append(kept, h)
		}
	}
	return kept, nil
}

// deniedReadingSomewhere reports whether the caller is denied reading some
// part of the site's content, which being let read "/" does not show: a
// deny on /legal does not reach "/". Shown the whole history for being let
// read "/", a reader denied /legal was listed each commit to the terms by
// its message and its author, which diff, find and lock list left out.
//
// Unreadable policy counts as a deny, so the log errs towards showing less.
func deniedReadingSomewhere(root string, c *Caller) bool {
	p, err := loadPolicy(root)
	if err != nil {
		return true
	}
	for _, b := range p.Snapshot() {
		if b.Deny && (strings.EqualFold(b.Principal, c.Name) || (c.Actor != "" && b.Principal == c.Actor)) &&
			!auth.IsArea(b.Resource) && !p.EvaluateFor(c.Name, c.Actor, auth.ActView, b.Resource).Allowed {
			return true
		}
	}
	return false
}

func cmdRender(root string, args []string) error {
	fs := flag.NewFlagSet("render", flag.ContinueOnError)
	ref := fs.String("ref", site.RefLive, "which ref to read")
	out := fs.String("o", "", "write here instead of stdout")
	var pos []string
	if err := parseFlags(fs, args, &pos, 2); err != nil {
		return err
	}
	if len(pos) < 2 {
		return errMisused{fmt.Errorf("usage: quilzo render PAGE TEMPLATE")}
	}
	pageName, templatePath := pos[0], pos[1]

	s, err := open(root)
	if err != nil {
		return err
	}
	pages, err := site.PagesAt(s, *ref)
	if err != nil {
		return err
	}
	page, ok := pages[pageName]
	if !ok {
		names := make([]string, 0, len(pages))
		for n := range pages {
			names = append(names, n)
		}
		sort.Strings(names)
		return errNotFound{fmt.Errorf("no page %q; have %s", pageName, strings.Join(names, ", "))}
	}

	src, err := atomicfile.Read(templatePath)
	if err != nil {
		return err
	}
	// The same context the server builds, not one assembled here.
	//
	// This command built its own: the page, and a list of page names. So it
	// rendered a document with no navigation, no listings, no form stamp and
	// none of the derived companions — which is not the page anybody is
	// served, and this is the command people reach for to look at one. Found
	// by adding a listing section to a page and rendering it: the heading came
	// out and the rows did not, because nothing had resolved them.
	//
	// The same argument as the accessibility gate and the exports, which were
	// moved onto this builder for the same reason. See internal/render.
	cid := s.GetRef(*ref)
	if cid == "" {
		cid = *ref
	}
	ctx, err := sourcesFor(root, s, cid, siteName(root), pages).
		For(pageName, page, nil)
	if err != nil {
		return err
	}
	html, err := tmpl.Render(string(src), ctx)
	if err != nil {
		return fmt.Errorf("template: %w", err)
	}
	if !toStdout(*out) {
		if err := os.WriteFile(*out, []byte(html), 0o644); err != nil {
			return err
		}
		fmt.Printf("wrote %s\n", onOneLine(*out))
		return nil
	}
	writeRendered(os.Stdout, html)
	return nil
}

// writeRendered prints a rendered page: exactly, when it is going to a file
// or a pipe, and with control characters made visible when a person is
// reading it in a terminal.
//
// The page is HTML, so the template engine has escaped everything that means
// something to a browser. It has not escaped what means something to a
// terminal, because a browser never sees one: an escape sequence in a page
// somebody else wrote would otherwise run in the terminal of whoever
// previewed it.
func writeRendered(out *os.File, html string) {
	if fi, err := out.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		html = forTerminal(html)
	}
	_, _ = io.WriteString(out, html)
}

func cmdAudit(args []string) error {
	dir := cmp.Or(templatesAt, "templates")
	pos, err := positionals(args, 1)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		dir = pos[0]
		// A directory that was named and is not there is not one with
		// nothing to report. `audit pages`, for the templates of some pages,
		// walked nothing and said "no template opts out of escaping".
		if fi, serr := os.Stat(dir); serr != nil || !fi.IsDir() {
			return fmt.Errorf("%s is not a directory of templates: quilzo audit [DIR]", dir)
		}
	}
	total := 0
	raw := []map[string]any{}
	err = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".html" {
			return nil
		}
		body, err := atomicfile.Read(path)
		if err != nil {
			return nil
		}
		sites := tmpl.RawSites(string(body))
		if len(sites) > 0 {
			raw = append(raw, map[string]any{"template": path, "raw": sites})
			if w.Mode != out.JSON {
				fmt.Printf("  %s\n", path)
				for _, s := range sites {
					fmt.Printf("      %sraw%s %s\n", yellow, reset, s)
				}
			}
			total += len(sites)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if w.JSON(map[string]any{"templates": dir, "unescaped": raw, "total": total}) {
		return nil
	}
	if total > 0 {
		fmt.Printf("\n  %d place(s) where escaping is switched off. Each one is a "+
			"decision to trust that content.\n", total)
	} else {
		fmt.Println("  no template opts out of escaping")
	}
	return nil
}

// printA11y renders a set of reports for a person, worst first.
func printA11y(reports []*a11y.Report) {
	for _, r := range reports {
		if len(r.Findings) == 0 {
			continue
		}
		fmt.Printf("\n  %s%s%s\n", bold, onOneLine(r.Page), reset)
		for _, f := range r.Findings {
			colour := yellow
			if f.Severity == a11y.Blocking {
				colour = red
			}
			fmt.Printf("    %s%s%s  %s: %s (%s)\n      %s\n",
				colour, f.Severity, reset, onOneLine(f.Plain().Title), onOneLine(f.Rule), onOneLine(f.Criterion),
				onOneLine(f.Detail))
			if f.Excerpt != "" {
				fmt.Printf("      %s%s%s\n", dim, onOneLine(f.Excerpt), reset)
			}
		}
	}
}

func cmdA11y(root string, args []string) error {
	fs := flag.NewFlagSet("a11y", flag.ContinueOnError)
	ref := fs.String("ref", site.RefDraft, "which ref to check")
	tplDir := fs.String("templates", "templates", "where page.html lives")
	if err := parseFlags(fs, args, nil, 0); err != nil {
		return err
	}
	s, err := open(root)
	if err != nil {
		return err
	}
	target := s.GetRef(*ref)
	if target == "" {
		target = *ref
	}
	reports, err := checkAccessibility(root, s, target, *tplDir)
	if err != nil {
		return err
	}

	blocking := a11y.BlockingCount(reports)
	total := 0
	for _, r := range reports {
		total += len(r.Findings)
	}
	if reports == nil {
		reports = []*a11y.Report{}
	}
	// What a program reads: every page's findings, and what was and was
	// not checked, which is as much a part of the answer as the findings.
	if w.JSON(map[string]any{"pages": len(reports), "findings": total, "blocking": blocking,
		"reports": reports}) {
		if blocking > 0 {
			return fmt.Errorf("%d blocking failure(s)", blocking)
		}
		return nil
	}
	fmt.Printf("%d page(s) checked, %d finding(s), %d blocking\n",
		len(reports), total, blocking)
	printA11y(reports)

	// A clean result must never read as "this site is accessible".
	if len(reports) > 0 {
		fmt.Printf("\n  %schecked:%s\n", bold, reset)
		for _, c := range reports[0].Checked {
			fmt.Printf("    %s\n", c)
		}
		fmt.Printf("  %snot checked, and needs a person:%s\n", bold, reset)
		for _, c := range reports[0].NotCheck {
			fmt.Printf("    %s%s%s\n", dim, c, reset)
		}
	}
	if blocking > 0 {
		return fmt.Errorf("%d blocking failure(s)", blocking)
	}
	return nil
}

func cmdVerify(root string) error {
	s, err := open(root)
	if err != nil {
		return err
	}
	n, err := s.Verify()
	if err != nil {
		// Bare: main writes it to stderr in red when stderr is a terminal.
		// It carried stdout's red, so `quilzo verify 2>err.log` at a
		// terminal wrote escape codes into the log.
		return err
	}
	// The count under --json, as `auditlog verify` gives its entries. This
	// printed its prose whatever was asked for, so a script checking that
	// nothing in the store was altered had a sentence to parse.
	if w.JSON(map[string]any{"objects": n, "intact": true}) {
		return nil
	}
	fmt.Printf("  %d object(s) intact\n", n)
	fmt.Printf("  %severy object re-hashed to the id it is filed under%s\n", dim, reset)
	return nil
}

func short(oid string) string {
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}
