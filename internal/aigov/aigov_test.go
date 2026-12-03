// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package aigov

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func refs(a Assessment) []string {
	var out []string
	for _, o := range a.Obligations {
		out = append(out, o.Ref)
	}
	return out
}

func must(t *testing.T, role Role, here bool, uses ...Use) Assessment {
	t.Helper()
	a, err := Assess(role, uses, here)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// An agent this instance runs that answers visitors is the organisation's
// own system, put into service for its own use: it is the provider and a
// deployer, and its duties are Article 50's, with what Quilzo does said.
func TestAnAgentThatTalksToVisitorsIsTransparencyWithBothRoles(t *testing.T) {
	a := must(t, Provider, true, TalksToPeople, GeneratesContent)
	if a.Risk != RiskTransparency {
		t.Fatalf("risk %s: %s", a.Risk, a.Why)
	}
	if !reflect.DeepEqual(a.Roles, []Role{Provider, Deployer}) {
		t.Errorf("roles %v", a.Roles)
	}
	if got := refs(a); !reflect.DeepEqual(got, []string{"Art. 4", "Art. 50(1)", "Art. 50(2)"}) {
		t.Errorf("obligations %v", got)
	}
	for _, o := range a.Obligations {
		if o.Ref == "Art. 50(1)" && (o.Quilzo == "" || !o.From.Equal(FromAug2026)) {
			t.Errorf("Art. 50(1) %+v", o)
		}
	}
	// The same system run elsewhere: nothing is claimed for Quilzo.
	for _, o := range must(t, Provider, false, TalksToPeople).Obligations {
		if o.Quilzo != "" {
			t.Errorf("a system run elsewhere is said to be covered by Quilzo: %+v", o)
		}
	}
}

// A system used in hiring is high-risk from 2 December 2027, as the Digital
// Omnibus moved Annex III; a deployer's duties follow from where and how it
// is used.
func TestHiringIsHighRiskWithTheDeployersDuties(t *testing.T) {
	a := must(t, Deployer, false, Employment, AtWork, DecidesAboutPeople)
	if a.Risk != RiskHigh || !strings.Contains(a.Why, "employment") {
		t.Fatalf("%s: %s", a.Risk, a.Why)
	}
	got := refs(a)
	for _, want := range []string{"Art. 26(1)", "Art. 26(6)", "Art. 26(7)", "Art. 26(11)", "Art. 86"} {
		if !slices.Contains(got, want) {
			t.Errorf("%s missing from %v", want, got)
		}
	}
	for _, not := range []string{"Art. 9", "Art. 27", "Art. 26(8), 49(3)"} {
		if slices.Contains(got, not) {
			t.Errorf("a private deployer that modified nothing was given %s", not)
		}
	}
	for _, o := range a.Obligations {
		if strings.HasPrefix(o.Ref, "Art. 26") && !o.From.Equal(FromDec2027) {
			t.Errorf("%s from %s", o.Ref, o.From)
		}
		if o.Ref == "Art. 26(1)" && (o.Applies(time.Date(2027, 12, 1, 0, 0, 0, 0, time.UTC)) ||
			!o.Applies(time.Date(2027, 12, 2, 0, 0, 0, 0, time.UTC))) {
			t.Error("Art. 26(1) does not start on 2 December 2027")
		}
	}
}

// Article 6(3) takes a narrow task out of the high-risk category, on the
// provider's documented assessment, and never a system that profiles.
func TestTheNarrowTaskExceptionAndProfiling(t *testing.T) {
	a := must(t, Provider, false, Employment, NarrowTask)
	if a.Risk != RiskOther || len(a.Flags) != 1 || !strings.Contains(a.Flags[0], "6(4)") {
		t.Fatalf("%s %v: %s", a.Risk, a.Flags, a.Why)
	}
	a = must(t, Provider, false, Employment, NarrowTask, Profiling)
	if a.Risk != RiskHigh || !strings.Contains(a.Why, "profiles") {
		t.Fatalf("a system that profiles took the exception: %s %s", a.Risk, a.Why)
	}
	if got := refs(a); !slices.Contains(got, "Art. 9") || !slices.Contains(got, "Art. 49(1)") {
		t.Errorf("a high-risk provider's duties %v", got)
	}
	// Excepted, it still talks to people.
	if a := must(t, Provider, false, Education, NarrowTask, TalksToPeople); a.Risk != RiskTransparency {
		t.Errorf("an excepted system that talks to people is %s", a.Risk)
	}
}

// A practice that may be prohibited is flagged for a person and never
// cleared, whatever else is answered.
func TestAPossiblyProhibitedPracticeIsFlaggedNotDecided(t *testing.T) {
	a := must(t, Deployer, false, EmotionAtWorkOrSchool, AtWork, Employment)
	if a.Risk != RiskProhibitedFlagged || len(a.Flags) == 0 || !slices.Contains(refs(a), "Art. 5") {
		t.Fatalf("%s %v %v", a.Risk, a.Flags, refs(a))
	}
	if strings.Contains(strings.ToLower(a.Why), "is prohibited") {
		t.Errorf("code decided a practice is prohibited: %s", a.Why)
	}
}

// A safety component under Annex I is high-risk from 2 August 2028, and the
// Annex III duties (registration, Article 27, Article 86) are not its.
func TestASafetyComponentIsHighRiskFrom2028(t *testing.T) {
	a := must(t, Provider, true, SafetyComponent, DecidesAboutPeople, PublicAuthority)
	if a.Risk != RiskHigh {
		t.Fatal(a.Risk)
	}
	for _, o := range a.Obligations {
		if o.Ref == "Art. 9" && !o.From.Equal(FromAug2028) {
			t.Errorf("Art. 9 from %s", o.From)
		}
		if strings.HasPrefix(o.Ref, "Art. 49") || o.Ref == "Art. 27" || o.Ref == "Art. 86" || o.Ref == "Art. 26(11)" {
			t.Errorf("an Annex I system was given %s", o.Ref)
		}
	}
}

// Critical infrastructure is registered nationally and needs no fundamental
// rights impact assessment; credit scoring needs one whoever deploys it.
func TestCriticalInfrastructureAndCreditScoring(t *testing.T) {
	got := refs(must(t, Provider, true, CriticalInfrastructure, PublicAuthority))
	if slices.Contains(got, "Art. 27") || slices.Contains(got, "Art. 49(1)") || !slices.Contains(got, "Art. 49(5)") {
		t.Errorf("critical infrastructure: %v", got)
	}
	if got := refs(must(t, Deployer, false, CreditOrInsurance)); !slices.Contains(got, "Art. 27") {
		t.Errorf("credit scoring without Article 27: %v", got)
	}
	if got := refs(must(t, Deployer, false, Education, PublicService)); !slices.Contains(got, "Art. 27") {
		t.Errorf("a public service in education without Article 27: %v", got)
	}
}

// Article 25: a deployer that substantially modifies a high-risk system is
// its provider, with the provider's duties.
func TestArticle25MakesADeployerTheProvider(t *testing.T) {
	a := must(t, Deployer, false, Education, Modified)
	if !slices.Contains(a.Roles, Provider) || !slices.Contains(refs(a), "Art. 43") {
		t.Fatalf("%v %v", a.Roles, refs(a))
	}
	// Modifying something that is not high-risk changes nothing.
	if a := must(t, Deployer, false, TalksToPeople, Modified); slices.Contains(a.Roles, Provider) {
		t.Errorf("a modified chatbot made its deployer a provider: %v", a.Roles)
	}
}

// The same answers give the same result in any order, and nothing outside
// the list is taken.
func TestTheAnswersAreTyped(t *testing.T) {
	x := must(t, Deployer, false, AtWork, Employment, DecidesAboutPeople)
	y := must(t, Deployer, false, DecidesAboutPeople, Employment, AtWork, Employment)
	if !reflect.DeepEqual(x, y) {
		t.Errorf("the order of the answers changed the result:\n%+v\n%+v", x, y)
	}
	if _, err := Assess(Deployer, []Use{"annex3:astrology"}, false); err == nil {
		t.Error("an unknown answer was taken")
	}
	if _, err := Assess("user", nil, false); err == nil {
		t.Error("an unknown role was taken")
	}
	if got := Sorted([]Use{Profiling, OwnUse, Profiling, TalksToPeople}); !reflect.DeepEqual(got, []Use{OwnUse, TalksToPeople, Profiling}) {
		t.Errorf("sorted %v", got)
	}
	seen := map[Use]bool{}
	for _, q := range questions {
		if seen[q.Use] || !strings.HasSuffix(q.Ask, "?") || !strings.Contains(string(q.Use), ":") {
			t.Errorf("question %+v", q)
		}
		seen[q.Use] = true
	}
}
