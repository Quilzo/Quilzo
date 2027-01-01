// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What happens to anybody in the first days with Quilzo.

// TestEverythingIsOfToday is somebody who has just begun to use the PC. There
// is nothing to put away yet, and that is explained and not hidden.
func TestEverythingIsOfToday(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads")
	put(t, dir, "invoice.txt", "1", now.Add(-3*time.Hour))
	put(t, dir, "a.jpg", "2", now.Add(-3*time.Hour))
	p := sit(t, dir, t.TempDir())
	p.press("Show me").sees("There is nothing to put away in your Downloads.", "2 files came in the last day. New files stay where you look for them, and their turn comes a day later.")
	if !strings.Contains(p.page, `<details id="why" class="why" open>`) {
		t.Error("why files stay is all there is to say, and it is folded away")
	}
	p.d.o.Now = func() time.Time { return now.Add(25 * time.Hour) }
	p.say("sort").sees("I would put away 2 files.").misses("came in the last day")
}

// TestOneFileIsOne speaks of one file as of one.
func TestOneFileIsOne(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads")
	put(t, dir, "a.jpg", "1", old)
	p := sit(t, dir, t.TempDir())
	p.sees("There is 1 file in your Downloads. I can put it where it belongs. First I show you").misses("them in order")
	p.d.set.Auto = true
	p.go_("/").sees("I can put it where it belongs now.").press("Put it away").sees("Done. 1 file is put away.")
}

// TestUndoneAndDoneAgain is somebody who puts back what an evening did. The
// next evening would do it again, so that is said, and can be ended there.
func TestUndoneAndDoneAgain(t *testing.T) {
	p := seated(t)
	h := &house{kept: true, eve: true}
	p.d.o.Home = h
	p.d.set.Auto = true
	p.d.Evening(context.Background())
	p.go_("/").say("undo").sees("All 10 are back where they were.", "Each evening at 7 I put files away by myself, and then these too. Shall I stop doing that?")
	p.press("Yes, not in the evening any more").misses("Shall I stop doing that?")
	if h.eve || p.moved() {
		t.Errorf("the evenings go on: %+v", h)
	}
	// Whoever is asked first, or has no evenings, is told of none.
	p.say("sort").say("undo").misses("Each evening at 7")
	h.eve = true
	p.d.set.Auto = false
	p.say("sort").say("yes").say("undo").misses("Each evening at 7")
}

// TestTryingOutPuttingBack is the first thing anybody tries: one file back,
// and then away again. It stays at first, since somebody wanted it there, and
// one press has it sorted after all.
func TestTryingOutPuttingBack(t *testing.T) {
	p := seated(t)
	p.say("sort").say("yes").press("Put holiday.mp4 back").sees("“holiday.mp4” is back where it was.")
	p.say("sort").sees("There is nothing to put away in your Downloads.", "1 file: you put it back here, so it stays")
	p.press("Sort it after all").sees("I would put away 1 file.", "holiday.mp4").misses("you put it back here")
	p.press("Put away 1 file").sees("Done. 1 file is put away.")
}

// TestAskingForAFolder opens one that is there, and looks for files where
// there is none of that name.
func TestAskingForAFolder(t *testing.T) {
	p := seated(t)
	p.say("sort").say("yes")
	dir := p.d.folder.Dir()
	for s, want := range map[string]string{"open the pictures folder": "Pictures", "where is my picture folder?": "Pictures", "show me the folder bills": "Bills and receipts", "open the bank folder": "Bank and tax"} {
		p.asks = nil
		p.say(s).sees("I open the folder “" + want + "”.")
		if len(p.asks) != 1 || p.asks[0] != "show "+filepath.Join(dir, want) {
			t.Errorf("%q: %q", s, p.asks)
		}
	}
	p.asks = nil
	p.say("where is my invoice folder now").sees("I found this for “invoice”.", "Invoice 2041.txt")
	if len(p.asks) > 0 {
		t.Errorf("%q", p.asks)
	}
	if p.say("open the folder ../../etc"); len(p.asks) > 0 {
		t.Errorf("%q", p.asks)
	}
}

// TestFindingAsPeopleSayIt looks for what came last, and for files of a kind,
// which are called as they are by a camera or a shop.
func TestFindingAsPeopleSayIt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Downloads")
	put(t, dir, "IMG_0001.jpg", "1", now.Add(-50*time.Hour))
	put(t, dir, "beach.jpg", "2", now.Add(-2*time.Hour))
	put(t, dir, "terms.pdf", "%PDF-", now.Add(-time.Hour))
	put(t, dir, "ticket may.pdf", "%PDF-", old)
	put(t, dir, "ticket june.pdf", "%PDF-", now.Add(-60*time.Hour))
	put(t, dir, "my last will.txt", "all to Asha", old)
	put(t, dir, "song.mp3", "la", old)
	p := sit(t, dir, t.TempDir())
	first := func(want ...string) {
		t.Helper()
		at := -1
		for _, w := range want {
			i := strings.Index(p.answer(), w)
			if i <= at {
				t.Errorf("%q is not there, or not after the ones before it: %s", w, inWords(p.answer()))
			}
			at = i
		}
	}
	for _, s := range []string{"show me my newest files", "where is the file i downloaded yesterday", "what did i download today?", "open the latest file"} {
		p.say(s).sees("These files came last, the newest first.")
		first("terms.pdf", "beach.jpg", "IMG_0001.jpg")
	}
	for i := range 20 {
		put(t, dir, fmt.Sprintf("old %d.xyz", i), "o", old)
	}
	p.say("show me my newest files").sees("These files came last").misses("more fit", "Say one word more")
	p.say("where are my pictures").sees("I found these for “pictures”.").misses("No file")
	first("beach.jpg", "IMG_0001.jpg")
	p.say("find all my pdfs").sees("I found these for “pdfs”.")
	first("terms.pdf", "ticket june.pdf", "ticket may.pdf")
	p.say("find my latest ticket").sees("I found these for “ticket”.")
	first("ticket june.pdf", "ticket may.pdf")
	p.say("find my last will").sees("I found this for “last will”.", "my last will.txt")
	p.say("where is my music").sees("song.mp3")
	// A kind is no part of a name, so half a match is none.
	p.say("where is the picture of Bhaktapur").sees("No file in your Downloads is called “picture bhaktapur”.")
	p.say("where are my videos").sees("No file in your Downloads is called “videos”.")
}

// TestAPathIsNoName is somebody who means the Documents folder of the PC. No
// file goes there, and the page does not let them think so.
func TestAPathIsNoName(t *testing.T) {
	p := seated(t)
	p.press("Show me").press("Go through them with me")
	file := p.d.plan.asked[0]
	try := func(to string) *person {
		return p.send("/put", map[string][]string{"key": {p.d.key}, "name": {file}, "folder": {to}})
	}
	try(`C:\Users\asha\Documents`).sees("I put files only into folders inside your Downloads. Write just the name of one, and I make it there.")
	try("Documents").sees("goes to Documents in your Downloads when you press “Put away”.")
}

// TestAListLeftOpenOverNight is a yes the next day, to a list of yesterday.
func TestAListLeftOpenOverNight(t *testing.T) {
	p := seated(t)
	p.press("Show me")
	dir := p.d.folder.Dir()
	put(t, dir, "came at night.jpg", "n", now.Add(2*time.Hour))
	put(t, dir, "holiday.mp4", "film, and a new end", now.Add(3*time.Hour))
	p.d.o.Now = func() time.Time { return now.Add(15 * time.Hour) }
	p.go_("/").press("Put away 10 files").sees("Done. 9 files are put away.", "1 file stayed: it has changed since I looked.")
	got := tree(t, dir)
	if got["came at night.jpg"] != "n" || got["holiday.mp4"] != "film, and a new end" {
		t.Errorf("what came at night was moved, and nobody had seen it on the list: %v", got)
	}
}
