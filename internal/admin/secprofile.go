// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package admin

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/profile"
)

// SecurityProfile is the What runs here screen: what this installation is
// for, which features it therefore runs, the change that set each, and the
// signed manifest that records them (internal/profile).
type SecurityProfile struct {
	// Chosen is the solutions the installation runs, by name, none when
	// nobody has said what it is for: what Get started asks, on every
	// request, so it costs no reading of the manifest.
	Chosen func() []string
	// SwitchSolution turns a solution on or off with a reason, as by, asking
	// for the ready-made packages named with it, and says what became of
	// them. Nil leaves the screen read-only.
	SwitchSolution func(name string, on bool, packages []string, reason string, by Actor) (string, error)
	// View is the profile as it stands.
	View func() (ProfileView, error)
	// Switch turns a feature on or off with a reason, as by. Nil leaves the
	// screen read-only.
	Switch func(feature string, on bool, reason string, by Actor) error
	// Apply makes a profile the store's, starting from it again, with a
	// reason, as by. Nil leaves the screen without the choice.
	Apply func(name, reason string, by Actor) error
	// Manifest is the signed manifest's file, nil when none has been
	// signed.
	Manifest func() ([]byte, error)
}

// ProfileView is the profile as the screen shows it.
type ProfileView struct {
	Profile string
	// Runs is what is in force, in words.
	Runs      string
	Solutions []ProfileSolution
	Since     time.Time
	By        string
	Features  []ProfileFeature
	// Manifest and Key are the signed manifest's digest and the key that
	// signed it; Problem says why it cannot be shown as evidence, when it
	// cannot.
	Manifest, Key, Problem string
}

// ProfileSolution is one solution on the screen, with what switching it the
// other way would change, or why it cannot be.
type ProfileSolution struct {
	profile.Solution
	On      bool
	Chosen  *profile.Chosen
	Offers  []ProfilePackage
	Would   *profile.Difference
	Refused string
}

// ProfilePackage is a ready-made package that suits a solution. State is
// "installed" or "waiting", or empty for one this store has not got.
type ProfilePackage struct {
	Name, Title, About, State string
	// Brought is one the solution comes with unless a person says not.
	Brought bool
}

// ProfileFeature is one feature on the screen.
type ProfileFeature struct {
	profile.Feature
	On     bool
	Change *profile.Change
}

// Where is everywhere the feature is reached, for the screen to say what
// switching it off closes.
func (f ProfileFeature) Where() string {
	var parts []string
	for _, c := range f.Commands {
		parts = append(parts, "quilzo "+c)
	}
	parts = append(parts, f.Admin...)
	parts = append(parts, f.Site...)
	return strings.Join(parts, ", ")
}

func declareSecprofile() {
	registerScreens(screens{module: "profile", routes: []screenRoute{
		{"/security/profile", (*Server).handleSecurityProfile},
		{"/security/profile/solution", (*Server).handleSolution},
		{"/security/profile/act", (*Server).handleSecurityProfileAct},
		{"/security/profile/manifest.json", (*Server).handleSecurityProfileManifest},
	}})
}

func (s *Server) handleSecurityProfile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.assuranceReader(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	data := map[string]any{"Nav": "security", "Title": "What runs here", "Principal": p,
		"Message": q.Get("m"), "Error": q.Get("e"), "Field": q.Get("f")}
	if s.SecurityProfile == nil || s.SecurityProfile.View == nil {
		data["Off"] = true
		s.render(w, r, "secprofile.html", data)
		return
	}
	v, err := s.SecurityProfile.View()
	if err != nil {
		data["Error"] = err.Error()
	}
	data["View"] = v
	data["Said"] = v.Profile != profile.Standard
	data["CanSwitch"] = s.SecurityProfile.Switch != nil && s.allows(p, auth.ActGrant, "/")
	data["CanApply"] = s.SecurityProfile.Apply != nil && s.allows(p, auth.ActGrant, "/")
	data["Starts"] = startsAgain(v)
	data["HasManifest"] = v.Manifest != "" && s.SecurityProfile.Manifest != nil
	s.render(w, r, "secprofile.html", data)
}

// startAgain is one thing an installation can start again from.
type startAgain struct{ Name, Title, What string }

// startsAgain is what this installation can start again from: the solutions
// it runs without the changes made since, when there are any, and the two
// it does not run.
func startsAgain(v ProfileView) []startAgain {
	var out []startAgain
	changed := slices.ContainsFunc(v.Features, func(f ProfileFeature) bool { return f.Change != nil })
	if changed && v.Profile != profile.Standard {
		out = append(out, startAgain{v.Profile, sentenceCase(v.Runs), "as chosen, without the changes made to single features since"})
	}
	if v.Profile != profile.Security {
		out = append(out, startAgain{profile.Security, "The security profile", "the security programme alone, with every feature it has no use for off"})
	}
	if v.Profile != profile.Standard || changed {
		out = append(out, startAgain{profile.Standard, "The standard profile", "everything on, as before anybody said what this installation is for"})
	}
	return out
}

// handleSolution is one solution before it is switched: what it is for, and
// exactly what switching it would change.
func (s *Server) handleSolution(w http.ResponseWriter, r *http.Request) {
	p, ok := s.assuranceReader(w, r)
	if !ok {
		return
	}
	if s.SecurityProfile == nil || s.SecurityProfile.View == nil {
		http.Error(w, "this build keeps no profile", http.StatusServiceUnavailable)
		return
	}
	v, err := s.SecurityProfile.View()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	i := slices.IndexFunc(v.Solutions, func(sol ProfileSolution) bool { return sol.Name == r.URL.Query().Get("name") })
	if i < 0 {
		http.NotFound(w, r)
		return
	}
	sol := v.Solutions[i]
	s.render(w, r, "secsolution.html", map[string]any{"Nav": "security", "Title": sol.Title, "Principal": p, "Solution": sol,
		"CanSwitch": s.SecurityProfile.SwitchSolution != nil && s.allows(p, auth.ActGrant, "/"),
		// The first says what the installation is for, and needs no reason
		// beyond itself (profile.State.SwitchSolutions).
		"NeedsReason": v.Profile != profile.Standard || !v.Since.IsZero(), "Error": r.URL.Query().Get("e")})
}

// switchSolution is the form that switches one, sent from its own screen.
func (s *Server) switchSolution(w http.ResponseWriter, r *http.Request, p principal, name string) {
	sol, known := profile.SolutionNamed(name)
	back := func(k, v string) {
		to := "/security/profile?" + k + "=" + url.QueryEscape(v)
		if k == "e" && known {
			to = "/security/profile/solution?name=" + url.QueryEscape(name) + "&e=" + url.QueryEscape(v)
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
	switch {
	case !known:
		back("e", "choose a solution to switch")
		return
	case s.SecurityProfile == nil || s.SecurityProfile.SwitchSolution == nil:
		back("e", "switching solutions is not wired up in this build")
		return
	}
	on := r.FormValue("to") == "on"
	// Every package the form offered and the person left out is left out:
	// an empty list, and not the ones it comes with.
	packages := append([]string{}, r.Form["package"]...)
	said, err := s.SecurityProfile.SwitchSolution(name, on, packages, strings.TrimSpace(r.FormValue("reason")), p.actor())
	if err != nil {
		back("e", sentenceCase(err.Error()))
		return
	}
	back("m", sol.Title+" is switched "+map[bool]string{true: "on", false: "off"}[on]+". "+said+
		"The decision is in the audit log and the signed manifest.")
}

// handleSecurityProfileAct switches one feature or one solution, or starts
// again from a profile, for an administrator, with the reason the form asks
// for.
func (s *Server) handleSecurityProfileAct(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	p, ok := s.requireAuth(w, r)
	if !ok {
		return
	}
	if !s.can(w, r, p, auth.ActGrant, "/") {
		return
	}
	feature := r.FormValue("feature")
	if name := r.FormValue("solution"); name != "" {
		s.switchSolution(w, r, p, name)
		return
	}
	apply := r.FormValue("apply")
	if apply != "" {
		// The field an error is named beside is the application's.
		feature = "apply"
	}
	back := func(k, v string) {
		to := "/security/profile?" + k + "=" + url.QueryEscape(v)
		if k == "e" {
			to += "&f=" + url.QueryEscape(feature) + "#reason-" + url.PathEscape(feature)
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
	if apply != "" {
		s.applyProfile(w, r, p, apply, back)
		return
	}
	if s.SecurityProfile == nil || s.SecurityProfile.Switch == nil {
		back("e", "switching features is not wired up in this build")
		return
	}
	f, known := profile.Lookup(feature)
	if !known {
		back("e", "choose a feature to switch")
		return
	}
	on := r.FormValue("to") == "on"
	reason := strings.TrimSpace(r.FormValue("reason"))
	if reason == "" {
		back("e", "Give a reason: switching "+f.Title+" changes what this installation runs, and the record keeps why.")
		return
	}
	if err := s.SecurityProfile.Switch(feature, on, reason, p.actor()); err != nil {
		back("e", err.Error())
		return
	}
	if on {
		back("m", f.Title+" is switched back on. The change and its reason are in the audit log and the signed manifest.")
		return
	}
	back("m", f.Title+" is switched off. The change and its reason are in the audit log and the signed manifest.")
}

// applyProfile is the form that applies another profile, with the reason
// it asks for: what this installation runs changes, and the record keeps
// why.
func (s *Server) applyProfile(w http.ResponseWriter, r *http.Request, p principal, name string, back func(k, v string)) {
	if s.SecurityProfile == nil || s.SecurityProfile.Apply == nil {
		back("e", "applying a profile is not wired up in this build")
		return
	}
	title := map[string]string{profile.Security: "the security profile", profile.Standard: "the standard profile",
		profile.BySolution: "the solutions it is for"}[name]
	if title == "" {
		back("e", "choose what to start again from")
		return
	}
	reason := strings.TrimSpace(r.FormValue("reason"))
	if reason == "" {
		back("e", "Give a reason: applying "+title+" changes what this installation runs, and the record keeps why.")
		return
	}
	if err := s.SecurityProfile.Apply(name, reason, p.actor()); err != nil {
		back("e", err.Error())
		return
	}
	back("m", "This installation runs "+title+" now. The change and its reason are in the audit log and the signed manifest.")
}

// handleSecurityProfileManifest is the signed manifest, to download and hand
// to an auditor.
func (s *Server) handleSecurityProfileManifest(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.assuranceReader(w, r); !ok {
		return
	}
	if s.SecurityProfile == nil || s.SecurityProfile.Manifest == nil {
		http.Error(w, "this build keeps no feature manifest", http.StatusServiceUnavailable)
		return
	}
	body, err := s.SecurityProfile.Manifest()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if body == nil {
		http.Error(w, "no feature manifest has been signed: nobody has said what this installation is for", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="quilzo.feature-manifest.json"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}
