// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package dataclass

import (
	"context"
	"testing"
)

func TestTheClassesAreOrdered(t *testing.T) {
	for i, a := range order {
		for j, b := range order {
			if got, want := a.Above(b), i > j; got != want {
				t.Errorf("%s above %s = %v, want %v", a, b, got, want)
			}
		}
	}
	if Class("").Above(Public) || Class("secret").Above(Public) {
		t.Error("something that is not a class is above public")
	}
	if Max(Internal, Restricted) != Restricted || Max(Restricted, Internal) != Restricted || Max("", Internal) != Internal {
		t.Error("Max is not the more restricted")
	}
	for _, s := range []string{"", "Restricted", "secret", "top secret"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("Parse(%q) took it", s)
		}
	}
	if c, err := Parse(" confidential "); err != nil || c != Confidential {
		t.Errorf("Parse(confidential) = %q, %v", c, err)
	}
}

func TestARouteAcceptsUpToItsClass(t *testing.T) {
	cases := []struct {
		accepts, c Class
		want       bool
	}{
		{"", "", true}, {"", Public, true}, {"", Internal, true}, {"", Confidential, false}, {"", Restricted, false},
		{Confidential, Confidential, true}, {Confidential, Restricted, false},
		{Restricted, Restricted, true}, {Restricted, Public, true},
	}
	for _, c := range cases {
		if got := Accepts(c.accepts, c.c); got != c.want {
			t.Errorf("a route accepting %q sent %q: %v, want %v", c.accepts, c.c, got, c.want)
		}
	}
}

// A floor is read when the call is made, since a run's label rises as it
// reads, and one set inside another never lowers it.
func TestAFloorRisesAndIsNeverLowered(t *testing.T) {
	if Floor(context.Background()) != "" {
		t.Fatal("a call nobody labelled carries a class")
	}
	label := Internal
	ctx := WithFloor(context.Background(), func() Class { return label })
	if Floor(ctx) != Internal {
		t.Fatalf("floor %q", Floor(ctx))
	}
	label = Restricted
	if Floor(ctx) != Restricted {
		t.Fatal("the floor did not follow the label")
	}
	inner := WithFloor(ctx, Fixed(Public))
	if Floor(inner) != Restricted {
		t.Fatalf("a floor set inside lowered it to %q", Floor(inner))
	}
	label = Internal
	inner = WithFloor(ctx, Fixed(Confidential))
	if Floor(inner) != Confidential {
		t.Fatalf("an inner floor above the outer is %q", Floor(inner))
	}
	if WithFloor(ctx, nil) != ctx {
		t.Fatal("a nil floor changed the context")
	}
}
