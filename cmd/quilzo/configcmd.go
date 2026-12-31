// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/config"
	"github.com/quilzo/quilzo/internal/dual"
	"github.com/quilzo/quilzo/internal/throttle"
)

func configPath(root string) string { return filepath.Join(root, "config.json") }

// loadConfig reads the store's configuration.
//
// A broken configuration is fatal rather than ignored. The alternative — fall
// back to defaults and carry on — means a typo silently returns the store to
// stock settings, and the operator's whole configuration stops applying at the
// moment they are least likely to check.
func loadConfig(root string) (*config.Config, error) {
	body, err := atomicfile.Read(configPath(root))
	if os.IsNotExist(err) {
		return config.New().WithFloors(floorsFor(root)), nil
	}
	if err != nil {
		return nil, err
	}
	c, err := config.Parse(body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configPath(root), err)
	}
	// The organisation's policy stands under the settings it governs, on
	// every surface that changes one, because every one loads through here.
	return c.WithFloors(floorsFor(root)), nil
}

func saveConfig(root string, c *config.Config) error {
	body, err := c.Bytes()
	if err != nil {
		return err
	}
	return atomicfile.Write(configPath(root), append(body, '\n'), 0o600)
}

// throttlePolicy turns the configuration into a throttle policy.
//
// One place, so the CLI, the admin interface and the API cannot end up with
// three different ideas of how many attempts are free.
func throttlePolicy(c *config.Config) throttle.Policy {
	return throttle.Policy{
		After:   c.Int("auth.throttle.after"),
		Ceiling: c.Int("auth.throttle.ceiling"),
		Base:    c.Dur("auth.throttle.base"),
		Max:     c.Dur("auth.throttle.max"),
		Window:  time.Hour,
		Alert:   c.Int("auth.lockout.alert"),
	}
}

// sharePolicy is the throttle policy for the share sheet.
//
// Derived from the form policy rather than configured separately, because two
// sets of numbers is two things to get wrong and the relationship between them
// is the point: a share must be harder than a form, whatever a form is set to.
//
// Harder in the two dimensions that matter. One free attempt instead of five,
// because a share arrives from the operating system's share sheet and nobody
// shares the same page five times in a row by accident. Half the hourly
// ceiling, because a share has one fewer defence than a form — the honeypot
// and the timing stamp both need a page this server rendered, and a share
// loaded none — so this limit is the whole of what replaces them.
//
// Deliberately not a separate config setting. An operator who tightens
// auth.throttle.* tightens this with it, which is what they meant.
func sharePolicy(c *config.Config) throttle.Policy {
	p := throttlePolicy(c)
	p.After = 1
	if p.Ceiling > 1 {
		p.Ceiling /= 2
	}
	return p
}

func cmdConfig(root string, args []string) error {
	if len(args) == 0 {
		return configShow(root)
	}
	switch args[0] {
	case "show":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return configShow(root)
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		return configList()
	case "explain":
		return configExplain(args[1:])
	case "set":
		return configSet(root, args[1:])
	case "unset":
		return configUnset(root, args[1:])
	default:
		return errMisused{fmt.Errorf("unknown config command %q; try show, list, "+
			"explain, set or unset", args[0])}
	}
}

func configShow(root string) error {
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	effs := c.Effectives()

	if w.JSON(effs) {
		return nil
	}
	changed, weak := 0, 0
	for _, e := range effs {
		if e.Overriden {
			changed++
		}
		if e.Weaker {
			weak++
		}
	}
	w.Human("%d setting(s), %d changed from the default\n", len(effs), changed)
	for _, why := range c.Dropped() {
		w.Human("  %sleft out of the file: %s%s\n", dim, why, reset)
	}
	if changed == 0 {
		w.Human("  %severything is at its default, which is the intended "+
			"posture%s\n", dim, reset)
	}
	for _, e := range effs {
		if !e.Overriden && !e.Weaker {
			continue
		}
		mark, colour := " ", ""
		if e.Weaker {
			mark, colour = "!", yellow
		}
		w.Human("\n  %s%s %-26s %s%s\n", colour, mark, e.Setting.Key, e.Shown(), reset)
		w.Human("      %sdefault %s · %s%s\n", dim, e.Setting.DefaultShown(),
			e.Setting.Summary, reset)
		if e.Weaker {
			w.Human("      %s%s%s\n", yellow, e.Why, reset)
			switch {
			case e.Accepted == nil:
				w.Human("      %sno reason was recorded, so this reads as an "+
					"accident rather than a decision%s\n", red, reset)
			case e.Expired:
				w.Human("      %saccepted by %s (%q) — that acceptance has "+
					"lapsed%s\n", red, e.Accepted.By, e.Accepted.Reason, reset)
			default:
				w.Human("      %saccepted by %s until %s: %q%s\n", dim,
					e.Accepted.By, shortDate(e.Accepted.Until),
					e.Accepted.Reason, reset)
			}
		}
	}
	if weak > 0 {
		w.Human("\n  %s%d setting(s) give up security and are "+
			"reported by `quilzo posture scan`%s\n", dim, weak, reset)
	}
	return nil
}

func configList() error {
	all := config.All()
	if w.JSON(all) {
		return nil
	}
	// Section by section, in the order each first appears. A heading was
	// printed whenever the section changed from the setting before, and the
	// settings are not declared section by section, so "agents" was headed
	// twice and "admin" four times, and somebody looking for the agents'
	// settings found half of them.
	section := func(s config.Setting) string { g, _, _ := strings.Cut(s.Key, "."); return g }
	order := map[string]int{}
	for _, s := range all {
		if _, ok := order[section(s)]; !ok {
			order[section(s)] = len(order)
		}
	}
	sorted := append([]config.Setting(nil), all...)
	sort.SliceStable(sorted, func(i, j int) bool { return order[section(sorted[i])] < order[section(sorted[j])] })
	group := ""
	for _, s := range sorted {
		if g := section(s); g != group {
			group = g
			w.Human("\n%s%s%s\n", bold, group, reset)
		}
		guarded := ""
		if s.Weaker != nil || s.TurnedOff != "" {
			guarded = yellow + " ·" + reset
		}
		w.Human("  %-28s %-10s %s%s\n", s.Key, s.DefaultShown(), s.Summary, guarded)
	}
	w.Human("\n  %s· marked settings give up security if changed; they are "+
		"still changeable,%s\n", dim, reset)
	w.Human("  %s  with --accept-risk and a reason that is recorded%s\n", dim, reset)
	w.Human("  %squilzo config explain KEY%s\n", dim, reset)
	return nil
}

func configExplain(args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo config explain <key>")}
	}
	s, ok := config.Lookup(args[0])
	if !ok {
		return notASetting(args[0])
	}
	if w.JSON(s) {
		return nil
	}
	w.Human("%s%s%s  %s\n", bold, s.Key, reset, s.Summary)
	w.Human("  %sdefault %s · %s%s\n\n", dim, s.DefaultShown(), s.Kind, reset)
	w.Human("%s\n", wrapText(s.Why, 74, "  "))
	if s.Weaker != nil || s.TurnedOff != "" {
		w.Human("\n  %sthis setting has a security dimension: some values "+
			"need a recorded reason%s\n", yellow, reset)
	}
	if len(s.Controls) > 0 {
		w.Human("\n  %s%s", dim, strings.Join(s.Controls, " "))
		if s.OWASP != "" {
			w.Human("  %s", s.OWASP)
		}
		w.Human("%s\n", reset)
	}
	return nil
}

// notASetting refuses a key no setting has, with the nearest that one
// does (nearestWords). `config set site.nmae Hello` was told to look
// through `config list`, which is a hundred and twenty-nine settings, for
// the one transposition.
//
// The settings are this program's, as its subcommands are, so a key none of
// them has is a misused command line, exit 2, as a mistyped subcommand is:
// it exited 1, as though the setting had been tried and had failed.
func notASetting(key string) error {
	var keys []string
	for _, s := range config.All() {
		keys = append(keys, s.Key)
	}
	if near := nearestWords(key, keys); len(near) > 0 {
		return errMisused{fmt.Errorf("%q is not a setting; did you mean %s? `quilzo config list` "+
			"shows every one", key, strings.Join(near, ", or "))}
	}
	return errMisused{fmt.Errorf("%q is not a setting; `quilzo config list` shows every one", key)}
}

func configSet(root string, args []string) error {
	var key, value, reason string
	var rest []string
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--accept-risk" && i+1 < len(args):
			reason = args[i+1]
			i++
		case strings.HasPrefix(args[i], "--accept-risk="):
			reason = strings.TrimPrefix(args[i], "--accept-risk=")
		default:
			rest = append(rest, args[i])
		}
	}
	if len(rest) != 2 {
		return errMisused{fmt.Errorf("usage: quilzo config set <key> <value> " +
			"[--accept-risk \"reason\"]")}
	}
	key, value = rest[0], rest[1]
	st, ok := config.Lookup(key)
	if !ok {
		return notASetting(key)
	}
	// As it will be stored, before anything asks whether it is weaker or
	// needs a second administrator, so `on` is judged, recorded and echoed
	// as the true it becomes.
	value = st.Canonical(value)

	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	caller := resolveCaller(root, "")
	before := c.Raw(key)
	if err := checkSetting(root, key, value); err != nil {
		return err
	}

	if err := c.Set(key, value, reason, caller.accepter()); err != nil {
		var need *config.ErrNeedsAcceptance
		if errorsAs(err, &need) {
			// A gate refusing, not the command breaking. The caller is being
			// asked for a reason, not told they cannot do this.
			return errBlocked{err}
		}
		return err
	}
	// Accepted by the configuration, and weaker than the default or fewer
	// approvers than now: it waits for a second administrator, who applies
	// it on approving.
	if second, why := dual.SettingNeedsSecond(mustConfig(root), key, value); second {
		apply, err := proposeSecond(root, caller, dual.Setting, fmt.Sprintf("set %s to %s: %s", key, value, why),
			dual.SettingChange{Key: key, Value: value, Reason: reason}, reason)
		if err != nil || !apply {
			return err
		}
	}
	if err := saveConfig(root, c); err != nil {
		return err
	}

	detail := map[string]string{"setting": key, "from": before, "to": value}
	outcome := audit.Success
	if reason != "" {
		detail["accepted_risk"] = reason
	}
	// The audit key must not be a forbidden substring — "key" is one, which is
	// why the field is called "setting".
	record(root, caller.auditRecord("config.set", "/", outcome, detail))

	// The setting under --json, as it was and as it is; it answered
	// nothing, exit 0.
	if w.JSON(map[string]any{"key": key, "from": before, "to": value, "accepted_risk": reason}) {
		return nil
	}
	w.Human("%s = %s\n", key, value)
	approvalApplies(root, key)
	if reason != "" {
		w.Human("  %srisk accepted for %d days: %q%s\n", yellow,
			int(config.MaxAcceptance.Hours()/24), reason, reset)
		w.Human("  %s`quilzo posture scan` reports this until it is changed "+
			"back or renewed%s\n", dim, reset)
	}
	return nil
}

func configUnset(root string, args []string) error {
	if len(args) != 1 {
		return errMisused{fmt.Errorf("usage: quilzo config unset <key>")}
	}
	if _, ok := config.Lookup(args[0]); !ok {
		return notASetting(args[0])
	}
	c, err := loadConfig(root)
	if err != nil {
		return err
	}
	before := c.Raw(args[0])
	caller := resolveCaller(root, "")
	// Before anybody is asked: a protection turned off takes a reason, which
	// config set has a flag for.
	if err := c.Unset(args[0]); err != nil {
		var need *config.ErrNeedsAcceptance
		if errorsAs(err, &need) {
			return errBlocked{err}
		}
		return err
	}
	// Back to a default that needs fewer approvers than now waits for a
	// second administrator too.
	if st, ok := config.Lookup(args[0]); ok {
		if second, why := dual.SettingNeedsSecond(mustConfig(root), args[0], st.Default); second {
			apply, err := proposeSecond(root, caller, dual.Setting, fmt.Sprintf("set %s to %s: %s", args[0], st.Default, why),
				dual.SettingChange{Key: args[0], Value: st.Default}, "")
			if err != nil || !apply {
				return err
			}
		}
	}
	if err := saveConfig(root, c); err != nil {
		return err
	}
	record(root, caller.auditRecord("config.unset", "/", audit.Success,
		map[string]string{"setting": args[0], "from": before,
			"to": c.Raw(args[0])}))
	// As show, list and explain say the default, not as the file holds it.
	if w.JSON(map[string]any{"key": args[0], "from": before, "to": c.Shown(args[0]), "default": true}) {
		return nil
	}
	w.Human("%s is back to its default, %s\n", args[0], c.Shown(args[0]))
	approvalApplies(root, args[0])
	return nil
}

// approvalApplies says, after an approval setting is set, the count that
// applies when approval.json asks more (dual.AppliesAbove): the larger of
// the two applies, and "= 2" alone was read as two. Any other setting is
// not asked about, so setting it does not read approval.json.
func approvalApplies(root, key string) {
	if !slices.Contains(dual.Lowering, key) {
		return
	}
	c, err := loadConfig(root)
	if err != nil {
		return
	}
	pol, err := loadApprovalPolicy(root)
	if err != nil {
		return
	}
	if note, ok := dual.AppliesAbove(c, pol.Required, pol.RequiredHumans)[key]; ok {
		w.Human("  %s%s%s\n", dim, note, reset)
	}
}

func shortDate(rfc string) string {
	t, err := time.Parse(time.RFC3339, rfc)
	if err != nil {
		return rfc
	}
	return t.Format("2 Jan 2006")
}

// wrapText is a small paragraph wrapper, because `config explain` prints prose
// and prose that runs off the edge of a terminal does not get read.
func wrapText(s string, width int, indent string) string {
	var out strings.Builder
	line := indent
	for _, word := range strings.Fields(s) {
		if len(line)+len(word)+1 > width && len(line) > len(indent) {
			out.WriteString(line + "\n")
			line = indent
		}
		if len(line) > len(indent) {
			line += " "
		}
		line += word
	}
	out.WriteString(line)
	return out.String()
}

var _ = json.Marshal

// errorsAs is errors.As, wrapped so this file does not import errors purely
// for one call in a branch.
func errorsAs(err error, target **config.ErrNeedsAcceptance) bool {
	return errors.As(err, target)
}

// checkSetting refuses a value that names something this store does not
// have, which a setting's own kind cannot know: a reviewer naming a route
// that is not declared would stop every run that uses a model.
func checkSetting(root, key, value string) error {
	if key != "agent.reviewer" || value == "" {
		return nil
	}
	gw, _, err := modelGateway(root)
	if err != nil {
		return fmt.Errorf("the model gateway could not be read: %w", err)
	}
	if gw == nil || !gw.HasRoute(value) {
		return fmt.Errorf("agent.reviewer names a route of the model gateway, and no route called %s is "+
			"declared: quilzo gateway status", value)
	}
	return nil
}
