// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Each of these moved a file nobody had agreed to, said something untrue, or
// left somebody without a way on.

// meanwhile does something while work is going on: the work cannot tell of
// its end before the lock is let go.
func (p *person) meanwhile(begin, then func()) *person {
	p.d.mu.Lock()
	begin()
	then()
	p.d.mu.Unlock()
	p.d.idle.Wait()
	return p.go_("/")
}

func (p *person) moved() bool { return !same(tree(p.t, p.d.folder.Dir()), p.was) }

func seated(t *testing.T) *person {
	t.Helper()
	dir, state := shelf(t), t.TempDir()
	p := sit(t, dir, state)
	p.was = tree(t, dir)
	return p
}

func TestALookThatOutlivesItsTalkOpensNothing(t *testing.T) {
	p := seated(t)
	p.meanwhile(func() { p.d.look(false, nil) }, func() {
		p.d.leave()
		p.d.shut()
		p.d.talk = talk{At: now}
	})
	if p.d.plan != nil {
		t.Error("a list nobody can see is open")
	}
	p.say("ok")
	if p.moved() {
		t.Error("a yes moved what nobody had seen")
	}
}

func TestATalkFromBeforeKeepsItsCards(t *testing.T) {
	dir, state := shelf(t), t.TempDir()
	p := sit(t, dir, state)
	p.say("sort").say("not now")
	_ = p.d.Close()
	p = sit(t, dir, state)
	p.was = tree(t, dir)
	id := p.d.talks()[0].ID
	p.meanwhile(func() { p.d.look(false, nil) }, func() {
		if err := p.d.open(id); err != nil {
			t.Fatal(err)
		}
	})
	p.sees("All right, not now. Nothing has moved.")
	p.say("yes")
	if p.moved() {
		t.Error("a yes moved what nobody had seen")
	}
}

func TestAskMeFirstHoldsAtOnce(t *testing.T) {
	p := seated(t)
	p.d.set.Auto = true
	p.meanwhile(func() { p.d.look(false, nil) }, func() { p.d.set.Auto = false })
	if p.moved() {
		t.Error("files moved after the person asked to be asked")
	}
	p.sees("Nothing has moved yet.")
}

func TestNoWhileFilesMoveStopsThem(t *testing.T) {
	p := seated(t)
	p.press("Show me")
	p.meanwhile(func() { p.d.do() }, func() { p.d.said("cancel") })
	p.misses("Nothing has moved.")
	if p.d.work != nil || p.d.plan != nil {
		t.Error("something is still open")
	}
}

func TestOneFileIntoAFolderThatStays(t *testing.T) {
	dir, state := shelf(t), t.TempDir()
	for _, n := range []string{"tool.exe"} {
		put(t, dir, n, "program", now.Add(-90*24*time.Hour))
	}
	p := sit(t, dir, state)
	p.press("Show me").press("Put Programs away")
	n := len(p.d.plan.now().Moves)
	if err := p.d.put("scan0007.txt", "Programs"); err != nil {
		t.Fatal(err)
	}
	if got := len(p.d.plan.now().Moves); got != n+1 {
		t.Errorf("%d files would go, want %d: one more, and none of those that stay", got, n+1)
	}
}

func TestAFileThatCannotBePutBackIsSaidToBeSo(t *testing.T) {
	dir, state := shelf(t), t.TempDir()
	p := sit(t, dir, state)
	p.press("Show me").say("yes")
	if err := os.Rename(filepath.Join(dir, "Programs"), filepath.Join(dir, "Other")); err != nil {
		t.Fatal(err)
	}
	p.go_("/").press("Put setup.exe back")
	p.sees("“setup.exe” was not put back: it is no longer where I put it.").misses("“setup.exe” is back where it was.")
}

func TestSettingsNobodyCanRead(t *testing.T) {
	dir, state := shelf(t), t.TempDir()
	put(t, state, "settings.json", `{"auto": tru`, now)
	p := sit(t, dir, state)
	p.sees("I ask before I move anything")
	if p.d.set.Auto {
		t.Error("it would not ask")
	}
	if b, err := os.ReadFile(filepath.Join(state, "settings.json.unread")); err != nil || !strings.Contains(string(b), "tru") {
		t.Errorf("what could not be read was not kept: %q %v", b, err)
	}
}

func TestPutBackTwiceGoesBackOnce(t *testing.T) {
	p := seated(t)
	p.say("sort").say("yes")
	put(t, p.d.folder.Dir(), "zz invoice.txt", "Invoice", now.Add(-90*24*time.Hour))
	p.say("sort").say("yes").say("undo")
	before := tree(t, p.d.folder.Dir())
	p.say("undo").sees("What I moved last is back already.")
	if !same(before, tree(t, p.d.folder.Dir())) {
		t.Error("what was done before that was undone as well")
	}
}

func TestWhatIsNotAWishToMove(t *testing.T) {
	for _, s := range []string{"where is the undo guide", "find revert letter", "letter from udo", "rechnung und vertrag", "order confirmation shoes",
		"amazon order", "clean code book", "where did the invoice in order go"} {
		if what, _ := understand(s, false); what == "back" || what == "sort" && !strings.HasPrefix(s, "clean") {
			t.Errorf("%q is understood as %s", s, what)
		}
	}
	for _, s := range []string{"sort my downloads", "please sort my donwloads", "can you put my downloads in order", "clean up this mess", "Tidy up!", "organise everything please"} {
		if what, _ := understand(s, false); what != "sort" {
			t.Errorf("%q is understood as %q", s, what)
		}
	}
	for _, s := range []string{"undo", "undo that please", "put them back", "Put everything back."} {
		if what, _ := understand(s, false); what != "back" {
			t.Errorf("%q is understood as %q", s, what)
		}
	}
}

func TestPoints(t *testing.T) {
	for name, c := range map[string]struct {
		b    string
		want int64
	}{
		"png":  {"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x10\x00\x00\x00\x20", 512},
		"wall": {"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\xff\xff\xff\xff\xff\xff\xff\xff", maxPoints + 1},
		"gif":  {"GIF89a\x03\x00\x05\x00", 15},
		"jpeg": {"\xff\xd8\xff\xe0\x00\x04ab\xff\xc0\x00\x11\x08\x00\x02\x00\x03\x03", 6},
		"cut":  {"\x89PNG", 0},
		"none": {"hello", 0},
	} {
		if got := points([]byte(c.b)); got != c.want {
			t.Errorf("%s: %d points, want %d", name, got, c.want)
		}
	}
}

func TestAQuestionAboutPuttingBackMovesNothing(t *testing.T) {
	p := seated(t)
	p.say("sort").say("yes, please")
	before := tree(t, p.d.folder.Dir())
	for _, s := range []string{"do not put them back", "please don't undo", "can you put them back?", "how do I put it back later?", "will you put it back if I do not like it"} {
		p.say(s).sees("Every file I moved can be put back where it was.", "Put these 10 back")
		if !same(before, tree(t, p.d.folder.Dir())) {
			t.Fatalf("%q moved files", s)
		}
	}
	p.say("please put them all back now").sees("All 10 are back where they were.")
}

func TestOkIsToWhatWasAskedLast(t *testing.T) {
	p := seated(t)
	p.say("sort").say("where is my boarding pass?").say("ok").sees("I would put away 10 files. Nothing has moved yet.")
	if p.moved() {
		t.Fatal("thanks for one answer was taken as a yes to another")
	}
	p.say("yes put them away").sees("Done. 10 files are put away. None is missing.", "4 files stayed where they are", "I could not tell what 3 files are, so they stay.")
}

func TestStopInOtherWords(t *testing.T) {
	for _, s := range []string{"please stop", "stop now", "no, stop", "ok stop", "stop sorting", "wait!"} {
		p := seated(t)
		p.press("Show me")
		var stopped bool
		p.meanwhile(func() { p.d.do() }, func() {
			stop := p.d.work.stop
			p.d.work.stop = func() { stopped = true; stop() }
			p.d.said(s)
		})
		if !stopped {
			t.Errorf("%q stopped nothing", s)
		}
	}
}

func TestAnAnswerOnAPageWithoutTheTalk(t *testing.T) {
	p := seated(t)
	p.say("sort").say("yes")
	p.go_("/did").press("Put holiday.mp4 back").sees("“holiday.mp4” is back where it was.")
	if err := os.Rename(filepath.Join(p.d.folder.Dir(), "Programs"), filepath.Join(p.d.folder.Dir(), "Other")); err != nil {
		t.Fatal(err)
	}
	p.press("Open the folder Programs").sees("That did not work:")
	p.go_("/did").misses("That did not work:")
}

func TestEveryFileCanBeReached(t *testing.T) {
	dir, state := filepath.Join(t.TempDir(), "Downloads"), t.TempDir()
	for i := range 452 {
		put(t, dir, fmt.Sprintf("IMG_%04d.jpg", i), fmt.Sprint(i), now.Add(-90*24*time.Hour))
	}
	p := sit(t, dir, state)
	more := "Show more. 252 files are not shown yet"
	p.press("Show me").press(more).press("Show more. 52 files are not shown yet").misses("not shown yet")
	p.press("Leave IMG_0451.jpg here").press("Put away 451 files")
	p.go_("/did").press("Show more. 251 files are not shown yet").press("Show more. 51 files are not shown yet").press("Put IMG_0450.jpg back").sees("“IMG_0450.jpg” is back where it was.")
}

func TestWhatWasNotReadIsSaid(t *testing.T) {
	p := seated(t)
	put(t, p.d.folder.Dir(), "scan.pdf", "%PDF-1.4 no words", now.Add(-90*24*time.Hour))
	p.press("Show me") // the folder is looked at anew
	p.meanwhile(func() { p.d.find("zebra", true) }, func() {})
	p.sees("papers I could read says “zebra” on its first pages. 1 paper I could not read, such as scans, so it may still be there.")
}

func TestLettingItWorkAgainIsAnswered(t *testing.T) {
	p := seated(t)
	p.d.set.Off = true
	p.say("sort").press("Let it work again").sees("The sorter works again.").press("Sort my Downloads").sees("Nothing has moved yet.")
}

func TestPassedOverCanBeAskedAgain(t *testing.T) {
	p := seated(t)
	p.press("Show me").press("Go through them with me")
	for range 3 {
		p.press("Leave it here")
	}
	p.press("Go through them with me").sees("Where does this one belong? 1 of 3")
}
