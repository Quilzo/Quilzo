// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package business

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)

func bakery(t *testing.T) Details {
	t.Helper()
	d, err := Parse([]byte(`{"name":"Hart's Bakery","kind":"bakery","reach":"visit","phone":"+44 113 496 0000","email":"Hello@Harts.example",
		"street":"4 Mill  Lane","town":"Leeds","postcode":"LS1 4AB","country":"gb",
		"hours":["","7-15.30","7:00 to 15:30","07:00-15:30","07:00–15:30","7am - 1pm; 2pm-4pm","9-13"],
		"special":[{"from":"2026-12-31","hours":"8-12"},{"from":"2026-12-25","to":"2026-12-27"},{"from":"2026-12-01"}],
		"links":["https://www.instagram.com/harts","https://harts.blog.example/","https://www.instagram.com/harts",""]}`))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestHoursAreReadAsPeopleWriteThem(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "closed": "", "Closed": "", "-": "", "9-17": "09:00-17:00", "9.30 to 5.15": "09:30-17:15", "9-5": "09:00-17:00", "9 to 5": "09:00-17:00", "1pm-5": "13:00-17:00", "9am-5": "09:00-17:00", "9-1, 2-5": "09:00-13:00, 14:00-17:00", "1pm-12": "13:00-24:00", "9pm-2": "21:00-02:00", "6pm-11": "18:00-23:00", "22-6": "22:00-06:00", "18-2": "18:00-02:00", "10:00-02:00": "10:00-02:00", "9pm-3am": "21:00-03:00", "10am-2am": "10:00-02:00", "9.30am to 5.15pm": "09:30-17:15",
		"09:00-12:00, 13:00-17:30": "09:00-12:00, 13:00-17:30", "9-12 and 13-17": "09:00-12:00, 13:00-17:00",
		"18:00-02:00": "18:00-02:00", "18-24": "18:00-24:00", "12am-12pm": "00:00-12:00", "12pm-12am": "12:00-00:00", "all day": "00:00-24:00",
		"18-2, 3-4": "!", "13-17, 9-12": "!", "9-9": "!", "25-26": "!", "9:75-10": "!", "13pm-14pm": "!", "nine to five": "!", "9": "!",
		"24-25": "!", "1-2,3-4,5-6,7-8,9-10": "!", "9-12, 12-13": "09:00-12:00, 12:00-13:00", "8h30-12h": "!", "8h30-12h00": "08:30-12:00",
	} {
		got, err := hours(in)
		if (err != nil) != (want == "!") || err == nil && got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
		if err == nil {
			if again, err := hours(got); err != nil || again != got {
				t.Errorf("%q does not read back: %q, %v", got, again, err)
			}
		}
	}
}

func TestDetailsAreKeptInOneForm(t *testing.T) {
	d := bakery(t)
	if d.Email != "hello@harts.example" && d.Email != "Hello@harts.example" || d.Street != "4 Mill Lane" || d.Country != "GB" || len(d.Links) != 2 || d.Special[0].From != "2026-12-01" {
		t.Errorf("%+v", d)
	}
	if again, err := d.Checked(); err != nil || !reflect.DeepEqual(again, d) {
		t.Errorf("they change when they are kept again: %+v, %v", again, err)
	}
	if m := d.Missing(); m != nil {
		t.Errorf("missing %q", m)
	}
	for _, bad := range []string{
		`{}`, `{"reach":"visit","kind":"spaceport"}`, `{"reach":"visit","phone":"call us"}`, `{"reach":"visit","email":"a@"}`,
		`{"reach":"visit","country":"ZZ"}`, `{"reach":"visit","hours":["later"]}`, `{"reach":"visit","special":[{"from":"25 December"}]}`,
		`{"reach":"visit","special":[{"from":"2026-12-25","to":"2026-12-24"}]}`, `{"reach":"visit","special":[{"from":"2026-12-24","to":"2026-12-26"},{"from":"2026-12-25"}]}`,
		`{"reach":"visit","map":"http://maps.example/x"}`, `{"reach":"visit","links":["javascript:alert(1)"]}`, `{"reach":"visit","links":["https://a:b@c.example/"]}`,
		`{"reach":"visit","street":"` + strings.Repeat("x", 121) + `"}`, `{"reach":"visit","town":"a\u202eb"}`, `{"reach":"visit","colour":"red"}`, `{"reach":"visit"} {}`, `[]`, ``,
	} {
		if d, err := Parse([]byte(bad)); err == nil {
			t.Errorf("%s was taken: %+v", bad, d)
		}
	}
}

// Somebody who works from home and goes to their customers never has their
// street published, or kept, whatever is sent.
func TestAHomeIsNotPublished(t *testing.T) {
	d, err := Details{Kind: "plumber", Reach: Come, Street: "9 Quiet Close", Postcode: "LS9 9ZZ", Town: "Leeds", Country: "GB", Area: "Leeds and Bradford"}.Checked()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(d)
	for _, s := range []string{string(b), d.LD("Site", "", "https://a.example", now), d.Text("Site", now)} {
		if strings.Contains(s, "Quiet") || strings.Contains(s, "LS9") {
			t.Errorf("the street is in %s", s)
		}
	}
	if !strings.Contains(d.LD("Site", "", "https://a.example", now), `"areaServed":"Leeds and Bradford"`) || d.Shown("Site", now)["map"] != nil {
		t.Errorf("%+v", d.Shown("Site", now))
	}
	if m := d.Missing(); len(m) != 1 || !strings.Contains(m[0], "telephone") {
		t.Errorf("missing %q", m)
	}
}

func TestWhatAPageSays(t *testing.T) {
	s := bakery(t).Shown("Site", now)
	want := []any{
		map[string]any{"days": "Monday", "hours": "Closed"},
		map[string]any{"days": "Tuesday to Friday", "hours": "07:00 to 15:30"},
		map[string]any{"days": "Saturday", "hours": "07:00 to 13:00, 14:00 to 16:00"},
		map[string]any{"days": "Sunday", "hours": "09:00 to 13:00"},
	}
	if !reflect.DeepEqual(s["week"], want) {
		t.Errorf("week %v", s["week"])
	}
	special := []any{
		map[string]any{"days": "25 December to 27 December", "hours": "Closed"},
		map[string]any{"days": "Thursday 31 December", "hours": "08:00 to 12:00"},
	}
	if !reflect.DeepEqual(s["special"], special) {
		t.Errorf("special %v", s["special"])
	}
	if s["name"] != "Hart's Bakery" || s["call"] != "tel:+441134960000" || !reflect.DeepEqual(s["address"], []any{"4 Mill Lane", "Leeds", "LS1 4AB", "United Kingdom"}) {
		t.Errorf("%v", s)
	}
	if l := s["links"].([]any); l[0].(map[string]any)["label"] != "Instagram" || l[1].(map[string]any)["label"] != "harts.blog.example" {
		t.Errorf("links %v", l)
	}
	us := Details{Reach: Visit, Kind: "other", Country: "US", Street: "1 Main St", Town: "Reno", Region: "NV", Postcode: "89501", Hours: &Week{"09:00-17:30", "09:00-17:30", "", "", "", "12:00-00:00", "00:00-24:00"}}
	s = us.Shown("Site", now)
	if got := s["week"].([]any); got[0].(map[string]any)["hours"] != "9 am to 5:30 pm" || got[0].(map[string]any)["days"] != "Monday and Tuesday" ||
		got[2].(map[string]any)["hours"] != "12 pm to 12 am" || got[3].(map[string]any)["hours"] != "Open all day" {
		t.Errorf("%v", got)
	}
	if !reflect.DeepEqual(s["address"], []any{"1 Main St", "Reno, NV 89501", "United States"}) || s["name"] != "Site" || s["kind"] != nil {
		t.Errorf("%v", s)
	}
	if got := (Details{Reach: Online}).Shown("Site", now); len(got) != 1 {
		t.Errorf("nothing said is shown as %v", got)
	}
}

func TestWhatAMachineIsTold(t *testing.T) {
	ld := bakery(t).LD("Site", "Bread </script><b>", "https://harts.example/", now)
	raw := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(ld), `<script type="application/ld+json">`), "</script>")
	if strings.Contains(raw, "<") {
		t.Fatalf("it can end its own element: %s", raw)
	}
	var doc struct {
		Type    string            `json:"@type"`
		ID      string            `json:"@id"`
		Address map[string]string `json:"address"`
		SameAs  []string          `json:"sameAs"`
		Hours   []struct {
			Days              []string `json:"dayOfWeek"`
			Opens, Closes     string
			ValidFrom, Validh string
			Through           string `json:"validThrough"`
		} `json:"openingHoursSpecification"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Type != "Bakery" || doc.ID != "https://harts.example/#business" || doc.Address["addressLocality"] != "Leeds" || doc.Address["addressCountry"] != "GB" || len(doc.SameAs) != 2 {
		t.Errorf("%+v", doc)
	}
	// Four openings in a week, and two special spells still to come.
	if len(doc.Hours) != 6 || len(doc.Hours[0].Days) != 4 || doc.Hours[4].Opens != "00:00" || doc.Hours[4].Closes != "00:00" || doc.Hours[4].Through != "2026-12-27" {
		t.Errorf("%+v", doc.Hours)
	}
	if got := bakery(t).LD("Site", "", "", now); got != "" {
		t.Errorf("a site with no address says %s", got)
	}
	shop := Details{Kind: "shop", Reach: Online, Country: "GB"}.LD("Site", "", "https://a.example", now)
	if !strings.Contains(shop, `"OnlineStore"`) || strings.Contains(shop, "address") {
		t.Errorf("online: %s", shop)
	}
	for _, k := range Kinds {
		if !strings.Contains((Details{Kind: k.Key, Reach: Visit}).LD("S", "", "https://a.example", now), `"@type":"`+k.Type+`"`) {
			t.Errorf("%s", k.Key)
		}
	}
	d := Details{Reach: Visit, Kind: "bar", Hours: &Week{"00:00-24:00"}}
	if got := d.LD("S", "", "https://a.example", now); !strings.Contains(got, `"closes":"23:59"`) {
		t.Errorf("a whole day: %s", got)
	}
}

func TestTheDetailsInWords(t *testing.T) {
	got := bakery(t).Text("Site", now)
	for _, w := range []string{"Name: Hart's Bakery\n", "Kind: Bakery\n", "Address: 4 Mill Lane, Leeds, LS1 4AB, United Kingdom\n", "Tuesday to Friday: 07:00 to 15:30\n", "Thursday 31 December: 08:00 to 12:00\n"} {
		if !strings.Contains(got, w) {
			t.Errorf("%q is not in\n%s", w, got)
		}
	}
	for _, c := range Countries() {
		if len(c.Code) != 2 || c.Name == "" || CountryName(c.Code) != c.Name {
			t.Errorf("%+v", c)
		}
	}
	if CountryName("nd ") != "" || CountryName("|A") != "" || CountryName("") != "" {
		t.Error("a piece of a name is taken for a country")
	}
}

func TestAWeekIsReadAsPeopleWriteOne(t *testing.T) {
	for in, want := range map[string]Week{
		"Mon-Fri 9:00-17:30; Sat 9:00-13:00":             {"09:00-17:30", "09:00-17:30", "09:00-17:30", "09:00-17:30", "09:00-17:30", "09:00-13:00"},
		"Monday to Friday: 9am-5pm, Saturday 10am - 2pm": {"09:00-17:00", "09:00-17:00", "09:00-17:00", "09:00-17:00", "09:00-17:00", "10:00-14:00"},
		"weekdays 9-12, 13-17 and weekends closed":       {"09:00-12:00, 13:00-17:00", "09:00-12:00, 13:00-17:00", "09:00-12:00, 13:00-17:00", "09:00-12:00, 13:00-17:00", "09:00-12:00, 13:00-17:00"},
		"Every day 24 hours":                             {"00:00-24:00", "00:00-24:00", "00:00-24:00", "00:00-24:00", "00:00-24:00", "00:00-24:00", "00:00-24:00"},
		"tues, thurs & sun 18:00-02:00":                  {"", "18:00-02:00", "", "18:00-02:00", "", "", "18:00-02:00"},
		"Fri to Mon 12:00-20:00\nTuesday: closed":        {"12:00-20:00", "", "", "", "12:00-20:00", "12:00-20:00", "12:00-20:00"},
		"Wednesdays 9-10":                                {"", "", "09:00-10:00"},
		"Mon-Fri 9 to 5":                                 {"09:00-17:00", "09:00-17:00", "09:00-17:00", "09:00-17:00", "09:00-17:00"},
	} {
		w, err := week(in)
		if err != nil || *w != want {
			t.Errorf("%q: %v, %v", in, w, err)
		}
	}
	for _, bad := range []string{"9-17", "open Mon 9-17", "Mon", "Mon, Tue", "Mon 9-17, Mon 18-20", "Mon late"} {
		if w, err := week(bad); err == nil {
			t.Errorf("%q was read as %v", bad, *w)
		}
	}
	if w, err := week("  "); w != nil || err != nil {
		t.Errorf("nothing is %v, %v", w, err)
	}
}

// What the pieces say reads back as the same details, whatever they are.
func TestThePiecesReadBack(t *testing.T) {
	for _, d := range []Details{bakery(t), {Kind: "other", Reach: Online}, {Kind: "plumber", Reach: Come, Town: "Leeds", Area: "Leeds", Hours: &Week{"00:00-24:00", "", "18:00-02:00"}}} {
		again, err := Details{}.With(d.Texts())
		if err != nil || !reflect.DeepEqual(again, d) {
			t.Errorf("%+v\n became %+v, %v", d, again, err)
		}
	}
	d := bakery(t)
	got, err := d.With(map[string]string{"phone": "+44 113 496 0001", "map": "", "special": ""})
	if err != nil || got.Phone != "+44 113 496 0001" || got.Street != d.Street || got.Special != nil || got.Hours == nil {
		t.Errorf("%+v, %v", got, err)
	}
	if d.Phone != "+44 113 496 0000" || len(d.Special) != 3 {
		t.Error("the details they were made from changed with them")
	}
	for k, v := range map[string]string{"colour": "red", "special": "Christmas: closed", "reach": "far", "links": "instagram"} {
		if _, err := d.With(map[string]string{k: v}); err == nil {
			t.Errorf("%s: %s was taken", k, v)
		}
	}
	for _, f := range Fields {
		if f.What == "" {
			t.Errorf("%s says nothing", f.Key)
		}
	}
}

func TestCountriesAreReadAsPeopleWriteThem(t *testing.T) {
	for said, want := range map[string]string{
		"": "", " , ;\n": "", "gb, ie": "GB IE", "UK": "GB", "United Kingdom, Ireland and": "?", "united kingdom; IRELAND\nGB": "GB IE", "the Netherlands": "NL", "USA": "US",
		"Réunion": "RE", "Narnia": "?", "ZZ": "?",
	} {
		got, err := ReadCountries(said)
		if (want == "?") != (err != nil) || err == nil && strings.Join(got, " ") != want {
			t.Errorf("%q: %v %v", said, got, err)
		}
	}
}
