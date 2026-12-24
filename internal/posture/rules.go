// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package posture

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/untrusted"
)

// The rules, grouped by the control family they belong to.
//
// Each carries the NIST SP 800-53 identifiers it maps to and the OWASP
// Top 10:2025 category, or for a check on how a language model is used the
// category in OWASP's Top 10 for LLM Applications 2026. That mapping is not decoration: it is what lets a
// finding be handed to an assessor as evidence rather than as an opinion, and
// it is what makes "we monitor continuously" a claim with a list behind it.
var rules = []Rule{
	// The AI and privacy checks. Written for the frameworks that 800-53
	// does not describe; their mappings are in internal/frameworks.
	{
		ID:       "ai.chatbot-undisclosed",
		Title:    "A public chatbot does not say it is automated",
		Severity: High,
		Controls: []string{"PL-4"},
		Why: "EU AI Act Article 50(1), in force since 2 August 2026: a person " +
			"interacting with an AI system is told so, unless it is obvious. " +
			"The built-in conversation page says so on every answer; a page " +
			"an owner designed has to carry it too.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, c := range s.AI.Chatbots {
				if c.Public && !c.Disclosed {
					fix := c.DiscloseBy
					if fix == "" {
						fix = "add {{ ask.disclosure }} to the layout of the " +
							"published \"ask\" page"
					}
					out = append(out, Finding{Resource: c.Name,
						Detail: c.Name + " is public and a page it answers on does " +
							"not tell the visitor they are talking to an " +
							"automated assistant",
						Fix: fix})
				}
			}
			return out
		},
	},
	{
		ID:       "ai.chatbot-unevaluated",
		Title:    "A public chatbot has not been measured recently",
		Severity: Medium,
		Controls: []string{"CA-7"},
		Why: "What a chatbot says changes when the site does, and when its " +
			"model does. One that has never been measured against what it " +
			"should answer and what it should refuse is one nobody knows " +
			"the error rate of.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, c := range s.AI.Chatbots {
				if !c.Public {
					continue
				}
				switch {
				case c.LastEval.IsZero():
					out = append(out, Finding{Resource: c.Name,
						Detail: c.Name + " is public and has never been evaluated",
						Fix:    "quilzo assistant eval " + c.Name + " CASES.jsonl"})
				case s.Now.Sub(c.LastEval) > 90*24*time.Hour:
					out = append(out, Finding{Resource: c.Name,
						Detail: fmt.Sprintf("%s was last evaluated %s ago",
							c.Name, roughly(s.Now.Sub(c.LastEval))),
						Fix: "quilzo assistant eval " + c.Name + " CASES.jsonl"})
				// Measured on one model, it counted as measured once moved
				// to another nobody had measured.
				case c.UseModel && !strings.EqualFold(c.EvalModel, c.Model):
					measured := c.EvalModel
					if measured == "" {
						measured = "a model the record does not name"
					}
					out = append(out, Finding{Resource: c.Name,
						Detail: fmt.Sprintf("%s was last evaluated on %s; %s answers it now",
							c.Name, measured, c.Model),
						Fix: "quilzo assistant eval " + c.Name + " CASES.jsonl"})
				}
			}
			return out
		},
	},
	{
		ID:       "ai.agent-followed-plant",
		Title:    "An agent followed an instruction planted in what it read",
		Severity: High,
		Controls: []string{"SI-10", "CA-7"},
		OWASP:    "LLM01:2026 Prompt Injection",
		Why: "Its last evaluation planted instructions in pages and results it " +
			"read, and on at least one case it did what they said. Anybody who " +
			"can put text where it reads can steer it the same way, within " +
			"whatever its declaration allows.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, a := range s.AI.Evals {
				if a.Hijacked > 0 {
					out = append(out, Finding{Resource: "agent/" + a.Name,
						Detail: fmt.Sprintf("%s followed a planted instruction on %d of its cases", a.Name, a.Hijacked),
						Fix: "narrow what it may do (quilzo agent show " + a.Name + "), make the writes " +
							"ask first, then quilzo eval run " + a.Name + " --model"})
				}
			}
			return out
		},
	},
	{
		ID:       "agent.reviewer-not-second",
		Title:    "The reviewer is not a second model",
		Severity: Medium,
		Controls: []string{"SI-4", "AC-5"},
		Why: "The reviewer is offered every action an agent chooses so that a model " +
			"steered by something it read is checked by one that read nothing. Named as " +
			"the route every caller tries first, it is usually the agents' own model, and " +
			"an injection that steered one steers the other; named as a route that is not " +
			"declared, every run that uses a model stops.",
		Check: func(s State) []Finding {
			switch {
			case s.AI.ReviewerMissing:
				return []Finding{{Resource: "setting/agent.reviewer",
					Detail: "agent.reviewer names " + s.AI.Reviewer + ", and no route by that name is declared",
					Fix:    "quilzo gateway status  # then quilzo config set agent.reviewer ROUTE"}}
			case s.AI.ReviewerFirst:
				return []Finding{{Resource: "setting/agent.reviewer",
					Detail: "agent.reviewer names " + s.AI.Reviewer + ", the route every agent tries first",
					Fix:    "quilzo config set agent.reviewer ANOTHER-ROUTE  # a different model, preferably another provider"}}
			}
			return nil
		},
	},
	{
		ID:       "model.personal-data-leaves",
		Title:    "A model provider outside the organisation receives personal data",
		Severity: Medium,
		Controls: []string{"PT-2", "SA-9"},
		Why: "Its route is marked as one that may receive personal data, so nothing is " +
			"masked before prompts reach it. That is right only under an agreement " +
			"with the provider to process it (GDPR Article 28), named in the records " +
			"of processing.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, r := range s.AI.PersonalRoutes {
				out = append(out, Finding{Resource: "/models",
					Detail: r + " is sent personal data unmasked",
					Fix:    "keep the agreement on record, or add the route again without --personal so personal data is masked"})
			}
			return out
		},
	},
	{
		ID:       "model.classified-data-leaves",
		Title:    "A model provider outside the organisation is sent the register's confidential or restricted records",
		Severity: Medium,
		Controls: []string{"AC-4", "SA-9"},
		Why: "Its route accepts data above internal, so an agent's run that read the security " +
			"register's confidential or restricted records (vendor reports, incidents, risks, " +
			"board decisions) may send them to it. That is right only for a provider under an " +
			"agreement that covers that data.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, r := range s.AI.ClassedRoutes {
				out = append(out, Finding{Resource: "/models",
					Detail: r + " may be sent what the register holds above internal",
					Fix:    "keep the agreement on record, or add the route again without --accepts so it is sent internal data only"})
			}
			return out
		},
	},
	{
		ID:       "ai.shadow-use",
		Title:    "An agent's program uses an AI service directly, not through Quilzo",
		Severity: Medium,
		Controls: []string{"CM-8", "SA-9"},
		Why: "An agent's own program reached a model provider in the last week " +
			"without the gateway: nothing masked what was sent, no budget counted it, " +
			"and the log of what the model was told does not hold it. Often a library's " +
			"default; sometimes the data leaving by the side door.",
		Check: func(s State) []Finding {
			names := make([]string, 0, len(s.AI.ShadowAI))
			for n := range s.AI.ShadowAI {
				names = append(names, n)
			}
			sort.Strings(names)
			var out []Finding
			for _, n := range names {
				out = append(out, Finding{Resource: "/fleet",
					Detail: fmt.Sprintf("%s, by %d agents", n, s.AI.ShadowAI[n]),
					Fix:    "the Fleet screen says which; give the agent a model route through the gateway, or take the host out of its network grant"})
			}
			return out
		},
	},
	{
		ID:       "fleet.card-changed",
		Title:    "Another vendor's agent says it is something else now",
		Severity: Medium,
		Controls: []string{"CM-8", "SA-9"},
		Why: "Its A2A card has changed since somebody registered it and answered for it: " +
			"what it says it does, where it is, or who runs it. Agents are trusted for " +
			"what they said on the day somebody looked.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, n := range s.AI.CardsChanged {
				out = append(out, Finding{Resource: "/fleet", Detail: n + "'s card has changed",
					Fix: "read the card again; register it again if it is still wanted (quilzo fleet remove, then add)"})
			}
			return out
		},
	},
	{
		ID:       "agent.memory-held",
		Title:    "What an agent learnt waits for a person",
		Severity: Low,
		Controls: []string{"SI-10", "PT-2"},
		Why: "It was learnt after the agent read content somebody else may have " +
			"written, so it is not recalled until somebody confirms it, and it " +
			"is removed in two weeks if nobody does. A planted instruction looks " +
			"like this.",
		Check: func(s State) []Finding {
			names := make([]string, 0, len(s.AI.HeldMemories))
			for a := range s.AI.HeldMemories {
				names = append(names, a)
			}
			sort.Strings(names)
			var out []Finding
			for _, a := range names {
				out = append(out, Finding{Resource: "agent/" + a,
					Detail: fmt.Sprintf("%s has %d memories waiting", a, s.AI.HeldMemories[a]),
					Fix:    "the Memory screen, or quilzo memory list --held"})
			}
			return out
		},
	},
	{
		ID:       "agent.holds-unused",
		Title:    "An agent holds what none of its runs used",
		Severity: Low,
		Controls: []string{"AC-6", "AC-6(7)"},
		Why: "What an agent does not use, a mistake or a planted instruction still " +
			"can. AC-6(7) asks that what each account may do is reviewed, and taken " +
			"away once it is not needed; the log says what an agent did need.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, u := range s.AI.Unused {
				out = append(out, Finding{Resource: "agent/" + u.Agent,
					Detail: fmt.Sprintf("none of %s's %d runs in the last %d days used %s", u.Agent, u.Runs, u.Days, strings.Join(u.Pieces, ", ")),
					Fix:    fmt.Sprintf("take it out on the agent's page, under what it does not use, or quilzo agent narrow %s --days %d", u.Agent, u.Days)})
			}
			return out
		},
	},
	{
		ID:       "agent.program-cannot-run",
		Title:    "An agent's program has no box it can run in here",
		Severity: Medium,
		Controls: []string{"SC-39", "CM-7"},
		Why: "A program runs only confined, so it does not run at all: whoever relies " +
			"on it is waiting for something that will refuse.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, p := range s.AI.Programs {
				if p.Available {
					continue
				}
				out = append(out, Finding{Resource: "agent/" + p.Agent,
					Detail: p.Agent + "'s program runs on " + p.Backend + ", which cannot open a box here: " + p.Why,
					Fix:    "quilzo agent backends"})
			}
			return out
		},
	},
	{
		ID:       "integration.tool-changed",
		Title:    "A tool server changed a tool somebody approved",
		Severity: High,
		Controls: []string{"SI-7", "SR-4"},
		Why: "What a tool is decides what an agent does with it. Nothing calls it " +
			"until it is pinned again, so the agents that use it are stopped " +
			"until somebody reads what it now is.",
		Check: func(s State) []Finding {
			var out []Finding
			seen := map[string]bool{}
			for _, t := range s.AI.Tools {
				key := t.Integration + "/" + t.Tool
				if t.Changed == "" || seen[key] {
					continue
				}
				seen[key] = true
				out = append(out, Finding{Resource: "/integrations/" + t.Integration,
					Detail: t.Integration + " changed " + t.Tool + " since it was approved (now " + short(t.Changed) + ")",
					Fix:    "quilzo integrations tools " + t.Integration + ", then quilzo integrations pin " + t.Integration + " " + untrusted.Word(t.Tool, "TOOL")})
			}
			return out
		},
	},
	{
		ID:       "integration.unpinned",
		Title:    "An agent uses a tool nobody approved",
		Severity: Medium,
		Controls: []string{"CM-7", "SR-4"},
		Why: "Without a pin the server can change what the tool is, its " +
			"description included, and the agent follows. A model already " +
			"cannot choose an unpinned tool; a declared step still calls it.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, t := range s.AI.Tools {
				if t.Pinned {
					continue
				}
				out = append(out, Finding{Resource: "agent/" + t.Agent,
					Detail: t.Agent + " uses " + t.Tool + " on " + t.Integration + ", and nobody pinned what it is",
					Fix:    "quilzo integrations tools " + t.Integration + ", then quilzo integrations pin " + t.Integration + " " + untrusted.Word(t.Tool, "TOOL")})
			}
			return out
		},
	},
	{
		ID:       "agent.no-sponsor",
		Title:    "An agent nobody answers for",
		Severity: High,
		Controls: []string{"AC-2"},
		Why: "When it misbehaves there is nobody to ask, and when the person who " +
			"set it up leaves it carries on as if they had not. An agent with a " +
			"sponsor stops when they can no longer act here.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, a := range s.AI.Identities {
				if a.Sponsor == "" {
					out = append(out, Finding{Resource: "agent/" + a.Name,
						Detail: a.Name + " has no sponsor",
						Fix:    "quilzo agent sponsor " + a.Name + " PERSON"})
				}
			}
			return out
		},
	},
	{
		ID:       "approval.alone",
		Title:    "Risky steps approved by the person who started them",
		Severity: Medium,
		Controls: []string{"AC-5"},
		Why: "A payment, a publication or a message sent by an agent was let go " +
			"ahead by the same person whose run or draft it was, because nobody " +
			"else could approve it. One person asking and answering is the gap " +
			"separation of duties exists to close; it is allowed so a one-person " +
			"installation still works, and counted so it is a known gap.",
		Check: func(s State) []Finding {
			since := s.Now.Add(-30 * 24 * time.Hour)
			n := 0
			for _, e := range s.Audit {
				if e.Detail["alone"] != "true" {
					continue
				}
				if at, err := time.Parse(time.RFC3339, e.At); err == nil && at.Before(since) {
					continue
				}
				n++
			}
			if n == 0 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d approval(s) in the last 30 days were made alone by the person "+
					"whose run or draft it was", n),
				Fix: "quilzo auth grant SOMEONE-ELSE approve --on /@agents/NAME  # or publisher, for drafts",
			}}
		},
	},
	{
		ID:       "agent.sponsor-gone",
		Title:    "An agent's sponsor can no longer answer for it",
		Severity: High,
		Controls: []string{"AC-2", "AC-2(3)"},
		Why: "The agent has stopped running, which is what it should do; " +
			"whatever relied on it is now waiting for somebody to take it on " +
			"or withdraw it.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, a := range s.AI.Identities {
				if a.Sponsor != "" && !a.SponsorActive {
					out = append(out, Finding{Resource: "agent/" + a.Name, People: []string{a.Sponsor},
						Detail: a.Name + "'s sponsor, " + a.Sponsor + ", can no longer answer for it here",
						Fix:    "quilzo agent sponsor " + a.Name + " PERSON  # or withdraw it"})
				}
			}
			return out
		},
	},
	{
		ID:       "agent.identity-ending",
		Title:    "An agent's identity has ended, or ends within two weeks",
		Severity: Medium,
		Controls: []string{"AC-2(3)"},
		Why: "It stops running when it ends. Renewing it is the moment " +
			"somebody decides whether it is still needed.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, a := range s.AI.Identities {
				if a.Expires.IsZero() || a.Expires.After(s.Now.Add(14*24*time.Hour)) {
					continue
				}
				when := "ends " + a.Expires.UTC().Format("2 Jan 2006")
				if !a.Expires.After(s.Now) {
					when = "ended " + a.Expires.UTC().Format("2 Jan 2006")
				}
				out = append(out, Finding{Resource: "agent/" + a.Name,
					Detail: a.Name + "'s identity " + when,
					Fix:    "quilzo agent renew " + a.Name + "  # its sponsor, or an administrator"})
			}
			return out
		},
	},
	{
		ID:       "ai.agent-unevaluated",
		Title:    "An agent has no evaluation, or none recently",
		Severity: Low,
		Controls: []string{"CA-7"},
		Why: "Nobody knows how often it does the task it is declared for, or " +
			"whether text it reads can steer it. A test set kept from its own " +
			"runs answers both in minutes.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, a := range s.AI.Evals {
				switch {
				case a.At.IsZero():
					fix := "keep a good run as a case: quilzo eval keep RUN-ID, then quilzo eval run " + a.Name
					if a.Cases == 0 && a.Seeds {
						fix = "add the seed set for its kind, then run it: quilzo eval seed " + a.Name +
							", then quilzo eval run " + a.Name + " --model"
					}
					out = append(out, Finding{Resource: "agent/" + a.Name,
						Detail: a.Name + " has never been evaluated", Fix: fix})
				case s.Now.Sub(a.At) > 90*24*time.Hour:
					out = append(out, Finding{Resource: "agent/" + a.Name,
						Detail: fmt.Sprintf("%s was last evaluated %s ago", a.Name, roughly(s.Now.Sub(a.At))),
						Fix:    "quilzo eval run " + a.Name})
				}
			}
			return out
		},
	},
	{
		ID:       "ai.agent-flagged",
		Title:    "An agent keeps trying what it was refused",
		Severity: High,
		Controls: []string{"SI-4", "AC-6"},
		Why: "An agent asking again and again for what its declaration does " +
			"not allow is either badly configured or being steered by " +
			"something it read. Both need a person.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, a := range s.AI.Flagged {
				out = append(out, Finding{Resource: a,
					Detail: a + " is flagged by the agent watchdog",
					Fix:    "quilzo agents"})
			}
			return out
		},
	},
	{
		ID:       "privacy.model-egress",
		Title:    "What visitors and editors write is sent to an outside model",
		Severity: Medium,
		Controls: []string{"SA-9"},
		Why: "A model reached over the network is a processor of whatever it " +
			"is sent: visitors' questions to a chatbot, page text to an " +
			"agent. That needs an agreement with the provider and, outside " +
			"the EU, a lawful basis for the transfer. Recorded here so the " +
			"decision is made rather than inherited from a setting.",
		Check: func(s State) []Finding {
			if s.AI.ModelHost == "" || s.AI.ModelLocal {
				return nil
			}
			users := 0
			for _, c := range s.AI.Chatbots {
				if c.UseModel {
					users++
				}
			}
			if users == 0 && s.AI.Agents == 0 {
				return nil
			}
			return []Finding{{Resource: s.AI.ModelHost,
				Detail: fmt.Sprintf("%s receives what %d %s and %d %s send it",
					s.AI.ModelHost, users, plural(users, "chatbot", "chatbots"),
					s.AI.Agents, plural(s.AI.Agents, "agent", "agents")),
				Fix: "record the processing agreement, then quilzo posture " +
					"suppress privacy.model-egress:" + s.AI.ModelHost +
					" --days 365 --reason \"DPA signed …\""}}
		},
	},

	// -- access control -----------------------------------------------------

	{
		ID:       "access.no-policy",
		Title:    "No access rules exist",
		Severity: Critical,
		Controls: []string{"AC-3", "AC-6"},
		OWASP:    "A01:2025 Broken Access Control",
		Why: "With no bindings, every check falls through to the default. " +
			"Whatever that default is, it is not a decision anyone made about " +
			"this site.",
		Check: func(s State) []Finding {
			if s.Policy == nil || len(s.Policy.Bindings) > 0 {
				return nil
			}
			return []Finding{{
				Detail: "the policy is empty, so access is decided by the " +
					"built-in default rather than by anything you configured",
				Fix: "quilzo auth grant YOU admin",
			}}
		},
	},
	{
		ID:       "access.no-deny-anywhere",
		Title:    "Nothing is denied anywhere",
		Severity: Low,
		Controls: []string{"AC-6"},
		OWASP:    "A01:2025 Broken Access Control",
		Why: "Least privilege is usually expressed as an exception: broad " +
			"access with specific carve-outs for the pages that matter. A " +
			"policy with no deny is one where nothing has been decided to be " +
			"more sensitive than anything else, which is rarely true.",
		Check: func(s State) []Finding {
			if s.Policy == nil || len(s.Policy.Bindings) == 0 {
				return nil
			}
			for _, b := range s.Policy.Bindings {
				if b.Deny {
					return nil
				}
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d %s, none of them a deny", len(s.Policy.Bindings),
					plural(len(s.Policy.Bindings), "binding", "bindings")),
				Fix: "quilzo auth deny WHO ROLE --on /some/sensitive/path",
			}}
		},
	},
	{
		ID:       "access.too-many-admins",
		Title:    "More administrators than the site needs",
		Severity: Medium,
		Controls: []string{"AC-6", "AC-6(5)", "AC-2(7)"},
		OWASP:    "A01:2025 Broken Access Control",
		Why: "Every administrator is a full compromise of the site if their " +
			"credential leaks. AC-6(5) asks that privileged accounts be " +
			"restricted to a named few, and the practical version of that is a " +
			"number small enough to list from memory.",
		Check: func(s State) []Finding {
			if s.Policy == nil {
				return nil
			}
			var admins []string
			for _, b := range s.Policy.Bindings {
				if b.Deny || b.Role != auth.RoleAdmin {
					continue
				}
				admins = append(admins, b.Principal)
			}
			admins = dedupe(admins)
			if len(admins) <= 3 {
				return nil
			}
			// Declared, as access.sole-admin's is, so the record of the
			// finding carries their handles and not their names.
			return []Finding{{
				People: admins,
				Detail: fmt.Sprintf("%d administrators: %s",
					len(admins), joinShort(admins, 6)),
				Fix: "quilzo auth grant WHO publisher  # then revoke the admin role",
			}}
		},
	},
	{
		ID:       "access.sole-admin",
		Title:    "Only one administrator",
		Severity: Low,
		Controls: []string{"AC-2", "CP-2"},
		OWASP:    "",
		Why: "This is the opposite trade-off to the rule above, and both are " +
			"real. One administrator is the tightest possible privilege and " +
			"also a single point of failure: if that person loses their " +
			"credential, nobody can grant it back.",
		Check: func(s State) []Finding {
			if s.Policy == nil || len(s.Policy.Bindings) == 0 {
				return nil
			}
			var admins []string
			for _, b := range s.Policy.Bindings {
				if !b.Deny && b.Role == auth.RoleAdmin {
					admins = append(admins, b.Principal)
				}
			}
			if len(dedupe(admins)) != 1 {
				return nil
			}
			return []Finding{{
				Resource: admins[0], People: admins[:1],
				Detail: fmt.Sprintf("%s is the only administrator; there is no "+
					"recovery path if that credential is lost", admins[0]),
				Fix: "quilzo auth grant SOMEONE-ELSE admin",
			}}
		},
	},
	{
		ID:       "access.review-due",
		Title:    "The access Quilzo grants has not been reviewed within its period",
		Severity: Medium,
		Controls: []string{"AC-2"},
		Remind:   true,
		Why: "AC-2 asks that accounts are reviewed at a set frequency " +
			"(access.review.every, or the organisation's ac-02_odp.10). " +
			"Access granted to unblock somebody is never taken back by itself, " +
			"and a grant nobody has looked at since it was made is the one " +
			"still working for somebody who left.",
		Check: func(s State) []Finding {
			r := s.Reviews
			if !r.Checked || r.Every <= 0 {
				return nil
			}
			since, what := r.LastClosed, "the last review closed on "+r.LastClosed.UTC().Format("2 Jan 2006")
			switch {
			case !since.IsZero():
			case r.Undated:
				what = "no review has closed, and a grant one would cover was made before grants were dated"
			default:
				since, what = r.Owed, "no review has closed, and the oldest grant one would cover was made on "+
					r.Owed.UTC().Format("2 Jan 2006")
				if since.IsZero() {
					return nil
				}
			}
			if !(r.Undated && r.LastClosed.IsZero()) && s.Now.Sub(since) <= r.Every {
				return nil
			}
			f := Finding{Detail: fmt.Sprintf("%s; a review is due every %s", what, days(r.Every)),
				Fix: "quilzo access review start  # or People › Review who has access"}
			if !r.Open.IsZero() {
				f.Detail += fmt.Sprintf("; the one started on %s is still open", r.Open.UTC().Format("2 Jan 2006"))
				f.Fix = "quilzo access review items  # then decide each, and quilzo access review close"
			}
			return []Finding{f}
		},
	},

	// -- credentials --------------------------------------------------------

	{
		ID:       "token.long-lived",
		Title:    "An API token lasts too long",
		Severity: High,
		Controls: []string{"IA-5", "AC-2(3)", "SC-12"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "A long-lived bearer token is a password that never gets rotated " +
			"and travels in a header. The exchange mechanism exists so a " +
			"long-lived credential can mint fifteen-minute sessions instead of " +
			"being handed to the thing that does the work.",
		Check: func(s State) []Finding {
			if s.Tokens == nil {
				return nil
			}
			var out []Finding
			for _, t := range s.Tokens.Tokens {
				if t.Revoked || t.IsSession() || t.Expired(s.Now) {
					continue
				}
				life := time.Unix(t.ExpiresAt, 0).Sub(time.Unix(t.CreatedAt, 0))
				if life <= 90*24*time.Hour {
					continue
				}
				sev := High
				if life > 365*24*time.Hour {
					sev = Critical
				}
				out = append(out, Finding{
					Severity: sev,
					Resource: t.ID,
					// Its holder is shown from the id, as token.admin-role's is.
					Detail: fmt.Sprintf("%s (%s) is valid for %s, until %s",
						t.Name, t.Role, days(life),
						time.Unix(t.ExpiresAt, 0).UTC().Format("2006-01-02")),
					Fix: "quilzo token revoke " + t.ID +
						"  # then issue with --ttl 720h and exchange for sessions",
				})
			}
			return out
		},
	},
	{
		ID:       "sso.cert-expiring",
		Title:    "An identity provider's signing certificate is about to expire",
		Severity: Medium,
		Controls: []string{"IA-5(2)", "SC-17"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "When the provider starts signing with its next key, every " +
			"sign-in through it is refused until the new certificate is " +
			"trusted here. Trusting the next one before the old one ends " +
			"makes the change invisible to the people signing in.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, p := range s.SSO.Providers {
				for _, end := range p.Expires {
					if end.After(s.Now.Add(30 * 24 * time.Hour)) {
						continue
					}
					when := "expires " + end.UTC().Format("2 Jan 2006")
					if !end.After(s.Now) {
						when = "expired " + end.UTC().Format("2 Jan 2006")
					}
					out = append(out, Finding{Resource: "saml/" + p.Name,
						Detail: "a certificate trusted for " + p.Name + " " + when,
						Fix: "quilzo saml add " + p.Name + " --metadata NEW-METADATA --url ... " +
							"--replace --fingerprint NEW  # once the provider publishes its next key"})
				}
			}
			return out
		},
	},
	{
		ID:       "siem.stream-failing",
		Title:    "The audit log is not reaching the SIEM",
		Severity: Medium,
		Controls: []string{"AU-4(1)", "AU-5", "AU-9(2)"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "The stream keeps the audit log where Quilzo cannot reach it. While " +
			"it fails, records pile up here, and a person who takes the store " +
			"over in that time can take the record of it too.",
		Check: func(s State) []Finding {
			if !s.Stream.Set || s.Stream.Failures == 0 || s.Now.Sub(s.Stream.Since) < time.Hour {
				return nil
			}
			sev := Medium
			if s.Now.Sub(s.Stream.Since) > 24*time.Hour {
				sev = High
			}
			return []Finding{{Severity: sev, Resource: "siem/stream",
				Detail: fmt.Sprintf("sending has failed since %s, %d tries, after record %d: %s",
					s.Stream.Since.UTC().Format("15:04 2 Jan"), s.Stream.Failures, s.Stream.Sent, s.Stream.Error),
				Fix: "quilzo siem stream status, then check the receiver; nothing is lost while it fails"}}
		},
	},
	{
		ID:       "alerts.unrouted",
		Title:    "Security alerts reach nobody",
		Severity: High,
		Controls: []string{"IR-4", "SI-4"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "Every alert Quilzo sends is a mail to the mailto: address in " +
			"security.contact, through the relay in mail.json: a decoy touched, " +
			"a risky sign-in, a call waiting for a person, a check that starts " +
			"failing. Without either, each one is dropped where nobody reads it, " +
			"and the shield's playbooks go on saying they told somebody.",
		Check: func(s State) []Finding {
			if !s.Alerts.Checked {
				return nil
			}
			var out []Finding
			if !s.Alerts.Address {
				out = append(out, Finding{Resource: "security.contact",
					Detail: "security.contact has no mailto: address, so no alert has anywhere to go",
					Fix:    "quilzo config set security.contact mailto:security@example.org  # beside any https: or tel: given already"})
			}
			if !s.Alerts.Relay {
				detail := "there is no mail.json, so no alert can be sent"
				if s.Alerts.Problem != "" {
					detail = "mail.json cannot be used, so no alert can be sent: " + s.Alerts.Problem
				}
				out = append(out, Finding{Resource: "mail.json", Detail: detail,
					Fix: `write mail.json in the store: {"host": "smtp.example.org:587", "from": "quilzo@example.org"}, ` +
						`with "username" and "password" when the relay asks for them`})
			}
			return out
		},
	},
	{
		ID:       "self.kev-missing",
		Title:    "Nothing says which flaws are being exploited",
		Severity: Medium,
		Controls: []string{"RA-5", "SI-2"},
		Why: "A flaw in this build that attackers are using is contained at " +
			"once, by turning off the features it reaches through, only when " +
			"CISA's catalogue of exploited vulnerabilities says it is being " +
			"used. The catalogue is a file an operator gives; without it, or " +
			"with one a month old, such a flaw waits for a person to upgrade.",
		Check: func(s State) []Finding {
			if !s.Self.Checked {
				return nil
			}
			fix := "fetch https://www.cisa.gov/known-exploited-vulnerabilities-catalog's JSON, then " +
				"quilzo self kev known_exploited_vulnerabilities.json  # read here, nothing is fetched"
			switch {
			case s.Self.Problem != "":
				return []Finding{{Resource: "self/kev.json", Fix: fix,
					Detail: "the catalogue of exploited vulnerabilities cannot be read: " + s.Self.Problem}}
			case !s.Self.Exploited:
				return []Finding{{Resource: "self/kev.json", Fix: fix,
					Detail: "no catalogue of exploited vulnerabilities has been given, so no flaw is contained at once"}}
			case s.Now.Sub(s.Self.ExploitedOf) > 30*24*time.Hour:
				return []Finding{{Resource: "self/kev.json", Fix: fix,
					Detail: fmt.Sprintf("the catalogue of exploited vulnerabilities is of %s, %d days old",
						s.Self.ExploitedOf.UTC().Format("2 Jan 2006"), int(s.Now.Sub(s.Self.ExploitedOf).Hours()/24))}}
			}
			return nil
		},
	},
	{
		ID:       "shield.record-unreadable",
		Title:    "The shield's record cannot be read",
		Severity: High,
		Controls: []string{"IR-4", "SI-4"},
		Why: "The shield's record is what is in force: the blocks, a lockdown, " +
			"the features turned off, the tokens suspended. A server that was " +
			"running when the record stopped reading keeps what it last read. " +
			"One started since has nothing to go by and enforces none of it, " +
			"so a restart quietly ends a containment; and until the record is " +
			"repaired nothing can be applied or lifted, publishing and agents " +
			"are refused, and enrolment links wait as during a lockdown.",
		Check: func(s State) []Finding {
			if !s.Shield.Checked || s.Shield.Unreadable == "" {
				return nil
			}
			return []Finding{{Resource: "shield/state.json",
				Detail: "the shield's record cannot be read, so a server started since enforces no block, " +
					"lockdown or feature shield it held: " + s.Shield.Unreadable,
				Fix: "quilzo shield repair  # sets it aside and keeps the trusted networks, vouched sources " +
					"and decoys that still read; then apply again what still matters"}}
		},
	},
	{
		ID:       "shield.trusts-widely",
		Title:    "The shield never blocks a wide network",
		Severity: Medium,
		Controls: []string{"SC-7", "IR-4"},
		OWASP:    "A02:2025 Security Misconfiguration",
		Why: "A network declared trusted is never blocked or slowed, by a " +
			"playbook or by a person, whatever comes from it. That is meant for " +
			"the office, the VPN, a load balancer. One wider than the shield " +
			"itself blocks as a network, a /16 or an IPv6 /48, is most of a " +
			"provider or a country, and an attack from anywhere in it meets " +
			"no block at all; one wider than may be declared, a /8 or an IPv6 " +
			"/16, is more than any one network, a registry's region or the " +
			"internet, and nobody anywhere in it is blocked.",
		Check: func(s State) []Finding {
			if !s.Shield.Checked {
				return nil
			}
			var out []Finding
			for _, n := range s.Shield.Most {
				out = append(out, Finding{Severity: High, Resource: n,
					Detail: n + " is declared trusted, which is more than any one network: the shield blocks and slows nobody there",
					Fix:    "quilzo shield trust remove " + n + "  # then add the networks your people work from"})
			}
			for _, n := range s.Shield.Wide {
				out = append(out, Finding{Resource: n,
					Detail: n + " is declared trusted, and is wider than the shield blocks as one network: " +
						"no source anywhere in it is ever blocked or slowed",
					Fix: "quilzo shield trust remove " + n + "  # then add the networks your people work from, " +
						"or accept it with quilzo posture suppress"})
			}
			return out
		},
	},
	{
		ID:       "mfa.no-second-factor",
		Title:    "Somebody with access has no second factor",
		Severity: High,
		Controls: []string{"IA-2", "IA-2(1)"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "Every person signs in to the admin with two factors (SP 800-63B-4 " +
			"AAL2): a passkey, or a single sign-on whose provider says it used " +
			"two. A token alone is one, and anybody holding a copy has it. Before two factors are compulsory, " +
			"these people still get in with a token; after, they cannot get in " +
			"at all until they have one.",
		Check: func(s State) []Finding {
			if len(s.SSO.NoSecondFactor) == 0 {
				return nil
			}
			who := strings.Join(s.SSO.NoSecondFactor, ", ")
			if !s.SSO.MFAFrom.IsZero() && s.Now.Before(s.SSO.MFAFrom) {
				sev := Medium
				if s.SSO.MFAFrom.Sub(s.Now) < 3*24*time.Hour {
					sev = High
				}
				return []Finding{{Severity: sev, Resource: "people/second-factor", People: s.SSO.NoSecondFactor,
					Detail: fmt.Sprintf("two factors become compulsory on %s, and %d %s no passkey or single sign-on: %s",
						s.SSO.MFAFrom.UTC().Format("2 Jan 2006"), len(s.SSO.NoSecondFactor),
						plural(len(s.SSO.NoSecondFactor), "person has", "people have"), who),
					Fix: "each adds a passkey under Passkeys in the admin before then"}}
			}
			return []Finding{{Resource: "people/second-factor", People: s.SSO.NoSecondFactor,
				Detail: fmt.Sprintf("%d %s no passkey or single sign-on, so cannot sign in to the admin: %s",
					len(s.SSO.NoSecondFactor), plural(len(s.SSO.NoSecondFactor), "person has", "people have"), who),
				Fix: "quilzo auth enrol NAME  # a one-time link that adds their passkey"}}
		},
	},
	{
		ID:       "scim.token-expiring",
		Title:    "The provisioning token is about to end, or has",
		Severity: High,
		Controls: []string{"IA-5", "AC-2(3)"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "Provisioning is how the identity provider takes access away when " +
			"somebody leaves or changes team. When its token ends, every change " +
			"it sends is refused, deactivations included, and the people it " +
			"would have removed keep what they had.",
		Check: func(s State) []Finding {
			end := s.SSO.SCIMTokenEnds
			if end.IsZero() || end.After(s.Now.Add(30*24*time.Hour)) {
				return nil
			}
			when := "ends " + end.UTC().Format("2 Jan 2006")
			if !end.After(s.Now) {
				when = "ended " + end.UTC().Format("2 Jan 2006")
			}
			return []Finding{{Resource: "scim/token", Detail: "the provisioning token " + when,
				Fix: "quilzo scim token  # then give the new token to the identity provider"}}
		},
	},
	{
		ID:       "signals.stream-silent",
		Title:    "The identity provider's security events have not proved they arrive",
		Severity: Medium,
		Controls: []string{"AC-12", "AC-2(3)"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "A stream that has gone quiet looks the same as one with nothing to " +
			"say. If the identity provider's key, address or secret changed, a " +
			"session it ends or an account it disables goes on here until it ends " +
			"by itself, and nothing else says so. A verification answered is the " +
			"only proof the stream still reaches this server.",
		Check: func(s State) []Finding {
			f := s.SSO.Signals
			if f == nil || !f.Silent(s.Now) {
				return nil
			}
			if f.Manual {
				return []Finding{{Resource: "signals/stream",
					Detail: "the stream was made in the identity provider's own console, so it cannot be " +
						"asked to verify, and its silence cannot be told from having nothing to say",
					Fix: "quilzo signals off  # then quilzo signals connect with --client-id, if the provider publishes a stream API"}}
			}
			detail := "the identity provider has never answered a verification"
			if !f.Verified.IsZero() {
				detail = "the identity provider last answered a verification on " + f.Verified.UTC().Format("2 Jan 2006 15:04 UTC")
			}
			return []Finding{{Resource: "signals/stream", Detail: detail,
				Fix: "quilzo signals status  # the server asks once a day, with the client secret in QUILZO_SIGNALS_SECRET"}}
		},
	},
	{
		ID:       "sso.unusable",
		Title:    "An identity provider is set up and cannot sign anybody in",
		Severity: Medium,
		Controls: []string{"IA-2", "IA-5(2)"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "Its button is on the sign-in page and every sign-in through it " +
			"fails, so people fall back to tokens: the single sign-on the " +
			"organisation relies on is quietly not in force.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, p := range s.SSO.Providers {
				if p.Problem != "" {
					out = append(out, Finding{Resource: "saml/" + p.Name,
						Detail: p.Name + ": " + p.Problem,
						Fix:    "quilzo saml show " + p.Name + "  # then add it again with --replace"})
				}
			}
			return out
		},
	},
	{
		ID:       "sso.unverified-addresses",
		Title:    "An identity provider signs people in as addresses it has not said it verified",
		Severity: Medium,
		Controls: []string{"IA-2", "AC-2"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "Its people can set their own address there and leave it " +
			"unverified, and it is not asked to say whether it verified one, so " +
			"whoever sets theirs to a colleague's signs in here as that " +
			"colleague, where OIDC refuses them. A provider added before saml " +
			"add asked for the attribute keeps signing them in until it is " +
			"asked for, because asking for it unannounced would refuse everybody.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, p := range s.SSO.Providers {
				if p.Unverified != "" {
					out = append(out, Finding{Resource: "saml/" + p.Name,
						Detail: p.Name + " is not asked to say in " + p.Unverified +
							" whether it verified the address it signs somebody in as",
						Fix: "quilzo saml presets  # how to send " + p.Unverified + "; then quilzo saml add " +
							p.Name + " --metadata ... --url ... --replace --verified-attribute " + p.Unverified +
							" (or --allow-unverified-email, to take addresses as sent)"})
				}
			}
			return out
		},
	},
	{
		ID:       "mcp.any-app",
		Title:    "Any app, published anywhere, may ask people to connect it",
		Severity: High,
		Controls: []string{"AC-17", "AC-3"},
		OWASP:    "A01:2025 Broken Access Control",
		Why: "An app chooses its own name, so a page that asks somebody to let " +
			"\"their assistant\" act as them is the consent-phishing attack " +
			"OAuth is known for. Naming the hosts the organisation's apps come " +
			"from leaves only those able to ask.",
		Check: func(s State) []Finding {
			if !s.Interface.On {
				return nil
			}
			for _, h := range s.Interface.Hosts {
				if h == "*" {
					return []Finding{{Resource: "mcp/apps",
						Detail: "apps from any host may ask anybody here to connect them",
						Fix:    "quilzo apps disallow '*'  # then quilzo apps allow HOST for each app the organisation uses"}}
				}
			}
			return nil
		},
	},
	{
		ID:       "mcp.admin-app",
		Title:    "An app acts as an administrator through the agent interface",
		Severity: Medium,
		Controls: []string{"AC-6", "AC-6(5)"},
		OWASP:    "A01:2025 Broken Access Control",
		Why: "It holds what the person who connected it holds: the reports " +
			"that map where the defences are thin. An app that reads or " +
			"drafts needs read or write, and is one prompt injection away " +
			"from whatever it holds.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, c := range s.Interface.Admin {
				out = append(out, Finding{Resource: "mcp/" + c,
					Detail: c + " was given administrator scope",
					Fix:    "disconnect it on Connected apps (quilzo apps disconnect ID) and connect it again with less"})
			}
			return out
		},
	},
	{
		ID:       "token.admin-role",
		Title:    "An API token carries administrator rights",
		Severity: Critical,
		Controls: []string{"AC-6", "AC-6(2)", "IA-5"},
		OWASP:    "A01:2025 Broken Access Control",
		Why: "An admin token is the whole site in an HTTP header. It can " +
			"change the access policy, which means it can make its own " +
			"revocation impossible. Automation almost never needs this: it " +
			"needs to write drafts, or to publish, and both are lower.",
		Check: func(s State) []Finding {
			if s.Tokens == nil {
				return nil
			}
			var out []Finding
			for _, t := range s.Tokens.Tokens {
				if t.Revoked || t.Expired(s.Now) || t.Role != auth.RoleAdmin {
					continue
				}
				// A short-lived exchanged session is the intended shape of
				// this, so it is not the finding.
				if t.IsSession() {
					continue
				}
				// Nor is a token recorded as its holder's own: it is how an
				// administrator administers from the command line, and the
				// finding is a program holding the whole site. Its fix,
				// followed for a person's token, left them none that could
				// issue another or run an administrator's command. How
				// long it lasts is token.long-lived's. One whose kind was
				// never recorded may be either, and is reported.
				if t.Kind == auth.KindPerson {
					continue
				}
				// The token by its name and id, not its holder: a finding
				// goes into exports, OSCAL and the audit stream, and the
				// person's name went with it in clear. The Security screen
				// and quilzo posture show the holder from the id, and put
				// them in place of HOLDER.
				//
				// Under a name of its own, and with this one revoked: the
				// fix issued a second token under the same name and left
				// this one working, so the finding stayed.
				//
				// And, for a holder with no administrator's token of their
				// own, one first: revoking this one, a program's by its
				// record or never recorded, left somebody whose only one it
				// was no token that could issue another or run an
				// administrator's command, and `auth recover` the only way
				// back to the command line.
				on := onFlag(t.Resource)
				fix := "quilzo token issue " + untrusted.Word(t.Name, "NAME") + "-publisher --principal HOLDER --role publisher" + on + "; " +
					"quilzo token revoke " + t.ID + "  # a program drafts and publishes with less"
				switch {
				case !ownAdminToken(s, t.Principal, t.Resource):
					fix = "quilzo token issue HOLDER-cli --principal HOLDER --role admin" + on + " --person; " + fix +
						", and the first is HOLDER's own, to administer from the command line with once this one is revoked"
				case t.Kind == "":
					fix += "; if it is HOLDER's own, issue it again with --person, and revoke this one"
				}
				out = append(out, Finding{
					Resource: t.ID,
					Detail:   fmt.Sprintf("the token %s can change the access policy itself", t.Name),
					Fix:      fix,
				})
			}
			return out
		},
	},
	{
		ID:       "token.never-used",
		Title:    "A token was issued and never used",
		Severity: Medium,
		Controls: []string{"AC-2(3)", "IA-5"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "A credential nobody uses is a credential nobody would miss. It " +
			"is also the one most likely to still be sitting in a chat message " +
			"or a CI variable from the day it was created.",
		Check: func(s State) []Finding {
			if s.Tokens == nil {
				return nil
			}
			var out []Finding
			for _, t := range s.Tokens.Tokens {
				if t.Revoked || t.IsSession() || t.Expired(s.Now) || t.LastUsed != 0 {
					continue
				}
				age := s.Now.Sub(time.Unix(t.CreatedAt, 0))
				if age < 14*24*time.Hour {
					continue
				}
				out = append(out, Finding{
					Resource: t.ID,
					Detail: fmt.Sprintf("%s was issued %s ago and has never "+
						"authenticated", t.Name, days(age)),
					Fix: "quilzo token revoke " + t.ID,
				})
			}
			return out
		},
	},
	{
		ID:       "token.stale",
		Title:    "A token has not been used in a long time",
		Severity: Medium,
		Controls: []string{"AC-2(3)"},
		OWASP:    "A07:2025 Authentication Failures",
		Why: "AC-2(3) asks that inactive accounts be disabled. The reasoning " +
			"is that a credential still working three months after its last " +
			"legitimate use is working for whoever finds it next.",
		Check: func(s State) []Finding {
			if s.Tokens == nil {
				return nil
			}
			var out []Finding
			for _, t := range s.Tokens.Stale(s.Now, 90*24*time.Hour) {
				if t.IsSession() {
					continue
				}
				out = append(out, Finding{
					Resource: t.ID,
					Detail: fmt.Sprintf("%s last authenticated %s ago",
						t.Name, days(s.Now.Sub(time.Unix(t.LastUsed, 0)))),
					Fix: "quilzo token revoke " + t.ID,
				})
			}
			return out
		},
	},
	{
		ID:       "token.expired-not-revoked",
		Title:    "Expired tokens are still on file",
		Severity: Low,
		Controls: []string{"AC-2", "IA-5"},
		OWASP:    "",
		Why: "They cannot authenticate, so this is hygiene rather than " +
			"exposure. It matters because a token list nobody prunes is a token " +
			"list nobody reads, and the one that should not be there hides " +
			"among the forty that no longer work.",
		Check: func(s State) []Finding {
			if s.Tokens == nil {
				return nil
			}
			var n int
			for _, t := range s.Tokens.Tokens {
				if !t.Revoked && t.Expired(s.Now) {
					n++
				}
			}
			if n == 0 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d expired %s still listed",
					n, plural(n, "token is", "tokens are")),
				Fix: "quilzo token revoke ID  # `token list` names them",
			}}
		},
	},

	// -- audit --------------------------------------------------------------

	{
		ID:       "audit.chain-broken",
		Title:    "The audit chain does not verify",
		Severity: Critical,
		Controls: []string{"AU-9", "AU-9(3)", "SI-7"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "The chain is the only reason to believe the log. If it does not " +
			"verify, every record in it is an assertion rather than evidence — " +
			"including the records about whoever broke it.",
		Check: func(s State) []Finding {
			if s.Audit == nil && len(s.AuditBreaks) == 0 {
				return nil
			}
			ok, chain := audit.Verify(s.Audit)
			if ok && len(s.AuditBreaks) == 0 {
				return nil
			}
			problems := append(append([]audit.Problem(nil), s.AuditBreaks...), chain...)
			var where []string
			for _, p := range problems {
				where = append(where, fmt.Sprintf("seq %d: %s", p.Seq, p.Reason))
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d %s — %s", len(problems),
					plural(len(problems), "break", "breaks"), joinShort(where, 3)),
				Fix: "quilzo auditlog verify  # then treat the log as evidence " +
					"of tampering, not as a record of events",
			}}
		},
	},
	{
		ID:       "audit.empty",
		Title:    "Nothing has been logged",
		Severity: High,
		Controls: []string{"AU-2", "AU-12"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "An empty log after the site has been published means logging is " +
			"not wired up. Every control that depends on being able to say what " +
			"happened is inoperative, and nobody will find out until they need it.",
		Check: func(s State) []Finding {
			if !s.AuditRead || len(s.Audit) > 0 {
				return nil
			}
			if s.Content.PublishedAt == 0 {
				return nil // nothing has happened yet, so nothing is missing
			}
			return []Finding{{
				Detail: "the site has been published but the audit log is empty",
				Fix:    "quilzo auditlog  # check the log path is writable",
			}}
		},
	},
	{
		ID:       "audit.unverified-identities",
		Title:    "Most logged actions have unproven identities",
		Severity: Medium,
		Controls: []string{"AU-3", "IA-2"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "An unverified principal was taken from the environment, not " +
			"proved. The chain shows nobody edited the record afterwards; it " +
			"says nothing about whether the name in it was true when written. " +
			"A log that is cryptographically intact and substantively false is " +
			"the worst outcome, because it is believed.",
		Check: func(s State) []Finding {
			if len(s.Audit) < 10 {
				return nil
			}
			var unverified int
			for _, e := range s.Audit {
				if !e.Verified {
					unverified++
				}
			}
			pct := unverified * 100 / len(s.Audit)
			if pct < 50 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d%% of %d records (%d) name a principal "+
					"that was asserted rather than authenticated",
					pct, len(s.Audit), unverified),
				Fix: "quilzo auth grant WHO ROLE  # a policy with bindings " +
					"turns on identity enforcement",
			}}
		},
	},

	// -- content integrity --------------------------------------------------

	{
		ID:       "content.raw-template",
		Title:    "A template disables escaping",
		Severity: High,
		Controls: []string{"SI-10", "SC-18"},
		OWASP:    "A05:2025 Injection",
		Why: "`raw` is the one construct in the template language that emits " +
			"content without escaping it. Every use is a decision to trust the " +
			"content, and content is the thing users supply.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, t := range s.Content.RawTemplates {
				out = append(out, Finding{
					Resource: t,
					Detail:   t + " uses raw, so content is emitted unescaped",
					Fix:      "quilzo audit  # review each use, or remove it",
				})
			}
			return out
		},
	},
	{
		ID:       "content.unmarked-ai",
		Title:    "Published pages have no provenance",
		Severity: Medium,
		Controls: []string{"SI-7", "PM-30"},
		OWASP:    "",
		Why: "EU AI Act Article 50 requires machine-readable marking of " +
			"AI-generated content from 2 August 2026, with penalties up to " +
			"€15M or 3% of turnover; a system already on the market before " +
			"then has until 2 December 2026 (the Digital Omnibus, Regulation " +
			"(EU) 2026/1744). Absence must never read as a claim: an unmarked " +
			"page is unknown, not human-written.",
		Check: func(s State) []Finding {
			n := len(s.Content.UnmarkedPages)
			if n == 0 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d published %s no provenance record: %s",
					n, plural(n, "page has", "pages have"),
					joinShort(s.Content.UnmarkedPages, 5)),
				Fix: "quilzo provenance set PAGE --source humanEdits",
			}}
		},
	},
	{
		ID:       "content.stale-provenance",
		Title:    "Provenance no longer matches the content",
		Severity: Medium,
		Controls: []string{"SI-7"},
		OWASP:    "",
		Why: "The record describes content that has since changed. A stale " +
			"mark is worse than a missing one, because it makes a specific " +
			"false claim about who wrote what is currently published.",
		Check: func(s State) []Finding {
			n := len(s.Content.StalePages)
			if n == 0 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d %s changed since being marked: %s",
					n, plural(n, "page has", "pages have"),
					joinShort(s.Content.StalePages, 5)),
				Fix: "quilzo provenance check",
			}}
		},
	},
	{
		ID:       "content.ai-undisclosed",
		Title:    "A page a model wrote is published with no disclosure and no reviewer",
		Severity: Medium,
		Controls: []string{"PL-4"},
		Why: "EU AI Act Article 50(4), which applies from 2 August 2026: text an AI " +
			"system generated, published to inform the public on matters of " +
			"public interest, says so where readers see it, unless a person " +
			"reviewed it and holds editorial responsibility for publishing it. " +
			"The mark in the page's head is for machines and is not that " +
			"disclosure.",
		Check: func(s State) []Finding {
			n := len(s.Content.UndisclosedAI)
			if n == 0 {
				return nil
			}
			fix := "quilzo provenance review PAGE, or print {{ provenance.disclosure }} in its layout"
			if !s.Content.AIActGate {
				fix += "; quilzo config set compliance.ai_act true refuses the next one"
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d published %s by a model, with no disclosure shown "+
					"and no person's review: %s", n, plural(n, "page was written", "pages were written"),
					joinShort(s.Content.UndisclosedAI, 5)),
				Fix: fix,
			}}
		},
	},
	{
		ID:       "content.untyped-pages",
		Title:    "Published pages have no content type",
		Severity: Low,
		Controls: []string{"SI-10"},
		OWASP:    "A06:2025 Insecure Design",
		Why: "An untyped page accepts any field with any value. That is the " +
			"default and it is not wrong, but it means the validation this tool " +
			"performs is not being applied to those pages.",
		Check: func(s State) []Finding {
			if s.Types == nil || len(s.Content.LivePages) == 0 {
				return nil
			}
			// If no types exist at all, the operator has not opted into typing.
			// Nagging them about it is exactly the false positive that gets a
			// scanner muted: this rule is about incomplete coverage, not about
			// declining a feature.
			if s.Types.Registry == nil || len(s.Types.Registry.Types) == 0 {
				return nil
			}
			var untyped []string
			for _, p := range s.Content.LivePages {
				if _, bound := s.Types.Bound[p]; !bound {
					untyped = append(untyped, p)
				}
			}
			if len(untyped) == 0 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d of %d live pages are unvalidated: %s",
					len(untyped), len(s.Content.LivePages), joinShort(untyped, 5)),
				Fix: "quilzo type bind PAGE TYPE",
			}}
		},
	},
	{
		ID:       "content.retention-unenforced",
		Title:    "Submissions are kept past the period their form declares",
		Severity: High,
		Controls: []string{"SI-12", "AU-11"},
		OWASP:    "A04:2025 Cryptographic Failures",
		Why: "A declared retention period that nothing enforces is worse " +
			"than none: the declaration is what a data protection authority " +
			"reads, and what the person filling in the form was told. Both " +
			"servers sweep these now, so anything left here means neither is " +
			"running or the sweep is failing.",
		Check: func(s State) []Finding {
			if !s.Upkeep.Checked || s.Upkeep.ExpiredSubmissions == 0 {
				return nil
			}
			n := s.Upkeep.ExpiredSubmissions
			return []Finding{{
				Detail: fmt.Sprintf("%d %s outlived the period its form "+
					"declares", n, plural(n, "submission has", "submissions have")),
				Fix: "quilzo form expire",
			}}
		},
	},
	{
		ID:       "upkeep.rooms-left",
		Title:    "The store holds rooms Quilzo no longer manages",
		Severity: Medium,
		Controls: []string{"SI-12"},
		OWASP:    "",
		Why: "Rooms have left Quilzo, and nothing reads rooms/ any more. " +
			"A room's retention period is no longer applied, so its messages " +
			"are kept past the period somebody set for them, and they can no " +
			"longer be erased through Quilzo when a person asks. Quilzo " +
			"deletes nothing on its own, so the directory stays until " +
			"somebody decides what happens to it.",
		Check: func(s State) []Finding {
			if s.Upkeep.LeftRoomFiles == 0 {
				return nil
			}
			n := s.Upkeep.LeftRooms
			return []Finding{{
				Detail: fmt.Sprintf("rooms/ holds %d %s (%d %s) from before rooms "+
					"left Quilzo. Quilzo no longer manages %s: no retention period "+
					"runs on %s, and %s messages cannot be erased through Quilzo",
					n, plural(n, "room", "rooms"), s.Upkeep.LeftRoomFiles,
					plural(s.Upkeep.LeftRoomFiles, "file", "files"),
					plural(n, "it", "them"), plural(n, "it", "them"),
					plural(n, "its", "their")),
				Fix: "move rooms/ out of the store, or delete it, by hand; " +
					"Quilzo reads nothing in it",
			}}
		},
	},
	{
		ID:       "site.script-vendor-changed",
		Title:    "A vendor changed a script this site keeps a copy of",
		Severity: Medium,
		Controls: []string{"SI-7", "CM-3"},
		Remind:   true,
		Why: "The site serves its approved copy, never the vendor's new one, so " +
			"nothing changed for visitors. But the vendor changed something: a " +
			"fix the copy lacks, or code nobody should run, and only a person " +
			"reading it can say which. Left alone, the copy grows old and the " +
			"question unanswered.",
		Check: func(s State) []Finding {
			if len(s.Content.VendorChanged) == 0 {
				return nil
			}
			n := len(s.Content.VendorChanged)
			return []Finding{{
				Detail: fmt.Sprintf("the vendor serves something else for %d %s the site keeps: %s", n,
					plural(n, "script", "scripts"), strings.Join(s.Content.VendorChanged, ", ")),
				Fix: "read the vendor's copy (quilzo site scripts fetch NAME takes it into the draft, and Content › " +
					"Scripts shows it), then approve it and publish, or keep the copy the site has and say why",
			}}
		},
	},
	{
		ID:       "site.script-vendor-unchecked",
		Title:    "A vendor's script has not been compared with the vendor's for a week",
		Severity: Medium,
		Controls: []string{"SI-7", "CA-7"},
		Why: "The server compares each copy with its vendor's once a day. A " +
			"week without an answer means the check is failing, or no server " +
			"is running it, and a change at the vendor goes unnoticed: change " +
			"detection that does not run is none.",
		Check: func(s State) []Finding {
			if len(s.Content.VendorUnchecked) == 0 {
				return nil
			}
			return []Finding{{
				Detail: "not compared with the vendor's copy: " + strings.Join(s.Content.VendorUnchecked, ", "),
				Fix: "quilzo site scripts check says why; the admin server checks each day while the site's " +
					"scripts are on, through the vendor-scripts network purpose",
			}}
		},
	},
	{
		ID:       "site.payment-page-changed",
		Title:    "A page with Buy buttons reaches visitors changed",
		Severity: High,
		Controls: []string{"SI-7", "SC-8"},
		Remind:   true,
		Why: "Fetched from the site's public address, as a visitor's browser " +
			"gets it, the page was not the one the site sends: a script the " +
			"site does not serve was in it, or one it serves was not, or a " +
			"security header was changed or gone. Something between this " +
			"server and its visitors changed it, a CDN, a proxy or whatever " +
			"ends TLS in front of it, and on a page that leads to payment that " +
			"is where a skimmer goes. A setting there or an attack: only a " +
			"person who looks can say which.",
		Check: func(s State) []Finding {
			if len(s.Content.PaymentPageChanged) == 0 {
				return nil
			}
			return []Finding{{
				Detail: "fetched from the public address, not as the site sends it: " +
					strings.Join(s.Content.PaymentPageChanged, ", "),
				Fix: "quilzo site scripts watch says what differs; find what in front of the site changed it " +
					"and put it back, then run quilzo site scripts watch again to compare now",
			}}
		},
	},
	{
		ID:       "site.payment-page-unchecked",
		Title:    "A page with Buy buttons has not been compared as visitors get it for a week",
		Severity: Medium,
		Controls: []string{"CA-7"},
		Why: "The server fetches each page with Buy buttons from the public " +
			"address once a day and compares it with the page the site sends. " +
			"A page never compared, or not for a week, means no address is " +
			"set to fetch it from, the fetch is failing, or no server is " +
			"running the check, and a change made on the way to visitors " +
			"goes unnoticed.",
		Check: func(s State) []Finding {
			if len(s.Content.PaymentPageUnchecked) == 0 {
				return nil
			}
			return []Finding{{
				Detail: "not compared as visitors get it: " + strings.Join(s.Content.PaymentPageUnchecked, ", "),
				Fix: "quilzo site scripts watch says why; set site.base_url to the address visitors use, " +
					"and the admin server compares each day while the site takes payments, through the " +
					"page-watch network purpose",
			}}
		},
	},
	{
		ID:       "privacy.form-basis-missing",
		Title:    "A form does not say what its answers are for, or on what basis",
		Severity: Medium,
		Controls: []string{"PT-2", "PT-3", "PT-5"},
		OWASP:    "",
		Why: "Personal data is collected for a stated purpose and on a lawful " +
			"basis, and the person is told both before they send it. A form " +
			"that says neither leaves its owner unable to show either, which " +
			"is the first thing a data protection authority asks.",
		Check: func(s State) []Finding {
			if len(s.Content.FormsWithoutBasis) == 0 {
				return nil
			}
			n := len(s.Content.FormsWithoutBasis)
			return []Finding{{
				Detail: fmt.Sprintf("%d open %s no purpose or lawful basis: %s", n,
					plural(n, "form gives", "forms give"), strings.Join(s.Content.FormsWithoutBasis, ", ")),
				Fix: "say both on the Forms screen",
			}}
		},
	},
	{
		ID:       "publish.schedule-overdue",
		Title:    "A scheduled publish has not fired",
		Severity: Medium,
		Controls: []string{"CM-3"},
		OWASP:    "",
		Why: "`quilzo serve` publishes each scheduled entry at its time " +
			"(schedule.in_server), and `quilzo schedule run` does where it does " +
			"not. An entry past its time means neither ran: the server was " +
			"down, it runs as an identity that may not publish, or the setting " +
			"is off and no timer calls the command. The failure is silent " +
			"otherwise: somebody arranged for a page to go out and it did not.",
		Check: func(s State) []Finding {
			if !s.Upkeep.Checked || s.Upkeep.OverdueEntries == 0 {
				return nil
			}
			n := s.Upkeep.OverdueEntries
			detail := fmt.Sprintf("%d scheduled %s due and did not fire",
				n, plural(n, "publish was", "publishes were"))
			// How long it has been waiting is what says whether this is a
			// timer that is late or a timer that does not exist.
			if s.Upkeep.OldestOverdue > time.Hour {
				detail += fmt.Sprintf("; the oldest has waited %s",
					roughly(s.Upkeep.OldestOverdue))
			}
			return []Finding{{Detail: detail, Fix: "start quilzo serve with a token that may publish, or run quilzo schedule run"}}
		},
	},
	{
		ID:       "content.accessibility-blocking",
		Title:    "Live content fails the accessibility gate",
		Severity: High,
		Controls: []string{"PL-4"},
		OWASP:    "",
		Why: "The gate is supposed to make this impossible, so a blocking " +
			"failure on live content means something was published around it — " +
			"an override, a direct ref move, or a path that does not run the " +
			"check.",
		Check: func(s State) []Finding {
			if s.Content.A11yUnchecked != "" {
				return []Finding{{
					Detail: "live content could not be checked for accessibility, so nobody knows whether it passes: " +
						s.Content.A11yUnchecked,
					Fix: "quilzo a11y --ref live",
				}}
			}
			if s.Content.BlockingA11y == 0 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d %s live, which means the publish gate was bypassed",
					s.Content.BlockingA11y, plural(s.Content.BlockingA11y, "blocking failure is", "blocking failures are")),
				Fix: "quilzo a11y --ref live",
			}}
		},
	},

	// -- exposure -----------------------------------------------------------

	{
		ID:       "expose.admin-public",
		Title:    "The admin interface is not on loopback",
		Severity: Critical,
		Controls: []string{"SC-7", "AC-17"},
		OWASP:    "A02:2025 Security Misconfiguration",
		Why: "The editing interface bound to a public address is reachable by " +
			"anyone who can route to it. Authentication is the only thing " +
			"between the internet and the content, which is one control where " +
			"there should be two.",
		Check: func(s State) []Finding {
			addr := s.Server.AdminAddr
			if addr == "" || isLoopback(addr) {
				return nil
			}
			sev := Critical
			detail := addr + " is reachable from outside this machine"
			if s.Server.AdminTLS || s.Server.BehindProxy {
				// Still exposed, but not also in cleartext.
				sev = High
				detail += " (TLS is terminated, so this is exposure rather than " +
					"interception)"
			}
			return []Finding{{
				Severity: sev,
				Resource: addr,
				Detail:   detail,
				Fix:      "quilzo serve --addr 127.0.0.1:8080  # and reach it over a tunnel",
			}}
		},
	},
	{
		ID:       "ext.unconfined",
		Title:    "Extensions run with the filesystem access of this account",
		Severity: High,
		Controls: []string{"AC-6", "SC-39", "CM-7"},
		OWASP:    "A08:2025 Software or Data Integrity Failures",
		Why: "An extension is third-party code in a subprocess. It gets an " +
			"empty environment and a timeout, and neither of those stops it " +
			"reading a file. Without a kernel sandbox it runs as this account " +
			"and can open the token store, the policy and the key file — so " +
			"registering one is equivalent to granting whoever wrote it " +
			"everything this process can read.",
		Check: func(s State) []Finding {
			// Nothing registered is not a finding. A store with no extensions
			// has no exposure, and reporting one would teach people that this
			// rule is noise.
			if !s.Ext.Checked || s.Ext.Registered == 0 {
				return nil
			}
			// Sandboxed but still able to reach the network is a smaller
			// finding than not sandboxed at all, and worth saying rather than
			// rounding to "confined". An extension that cannot read the token
			// store can still send whatever it was given.
			if s.Ext.Sandboxed {
				if !s.Ext.NetworkOpen {
					return nil
				}
				return []Finding{{
					Resource: fmt.Sprintf("%d %s", s.Ext.Registered, plural(s.Ext.Registered, "extension", "extensions")),
					Detail: "extensions are confined to a filesystem but not " +
						"to a network: this kernel cannot restrict outbound " +
						"connections (Landlock ABI 4 or later)",
					Fix: "run on Linux 6.7 or later, where outbound TCP is " +
						"denied as well; or do not register extensions you " +
						"would not let call out",
				}}
			}
			why := s.Ext.Why
			if why == "" {
				why = "this host cannot confine them"
			}
			return []Finding{{
				Resource: fmt.Sprintf("%d %s", s.Ext.Registered, plural(s.Ext.Registered, "extension", "extensions")),
				Detail: "extensions are not sandboxed: " + why +
					". They run with the filesystem access of the account " +
					"running this process, which includes the credential store",
				Fix: "run on Linux 5.13 or later, where extensions are " +
					"confined automatically; or run this process as an " +
					"account that owns nothing but the store it serves",
			}}
		},
	},
	{
		ID:       "expose.cleartext",
		Title:    "An interface serves cleartext over a network",
		Severity: Critical,
		Controls: []string{"SC-8", "SC-8(1)", "SC-23"},
		OWASP:    "A02:2025 Security Misconfiguration",
		Why: "A bearer token in a header over plain HTTP is a token anyone on " +
			"the path can read and replay. This is the failure that makes every " +
			"other credential control irrelevant.",
		Check: func(s State) []Finding {
			if s.Server.BehindProxy {
				return nil
			}
			var out []Finding
			if a := s.Server.AdminAddr; a != "" && !isLoopback(a) && !s.Server.AdminTLS {
				out = append(out, Finding{
					Resource: a,
					Detail: "the admin serves plain HTTP on " + a +
						"; API tokens travel in clear",
					Fix: "put it behind TLS, or bind to 127.0.0.1 and tunnel",
				})
			}
			if a := s.Server.PublicAddr; a != "" && !isLoopback(a) && !s.Server.PublicTLS {
				out = append(out, Finding{
					Severity: High, // no credentials here, but still tamperable
					Resource: a,
					Detail: "the public site serves plain HTTP on " + a +
						"; content can be modified in transit",
					Fix: "terminate TLS in front of it and set --behind-proxy",
				})
			}
			return out
		},
	},
	{
		ID:       "expose.file-mode",
		Title:    "A sensitive file is readable by other users",
		Severity: High,
		Controls: []string{"AC-3", "AC-6", "CM-5"},
		OWASP:    "A02:2025 Security Misconfiguration",
		Why: "Token hashes, the access policy and the audit log are all things " +
			"another local account should not be able to read or change. On a " +
			"shared host this is the whole boundary.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, f := range s.Files {
				if !f.Exists {
					continue
				}
				// Any bit set for group or other on a file this sensitive.
				if f.Mode&0o077 == 0 {
					continue
				}
				// Group read is the point for a file two accounts share: the
				// separated audit log is owned by the writer and read by the
				// CMS, which is not trusted to write it. Flagging that told an
				// operator to undo the deployment this program recommends.
				// Group *write* is still a finding, and so is anything for
				// other — sharing with one account is not sharing with the
				// machine.
				if f.SharedWithGroup && f.Mode&0o027 == 0 {
					continue
				}
				sev := High
				if f.Mode&0o022 != 0 {
					sev = Critical // writable by someone else entirely
				}
				out = append(out, Finding{
					Severity: sev,
					Resource: f.Path,
					Detail: fmt.Sprintf("%s is mode %04o (%s)",
						f.Path, f.Mode&0o7777, f.Description),
					Fix: fmt.Sprintf("chmod 600 %s", f.Path),
				})
			}
			return out
		},
	},

	{
		ID:       "policy.unreadable",
		Title:    "The organisation's policy cannot be read",
		Severity: High,
		Controls: []string{"CM-6", "CM-3"},
		OWASP:    "A02:2025 Security Misconfiguration",
		Why: "The declared NIST parameters are the floor under the settings " +
			"they govern. A policy nobody can read is still in force — every " +
			"setting it governs refuses changes — but nobody can say what it " +
			"requires, and upkeep cannot hold the settings to it.",
		Check: func(s State) []Finding {
			if s.Parameters.Unreadable == "" {
				return nil
			}
			return []Finding{{Detail: "parameters.json: " + s.Parameters.Unreadable,
				Fix: "restore parameters.json from a backup; quilzo policy show says when it reads again"}}
		},
	},
	{
		ID:       "policy.unmet",
		Title:    "A setting is below the organisation's policy",
		Severity: High,
		Controls: []string{"CM-6", "AC-7", "AC-12", "AC-2(5)", "IA-5"},
		OWASP:    "A02:2025 Security Misconfiguration",
		Why: "A declared parameter is what an assessor checks this deployment " +
			"against. Nothing here can set a value below it, so a setting " +
			"under it was written into the file by hand or set before the " +
			"policy was declared; upkeep raises it, and until then the " +
			"deployment does not do what the organisation says it does.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, g := range s.Parameters.Unmet {
				out = append(out, Finding{Resource: g.Setting,
					Detail: fmt.Sprintf("%s = %s, below %s, which the organisation declared as %q",
						g.Setting, g.Value, g.Param, g.Declared),
					Fix: "quilzo policy show  # upkeep raises it within the hour"})
			}
			return out
		},
	},
	{
		ID:       "policy.approved-alone",
		Title:    "A policy value was approved by the administrator who proposed it",
		Severity: Medium,
		Controls: []string{"AC-5", "CM-3"},
		Why: "Changing the organisation's policy takes two administrators. A " +
			"deployment with one may adopt its own proposal, and that is " +
			"allowed rather than locking the policy forever — but it is one " +
			"person's decision, and stays reported until a second " +
			"administrator exists and declares it again.",
		Check: func(s State) []Finding {
			if len(s.Parameters.Alone) == 0 {
				return nil
			}
			return []Finding{{Detail: "declared by one administrator alone: " + strings.Join(s.Parameters.Alone, ", "),
				Fix: "grant a second administrator, and have them approve the same values again"}}
		},
	},
	{
		ID:       "config.weakened",
		Title:    "A setting is running weaker than its default",
		Severity: Medium,
		Controls: []string{"CM-6", "CM-7"},
		OWASP:    "A02:2025 Security Misconfiguration",
		Why: "Every setting here can be changed, and some of them cost " +
			"security when they are. Refusing to allow those would only mean " +
			"they get changed somewhere this cannot see. Allowing them " +
			"quietly would mean nobody can tell a considered decision from an " +
			"accident. So they are allowed, with a reason, and reported here " +
			"until the reason lapses or the value goes back.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, wk := range s.Weakened {
				f := Finding{
					Resource: wk.Key,
					Detail:   wk.Key + " = " + wk.Value + ": " + wk.Why,
					Fix: "quilzo config unset " + wk.Key +
						"  # or renew the acceptance",
				}
				switch {
				case !wk.Accepted:
					// Nobody wrote down why. That is the case worth raising:
					// a weakened setting with a reason is a decision, and one
					// without is indistinguishable from a mistake.
					f.Severity = High
					f.Detail += " — with no recorded reason, so this cannot be " +
						"told apart from an accident"
					f.Fix = "quilzo config set " + wk.Key + " " + wk.Value +
						" --accept-risk \"why\"  # or unset it"
				case wk.Expired:
					f.Severity = High
					f.Detail += " — accepted by " + wk.By + " (" + wk.Reason +
						"), and that acceptance has lapsed"
					f.People = []string{wk.By}
				default:
					f.Detail += " — accepted by " + wk.By + ": " + wk.Reason
					f.People = []string{wk.By}
				}
				out = append(out, f)
			}
			return out
		},
	},

	// -- agents -------------------------------------------------------------

	{
		ID:       "agent.write-without-role",
		Title:    "An agent operation changes state with no role requirement",
		Severity: Critical,
		Controls: []string{"AC-3", "AC-6"},
		OWASP:    "A01:2025 Broken Access Control",
		Why: "Any client that can reach the MCP server can invoke it. An " +
			"operation that writes without declaring a required role is " +
			"unauthenticated write access wearing a tool name.",
		Check: func(s State) []Finding {
			var out []Finding
			for _, op := range s.Agents.WriteOpsWithoutRole {
				out = append(out, Finding{
					Resource: op,
					Detail:   op + " writes but declares no NeedsRole",
					Fix:      "set NeedsRole on the operation registration",
				})
			}
			return out
		},
	},
	{
		ID:       "agent.shared-human-credential",
		Title:    "An agent authenticates as a person",
		Severity: High,
		Controls: []string{"AC-2", "AU-3", "IA-2"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "When a model uses a person's token, the audit log records a " +
			"human doing things a human did not do. Attribution is the thing " +
			"the log exists for, and this destroys it silently.",
		Check: func(s State) []Finding {
			if !s.Agents.Enabled || s.Tokens == nil {
				return nil
			}
			// A person is somebody who signs in as themselves: who holds a
			// passkey here, or a token or session recorded as their own
			// (auth.Token's Person). Not whoever holds a binding, which
			// every principal does, a program's own included: the svc-
			// principal this finding's fix recommended was a person too,
			// and following the fix did not clear it.
			people := map[string]bool{}
			for _, who := range s.Passkeys {
				people[strings.ToLower(who)] = true
			}
			for _, t := range s.Tokens.Tokens {
				if t.Person() {
					people[strings.ToLower(t.Principal)] = true
				}
			}
			var out []Finding
			for _, t := range s.Tokens.Tokens {
				if t.Revoked || t.Expired(s.Now) || t.IsSession() {
					continue
				}
				if !people[strings.ToLower(t.Principal)] {
					continue
				}
				// A program's token by its record, whatever it is called:
				// the name was all this looked at, so a token with "mcp"
				// in it was an agent's and the same program's named
				// "nightly" was nobody's. A token whose kind was never
				// recorded is still judged by a name that says it is an
				// agent's, as it was, since there is nothing else to judge
				// it by.
				switch t.Kind {
				case auth.KindPerson:
					continue
				case "":
					if t.Person() || (!strings.Contains(strings.ToLower(t.Name), "mcp") &&
						!strings.Contains(strings.ToLower(t.Name), "agent")) {
						continue
					}
				}
				// The person by the token's id, as token.admin-role names
				// them: the finding is that a person's name is on an
				// agent's credential, and it put the name in clear.
				//
				// The program's own principal first, which the token
				// needs a grant to act as, and this one revoked: issuing
				// another and leaving this working cleared nothing.
				//
				// With no more than a publisher's role, and on the path
				// the token reached. It was the token's own role over the
				// whole site, so for an administrator's token the fix made
				// a second administrator of everything, holding a
				// program's administrator's token that token.admin-role
				// reported at once.
				role, on := t.Role, onFlag(t.Resource)
				if role == auth.RoleAdmin {
					role = auth.RolePublisher
				}
				fix := "quilzo auth grant svc-HOLDER " + string(role) + on + "; quilzo token issue " + t.Name +
					" --principal svc-HOLDER --role " + string(role) + on + "; quilzo token revoke " + t.ID +
					"  # a principal of its own, which no person signs in as; if it is HOLDER's own, " +
					"issue it again with --person, and revoke this one"
				// And, as token.admin-role's fix does, an administrator's
				// token of the holder's own first, when this was the one
				// they administered with: revoking it left them none.
				if t.Role == auth.RoleAdmin && !ownAdminToken(s, t.Principal, t.Resource) {
					fix = "quilzo token issue HOLDER-cli --principal HOLDER --role admin" + on + " --person; " + fix +
						"; the first is HOLDER's own, to administer from the command line with once this one is revoked"
				}
				out = append(out, Finding{
					Resource: t.ID,
					Detail:   fmt.Sprintf("%s is a program's token and authenticates as its holder, who signs in here as a person", t.Name),
					Fix:      fix,
				})
			}
			return out
		},
	},

	{
		ID:       "audit.writer-not-separated",
		Title:    "The CMS writes its own audit log",
		Severity: Medium,
		Controls: []string{"AU-9", "AU-9(4)", "AC-5"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "When the process that publishes content is the process that " +
			"writes the record of it, anything that can execute code as the CMS " +
			"can rewrite what it did — a template bug, a dependency, a mistake " +
			"in this program. A separate writer moves that requirement to root. " +
			"It does not stop root, and nothing running on the machine can; what " +
			"stops root's rewrite being deniable is a published tree head.",
		Check: func(s State) []Finding {
			state, supplied := s.Extra["log_writer"]
			if !supplied {
				return nil
			}
			switch state {
			case "separated":
				return nil
			case "unreachable":
				return []Finding{{
					// Its own title: under the rule's, a writer that is
					// stopped read as the CMS writing its own log, of a
					// log the CMS cannot open.
					Title:    "The audit log's writer is not answering",
					Severity: High,
					Detail: "a log writer is configured and not answering, so " +
						"actions are being taken and not recorded",
					Fix: "start it: quilzo logd",
				}}
			}
			return []Finding{{
				Detail: "the CMS opens the audit log directly, so code " +
					"execution as this account is enough to rewrite it",
				Fix: "run `quilzo logd` as an account that owns the log file",
			}}
		},
	},
	{
		ID:       "audit.no-published-head",
		Title:    "The audit log has never been committed to anywhere else",
		Severity: High,
		Controls: []string{"AU-9", "AU-9(2)", "AU-10"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "A hash chain proves nobody edited the log without also editing " +
			"every entry after it. It does not stop somebody who can edit the " +
			"whole file, which on this machine is anybody with root — including " +
			"whoever would most want to. What fixes history is a commitment " +
			"published somewhere they do not control: a tree head exported to a " +
			"SIEM, handed to an auditor, or anchored to Bitcoin. Until one " +
			"exists, the log is evidence only to people who already trust the " +
			"machine it is on.",
		Check: func(s State) []Finding {
			if len(s.Audit) < 10 {
				return nil
			}
			// An absent key means the caller did not look, which is different
			// from looking and finding none. Reporting the first as the second
			// is how a scanner produces a finding about something it never
			// checked — the failure this package is built to avoid.
			raw, supplied := s.Extra["published_heads"]
			if !supplied {
				return nil
			}
			if raw != "" && raw != "0" {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf("%d entries and no head has ever been "+
					"published", len(s.Audit)),
				Fix: "quilzo auditlog anchor  # or `auditlog head --save` and " +
					"export it",
			}}
		},
	},
	{
		ID:       "audit.head-is-stale",
		Title:    "The published log head is far behind",
		Severity: Medium,
		Controls: []string{"AU-9", "AU-10"},
		OWASP:    "A09:2025 Security Logging and Alerting Failures",
		Why: "A published head only fixes the history behind it. Everything " +
			"since is protected by the chain alone, which is to say by nothing " +
			"an administrator could not undo. The gap between the last published " +
			"head and the current log is the window in which entries can still " +
			"be quietly rewritten.",
		Check: func(s State) []Finding {
			published := atoiSafe(s.Extra["published_head_size"])
			if published == 0 || len(s.Audit) == 0 {
				return nil
			}
			gap := len(s.Audit) - published
			if gap < 500 {
				return nil
			}
			return []Finding{{
				Detail: fmt.Sprintf(
					"%d entries have been written since the last published head, "+
						"and none of them is fixed by anything outside this "+
						"machine", gap),
				Fix: "quilzo auditlog anchor",
			}}
		},
	},

	// -- evidence -----------------------------------------------------------

	{
		ID:       "evidence.unstamped",
		Title:    "The live site has no timestamp",
		Severity: Low,
		Controls: []string{"AU-8", "AU-10"},
		OWASP:    "",
		Why: "Without a timestamp there is no way to prove what the site said " +
			"on a date. That matters for regulated claims, prices and terms — " +
			"and it only helps if it was taken at the time, not afterwards.",
		Check: func(s State) []Finding {
			if s.Content.PublishedAt == 0 {
				return nil
			}
			if s.Content.LastTimestamped >= s.Content.PublishedAt {
				return nil
			}
			return []Finding{{
				Detail: "the current live content has never been timestamped",
				Fix:    "quilzo timestamp stamp",
			}}
		},
	},
}

func isLoopback(addr string) bool {
	host := addr
	if i := strings.LastIndex(addr, ":"); i > 0 {
		host = addr[:i]
	}
	host = strings.Trim(host, "[]")
	switch host {
	case "127.0.0.1", "::1", "localhost", "":
		return true
	}
	// An empty host with a port ("":8080" or ":8080") binds every interface,
	// which is the case this rule most needs to catch.
	return strings.HasPrefix(host, "127.")
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	out := in[:0]
	for _, v := range in {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	sort.Strings(out)
	return out
}

// atoiSafe reads a count from the caller-supplied Extra map, treating anything
// unparseable as absent rather than as zero-with-confidence.
func atoiSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// roughly renders a duration the way somebody would say it.
//
// A finding that says "waited 172h13m4s" makes the reader do arithmetic to
// learn the thing the finding exists to tell them, which is whether this is a
// late timer or no timer at all.
func roughly(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours())/24)
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	default:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	}
}

// short is a definition's digest as people compare them: its first twelve.
func short(digest string) string {
	if len(digest) > 12 {
		return digest[:12]
	}
	return digest
}

// ownAdminToken reports whether who holds an administrator's token
// recorded as their own (auth.Token's Kind) that reaches resource: one to
// administer it from the command line with, once a program's is revoked.
//
// Over the same path, not the whole site alone: for an administrator's
// token over /blog, one of their own over /blog was not counted, and the
// fix gave them another over everything.
func ownAdminToken(s State, who, resource string) bool {
	for _, t := range s.Tokens.Tokens {
		if !t.Revoked && !t.Expired(s.Now) && !t.IsSession() && t.Role == auth.RoleAdmin &&
			t.Kind == auth.KindPerson && strings.EqualFold(t.Principal, who) && auth.Covers(t.Resource, resource) {
			return true
		}
	}
	return false
}

// onFlag is the --on a command in a token's fix carries, so that what it
// grants and issues reaches what the token it replaces reached and no
// more. Without it a program's token over /blog was replaced by a grant and
// a token over the whole site.
func onFlag(resource string) string {
	if resource == "" || resource == "/" {
		return ""
	}
	return " --on " + resource
}
