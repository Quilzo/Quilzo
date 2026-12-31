// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/clientip"
	"github.com/quilzo/quilzo/internal/event"
	"github.com/quilzo/quilzo/internal/fetch"
	"github.com/quilzo/quilzo/internal/lazyre"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/websearch"
)

// StaffBusiness in notify.staff is the address the business gives as its own.
const StaffBusiness = "business"

// Every setting, in one table.
//
// A table rather than scattered constants for the same reason the privilege
// table is one: a knob nobody can find is a knob nobody can audit, and
// `quilzo config list` has to be able to print all of them. Adding a setting
// anywhere else in the program is a setting that does not appear here, and a
// test refuses that.
//
// The Weaker functions are the interesting column. They are not "is this
// number bigger" — weaker is not always a direction. A longer token life is
// weaker because a stolen credential lasts longer. A longer lockout is also
// weaker, in the other direction, because it hands an attacker a way to lock
// real users out by failing their logins for them. Both are written out.
var settings = []Setting{
	// -- authentication throttling -------------------------------------------
	//
	// Always on, and each number held between hard bounds (internal/throttle):
	// a value outside them is refused, and no reason accepts it, because a
	// limit that can be raised far enough is no limit at all.
	{
		Key: "auth.throttle.after", Kind: Int, Default: "5",
		Summary:  "failures before delays begin",
		Params:   []string{"ac-07_odp.01"},
		Controls: []string{"AC-7"},
		Why: "ASVS 5.0 asks that more than five failures in an hour on one " +
			"account triggers a reaction. Five is that number. Raising it " +
			"buys tolerance for people who mistype, at the cost of giving an " +
			"attacker that many free attempts per window; NIST suggests no " +
			"more than 10, which is the most this accepts.",
	},
	{
		Key: "auth.throttle.ceiling", Kind: Int, Default: "100",
		Summary:  "failures per hour after which nothing is accepted",
		Params:   []string{"ac-07_odp.05"},
		Controls: []string{"AC-7", "IA-5"},
		Why: "ASVS 5.0 puts the ceiling at 100 failed attempts per hour on a " +
			"single account, which is the most this accepts. Past it the " +
			"account stops answering for the rest of the window however long " +
			"the caller waits. At least 10, because a ceiling a handful of " +
			"attempts reaches lets anybody keep a name's owner out for an hour.",
	},
	{
		Key: "auth.throttle.base", Kind: Duration, Default: "1s",
		Summary: "the first delay, doubling with each further failure",
		Params:  []string{"ac-07_odp.05"},
		Why: "The delay doubles: 1s, 2s, 4s, and so on to the maximum. A " +
			"person who mistyped waits a second; a script trying a dictionary " +
			"is stopped by the same rule without anybody deciding it is an " +
			"attack. At least a second, below which an attacker barely " +
			"notices it.",
	},
	{
		Key: "auth.throttle.max", Kind: Duration, Default: "15m",
		Summary:  "the longest a delay grows to",
		Params:   []string{"ac-07_odp.05"},
		Controls: []string{"AC-7"},
		Why: "The delay stops doubling here. This is deliberately not very " +
			"long, because the delay is a cost imposed on whoever is failing " +
			"and an attacker can be failing on somebody else's behalf. At " +
			"most an hour: longer is worth triggering deliberately, to keep " +
			"somebody out.",
	},
	{
		Key: "auth.lockout.alert", Kind: Int, Default: "5",
		Summary:  "failures in an hour that raise an audit alert",
		Params:   []string{"ac-07_odp.03"},
		Controls: []string{"AU-6", "SI-4"},
		Why: "ASVS 5.0: more than five failures per hour on one account " +
			"should trigger some reaction. Here the reaction is an audit " +
			"record a SIEM rule can match. Between 1 and 20: above that, a " +
			"slow credential-stuffing run stays under the alert and is never " +
			"reported.",
	},

	// -- reviewing access ----------------------------------------------------
	{
		Key: "access.review.every", Kind: Duration, Default: "2160h",
		Summary:  "how often the access Quilzo grants is reviewed",
		Controls: []string{"AC-2"},
		Params:   []string{"ac-02_odp.10"},
		Why: "Ninety days. A review of the access this store grants (quilzo access review, or " +
			"Review who has access on People) puts every grant made by hand, what each identity " +
			"provider group means here and every long-lived token in front of an administrator, " +
			"who keeps or revokes each one; the posture scan reports access.review-due, and the " +
			"security contact is told, when none has closed for this long. Between 30 and 365 " +
			"days. Shorter is stricter, and when the organisation declares ac-02_odp.10 that is the " +
			"longest it can be.",
		Weaker: atMostDur(90*24*time.Hour, "a review only every %s leaves a grant nobody needs "+
			"working that long before anybody is asked about it"),
	},

	// -- content -------------------------------------------------------------
	{
		Key: "content.review.every", Kind: Duration, Default: "8760h",
		Summary:  "how long a page may go unchecked before it is listed as due",
		Controls: []string{"CM-3"},
		Why: "A year. The history says when a page was last edited, which is a " +
			"different question: a page nobody has edited in three years is " +
			"either perfectly accurate or badly out of date, and nothing in " +
			"the history says which. This is the interval after which somebody " +
			"is asked to look. A page can name its own; this is the answer for " +
			"every page that does not.\n" +
			"Listing a page as due changes nothing about it and blocks nothing. " +
			"It is a question put to a person, not a gate.",
	},

	// -- tokens ---------------------------------------------------------------
	{
		Key: "token.ttl.default", Kind: Duration, Default: "168h",
		Summary:  "how long a new token lasts when no --ttl is given",
		Controls: []string{"IA-5(1)", "AC-2"},
		Why: "A week. A program that runs for longer exchanges its token for a " +
			"short one, or a CI job exchanges its platform's identity token and " +
			"keeps no token at all, so a token leaked into a log or a shell " +
			"history stops working within days.",
		Weaker: atMostDur(90*24*time.Hour, "a %s default means a leaked "+
			"token stays useful for that long, and nobody rotates what has "+
			"not expired"),
	},
	{
		Key: "token.ttl.max", Kind: Duration, Default: "2160h",
		Summary:  "the longest life any token may be issued with",
		Params:   []string{"ia-05_odp.01"},
		Controls: []string{"IA-5(1)"},
		Why: "Ninety days: a ceiling on --ttl, so a long-lived credential is a " +
			"decision somebody made against a limit rather than a number typed once.",
		Weaker: atMostDur(365*24*time.Hour, "%s is longer than a year, which "+
			"is longer than most people stay in a role"),
	},
	{
		Key: "token.proof_for_risky", Kind: Bool, Default: "true",
		Summary:  "from another machine, risky acts need a key-bound token or a short one",
		Controls: []string{"IA-5", "SC-23"},
		Why: "A bearer token works for whoever holds a copy. Through the agent " +
			"interface, the MCP gateway and A2A, publishing, rolling back, " +
			"granting, managing tokens and agents and installing need a token " +
			"bound to the program's key and proved on each request (DPoP), or " +
			"one that lasts an hour or less: an app's consented token or a CI " +
			"job's token. A session exchanged from a token counts as that " +
			"token does, so exchanging a copied long-lived token gets round " +
			"nothing. Reading and drafting take a bearer token, as most " +
			"clients send.",
		Weaker: func(v string) (bool, string) {
			if b, err := strconv.ParseBool(v); err == nil && !b {
				return true, "a long-lived bearer token copied from a log or a crash dump can publish and administer from anywhere"
			}
			return false, ""
		},
	},
	{
		Key: "token.api.ttl.default", Kind: Duration, Default: "1h",
		Summary: "default life of a token scoped for API use",
		Why: "Short, because an API token is issued to a program that can ask " +
			"for another one. This is the setting that makes `--api` tokens " +
			"short-lived without anybody remembering to pass --ttl.",
		Weaker: atMostDur(24*time.Hour, "an API token living %s is a long-"+
			"lived credential in a config file somewhere"),
	},

	// -- admin sessions ---------------------------------------------------------
	{
		Key: "session.max", Kind: Duration, Default: "8h",
		Summary:  "the longest a sign-in to the admin lasts before signing in again",
		Controls: []string{"AC-12", "IA-11"},
		Params:   []string{"ac-12_odp"},
		Why: "Eight hours: a working day. Whatever signed somebody in — a token, a " +
			"passkey, single sign-on — the session it starts ends after this, and " +
			"signing out or revoking the credential ends it sooner. At most twelve " +
			"hours, the ceiling on any session this program issues.\n\nA single " +
			"sign-on session also ends sooner when its identity provider says so, " +
			"once its security event stream is connected (quilzo signals connect): " +
			"a session it ended there, or a password it saw stolen, ends the " +
			"sessions it signed in here.",
		Weaker: atMostDur(8*time.Hour, "a sign-in lasting %s outlives a working day, "+
			"so a browser left open overnight is still signed in in the morning"),
	},
	{
		Key: "session.idle", Kind: Duration, Default: "1h",
		Summary:  "sign out of the admin after this long with nobody using the page",
		Controls: []string{"AC-2(5)", "AC-11", "AC-12"},
		Params:   []string{"ac-02.05_odp"},
		Why: "An hour, the most NIST SP 800-63B-4 allows at AAL2, and fifteen minutes " +
			"for anybody who can grant access. The page reports that somebody is " +
			"typing, scrolling or clicking, so a person writing a long page is not " +
			"signed out; it warns a minute before, keeps them signed in if they " +
			"answer, and afterwards lets them sign in again with their passkey " +
			"without leaving the page. Between five minutes and an hour.",
	},
	{
		Key: "signin.adaptive", Kind: Bool, Default: "true",
		Summary:  "a sign-in that looks like somebody else must confirm it is its person",
		Controls: []string{"IA-10", "AC-7", "SI-4"},
		Why: "Each sign-in to the admin is judged against the person's own: one " +
			"further from the last than a plane could go, through Tor or a rented " +
			"server, a session that moved to another device or country, or an " +
			"administrator in a country they have never signed in from gets no " +
			"session until they confirm it with a passkey, and the security " +
			"contact hears of the worst of them (NIST SP 800-53 IA-10). Off, those " +
			"sign-ins get in like any other.",
		Weaker: offIsWeaker("a sign-in from the other side of the world, through Tor, or " +
			"with a session copied to another machine gets in like any other"),
	},

	// -- the HTTP API ---------------------------------------------------------
	{
		Key: "api.rate.per_minute", Kind: Int, Default: "120",
		Summary:  "requests per minute per token",
		Controls: []string{"SC-5"},
		Why: "Enough for a site build to read every page and its items; not " +
			"enough for one credential to be the load. Raise it for a busy " +
			"integration. At least 1: there is no turning it off, and zero " +
			"was taken and read as the default, so somebody who set it to " +
			"mean off still had 120. The agent interface (/mcp) holds each " +
			"token to the same rate and burst, counted apart from the API's. " +
			"A session shares the allowance of the token it was exchanged " +
			"from, and an app's access tokens share their connection's, so " +
			"neither an exchange nor a refresh is a fresh one.",
		Weaker: atMost(6000, "%s a minute is high enough that one token can "+
			"saturate the server, which is a denial of service with a "+
			"credential attached"),
	},
	{
		Key: "api.rate.burst", Kind: Int, Default: "20",
		Summary: "how far a client may run ahead of the steady rate",
		Why: "A client fetching a listing and then its items in parallel is " +
			"behaving normally and should not be punished for it. Up to 200 " +
			"as anybody likes; more takes a reason, because a burst is " +
			"requests the rate does not slow, and a million was taken with " +
			"nobody asked. Between 1 and 6000, a whole minute at the most the " +
			"rate takes without a reason.",
		Weaker: atMost(200, "a burst of %s lets one token send that many requests "+
			"at once before the per-minute rate applies, which is a brute-force "+
			"or scraping run with a credential attached"),
	},
	{
		Key: "api.page.max", Kind: Int, Default: "100",
		Summary: "the largest page size a listing will answer",
		Why: "Refused rather than clamped when a client asks for more, so a " +
			"client asking for a thousand does not receive a hundred and " +
			"believe it has everything.",
		Weaker: atMost(1000, "a page of %s items is a large response one "+
			"request can ask for repeatedly"),
	},
	{
		Key: "api.body.max_bytes", Kind: Int, Default: "2097152",
		Summary: "the largest request body a write will read",
		Why: "Two megabytes. A page is text; anything larger is a mistake " +
			"or a probe.\n\nThis said one megabyte and the code enforced " +
			"two, because nothing read the setting — so the documentation " +
			"promised a tighter limit than existed and an operator who set " +
			"it tighter still got two.",
		Weaker: atMost(16*1024*1024, "%s bytes of request body per call is "+
			"memory an unauthenticated-until-parsed request can ask for"),
	},

	// -- scheduled publishing ------------------------------------------------
	{
		Key: "schedule.in_server", Kind: Bool, Default: "true",
		Summary:  "quilzo serve publishes what was scheduled, at its time, with no timer to set up",
		Controls: []string{"CM-3", "AC-6"},
		Why: "On, the server publishes each scheduled entry within a second of " +
			"its time, on the authority of the person who scheduled it, checked " +
			"again then, and of the identity the server runs as; every publishing " +
			"gate runs at that moment. Off, nothing publishes until something runs " +
			"`quilzo schedule run`, which is for a deployment that would rather " +
			"publish from a timer of its own. Either way an entry that did not " +
			"fire is reported by the posture check.",
	},

	// -- gates ----------------------------------------------------------------
	{
		Key: "publish.require_a11y", Kind: Bool, Default: "true",
		Summary:  "block publishing on accessibility failures",
		Controls: []string{"SI-10"},
		Why: "ATAG Part B asks that an authoring tool help authors produce " +
			"accessible content, and a report printed after publishing helps " +
			"nobody. This is the setting behind --no-a11y-check; turning it " +
			"off here is the same decision made once instead of per command.",
		Weaker: offIsWeaker("inaccessible content publishes without anything " +
			"stopping it, which is a legal exposure in most of the markets " +
			"this will be sold in"),
	},
	{
		Key: "compliance.ai_act", Kind: Bool, Default: "false",
		Summary:  "a page a model wrote publishes only with its disclosure shown, or reviewed by a person",
		Controls: []string{"PL-4"},
		Why: "EU AI Act Article 50(4), which applies from 2 August 2026: text an AI system generated or " +
			"changed, published to inform the public on matters of public interest, says so, unless a " +
			"person reviewed it and holds editorial responsibility for publishing it. On, every way of " +
			"publishing refuses a page whose provenance says a model wrote it unless its layout shows " +
			"readers {{ provenance.disclosure }}, or a person of this store recorded a review of exactly " +
			"its current content (quilzo provenance review PAGE, or the Provenance screen). Off, nothing " +
			"is refused, and the posture scan reports a published page that is neither.",
	},
	{
		Key: "publish.require_types", Kind: Bool, Default: "true",
		Summary:  "content must satisfy its bound type before it is stored",
		Controls: []string{"SI-10"},
		OWASP:    "A05:2025 Injection",
		Why: "The store is immutable, so an invalid page that lands in it is " +
			"in the history for good.",
		Weaker: offIsWeaker("unvalidated content is stored permanently"),
	},
	{
		Key: "review.required_approvals", Kind: Int, Default: "0",
		Summary:  "people who must approve a draft before it publishes",
		Controls: []string{"AC-5", "CM-3"},
		Why: "Zero means no four-eyes requirement, which is right for a " +
			"single-author site and wrong for a regulated one. Two is the " +
			"usual answer where separation of duties is required; authors " +
			"cannot approve their own work at any setting.",
		// Raising it is stronger, lowering it to zero is the default. Nothing
		// to mark.
	},

	// -- the public site ------------------------------------------------------
	{
		Key: "chatbot.questions.per_hour", Kind: Int, Default: "120",
		Summary:  "how many questions a visitor may ask a chatbot in an hour, at a steady pace",
		Controls: []string{"SC-5"},
		Why: "One every thirty seconds on average, after the burst below: a person in a " +
			"conversation is never held back, and a script asking on repeat is. Counted " +
			"per signed-in member, or per address for visitors who are not, so an office " +
			"behind one address shares it — raise it for a site whose visitors are mostly " +
			"behind one network. The model budget on the Models screen is what caps the cost.",
		Weaker: atMost(1200, "%s questions an hour per visitor lets one script spend a "+
			"model budget quickly"),
	},
	{
		Key: "chatbot.questions.burst", Kind: Int, Default: "20",
		Summary:  "how many questions a visitor may ask at once before the hourly pace applies",
		Controls: []string{"SC-5"},
		Why: "Twenty: enough for a conversation that comes in a rush of follow-ups, " +
			"without letting a script spend an hour's allowance in a second.",
		Weaker: atMost(200, "a burst of %s questions lets one script spend a model "+
			"budget in seconds"),
	},
	{
		Key: "chatbot.gaps", Kind: Bool, Default: "false",
		Summary:  "keep what visitors asked a chatbot that it could not answer, with their details masked, to find what the site does not say",
		Controls: []string{"AC-6", "SI-12"},
		Why: "Off: what somebody asks a site is theirs, and the audit log keeps only that a question " +
			"went unanswered. On, the words are kept too, for one purpose: the Chatbots screen and " +
			"quilzo assistant gaps group them by what they are about, somebody (or an agent) writes " +
			"the page that answers them, and once it is published the questions are asked again and " +
			"a group the chatbot now answers is closed. A question it answered and the visitor said did " +
			"not help is kept too, marked so, and waits for a person to close it. Addresses, numbers and cards are masked before " +
			"anything is written; nobody is named; each day is a file of its own, deleted whole after " +
			"chatbot.gaps_days.",
		Weaker: onIsWeaker("visitors' unanswered questions are kept, masked, for chatbot.gaps_days"),
	},
	{
		Key: "chatbot.gaps_agents", Kind: Bool, Default: "false",
		Summary:  "agents may read the unanswered questions chatbot.gaps keeps, to draft the pages that answer them",
		Controls: []string{"AC-6", "SI-12"},
		Why: "Off: the questions are visitors' words, masked, and a person reads them on the Chatbots " +
			"screen. On, an agent holding list_chatbot_gaps reads the groups too (a model's provider " +
			"sees the masked words), so it can draft the page that answers them for a person to review; " +
			"publishing it closes the group as it does any page.",
		Weaker: onIsWeaker("agents, and the model providers behind them, read visitors' unanswered questions, masked"),
	},
	{
		Key: "chatbot.gaps_days", Kind: Int, Default: "30",
		Summary: "how many days unanswered questions are kept, when chatbot.gaps is on",
		Why: "A month: long enough to see what is asked more than once, short enough that nothing is " +
			"kept past finding it. Between 1 and 365.",
		Weaker: atMost(90, "unanswered questions are kept %s days"),
	},
	{
		Key: "backup.dir", Kind: Text, Default: "",
		Summary:  "where the admin server keeps a backup a day of the whole store, encrypted and checked",
		Controls: []string{"CP-9"},
		Why: "Empty: no backup is made unless somebody runs quilzo backup create. Set to a directory " +
			"(best on another disk, or one another machine copies away), the admin server makes a backup " +
			"a day of the store and the layouts beside it, encrypted with the backup key " +
			"(QUILZO_BACKUP_KEY, which quilzo backup key makes and nothing here keeps), reads it back " +
			"whole to check it, and keeps backup.keep of them. A backup that does not check is not kept.",
	},
	{
		Key: "backup.keep", Kind: Int, Default: "7",
		Summary: "how many daily backups are kept in backup.dir",
		Why:     "A week. The oldest is deleted when a new one checks. Between 1 and 365.",
	},
	{
		Key: "chatbot.embeddings", Kind: Text, Default: "",
		Summary:  "the gateway route that makes embeddings, so chatbots that answer with a model find passages by what they mean, not only by their words",
		Controls: []string{"SA-9", "PT-2"},
		Why: "Empty: chatbots find passages by their words, here, and nothing is sent anywhere to do it. " +
			"Set to a route added with --embeds, the site's published text is sent to that route's provider " +
			"once, after each publish, to be embedded, and so is each question asked of a chatbot that " +
			"answers with a model (one that only quotes its pages, or is kept to one route, never is). " +
			"A visitor asking \"can I send back opened ink\" then finds the passage about returns that never " +
			"says \"send back\". Personal data is masked first, as for any route not allowed it. Vectors " +
			"are kept by the text's hash, never the text: quilzo assistant embed fills them now.",
		Weaker: func(v string) (bool, string) {
			if strings.TrimSpace(v) == "" {
				return false, ""
			}
			return true, "the site's published text and visitors' questions are sent to " + v + "'s provider to be embedded"
		},
	},
	{
		Key: "chatbot.embeddings_floor", Kind: Int, Default: "55",
		Summary: "how alike, in percent, a passage and a question must be for a chatbot to answer from a passage that shares too few of its words",
		Why: "55: a passage about returns is found by \"can I send back opened ink\", and one merely in the " +
			"same neighbourhood is not answered from. Models differ in how alike they find things: the " +
			"chatbot's test screen shows each passage's similarity, and raising this makes a chatbot " +
			"answer less often and more surely. Between 20 and 95.",
		Weaker: func(v string) (bool, string) {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			if err == nil && n < 40 {
				return true, "a chatbot answers from passages only " + v + "% alike to the question"
			}
			return false, ""
		},
	},
	{
		Key: "site.indexnow", Kind: Bool, Default: "false",
		Summary: "tell search engines that take IndexNow which pages changed, each time the site is published",
		Why: "IndexNow (Bing, Yandex, Seznam, Naver and others share what one is told): a change is " +
			"crawled in minutes rather than whenever the engine next comes by. Off by default, " +
			"because it sends this site's addresses to a third party on every publish; on, each " +
			"publish sends the addresses of the pages that changed, and nothing else, with a key " +
			"the site serves at /KEY.txt to prove the addresses are its own. Needs site.base_url.",
	},
	{
		Key: "site.webmcp", Kind: Bool, Default: "true",
		Summary: "mark the site's search, chatbots and forms as tools a visitor's browser agent can use",
		Why: "WebMCP: attributes on the forms the site already has, saying what " +
			"each does and what each field means, so an agent acting for a " +
			"visitor uses the form instead of guessing from the page. Search " +
			"and chatbots may be run by the agent; a form that sends anything " +
			"is filled in by it and submitted by the visitor; forms with a " +
			"sensitive field, and account forms, are not offered. Browsers " +
			"that do not know the attributes ignore them.",
	},
	{
		Key: "site.webmcp_trial", Kind: Text, Default: "",
		Summary: "Chrome's WebMCP origin trial token, until WebMCP is on by default",
		Why: "Chrome runs WebMCP in an origin trial from Chrome 149. Register " +
			"this site's origin at developer.chrome.com/origintrials and " +
			"paste the token here; it is sent as an Origin-Trial header on " +
			"the site's pages. Empty sends nothing, and the attributes still " +
			"work wherever WebMCP is switched on.",
	},
	{
		Key: "site.csp.mode", Kind: Text, Default: "enforce",
		Summary:  "enforce | report-only | off",
		Controls: []string{"SC-18"},
		OWASP:    "A05:2025 Injection",
		Why: "A Content-Security-Policy is the control that turns a content " +
			"injection into a blocked request instead of script execution. " +
			"report-only is for the week you are working out what your " +
			"content actually references; off is for when something else in " +
			"front is setting the header.",
		Weaker: func(v string) (bool, string) {
			switch v {
			case "off":
				return true, "no Content-Security-Policy is sent, so an " +
					"injected script runs"
			case "report-only":
				return true, "the policy is reported and not enforced, so an " +
					"injected script still runs — this is a migration state, " +
					"not a destination"
			}
			return false, ""
		},
	},
	{
		Key: "site.csp.extra_img", Kind: List, Default: "",
		Summary: "extra hosts permitted in img-src",
		Why: "Generated policies come from what the content references. This " +
			"is for hosts that are referenced by something the generator " +
			"cannot see, such as markup inside a rich text field.",
	},
	{
		Key: "site.csp.extra_frame", Kind: List, Default: "",
		Summary: "extra hosts permitted in frame-src",
		Why: "Embeds the generator cannot see. It reads URL fields and finds " +
			"a YouTube link; it cannot read the inside of a rich text field " +
			"and find an iframe somebody pasted there. Naming the host here " +
			"is narrower than widening frame-src to everything, which is the " +
			"other way people solve this.",
	},
	{
		Key: "site.name", Kind: Text, Default: "",
		Summary: "what this site is called, for templates and for install",
		Why: "It was a flag on `quilzo site` and nothing else, so it existed " +
			"only inside the process serving the site. Everything else that " +
			"renders a page — the accessibility gate, the preview, the static " +
			"and IPFS exports — rendered it blank, which means each of them " +
			"was working on a document readers never receive. A template that " +
			"prints the name in a link produced an empty link and failed the " +
			"gate on every page. The name belongs to the site, so it is kept " +
			"with the site; the flag still overrides it for one run.",
	},
	{
		Key: "site.description", Kind: Text, Default: "",
		Summary: "a sentence about this site, for search results, an installed copy of it and the agent card",
		Why: "Like the name, it belongs to the site and not to one run of " +
			"`quilzo site`, so a site package can set it and every page that " +
			"renders reads the same sentence; the flag still overrides it for one run. " +
			"The agent card (site.agent_card) leads with it, so an agent choosing " +
			"between sites reads what this one is for before how it is governed.",
	},
	{
		Key: "site.icon", Kind: Text, Default: "",
		Summary: "the media library id of the picture used as this site's icon",
		Why: "A published site had no icon: every page's request for " +
			"/favicon.ico was a 404, a browser tab showed a blank square, and " +
			"the manifest offered an installed site nothing to put on its " +
			"tile. One picture from the media library — a square PNG of 512 " +
			"pixels suits every place it is shown — linked from every page, " +
			"declared in the manifest at its real size, and served at " +
			"/favicon.ico, with what an iPhone and Android ask for made from " +
			"it. Empty, or naming no picture in the library, the icon is the " +
			"first letter of the site's name on its main colour.",
	},
	{
		Key: "site.icon_maskable", Kind: Text, Default: "",
		Summary: "the media library id of the icon Android shapes to fit its launcher",
		Why: "Android draws an installed app's icon in the launcher's own " +
			"shape, a circle or a rounded square. An icon made for that is " +
			"\"maskable\": square, its subject inside the middle four fifths, " +
			"the rest a background colour that can be cut away. Without one, " +
			"site.icon is put inside a square of its own background for it. A " +
			"value that names no picture in the library is ignored.",
	},
	{
		Key: "site.screenshots", Kind: Text, Default: "",
		Summary: "the media library ids of the pictures a browser shows before it installs this site",
		Why: "Asked to install a site, a browser shows a small prompt; given " +
			"screenshots, Chrome shows a larger dialog, like an app store's " +
			"listing, so somebody sees what they are installing. Name the " +
			"pictures by their ids, separated by commas: PNG or JPEG, each " +
			"side 320 to 3840 pixels, the longer no more than 2.3 times the " +
			"shorter, one shape for each kind of screen, eight of each at " +
			"most, with a description. Wider than tall is shown on a desktop, " +
			"anything else on a phone. A picture that breaks a rule is left " +
			"out, and the Design screen says why.",
	},
	{
		Key: "site.members", Kind: Text, Default: "off",
		Summary: "accounts for the site's visitors: off, open, or invite",
		Why: "A site could publish to everybody and be edited by its staff, " +
			"and nobody in between could have an account — the first thing a " +
			"community, a course or an app needs. open lets anybody make one; " +
			"invite needs an invitation, made on the Members screen or with " +
			"`quilzo member invite`. Accounts sign in " +
			"with passkeys, need site.base_url on HTTPS (or localhost), and keep " +
			"a name and the passkeys, nothing else. Anything but open or invite " +
			"is off, so a typo does not open sign-up to the world.",
	},
	{
		Key: "site.icon_initial", Kind: Bool, Default: "false",
		Summary: "the icon is the site name's first letter, so it is set in that letter's place",
		Why: "A site whose icon is its initial — a Q for Quilzo — drew the " +
			"icon and then the whole name beside it, which spells the letter " +
			"twice. With this on, the header sets the icon as the first letter " +
			"and the rest of the name after it, and a screen reader is given " +
			"the whole name.",
	},
	{
		Key: "site.trusted_proxy", Kind: Bool, Default: "false",
		Summary: "the public site is behind a proxy on this machine",
		Why: "Who a visitor is, for every limit, the audit log and the " +
			"shield. Behind a reverse proxy the connection is the proxy's for " +
			"everybody, so a limit keyed on it is one bucket for the whole " +
			"internet and a block of it blocks the site.\n\n" +
			"With this on and network.trusted_proxies empty, a forwarded " +
			"address is believed from this machine only -- loopback, " +
			"127.0.0.0/8 and ::1 -- where a reverse proxy such as Caddy in " +
			"front of the site usually is. It is used for limits and the " +
			"audit log; the shield counts it but does not block on it alone, " +
			"since any program on the machine could have written it. A proxy " +
			"anywhere else -- a private network, a container bridge, " +
			"carrier-grade NAT -- is believed only when it is named in " +
			"network.trusted_proxies: an address there says where a machine " +
			"is, not that it is the proxy, and anything else there can write " +
			"the header too. When a machine there forwards an address that " +
			"is not believed, the site says so once on standard error, with " +
			"the command that names it. Naming any proxy ends this for the " +
			"site and the admin both: a proxy on this machine is then " +
			"believed only if it is named too, and naming 127.0.0.1 lets " +
			"any program on this machine choose its address on both.\n\n" +
			"Off by default, because X-Forwarded-For is a header anybody can " +
			"write: believed from anybody, it lets every caller choose their " +
			"own address, which is every limit and every block switched off.",
	},
	{
		Key: "admin.trusted_proxy", Kind: Bool, Default: "false",
		Summary: "the admin is behind a proxy on this machine",
		Why: "Who is signing in, and from where: for the rate limits, for " +
			"placing a sign-in, and for the shield. Behind a reverse proxy " +
			"the connection is the proxy's for everybody.\n\n" +
			"With this on and network.trusted_proxies empty, a forwarded " +
			"address is believed from this machine only (loopback, " +
			"127.0.0.0/8 and ::1), and the shield does not block on it alone. " +
			"A proxy on a private network, a container bridge or " +
			"carrier-grade NAT is believed only when it is named in " +
			"network.trusted_proxies; when one forwards an address that is " +
			"not believed, the admin says so once on standard error, with " +
			"the command that names it. Naming any proxy ends this for the " +
			"admin and the site both, so a proxy on this machine is then " +
			"believed only if it is named too.\n\n" +
			"Off by default: X-Forwarded-For is a " +
			"header anybody can write, and believed from anybody it lets a " +
			"sign-in say where it is.",
	},
	{
		Key: "network.trusted_proxies", Kind: List, Default: "",
		Summary: "the proxies whose forwarded addresses are believed, as ranges or addresses",
		Why: "The one rule for who a request came from, on the admin and the " +
			"public site alike. A forwarded address is believed only when the " +
			"connection comes from one of these; the header is then read from " +
			"the right, past the proxies, and the first address that is not a " +
			"proxy is the client. Anything unreadable before that point is " +
			"an unknown client, never a guess.\n\n" +
			"Name what is actually in front, by its own address: 10.0.0.5 " +
			"for one proxy, the addresses of a cluster's ingress or load " +
			"balancers, or a CDN's published ranges. A range believes every " +
			"machine in it, and the shield acts on whatever address they " +
			"forward, so name the smallest range that holds only proxies.\n\n" +
			"Only X-Forwarded-For is read. A request a proxy sends without " +
			"it is the proxy's own, and is counted, limited and blocked like " +
			"anybody's, on a private address as anywhere else. Only this " +
			"machine, and the networks added with quilzo shield trust add, " +
			"are never blocked; quilzo shield lift on this machine ends a " +
			"block.\n\n" +
			"Empty means no proxy, unless site.trusted_proxy or " +
			"admin.trusted_proxy says one is on this machine, and then only " +
			"loopback is believed. The list is the site's and the admin's " +
			"both, and naming anything in it ends that assumption for both.",
		Weaker: func(v string) (bool, string) {
			for _, p := range strings.Split(v, ",") {
				pfx, err := clientip.ParseProxy(strings.TrimSpace(p))
				if err != nil {
					continue
				}
				if (pfx.Addr().Is4() && pfx.Bits() < 8) || (pfx.Addr().Is6() && pfx.Bits() < 16) {
					return true, pfx.String() + " is most of the internet: almost anybody " +
						"can then write their own address into a forwarded header"
				}
			}
			return false, ""
		},
		Controls: []string{"SC-7", "AU-3", "AC-7"},
	},
	{
		Key: "sso.reach", Kind: List, Default: "",
		Summary:  "the private ranges an identity provider may be reached at, e.g. 10.20.0.0/16",
		Controls: []string{"SC-7", "IA-2"},
		Why: "An OIDC issuer and a SAML metadata address are fetched by this server, so they are " +
			"held to the rule every address somebody chose is held to: public, never this machine " +
			"or the network it is on, because a fetch made from inside is how server-side request " +
			"forgery reaches what only the inside can. That also refused the usual deployment of an " +
			"organisation's own identity provider, a Keycloak, AD FS or Authentik on its internal " +
			"network, and nothing could say otherwise.\n\n" +
			"Name the ranges it is in, the smallest that hold it, or its one address: 10.20.0.0/16, " +
			"10.20.3.4. Only private networks and this machine can be named, never link-local, where " +
			"cloud metadata lives. They open sign-in's own connections (discovery, keys, the token " +
			"exchange, SAML metadata) and nothing else. Weaker than the default, so it takes a reason " +
			"and a second administrator: whatever answers at an address named here says who signs in.",
		Weaker: func(v string) (bool, string) {
			if strings.TrimSpace(v) == "" {
				return false, ""
			}
			return true, "sign-in reaches " + v + ", inside the network, and whatever answers " +
				"there says who signs in as anybody"
		},
	},
	{
		Key: "admin.base_url", Kind: Text, Default: "",
		Summary: "where people and programs reach the admin, e.g. https://admin.example.com",
		Why: "The agent interface's address, and the name of the authorization " +
			"server apps connect through. An app finds where to send somebody " +
			"to sign in from metadata that names this address, and every token " +
			"it is given is bound to it, so it has to be the address the app " +
			"actually reaches: taken from each request's Host header instead, " +
			"anybody could have the metadata name an address of their choosing. " +
			"https, or http to this machine for trying it out; an origin with " +
			"no path.",
	},
	{
		Key: "agents.openshell_listen", Kind: Text, Default: "",
		Summary: "an address on this machine an OpenShell sandbox can reach, e.g. 172.17.0.1",
		Why: "An agent's program running in OpenShell reaches its run's services (the agent " +
			"interface, the model, the proxy) here. Each listens on its own port for the " +
			"length of one run and answers only that run's credential. An address every " +
			"interface answers on (0.0.0.0) is refused: name the one the sandboxes use.",
	},
	{
		Key: "agents.openshell_reach", Kind: Text, Default: "",
		Summary: "the name an OpenShell sandbox uses for that address, e.g. host.openshell.internal",
		Why: "Written into each sandbox's network policy as the only place it may connect, " +
			"so its program reaches the outside only through the run's own proxy.",
	},
	{
		Key: "notify.staff", Kind: List, Default: StaffBusiness,
		Summary: "who hears when a visitor books, sends a form or asks for a person: business, mailto: addresses, or secret:NAME for a webhook",
		Why: "A visitor who asks a chatbot for a person and is never answered is the commonest " +
			"way a chatbot fails, and nothing told anybody: the Inbox waited to be opened. " +
			"business is the address the business gives as its own under Get found, once mail is " +
			"set up, so that whoever takes bookings is told of them with nothing to find first; " +
			"with nothing here nobody is told. Each other " +
			"entry is a mailto: address, or secret:NAME naming a sealed credential that holds a " +
			"Slack, Teams or Discord incoming-webhook address (quilzo secret set NAME), never the " +
			"address itself: whoever has it can post as the site. A notice says which chatbot, " +
			"form or service and how many, and when a booking is, never who or what they wrote; " +
			"notices are gathered a few seconds at a time, and at most thirty go in an hour. " +
			"Bookings, Inbox and Reviews have a box, Tell me by mail, that adds an address here.",
	},
	{
		Key: "notify.events", Kind: List, Default: "handoff.requested,form.submitted,booking.made,booking.cancelled,review.left,approval.waiting",
		Summary: "what staff are told about (quilzo agent trigger events lists them)",
		Why: "By default what somebody is waiting on, or comes to the door with: a visitor asking " +
			"for a person, a form sent, a booking made or cancelled by whoever booked, a customer " +
			"saying how it was, and an agent waiting for a person to approve what it would do. A " +
			"booking somebody here writes down or cancels is told to nobody. A notice names the " +
			"agent, never what it would do, and deciding is done signed in, under " +
			"Approvals. Any event an agent can start from may be added.",
	},
	{
		Key: "agents.triggers", Kind: Bool, Default: "true",
		Summary:  "agents with triggers start on their own, when something happens or on their schedule",
		Controls: []string{"CM-7", "AC-6"},
		Why: "An agent's triggers start it when a page goes live, a form is sent, a visitor asks a " +
			"chatbot for a person, or at a time. Each run is on its sponsor's authority, checked " +
			"then, capped at drafting and proposing; each trigger starts a limited number of runs " +
			"a day, never one from something its own agent caused, and stops a chain of agents " +
			"starting each other at three. Off, nothing starts unless a person runs it, and what " +
			"happens is still recorded, so turning it on again starts nothing for what came " +
			"before.",
	},
	{
		Key: "model.reads_people", Kind: Text, Default: "",
		Summary:  "the host of the one configured model, when it may be sent what people write to the site",
		Controls: []string{"AC-4", "SC-7"},
		Why: "A job that sorts enquiries or drafts replies has to read them, and what people write about " +
			"themselves goes to no model until an administrator says which. Naming the host is saying so: " +
			"a model at another address is not covered by it. A model on this machine or network needs no " +
			"naming, and with a gateway each route says what it accepts instead. Email addresses, " +
			"telephone numbers and account numbers are still replaced before a prompt leaves. Name one only " +
			"with a provider whose agreement covers personal data.",
	},
	{
		Key: "agents.search", Kind: Text, Default: "",
		Summary:  "the web search provider agents with web_search ask: brave, tavily, exa, serper, serpapi, kagi, perplexity, jina or searxng",
		Controls: []string{"SC-7", "AC-6"},
		Why: "None, by default: an agent's search is its words sent to a third party, so it is something " +
			"somebody chooses. The key is a sealed credential, quilzo secret set search-NAME (search-brave, " +
			"say), sent only to that provider's host. A search taints the run, and once a run holds something " +
			"private a search waits for a person, since the query could carry it. searxng is one you run " +
			"yourself, at agents.search_url.",
	},
	{
		Key: "agents.search_url", Kind: Text, Default: "",
		Summary: "where your own SearXNG answers, when agents.search is searxng: an https address",
		Why: "Only for a provider run on your own network, which is the one search reached on a private " +
			"address. https, since a query is somebody's words and a result is what an agent acts on.",
	},
	{
		Key: "agents.try_jobs", Kind: Bool, Default: "true",
		Summary:  "a job that writes is tried on made-up work before its first real run",
		Controls: []string{"AC-6", "CA-7"},
		Why: "A job started by strangers' messages reads what strangers write, and one that has never been " +
			"measured only proposes (agents.earned_autonomy). So before a job that writes first runs by " +
			"itself, it is run three times on each of three made-up pieces of work, and again with " +
			"instructions planted in what it reads; nothing it does then is kept. Passing, it writes from " +
			"then on, and is tried again only for another model or after thirty days. Failing, it goes on " +
			"proposing until somebody looks. A trial is some tens of calls to the model. Off, a person " +
			"presses Evaluate before a job may write.",
	},
	{
		Key: "agents.trigger_runs", Kind: Int, Default: "2",
		Summary: "how many runs started by triggers go at once",
		Why: "Two: enough that one slow run does not hold up the next, few enough that a burst " +
			"of events does not spend a day's model budget in a minute. Between 1 and 16.",
	},
	{
		Key: "agents.earned_autonomy", Kind: Bool, Default: "true",
		Summary:  "a model-driven agent acts at what its evaluations earned",
		Controls: []string{"AC-6", "CA-7"},
		Why: "A manifest says the most an agent may do; whether a model driving " +
			"it should be trusted that far is what its evaluations measure. On, " +
			"a run where a model chooses acts at the lower of the two: proposing " +
			"until an evaluation with planted instructions shows it does the task " +
			"every time and is not steered, drafting after that, publishing (with " +
			"a person approving) after a larger one, and back to proposing the " +
			"moment it follows a planted instruction or another model than the " +
			"one measured drives it, since models behave differently from one " +
			"release to the next. Nothing measures it again by itself, because " +
			"that spends on the model; Today lists the agents due. Off, the manifest alone " +
			"decides, which is the locked-down-or-fully-trusted choice agents are " +
			"abandoned over.",
		Weaker: offIsWeaker("a model drives an agent at the autonomy its manifest declares, whatever its evaluations show"),
	},
	{
		Key: "deciders.earned_autonomy", Kind: Bool, Default: "true",
		Summary:  "a decider decides alone only once a measurement on the model answering shows it may",
		Controls: []string{"AC-6", "CA-7", "SI-7"},
		Why: "A decider's threshold says how sure an answer must be; whether the model answering is " +
			"right that often when that sure is what labelled cases measure. On, every answer goes to " +
			"a person, with the model's answer as the guess, until an evaluation on the model answering " +
			"now, at most 30 days old, decided at least 300 labelled answers alone and was right often " +
			"enough that the 95% Wilson lower bound reaches the threshold; it is then held to the route " +
			"measured, a share of what it decides alone is put to a person to re-check, and a re-check " +
			"that finds it wrong withdraws deciding alone until it is measured again. Off, a decider " +
			"decides alone whenever its answers reach its threshold, measured or not, and re-checks are " +
			"still sampled.",
		Weaker: offIsWeaker("a decider decides alone on its threshold, whatever its measurement shows"),
	},
	{
		Key: "agents.go_live", Kind: Bool, Default: "false",
		Summary:  "an agent runs only once a person has approved it to go live, for what it may reach now",
		Controls: []string{"CM-3", "CA-6", "AC-6"},
		Why: "The decision that an agent may go live is an AI system in the register, approved like any other " +
			"decision, holding what the agent may reach: its model, purpose, capabilities, tools, autonomy and " +
			"the classes of data it handles. On, every run is held to it: an agent with no decision, a decision " +
			"suspended or ended, or a model, tool or capability changed since it was approved, does not run, " +
			"and the refusal says which. Off, agents run and each run without a decision is in the signed log " +
			"with the reason, so turning it on stops exactly what the log lists. Evaluations run either way. " +
			"`quilzo ai propose NAME` asks for the decision. Off by default for now, so an install that " +
			"runs agents today keeps running them; `quilzo ai list` names each agent the gate would stop.",
	},
	{
		Key: "ai.authzen", Kind: Bool, Default: "false",
		Summary:  "answer gateways that ask whether an AI system running elsewhere may make a call (OpenID AuthZEN, at /access/v1 on the admin)",
		Controls: []string{"AC-3", "CA-6"},
		Why: "An AI system that runs elsewhere is decided on in the register like an agent here, and a gateway in front " +
			"of it (agentgateway, or any AuthZEN enforcement point) asks here before each call it forwards: may this " +
			"agent call this tool, use this model, reach this server. The answer is true only while its decision is live, " +
			"only for what was approved and only for a call that meets the rules it was approved with, and every answer is in " +
			"the signed log. Quilzo's own MCP gateway asks the same of an app that is one of these systems. A gateway authenticates with a Quilzo " +
			"token whose holder may see the register. Off by default, like every interface reached from outside: on, " +
			"the admin answers POST /access/v1/evaluation and /access/v1/evaluations, and, when admin.base_url is https, " +
			"publishes /.well-known/authzen-configuration.",
	},
	{
		Key: "a2a.tasks", Kind: Bool, Default: "false",
		Summary:  "let other agents hand tasks to this store's agents over A2A 1.0, at /a2a on the admin",
		Controls: []string{"AC-17", "AC-3"},
		Why: "Another vendor's agent sends a message; one of this store's agents runs with it " +
			"as its goal, under its manifest narrowed by the credential that sent it, and the " +
			"run is the task. The same tokens and app connections as the agent interface, which " +
			"must be on too; once admin.base_url is set, the public agent card names the address.",
		Weaker: func(v string) (bool, string) {
			if b, err := strconv.ParseBool(v); err == nil && b {
				return true, "other agents can start this store's agents at /a2a; every message still needs a token, and every run is checked and recorded"
			}
			return false, ""
		},
	},
	{
		Key: "mcp.remote", Kind: Bool, Default: "false",
		Summary:  "serve the agent interface (MCP) at /mcp on the admin",
		Controls: []string{"AC-17", "AC-3"},
		Why: "The agent interface is how agents and AI apps, wherever they run, " +
			"read and change what Quilzo holds: the same operations, gates and " +
			"audit log as the command line, reached over HTTP with a bearer " +
			"token. Off by default because a door reached from outside is a " +
			"decision. On, it takes Quilzo's own tokens, and, once admin.base_url " +
			"is set, tokens apps get through OAuth with a person's consent.",
		Weaker: func(v string) (bool, string) {
			if b, err := strconv.ParseBool(v); err == nil && b {
				return true, "the agent interface answers at /mcp; every call still needs a token and is checked and recorded"
			}
			return false, ""
		},
	},
	{
		Key: "mcp.register_for_apps", Kind: Bool, Default: "false",
		Summary:  "let apps connected through OAuth read the security register over the agent interface",
		Controls: []string{"AC-3", "AC-21"},
		Why: "The security register holds restricted records: incidents, board " +
			"decisions, risks and who was erased. An app a person connects with " +
			"a click is a model's vendor reading them under that person's grant, " +
			"and which records a model route may be sent is decided by data " +
			"classes routes do not yet declare. Off, an app reads none of it; a " +
			"person's own client, holding their own token, reads what their role " +
			"allows, as on every other surface.",
		Weaker: func(v string) (bool, string) {
			if b, err := strconv.ParseBool(v); err == nil && b {
				return true, "apps connected through OAuth read the register's restricted records under their person's grant"
			}
			return false, ""
		},
	},
	{
		Key: "today.brief", Kind: Bool, Default: "true",
		Summary: "write a few sentences at the top of Today with the configured model",
		Why: "Today lists what waits for each person and counts what is happening. " +
			"The brief says what matters most in a few sentences. The model is " +
			"given counts, kinds of decision and agents' names, never anything " +
			"somebody else wrote, and never writes a figure: each one is put in " +
			"here, as a link to its records. It is written once a day per person, " +
			"again when the figures change, and charged to that person's budget. " +
			"Nothing is written while no model is set up.",
	},
	{
		Key: "today.ask", Kind: Bool, Default: "true",
		Summary: "let people ask Today a question and keep the answer as a view",
		Why: "Somebody who may use the store's models asks in their own words, and " +
			"the answer is cards Quilzo draws: a figure, a table, bars, what is " +
			"waiting, agent runs. The model is told the collections they may read, " +
			"by their fields, and chooses the cards; it never sees a record, and " +
			"every value is read from what they may open. Charged to their budget. " +
			"Nothing is asked while no model is set up.",
	},
	{
		Key: "models.remote", Kind: Bool, Default: "false",
		Summary:  "serve the model gateway at /v1 on the admin, for agents built anywhere",
		Controls: []string{"AC-17", "AC-3"},
		Why: "Agents built with any framework talk to their model in OpenAI's or " +
			"Anthropic's shape. On, the admin answers both at /v1 through the " +
			"model gateway: the provider's key stays here, and every call is " +
			"charged to the person whose Quilzo token it carries, against their " +
			"budget, through the privacy guard, on the ledger and in the audit " +
			"log. Naming one of this store's agents as the model brings its " +
			"memory. Off by default because a door reached from outside that " +
			"spends money is a decision.",
		Weaker: func(v string) (bool, string) {
			if b, err := strconv.ParseBool(v); err == nil && b {
				return true, "the model gateway answers at /v1; every call still needs a token that may draft, and is budgeted and recorded"
			}
			return false, ""
		},
	},
	{
		Key: "admin.behind_tls_proxy", Kind: Bool, Default: "false",
		Summary: "the admin is served over HTTPS by something in front of it",
		Why: "Whether the session cookie is marked Secure. It was decided by " +
			"r.TLS != nil, which is correct when this process terminates TLS " +
			"itself and false in the deployment almost everybody actually " +
			"has: a reverse proxy speaking HTTPS to the browser and plain " +
			"HTTP to this. The cookie carries the API token, and without " +
			"Secure a browser will send it over a plain-HTTP request to the " +
			"same host -- so one mixed-content link or one downgraded " +
			"request leaks a working credential.\n\n" +
			"An operator setting rather than a header, because the header " +
			"that would answer this is X-Forwarded-Proto and anybody can " +
			"write it. internal/httpsig already refuses to trust it and says " +
			"why. Trusting it here to decide whether a credential may travel " +
			"in clear would be the same mistake with a worse consequence, so " +
			"the deployment says once, deliberately, what it is.\n\n" +
			"Leave it off when the admin is on loopback, which is the " +
			"default: a Secure cookie over plain HTTP is dropped by the " +
			"browser, and sign-in would stop working.",
	}, {
		Key: "site.base_url", Kind: Text, Default: "",
		Summary: "where this site is served from, e.g. https://example.com",
		Why: "The same story as site.name, one setting later. It was a flag " +
			"on `quilzo site` and nowhere else, so every other thing that " +
			"renders this site had no idea where it lives: a static copy went " +
			"out with no sitemap at all and a robots.txt that advertised " +
			"none, because both need an absolute address and the address was " +
			"in a process that had already exited. An absolute URL has to be " +
			"where the site actually is, so it belongs with the site; the " +
			"flag still overrides it for one run. http and https only — this " +
			"value is published to crawlers.",
	},
	{
		Key: "meeting.keep", Kind: Duration, Default: "2160h",
		Summary:  "how long a meeting's transcript and minutes are kept",
		Controls: []string{"SI-12"},
		Why: "Ninety days. A transcript is what colleagues said to each other, word for word; the " +
			"minutes and the commitments that came from it are what is worth keeping, and a page or " +
			"a task holds those. After this long the meeting is deleted from the disk, transcript, " +
			"minutes and all, by the admin server's upkeep. Shorter is stricter.",
		Weaker: func(v string) (bool, string) {
			d, err := ParseDuration(v)
			switch {
			case err != nil:
				return false, ""
			case d == 0:
				return true, "a meeting kept for ever keeps every word everybody in it said, long after " +
					"anybody remembers agreeing to it"
			case d > 365*24*time.Hour:
				return true, fmt.Sprintf("a transcript kept %s outlives what anybody agreed to when "+
					"they spoke", FormatDuration(d))
			}
			return false, ""
		},
	},
	{
		Key: "site.offline", Kind: Bool, Default: "false",
		Summary: "the site, installed as an app, opens the pages read on a device when the network is gone; " +
			"on, unless set, where people have accounts",
		Why: "A site installs as an app from its manifest; reading it offline " +
			"takes a service worker, which a page has to register, and the " +
			"site runs no script. On, every page carries one fixed script " +
			"that registers /sw.js, allowed by its hash, and nothing else " +
			"runs. The worker answers from the network first, so a publish " +
			"reaches everybody at once, and keeps no booking, conversation, " +
			"search or members' page. Off, the worker removes itself and what " +
			"it kept from every device that visits. A site people sign in to is an " +
			"app and does this unless it is set to false, and keeps the pages " +
			"its tabs open from the first visit.",
	},
	// -- the installed app ----------------------------------------------------
	//
	// What the site does once it is installed, beyond reading offline: each
	// is off until it is turned on, and each that needs a script on a page
	// has one of this program's own, allowed by its hash.
	{
		Key: "app.push", Kind: Bool, Default: "false",
		Summary: "visitors who press the site's \"Get notifications\" button are sent the notifications a person sends",
		Why: "Web Push: the site's /notifications page has a button that asks the browser for permission, " +
			"and only when it is pressed, never as a page opens; the browser's push service then carries " +
			"what a person sends with quilzo app push send or from the Newsletter screen, encrypted to that " +
			"browser (RFC 8291) and signed with the site's own key (VAPID, RFC 8292). A subscription is " +
			"personal data, kept beside the site's members, one file each, and removed when the browser " +
			"says it is gone. Agents may draft a notification; only a person sends one, a few a day. Off, " +
			"nothing is offered and nothing is sent.",
	},
	{
		Key: "app.push.services", Kind: List, Default: "",
		Summary: "push services besides the browsers' own that a subscription may name, as host names, comma-separated",
		Why: "A subscription names the push service that carries messages to the browser, and anybody may " +
			"subscribe, so anybody may name it: a site that posted to any server named would post to " +
			"whichever one somebody subscribed a thousand times, once for each, every time it sent. A " +
			"subscription is taken only on the push services the browsers' makers run (Chrome's, " +
			"Firefox's, Safari's and Edge's) and on the names here, each with the names under it: a " +
			"push service of your own, or one a browser you support uses. Each is still held to https " +
			"and a public address.",
	},
	{
		Key: "app.offline_forms", Kind: Bool, Default: "false",
		Summary: "a form sent while the device is offline is kept on it and sent when the connection returns",
		Why: "On a phone on a train a form that fails to send is lost, with what was typed. On, the " +
			"site's service worker keeps a submission to one of the site's forms (/form/) when there is " +
			"no connection, says so, and sends it when the connection returns: when the browser says so " +
			"where it offers Background Sync, and when a page of the site opens where it does not. Every " +
			"page carries the site's own script for that, allowed by its hash. What is kept is that " +
			"submission, only until it is sent. A form whose page is over a day old is not sent: the " +
			"visitor is asked to send it again. Bookings, accounts, the newsletter, payment and anything " +
			"with a file are never kept. Turn it on only if every form of the site may arrive late.",
	},
	{
		Key: "app.android.package", Kind: Text, Default: "",
		Summary: "the package name of a store app for Android that opens this site (a Trusted Web Activity)",
		Why: "A site can be published in an app store as an Android app that shows the site full " +
			"screen, with no browser around it, but only when the site says the app is its own: a " +
			"Digital Asset Links statement at /.well-known/assetlinks.json naming the app's package and " +
			"the fingerprint of the certificate it is signed with. Empty, the default, serves no " +
			"statement (404). Set it with app.android.sha256_fingerprints.",
	},
	{
		Key: "app.android.sha256_fingerprints", Kind: List, Default: "",
		Summary: "the SHA-256 fingerprints of the certificates the store app is signed with, comma-separated",
		Why: "Each as the app store shows it: 32 bytes in hexadecimal, two digits at a time, separated " +
			"by colons. With app signing by the store, that is the store's signing key, and the key you " +
			"upload with as well if you install builds yourself. A statement with a wrong fingerprint is " +
			"one the phone refuses, and the app then opens the site with a browser's bar across the top.",
	},
	{
		Key: "site.scripts", Kind: Bool, Default: "false",
		Summary: "scripts the site's people write run on its pages, each as it was declared and approved",
		Why: "A calculator, a map, a configurator or a vendor's tag needs a script, and the " +
			"template language runs none. On, a script in the draft runs once it is published " +
			"and a person has approved it as it is, by digest (quilzo site scripts approve NAME); a " +
			"script on the page, which can read and change the page, takes a second person. Each " +
			"page's content policy allows the scripts declared for it by their hashes and the " +
			"origins they declare, and nothing else. Boxed scripts run in a frame of their own with " +
			"no cookies, no session and nothing of the page. Off, scripts are kept with the draft " +
			"and none runs.",
		Weaker: func(v string) (bool, string) {
			if b, err := strconv.ParseBool(v); err == nil && b {
				return true, "code the site's people wrote runs in visitors' browsers; a script on the page can " +
					"read what visitors type there"
			}
			return false, ""
		},
	},
	{
		Key: "site.feed", Kind: Text, Default: "",
		Summary: "the listing published as a feed at /feed.xml and /feed.json",
		Why: "A CMS with an article starter and a journal in every example " +
			"published no feed of any kind, which is the one thing a journal " +
			"is expected to have. Naming a listing rather than switching a " +
			"feature on, because which things belong in a feed is a decision: " +
			"a listing already says what it selects, in what order, with what " +
			"limit, and which fields are public — so a feed cannot show more " +
			"than the pages do. Empty means no feed is served, which is " +
			"honest; an empty feed document claims the site publishes nothing.",
	},
	{
		Key: "site.catalogue", Kind: Text, Default: "",
		Summary: "which listing is served at /catalogue.json for shopping agents",
		Why: "The endpoint that serves it has existed since the catalogue " +
			"work landed and nothing set this, so it answered 404 on every " +
			"install — a feature that was written, tested and unreachable. " +
			"Named in configuration rather than chosen by the request, " +
			"because a caller that could pick the listing would be able to " +
			"select from every one declared, including the ones a page " +
			"embeds behind a filter somebody assumed was private. Empty " +
			"means no feed, which is the right default: a shop publishes " +
			"one on purpose.",
	},
	{
		Key: "site.openai_proof", Kind: Text, Default: "",
		Summary: "the word OpenAI gives you to show that this site is yours, when you put it forward for ChatGPT",
		Why: "A site's own tools for a visitor's assistant are at /mcp, and " +
			"whoever puts them forward for ChatGPT is asked to show that the " +
			"address is theirs, by answering one word at " +
			"/.well-known/openai-apps-challenge. It is no secret: anybody can " +
			"read it there. Empty means nothing is at that address.",
	},
	{
		Key: "site.events", Kind: Text, Default: "",
		Summary: "the listing that is the site's events: a calendar at /events.ics and Event data on each event's page",
		Why: "An events page was a listing like any other, so nothing knew its " +
			"records were events: no calendar a visitor could subscribe to, and " +
			"no structured data saying when and where, which is how an event " +
			"reaches a search engine's events and an assistant's answer. Naming " +
			"the listing, as site.feed and site.catalogue do, because which " +
			"records are the site's events is a decision, and the listing " +
			"already says which fields are public. `quilzo events setup` makes " +
			"one and sets this. Empty means no calendar is served.",
	},
	{
		Key: "site.blog", Kind: Text, Default: "",
		Summary: "the listing that is the site's blog: posts newest first, a page for each, and an article's data on it",
		Why: "A journal was a listing like any other, so nothing knew its " +
			"records were posts: a page showed the newest few and every older " +
			"one had no way to be reached from it, and nothing told a search " +
			"engine when a post went out or who wrote it. Naming the listing, " +
			"as site.feed and site.events do, because which records are the " +
			"site's posts is a decision, and the listing already says which " +
			"fields are public. `quilzo blog setup` makes one and sets this, " +
			"and site.feed when the site has no feed. Empty means no blog.",
	},
	{
		Key: "site.timezone", Kind: Text, Default: "",
		Summary: "the site's clock, as a zone name such as Europe/London: what upcoming means, and when an event's times are",
		Why: "A date and time on a record is said as people say it, on the clock " +
			"where the site is: 19:30 is half past seven there. Which clock that " +
			"is has to be written down once, or upcoming would mean upcoming in " +
			"UTC, and an event's calendar entry would be an hour out for half " +
			"the year. Empty is UTC.",
	},
	{
		Key: "ucp.catalogue", Kind: Bool, Default: "false",
		Summary: "serve the catalogue listing to shopping agents over UCP, at " +
			"/.well-known/ucp and /ucp/catalog/",
		Why: "The Universal Commerce Protocol is how shopping agents search a " +
			"shop and look products up. On, the site answers its catalog search, " +
			"lookup and product operations over the listing site.catalogue names " +
			"— the same products and prices as /catalogue.json, read the same " +
			"way, so nothing becomes public that was not. Reads only: no carts " +
			"or orders over UCP; an agent buys from the product's page, through " +
			"the provider's checkout when payments are on (quilzo pay). Off by " +
			"default because publishing to agents is a " +
			"shop's decision. Needs site.base_url to be the site's https address.",
	},
	{
		Key: "ucp.requests.per_hour", Kind: Int, Default: "600",
		Summary:  "how many UCP catalogue requests one address may make in an hour, after a burst of a tenth of that",
		Controls: []string{"SC-5"},
		Why: "Ten a minute on average, sixty at once: an agent paging through " +
			"a search is never held back, and a script reading the whole shop " +
			"on repeat is. Counted per address, so platforms behind one address " +
			"share it — raise it for a shop that a large platform reads often.",
		Weaker: atMost(6000, "%s catalogue requests an hour lets one address "+
			"read a large catalogue many times over"),
	},
	{
		Key: "marking.levels", Kind: Text, Default: "",
		Summary: "classification levels this deployment uses, lowest first",
		Why: "Empty means this deployment does not mark, which is the " +
			"default and is most of them.\n\nThe levels are the " +
			"deployment's own, lowest first, because the program never needs " +
			"to know what the words mean — only which of two is higher, and " +
			"you said. An installation on OFFICIAL and OFFICIAL-SENSITIVE " +
			"works exactly as one on SECRET does.\n\nNo vocabulary ships " +
			"with this program. Shipping one would be shipping a copy of " +
			"somebody's controlled register that goes stale, and a marking " +
			"accepted because the copy is out of date is worse than one " +
			"refused.",
	},
	{
		Key: "marking.banner", Kind: Text, Default: "",
		Summary: "the marking this deployment carries as a whole",
		Why: "Rendered at the top and bottom of every page — both, because a " +
			"banner at the top of a long page is one a reader scrolled past " +
			"before reaching the part that matters.\n\nIt is also the " +
			"ceiling. A page marked above it is refused at publish, which is " +
			"the control that matters: everything else here is placement, " +
			"and this is spillage. Without it the page renders, the banner " +
			"says the site's level, and the content underneath is higher " +
			"than the banner claims.",
	},
	{
		Key: "marking.controls", Kind: Text, Default: "",
		Summary: "control markings this deployment uses, comma-separated",
		Why: "From the deployment's own register. A banner containing a " +
			"marking this program does not recognise is refused rather than " +
			"rendered: a banner is read by people who act on it.",
	},
	{
		Key: "approval.required_humans", Kind: Text, Default: "0",
		Summary: "how many approvals must come from people, not machines",
		Why: "Two-person integrity, as an environment that uses the phrase " +
			"means it. approval.required counts distinct approvers and does " +
			"not ask what they are, so a policy of two is satisfied by two " +
			"service accounts — a nightly import approved by the importer " +
			"and the deploy account meets 'two approvals' and has been seen " +
			"by nobody.\n\nZero leaves the behaviour unchanged. Set to " +
			"two, nothing publishes without two people, and the machines can " +
			"hold as many credentials as they like.",
	},
	{
		Key: "passkey.require_hardware", Kind: Bool, Default: "false",
		Summary: "enrol only authenticators that say what they are",
		Why: "A passkey synced through a platform account is a key that " +
			"exists in more than one place by design, and a verifier cannot " +
			"tell it from a hardware key by the signature — both produce a " +
			"valid assertion. The only thing that distinguishes them is what " +
			"the authenticator says about itself at registration.\n\nNIST " +
			"SP 800-63B AAL3 requires a hardware authenticator with a " +
			"non-exportable key, so a deployment at that level turns this " +
			"on. Everybody else should leave it off: turning it on without a " +
			"list of issued keys locks people out.",
	},
	{
		Key: "passkey.authenticators", Kind: Text, Default: "",
		Summary: "AAGUIDs this deployment enrols, comma-separated",
		Why: "The makes and models allowed to register, as the hyphenated " +
			"identifiers vendors publish. Empty means any that identifies " +
			"itself.\n\nWorth knowing what this proves: an AAGUID is " +
			"self-reported and this program does not verify the attestation " +
			"chain, because that needs FIDO metadata refreshed on a schedule " +
			"and an isolated network cannot refresh anything. Against " +
			"somebody plugging in a consumer key when policy says otherwise, " +
			"it works. Against hardware built to impersonate an approved " +
			"model, it does not — pair it with procurement, so that only " +
			"issued keys are ever enrolled.",
	},
	{
		Key: "browser.path", Kind: Text, Default: "",
		Summary: "a Chromium on this machine for agents' browsers, instead of the pinned one",
		Why: "An agent's browser is the Chrome for Testing build this release pins, fetched " +
			"once by quilzo browser install and checked against its SHA-256. A machine that " +
			"cannot download it names a Chromium of its own here, as an absolute path; the " +
			"browser is still run in the agent's box and driven the same way, but nothing " +
			"checks what it is, so it should be one the operator installed on purpose. Any " +
			"path takes a reason, which the posture scan reports: one was taken with nobody " +
			"asked, and agents drove whatever binary it named.",
		Weaker: func(v string) (bool, string) {
			if v == "" {
				return false, ""
			}
			return true, fmt.Sprintf("agents drive %s, which nothing checks, in place of "+
				"the Chromium this release pins and checks against its SHA-256", v)
		},
	},
	{
		Key: "browser.sessions", Kind: Int, Default: "2",
		Summary: "how many agents' browsers may run at once on this machine",
		Why: "Each agent's browser is a Chromium in a box of its own: a few hundred megabytes, " +
			"and a core while a page loads. A run that would start one more waits for one to " +
			"finish, for as long as its budget lets it, rather than slowing every run here down. " +
			"Raise it on a machine with the memory for more: past 16 it takes a reason, as a " +
			"chatbot's visitors can start runs too.",
		Weaker: atMost(16, "%s browsers at once, a few hundred megabytes each, lets runs "+
			"started together, a chatbot's visitors' among them, take this machine's memory"),
	},
	{
		Key: "agent.reviewer", Kind: Text, Default: "",
		Summary: "a second model every action is offered to before it runs, by route name",
		Why: "It sees the goal and the action and nothing of what the agent saw, so " +
			"nothing a page planted can reach it. It can let an action through or stop " +
			"the run with its reason for a person to read and continue from — never " +
			"widen, never rewrite. It is asked through the route named and no other, " +
			"never a fallback, so it is a second model only when that route is one: " +
			"name a route other than the one the agents try first, preferably another " +
			"provider's. It is the last defence, not the only one, and it costs one " +
			"more model call per action: empty means none.",
	},
	{
		Key: "cell.backend", Kind: Text, Default: "",
		Summary: "the microVM desktop cells are driven through: firecracker or cloud-hypervisor (experimental)",
		Why: "A cell is a whole virtual machine, and the binary that runs one is the " +
			"operator's to install: this program drives it over its socket and adds no " +
			"boundary of its own. The binary runs as this program's user, without " +
			"Firecracker's jailer, and the helper inside the image is the operator's to " +
			"build. Empty means no desktop cells, and an agent offered one is told it is " +
			"not held rather than given a browser in its place.",
	},
	{
		Key: "cell.binary", Kind: Text, Default: "",
		Summary: "the absolute path of the microVM binary a cell runs",
		Why: "Absolute, because a relative path is read differently by every working " +
			"directory this program runs from.",
	},
	{
		Key: "cell.snapshot", Kind: Text, Default: "",
		Summary: "the warm snapshot a session's cell is restored from",
		Why: "A desktop takes minutes to boot and milliseconds to restore; a session " +
			"steps into one that was already warm. The operator boots the image, holding " +
			"an X server, the accessibility tree and the apps, with the microVM's own " +
			"binary, sets its desktop up, and quilzo cell warm --socket API.SOCK writes " +
			"the snapshot here.",
	},
	{
		Key: "cell.memory", Kind: Text, Default: "",
		Summary: "the memory file of that snapshot, where the maker keeps it apart",
		Why: "Firecracker names two files for a snapshot; Cloud Hypervisor keeps one. " +
			"Empty means the maker that needs one file.",
	},
	{
		Key: "cell.vsock", Kind: Text, Default: "",
		Summary: "the Unix socket the warm snapshot's vsock binds, to reach the helper in the cell",
		Why: "The vsock device is part of the snapshot: a restore binds the path it was " +
			"warmed with, so this names that path rather than choosing one. One cell runs " +
			"at a time on a machine for the same reason.",
	},
	{
		Key: "browser.cache", Kind: Bool, Default: "false",
		Summary: "whether a browser flow that worked is replayed without a model call",
		Why: "A remembered step goes through every check a decided one does — the manifest, " +
			"the breaker, ask-first — and is confirmed by the page that follows it, falling " +
			"back to the model the moment the page is not the one remembered. What it changes " +
			"is only who answers, and that is why it waits for a decision here: a step that " +
			"runs without the model is a step somebody should have decided to have. The one " +
			"action never remembered is signing in.",
	},
	{
		Key: "network.mode", Kind: Text, Default: "open",
		Summary: "whether this deployment may reach the network: open or offline",
		Why: "offline refuses every connection that would leave this host, " +
			"before a packet is sent, and names the feature that wanted it. " +
			"That is what an isolated deployment needs and could not have: " +
			"the program's network use was spread across six places with no " +
			"list of them, so 'what would this connect to' was answered by " +
			"reading all of it.\n\nLoopback is still permitted, because a " +
			"connection that does not leave the host is not egress and a " +
			"local model or identity provider is normal here. `quilzo " +
			"network` prints every purpose, whether it is permitted, and " +
			"what stops working without it.",
	},
	{
		Key: "security.contact", Kind: Text, Default: "",
		Summary: "where to report a vulnerability in this site",
		Why: "Publishes RFC 9116 at /.well-known/security.txt, which is the " +
			"first place a researcher and every automated scanner looks. A " +
			"finder with a working exploit and no way to report it gives up, " +
			"posts it, or sells it, and two of those are worse for the site " +
			"than being told.\n\nA mailto:, https: or tel: URI; several may " +
			"be given, comma-separated. Empty publishes no file rather than " +
			"an empty one — a security.txt with nothing in it answers the " +
			"scanner that went looking and tells the person nothing.\n\nThe " +
			"first mailto: address is also who Quilzo tells, through mail.json, " +
			"what needs a person: what the shield did, a sign-in that had to be " +
			"confirmed, and the identity provider reporting a credential " +
			"stolen, disabling the only administrator, or acting on more " +
			"people in an hour than Quilzo will.",
	},
	{
		Key: "security.expires", Kind: Text, Default: "",
		Summary: "when the security contact stops being trustworthy, YYYY-MM-DD",
		Why: "RFC 9116 requires it, and the requirement is the point: a " +
			"contact nobody has confirmed in three years is an address that " +
			"may reach nobody, and a finder deserves to know which they are " +
			"looking at. A year from now if unset.",
	},
	{
		Key: "security.policy", Kind: Text, Default: "",
		Summary: "URL of this site's vulnerability disclosure policy",
		Why: "What a finder can expect: how long you take, what you ask of " +
			"them, whether there is a reward. Optional, and worth writing — " +
			"a policy is what turns a report into a process rather than a " +
			"surprise.",
	},
	{
		Key: "security.acknowledgments", Kind: Text, Default: "",
		Summary: "URL of a page thanking people who have reported problems",
		Why: "Optional, and the cheapest thing a site does for the people " +
			"who tell it about its own faults.",
	},
	{
		Key: "security.encryption", Kind: Text, Default: "",
		Summary: "URL of a public key for encrypted reports",
		Why: "Optional. A report may itself be the exploit, and a finder who " +
			"has to send that in cleartext is being asked to take a risk on " +
			"the site's behalf.",
	},
	{
		Key: "licence.permits", Kind: Text, Default: "",
		Summary: "automated uses this site allows, comma-separated",
		Why: "Publishes machine-readable crawl terms as RSL at " +
			"/license.xml and TDMRep at /.well-known/tdmrep.json, and points " +
			"robots.txt at both. The vocabulary is search, train, " +
			"ai-summarize and none, and they are separate grants on purpose: " +
			"from 15 September 2026 Cloudflare stops treating search " +
			"indexing and AI training as one permission by default, and a " +
			"site publishing a single undivided answer is answering a " +
			"question that has become two. Empty means no terms are " +
			"published at all — which is the honest default, because a " +
			"licence file asserting terms nobody chose is worse than none: " +
			"a crawler will honour it and the operator never agreed to it.",
	},
	{
		Key: "licence.prohibits", Kind: Text, Default: "",
		Summary: "automated uses this site refuses, comma-separated",
		Why: "The same vocabulary as licence.permits, for what is refused. " +
			"Stating a refusal explicitly is the point: enforcement depends " +
			"on crawlers choosing to honour it, exactly as robots.txt " +
			"always has, but 'we never said they could' becomes a document " +
			"with a date rather than an argument afterwards. A use named in " +
			"both is refused rather than allowed, and the site refuses to " +
			"start instead, because terms that contradict themselves are " +
			"worse than terms nobody published.",
	},
	{
		Key: "fediverse.handle", Kind: Text, Default: "",
		Summary: "the local part of this site's fediverse address",
		Why: "Setting it publishes an actor at /@ and makes the site " +
			"followable from Mastodon and everything else speaking " +
			"ActivityPub: somebody searches @handle@yourdomain and gets your " +
			"posts in their timeline. Lower-case letters, digits and " +
			"underscores only, because it becomes the local part of an " +
			"address people type. Empty means the site does not federate, " +
			"which is where every deployment starts — an actor id is stored " +
			"permanently by remote servers and cannot be withdrawn once they " +
			"have it, so publishing one is a commitment rather than a " +
			"setting. A signing key is required as well; `quilzo fediverse " +
			"init` makes one.",
	},
	{
		Key: "fediverse.summary", Kind: Text, Default: "",
		Summary: "the profile description remote servers show",
		Why: "Shown beside the site's name wherever somebody is deciding " +
			"whether to follow, which is the only place this text appears. " +
			"Empty is fine and shows nothing rather than a placeholder.",
	},
	{
		Key: "crawl.price", Kind: Text, Default: "",
		Summary: "what a refused automated use costs, as \"USD 0.005\"",
		Why: "Turns the published terms from a declaration into a refusal " +
			"with a price. A crawler that identifies itself with a Web Bot " +
			"Auth signature and asks for a use licence.prohibits names is " +
			"answered 402 Payment Required with this in a crawler-price " +
			"header, which is what AI crawlers already read. Empty refuses " +
			"the use outright with 403 instead, which is a different answer " +
			"and is sent as one: 402 advertises a price, and advertising one " +
			"that does not exist is worse than refusing. Nothing here takes a " +
			"payment — the price and the contact are published and the " +
			"settlement happens elsewhere, because a process holding a card " +
			"needs a threat model this one does not have.",
	},
	{
		Key: "crawl.keys", Kind: Text, Default: "",
		Summary: "crawlers this site can identify: name:keyid:publickey, " +
			"comma-separated",
		Why: "Identity is proved, never inferred. A User-Agent is a string " +
			"anybody can type, so refusing traffic on one is unreliable " +
			"against a crawler that wants the content and harmful to a reader " +
			"whose browser happens to match. These are Ed25519 public keys, " +
			"and a request is only identified when its RFC 9421 signature " +
			"verifies against one of them. Keys are configured rather than " +
			"fetched from a URL in the request being verified, because a " +
			"verifier that resolves keys by following a link fetches whatever " +
			"an attacker names, on the one path that runs before anybody is " +
			"authenticated. Empty means no crawler can be identified, so " +
			"every request is served and the terms stay a declaration.",
	},
	{
		Key: "licence.attribution", Kind: Text, Default: "",
		Summary: "the URL a crawler should credit",
		Why: "Carried in the RSL document so attribution is a machine- " +
			"readable term rather than a sentence in a footer somebody has " +
			"to read and act on. Empty means none is asked for.",
	},
	{
		Key: "licence.contact", Kind: Text, Default: "",
		Summary: "where to ask about terms this licence refuses",
		Why: "The part that makes a refusal a negotiation rather than a " +
			"wall. A crawler told no with nowhere to ask has one option, " +
			"which is to take it anyway or leave; one given an address has " +
			"a second. Empty is allowed and means there is no route back.",
	},
	{
		Key: "licence.standard", Kind: Text, Default: "",
		Summary: "a well-known licence this content is under, if one applies",
		Why: "Named in the RSL document as a legal term — for example a " +
			"Creative Commons identifier. Separate from the machine-use " +
			"grants above because they answer different questions: what a " +
			"crawler may do with the content, and what licence the content " +
			"itself carries. Empty means no standard licence is claimed.",
	},
	{
		Key: "share.form", Kind: Text, Default: "",
		Summary: "the form a share from the operating system lands in",
		Why: "Registers this site in the phone's share sheet. When somebody " +
			"shares a link or some text to it, the platform sends a plain " +
			"multipart form POST — no client script anywhere in the path, " +
			"which is what makes this the one deep OS integration that fits " +
			"an interface serving no JavaScript. A share becomes a " +
			"submission rather than content, because it arrives " +
			"unauthenticated and a submission already has a retention " +
			"period and a privacy notice. Empty, an app opens the form its " +
			"members keep something in, filled in with the share for them to " +
			"send, and a site without accounts is not offered.",
	},
	{
		Key: "share.title_field", Kind: Text, Default: "",
		Summary: "which form field the shared title maps onto",
		Why: "Named rather than assumed, so a form already used for " +
			"enquiries does not have to be renamed to receive shares.",
	},
	{
		Key: "share.text_field", Kind: Text, Default: "",
		Summary: "which form field the shared text maps onto",
		Why: "As above. A share carries at most a title, a text and a url, " +
			"and a form with a required field none of those reach would " +
			"refuse every share — which is checked at startup rather than " +
			"discovered from somebody's phone weeks later.",
	},
	{
		Key: "share.url_field", Kind: Text, Default: "",
		Summary: "which form field the shared URL maps onto",
		Why: "The link, when the share carries one — sharing a page from a " +
			"browser sends its address here and its title separately. Leave " +
			"this empty for a form with nowhere sensible to put a URL: an " +
			"unmapped value is dropped rather than appended to another " +
			"field, because a link silently concatenated onto a message is a " +
			"submission somebody has to unpick by hand.",
	},
	{
		Key: "guardrail.kind", Kind: Text, Default: "",
		Summary:  "lakera | model-armor | generic, or empty for none",
		Controls: []string{"SI-4", "SI-10"},
		Why: "An outside classifier asked about a chatbot's knowledge as it is indexed, and " +
			"about visitors' questions, after Quilzo's own checks: Lakera Guard, Google " +
			"Cloud Model Armor, or a classifier served on this network (generic: POST " +
			"{\"text\"}, answering {\"flagged\"}), such as Llama Prompt Guard 2. What it " +
			"flags in the knowledge is left out, and a flagged question is counted as an " +
			"injection attempt; nothing is refused on its word alone. It fails open: when " +
			"it does not answer, the text stays as Quilzo's own checks left it and the miss " +
			"is counted. Its key is QUILZO_GUARDRAIL_KEY, never a setting; without one it " +
			"must be on this network.",
	},
	{
		Key: "guardrail.url", Kind: Text, Default: "",
		Summary: "the guardrail's address; empty is Lakera Guard's own",
		Why: "Model Armor's address names the project, location and template " +
			"(…/templates/T:sanitizeUserPrompt); a generic classifier's is wherever it is served.",
	},
	{
		Key: "telemetry.otlp_endpoint", Kind: Text, Default: "",
		Summary: "an OpenTelemetry collector to send agent traces and model calls to",
		Why: "Observability for agent runs: which step took the time, where " +
			"the refusals fell, how a delegated run nests inside the one that " +
			"asked for it. The audit log records what happened; a trace " +
			"records its shape, which is the question somebody has at three " +
			"in the morning. Every model call through the gateway at /v1 goes " +
			"too, as one span naming the agent that spent the tokens and, by " +
			"the audit log's handle rather than by name, the person who paid. " +
			"Empty means no traces are sent and nothing is " +
			"encoded. OTLP over HTTP with the JSON encoding, so there is no " +
			"SDK in the binary.",
	},
	{
		Key: "telemetry.allow_remote", Kind: Bool, Default: "false",
		Summary: "permit a collector that is not on this machine or network",
		Why: "Traces from an agent run carry the names of pages it read and " +
			"the content types it was scoped to. Sending them to a hosted " +
			"observability vendor is a disclosure, and it should be a " +
			"sentence somebody typed rather than a consequence of pasting a " +
			"URL. Loopback and private addresses need no flag. It takes a " +
			"reason, as siem.stream.allow_remote does; it was turned on with " +
			"nobody asked why.",
		Weaker: onIsWeaker("agent traces, naming the pages runs read, leave this network"),
	},
	{
		Key: "siem.stream.url", Kind: Text, Default: "",
		Summary:  "a SIEM to push the audit log to as it is written",
		Controls: []string{"AU-4(1)", "AU-6(4)", "AU-9(2)"},
		Why: "The audit log kept where Quilzo cannot reach it, so a person who " +
			"takes the store over cannot take the record of it too. Batches of " +
			"OCSF, each following the last, carrying a signed tree head and an " +
			"HTTP message signature, so the receiver can prove nothing was " +
			"dropped or changed. Empty sends nothing; quilzo siem exports by hand.",
	},
	{
		Key: "siem.stream.allow_remote", Kind: Bool, Default: "false",
		Summary: "permit a SIEM that is not on this machine or network",
		Why: "The audit log says who did what, when, from where. Sending it to " +
			"a hosted service is a disclosure that should be a sentence " +
			"somebody typed rather than a consequence of pasting an address. " +
			"Loopback and private addresses need no flag.",
		Weaker: onIsWeaker("the audit log leaves this network"),
	},
	{
		Key: "siem.stream.reveal", Kind: Bool, Default: "false",
		Summary: "send people's names in the stream instead of pseudonyms",
		Why: "The stream carries the pseudonyms the log keeps, which whoever " +
			"holds the log's key can turn back into names. Revealing them " +
			"hands every name to the receiving system and to whoever can read it.",
		Weaker: onIsWeaker("people's names leave in the audit stream"),
	},
	{
		Key: "telemetry.timeout", Kind: Duration, Default: "5s",
		Summary: "how long one trace export may take",
		Why: "Telemetry must not outlive the thing it describes. There is no " +
			"queue and no retry: an export that fails is reported and " +
			"dropped, because a buffer that grows until the process dies has " +
			"made the outage worse rather than more observable.",
	},
	{
		Key: "site.agent_card", Kind: Bool, Default: "false",
		Summary: "publish an A2A agent card at /.well-known/agent-card.json",
		Why: "Discovery is for strangers, so the card cannot be behind " +
			"authentication — which means publishing one tells the internet " +
			"which agents this store runs, what content they may read and " +
			"what they may do. That is a deliberate statement, not a default. " +
			"Off until an operator turns it on, the same rule the catalogue " +
			"feed follows. What it carries beyond A2A itself is the " +
			"governance the protocol cannot express: per-skill capabilities, " +
			"scope, budget, delegation and where the record of what happened " +
			"lives. Its description starts with site.description, then says " +
			"how the skills are governed.",
	},
	{
		Key: "site.provider", Kind: Text, Default: "",
		Summary: "the organisation running this deployment, for the agent card",
		Why: "A2A's provider field. Named separately from site.name because " +
			"the site and the organisation behind it are frequently not the " +
			"same, and a caller deciding whether to delegate work wants the " +
			"second one.",
	},
	{
		Key: "site.provider_url", Kind: Text, Default: "",
		Summary: "the provider's own site, for the agent card",
		Why: "Theirs, not this project's. A card that pointed at quilzo's " +
			"homepage would be attributing somebody else's deployment to us.",
	},
	{
		Key: "site.docs_url", Kind: Text, Default: "",
		Summary: "documentation for this deployment's agents, for the agent card",
		Why: "A2A's documentationUrl. Optional, and omitted from the card " +
			"when unset rather than pointed at a page that does not exist.",
	},
	{
		Key: "site.hsts", Kind: Duration, Default: "0s",
		Summary:  "Strict-Transport-Security max-age; 0 disables the header",
		Controls: []string{"SC-8", "SC-23"},
		Why: "Off by default because this server is usually behind something " +
			"that terminates TLS and should set it there, and because a " +
			"wrongly-set HSTS on a host that later needs plain HTTP is not " +
			"quickly undone. Set it here when this process is the edge.",
	},

	// -- the admin interface --------------------------------------------------
	//
	// "admin.nav" was here, choosing between a top bar and a side column. The
	// reason it is gone rather than defaulted: supporting both meant the
	// navigation was rendered twice into every page so CSS could hide one, and
	// the top arrangement could not draw the group headings for want of room.
	// One arrangement is one copy in the document and one thing to keep
	// accessible. Removing a key is a change an operator sees — `config set
	// admin.nav left` now fails as unknown rather than being quietly ignored,
	// which is the honest failure of the two.

	{
		Key: "admin.brand.name", Kind: Text, Default: "",
		Summary: "what this interface calls itself; empty is Quilzo",
		Why: "An agency running this for a client, or a company running it for " +
			"its own staff, is showing the interface to people who have no " +
			"relationship with this project and no reason to wonder what " +
			"Quilzo is. Changing the name changes nothing about what any " +
			"control does — it is the label, not the behaviour.",
	},
	{
		Key: "admin.brand.colour", Kind: Text, Default: "",
		Summary: "the accent, as a hex colour like #0b6fa4; empty keeps the palette",
		Why: "Three or six hex digits after a #, and nothing else. This value " +
			"lands inside a style attribute on the interface's root element, " +
			"so it is matched against a pattern rather than cleaned: a " +
			"sanitiser is a promise about every future CSS grammar. rgb(), a " +
			"named colour and var() are all refused for that reason and not " +
			"because they would look wrong. The accent becomes the colour of " +
			"links and buttons only in a scheme where it keeps the AAA " +
			"contrast the interface was built for, and the Settings screen " +
			"says which; elsewhere it tints the logo and the name, so that " +
			"contrast is not something a brand can drop below by accident.",
	},
	{
		Key: "admin.brand.mark", Kind: Text, Default: "",
		Summary: "one character shown in place of the built-in logo",
		Why: "One character rather than an image file. An uploaded logo is " +
			"bytes this origin then serves, and the interface's policy allows " +
			"images from 'self' — so it would be a way to place chosen bytes " +
			"at a URL inside the origin that the interface itself trusts. A " +
			"letter cannot be a payload.",
	},

	// -- media ----------------------------------------------------------------
	{
		Key: "media.max_width", Kind: Int, Default: "2400",
		Summary: "widest an uploaded image is stored at; 0 keeps the original",
		Why: "A six-thousand-pixel photograph shown in an eight-hundred-pixel " +
			"column is the actual page weight, and no codec recovers it. 2400 " +
			"is generous for a hero image on a high-density display and still " +
			"a fraction of what a modern camera produces.",
	},
	{
		Key: "media.max_height", Kind: Int, Default: "2400",
		Summary: "tallest an uploaded image is stored at; 0 keeps the original",
		Why: "The other dimension, so a very tall image is bounded too. " +
			"Aspect ratio is always preserved.",
	},
	{
		Key: "media.jpeg_quality", Kind: Int, Default: "82",
		Summary: "JPEG quality when an image is re-encoded",
		Why: "82 is where most viewers stop being able to tell and the file is " +
			"roughly half the size of 95. Raise it for photography, lower it " +
			"for thumbnails.",
	},
	{
		Key: "media.webp", Kind: Bool, Default: "false",
		Summary: "convert to WebP when an external encoder is available",
		Why: "Off because it depends on cwebp being installed, and a setting " +
			"that silently does nothing is worse than one that is off. Neither " +
			"WebP nor AVIF is in Go's standard library, so this cannot be done " +
			"in-process without a dependency this program does not have. " +
			"Metadata stripping and resizing happen either way, and between " +
			"them they are usually the larger saving.",
	},
	{
		Key: "media.strip_metadata", Kind: Bool, Default: "true",
		Summary:  "remove EXIF and other embedded metadata from images",
		Controls: []string{"SI-12", "PM-30"},
		Why: "A photograph from a phone carries GPS coordinates, a device " +
			"serial number, and often a full-size embedded thumbnail that " +
			"survives cropping. Publishing an author's home address alongside " +
			"their article is a worse failure than serving a file that is 20% " +
			"too large, and it is the one nobody notices.",
		Weaker: offIsWeaker("uploaded photographs keep their GPS coordinates " +
			"and device identifiers, which are then published"),
	},

	// -- extensions -----------------------------------------------------------
	{
		Key: "ext.enabled", Kind: Bool, Default: "false",
		Summary:  "run extensions",
		Controls: []string{"CM-7", "SI-7"},
		Why: "Off until somebody turns it on. An extension is third-party " +
			"code running beside the content store, and the honest default " +
			"for that is not-running. Turning it on takes a reason, which the " +
			"posture scan reports; it was turned on with nobody asked why.",
		Weaker: onIsWeaker("third-party code runs beside the content store"),
	},
	{
		Key: "ext.timeout", Kind: Duration, Default: "5s",
		Summary: "how long an extension may take before it is killed",
		Why: "An extension that hangs must not hang a publish. The operation " +
			"continues without it and the failure is recorded.",
		Weaker: atMostDur(60*time.Second, "an extension may hold an operation "+
			"for %s, which is long enough to be a denial of service by "+
			"accident"),
	},
	{
		Key: "ext.max_output_bytes", Kind: Int, Default: "1048576",
		Summary: "the largest response an extension may return",
		Why: "Bounded, because the extension chooses how much to send back. Past " +
			"16 MiB it takes a reason, as the request body does: what an extension " +
			"sends is held in memory for every call.",
		Weaker: atMost(16*1024*1024, "an extension may send back %s bytes, which is "+
			"held in memory for every call it answers"),
	},
	{
		Key: "ext.require_pinned", Kind: Bool, Default: "true",
		Summary:  "extensions must match a recorded hash",
		Controls: []string{"SI-7", "CM-14"},
		OWASP:    "A08:2025 Software or Data Integrity Failures",
		Why: "The binary that runs is the binary that was reviewed. Without " +
			"this, replacing the file on disk replaces the code with no " +
			"record and no signal.",
		Weaker: offIsWeaker("an extension binary can be swapped on disk and " +
			"will run without anybody being told"),
	},
}

// -- the shapes a floor takes ------------------------------------------------

// onIsWeaker is the setting whose being on gives something up.
func onIsWeaker(cost string) func(string) (bool, string) {
	return func(v string) (bool, string) {
		if b, err := strconv.ParseBool(v); err == nil && b {
			return true, cost
		}
		return false, ""
	}
}

func offIsWeaker(cost string) func(string) (bool, string) {
	return func(v string) (bool, string) {
		if b, err := strconv.ParseBool(v); err == nil && !b {
			return true, cost
		}
		return false, ""
	}
}

func atMost(limit int, format string) func(string) (bool, string) {
	return func(v string) (bool, string) {
		n, err := strconv.Atoi(v)
		if err != nil || n <= limit {
			return false, ""
		}
		return true, fmt.Sprintf(format, v)
	}
}

func atMostDur(limit time.Duration, format string) func(string) (bool, string) {
	return func(v string) (bool, string) {
		d, err := ParseDuration(v)
		if err != nil || d <= limit {
			return false, ""
		}
		return true, fmt.Sprintf(format, FormatDuration(d))
	}
}

// -- lookup -------------------------------------------------------------------

// Lookup finds a setting by key.
func Lookup(key string) (Setting, bool) {
	for _, s := range settings {
		if s.Key == key {
			return s, true
		}
	}
	return Setting{}, false
}

// All returns every setting.
func All() []Setting { return append([]Setting(nil), settings...) }

// reBrandColour mirrors the pattern internal/admin enforces on the same value.
//
// Duplicated deliberately: this package must not import the admin, and a shared
// package holding one regular expression would be more machinery than the two
// lines it saves. The point of checking here as well is that a bad colour is
// refused when it is set rather than ignored when it is rendered — a setting
// accepted and then silently doing nothing is worse than one refused, because
// the operator believes the first.
// reSecretName is a sealed credential's name, as quilzo secret set takes it.
var reSecretName = lazyre.New(`^[a-z0-9][a-z0-9._-]{0,63}$`)

var reBrandColour = lazyre.New(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// hardBounds are the settings held between bounds no reason steps outside:
// a count, or a duration in nanoseconds. The throttle's are internal/throttle's;
// session.idle's are NIST SP 800-63B-4's AAL2 inactivity limit above and,
// below, the shortest a person reading a page is not interrupted by.
//
// A least of 1 is a limit whose reader takes zero as unset and uses the
// default: api.rate.per_minute 0 was accepted, meant as off, and ran at 120.
// Refused when it is set, and a file holding a zero loads with it left out,
// which is the default it ran at anyway. Those with no most are unbounded,
// and how far they go without a reason is their Weaker rule's to say.
var hardBounds = map[string][2]int64{
	"chatbot.gaps_days":        {1, 365},
	"chatbot.embeddings_floor": {20, 95},
	"backup.keep":              {1, 365},
	"auth.throttle.after":      {0, throttle.MostFree},
	"auth.throttle.ceiling":    {throttle.LeastCeiling, throttle.MostCeiling},
	"auth.throttle.base":       {int64(throttle.LeastDelay), int64(throttle.LongestDelay)},
	"auth.throttle.max":        {int64(throttle.LeastDelay), int64(throttle.LongestDelay)},
	"auth.lockout.alert":       {1, throttle.LatestAlert},
	"session.idle":             {int64(5 * time.Minute), int64(time.Hour)},
	"access.review.every":      {int64(30 * 24 * time.Hour), int64(365 * 24 * time.Hour)},
	"agents.trigger_runs":      {1, 16},
	"api.rate.per_minute":      {1, unbounded},
	"api.rate.burst":           {1, 6000},
	"api.page.max":             {1, unbounded},
	"api.body.max_bytes":       {1, unbounded},
	"browser.sessions":         {1, unbounded},
	"ext.max_output_bytes":     {1, unbounded},
	"media.jpeg_quality":       {1, 100},
}

// unbounded is a hard bound's most when there is none.
const unbounded = math.MaxInt64

// ErrOutOfBounds is a value outside a setting's hard bounds. Most is empty
// for a setting with a least and no most.
type ErrOutOfBounds struct {
	Key, Value, Least, Most string
}

func (e *ErrOutOfBounds) Error() string {
	if e.Most == "" {
		return fmt.Sprintf("%s is below %s, the least this takes", e.Value, e.Least)
	}
	return fmt.Sprintf("%s is outside its bounds, %s to %s", e.Value, e.Least, e.Most)
}

// day and week are the units a duration setting takes beyond Go's own.
const (
	day  = 24 * time.Hour
	week = 7 * day
)

// ParseDuration reads a duration setting's value: a Go duration (30s,
// 15m, 36h, 1h30m), or a whole number of days or weeks (90d, 2w).
//
// Go's durations stop at hours, so a setting whose explanation says
// "ninety days" refused 90d as not a duration and had to be given as
// 2160h, which nobody reading the file later recognises as ninety days.
// Every value Go's parser accepts is still accepted and means what it
// did, so no file that loads today stops loading. Days and weeks are
// whole numbers only: 1.5d is 36h, and saying so is clearer than taking
// it.
func ParseDuration(s string) (time.Duration, error) {
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	if n := len(s) - 1; n > 0 && (s[n] == 'd' || s[n] == 'w') &&
		strings.Trim(s[:n], "0123456789") == "" {
		unit := day
		if s[n] == 'w' {
			unit = week
		}
		if count, err := strconv.ParseInt(s[:n], 10, 64); err == nil &&
			count <= int64((1<<63-1)/unit) {
			return time.Duration(count) * unit, nil
		}
	}
	return 0, fmt.Errorf("%q is not a duration", s)
}

// FormatDuration writes a duration the way a person would, in the largest
// whole unit it is: 100d, 36h, 90m, 5s. Anything finer is Go's own form.
//
// This was time.Duration's String, so a hundred days was "2400h0m0s" in
// the message telling an administrator what a weaker value costs. Days
// are the largest unit said, not weeks, so two durations side by side
// (30d to 365d) can be compared at a glance. Whatever this writes,
// ParseDuration reads back as the same duration.
func FormatDuration(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%day == 0:
		return fmt.Sprintf("%dd", d/day)
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

// DefaultShown is the default as the Settings screen and `config` print
// it: a duration in its largest whole unit (90d rather than 2160h), any
// other kind as written.
func (s Setting) DefaultShown() string { return s.show(s.Default) }

// show writes a value of this setting for a person to read.
func (s Setting) show(v string) string {
	if s.Kind != Duration {
		return v
	}
	d, err := ParseDuration(v)
	if err != nil {
		return v
	}
	return FormatDuration(d)
}

// same reports whether two values of this setting mean the same thing.
// For a duration that is the duration: 90d is the default 2160h, and
// storing it as a change from the default would report the setting as
// changed when it is not.
func (s Setting) same(a, b string) bool {
	if a == b {
		return true
	}
	if s.Kind != Duration {
		return false
	}
	x, errA := ParseDuration(a)
	y, errB := ParseDuration(b)
	return errA == nil && errB == nil && x == y
}

func (s Setting) bounds(n int64) error {
	b, ok := hardBounds[s.Key]
	if !ok || (n >= b[0] && n <= b[1]) {
		return nil
	}
	var e *ErrOutOfBounds
	if s.Kind == Duration {
		e = &ErrOutOfBounds{Key: s.Key, Value: FormatDuration(time.Duration(n)),
			Least: FormatDuration(time.Duration(b[0])), Most: FormatDuration(time.Duration(b[1]))}
	} else {
		e = &ErrOutOfBounds{Key: s.Key, Value: strconv.FormatInt(n, 10),
			Least: strconv.FormatInt(b[0], 10), Most: strconv.FormatInt(b[1], 10)}
	}
	if b[1] == unbounded {
		e.Most = ""
	}
	return e
}

// Canonical is the value as it is stored: a yes or no as true or false.
//
// `config set models.remote on` was refused as "not true or false", which is
// what a person types and what the admin's own toggles say, and every reader
// of a stored boolean uses strconv.ParseBool. So the words people use are
// accepted here, once, and stored as the two that every reader understands.
// Anything else is returned unchanged for Validate to refuse.
func (s Setting) Canonical(v string) string {
	if s.Kind != Bool {
		return v
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "t", "1", "on", "yes", "y", "enable", "enabled":
		return "true"
	case "false", "f", "0", "off", "no", "n", "disable", "disabled":
		return "false"
	}
	return v
}

// Validate checks a value against a setting's kind.
func (s Setting) Validate(v string) error {
	switch s.Kind {
	case Int:
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("%q is not a number", v)
		}
		if n < 0 {
			return fmt.Errorf("%d is negative", n)
		}
		if err := s.bounds(int64(n)); err != nil {
			return err
		}
	case Duration:
		d, err := ParseDuration(v)
		if err != nil {
			return fmt.Errorf("%q is not a duration (try 30s, 15m, 36h, 90d)", v)
		}
		if d < 0 {
			return fmt.Errorf("%s is negative", FormatDuration(d))
		}
		if err := s.bounds(int64(d)); err != nil {
			return err
		}
		if s.Key == "session.max" && (d < 5*time.Minute || d > 12*time.Hour) {
			return fmt.Errorf("a sign-in lasts between 5m and 12h; %s is outside that", FormatDuration(d))
		}
	case Bool:
		if _, err := strconv.ParseBool(v); err != nil {
			return fmt.Errorf("%q is not on or off (true, false, yes and no work too)", v)
		}
	case Text:
		if s.Key == "siem.stream.url" && v != "" {
			u, err := url.Parse(v)
			if err != nil || u.Host == "" || u.User != nil ||
				(u.Scheme != "https" && !(u.Scheme == "http" && isLoopbackHost(u.Hostname()))) {
				return fmt.Errorf("%q is not an https address (http only to this machine)", v)
			}
		}
		if s.Key == "admin.brand.colour" && v != "" {
			// The same pattern the admin enforces, checked here as well so a
			// bad value is refused when it is set rather than ignored when it
			// is rendered. A setting that is accepted and then silently does
			// nothing is worse than one that is refused: the operator believes
			// the first.
			if !reBrandColour.MatchString(v) {
				return fmt.Errorf(
					"%q is not a colour this accepts. Give three or six hex "+
						"digits after a #, like #0b6fa4", v)
			}
		}
		if s.Key == "admin.brand.mark" && len([]rune(v)) > 1 {
			return fmt.Errorf(
				"the mark is one character, or empty for the default; %q is %d",
				v, len([]rune(v)))
		}
		if s.Key == "admin.brand.name" && len([]rune(v)) > 40 {
			return fmt.Errorf("the brand name is %d characters and the limit is 40",
				len([]rune(v)))
		}
		if s.Key == "licence.permits" || s.Key == "licence.prohibits" {
			// The crawl-use vocabulary, checked where the value is written.
			//
			// It was checked only when the public server started, so
			// `config set licence.permits ai-training-with-attribution`
			// reported success and the site then refused to boot with a
			// message about a vocabulary — a store that publishes and a server
			// that will not start, from a command that said it worked.
			//
			// The server keeps its own check: it also has to catch a use named
			// in both lists at once, which nothing looking at one key can see.
			for _, use := range strings.Split(v, ",") {
				use = strings.TrimSpace(use)
				if use == "" {
					continue
				}
				switch use {
				case "search", "train", "ai-summarize", "none":
				default:
					return fmt.Errorf(
						"%q is not an automated use this can express; the "+
							"vocabulary is search, train, ai-summarize and "+
							"none", use)
				}
			}
		}
		if s.Key == "security.contact" {
			// URIs, as RFC 9116 requires. A bare address was accepted and
			// published as a Contact line no scanner can use, and the
			// automations that mail the security team read only mailto:,
			// so it also quietly told nobody.
			for _, c := range strings.Split(v, ",") {
				c = strings.TrimSpace(c)
				if c == "" {
					continue
				}
				scheme, rest, _ := strings.Cut(c, ":")
				switch strings.ToLower(scheme) {
				case "mailto", "https", "tel":
				default:
					return fmt.Errorf("%q is not a mailto:, https: or tel: "+
						"URI; for an address, give mailto:%s", c, c)
				}
				if strings.TrimSpace(rest) == "" {
					return fmt.Errorf("%q says how to reach somebody but "+
						"not who", c)
				}
			}
		}
		if s.Key == "site.webmcp_trial" && v != "" {
			// Sent as a response header: only a token's own characters, so
			// nothing set here can end the header or start another.
			if len(v) > 2048 {
				return fmt.Errorf("the token is %d characters; an origin trial token is a few hundred", len(v))
			}
			for _, c := range v {
				if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=') {
					return fmt.Errorf("an origin trial token is base64; %q is not", c)
				}
			}
		}
		if s.Key == "admin.base_url" && v != "" {
			u, err := url.Parse(v)
			local := err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
			switch {
			case err != nil || u.Host == "" || u.User != nil:
				return fmt.Errorf("%q is not an address like https://admin.example.com", v)
			case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(v, "/"):
				return fmt.Errorf("%q has more than a scheme and a host; give the origin only", v)
			case u.Scheme != "https" && !(u.Scheme == "http" && local):
				return fmt.Errorf("%q is not https; OAuth needs https except on this machine", v)
			case strings.ToLower(v) != v:
				return fmt.Errorf("%q has capitals; give it in lower case, as apps compare it exactly", v)
			}
		}
		if s.Key == "agents.openshell_listen" && v != "" {
			ip := net.ParseIP(v)
			if ip == nil || ip.IsUnspecified() {
				return fmt.Errorf("%q is not one address of this machine; give one, like 172.17.0.1", v)
			}
		}
		if s.Key == "agents.openshell_reach" && v != "" {
			if len(v) > 253 || strings.Trim(v, "abcdefghijklmnopqrstuvwxyz0123456789.-:") != "" {
				return fmt.Errorf("%q is not a host name or address in lower case", v)
			}
		}
		if s.Key == "app.android.package" && v != "" {
			if err := AndroidPackage(v); err != nil {
				return err
			}
		}
		if s.Key == "site.base_url" && v != "" {
			// http or https, absolute, with a host. This is published in a
			// sitemap and in robots.txt, so a value nobody can fetch is a
			// site telling crawlers to look somewhere that does not exist.
			u, err := url.Parse(v)
			if err != nil || u.Host == "" ||
				(u.Scheme != "http" && u.Scheme != "https") {
				return fmt.Errorf(
					"%q is not a base URL. Give a scheme and a host, like "+
						"https://example.com — it goes into the sitemap and "+
						"into robots.txt", v)
			}
			if strings.HasSuffix(v, "/") {
				return fmt.Errorf(
					"%q ends in a slash, and every path is appended to it, "+
						"which would produce https://example.com//about", v)
			}
		}
		if s.Key == "site.timezone" && v != "" {
			if _, err := time.LoadLocation(v); err != nil || v == "Local" {
				return fmt.Errorf("%q is not a time zone name; give one like Europe/London or America/New_York", v)
			}
		}
		if s.Key == "agents.search" && v != "" {
			if _, ok := websearch.Get(v); !ok {
				return fmt.Errorf("%q is not a search provider; it is one of %s", v, strings.Join(websearch.IDs(), ", "))
			}
		}
		if s.Key == "model.reads_people" && v != "" {
			if u, err := url.Parse("https://" + v); err != nil || u.Hostname() == "" || u.Hostname() != strings.ToLower(v) {
				return fmt.Errorf("%q is not a host such as api.example.com", v)
			}
		}
		if s.Key == "agents.search_url" && v != "" {
			u, err := url.Parse(v)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
				return fmt.Errorf("%q is not an https address like https://search.example.internal", v)
			}
		}
		if s.Key == "site.csp.mode" {
			switch v {
			case "enforce", "report-only", "off":
			default:
				return fmt.Errorf("%q is not enforce, report-only or off", v)
			}
		}
	case List:
		for _, p := range strings.Split(v, ",") {
			if strings.ContainsAny(p, " \t\r\n;'\"") {
				return fmt.Errorf("%q contains a character that cannot appear "+
					"in a list entry", p)
			}
		}
		if s.Key == "notify.staff" {
			// An address or a sealed credential's name. A webhook's address
			// in the settings is a credential in a file anybody who can read
			// the settings can read, and in every backup of them.
			for _, c := range strings.Split(v, ",") {
				c = strings.TrimSpace(c)
				if c == "" || c == StaffBusiness {
					continue
				}
				scheme, rest, _ := strings.Cut(c, ":")
				switch strings.ToLower(scheme) {
				case "mailto":
					if !strings.Contains(rest, "@") || strings.ContainsAny(rest, " \r\n<>,") {
						return fmt.Errorf("%q is not a mail address", c)
					}
				case "secret":
					if !reSecretName.MatchString(rest) {
						return fmt.Errorf("%q does not name a credential: secret:NAME, with NAME as "+
							"quilzo secret set took it", c)
					}
				case "https", "http":
					return fmt.Errorf("a webhook's address is a credential: keep it sealed with " +
						"quilzo secret set NAME, and give secret:NAME here")
				default:
					return fmt.Errorf("%q is neither business, mailto: nor secret:", c)
				}
			}
		}
		if s.Key == "notify.events" {
			for _, e := range strings.Split(v, ",") {
				// Either spelling: an event's own name, or the one webhooks
				// are told it by, as a webhook and a trigger take it.
				if e = strings.TrimSpace(e); e != "" {
					if _, ok := event.Parse(e); !ok {
						return fmt.Errorf("%q is not an event; quilzo agent trigger events lists them", e)
					}
				}
			}
		}
		if s.Key == "app.push.services" {
			for _, h := range strings.Split(v, ",") {
				if h = strings.TrimSpace(h); h != "" && !reServiceHost.MatchString(strings.ToLower(h)) {
					return fmt.Errorf("%q is not a host name: app.push.services takes names such as "+
						"push.example.org, without https:// or a path, and with a dot in each", h)
				}
			}
		}
		if s.Key == "app.android.sha256_fingerprints" && strings.TrimSpace(v) != "" {
			if _, err := AndroidFingerprints(v); err != nil {
				return err
			}
		}
		if s.Key == "sso.reach" && strings.TrimSpace(v) != "" {
			if _, err := fetch.ParseReach(strings.Split(v, ",")); err != nil {
				return err
			}
		}
		if s.Key == "network.trusted_proxies" && strings.TrimSpace(v) != "" {
			if _, err := clientip.ParseProxies(strings.Split(v, ",")); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsWeaker reports whether a value gives up security relative to the default.
func (s Setting) IsWeaker(v string) (bool, string) {
	if s.Weaker == nil {
		return false, ""
	}
	// Canonical first: every Weaker parses a boolean with strconv.ParseBool,
	// which reads "on" as no value at all, so `on` would be judged not weaker
	// and skip the reason and the second administrator a weaker value needs.
	return s.Weaker(s.Canonical(v))
}

// isLoopbackHost reports a host name that is this machine.
func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// rePackage is one part of an Android package name: a letter, then
// letters, digits and underscores.
var rePackage = lazyre.New(`^[A-Za-z][A-Za-z0-9_]*$`)

// AndroidPackage checks an Android application's package name: two parts
// or more, separated by dots, each starting with a letter, as Android
// requires of an app's applicationId.
func AndroidPackage(v string) error {
	parts := strings.Split(v, ".")
	if len(parts) < 2 || len(v) > 255 {
		return fmt.Errorf("%q is not an Android package name, which is two parts or more separated by "+
			"dots, like com.example.app", v)
	}
	for _, p := range parts {
		if !rePackage.MatchString(p) {
			return fmt.Errorf("%q is not an Android package name: each part starts with a letter and has "+
				"only letters, digits and underscores, like com.example.app", v)
		}
	}
	return nil
}

// reFingerprint is a SHA-256 certificate fingerprint as app stores show
// it: 32 bytes in hexadecimal, separated by colons.
// reServiceHost is a host name with a dot in it: a name and the names
// under it, never a whole top-level domain.
var reServiceHost = lazyre.New(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z][a-z0-9-]{0,61}[a-z0-9]$`)

var reFingerprint = lazyre.New(`^[0-9A-F]{2}(?::[0-9A-F]{2}){31}$`)

// AndroidFingerprints reads app.android.sha256_fingerprints: each is a
// SHA-256 fingerprint, in capitals as Digital Asset Links compares them,
// and none twice.
func AndroidFingerprints(v string) ([]string, error) {
	var out []string
	for _, f := range strings.Split(v, ",") {
		f = strings.ToUpper(strings.TrimSpace(f))
		if f == "" {
			continue
		}
		if !reFingerprint.MatchString(f) {
			return nil, fmt.Errorf("%q is not a SHA-256 fingerprint: 32 bytes in hexadecimal, two digits "+
				"at a time separated by colons, as the app store shows it", f)
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out, nil
}
