// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package egress is the one place this program reaches the network from.
//
// # Why it exists
//
// A deployment on a classified or otherwise isolated network has to be able to
// state, and show, that this process opens no connection off the host. Before
// this package it could not: internal/fetch was the main path, and assist,
// otlp and timestamp each built their own http.Client. Several places, no
// list of them, and no way to answer "what would this talk to" except by
// reading all of it and hoping.
//
// That is the difference between a claim and evidence. NIST SP 800-53 CM-7
// asks for least functionality -- the functions and ports actually needed,
// and no others -- and SC-7 asks for a boundary that is audited. Neither is
// satisfiable by a program whose network use is discovered by grep.
//
// # What it does
//
// Every outbound connection is dialled through here, tagged with the feature
// that wanted it. In Offline mode the dial is refused before a packet is sent,
// and the refusal names the feature and what stops working -- because the
// failure mode that matters is not a blocked connection, it is somebody
// spending an afternoon on a timeout with no idea which part of the program is
// unhappy.
//
// The purposes are a closed list, and a test walks the source to check that
// nothing constructs a client outside this package. A boundary that a new
// feature can quietly step over is a boundary for exactly as long as nobody
// adds a feature.
//
// # What it is not
//
// It is not a firewall and does not pretend to be. It governs this process.
// Loopback is permitted in Offline mode, because a connection that does not
// leave the host is not egress -- and because a local model or a local
// identity provider is a normal part of an isolated deployment. A proxy
// listening on loopback could forward off-host, and nothing here would know.
// The host's own controls are the boundary; this is the part of it this
// program can be held to.
package egress

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Mode is how much of the network this process may reach.
type Mode string

const (
	// Open is the ordinary default: federation delivers, webhooks fire,
	// timestamps are fetched.
	Open Mode = "open"
	// Offline refuses every connection that would leave the host.
	Offline Mode = "offline"
)

// Purpose is a reason this program opens a connection.
//
// Closed, and each carries what stops working without it. A purpose exists so
// that a refusal can say something useful and so that the report below can be
// exhaustive rather than a list somebody maintained by hand.
type Purpose struct {
	// Name is the identifier used in configuration and in reports.
	Name string
	// What the connection is for, in a sentence somebody deciding whether to
	// allow it can act on.
	What string
	// Without says what happens in Offline mode, so the consequence is
	// visible before the mode is turned on rather than discovered after.
	Without string
}

// Purposes is every reason this program has to reach the network.
//
// A closed list for the same reason the webhook event types and the privilege
// table are closed: an unlisted one is a capability nobody reviewed, and the
// review is the point.
var Purposes = []Purpose{
	{
		Name: "browser",
		What: "downloading the pinned Chrome for Testing browser an agent's " +
			"browser runs, once, checked against the SHA-256 this release carries",
		Without: "the browser is not downloaded. Point browser.path at a " +
			"Chromium already on this machine, or agents do not browse",
	},
	{
		Name: "federation",
		What: "delivering activities to followers' inboxes, and fetching a " +
			"remote actor's public key so their delivery can be verified",
		Without: "this site federates with nobody. Followers on other servers " +
			"stop receiving posts, and activities arriving here cannot be " +
			"verified because their sender's key cannot be fetched",
	},
	{
		Name: "trust",
		What: "reading the signing keys of an issuer a trust names, such as " +
			"GitHub Actions or GitLab CI, to check the identity token a job " +
			"exchanges for a short Quilzo token",
		Without: "no job can exchange its identity token; programs use tokens " +
			"issued here",
	},
	{
		Name: "indexnow",
		What: "telling search engines that take IndexNow which of this site's " +
			"addresses changed, after a publish, when site.indexnow is on",
		Without: "search engines find changes when they next crawl the site, " +
			"from its sitemap, as they always did",
	},
	{
		Name:    "webhook",
		What:    "notifying an endpoint that something was published or proposed",
		Without: "webhooks are not delivered. Nothing is queued or retried",
	},
	{
		Name: "public-transfer",
		What: "sending the public instance what was published to it, as a signed " +
			"transfer posted to its intake: outbound only, and only from the internal instance",
		Without: "the public instance is sent nothing over the network; a transfer is written " +
			"to a directory instead and carried to it (quilzo public import)",
	},
	{
		Name: "timestamp",
		What: "asking a time-stamping authority to attest that a value existed " +
			"at a moment (RFC 3161)",
		Without: "audit heads carry no third-party time. They are still " +
			"signed, and the date on them is this machine's own word",
	},
	{
		Name: "witness",
		What: "offering the audit log's head to the witnesses it is asked to " +
			"cosign by (c2sp.org/tlog-witness), each only if it holds the last",
		Without: "heads are not witnessed. They are still signed and anchored, " +
			"and a second history signed with this store's key is caught only " +
			"against a head somebody else kept",
	},
	{
		Name: "anchor",
		What: "publishing an audit head where the operator cannot alter it",
		Without: "heads are not anchored. Rewriting history stays detectable " +
			"against a head somebody else holds and is no longer provable " +
			"against one nobody controls",
	},
	{
		Name: "guardrail",
		What: "asking an outside classifier (Lakera Guard, Model Armor, or one on this network) " +
			"whether a chatbot's knowledge or a visitor's question is an attack",
		Without: "only Quilzo's own checks screen what chatbots read and are asked, which is " +
			"what happens when no guardrail is set",
	},
	{
		Name: "agent-web",
		What: "an agent reading an https address with web_fetch: a host its declaration names, or any " +
			"public host when it says so, never a private address",
		Without: "agents with web_fetch read nothing on the web; their browser, if they have one, is " +
			"held to the same mode",
	},
	{
		Name: "agent-search",
		What: "an agent asking the web search provider agents.search names (Brave, Tavily, Exa, " +
			"Serper, SerpApi, Kagi, Perplexity, Jina, or your own SearXNG)",
		Without: "web_search answers that the provider cannot be reached; nothing else changes",
	},
	{
		Name: "research",
		What: "resolving a citation, and searching for works, in open scholarly indexes: " +
			"OpenAlex, Crossref and arXiv",
		Without: "research projects cite nothing new and search nothing; what is cited " +
			"already, and every computation, still works",
	},
	{
		Name: "fleet",
		What: "reading another vendor's agent card (A2A) when somebody registers that agent, " +
			"and again when the fleet is checked, to see whether it changed",
		Without: "other vendors' agents cannot be registered or checked. Quilzo's own " +
			"agents, apps, tool servers and model routes are still listed",
	},
	{
		Name: "assistant",
		What: "sending a prompt to a language model over HTTP, for a page or " +
			"for a picture",
		Without: "the writing assistant and image generation are both " +
			"unavailable. A model reachable on loopback still works, which " +
			"is the usual arrangement here",
	},
	{
		Name: "cloud-identity",
		What: "asking a cloud's token service, or the metadata service of the " +
			"machine this runs on, for a short-lived credential, for a model " +
			"route that signs in to AWS, Google Cloud or Azure as this machine",
		Without: "routes that sign in to a cloud as this machine, and every " +
			"route to Google Cloud, get no credential and fail. A route with a " +
			"sealed key the cloud takes as it is, such as a Bedrock or Foundry " +
			"API key, does not need this",
	},
	{
		Name: "mail",
		What: "sending mail through the configured relay: the security " +
			"contact told what the shield did or which sign-in had to be " +
			"confirmed, an agent's sponsor told it is about to stop",
		Without: "no mail is sent. What would have been said is in the " +
			"audit log, and on the Shield and Sign-ins screens",
	},
	{
		Name: "siem",
		What: "pushing the audit log to a SIEM as it is written (siem.stream.url)",
		Without: "the audit log is kept here only. quilzo siem still exports it " +
			"for somebody to carry across",
	},
	{
		Name:    "telemetry",
		What:    "exporting traces and metrics to an OTLP collector",
		Without: "nothing is exported. A collector on loopback still receives",
	},
	{
		Name: "signals",
		What: "reading the keys the identity provider signs its security events with, " +
			"and asking it to start, check or stop the stream it sends them on " +
			"(OpenID Shared Signals): its configuration, token endpoint and stream API",
		Without: "security events cannot be verified, so every one is refused and no " +
			"session ends on the identity provider's word; SCIM still suspends " +
			"somebody it deactivates, and sessions still end on their own clock",
	},
	{
		Name: "sso",
		What: "reading a SAML identity provider's metadata, when an " +
			"administrator gives its address instead of the file",
		Without: "metadata is pasted or given as a file instead. Signing in " +
			"never fetches anything: the trusted certificates are stored " +
			"when a person confirms them",
	},
	{
		Name: "apps",
		What: "reading the short document an AI app publishes about itself " +
			"(its name, and where sign-in may send a person back to) when " +
			"somebody connects it to the agent interface",
		Without: "apps cannot identify themselves by address, so only apps an " +
			"administrator registered on the Connected apps screen can connect",
	},
	{
		Name:    "replication",
		What:    "a replica reading the published site from the store it follows",
		Without: "a replica stops following and serves what it last had",
	},
	{
		Name: "accounts",
		What: "connecting a person's account at a provider an administrator declared, refreshing " +
			"its token, and revoking it when they disconnect",
		Without: "nobody connects an account, and an integration that acts with one is refused; " +
			"integrations with their own credential still work",
	},
	{
		Name: "integrations",
		What: "calling a tool on an MCP server an administrator declared and enabled, for an " +
			"agent's run or for another system's agent through the gateway",
		Without: "agents call no tool outside, and the gateway offers nothing; reading and " +
			"writing what Quilzo holds still works",
	},
	{
		Name: "agents",
		What: "an agent's program reaching a host its manifest names, through " +
			"the proxy its sandbox is given; each connection is recorded",
		Without: "agents' programs reach nothing outside; the agent interface " +
			"and the model gateway inside their sandbox still work",
	},
	{
		Name: "payments",
		What: "making and retiring payment links at the provider a second " +
			"administrator approved, after a price is published, and reading " +
			"its latest orders when somebody asks",
		Without: "no payment link is made or retired, so a new price shows no " +
			"Buy button and orders are read at the provider's own dashboard",
	},
	{
		Name: "sources",
		What: "a source's connector reading the tool it was added for (Microsoft Graph, GitHub, " +
			"Google Workspace, Okta) at the hosts its recipe names and no others, read-only, with a " +
			"credential from the vault",
		Without: "no connector runs, and its source goes stale and is named on the Sources screen; " +
			"files, imports and pipelines' pushes still bring evidence in",
	},
	{
		Name: "push",
		What: "a pipeline's job sending evidence to a Quilzo server (quilzo evidence push), " +
			"with a token its platform signed exchanged there for one bound to a key the job holds",
		Without: "a job cannot push evidence; a person brings the file in instead",
	},
	{
		Name: "web-push",
		What: "sending a notification a person sent (quilzo app push send) to each browser that asked for " +
			"them, at the address its maker's push service gave it, encrypted to that browser",
		Without: "no notification is sent; the site still takes subscriptions, and sending says it could not",
	},
	{
		Name: "vendor-scripts",
		What: "fetching the copy of a vendor's script that one of the site's scripts says it is (from), " +
			"when a person asks for it, and each day to see whether the vendor has changed theirs",
		Without: "a vendor's copy is not fetched, and a change at the vendor is not noticed: the copy " +
			"the site has goes on running, and its code is pasted into the declaration instead",
	},
	{
		Name: "page-watch",
		What: "fetching each page with Buy buttons from the site's own public address (site.base_url), " +
			"each day while the site takes payments, as a browser with no cookies would, to compare it " +
			"with the page the site sends",
		Without: "a change made to a payment page between this server and its visitors, by whatever " +
			"stands in front of it, is not noticed here: the site only sees the page it renders",
	},
	{
		Name: "import",
		What: "fetching a page, an image or a skill the operator asked to import",
		Without: "importing by URL is refused. Importing from a file is not " +
			"affected, which is how content arrives on an isolated network",
	},
}

// Lookup returns a purpose by name.
func Lookup(name string) (Purpose, bool) {
	for _, p := range Purposes {
		if p.Name == name {
			return p, true
		}
	}
	return Purpose{}, false
}

var (
	mu      sync.RWMutex
	mode    = Open
	refused = map[string]int{}
)

// SetMode fixes how much of the network this process may reach.
//
// Called once at startup. Not enforced as once -- a test needs to set it back
// -- but a program that changed it while running would be one whose boundary
// depends on when you asked.
func SetMode(m Mode) error {
	switch m {
	case Open, Offline:
	default:
		return fmt.Errorf("%q is not a network mode; it is open or offline", m)
	}
	mu.Lock()
	defer mu.Unlock()
	mode = m
	return nil
}

// Current reports the mode.
func Current() Mode {
	mu.RLock()
	defer mu.RUnlock()
	return mode
}

// Refusals reports what has been refused and how often, by purpose.
//
// Counted because the useful question on an isolated network is not "is it
// offline" but "what has been trying to leave" -- a feature quietly failing
// every five minutes is a misconfiguration somebody should be told about
// rather than a boundary working as intended.
func Refusals() map[string]int {
	mu.RLock()
	defer mu.RUnlock()
	out := make(map[string]int, len(refused))
	for k, v := range refused {
		out[k] = v
	}
	return out
}

// ResetRefusals clears the counters, for tests.
func ResetRefusals() {
	mu.Lock()
	defer mu.Unlock()
	refused = map[string]int{}
}

// Blocked is returned when a dial is refused by the mode rather than by the
// network. Distinguished so a caller can tell a policy decision from an
// outage, and say so.
type Blocked struct {
	Purpose Purpose
	Address string
}

func (b *Blocked) Error() string {
	return fmt.Sprintf(
		"this deployment is offline, so %s cannot reach %s.\n"+
			"  What it was for: %s.\n"+
			"  Without it: %s.\n"+
			"  Allow it with `quilzo config set network.mode open`, or leave "+
			"it refused deliberately",
		b.Purpose.Name, b.Address, b.Purpose.What, b.Purpose.Without)
}

// Dial opens a connection for a purpose, or refuses it.
func Dial(ctx context.Context, purpose, network, address string) (net.Conn, error) {
	p, known := Lookup(purpose)
	if !known {
		// An unlisted purpose is a capability nobody reviewed. Refused in
		// every mode, because the alternative is that adding a caller adds an
		// unreviewed way off the host.
		return nil, fmt.Errorf(
			"%q is not a declared network purpose, so this connection is "+
				"refused. Add it to egress.Purposes with what it is for and "+
				"what stops working without it", purpose)
	}

	if Current() == Offline && !isLocal(address) {
		mu.Lock()
		refused[purpose]++
		mu.Unlock()
		return nil, &Blocked{Purpose: p, Address: address}
	}
	var d net.Dialer
	d.Timeout = 15 * time.Second
	return d.DialContext(ctx, network, address)
}

// Allowed reports whether a connection to this address may be made, without
// making it.
//
// For a caller that already has its own dialler and its own address rules --
// internal/fetch does, and they answer a different question -- so that the
// mode is checked without giving up the checks that were there.
func Allowed(purpose, address string) error {
	p, known := Lookup(purpose)
	if !known {
		return fmt.Errorf(
			"%q is not a declared network purpose, so this connection is "+
				"refused. Add it to egress.Purposes with what it is for and "+
				"what stops working without it", purpose)
	}
	if Current() == Offline && !isLocal(address) {
		mu.Lock()
		refused[purpose]++
		mu.Unlock()
		return &Blocked{Purpose: p, Address: address}
	}
	return nil
}

// Client returns an HTTP client whose connections go through Dial.
//
// The only sanctioned way to construct one in this program. A test walks the
// source to check nothing else does.
func Client(purpose string, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				return Dial(ctx, purpose, network, addr)
			},
			// Kept modest and explicit rather than inherited from the
			// default: an isolated deployment should not be holding idle
			// connections it is not allowed to open.
			MaxIdleConns:        16,
			IdleConnTimeout:     30 * time.Second,
			TLSHandshakeTimeout: 10 * time.Second,
		},
		// No redirects. Go's default follows ten, and strips Authorization
		// and Cookie when the host changes — but not a key in a header of
		// the API's own naming. A connector authenticating with X-Api-Key
		// that was answered with a 302 would carry the key to whatever host
		// the response named, past the declared-host check that only ever
		// saw the first URL. Every API this reads answers where it is asked.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return fmt.Errorf(
				"%s redirected to %s. Nothing reached through this client "+
					"redirects on purpose, and following it would send the "+
					"request and its credential somewhere the configuration "+
					"does not name", via[len(via)-1].URL.Host, req.URL.Host)
		},
	}
}

// isLocal reports whether an address stays on this host.
//
// Loopback only. Not private ranges: 10.0.0.0/8 is somebody else's machine on
// the same network, and on an isolated network that is exactly the reach an
// operator is trying to bound.
func isLocal(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Report is what a deployment shows an auditor: every way this program can
// reach the network, and whether it may.
func Report() string {
	m := Current()
	counts := Refusals()

	var b []byte
	b = append(b, fmt.Sprintf("network mode: %s\n\n", m)...)
	if m == Offline {
		b = append(b, "Every connection that would leave this host is refused "+
			"before a packet is\nsent. Loopback is permitted: a connection "+
			"that does not leave the host is not\negress, and a local model "+
			"or identity provider is a normal part of an\nisolated "+
			"deployment. A proxy listening on loopback could forward "+
			"off-host,\nand nothing here would know -- the host's own "+
			"controls are the boundary, and\nthis is the part of it this "+
			"program can be held to.\n\n"...)
	}

	names := make([]string, 0, len(Purposes))
	byName := map[string]Purpose{}
	for _, p := range Purposes {
		names = append(names, p.Name)
		byName[p.Name] = p
	}
	sort.Strings(names)

	for _, name := range names {
		p := byName[name]
		state := "permitted"
		if m == Offline {
			state = "refused"
		}
		b = append(b, fmt.Sprintf("  %-11s %s\n", name, state)...)
		b = append(b, fmt.Sprintf("    for:     %s\n", p.What)...)
		if m == Offline {
			b = append(b, fmt.Sprintf("    without: %s\n", p.Without)...)
			if n := counts[name]; n > 0 {
				b = append(b, fmt.Sprintf(
					"    refused: %d attempt(s) — something is still trying, "+
						"which is a\n             misconfiguration rather "+
						"than the boundary working\n", n)...)
			}
		}
		b = append(b, '\n')
	}
	return string(b)
}
