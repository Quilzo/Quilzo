// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/booking"
)

// groomer is a site with two services to book, and nothing of them on a page.
func groomer(t *testing.T) (*Server, string) {
	t.Helper()
	srv, token := changeSite(t)
	srv.Bookings = &BookingHooks{
		Setup: func() (*booking.Setup, error) {
			return &booking.Setup{Zone: "UTC", Services: []booking.Service{{Name: "groom", Title: "Full groom", Minutes: 60}, {Name: "nails", Title: "Nail clipping", Minutes: 15}}}, nil
		},
		List: func(int, int) ([]booking.Booking, error) { return nil, nil },
	}
	return srv, token
}

// A booking part added to a page books a service there is, the next one the
// second time, however it is added. It named an example that no site has.
func TestANewBookingPartBooksARealService(t *testing.T) {
	srv, token := groomer(t)
	add := url.Values{"do": {"add"}, "page": {"about"}, "kind": {"booking"}, "at": {"-1"}}
	for i, want := range []string{"groom", "nails", "groom"} {
		postForm(t, srv, "/sections/edit", token, add.Encode())
		if got := valueAt(t, srv, "about", "sections."+string(rune('0'+i))+".booking.service"); got != want {
			t.Errorf("part %d books %v, not %s", i, got, want)
		}
	}
	if code, a := touch(t, srv, token, url.Values{"do": {"add"}, "kind": {"booking"}, "path": {"sections.2"}}); code != http.StatusOK || a.Error != "" {
		t.Fatalf("%d %+v", code, a)
	}
	if got := valueAt(t, srv, "index", "sections.3.booking.service"); got != "groom" {
		t.Errorf("from the page itself it books %v", got)
	}

	// Which one is chosen, not typed, and an answer that is none is refused
	// with what there is.
	page := get(t, srv, "/sections/fields?page=about&at=0", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, `<option value="groom" selected>Full groom</option><option value="nails">Nail clipping</option></select>`) {
		t.Error("the service is not a choice of those there are")
	}
	srv.Bookings.Setup = func() (*booking.Setup, error) { return nil, nil }
	if page := get(t, srv, "/sections/fields?page=about&at=0", token).Body.String(); !strings.Contains(page, `name="v.service" value="groom"`) || !strings.Contains(page, "Nothing can be booked yet.") {
		t.Error("with no bookings, nothing says where to begin")
	}
	srv, token = groomer(t)
	touch(t, srv, token, url.Values{"do": {"add"}, "kind": {"booking"}, "path": {"sections.2"}})
	if _, a := touch(t, srv, token, say("sections.3.booking.service", "Haircut")); !strings.Contains(a.Error, "Full groom, Nail clipping") {
		t.Errorf("a service that is not there: %+v", a)
	}
	if _, a := touch(t, srv, token, say("sections.3.booking.service", "nail Clipping")); a.Error != "" || valueAt(t, srv, "index", "sections.3.booking.service") != "nails" {
		t.Errorf("a service by its title: %+v", a)
	}
}

// Review says of a page whose service is gone that people will read there that
// no bookings are taken, and does not stop it from going out.
func TestReviewSaysThatAServiceIsMissing(t *testing.T) {
	srv, token := groomer(t)
	postForm(t, srv, "/sections/edit", token, url.Values{"do": {"add"}, "page": {"about"}, "kind": {"booking"}, "at": {"-1"}}.Encode())
	const says = "The booking part on about names “groom”"
	if page := get(t, srv, "/review", token).Body.String(); strings.Contains(page, says) {
		t.Error("a service that is there is said to be missing")
	}
	srv.Bookings.Setup = func() (*booking.Setup, error) {
		return &booking.Setup{Zone: "UTC", Services: []booking.Service{{Name: "cut", Title: "Haircut", Minutes: 45}}}, nil
	}
	page := get(t, srv, "/review", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, says) {
		t.Error("Review does not say that the service is gone")
	}
	fields := get(t, srv, "/sections/fields?page=about&at=0", token).Body.String()
	if !strings.Contains(fields, `<option value="groom" selected>groom (cannot be booked)</option>`) {
		t.Error("what the part says now is not shown as it is")
	}
}

// After the services are said, the next step is on the same screen: which page
// to put them on, with one button, until every one is on a page.
func TestAServiceOnNoPageIsOfferedOne(t *testing.T) {
	srv, token := groomer(t)
	page := get(t, srv, "/bookings", token).Body.String()
	whole(t, page)
	if !strings.Contains(page, "2 services are on no page yet") || !strings.Contains(page, `<select id="place-page" name="page"><option value="index">The front page</option>`) {
		t.Fatal("nothing says that the services are on no page")
	}
	place := url.Values{}
	form := page[strings.Index(page, `action="/sections/edit"`):]
	for _, m := range regexp.MustCompile(`<input type="hidden" name="([a-z]+)" value="([^"]*)">`).FindAllStringSubmatch(form[:strings.Index(form, "</form>")], -1) {
		place.Set(m[1], m[2])
	}
	place.Set("page", "about")
	for _, service := range []string{"nails", "groom"} {
		place.Set("service", service)
		if code, loc := postFormLoc(t, srv, token, "/sections/edit", place); code != http.StatusSeeOther || !strings.HasPrefix(loc, "/change?") || !strings.Contains(loc, "page=about") {
			t.Fatalf("%d %s", code, loc)
		}
	}
	if a, b := valueAt(t, srv, "about", "sections.0.booking.service"), valueAt(t, srv, "about", "sections.1.booking.service"); a != "nails" || b != "groom" {
		t.Errorf("put there: %v, %v", a, b)
	}
	if page := get(t, srv, "/bookings", token).Body.String(); strings.Contains(page, "on no page yet") {
		t.Error("it is still offered with everything on a page")
	}
}
