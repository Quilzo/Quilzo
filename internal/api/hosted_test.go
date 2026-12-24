// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/quilzo/quilzo/internal/auth"
)

// answeredBy has the server answer an address with a line that says it
// was, as the program does, and gives a token that may read it.
func answeredBy(key, path string) func(t *testing.T, s *Server) (string, string) {
	return func(t *testing.T, s *Server) (string, string) {
		if s.Hosted == nil {
			s.Hosted = map[string]HostedRoute{}
		}
		s.Hosted[key] = func(w http.ResponseWriter, r *http.Request, tok *auth.Token) {
			writeJSON(w, http.StatusOK, map[string]string{"answered": r.URL.Path, "for": tok.Principal})
		}
		return path, officer(t, s)
	}
}

func init() {
	for tmpl, ex := range map[string][2]string{
		"/api/v1/profile":                 {"GET /api/v1/profile", "/api/v1/profile"},
		"/api/v1/profile/solutions":       {"POST /api/v1/profile/solutions", "/api/v1/profile/solutions"},
		"/api/v1/profile/apply":           {"POST /api/v1/profile/apply", "/api/v1/profile/apply"},
		"/api/v1/profile/features/{name}": {"POST /api/v1/profile/features/", "/api/v1/profile/features/boards"},
		"/api/v1/attestations":            {"GET /api/v1/attestations", "/api/v1/attestations"},
		"/api/v1/attestations/publish":    {"POST /api/v1/attestations/publish", "/api/v1/attestations/publish"},
		"/api/v1/public/target":           {"GET /api/v1/public/target", "/api/v1/public/target"},
		"/api/v1/public/send":             {"POST /api/v1/public/send", "/api/v1/public/send"},
	} {
		moduleExamples[tmpl] = answeredBy(ex[0], ex[1])
	}
}

// A server that was not given what answers these routes says it does not
// serve them, and a read is refused to somebody with no role in the
// compliance area before the program is asked at all.
func TestAHostedRouteIsAnsweredByTheProgramOrNotServed(t *testing.T) {
	s, reader, _ := setup(t)
	path, tok := answeredBy("GET /api/v1/profile", "/api/v1/profile")(t, s)
	if w := req(t, s, "GET", path, tok, nil, nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"olu"`) ||
		!strings.Contains(w.Body.String(), `"/api/v1/profile"`) {
		t.Errorf("the program's answer: %d %s", w.Code, w.Body)
	}
	asked := false
	s.Hosted["GET /api/v1/profile"] = func(http.ResponseWriter, *http.Request, *auth.Token) { asked = true }
	if w := req(t, s, "GET", path, reader, nil, nil); w.Code != http.StatusForbidden || asked {
		t.Errorf("a reader of the site: %d, and the program was asked: %v", w.Code, asked)
	}
	for _, line := range [][2]string{{"POST", "/api/v1/profile/apply"}, {"PUT", "/api/v1/attestations"}, {"GET", "/api/v1/attestations"}} {
		if w := req(t, s, line[0], line[1], tok, nil, nil); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "not served here") {
			t.Errorf("%s %s on a server that does not answer it: %d %s", line[0], line[1], w.Code, w.Body)
		}
	}
}
