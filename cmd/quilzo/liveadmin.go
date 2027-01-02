// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"path/filepath"

	"github.com/quilzo/quilzo/internal/lookout"
	"github.com/quilzo/quilzo/internal/meeting"
)

// looks is where the store keeps what an open screen is about, by the topic
// the admin calls it (internal/admin/live.go). The admin looks there while
// the screen is open and draws it again when something has changed, whoever
// changed it: the site, a job or a command is another program.
func looks(root string) func(topic string) []lookout.Path {
	in := func(parts ...string) lookout.Path {
		return lookout.Path{Path: filepath.Join(append([]string{root}, parts...)...)}
	}
	below := func(dir string, deep int) lookout.Path { return lookout.Path{Path: dir, Deep: deep} }
	topics := map[string][]lookout.Path{
		// Pages and records: both are what the draft points at.
		"draft": {in("refs")},
		"runs":  {below(agentRunsDir(root), 0)},
		"evals": {below(agentEvalRunsDir(root), 0), below(evalsDir(root), 2)},
		// What approvals are gathered from beside runs and the draft
		// (waitingSources).
		"waiting": {below(gatewayDir(root), 0), {Path: dualStore(root).Path}, below(filepath.Join(featuresDir(root), "pending"), 0),
			{Path: proposalsPath(root)}, below(filepath.Join(newsletterDir(root), "issues"), 0), below(memoryStore(root).Dir, 0),
			below(meeting.At(root).Dir, 0), below(memberDataDir(root), 2)},
		"events": {{Path: eventsDir(root), Deep: 1, Files: true}},
		// A message is added to the end of its conversation's file.
		"chats":    {{Path: handoffDir(root), Deep: 1, Files: true}},
		"messages": {{Path: formsPath(root)}, below(submissionDir(root), 1)},
		"bookings": {{Path: bookingSetupPath(root)}, below(bookingsDir(root), 1)},
		// The folder, and each below it: a step leaves no file with a new name.
		"orders": {{Path: ordersDir(root), Deep: 1, Files: true}},
		"kept":   {below(memberDataDir(root), 2)},
	}
	return func(topic string) []lookout.Path { return topics[topic] }
}
