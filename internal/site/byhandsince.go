// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package site

import (
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/collab"
	"github.com/quilzo/quilzo/internal/store"
)

// handReach is how many saves back ByHandSince looks.
const handReach = 200

// ByHandSince is whether a page of commit came from the content it had once,
// was, by changes somebody made by hand in the editor, or by filling in what
// they were asked, and by nothing else.
//
// Who wrote a page is written down after it is saved, and a computer that loses
// its power in between, or whose disk is full by then, has saved a page that
// nobody accounts for. What each
// such change was is in its commit all the same. Anything else on the way, a
// model's change, a package, something taken back, is not answered for here.
func ByHandSince(s *store.Store, commit, page, was string) bool {
	for range handReach {
		now, err := PageIDsAt(s, commit)
		if err != nil {
			return false
		}
		if now[page] == was {
			return was != ""
		}
		c, err := s.GetCommit(commit)
		if err != nil || len(c.Parents) != 1 {
			return false
		}
		before, err := PageIDsAt(s, c.Parents[0])
		if err != nil {
			return false
		}
		if before[page] != now[page] && (collab.MachineWrote(c.Message) || c.Meta[undoes] != "" || c.Meta[redoes] != "" ||
			!slices.Contains(strings.Split(c.Meta[didOn]+"\n"+c.Meta[filledOn], "\n"), page)) {
			return false
		}
		commit = c.Parents[0]
	}
	return false
}
