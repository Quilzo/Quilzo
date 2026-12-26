// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package decidetest answers a decider's asks as a model told how does,
// for tests of what asks deciders.
package decidetest

import (
	"regexp"
	"strings"

	"github.com/quilzo/quilzo/internal/decide"
	"github.com/quilzo/quilzo/internal/lazyre"
)

var reMark = lazyre.New(regexp.QuoteMeta(decide.MarkSaid) + `([0-9a-f]+)`)

// Marked is a decider's answers, a JSON object, carrying back the mark the
// ask in prompt gave, as a model is told to: a reply without it is not
// counted as an answer to that ask.
func Marked(prompt, answers string) string {
	m := reMark.FindStringSubmatch(prompt)
	if m == nil || !strings.HasPrefix(strings.TrimSpace(answers), "{") {
		return answers
	}
	return strings.Replace(answers, "{", `{"mark": "`+m[1]+`", `, 1)
}
