// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"errors"
	"net"
	"net/http"

	"github.com/quilzo/quilzo/internal/assist"
	"github.com/quilzo/quilzo/internal/gateway"
)

// assistantSaid is why one person's assistant did not answer, and what to do.
// What a model answers instead of an answer is for whoever set it up: "cannot
// read the model's reply: invalid character '<'" was read by somebody who had
// asked for a shorter headline. Anything else keeps its own words.
func assistantSaid(err error) string {
	if s := assistantTrouble(err); s != "" {
		return s + " Nothing in your web app was changed."
	}
	return err.Error()
}

// assistantTrouble is that alone, and "" for what is no trouble of a model's.
func assistantTrouble(err error) string {
	var se *assist.StatusError
	if errors.As(err, &se) {
		switch se.Code {
		case http.StatusUnauthorized, http.StatusForbidden:
			return "Your assistant does not take the key it was given any more. Connect it again, with a new key, under Your assistant."
		case http.StatusPaymentRequired:
			return "The account your assistant is paid from has nothing left in it. Look at your account with them, and ask again."
		case http.StatusNotFound:
			return "The one you chose is not there any more. Choose another one under Your assistant."
		case http.StatusTooManyRequests:
			return "Your assistant has too much to do just now, or has had all it takes from you for today. Ask again in a while."
		}
	}
	switch {
	case errors.Is(err, gateway.ErrBudget):
		return "Your assistant has used all that it may use for now. Ask again tomorrow."
	case errors.Is(err, assist.ErrCut):
		return "The answer was too long, and ended in the middle. Ask for less at once."
	case gateway.HeldBack(err):
		return "Your assistant said no before: its key is not good any more, or its account has nothing left in it. Put that right, and then press “Try it” under Your assistant."
	case gateway.Resting(err):
		return "Your assistant did not answer a few times, so it is left alone for a minute. Ask again after that."
	case isAway(err):
		return "Your assistant does not answer. If it runs on this computer, look whether its program is open. If it is on the internet, look whether this computer is. Then ask again."
	case assist.Passing(err):
		return "Your assistant is there, and could not answer. Ask again in a while."
	case errors.Is(err, gateway.ErrNoRoute):
		return "Your assistant answered with something nobody can read. Ask once more, and if it happens again choose another one under Your assistant."
	}
	return ""
}

// isAway is whether nobody answered at all: a program that was closed, or a
// computer that is not online.
func isAway(err error) bool {
	var op *net.OpError
	var dns *net.DNSError
	return errors.As(err, &op) && op.Op == "dial" || errors.As(err, &dns)
}

// deskChecked is what trying the assistant came to, for one person.
func deskChecked(c RouteCheck) string {
	switch {
	case c.Error == "" && c.Asked:
		return "It answers. You can ask it for something now."
	case c.Error == "":
		return c.Summary()
	}
	if s := assistantTrouble(c.Why); s != "" {
		return s
	}
	return "It does not answer. Take it away and connect it again, or choose another one."
}
