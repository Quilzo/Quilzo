// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package finished

import (
	"fmt"
	"slices"
	"strings"

	"github.com/quilzo/quilzo/internal/booking"
	"github.com/quilzo/quilzo/internal/form"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// What an app may not ask its visitors online.
//
// The company that keeps it there asks for no card numbers and no health data
// of people in the United States, and who of a visitor lives there nobody can
// see from here. A card number typed into a form is no way to be paid either.
// So a question for one of them stops the app before it goes up, with what to
// do in its place, and not a letter from that company months later.
//
// It reads the words of a question, in the languages the program's own words
// are in. What it does not know it lets through, so it is a help and not a
// promise, and no sentence says otherwise.

var (
	// reOwnCard are cards that are nobody's money.
	reOwnCard = lazyre.New(`(?i)\b(?:loyalty|library|member(?:ship)?|gift|club|student|identity|id|business|reward|bonus|customer|punch|sim|report|score)[ -]?cards?\b`)
	reCard    = lazyre.New(`(?i)\bcard(?:holder)?s?(?:'s)? ?(?:no\b|nr\b|number|#|details|expiry)|\b(?:credit|debit|bank|payment) ?cards?\b|\bcv[cv]2?\b|card security code` +
		`|n[uú]mero de (?:la |tu |su )?tarjeta|tarjeta de (?:cr[eé]dito|d[eé]bito)` +
		`|num[eé]ro de (?:la |votre )?carte (?:bancaire|bleue|de cr[eé]dit)|carte (?:bancaire|bleue|de cr[eé]dit)` +
		`|kartennummer|kreditkarte|numero (?:della |di )?carta (?:di credito|di debito|bancaria)|carta di credito` +
		`|n[uú]mero do cart[aã]o|cart[aã]o de (?:cr[eé]dito|d[eé]bito)|kaartnummer|creditcard` +
		`|numer karty|kart[ay] (?:kredytow|p[lł]atnicz)|رقم البطاقة|بطاقة (?:ال)?ائتمان` +
		`|कार्ड नंबर|कार्ड नम्बर|क्रेडिट कार्ड|信用卡|银行卡号|カード番号|クレジットカード`)
	reHealth = lazyre.New(`(?i)\bdiagnos(?:is|es|ed)\b|\bmedical\b|\bmedications?\b|\bprescriptions?\b|\byour symptoms\b|\bhealth (?:condition|problem|issue|insurance|history|information|record|concern)s?\b` +
		`|\byour (?:health|illness|disease|disability|mental health)\b|\bblood (?:type|group|pressure|sugar)\b|\bpregnan(?:t|cy)\b|\b(?:injur(?:y|ies)|surger(?:y|ies)|illness(?:es)?|diseases?|disabilit(?:y|ies))\b` +
		`|diagn[oó]stico|historial m[eé]dico|enfermedad(?:es)?|embarazad|medicamentos|estado de salud` +
		`|diagnostic m[eé]dical|maladies?\b|ant[eé]c[eé]dents m[eé]dicaux|enceinte|m[eé]dicaments` +
		`|krankheit|vorerkrankung|schwanger|medikament|gesundheitszustand|diagnose\b` +
		`|malatti[ae]|gravidanza|farmaci\b|condizioni di salute|doen[cç]as?\b|gr[aá]vida|ziekte|zwanger|medicijn|chorob[ay]|w ci[aą][zż]y|leki\b` +
		`|التشخيص|المرض|الأدوية|बीमारी|रोग का|दवाइ|गर्भवती|बिरामी|रोगको|औषधि|疾病|病史|怀孕|病歴|持病|妊娠|服用中の薬`)
)

// Asked is what stops an app with a form, and what to do in its place. files
// is whether a file can be sent with one.
func Asked(at string, f *form.Form, files bool) []Say {
	called := f.Label
	if called == "" {
		called = f.Name
	}
	stop := func(fl form.Field, asks, instead string) Say {
		return Say{At: at, What: "The form “" + called + "” asks for " + asks + ": “" + strings.TrimSpace(fl.Label) + "”. " + instead}
	}
	var out []Say
	for _, fl := range f.Fields {
		words := strings.Join(append([]string{fl.Label, fl.Help, strings.ReplaceAll(fl.Name, "_", " ")}, fl.Choices...), " \n ")
		typed := slices.Contains([]form.Kind{form.Line, form.Para, form.Number}, fl.Kind)
		switch {
		case fl.Kind == form.File && !files:
			out = append(out, stop(fl, "a file", "Files cannot be sent with a form online yet. Take that question out, and ask for the file by email."))
		case typed && reCard.MatchString(reOwnCard.ReplaceAllString(words, " ")):
			out = append(out, stop(fl, "a card number", "Cloudflare does not allow that on these pages, and it is not safe to send one this way. "+
				"Take that question out. To be paid, use a Buy button: people pay on the payment company's own page."))
		case reHealth.MatchString(words):
			out = append(out, stop(fl, "somebody's health", "Cloudflare does not allow that for people in the United States, and nobody can see from here who lives there. "+
				"Take that question out, and ask it on the telephone or when you meet."))
		}
	}
	return out
}

// Deposit is what stops a service that is paid for in part when it is booked.
func Deposit(at string, svc booking.Service) Say {
	return Say{At: at, What: svc.Title + " asks for a deposit when it is booked, and that does not work online yet. " +
		"Take the deposit off, and people can book it. They pay when they come, or with a Buy button on the page."}
}

// Dated is what to know of pages that change with the date.
func Dated(at []string) Say {
	what := "This page changes with the date. Once a day, when Quilzo looks for messages, it is made again and goes online by itself"
	if more := len(at) - 1; more > 0 {
		what = fmt.Sprintf("This page and %d more change with the date. Once a day, when Quilzo looks for messages, they are made again and go online by themselves", more)
	}
	return Say{At: at[0], What: what + ", unless something else you changed waits here. While this computer is off, people see what was made last."}
}

// Unreachable is what to know where people can write or book, and nothing says
// how else to reach who runs the app.
func Unreachable(at string) Say {
	return Say{At: at, What: "There is no telephone number and no email address on your web app. Somebody whose browser cannot send the form has no way to reach you. Put one in your business details, or on your contact page."}
}

// Untold is what to add where people can write or book, and no page says what
// happens to it.
func Untold(says []string) Say {
	return Say{What: "People can send you something, and no page of yours says what happens to it. Write it on your privacy page. This is true of your web app now: " + strings.Join(says, " ")}
}
