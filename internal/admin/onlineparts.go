// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"context"
	"time"
)

// What a web app can have online beside forms and bookings, as the screens ask
// about it: five cards under Online, More below them, and one list of what
// waits for the person under Customers.
//
// Each part of the program that looks after some of it adds its own here
// (cmd/quilzo, onlinePart.Screen), so a card with nothing in it is not drawn. A
// function that is nil is something that cannot be done, and its button is not
// there. Errors are in words for the person.

// OnlineParts is all of it.
type OnlineParts struct {
	Write WriteCard
	Book  BookCard
	Pay   PayCard
	Join  JoinCard
	News  NewsCard
	// More is what few people have a use for, closed until it is opened:
	// trials, pages that differ, other companies' code, doors for other
	// programs, the domain and the other web apps of the account.
	More MoreCard
	// Waiting are what strangers wrote and somebody has to look at, in one
	// order.
	Waiting []WaitingFor
}

// Switch is one thing that is on or off online. It is off until somebody
// presses it.
type Switch struct {
	// Key names it for good, as in "comments", and Label is what it says.
	Key, Label string
	Now        func() (SwitchNow, error)
	// Set presses it, and answers what happened in a sentence. What it changes
	// in the pages goes online with them.
	Set func(ctx context.Context, on bool, by Actor) (said string, err error)
}

// SwitchNow is how a switch stands.
type SwitchNow struct {
	// On is that it is wanted, and There that it works online already.
	On, There bool
	// Costs is what it costs, "Free" for nothing, and Says one sentence about
	// it as it is now: how many, until when, what is the matter.
	Costs, Says string
	// First is what has to be done before it can go on, and At the screen where
	// that is done.
	First, At string
}

// Person is somebody with an account, for the screens.
type Person struct {
	ID, Name string
	Roles    []string
	Since    time.Time
	// Blocked is that they cannot sign in, and Alone that they have no passkey
	// and need a link (Again).
	Blocked, Alone bool
	// Has is how many things they keep in the web app.
	Has int
}

// WriteCard is "Write to me": files, comments, the chatbot, answers.
type WriteCard struct {
	Switches []Switch
	// Answer sends an answer to somebody who wrote, by the number of their
	// message. It is read at the link they have.
	Answer func(ctx context.Context, id, text string, by Actor) (said string, err error)
	// File is a file that came with a message: where it is on this disk, and
	// the name somebody gave it, which is a stranger's.
	File func(id string, n int) (path, name, kind string, err error)
}

// BookCard is "Book me": reminders, reviews and the owner's own telephone.
type BookCard struct {
	Switches []Switch
	// Came says that somebody was at their appointment, which counts the stars
	// they gave, or that they were not.
	Came func(number string, came bool, by Actor) error
	// PhoneCode is the address that is scanned with the owner's telephone, and
	// the digits at its end, which hold until a time.
	PhoneCode func(ctx context.Context, by Actor) (link, digits string, until time.Time, err error)
	Phones    func() ([]OwnPhone, error)
	// PhoneDays is whether a telephone may show the next seven days, and
	// PhoneLost ends one.
	PhoneDays func(id string, on bool, by Actor) error
	PhoneLost func(id string, by Actor) error
}

// OwnPhone is a telephone that is rung when something comes.
type OwnPhone struct {
	ID, Name string
	Since    time.Time
	Days     bool
}

// PayCard is "Pay me": deposits through Stripe, and a payment code that is
// shown where there is none.
type PayCard struct {
	Switches []Switch
	// Deposits are the services that ask for one.
	Deposits func() ([]Deposit, error)
	// SetDeposit is how much holds a time of a service, 0 for nothing. It is
	// written as a person does: "500", "12.50".
	SetDeposit func(service, amount string, by Actor) error
	// Code is the picture of the owner's payment code, and CameIn that the
	// money for a booking is there.
	SetCode func(picture []byte, by Actor) error
	CameIn  func(number string, by Actor) error
	// Odd are payments that fit nothing, came too late, or came twice.
	Odd func() ([]OddPayment, error)
}

// Deposit is what holds a time of a service.
type Deposit struct{ Service, Title, Amount string }

// OddPayment is a payment somebody has to look at, and See where at the
// payment company. Money goes back only there.
type OddPayment struct {
	Number, Amount, Why, See string
	At                       time.Time
}

// JoinCard is "Join": accounts, and the lists and boards that members share.
type JoinCard struct {
	Switches []Switch
	// Door is who may join: "any", "asked" for those who are invited, "none".
	Door    func() (door string, children bool, err error)
	SetDoor func(door string, children bool, by Actor) error
	People  func() ([]Person, error)
	// Invite is a link for so many people, who get these roles.
	Invite func(ctx context.Context, roles []string, most int, by Actor) (link string, err error)
	// Again lets one person in again with a new device, by a link. Their old
	// ones open the account no longer.
	Again func(ctx context.Context, id string, by Actor) (link string, err error)
	Block func(ctx context.Context, id string, off bool, by Actor) error
	// Erase takes a person and all that is theirs away, here and online.
	Erase func(ctx context.Context, id string, by Actor) error
	// Reads is who can read what, and Right the person's word that it is so,
	// without which accounts do not go on. Widened is that it has to be given
	// again.
	Reads func() (rows []ReadBy, widened bool, err error)
	Right func(by Actor) error
	// Lost is how many things were in a letterbox that is gone, and PutBack
	// puts the copy from here into the new one.
	Lost    func() (n int, copied time.Time, err error)
	PutBack func(ctx context.Context, by Actor) error
}

// ReadBy is one field of a list and who can read it.
type ReadBy struct {
	List, Field               string
	Owner, Members, Everybody bool
	Roles                     []string
}

// NewsCard is "My news": the newsletter, and rings.
type NewsCard struct {
	Switches []Switch
	Now      func() (NewsNow, error)
	// Send sends an issue to everybody who asked for news, and Try to the owner
	// alone.
	Send func(ctx context.Context, subject, text string, by Actor) (said string, err error)
	Try  func(ctx context.Context, subject, text string, by Actor) (said string, err error)
}

// NewsNow is how many get the news, and how the last issue stands.
type NewsNow struct {
	People, Waiting, Left int
	// Going is how many of Of got the issue that is on its way.
	Going, Of int
	Done      time.Time
}

// MoreCard is what stands below the five.
type MoreCard struct {
	Switches []Switch
	// Domain is the web app's own address, and SetDomain puts it on or, with
	// "", takes it off.
	Domain    func() (host, says string, err error)
	SetDomain func(ctx context.Context, host string, by Actor) (said string, err error)
	// Apps are the web apps of this computer, and Open changes to another.
	Apps func() ([]OwnApp, error)
	Open func(ctx context.Context, dir string, by Actor) error
}

// OwnApp is one web app on this computer.
type OwnApp struct {
	Name, Dir string
	Here      bool
	Last      time.Time
}

// WaitingFor is one kind of thing that waits for the person.
type WaitingFor struct {
	List func() ([]Waiting, error)
	// Do is the press of one of its buttons. words is the reason or the answer
	// where the button asks for one.
	Do func(ctx context.Context, id, do, words string, by Actor) (said string, err error)
}

// Waiting is one of them. Who and Text are a stranger's words, and are shown as
// words and never as anything else.
type Waiting struct {
	ID, Kind, Who, Text string
	// About is what it is to, as in "On your page Prices", and Look where that
	// is.
	About, Look string
	At          time.Time
	// Yes comes first and is the larger button.
	Yes, No Press
}

// Press is a button, "" in Do where there is none.
type Press struct {
	Do, Label string
	// Words is that it asks for some, and Of the ones to choose from.
	Words bool
	Of    []string
}
