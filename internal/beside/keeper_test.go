// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package beside

import (
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func keep(t *testing.T, after time.Duration) (*Keeper, chan bool) {
	fell := make(chan bool, 9)
	k := &Keeper{Studio: studio(t), After: after, Fell: func() { fell <- true }}
	t.Cleanup(k.Close)
	return k, fell
}

func quiet(t *testing.T, fell chan bool) {
	t.Helper()
	select {
	case <-fell:
		t.Error("it is told as fallen, and it was asked to end")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestOneStudioWhoeverAsks(t *testing.T) {
	k, fell := keep(t, time.Hour)
	doors := make([]string, 8)
	pids := make([]int, 8)
	var all sync.WaitGroup
	for i := range doors {
		all.Go(func() {
			var err error
			if doors[i], _, err = k.Door([]string{"/", "/build"}[i%2]); err != nil {
				t.Error(err)
				return
			}
			pids[i] = k.Runs().PID()
		})
	}
	all.Wait()
	if len(slices.Compact(slices.Sorted(slices.Values(pids)))) != 1 {
		t.Errorf("more than one ran: %v", pids)
	}
	if len(slices.Compact(slices.Sorted(slices.Values(doors)))) != len(doors) {
		t.Errorf("an address was given twice")
	}
	k.Close()
	quiet(t, fell)
	if _, _, err := k.Door("/"); err == nil {
		t.Error("a studio was started after the end")
	}
}

func TestItEndsWhenNobodyLooks(t *testing.T) {
	k, fell := keep(t, 150*time.Millisecond)
	if _, _, err := k.Door("/"); err != nil {
		t.Fatal(err)
	}
	first := k.Runs()
	k.Idle()
	time.Sleep(50 * time.Millisecond)
	if _, _, err := k.Door("/build"); err != nil { // somebody comes back in time
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if k.Runs() != first {
		t.Fatal("it ended while somebody looked")
	}
	k.Idle()
	select {
	case <-first.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("it stays although nobody looks")
	}
	if k.Runs() != nil {
		t.Error("one that has ended is still held to run")
	}
	quiet(t, fell)
	door, sites, err := k.Door("/build?say=again")
	if err != nil || len(sites) != 2 || !strings.HasPrefix(door, sites[0]+"/desk/") {
		t.Fatal(door, sites, err)
	}
	if sites[0] != first.Studio || sites[1] != first.Site {
		t.Errorf("it is somewhere else than before: %v", sites)
	}
	if code, at, _ := get(t, someone(), door); code != http.StatusOK || at != "/build?say=again" {
		t.Error(code, at)
	}
}

// Something that is being sent is let arrive when nobody looks any more, and
// then its memory comes back.
func TestItStaysWhileSomethingIsSent(t *testing.T) {
	k, fell := keep(t, 100*time.Millisecond)
	door, sites, err := k.Door("/")
	if err != nil {
		t.Fatal(err)
	}
	me, r := someone(), k.Runs()
	get(t, me, door)
	get(t, me, sites[0]+"/busy")
	for end := time.Now().Add(5 * time.Second); !r.Busy(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it is not heard to be busy")
		}
	}
	k.Idle()
	select {
	case <-r.Done():
		t.Fatal("what was on its way is cut off")
	case <-time.After(600 * time.Millisecond):
	}
	get(t, me, sites[0]+"/done")
	select {
	case <-r.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("it stays after it arrived")
	}
	quiet(t, fell)
}

// The studio asks to be started once more, and is, without anybody being
// told that it fell.
func TestItIsStartedOnceMoreWhenItAsks(t *testing.T) {
	k, fell := keep(t, time.Hour)
	asked := make(chan struct{}, 1)
	k.Studio.Again = func() { asked <- struct{}{} }
	door, sites, err := k.Door("/")
	if err != nil {
		t.Fatal(err)
	}
	me, first := someone(), k.Runs()
	get(t, me, door)
	get(t, me, sites[0]+"/again")
	select {
	case <-asked:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody heard it")
	}
	k.Renew()
	select {
	case <-first.Done():
	default:
		t.Error("the one before runs still")
	}
	if _, now, err := k.Door("/"); err != nil || now[0] != sites[0] || k.Runs() == first {
		t.Error("no new one at the same address", now, err)
	}
	quiet(t, fell)
}

func TestOneThatFellIsToldOfAndStartedAgain(t *testing.T) {
	k, fell := keep(t, time.Hour)
	door, sites, err := k.Door("/")
	if err != nil {
		t.Fatal(err)
	}
	first := k.Runs()
	me := someone()
	get(t, me, door)
	get(t, me, sites[0]+"/fall")
	select {
	case <-fell:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told")
	}
	if _, _, err := k.Door("/build"); err != nil {
		t.Fatal(err)
	}
	if k.Runs() == first || k.Runs() == nil {
		t.Error("no new one was started")
	}
}

// A number that is somebody else's meanwhile is not had again, and a page of
// the site is still known as one.
func TestTheSiteIsKnownWhereItWas(t *testing.T) {
	k, _ := keep(t, time.Hour)
	_, was, err := k.Door("/")
	if err != nil {
		t.Fatal(err)
	}
	k.Renew()
	for _, at := range was {
		l, err := net.Listen("tcp", "127.0.0.1:"+at[strings.LastIndex(at, ":")+1:])
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
	}
	_, now, err := k.Door("/")
	if err != nil {
		t.Fatal(err)
	}
	if was[1] == now[1] {
		t.Fatalf("it is where somebody else is: %v", now)
	}
	if !k.OfSite(was[1]) || !k.OfSite(now[1]) || k.OfSite(now[0]) || k.OfSite("http://localhost:1") {
		t.Errorf("the site was at %s and is at %s", was[1], now[1])
	}
}

// One that runs and answers nothing is ended and told of as fallen, so that
// the next press brings a new one and not the same wait again.
func TestOneThatDoesNotAnswerIsReplaced(t *testing.T) {
	k, fell := keep(t, time.Hour)
	k.Studio.Answer = 300 * time.Millisecond
	t.Setenv("STANDIN", "mute")
	if _, _, err := k.Door("/"); err != nil {
		t.Fatal(err)
	}
	first := k.Runs()
	if door, _, err := k.Door("/build"); err == nil {
		t.Fatalf("it answered: %s", door)
	}
	select {
	case <-fell:
	case <-time.After(5 * time.Second):
		t.Fatal("nobody was told")
	}
	select {
	case <-first.Done():
	default:
		t.Error("the one that does not answer runs still")
	}
	t.Setenv("STANDIN", "")
	if door, sites, err := k.Door("/build"); err != nil || !strings.HasPrefix(door, sites[0]+"/desk/") || k.Runs() == first {
		t.Errorf("no new one: %q, %v", door, err)
	}
	quiet(t, fell)
}

func TestClosingEndsAStart(t *testing.T) {
	t.Setenv("STANDIN", "silent")
	k, _ := keep(t, time.Hour)
	c := make(chan error, 1)
	go func() { _, _, err := k.Door("/"); c <- err }()
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	k.Close()
	if err := <-c; err == nil {
		t.Error("it opened")
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("closing took %v", took)
	}
}
