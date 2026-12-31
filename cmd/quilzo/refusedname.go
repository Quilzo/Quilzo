// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import "strings"

// refusedAs is the action each command records, where it is not the
// command's own words with dots between them.
//
// A command refused for want of a right was recorded under the words typed:
// "token issue" denied beside "token.issue" given, and "auth grant" beside
// "auth.granted", so an alert on refused token.issue saw nothing. The words
// were also whatever came second, so a command that takes a name and no
// subcommand put a person's name in the action, which the log keeps in clear.
var refusedAs = map[string]string{
	"add":                     "content.add",
	"agent cancel":            "agent.canceled",
	"agent trigger":           "agent.changed",
	"agent withdraw":          "agent.withdrawn",
	"assistant embed":         "assistant.embedded",
	"assistant eval":          "assistant.evaluated",
	"assistant gaps":          "assistant.gaps.read",
	"auditlog witness add":    "auditlog.witness.added",
	"auditlog witness remove": "auditlog.witness.removed",
	"auditlog witness run":    "auditlog.witnessed",
	"auth deny":               "auth.denied",
	"auth enrol":              "enrol.issued",
	"auth grant":              "auth.granted",
	"backup create":           "backup.created",
	"booking cancel":          "booking.cancelled",
	"booking pause":           "booking.setup",
	"booking resume":          "booking.setup",
	"connect revoke":          "connect.revoked",
	"decide ask":              "decide.asked",
	"decide eval":             "decider.evaluated",
	"decide recheck":          "decider.rechecked",
	"engagement issue":        "engagement.issued",
	"engagement open":         "engagement.opened",
	"feature approve":         "feature.approved",
	"feature decline":         "feature.declined",
	"feature install":         "feature.installed",
	"feature propose":         "feature.proposed",
	"feature remove":          "feature.removed",
	"feature request":         "feature.requested",
	"integration pin":         "integration.pinned",
	"lang review":             "lang.reviewed",
	"lock":                    "lock.claim",
	"mail test":               "mail.tested",
	"meeting accept":          "meeting.accepted",
	"meeting confirm":         "meeting.confirmed",
	"meeting decline":         "meeting.declined",
	"meeting erase":           "meeting.erased",
	"meeting hand":            "meeting.handed",
	"meeting import":          "meeting.imported",
	"meeting remove":          "meeting.removed",
	"member disable":          "member.disabled",
	"member enable":           "member.enabled",
	"member invite":           "member.invited",
	"member remove":           "member.removed",
	"memory confirm":          "memory.confirmed",
	"memory delete":           "memory.deleted",
	"memory edit":             "memory.edited",
	"memory expire":           "memory.expired",
	"memory forget":           "memory.forgotten",
	"move":                    "content.move",
	"newsletter add":          "newsletter.added",
	"newsletter dismiss":      "newsletter.dismissed",
	"newsletter remove":       "newsletter.removed",
	"pay disable":             "pay.disabled",
	"pay enable":              "pay.enabled",
	"pay orders":              "pay.orders.read",
	"pay sync":                "pay.synced",
	"pending approve":         "dual.approved",
	"pending decline":         "dual.declined",
	"pending redeem":          "dual.redeemed",
	"pending withdraw":        "dual.withdrawn",
	"policy approve":          "policy.approved",
	"policy decline":          "policy.declined",
	"policy propose":          "policy.proposed",
	"policy withdraw":         "policy.withdrawn",
	"profile apply":           "profile.applied",
	"provenance review":       "provenance.reviewed",
	"records add":             "records.write",
	"redirect add":            "redirect.added",
	"redirect remove":         "redirect.removed",
	"research add":            "research.added",
	"research cite":           "research.cited",
	"research claim":          "research.claimed",
	"research plan":           "research.planned",
	"research quote":          "research.quoted",
	"research register":       "research.registered",
	"review close":            "review.closed",
	"review link":             "review.link.created",
	"review require":          "review.policy",
	"review start":            "review.started",
	"review unlink":           "review.link.revoked",
	"scim map":                "scim.mapped",
	"scim token":              "scim.token-made",
	"scim unmap":              "scim.unmapped",
	"share":                   "share.created",
	"share revoke":            "share.revoked",
	"shield judge":            "shield.judged",
	"shield lift":             "shield.lifted",
	"shield repair":           "shield.repaired",
	"signals connect":         "signals.connected",
	"signals disconnect":      "signals.disconnected",
	"signals verify":          "signals.verify-asked",
	"site fill":               "site.filled",
	"site import":             "site.imported",
	"spend grant":             "spend.granted",
	"spend revoke":            "spend.revoked",
	"trust add":               "trust.added",
	"trust remove":            "trust.removed",
}

// recordsAs is the first word of what a command records, where it is
// neither the command nor the spelling its help uses.
var recordsAs = map[string]string{"integrations": "integration", "terms": "taxonomy"}

// refusedName is the action a refused command is recorded under: the one it
// records when it is let through, so an act has one name in the log. Only
// words the help offers are read from the line, since what follows them is
// a page, a person or a secret somebody mistyped.
func refusedName(cmd string, args []string) string {
	if primary, ok := helpAliases[cmd]; ok {
		cmd = primary
	}
	path := []string{cmd}
	for _, a := range args {
		offered := false
		for _, w := range helpSubcommandsOf(path) {
			offered = offered || w == a
		}
		if !offered && !(cmd == "records" && recordVerbs[a]) {
			// A collection's name comes before the verb.
			if cmd == "records" && len(path) == 1 && !strings.HasPrefix(a, "-") {
				continue
			}
			break
		}
		if path = append(path, a); len(path) == 3 {
			break
		}
	}
	if as, ok := recordsAs[cmd]; ok {
		path[0] = as
	}
	for n := len(path); n > 0; n-- {
		if as, ok := refusedAs[strings.Join(path[:n], " ")]; ok && (n == len(path) || n > 1) {
			return as
		}
	}
	return strings.Join(path, ".")
}
