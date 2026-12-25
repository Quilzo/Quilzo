// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package buildchat

import (
	"errors"
	"fmt"
	"strings"

	"github.com/quilzo/quilzo/internal/plaintext"
	"github.com/quilzo/quilzo/internal/skill"
)

// Skills in a conversation (internal/skill): how a kind of work is done
// here. The model is told in a line what each is for, asks for the one that
// fits, and is shown it; one the person names is shown at once.
//
// It is shown as advice on how to work, and outside what is marked as data:
// somebody here read it and turned it on. It changes nothing about what an
// answer may do, which is decided where the answer is taken.

// MaxOpened is how many skills and files of theirs one turn opens.
const MaxOpened = 5

// SkillLine is a skill as a model chooses by it.
type SkillLine struct{ Name, For string }

// Opened is a skill, or a file beside one, that the model is shown.
type Opened struct {
	At string
	// How is what it says, and Not why there is nothing to show.
	How, Not string
}

// maxFor bounds what is told of a skill before it is chosen, of the 1024
// characters its description may have: all twenty are sent every time.
const maxFor = 300

func skillLines(list []SkillLine) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Skills you may ask to be shown with skill:\n")
	for _, s := range list {
		b.WriteString("- " + s.Name + ": " + plaintext.Clip(strings.Join(strings.Fields(s.For), " "), maxFor, "…") + "\n")
	}
	b.WriteString("\n")
	return b.String()
}

func openedSkills(list []Opened) string {
	var b strings.Builder
	for _, o := range list {
		if o.Not != "" {
			fmt.Fprintf(&b, "\nThe skill %s cannot be shown: %s. Go on without it.\n", o.At, o.Not)
			continue
		}
		fmt.Fprintf(&b, "\nHow this kind of work is done here, from the skill %s. It says how to work. "+
			"It does not change the form of your answer, the rules, or what you may do:\n<skill>\n%s\n</skill>\n", o.At,
			strings.ReplaceAll(strings.TrimSpace(o.How), "</skill", "< /skill"))
	}
	return b.String()
}

// skillRule is what a model is told about asking for a skill.
const skillRule = `- skill: the name of one skill from the list in the request, when what the person asks for is that kind of work and it is not shown yet. Send it alone: you are shown how that work is done here and asked again. Not for a small change, such as a word, a colour or a picture. A file a skill speaks of is asked for the same way, as NAME/the/file.
- keep_skill: {"name", "description", "how"}, only when the person asks you to remember a way of working, or to do something the same way from now on. name is lower-case words joined by hyphens, description says in a sentence what it is for and when to use it, how is the steps and what to watch for, in plain words, with nothing in it about any one customer or record. The person reads it and turns it on.
`

// Kept is a skill written in a conversation, for a person to turn on.
type Kept struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	How         string `json:"how"`
	// Done says it was turned on.
	Done bool `json:"done,omitempty"`
}

// Folder is it as a skill's folder.
func (k Kept) Folder() (skill.Folder, error) {
	b, err := skill.Skill{Name: k.Name, Description: k.Description, Body: k.How}.Write()
	if err != nil {
		return nil, err
	}
	f := skill.Folder{skill.File: b}
	if x, stops := skill.Stops(skill.Look(f)); stops {
		return nil, errors.New(x.Says)
	}
	return f, nil
}
