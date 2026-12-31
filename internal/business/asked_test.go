// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"strings"
	"testing"
	"time"
)

func groomer() Details {
	return Details{Name: "Muddy Paws", Kind: "other", Reach: Visit, Street: "4 Mill Lane", Town: "Hexham", Postcode: "NE46 1AA", Country: "GB",
		Hours:   &Week{"", "09:00-17:00", "09:00-17:00", "09:00-12:00, 13:00-17:00", "09:00-17:00", "10:00-16:00", ""},
		Special: []Special{{From: "2026-12-25", To: "2026-12-26"}, {From: "2027-01-01"}, {From: "2027-01-05", Hours: "12:00-15:00"}}}
}

// The questions everybody asks are answered in one line.
func TestPlainQuestionsAreAnsweredFromTheDetails(t *testing.T) {
	now := time.Date(2026, 12, 31, 14, 30, 0, 0, time.UTC) // a Thursday
	const at = "We are at 4 Mill Lane, Hexham, NE46 1AA, United Kingdom."
	const week = "We are open Tuesday and Wednesday, 09:00 to 17:00; Thursday, 09:00 to 12:00, 13:00 to 17:00; Friday, 09:00 to 17:00; " +
		"Saturday, 10:00 to 16:00. We are closed Monday, Sunday. Friday 1 January: closed. Tuesday 5 January: 12:00 to 15:00."
	for q, want := range map[string]string{
		"Where are you?":                              at,
		"where are you based":                         at,
		"Hi, where is your shop please?":              at,
		"Where is Muddy Paws?":                        at,
		"What’s your address?":                        at,
		"address":                                     at,
		"How do I find you?":                          at,
		"When are you open?":                          week,
		"What are your opening hours?":                week,
		"Opening times":                               week,
		"what time do you close":                      week,
		"Are you open?":                               "Yes. We are open until 17:00.",
		"are you open right now?":                     "Yes. We are open until 17:00.",
		"Are you open today?":                         "Yes. Today we are open 09:00 to 12:00, 13:00 to 17:00.",
		"Are you open tonight?":                       "Today we are open 09:00 to 12:00, 13:00 to 17:00.",
		"Are you open tomorrow?":                      "No. Tomorrow we are closed.",
		"Are you closed tomorrow?":                    "Yes. Tomorrow we are closed.",
		"Are you open on New Year's Day?":             "No. On New Year’s Day, Friday 1 January, we are closed.",
		"are you open new year’s day":                 "No. On New Year’s Day, Friday 1 January, we are closed.",
		"Are you open on 1 January?":                  "No. On Friday 1 January we are closed.",
		"are you open on January 1st":                 "No. On Friday 1 January we are closed.",
		"are you open on 2027-01-05?":                 "Yes. On Tuesday 5 January we are open 12:00 to 15:00.",
		"are you open on the 5th":                     "Yes. On Tuesday 5 January we are open 12:00 to 15:00.",
		"When are you open on Saturday?":              "On Saturday 2 January we are open 10:00 to 16:00.",
		"Are you open on Saturdays?":                  "Yes. On Saturdays we are open 10:00 to 16:00.",
		"Do you open on Sundays?":                     "No. On Sundays we are closed.",
		"Are you open on Fridays?":                    "Yes. On Fridays we are open 09:00 to 17:00. On Friday 1 January we are closed.",
		"what time do you close on Tuesday?":          "On Tuesday 5 January we are open 12:00 to 15:00.",
		"Are you open at the weekend?":                "On Saturday 2 January we are open 10:00 to 16:00. On Sunday 3 January we are closed.",
		"Are you open on Christmas Eve?":              "We have not said yet whether we open on Christmas Eve. It is a Friday, and then we are usually open 09:00 to 17:00.",
		"Are you open on Easter Monday?":              "No. On Easter Monday, Monday 29 March, we are closed.",
		"Hours on boxing day":                         "On Boxing Day, Sunday 26 December, we are closed.",
		"Are you open on 31 February?":                "",
		"Are you open on 25 December 2020?":           "",
		"Are you open on 03/04?":                      "",
		"Are you open for bookings?":                  "",
		"Where are your scissors made?":               "",
		"Where are you and do you take cats?":         "",
		"Are you any good?":                           "",
		"When are you open to visitors who are blind": "",
		"Wo sind Sie?":                                "",
		"तपाईं कहाँ हुनुहुन्छ?":                       "",
		"":    "",
		"???": "",
		"Where are you " + strings.Repeat("really ", 4000): "",
	} {
		if got := groomer().Asked(q, "", now); got != want {
			t.Errorf("%.60q\n got %q\nwant %q", q, got, want)
		}
	}
}

func TestHowToReachThemIsSaid(t *testing.T) {
	now := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	const phone, mail = "Our telephone number is 01434 960123.", "Our email address is woof@paws.example."
	both := Details{Name: "Muddy Paws", Reach: Visit, Phone: "01434 960123", Email: "woof@paws.example"}
	for q, want := range map[string]string{
		"What’s your phone number?": phone, "phone number?": phone, "Can I ring you?": phone, "telephone": phone, "contact number": phone,
		"What is your email address?": mail, "email": mail, "how can I email you": mail,
		"How do I contact you?":        "Our telephone number is 01434 960123, and our email address is woof@paws.example.",
		"How can I reach Muddy Paws":   "Our telephone number is 01434 960123, and our email address is woof@paws.example.",
		"Can you call me about my dog": "", "What is your phone made of": "", "number of dogs": "",
	} {
		if got := both.Asked(q, "", now); got != want {
			t.Errorf("%q: %q, want %q", q, got, want)
		}
	}
	if got := (Details{Reach: Visit, Email: "woof@paws.example"}).Asked("What is your phone number?", "", now); got != mail {
		t.Errorf("with no telephone: %q", got)
	}
	if got := (Details{Reach: Visit}).Asked("What is your phone number?", "", now); got != "" {
		t.Errorf("with neither: %q", got)
	}
}

func TestWhetherItIsOpenNow(t *testing.T) {
	bar := Details{Reach: Visit, Country: "US", Town: "Leeds", Region: "AL", Hours: &Week{"", "", "", "", "18:00-02:00", "18:00-02:00", "00:00-24:00"}}
	for _, c := range []struct {
		d    Details
		at   string
		want string
	}{
		{groomer(), "2026-12-31T12:30:00Z", "Not just now. We open today at 13:00."},
		{groomer(), "2026-12-31T17:00:00Z", "No, we are closed just now. We open again on Saturday 2 January at 10:00."},
		{groomer(), "2027-01-01T10:00:00Z", "No, we are closed just now. We open again tomorrow at 10:00."},
		{bar, "2027-01-02T01:59:00Z", "Yes. We are open until 2 am."},
		{bar, "2027-01-02T02:00:00Z", "Not just now. We open today at 6 pm."},
		{bar, "2027-01-03T12:00:00Z", "Yes. We are open all day today."},
		{Details{Reach: Online}, "2027-01-03T12:00:00Z", ""},
	} {
		now, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.d.Asked("are you open now?", "", now); got != c.want {
			t.Errorf("at %s: %q, want %q", c.at, got, c.want)
		}
	}
}

func TestWhereIsAsTheySayTheyWork(t *testing.T) {
	now := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		d    Details
		want string
	}{
		{Details{Reach: Come, Town: "Leeds", Area: "Leeds and ten miles round it"}, "We come to you: Leeds and ten miles round it."},
		{Details{Reach: Come}, "We come to you."},
		{Details{Reach: Online}, "We are online only, so there is no address to visit."},
		{Details{Reach: Visit, Town: "Hexham", Country: "GB"}, "We are in Hexham, United Kingdom."},
		{Details{Reach: Visit}, ""},
	} {
		if got := c.d.Asked("Where are you?", "", now); got != c.want {
			t.Errorf("%+v: %q", c.d, got)
		}
		if got := c.d.Asked("When are you open?", "", now); got != "" {
			t.Errorf("hours nobody gave: %q", got)
		}
	}
	for y, want := range map[int]string{2024: "2024-03-31", 2026: "2026-04-05", 2027: "2027-03-28", 2038: "2038-04-25"} {
		if got := easter(y).Format(time.DateOnly); got != want {
			t.Errorf("Easter in %d is %s", y, got)
		}
	}
}

// Somebody who grooms dogs is not "Something else".
func TestThereIsAKindForPetCare(t *testing.T) {
	d, err := Details{Kind: "pets", Reach: Visit}.Checked()
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Text("Muddy Paws", time.Now()); !strings.Contains(got, "Pet care or grooming") {
		t.Errorf("it says %q", got)
	}
	if got := d.LD("Muddy Paws", "", "https://paws.example", time.Now()); !strings.Contains(got, `"LocalBusiness"`) {
		t.Errorf("a search engine is told %q", got)
	}
}
