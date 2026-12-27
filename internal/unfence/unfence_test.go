// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package unfence

import "testing"

func TestOnlyAFenceAroundTheWholeOfItIsTakenOff(t *testing.T) {
	for in, want := range map[string]string{
		`{"a":1}`:                          `{"a":1}`,
		" {\"a\":1}\n":                     `{"a":1}`,
		"```json\n{\"a\":1}\n```":          `{"a":1}`,
		"```\n{\"a\":1}\n```  \n":          `{"a":1}`,
		"```JSON{\"a\":1}```":              `{"a":1}`,
		"Here:\n```json\n{\"a\":1}\n```":   "Here:\n```json\n{\"a\":1}\n```",
		"```json\n{\"a\":1}\n```\nNot so.": "```json\n{\"a\":1}\n```\nNot so.",
		"```json\n{\"a\":":                 "```json\n{\"a\":",
		"```json\n{\"a\":\"```\"}\n```":    "{\"a\":\"```\"}",
		"":                                 "", "```": "```", "``````": "",
	} {
		if got := All(in); got != want {
			t.Errorf("%q gives %q, not %q", in, got, want)
		}
	}
}
