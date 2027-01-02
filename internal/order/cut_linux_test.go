// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package order

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

// again runs this test in a process of its own, with the book in dir.
func again(t *testing.T, dir string) *exec.Cmd {
	c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	c.Env = append(os.Environ(), "QUILZO_TEST_ORDERS="+dir)
	return c
}

// A program that is ended by force in the middle of changes, over and over,
// never leaves an order twice, lost or half written.
func TestEndedByForceInTheMiddle(t *testing.T) {
	if dir := os.Getenv("QUILZO_TEST_ORDERS"); dir != "" {
		b := Open(dir, lockedWith(7))
		b.Now = func() time.Time { return noon.Add(time.Hour) }
		for i := 0; ; i++ {
			for n := range 3 {
				o := anOrder(n)
				for _, do := range []Step{Take, HandOver, MoneyIn, GoBack, SayNo, GoBack} {
					if _, err := b.Change(o.ID, do, Telling{}); err != nil {
						os.Stdout.WriteString("fault: " + string(do) + ": " + err.Error() + "\n")
					}
				}
			}
		}
	}
	b, _ := clock(t, t.TempDir())
	for n := range 3 {
		add(t, b, anOrder(n))
	}
	states := map[State]int{}
	for range 40 {
		c := again(t, b.dir)
		var said strings.Builder
		c.Stdout = &said
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(30+rand.IntN(40)) * time.Millisecond)
		_ = c.Process.Kill()
		_ = c.Wait()
		// What it began with is what the one before left, so its first steps
		// may not be for it. Nothing but the table may have stood in the way.
		if s := said.String(); strings.Contains(s, "cannot be read") || strings.Contains(s, "not here") {
			t.Fatal(s)
		}
		all, err := b.All()
		if err != nil || len(all) != 3 || len(files(t, b)) != 3 {
			t.Fatalf("%d orders in %v: %v", len(all), files(t, b), err)
		}
		for _, o := range all {
			states[o.State]++
			if o.Who.Name != "Maya Tamang" || o.Sum != 75000 || (o.State == Done) != (o.Left != nil) {
				t.Fatalf("%+v", o)
			}
		}
	}
	t.Logf("%v", states)
	if len(states) < 2 {
		t.Errorf("it was never in the middle of anything: %v", states)
	}
}

// On a full disk the order stays as it was, and the person is told.
func TestAStepTheDiskHadNoRoomFor(t *testing.T) {
	if dir := os.Getenv("QUILZO_TEST_ORDERS"); dir != "" {
		b := Open(dir, lockedWith(7))
		b.Now = func() time.Time { return noon.Add(time.Hour) }
		signal.Ignore(syscall.SIGXFSZ)
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: 16, Max: 16}); err != nil {
			t.Fatal(err)
		}
		for n, do := range []Step{Take, MoneyIn} {
			if _, err := b.Change(anOrder(n).ID, do, Telling{}); err == nil {
				t.Errorf("%s was written where there is no room", do)
			}
		}
		if _, added, err := b.Add(anOrder(7)); err == nil {
			t.Errorf("an order was written where there is no room: %v", added)
		}
		if b.Count("cup", 4) == nil {
			t.Error("a count was written where there is no room")
		}
		return
	}
	b, _ := clock(t, t.TempDir())
	add(t, b, anOrder(0))
	step(t, b, step(t, b, add(t, b, anOrder(1)), Take, Telling{}), HandOver, Telling{})
	if out, err := again(t, b.dir).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	all, err := b.All()
	if err != nil || len(all) != 2 || all[0].State == all[1].State {
		t.Fatalf("%+v %v", all, err)
	}
	for _, o := range all {
		if o.State != New && (o.State != Done || o.Paid != nil) {
			t.Errorf("%+v", o)
		}
	}
	if c, err := b.Counts(); err != nil || len(c) != 0 {
		t.Errorf("%v %v", c, err)
	}
}
