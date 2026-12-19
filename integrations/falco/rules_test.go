// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package falco

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The rules shipped beside the plugin read only fields the plugin
// declares, and match only actions Quilzo writes: a rule on an action
// renamed in Quilzo would never fire, and say nothing of it.
func TestTheRulesReadWhatThePluginAndQuilzoProvide(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("rules", "quilzo_rules.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	rules := string(raw)
	declared := map[string]bool{}
	for _, f := range (&Plugin{}).Fields() {
		declared[f.Name] = true
	}
	for _, m := range regexp.MustCompile(`%?(quilzo\.[a-z.]+[a-z])(\[[a-z_]+\])?`).FindAllStringSubmatch(rules, -1) {
		if !declared[m[1]] {
			t.Errorf("the rules read %s, which the plugin does not declare", m[1])
		}
	}
	written := quilzoSource(t)
	actions := regexp.MustCompile(`quilzo\.action = "([^"]+)"`).FindAllStringSubmatch(rules, -1)
	if len(actions) < 5 {
		t.Fatalf("found %d actions in the rules", len(actions))
	}
	for _, m := range actions {
		// A string a rule compares to that is a field's name reads to
		// Falco as the field misused, and it warns.
		if declared[m[1]] {
			t.Errorf("a rule compares quilzo.action to %q, which is the name of a field", m[1])
		}
		if m[1] == refusedAction {
			continue
		}
		if !strings.Contains(written, `"`+m[1]+`"`) {
			t.Errorf("a rule matches action %q, which Quilzo does not write", m[1])
		}
	}
	for _, rule := range regexp.MustCompile(`(?m)^- rule: (.+)$`).FindAllStringSubmatch(rules, -1) {
		block := rules[strings.Index(rules, rule[0]):]
		if next := strings.Index(block[1:], "\n- "); next > 0 {
			block = block[:next+1]
		}
		for _, key := range []string{"desc:", "condition:", "output:", "priority:", "source: quilzo"} {
			if !strings.Contains(block, key) {
				t.Errorf("rule %q has no %s", rule[1], key)
			}
		}
	}
}

// quilzoSource is the Go source of Quilzo's command and packages.
func quilzoSource(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, dir := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			b.Write(src)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return b.String()
}
