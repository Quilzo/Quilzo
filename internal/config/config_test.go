// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package config

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

var when = time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)

func fresh() *Config {
	return New().WithClock(func() time.Time { return when })
}

// -- the whole point ----------------------------------------------------------

// "Highly customizable, but do not undermine security" is a contradiction only
// where a customer's legitimate need is also what an attacker would ask for.
// The resolution is that nothing is forbidden and nothing is quiet: a weaker
// value needs a reason, and that reason is recorded and reported.
func TestAWeakerValueIsAllowedButNeedsAReason(t *testing.T) {
	c := fresh()
	err := c.Set("publish.require_a11y", "false", "", "dana")
	if err == nil {
		t.Fatal("the accessibility gate was switched off with no reason given")
	}
	var need *ErrNeedsAcceptance
	if !as(err, &need) {
		t.Fatalf("refused with %T, want *ErrNeedsAcceptance: %v", err, err)
	}
	if !strings.Contains(err.Error(), "inaccessible") {
		t.Errorf("the refusal does not say what is given up: %v", err)
	}

	// With a reason, it is simply allowed. This is the half people expect to
	// be missing.
	if err := c.Set("publish.require_a11y", "false", "a migration, staging only",
		"dana"); err != nil {
		t.Fatalf("a reasoned change was still refused: %v", err)
	}
	if c.Bool("publish.require_a11y") {
		t.Error("the setting did not take effect")
	}
}

// And it is reported for as long as it stands, which is what stops an accepted
// risk from becoming a forgotten one.
func TestAnAcceptedRiskIsReportedUntilItIsFixed(t *testing.T) {
	c := fresh()
	if err := c.Set("token.ttl.default", "20000h", "migration from the old "+
		"CMS runs until March", "dana"); err != nil {
		t.Fatal(err)
	}
	w := c.Weakened()
	if len(w) != 1 {
		t.Fatalf("%d weakened settings reported, want 1", len(w))
	}
	if w[0].Accepted == nil {
		t.Fatal("the acceptance was not recorded")
	}
	if w[0].Accepted.Reason == "" || w[0].Accepted.By != "dana" {
		t.Errorf("the record does not say who or why: %+v", w[0].Accepted)
	}

	// Putting it back removes the finding, rather than leaving a stale
	// acceptance attached to a setting that is now fine.
	if err := c.Set("token.ttl.default", "720h", "", "dana"); err != nil {
		t.Fatal(err)
	}
	if len(c.Weakened()) != 0 {
		t.Error("the finding survived the setting being put back")
	}
}

// An acceptance expires, because a decision nobody revisits stops being a
// decision. The reason it was made is usually true for a quarter and rarely
// true for a year.
func TestAnAcceptanceExpires(t *testing.T) {
	now := when
	c := New().WithClock(func() time.Time { return now })
	if err := c.Set("publish.require_a11y", "false", "staging", "dana"); err != nil {
		t.Fatal(err)
	}
	if c.Weakened()[0].Expired {
		t.Fatal("expired immediately")
	}
	now = now.Add(MaxAcceptance + time.Hour)
	if !c.Weakened()[0].Expired {
		t.Error("an acceptance from 90 days ago is still current")
	}
}

// A value weakened by editing the file directly appears with no acceptance,
// and that is the case worth showing loudest: the difference between a
// decision and an accident is whether somebody wrote down why.
func TestAWeakValueWithNoAcceptanceIsStillReported(t *testing.T) {
	c, err := Parse([]byte(`{"values":{"publish.require_a11y":"false"}}`))
	if err != nil {
		t.Fatal(err)
	}
	w := c.Weakened()
	if len(w) != 1 {
		t.Fatalf("%d weakened settings, want 1", len(w))
	}
	if w[0].Accepted != nil {
		t.Error("an acceptance appeared from nowhere")
	}
}

// Most settings have no security dimension and must not ask for a
// justification. Requiring a reason to change a page size trains people to
// type anything into the box that also guards the settings that matter.
func TestOrdinarySettingsChangeWithoutCeremony(t *testing.T) {
	c := fresh()
	for _, tc := range [][2]string{
		{"api.rate.burst", "40"},
		{"review.required_approvals", "2"},
		{"site.csp.extra_img", "cdn.example.com"},
		{"auth.throttle.after", "3"},  // stricter, not weaker
		{"token.ttl.default", "168h"}, // shorter, not weaker
	} {
		if err := c.Set(tc[0], tc[1], "", "dana"); err != nil {
			t.Errorf("%s = %s needed a reason: %v", tc[0], tc[1], err)
		}
	}
	if n := len(c.Weakened()); n != 0 {
		t.Errorf("%d of those were treated as weakening", n)
	}
}

// -- validation ---------------------------------------------------------------

func TestAValueThatDoesNotParseIsRefused(t *testing.T) {
	c := fresh()
	for _, tc := range [][2]string{
		{"auth.throttle.after", "lots"},
		{"auth.throttle.base", "1 second"},
		{"publish.require_a11y", "yes please"},
		{"site.csp.mode", "maybe"},
		{"api.page.max", "-1"},
	} {
		if err := c.Set(tc[0], tc[1], "reason", "dana"); err == nil {
			t.Errorf("%s = %q was accepted", tc[0], tc[1])
		}
	}
}

// The throttle's numbers and the idle sign-out have bounds no reason steps
// outside: past them the limit stops being one, which no circumstance makes
// right.
func TestAValueOutsideItsBoundsIsRefusedWhateverTheReason(t *testing.T) {
	c := fresh()
	for _, tc := range [][2]string{
		{"auth.throttle.after", "11"},
		{"auth.throttle.ceiling", "500"},
		{"auth.throttle.ceiling", "3"},
		{"auth.throttle.base", "100ms"},
		{"auth.throttle.max", "2h"},
		{"auth.lockout.alert", "0"},
		{"auth.lockout.alert", "50"},
		{"session.idle", "0s"},
		{"session.idle", "2h"},
		{"session.idle", "1m"},
	} {
		var out *ErrOutOfBounds
		if err := c.Set(tc[0], tc[1], "a penetration test", "dana"); !errors.As(err, &out) {
			t.Errorf("%s = %s: %v", tc[0], tc[1], err)
		}
	}
	for _, key := range []string{"auth.throttle", "auth.lockout.hard"} {
		if err := c.Set(key, "false", "a reason", "dana"); err == nil {
			t.Errorf("%s is still a setting", key)
		}
	}
}

// A file from before the bounds, or holding a switch that is no longer one,
// still loads: each such value is left out, said, and gone from the file once
// it is saved.
func TestAFileWithARetiredOrOutOfBoundsValueLoadsWithoutIt(t *testing.T) {
	c, err := Parse([]byte(`{"values":{"auth.throttle":"false","auth.lockout.hard":"true",` +
		`"auth.throttle.max":"6h","api.rate.burst":"40"},` +
		`"accepted":[{"key":"auth.throttle","value":"false","reason":"load test"},` +
		`{"key":"auth.throttle.max","value":"6h","reason":"why not"}]}`))
	if err != nil {
		t.Fatalf("the file did not load: %v", err)
	}
	if got := c.Dropped(); len(got) != 3 || !strings.Contains(strings.Join(got, "\n"), "auth.throttle.max: 6h is outside its bounds, 1s to 1h; 15m is used instead") {
		t.Errorf("dropped %q", got)
	}
	if c.Dur("auth.throttle.max") != 15*time.Minute || c.Int("api.rate.burst") != 40 {
		t.Errorf("max %s, burst %d", c.Dur("auth.throttle.max"), c.Int("api.rate.burst"))
	}
	if never, err := Parse([]byte(`{"values":{"session.idle":"0s"}}`)); err != nil || len(never.Dropped()) != 1 ||
		never.Dur("session.idle") != time.Hour {
		t.Errorf("an idle sign-out that was off: %v", err)
	}
	body, _ := c.Bytes()
	for _, gone := range []string{"auth.throttle\"", "auth.lockout.hard", "6h"} {
		if strings.Contains(string(body), gone) {
			t.Errorf("saved with %s still in it: %s", gone, body)
		}
	}
}

// A stored configuration naming a setting this version does not have is
// refused at load, not at first use. Discovering it mid-request means
// discovering it in front of a customer.
func TestAnUnknownSettingIsRefusedAtLoad(t *testing.T) {
	if _, err := Parse([]byte(`{"values":{"auth.thottle":"false"}}`)); err == nil {
		t.Error("a misspelled setting loaded silently, and would have had no " +
			"effect while looking as though it did")
	}
}

func TestAStoredValueThatDoesNotParseIsRefusedAtLoad(t *testing.T) {
	if _, err := Parse([]byte(`{"values":{"api.page.max":"loads"}}`)); err == nil {
		t.Error("a configuration with an unparseable value loaded")
	}
}

// A setting written twice is refused at load, naming it. The file loaded
// with the last one in force and said nothing, so a file that reads
// "network.mode": "offline" to whoever opens it, with an "open" further
// down from a merge or a pasted block, ran open; and `config show` showed
// the open one, beside a file that said otherwise.
//
// Also when the second "values" is spelt "Values": encoding/json matches
// a name to its field without regard to case and adds the second object's
// settings to the first's, so that file loaded, open, while a check of
// names spelt the same let it by.
func TestASettingWrittenTwiceIsRefusedAtLoad(t *testing.T) {
	for _, body := range []string{
		`{"values":{"network.mode":"offline","site.name":"A","network.mode":"open"}}`,
		`{"values":{"network.mode":"offline"},"values":{"network.mode":"open"}}`,
		`{"values":{"network.mode":"offline"},"Values":{"network.mode":"open"}}`,
	} {
		_, err := Parse([]byte(body))
		if err == nil || !strings.Contains(err.Error(), "more than once") {
			t.Errorf("%s loaded: %v", body, err)
		}
	}
	if _, err := Parse([]byte(`{"values":{"network.mode":"offline","site.name":"A"}}`)); err != nil {
		t.Errorf("a file with each setting once: %v", err)
	}
}

// What a file Parse refuses says of one setting, where that can be told:
// the setting itself in a file refused for another reason, and not when the
// file is not JSON, the value is not a string or the setting is written
// twice. The network boundary reads it, so a file with one unknown key
// still says offline.
//
// Written twice includes "values" itself written twice, in any case: the
// second object's settings are added to the first's, so a file whose first
// "values" said offline was read as the open of its second, and the command
// line ran open of a file Parse refused for the very repetition.
func TestOneSettingIsReadFromAFileThatDoesNotLoad(t *testing.T) {
	for _, c := range []struct {
		body, want string
		known      bool
	}{
		{`{"values":{"network.mode":"offline","auth.thottle":"false"}}`, "offline", true},
		{`{"values":{"auth.thottle":"false"}}`, "", true},
		{`{"accepted":[{"key":"x"}],"values":{"api.page.max":"loads","network.mode":"open"}}`, "open", true},
		{``, "", true},
		{`{"values":{"network.mode":"offline","site.na`, "", false},
		{`{"values":{"network.mode":false}}`, "", false},
		{`{"values":"offline"}`, "", false},
		{`{"values":{"network.mode":"offline","network.mode":"open"}}`, "", false},
		{`{"values":{"network.mode":"offline"},"values":{"network.mode":"open"}}`, "", false},
		{`{"values":{"network.mode":"offline"},"Values":{"network.mode":"open"}}`, "", false},
		{`{"values":{"network.mode":"open"},"accepted":[{"key":"a","Key":"b"}]}`, "open", true},
	} {
		got, known := ValueIn([]byte(c.body), "network.mode")
		if got != c.want || known != c.known {
			t.Errorf("%s: %q %v, want %q %v", c.body, got, known, c.want, c.known)
		}
	}
}

// -- the table itself ---------------------------------------------------------

// Every setting has to be explicable, because `config explain` prints this and
// a knob nobody can explain is a knob nobody should turn.
func TestEverySettingExplainsItself(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range All() {
		if seen[s.Key] {
			t.Errorf("%s is declared twice", s.Key)
		}
		seen[s.Key] = true

		if !strings.Contains(s.Key, ".") {
			t.Errorf("%s is not namespaced", s.Key)
		}
		if len(s.Summary) < 8 {
			t.Errorf("%s has no summary", s.Key)
		}
		if len(s.Why) < 40 {
			t.Errorf("%s does not explain itself; `config explain %s` would "+
				"print nothing worth reading", s.Key, s.Key)
		}
		if err := s.Validate(s.Default); err != nil {
			t.Errorf("%s has a default that does not validate: %v", s.Key, err)
		}
		if weak, why := s.IsWeaker(s.Default); weak {
			t.Errorf("%s ships weaker than itself: %s", s.Key, why)
		}
	}
}

// The table and the effective values can be written as JSON, which is what
// `quilzo config list --json` and `config show --json` write. A function in
// a setting made encoding/json refuse the whole document, so both wrote
// nothing and exited 0, and a script asking for the settings was told none.
func TestTheSettingsCanBeWrittenAsJSON(t *testing.T) {
	c := fresh().WithFloors(map[string][]Floor{"token.ttl.default": {{
		Param: "ia-05_odp.01", Declared: "720h", Allows: func(string) bool { return true },
	}}})
	for name, v := range map[string]any{"All": All(), "Effectives": c.Effectives()} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("%s cannot be written as JSON: %v", name, err)
		}
		if !strings.Contains(string(b), `"token.ttl.default"`) {
			t.Errorf("%s as JSON leaves the settings out: %.200s", name, b)
		}
	}
	if b, _ := json.Marshal(c.Effectives()); !strings.Contains(string(b), `"720h"`) {
		t.Error("the policy under a setting is left out of its JSON")
	}
}

// The defaults are the product's security posture, so they are asserted by
// value rather than left to whatever the table happens to say. Changing one
// should require changing this test, deliberately.
func TestTheDefaultsAreTheOnesWeMeanToShip(t *testing.T) {
	c := New()
	for _, tc := range []struct {
		key  string
		want string
	}{
		{"auth.throttle.after", "5"},     // ASVS 5.0 alerting threshold
		{"auth.throttle.ceiling", "100"}, // ASVS 5.0 hourly ceiling
		{"auth.lockout.alert", "5"},      // ASVS 5.0: more than five deserves a reaction
		{"session.idle", "1h"},           // NIST SP 800-63B-4 AAL2's inactivity limit
		{"publish.require_a11y", "true"},
		{"publish.require_types", "true"},
		{"site.csp.mode", "enforce"},
		{"ext.enabled", "false"},
		{"ext.require_pinned", "true"},
	} {
		if got := c.Raw(tc.key); got != tc.want {
			t.Errorf("%s defaults to %q, want %q", tc.key, got, tc.want)
		}
	}
}

// A round trip has to preserve both the values and the reasons, or an
// acceptance is lost on the next write and the finding reappears with nobody
// able to say why it was accepted.
func TestAConfigurationSurvivesARoundTrip(t *testing.T) {
	c := fresh()
	c.Set("api.rate.burst", "40", "", "dana")
	c.Set("token.ttl.default", "20000h", "penetration test window", "sam")

	body, err := c.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	if back.Int("api.rate.burst") != 40 {
		t.Error("a plain value did not survive")
	}
	if back.Dur("token.ttl.default") != 20000*time.Hour {
		t.Error("a weakened value did not survive")
	}
	w := back.Weakened()
	if len(w) != 1 || w[0].Accepted == nil ||
		w[0].Accepted.Reason != "penetration test window" {
		t.Errorf("the acceptance did not survive: %+v", w)
	}
}

func as(err error, target **ErrNeedsAcceptance) bool {
	e, ok := err.(*ErrNeedsAcceptance)
	if ok {
		*target = e
	}
	return ok
}

// Finding STACK-F11. Behind a proxy on another port the base URL has to name
// the port, and the reference compose builds it from the port it publishes;
// on 443 that is https://example.com:443, and every sitemap entry and
// canonical link then named a port nobody types. The scheme's own port is
// the scheme's: it is left out.
func TestASiteBaseURLLeavesOutItsSchemesOwnPort(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com:443":   "https://example.com",
		"http://example.com:80":     "http://example.com",
		"https://[2001:db8::1]:443": "https://[2001:db8::1]",
		"https://example.com:8443":  "https://example.com:8443",
		"http://example.com:443":    "http://example.com:443",
		"https://example.com":       "https://example.com",
	} {
		c := fresh()
		if err := c.Set("site.base_url", in, "", "dana"); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if got := c.Raw("site.base_url"); got != want {
			t.Errorf("%s was kept as %s, want %s", in, got, want)
		}
		if got := SiteBase(in); got != want {
			t.Errorf("SiteBase(%s) = %s, want %s", in, got, want)
		}
	}
}

// On and off are what a person types and what the admin's toggles say, so a
// boolean setting takes them, and stores true or false: every reader of a
// stored boolean parses it with strconv.ParseBool, which knows neither.
func TestABooleanTakesOnAndOffAndStoresTrueOrFalse(t *testing.T) {
	c := fresh()
	for _, tc := range []struct{ in, stored string }{
		{"on", "true"}, {"YES", "true"}, {" enabled ", "true"}, {"1", "true"},
		{"off", "false"}, {"no", "false"}, {"Disabled", "false"},
	} {
		if err := c.Set("publish.require_a11y", tc.in, "a migration, staging only", "dana"); err != nil {
			t.Fatalf("%q was refused: %v", tc.in, err)
		}
		got, ok := c.file.Values["publish.require_a11y"]
		if !ok {
			got = "true" // the default, which is not stored
		}
		if got != tc.stored {
			t.Errorf("%q was stored as %q, want %q", tc.in, got, tc.stored)
		}
	}
	err := c.Set("publish.require_a11y", "maybe", "", "dana")
	if err == nil || !strings.Contains(err.Error(), "not on or off") {
		t.Errorf("maybe was not refused as neither on nor off: %v", err)
	}
	// A number or a duration is left as it was given.
	if s, _ := Lookup("api.rate.burst"); s.Canonical("on") != "on" {
		t.Error("a number setting turned on into a boolean")
	}
}

// "on" is judged as the true it becomes. Every Weaker parses with
// strconv.ParseBool, so a raw "on" read as no value at all: once on was
// accepted, it would have switched a door open with no reason asked.
func TestOnIsWeakerWhereTrueIsWeaker(t *testing.T) {
	c := fresh()
	var need *ErrNeedsAcceptance
	if err := c.Set("models.remote", "on", "", "dana"); !as(err, &need) {
		t.Fatalf("models.remote on was set with no reason: %v", err)
	}
	s, _ := Lookup("models.remote")
	if weaker, _ := s.IsWeaker("yes"); !weaker {
		t.Error("yes was not judged weaker where true is")
	}
}

// Where what a setting is depends on the site, "false" is something somebody
// said, and not the same as nothing said.
func TestADefaultThatDependsOnTheSiteIsWrittenDown(t *testing.T) {
	c := New()
	if err := c.Set("site.offline", "false", "", "dana"); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(c.file)
	if err != nil || c.IsDefault("site.offline") || !strings.Contains(string(b), `"site.offline":"false"`) {
		t.Errorf("it is not written down: %s %v", b, err)
	}
	if err := c.Unset("site.offline"); err != nil || !c.IsDefault("site.offline") {
		t.Errorf("it cannot be taken back: %v", err)
	}
}
