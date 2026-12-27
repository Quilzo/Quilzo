// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package unfence takes the code fence off what a model wrote.
//
// Asked for JSON alone, most models set it in a fence now and then. That much
// is undone, in this one place, and nothing else is: with words before the
// fence or after it the answer is left as it came, and does not read as JSON.
// A checker that answers "supported" and goes on to say why it is not has not
// answered.
package unfence

import "strings"

// All is s without the fence around the whole of it, or s where there is none.
func All(s string) string {
	s = strings.TrimSpace(s)
	in, ok := strings.CutPrefix(s, "```")
	if !ok {
		return s
	}
	if in, ok = strings.CutSuffix(in, "```"); !ok {
		return s
	}
	// What follows the mark names what is in the fence.
	in = strings.TrimLeft(in, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	return strings.TrimSpace(in)
}
