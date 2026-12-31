// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package config is every knob this program has, with defaults that are safe
// and an explicit, recorded way to move any of them.
//
// The requirement was "highly customizable, but do not undermine security",
// and those pull against each other in exactly one place: the settings where a
// customer's legitimate operational need — a longer token life, a higher rate
// limit, a disabled gate — is also what an attacker would ask for. Everything
// else is preference and should simply be settable.
//
// Three ways to resolve that, two of them bad:
//
//   - Refuse to allow the weak value. Customers who need it patch the binary,
//     fork, or run the gate elsewhere with no record at all. The setting has
//     not been prevented, only hidden.
//   - Allow it silently. Then the difference between a considered decision and
//     an accident is invisible, including to the person who has to answer for
//     it later.
//   - Allow it, require a reason, record it, expire it, and report it until it
//     is fixed or renewed.
//
// The third is what this does, and it is the same shape as `posture suppress`,
// which accepts a risk for at most ninety days with a name attached. A setting
// weaker than its floor is not blocked; it needs --accept-risk with a reason,
// the acceptance goes in the audit log, and the posture scan reports it as a
// finding for as long as it stands. Nothing is forbidden. Nothing is quiet.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Kind is a setting's type, which decides how a value is parsed and validated.
type Kind string

const (
	Int      Kind = "int"
	Duration Kind = "duration"
	Bool     Kind = "bool"
	Text     Kind = "text"
	List     Kind = "list" // comma-separated
)

// Setting describes one knob: what it is, what it defaults to, and — when it
// has a security dimension — what makes a value weaker than the default.
type Setting struct {
	Key     string
	Kind    Kind
	Default string
	Summary string
	// Why explains what the setting is for, shown by `config explain`. Written
	// for somebody deciding whether to change it, not for somebody who already
	// knows what it does.
	Why string
	// Weaker reports whether a value gives up security relative to the
	// default, and says what is given up. Nil means the setting has no
	// security dimension and can be set freely — most of them.
	//
	// A function rather than a numeric floor because "weaker" is not always a
	// direction on a number: a longer token life is weaker, a longer lockout
	// is weaker in a different way (denial of service against real users), and
	// turning a gate off is weaker regardless of type.
	//
	// Left out of JSON, which has no form for a function: encoding/json
	// refuses the whole value for one, so `quilzo config list --json`,
	// `config show` and `config explain` wrote nothing and exited 0.
	Weaker func(value string) (bool, string) `json:"-"`
	// TurnedOff is what is given up when a protection that starts off, and
	// was turned on, is turned off again. Its default is not weaker than
	// itself, so Weaker has nothing to say of it, and one person could turn
	// it off with no reason and nothing reported it.
	TurnedOff string `json:",omitempty"`
	// Controls and OWASP tie the setting to the frameworks an enterprise is
	// audited against, so a reviewer can find it from their side.
	Controls []string
	OWASP    string
	// Params are the NIST SP 800-53 organisation-defined parameters this
	// setting is the value of, by their OSCAL ids (ac-07_odp.01). The
	// organisation's policy declares those values (internal/odp), and the
	// declaration becomes this setting's floor.
	Params []string
}

// Floor is the organisation's policy standing under a setting: a value it
// declared for a NIST parameter, which this setting may meet or exceed and
// may not fall below. Changing the floor itself takes two administrators
// (internal/odp); changing the setting within it takes one.
type Floor struct {
	// Param is the parameter declared, and Declared its value as written.
	Param    string
	Declared string
	// Allows reports whether a value of this setting meets the declaration.
	// Left out of JSON, as Setting.Weaker is, for the same reason.
	Allows func(value string) bool `json:"-"`
	// Broken, when set, is why the policy could not be read: every change to
	// the setting is refused until it can, because a floor nobody can read
	// is not a floor anybody may step below.
	Broken string
}

// ErrBelowPolicy is a change the organisation's policy does not allow.
type ErrBelowPolicy struct {
	Key   string
	Value string
	Floor Floor
}

func (e *ErrBelowPolicy) Error() string {
	if e.Floor.Broken != "" {
		return fmt.Sprintf("%s is set by the organisation's policy, which cannot be read (%s), "+
			"so it is not changed until the policy is repaired", e.Key, e.Floor.Broken)
	}
	return fmt.Sprintf("%s = %s is below the organisation's policy: %s is declared as %q.\n"+
		"  A setting may be stricter than the policy, never weaker. Changing the policy takes two "+
		"administrators: quilzo policy propose %s=VALUE --reason \"why\"",
		e.Key, e.Value, e.Floor.Param, e.Floor.Declared, e.Floor.Param)
}

// AcceptedRisk records a deliberate decision to run weaker than the default.
type AcceptedRisk struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Reason string `json:"reason"`
	By     string `json:"by"`
	At     string `json:"at"`
	// Until is when the acceptance lapses. An acceptance that never expires is
	// a decision nobody revisits, and the reason it was made stops being true
	// long before anybody notices.
	Until string `json:"until"`
}

// MaxAcceptance is how long a risk may be accepted for.
//
// Ninety days matches the posture suppressions, and the number matters less
// than the fact that there is one: it forces the question to be asked again by
// somebody who can see whether the reason still holds.
const MaxAcceptance = 90 * 24 * time.Hour

// File is what is stored.
type File struct {
	Values   map[string]string `json:"values,omitempty"`
	Accepted []AcceptedRisk    `json:"accepted,omitempty"`
}

// Config is the effective configuration.
type Config struct {
	file   File
	now    func() time.Time
	floors map[string][]Floor
	// dropped are the values Parse left out, each with why.
	dropped []string
}

// retired are settings this version no longer has, with what replaced each.
// Each was a way to weaken something that can no longer be weakened, so a
// file still holding one loads without it, rather than not at all.
var retired = map[string]string{
	"auth.throttle":     "throttling is always on",
	"auth.lockout.hard": "smart lockout locks out the places failures come from instead",
}

// Dropped are the values in the file this configuration left out, and why:
// a retired setting, or a value outside a setting's hard bounds. Saving the
// configuration removes them from the file.
func (c *Config) Dropped() []string { return c.dropped }

// WithFloors attaches the organisation's policy, by setting key. Set and
// Unset refuse a value below any floor; reading is unaffected.
func (c *Config) WithFloors(f map[string][]Floor) *Config { c.floors = f; return c }

// Floors is the policy standing under a setting.
func (c *Config) Floors(key string) []Floor { return c.floors[key] }

// belowFloor is the first floor a value does not meet.
func (c *Config) belowFloor(key, value string) *ErrBelowPolicy {
	for _, f := range c.floors[key] {
		if f.Broken != "" || f.Allows == nil || !f.Allows(value) {
			return &ErrBelowPolicy{Key: key, Value: value, Floor: f}
		}
	}
	return nil
}

// Unmet is every setting whose current value is below the policy: the state
// Set cannot reach, so the file was edited by hand or the policy was
// declared after the value was set. Upkeep puts each one back.
func (c *Config) Unmet() []ErrBelowPolicy {
	var out []ErrBelowPolicy
	for _, s := range settings {
		if e := c.belowFloor(s.Key, c.Raw(s.Key)); e != nil && e.Floor.Broken == "" {
			out = append(out, *e)
		}
	}
	return out
}

// New returns a configuration with nothing overridden.
func New() *Config {
	return &Config{
		file: File{Values: map[string]string{}},
		now:  time.Now,
	}
}

// Parse reads a stored configuration.
func Parse(body []byte) (*Config, error) {
	c := New()
	if len(strings.TrimSpace(string(body))) == 0 {
		return c, nil
	}
	if err := json.Unmarshal(body, &c.file); err != nil {
		return nil, fmt.Errorf("the configuration is not readable: %w", err)
	}
	// A name written twice is refused rather than read as the last one.
	// encoding/json keeps the last without a word, so a file that reads
	// "network.mode": "offline" to whoever opens it, with an "open" further
	// down from a merge or a pasted block, ran open, and `config show`
	// showed the open one beside a file that said otherwise.
	if twice := duplicated(body); len(twice) > 0 {
		return nil, fmt.Errorf("%q is written more than once in the configuration, and only the "+
			"last would be in force: keep the one meant and remove the rest", twice[0])
	}
	if c.file.Values == nil {
		c.file.Values = map[string]string{}
	}
	// Refused at load rather than at use. A configuration holding a value that
	// cannot be parsed is a configuration whose effective behaviour nobody can
	// predict, and finding that out when the setting is first read means
	// finding out in the middle of serving a request.
	for key, v := range c.file.Values {
		if why, ok := retired[key]; ok {
			c.drop(key, fmt.Sprintf("%s is no longer a setting: %s", key, why))
			continue
		}
		s, ok := Lookup(key)
		if !ok {
			return nil, fmt.Errorf(
				"%q is not a setting this version knows about. Remove it, or "+
					"check `quilzo config list` for the current name", key)
		}
		// A file edited by hand may say on or yes; stored, it says true,
		// which is what every reader of a boolean parses.
		if cv := s.Canonical(v); cv != v {
			v = cv
			c.file.Values[key] = v
		}
		if err := s.Validate(v); err != nil {
			// Its default instead: the bounds are where a value stops being
			// safe, and the default is inside them.
			var out *ErrOutOfBounds
			if errors.As(err, &out) {
				c.drop(key, fmt.Sprintf("%s: %s; %s is used instead", key, err, s.Default))
				continue
			}
			return nil, fmt.Errorf("%s: %w", key, err)
		}
	}
	for key := range retired {
		c.dropAcceptance(key)
	}
	sort.Strings(c.dropped)
	return c, nil
}

// duplicated is every name an object in a JSON document gives more than
// once, in the order each is first repeated; nothing for a document that is
// not JSON, which Unmarshal has refused before this is asked.
//
// Names are compared without regard to case, as encoding/json matches a
// name to a struct's field. Compared as spelt, "values" followed by
// "Values" passed as two names, and Unmarshal added the second object's
// settings to the first's: a file that said "network.mode": "offline"
// first loaded open. Every setting's name is lower case, so two spellings
// of one in "values" are a mistake either way.
func duplicated(body []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(body))
	var twice []string
	var walk func() error
	walk = func() error {
		t, err := dec.Token()
		if err != nil {
			return err
		}
		switch t {
		case json.Delim('{'):
			var seen []string
			for dec.More() {
				k, err := dec.Token()
				if err != nil {
					return err
				}
				name, _ := k.(string)
				again := slices.ContainsFunc(seen, func(n string) bool { return strings.EqualFold(n, name) })
				if again && !slices.Contains(twice, name) {
					twice = append(twice, name)
				}
				seen = append(seen, name)
				if err := walk(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		case json.Delim('['):
			for dec.More() {
				if err := walk(); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		}
		return nil
	}
	if walk() != nil {
		return nil
	}
	return twice
}

// ValueIn is what a stored configuration says of one setting when the file
// as a whole does not load: the value written, "" for one not written, and
// whether that can be told. It cannot be when the file is not JSON (one cut
// off by a full disk), the value is not a string, or it is written twice,
// "values" itself included: Unmarshal adds a second "values" object's
// settings to the first's, so the first's offline was read as the second's
// open.
//
// For the network boundary, which has to know whether the deployment is
// offline before any command runs, including a command whose own reading of
// the configuration fails. It read the file through Parse and took the
// default, open, whenever Parse refused it, so one unknown key, a value of
// the wrong type or a truncated file ran every command with the network on
// at a deployment that had turned it off. Nothing here validates the value:
// whoever asks decides what is acceptable.
func ValueIn(body []byte, key string) (string, bool) {
	if len(strings.TrimSpace(string(body))) == 0 {
		return "", true
	}
	var f struct {
		Values map[string]json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(body, &f); err != nil {
		return "", false
	}
	for _, name := range duplicated(body) {
		if strings.EqualFold(name, key) || strings.EqualFold(name, "values") {
			return "", false
		}
	}
	raw, set := f.Values[key]
	if !set {
		return "", true
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", false
	}
	return v, true
}

func (c *Config) drop(key, why string) {
	delete(c.file.Values, key)
	c.dropAcceptance(key)
	c.dropped = append(c.dropped, why)
}

// WithClock is for tests, which cannot wait ninety days.
func (c *Config) WithClock(now func() time.Time) *Config { c.now = now; return c }

// Bytes serialises the configuration.
func (c *Config) Bytes() ([]byte, error) {
	// Sorted so a configuration under version control produces a readable
	// diff rather than a reordering of the whole file.
	sort.Slice(c.file.Accepted, func(i, j int) bool {
		return c.file.Accepted[i].Key < c.file.Accepted[j].Key
	})
	return json.MarshalIndent(c.file, "", "  ")
}

// -- reading -----------------------------------------------------------------

// Raw returns the effective string value of a setting.
func (c *Config) Raw(key string) string {
	s, ok := Lookup(key)
	if !ok {
		return ""
	}
	if v, set := c.file.Values[key]; set {
		return v
	}
	return s.Default
}

// Int returns a setting as a number. A setting that does not parse returns its
// default, because Parse already refused anything that does not — reaching
// here with a bad value means the caller built a Config by hand.
func (c *Config) Int(key string) int {
	n, err := strconv.Atoi(c.Raw(key))
	if err != nil {
		s, _ := Lookup(key)
		n, _ = strconv.Atoi(s.Default)
	}
	return n
}

// Dur returns a setting as a duration, which may be written in days or
// weeks (ParseDuration).
func (c *Config) Dur(key string) time.Duration {
	d, err := ParseDuration(c.Raw(key))
	if err != nil {
		s, _ := Lookup(key)
		d, _ = ParseDuration(s.Default)
	}
	return d
}

// Bool returns a setting as a boolean.
func (c *Config) Bool(key string) bool {
	b, err := strconv.ParseBool(c.Raw(key))
	if err != nil {
		s, _ := Lookup(key)
		b, _ = strconv.ParseBool(s.Default)
	}
	return b
}

// Strings returns a list setting, empty entries dropped.
func (c *Config) Strings(key string) []string {
	var out []string
	for _, p := range strings.Split(c.Raw(key), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// IsDefault reports whether a setting has not been overridden.
func (c *Config) IsDefault(key string) bool {
	_, set := c.file.Values[key]
	return !set
}

// -- writing -----------------------------------------------------------------

// ErrNeedsAcceptance is returned when a value is weaker than the default and
// no reason was given. It carries what is given up, so the caller can print it
// rather than inventing its own wording.
type ErrNeedsAcceptance struct {
	Key   string
	Value string
	Why   string
}

func (e *ErrNeedsAcceptance) Error() string {
	return fmt.Sprintf(
		"%s = %s gives up security: %s\n"+
			"  This is allowed. It needs a reason, which is recorded in the "+
			"audit log and reported by `quilzo posture scan` until it is "+
			"changed back or renewed:\n"+
			"    quilzo config set %s %s --accept-risk \"why this is right here\"",
		e.Key, e.Value, e.Why, e.Key, e.Value)
}

// Set changes a setting.
//
// A value weaker than the default needs a reason. Everything else is simply
// set, because most settings have no security dimension and asking for a
// justification to change a page size trains people to type anything into the
// box that also guards the settings that matter.
func (c *Config) Set(key, value, reason, by string) error {
	s, ok := Lookup(key)
	if !ok {
		return fmt.Errorf("%q is not a setting; `quilzo config list` shows "+
			"every one", key)
	}
	if key == "site.base_url" {
		value = SiteBase(value)
	}
	value = s.Canonical(value)
	if err := s.Validate(value); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	// The organisation's floor before the shipped default's: no reason
	// accepts a value the policy rules out, because the policy is a decision
	// two administrators made and one cannot undo it by explaining.
	if e := c.belowFloor(key, value); e != nil {
		return e
	}

	if weaker, why := c.GivesUp(key, value); weaker {
		if strings.TrimSpace(reason) == "" {
			return &ErrNeedsAcceptance{Key: key, Value: value, Why: why}
		}
		now := c.now()
		c.dropAcceptance(key)
		c.file.Accepted = append(c.file.Accepted, AcceptedRisk{
			Key: key, Value: value, Reason: strings.TrimSpace(reason),
			By: by, At: now.UTC().Format(time.RFC3339),
			Until: now.Add(MaxAcceptance).UTC().Format(time.RFC3339),
		})
	} else {
		// Back to a safe value, so the acceptance goes with it rather than
		// lingering to be reported about a setting that is now fine.
		c.dropAcceptance(key)
	}

	if s.same(value, s.Default) {
		delete(c.file.Values, key)
		return nil
	}
	c.file.Values[key] = value
	return nil
}

// Put sets a value the organisation's policy requires, as two
// administrators approved it. Validated like any other. A value still
// weaker than the shipped default is recorded as accepted with the policy
// as the reason, on the same ninety-day clock as any acceptance, so the
// question comes round again rather than the value going quiet.
func (c *Config) Put(key, value, reason, by string) error {
	s, ok := Lookup(key)
	if !ok {
		return fmt.Errorf("%q is not a setting", key)
	}
	value = s.Canonical(value)
	if err := s.Validate(value); err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	c.dropAcceptance(key)
	if weaker, _ := s.IsWeaker(value); weaker {
		now := c.now()
		c.file.Accepted = append(c.file.Accepted, AcceptedRisk{
			Key: key, Value: value, Reason: reason, By: by,
			At: now.UTC().Format(time.RFC3339), Until: now.Add(MaxAcceptance).UTC().Format(time.RFC3339),
		})
	}
	if s.same(value, s.Default) {
		delete(c.file.Values, key)
		return nil
	}
	c.file.Values[key] = value
	return nil
}

// GivesUp reports whether setting key to value gives up security as the
// configuration stands, and what: a value weaker than the default, or a
// protection turned off that is on now. One turned off before still counts,
// or saying it twice would drop the reason and the report.
func (c *Config) GivesUp(key, value string) (bool, string) {
	s, ok := Lookup(key)
	if !ok {
		return false, ""
	}
	if weaker, why := s.IsWeaker(value); weaker {
		return true, why
	}
	if on, err := strconv.ParseBool(value); s.TurnedOff == "" || err != nil || on {
		return false, ""
	}
	if !c.Bool(key) && c.acceptance(key) == nil {
		return false, ""
	}
	return true, s.TurnedOff
}

// Unset returns a setting to its default.
func (c *Config) Unset(key string) error {
	s, ok := Lookup(key)
	if !ok {
		return fmt.Errorf("%q is not a setting", key)
	}
	if e := c.belowFloor(key, s.Default); e != nil {
		return e
	}
	if gives, why := c.GivesUp(key, s.Default); gives {
		return &ErrNeedsAcceptance{Key: key, Value: s.Default, Why: why}
	}
	delete(c.file.Values, key)
	c.dropAcceptance(key)
	return nil
}

func (c *Config) dropAcceptance(key string) {
	kept := c.file.Accepted[:0]
	for _, a := range c.file.Accepted {
		if a.Key != key {
			kept = append(kept, a)
		}
	}
	c.file.Accepted = kept
}

// -- reporting ---------------------------------------------------------------

// Effective is one setting as it currently stands.
type Effective struct {
	Setting   Setting
	Value     string
	Overriden bool
	// Weaker and Why describe the security cost, if any.
	Weaker bool
	Why    string
	// Accepted is the recorded decision, when there is one. A weaker value
	// with no acceptance is the state that should not be reachable through
	// Set — it means the file was edited by hand.
	Accepted *AcceptedRisk
	Expired  bool
	// Floors is the organisation's policy under this setting, if any.
	Floors []Floor
}

// Shown is the value as the Settings screen and `config show` print it:
// a duration in its largest whole unit, so 1440h reads as 60d. Value is
// still what is stored, which is what the JSON carries.
func (e Effective) Shown() string { return e.Setting.show(e.Value) }

// Shown is a setting's value as Effective.Shown says it, for a message
// about one setting: Settings said "is now 2160h" under a table saying
// 90d, to somebody who had typed 90d.
func (c *Config) Shown(key string) string {
	s, _ := Lookup(key)
	return s.show(c.Raw(key))
}

// Effectives returns every setting, in declaration order.
func (c *Config) Effectives() []Effective {
	out := make([]Effective, 0, len(settings))
	for _, s := range settings {
		v := c.Raw(s.Key)
		e := Effective{Setting: s, Value: v, Overriden: !c.IsDefault(s.Key), Floors: c.floors[s.Key]}
		if e.Weaker, e.Why = s.IsWeaker(v); !e.Weaker && !c.Bool(s.Key) {
			if gives, why := c.GivesUp(s.Key, v); gives {
				e.Weaker, e.Why = true, why
			}
		}
		if a := c.acceptance(s.Key); a != nil {
			e.Accepted = a
			if until, err := time.Parse(time.RFC3339, a.Until); err == nil {
				e.Expired = c.now().After(until)
			}
		}
		out = append(out, e)
	}
	return out
}

func (c *Config) acceptance(key string) *AcceptedRisk {
	for i := range c.file.Accepted {
		if c.file.Accepted[i].Key == key {
			return &c.file.Accepted[i]
		}
	}
	return nil
}

// Weakened returns the settings currently running weaker than their
// default, and the protections that were on and were turned off.
//
// This is what the posture scan reports on. A value that was weakened by
// editing the file directly appears here with no acceptance, which is the
// case worth showing loudest: the difference between a decision and an
// accident is exactly whether somebody wrote down why.
func (c *Config) Weakened() []Effective {
	var out []Effective
	for _, e := range c.Effectives() {
		if e.Weaker {
			out = append(out, e)
		}
	}
	return out
}

// SiteBase is a site's base URL with the scheme's own port left out.
//
// https://example.com:443/about and https://example.com/about are one page,
// and a sitemap, a canonical link or a newsletter's link should name it the
// way people do. The reference compose builds the site's address from the
// port Caddy is published on, so that it is right on any port -- and on 443
// that address was https://example.com:443, in every link the site made.
// Any other port, and anything that is not a URL with a host, is left as it
// was given, for the setting's own check to judge.
func SiteBase(v string) string {
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || u.User != nil {
		return v
	}
	if p := u.Port(); !(u.Scheme == "https" && p == "443") && !(u.Scheme == "http" && p == "80") {
		return v
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u.Host = host
	return u.String()
}
