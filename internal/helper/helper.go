// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package helper is a computer that helps a Quilzo running where there is no
// computer: on the owner's own account at a platform, which cannot run a
// command, open a browser, or reach a model at home.
//
// The same Quilzo on the owner's computer does it. The computer calls out,
// over https, and asks whether there is something to do (Line); the online
// Quilzo, called the office here, holds the answer until there is (Hub). So no
// door opens at home, and a computer is found by nobody.
//
// # Who is believed
//
// The two are joined with a code, shown once in the office and typed at the
// computer, which makes a key for this pair and keeps it. Every request after
// that is signed with it (internal/httpsig), and each signature is good once.
// The computer knows the office by its address and certificate.
//
// The office is not believed about what it may ask. What the computer does for
// it was ticked at the computer, is kept there, and is looked at there for
// every job, so an office somebody has taken over can do what was ticked and
// no more. Nor is the computer believed: what it answers is bounded, and is
// read as a page on the web is, as something somebody wrote and never as an
// instruction.
//
// A job has a number that only rises, and a time after which it is not begun.
// The computer does none it has seen, and the office takes one answer to each.
package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// What a computer may be let do.
const (
	Commands = "commands"
	Internet = "internet"
	Browser  = "browser"
	Desktop  = "desktop"
	Models   = "models"
	Evolve   = "evolve"
)

// Thing is one of them, in the words both screens and the command use.
type Thing struct {
	ID, Name, Means string
	// Doing finishes "may not ...", for a refusal.
	Doing string
}

// Things are all of them, in the order they are shown.
var Things = []Thing{
	{Commands, "Run commands", "In a closed box with a folder of its own. It sees no other file of yours.", "run commands"},
	{Internet, "Let its commands use the internet", "Only the sites a job names, and nothing on your own network.", "let its commands use the internet"},
	{Browser, "Use a browser", "One of its own, apart from yours: it is signed in to nothing and sees nothing on your network.", "use a browser"},
	{Desktop, "Use a desktop", "One of its own, in a machine made for it. Never the one in front of you.", "use a desktop"},
	{Models, "Ask the models on this computer", "What the assistant is asked goes to a model running here.", "ask its models"},
	{Evolve, "Improve programs by trying them", "Many small runs in the closed box, with a model you connected here.", "improve programs"},
}

// thing is one by its id.
func thing(id string) Thing {
	for _, t := range Things {
		if t.ID == id {
			return t
		}
	}
	return Thing{ID: id, Name: id, Doing: "do that"}
}

// Known are the ids among may that are things, in order, each once.
func Known(may []string) []string {
	var out []string
	for _, t := range Things {
		if slices.Contains(may, t.ID) {
			out = append(out, t.ID)
		}
	}
	return out
}

// Named are things by their names, for a sentence.
func Named(may []string) string {
	var out []string
	for _, id := range Known(may) {
		out = append(out, strings.ToLower(thing(id).Name[:1])+thing(id).Name[1:])
	}
	if len(out) == 0 {
		return "nothing yet"
	}
	return strings.Join(out, ", ")
}

// The addresses the computer asks at, under the office's own.
const (
	Paths      = "/computer/line/"
	JoinPath   = Paths + "join"
	NextPath   = Paths + "next"
	AnswerPath = Paths + "answer"
	PagePath   = Paths + "page"
	LeavePath  = Paths + "leave"
)

// Bounds. A job and an answer may carry a picture or a long conversation; what
// either says beyond that is not read.
const (
	MaxBody = 8 << 20
	MaxName = 60
	// MaxComputers is how many may be joined, and maxQueued how many jobs one
	// is given at once.
	MaxComputers = 8
	maxQueued    = 16
)

// How often a computer asks. The free plan of the platform the office runs on
// gives 100,000 requests and 13,000 GB-s of memory a day, for everything the
// site does, and the office has 0.128 GB, paid for while it is up.
//
//   - Nobody there: a computer asks once in Rest, 720 times a day, which is 0.7%
//     of the requests. cloud/office.js answers those itself and leaves the
//     program put away, so each is up for some milliseconds. Were every one
//     charged ten seconds, the longest the platform waits before it stops
//     counting, that is 920 GB-s, or 7%.
//   - Somebody there, or a run using the computer: the office is up for them
//     already, and a question held for Hold costs a request and no more, 144 an
//     hour.
//   - Holding goes on for After once they have gone or the run's last job is
//     done, which costs 38 GB-s each time: 24 of them a day are 7%.
const (
	Rest  = 2 * time.Minute
	Hold  = 25 * time.Second
	After = 5 * time.Minute
)

const (
	// pickUp is how long a job waits for a computer that may be resting, and
	// how long after that it may still be begun.
	pickUp = Rest + 30*time.Second
	// quiet is how long a computer that is doing something may say nothing
	// before it is taken to be asleep or cut off.
	quiet = 75 * time.Second
	// MaxLong is the longest one job may take.
	MaxLong = 40 * time.Minute
)

// Kinds of job. What each carries is between the two ends (cmd/quilzo).
const (
	Act    = "act"    // one step of a run: a command, a page, a file
	Weigh  = "weigh"  // whether a step waits for a person, and why
	End    = "end"    // a run is over: its browser and folder are let go
	Model  = "model"  // one request to a model server on the computer
	Look   = "look"   // pages of the site, drawn in the computer's browser
	Search = "evolve" // a program improved against a test of it
)

// Job is one thing asked of a computer.
type Job struct {
	N int64 `json:"n"`
	// By is when it is not begun any more, by the office's clock, and Long how
	// many seconds it may take.
	By   time.Time       `json:"by"`
	Long int             `json:"long"`
	Kind string          `json:"kind"`
	In   json.RawMessage `json:"in,omitempty"`
}

// asking is what a computer says when it asks for work: the highest number it
// has taken, and those it is still doing.
type asking struct {
	Last  int64    `json:"last"`
	Doing []int64  `json:"doing,omitempty"`
	May   []string `json:"may"`
}

// given is what it is answered.
type given struct {
	Jobs []Job `json:"jobs,omitempty"`
	// Stop are jobs nobody waits for any more.
	Stop []int64 `json:"stop,omitempty"`
	// Wait is how many seconds to be away for; none is to ask again at once.
	Wait int       `json:"wait,omitempty"`
	Now  time.Time `json:"now,omitzero"`
}

// answer is what came of a job.
type answer struct {
	N   int64           `json:"n"`
	Out json.RawMessage `json:"out,omitempty"`
	Err string          `json:"err,omitempty"`
}

// joining is a computer asking to be joined. With no key it asks only what the
// code is for.
type joining struct {
	Code string   `json:"code"`
	Key  []byte   `json:"key,omitempty"`
	Name string   `json:"name,omitempty"`
	May  []string `json:"may,omitempty"`
}

// Office is what a code is for: the online Quilzo it was made at.
type Office struct {
	Site string `json:"site"`
	// ID is what the computer is known by there, once it is joined.
	ID string `json:"id,omitempty"`
}

// refusal is what the office says when it does not answer.
type refusal struct {
	Error string `json:"error"`
	// Gone says this pair is over, and Again that the same thing, signed anew
	// by the clock in Now, may be taken.
	Gone  bool      `json:"gone,omitempty"`
	Again bool      `json:"again,omitempty"`
	Now   time.Time `json:"now,omitzero"`
}

// ErrNone is a job for a computer where none is joined.
var ErrNone = errors.New("this needs your computer. Join it in Settings, under Your computer")

// ErrGone is a computer that was taken away, at either end.
var ErrGone = errors.New("this computer is not joined any more")

// NotLet is a job for something no joined computer may do.
type NotLet struct{ Need string }

func (e NotLet) Error() string {
	return fmt.Sprintf("your computer is joined, and may not %s. That is chosen on the computer itself, under Your computer", thing(e.Need).Doing)
}

// NoAnswer is a computer that did not take a job, or went quiet in one. Begun
// says it had taken it, so what it was doing may have been done.
type NoAnswer struct{ Begun bool }

func (e NoAnswer) Error() string {
	if e.Begun {
		return "your computer went quiet in the middle of this, so it may have been done and may not. Look before it is done again"
	}
	return "your computer did not answer. See that it is on, and that Quilzo is running there"
}
