// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letters

import (
	"bytes"
	"html/template"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/business"
	"github.com/quilzo/quilzo/internal/lazyre"
)

// From is who writes: the business, and how its site looks.
type From struct {
	// Name is what it is called, and Base its site's https address.
	Name, Base string
	Business   *business.Details
	// Zone is where its clock is, and Accent the colour of its buttons, as
	// #rrggbb.
	Zone   *time.Location
	Accent string
}

// Links are the addresses a letter offers, those there are.
type Links struct {
	// Say is where this customer says how it was, and Stop where they ask
	// for no more letters like it.
	Say, Stop string
	// Friend is what they can pass on, in the thank-you letter.
	Friend PassOn
}

// Letter is one ready to send.
type Letter struct{ Subject, Text, HTML string }

// link is a button, or the quieter one after it.
type link struct{ Label, Href string }

var reAccent = lazyre.New(`^#[0-9a-fA-F]{6}$`)

// Write is the letter of a kind about something.
func (s Setup) Write(kind string, a About, f From, l Links) Letter {
	country, where := "", ""
	if f.Business != nil {
		country, where = f.Business.Country, f.Business.Where()
	}
	zone := f.Zone
	if zone == nil {
		zone = time.UTC
	}
	start := a.Start.In(zone)
	what := a.What
	if what == "" {
		what = "your order"
	}
	put := strings.NewReplacer("{what}", what, "{when}", start.Format("Monday 2 January")+" at "+business.Clock(start, country),
		"{time}", business.Clock(start, country), "{where}", where, "{price}", a.Price, "{business}", f.Name)
	subject, words := s.says(kind)
	subject = strings.Join(strings.Fields(put.Replace(subject)), " ")
	paras := []string{Greeting(a.Name)}
	for _, p := range strings.Split(words, "\n\n") {
		if p = strings.TrimSpace(put.Replace(p)); p != "" {
			paras = append(paras, p)
		}
	}
	if a.Deposit != "" && (kind == Booked || kind == Cancelled) {
		paras = append(paras, a.Deposit)
	}
	var buttons []link
	switch kind {
	case Booked, Before:
		if a.Look != "" {
			buttons = append(buttons, link{"See it, or cancel it", a.Look})
		} else {
			// One written down by the business is on no page of theirs.
			paras = append(paras, "To cancel it, answer this letter.")
		}
	case Thanks:
		// Everybody is offered the same, however it went: asking only those
		// who are pleased is against the rules of the maps, and of the law
		// in most places.
		if f.Business != nil && f.Business.Map != "" {
			buttons = append(buttons, link{"Say it on " + f.Business.MapName(), f.Business.Map})
		}
		if l.Say != "" {
			label := "Say how it was"
			if len(buttons) > 0 {
				label = "Or say it on our own page, with no account"
			}
			buttons = append(buttons, link{label, l.Say})
		}
	}
	if kind != Thanks || l.Friend.Href == "" {
		l.Friend = PassOn{}
	}
	why := "You are getting this because of your booking with " + f.Name + "."
	if a.Order {
		why = "You are getting this because of your order from " + f.Name + "."
	}
	sign := []string{f.Name}
	if f.Business != nil {
		for _, s := range []string{f.Business.Phone, f.Business.Email} {
			if s != "" {
				sign = append(sign, s)
			}
		}
	}

	var t strings.Builder
	for _, p := range paras {
		t.WriteString(p + "\n\n")
	}
	for _, b := range buttons {
		t.WriteString(b.Label + ": " + b.Href + "\n\n")
	}
	if f := l.Friend; f.Href != "" {
		t.WriteString(f.Words + "\n" + f.Href + "\n")
		if f.Offer != "" {
			t.WriteString(f.Offer + "\n")
		}
		t.WriteString("\n")
	}
	t.WriteString(strings.Join(sign, "\n") + "\n")
	if f.Base != "" {
		t.WriteString(f.Base + "\n")
	}
	t.WriteString("\n-- \n" + why)
	if kind != Thanks {
		l.Stop = ""
	}
	if l.Stop != "" {
		t.WriteString(" For no more letters asking how it was: " + l.Stop)
	}
	t.WriteString("\n")

	accent := f.Accent
	if !reAccent.MatchString(accent) {
		accent = "#1d4e89"
	}
	var h bytes.Buffer
	_ = page.Execute(&h, map[string]any{"Subject": subject, "Name": f.Name, "Paras": paras, "Buttons": buttons, "Sign": sign, "Base": f.Base,
		"Friend": l.Friend, "Why": why, "Stop": l.Stop, "Accent": template.CSS(accent)})
	return Letter{Subject: subject, Text: t.String(), HTML: h.String()}
}

// page is the letter as one plain column, with its styles inline, which is
// what every mail program shows as it was meant.
var page = template.Must(template.New("letter").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light"><meta name="supported-color-schemes" content="light"><title>{{.Subject}}</title></head>
<body style="margin:0;padding:0;background:#f4f4f2;">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="background:#f4f4f2;"><tr><td align="center" style="padding:24px 12px;">
<table role="presentation" width="100%" cellspacing="0" cellpadding="0" style="max-width:560px;background:#ffffff;border-radius:8px;">
<tr><td style="padding:32px 28px;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:16px;line-height:1.6;color:#1b1b1b;">
<h1 style="margin:0 0 20px;font-size:22px;line-height:1.3;color:#1b1b1b;">{{.Subject}}</h1>
{{range .Paras}}<p style="margin:0 0 16px;white-space:pre-line;">{{.}}</p>
{{end}}{{range $i, $b := .Buttons}}{{if $i}}<p style="margin:0 0 20px;"><a href="{{.Href}}" style="color:{{$.Accent}};">{{.Label}}</a></p>
{{else}}<p style="margin:24px 0 20px;"><a href="{{.Href}}" style="display:inline-block;padding:12px 22px;border-radius:999px;background:{{$.Accent}};color:#ffffff;text-decoration:none;font-weight:600;">{{.Label}}</a></p>
{{end}}{{end}}{{with .Friend}}{{if .Href}}<p style="margin:24px 0 0;padding:16px 18px;background:#f4f4f2;border-radius:8px;">{{.Words}}<br><a href="{{.Href}}" style="color:{{$.Accent}};">{{.Href}}</a>{{if .Offer}}<br>{{.Offer}}{{end}}</p>
{{end}}{{end}}<p style="margin:24px 0 0;color:#3d3d3d;">{{range $i, $s := .Sign}}{{if $i}}<br>{{end}}{{.}}{{end}}{{if .Base}}<br><a href="{{.Base}}" style="color:{{.Accent}};">{{.Base}}</a>{{end}}</p>
</td></tr></table>
<p style="max-width:560px;margin:16px auto 0;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;font-size:13px;line-height:1.5;color:#5f5f5f;">{{.Why}}{{if .Stop}} <a href="{{.Stop}}" style="color:#5f5f5f;">No more letters asking how it was</a>{{end}}</p>
</td></tr></table>
</body></html>
`))
