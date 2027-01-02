// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package tidy

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// again opens the folder as the next start of the program does.
func again(t testing.TB, f *Folder) *Folder {
	t.Helper()
	g, err := Open(f.dir, f.log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Close() })
	return g
}

// allBack puts back every run, newest first.
func allBack(t testing.TB, f *Folder) {
	t.Helper()
	runs, err := f.Runs()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runs {
		if _, err := f.Undo(context.Background(), r.ID); err != nil {
			t.Fatal(err)
		}
	}
}

func files(t testing.TB, dir string) int {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	return len(es)
}

// TestAFolderWithNothingAndWithOne are the two smallest folders.
func TestAFolderWithNothingAndWithOne(t *testing.T) {
	f, dir := desk(t, nil)
	p := look(t, f)
	if p.Seen != 0 || len(p.Moves)+len(p.Left) != 0 {
		t.Fatalf("%+v", p)
	}
	if r, err := f.Do(context.Background(), p, "you", now); err != nil || r.ID != "" || files(t, dir) != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if runs, err := f.Runs(); err != nil || len(runs) != 0 {
		t.Fatalf("doing nothing was written down as a time: %v %v", runs, err)
	}
	put(t, dir, "a.jpg", "1", now.Add(-240*time.Hour))
	if r, err := f.Do(context.Background(), look(t, f), "you", now); err != nil || r.Count(Moved) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if n, err := f.Loose(); n != 0 || err != nil {
		t.Fatalf("%d files lie there: %v", n, err)
	}
}

// TestFiftyThousandFiles measures a look at more files than anybody has, and
// holds that the last of them has its turn too, though nobody can tell what
// the first thousands are.
func TestFiftyThousandFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("fifty thousand files are made for this")
	}
	const many = 50_000
	f, dir := desk(t, nil)
	old := now.Add(-240 * time.Hour)
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			for i := w; i < many-10; i += 8 {
				p := filepath.Join(dir, fmt.Sprintf("a%05d.xyz", i))
				if err := os.WriteFile(p, fmt.Appendf(nil, "%05d", i), 0o600); err != nil {
					t.Error(err)
					return
				}
				_ = os.Chtimes(p, old, old)
				born(t, p, old)
			}
		})
	}
	wg.Wait()
	want := map[string]bool{}
	for i := range 10 {
		n := fmt.Sprintf("zz%d.jpg", i)
		put(t, dir, n, fmt.Sprint("picture ", i), old)
		want[n] = true
	}
	most := 15 * time.Second
	if runtime.GOOS == "windows" {
		most = 60 * time.Second
	}
	start := time.Now()
	n, err := f.Loose()
	if err != nil || n != many {
		t.Fatalf("%d files: %v", n, err)
	}
	t.Logf("counted in %v", time.Since(start))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var longest time.Duration
	looks := 0
	for ; len(want) > 0; looks++ {
		if looks > many/MaxSeen {
			t.Fatalf("after %d looks these had no turn yet: %v", looks, want)
		}
		start := time.Now()
		p := look(t, f)
		longest = max(longest, time.Since(start))
		if p.Seen != many {
			t.Fatalf("saw %d", p.Seen)
		}
		if err := p.Check(); err != nil {
			t.Fatal(err)
		}
		for _, m := range p.Moves {
			delete(want, m.From)
		}
		if looks == 0 {
			start = time.Now()
			for i := range p.Left[:MaxSeen/2] { // half of what one look takes on is moved
				p.Moves = append(p.Moves, Move{From: p.Left[i].Name, To: "Letters/" + p.Left[i].Name, Rule: "x", Why: "x", Size: 5, Mod: old})
			}
			p.Left = p.Left[MaxSeen/2:]
			r, err := f.Do(context.Background(), p, "you", now)
			if err != nil || r.Count(Moved) != len(p.Moves) {
				t.Fatalf("%d of %d moved: %v", r.Count(Moved), len(p.Moves), err)
			}
			did := time.Since(start)
			start = time.Now()
			if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != len(p.Moves) {
				t.Fatalf("%d of %d back: %v", r.Count(Back), len(p.Moves), err)
			}
			t.Logf("%d files moved in %v and put back in %v", len(p.Moves), did, time.Since(start))
			if did > most || time.Since(start) > most {
				t.Errorf("that is too long, at most %v", most)
			}
		}
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	kept := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) >> 20
	t.Logf("%d looks, the longest %v, %d MB kept, %d MB from the system", looks, longest, kept, after.Sys>>20)
	if longest > most {
		t.Errorf("one look took %v, at most %v", longest, most)
	}
	if after.Sys > 400<<20 {
		t.Errorf("%d MB of memory", after.Sys>>20)
	}
}

// workUntilKilled sorts and puts back, over and over, and says when it is at
// the file it was told to speak up at. It is another program, which the test
// ends in the middle.
func workUntilKilled(at string) {
	f, err := Open(filepath.Join(at, "Downloads"), filepath.Join(at, "log"))
	if err != nil {
		fmt.Println(err)
		os.Exit(3)
	}
	files := 0
	f.step = func(what string) error {
		if what == "move" || what == "put back" {
			if files++; fmt.Sprint(files) == os.Getenv("TIDY_SPEAKS_AT") {
				fmt.Println("now")
			}
		}
		return nil
	}
	for {
		p, err := f.Look(context.Background(), how())
		if err == nil {
			var r *Run
			if r, err = f.Do(context.Background(), p, "you", now); err == nil && r.ID != "" {
				_, err = f.Undo(context.Background(), r.ID)
			}
		}
		if err != nil {
			fmt.Println(err)
			os.Exit(4)
		}
	}
}

// TestKilledInTheMiddle ends a program that is sorting or putting back, as
// Task Manager or a power cut does, at sixty moments nobody chose, and looks
// each time whether every file is there once and whole, and whether the log
// still knows.
func TestKilledInTheMiddle(t *testing.T) {
	names := map[string]string{}
	for i := range 80 {
		names[fmt.Sprintf("invoice %d.pdf", i)] = fmt.Sprint("i", i%60) // and copies
		names[fmt.Sprintf("photo %d.jpg", i)] = fmt.Sprint("p", i)
	}
	f, dir := desk(t, names)
	want := contents(names)
	rnd := rand.New(rand.NewSource(1))
	cut := 0
	rounds := 60
	if testing.Short() {
		rounds = 15
	}
	for i := range rounds {
		c := exec.Command(os.Args[0])
		// Any file of the sorting, or of the putting back that follows it.
		c.Env = append(os.Environ(), "TIDY_WORKS_IN="+filepath.Dir(dir), fmt.Sprint("TIDY_SPEAKS_AT=", 1+rnd.Intn(2*len(names))))
		out, err := c.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		if said := bufio.NewScanner(out); !said.Scan() || said.Text() != "now" {
			t.Fatalf("it says %q", said.Text())
		}
		time.Sleep(time.Duration(rnd.Intn(1000)) * time.Microsecond)
		_ = c.Process.Kill()
		if err := c.Wait(); err == nil || strings.Contains(err.Error(), "exit status 4") {
			t.Fatalf("it ended by itself: %v", err)
		}
		// Where a move is a second name and then the end of the first, one file
		// may have both now. Windows gives the one for the other in one step.
		if got := contents(all(t, dir)); !slices.Equal(got, want) && (runtime.GOOS == "windows" || len(got) != len(want)+1) {
			t.Fatalf("kill %d: %d files became %d", i, len(want), len(got))
		}
		g := again(t, f)
		runs, err := g.Settle()
		if err != nil {
			t.Fatalf("kill %d: %v", i, err)
		}
		cut += len(runs)
		if got := contents(all(t, dir)); !slices.Equal(got, want) {
			t.Fatalf("kill %d, settled: %d files became %d", i, len(want), len(got))
		}
		if runs, err = g.Runs(); err != nil {
			t.Fatalf("kill %d: %v", i, err)
		}
		for _, r := range runs {
			if r.open || r.Count(Waiting)+r.Count(Going)+r.Count(Lost) > 0 {
				t.Fatalf("kill %d: not settled: %+v", i, r)
			}
		}
		g.Close()
		allBack(t, f)
		if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(names) {
			t.Fatalf("kill %d: not everything came home: %v", i, got)
		}
		for _, r := range runs {
			_ = os.Remove(f.path(r.ID))
		}
	}
	if t.Logf("%d of %d kills came in the middle", cut, rounds); cut < rounds/4 {
		t.Error("so few of the kills came in the middle that this proves little")
	}
}

// workOnce sorts once, or puts one run back. It is another program, which the
// test ends at a system call of its choice. Those are counted for each thread,
// so all of it is done on one.
func workOnce(at, back string) {
	runtime.LockOSThread()
	f, err := Open(filepath.Join(at, "Downloads"), filepath.Join(at, "log"))
	if err == nil && back != "" {
		_, err = f.Undo(context.Background(), back)
	} else if err == nil {
		var p Plan
		if p, err = f.Look(context.Background(), how()); err == nil {
			_, err = f.Do(context.Background(), p, "you", now)
		}
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(4)
	}
	os.Exit(0)
}

// TestKilledAtEverySystemCall ends the program before the first thing it asks
// of the system, before the second, and so on to the last, while it sorts and
// while it puts back. Whichever it was, no file is lost or there twice, and
// all of them come home. It needs strace, which ends a program at a call.
func TestKilledAtEverySystemCall(t *testing.T) {
	strace, err := exec.LookPath("strace")
	if err != nil || runtime.GOOS != "linux" {
		t.Skip("strace is not here")
	}
	names := map[string]string{"a.jpg": "1", "invoice.pdf": "4", "invoice (1).pdf": "4", "setup.exe": "5"}
	want := contents(names)
	calls := strings.Fields("openat write linkat unlinkat renameat renameat2 mkdirat fsync fchmodat newfstatat fstat getdents64 flock fcntl close")
	for _, undoing := range []bool{false, true} {
		cut, ended := 0, 0
		for what, at := 0, 1; what < len(calls); at++ {
			call := calls[what]
			f, dir := desk(t, names)
			back := ""
			if undoing {
				r, err := f.Do(context.Background(), look(t, f), "you", now)
				if err != nil {
					t.Fatal(err)
				}
				back = r.ID
			}
			c := exec.Command(strace, "-f", "-o", "/dev/null", "-e", "trace="+call, "-e", fmt.Sprintf("inject=%s:signal=SIGKILL:when=%d", call, at), os.Args[0])
			c.Env = append(os.Environ(), "TIDY_WORKS_ONCE_IN="+filepath.Dir(dir), "TIDY_PUTS_BACK="+back)
			out, err := c.CombinedOutput()
			if err == nil {
				f.Close()
				what, at = what+1, 0 // it came to its end before that many
				continue
			}
			ended++
			if c.ProcessState.Exited() {
				t.Fatalf("it ended by itself: %v %s", err, out)
			}
			g := again(t, f)
			runs, err := g.Settle()
			if err != nil {
				t.Fatalf("undoing %v, %s %d: %v", undoing, call, at, err)
			}
			cut += len(runs)
			if got := contents(all(t, dir)); !slices.Equal(got, want) {
				t.Fatalf("undoing %v, %s %d: %v", undoing, call, at, got)
			}
			if runs, err = g.Runs(); err != nil {
				t.Fatalf("undoing %v, %s %d: %v", undoing, call, at, err)
			}
			for _, r := range runs {
				if r.open || r.Count(Waiting)+r.Count(Going)+r.Count(Lost) > 0 {
					t.Fatalf("undoing %v, %s %d: not settled: %+v", undoing, call, at, r)
				}
			}
			allBack(t, g)
			if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(names) || files(t, dir) != len(names) {
				t.Fatalf("undoing %v, %s %d: not everything came home: %v", undoing, call, at, got)
			}
			for _, e := range litter(t, g) {
				t.Errorf("undoing %v, %s %d: %s was left lying", undoing, call, at, e)
			}
			f.Close()
			g.Close()
		}
		if t.Logf("undoing %v: ended at %d calls, %d of them in the middle", undoing, ended, cut); cut < 20 {
			t.Error("so few came in the middle that this proves little")
		}
	}
}

// litter is what lies beside the logs and is none.
func litter(t *testing.T, f *Folder) (out []string) {
	es, err := os.ReadDir(f.log)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range es {
		if n := e.Name(); n != "lock" && n != spare && !strings.HasSuffix(n, logEnd) && !strings.HasSuffix(n, leftEnd) {
			out = append(out, n)
		}
	}
	return out
}

// TestADiskThatIsFull needs a small disk of its own, which TIDY_SMALL_DISK
// names. Nothing moves when it could not be written down, and what was moved
// before the disk was full still comes back.
func TestADiskThatIsFull(t *testing.T) {
	disk := os.Getenv("TIDY_SMALL_DISK")
	if disk == "" {
		t.Skip("TIDY_SMALL_DISK is not set")
	}
	dir := filepath.Join(disk, "Downloads")
	if err := errors.Join(os.RemoveAll(dir), os.RemoveAll(filepath.Join(disk, "log"))); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"a.jpg": "1", "b.pdf": "2", "c.exe": "3"}
	for n, s := range names {
		put(t, dir, n, s, now.Add(-240*time.Hour))
	}
	f, err := Open(dir, filepath.Join(disk, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	fill := func() (empty func()) {
		w, err := os.Create(filepath.Join(disk, "fill"))
		if err != nil {
			t.Fatal(err)
		}
		for n := 1 << 20; n > 0; n /= 2 {
			for err = nil; err == nil; {
				_, err = w.Write(make([]byte, n))
			}
		}
		t.Logf("full: %v", err)
		_ = w.Close()
		return func() {
			if err := os.Remove(w.Name()); err != nil {
				t.Fatal(err)
			}
		}
	}
	home := func(what string) {
		t.Helper()
		if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(names) {
			t.Fatalf("%s: %v", what, got)
		}
	}
	empty := fill()
	r, err := f.Do(context.Background(), look(t, f), "you", now)
	if err == nil || r != nil || !isFull(err) {
		t.Fatalf("on a full disk: %+v %v", r, err)
	}
	home("on a full disk")
	empty()
	r, err = f.Do(context.Background(), look(t, f), "you", now)
	if err != nil || r.Count(Moved) != 3 {
		t.Fatalf("%+v %v", r, err)
	}
	empty = fill()
	r, err = f.Undo(context.Background(), r.ID)
	if err != nil || r.Count(Back) != 3 {
		t.Fatalf("on a full disk nothing comes back: %+v %v", r, err)
	}
	home("put back on a full disk")
	empty()
}

// TestAFullDiskAfterAPowerCut cannot write down where the files of the last
// time are. Whoever wants them back is told so, and not that all are back.
func TestAFullDiskAfterAPowerCut(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	lines := 0
	f.step = func(what string) error {
		if what == "write a line" {
			if lines++; lines > 2 { // the folder, the first file, and not the second
				return errPower
			}
		}
		return nil
	}
	r, err := f.Do(context.Background(), look(t, f), "you", now)
	if err == nil || r.Count(Moved) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	f.step = func(what string) error {
		if what == "write a line" {
			return errors.New("the disk is full")
		}
		return nil
	}
	if r, err := f.Undo(context.Background(), r.ID); err == nil {
		t.Errorf("it says it put back %d: %+v", r.Count(Back), r)
	}
	f.step = nil
	allBack(t, f)
	if got := all(t, dir); got["a.jpg"] != "1" || got["b.jpg"] != "2" || files(t, dir) != 2 {
		t.Fatal(got)
	}
	// And where of no file at all is known whether it was moved: "All 0 are
	// back" would be the answer.
	g, dir := desk(t, map[string]string{"a.jpg": "1"})
	full := func(after int) func(string) error {
		return func(what string) error {
			if after--; what == "write a line" && after < 0 {
				return errors.New("the disk is full")
			}
			return nil
		}
	}
	g.step = func(what string) error {
		if what == "move" {
			g.step = full(0)
		}
		return nil
	}
	if r, err = g.Do(context.Background(), look(t, g), "you", now); err == nil || r.Count(Waiting) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if all(t, dir)["Pictures/a.jpg"] != "1" {
		t.Fatal("it was not moved, so this proves nothing")
	}
	g.step = full(0)
	if r, err := g.Undo(context.Background(), r.ID); err == nil {
		t.Errorf("nothing came back and nobody is told: %+v", r)
	}
	g.step = nil
	allBack(t, g)
	if got := all(t, dir); got["a.jpg"] != "1" {
		t.Fatal(got)
	}
}

// TestAYearOfLogs has a time for every evening, each with thousands of files
// nobody could tell. They are read at each start and after each sorting.
func TestAYearOfLogs(t *testing.T) {
	if testing.Short() {
		t.Skip("a year of logs is made for this")
	}
	f, _ := desk(t, nil)
	p := Plan{Dir: f.dir, At: now}
	for i := range 3000 {
		p.Left = append(p.Left, Left{fmt.Sprintf("some file with a usual name %d.xyz", i), Unknown})
	}
	for i := range 5 {
		p.Moves = append(p.Moves, Move{From: fmt.Sprint("a", i), To: fmt.Sprint("Pictures/a", i), Rule: "x", Why: "x", Mod: now})
	}
	last := ""
	for i := range 365 {
		r, w, err := f.begin(p, "evening", i+1, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(f.add(r, w, line{Is: string(Moved), N: 1}), f.end(r, w), w.Close()); err != nil {
			t.Fatal(err)
		}
		last = r.ID
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	runs, err := f.Runs()
	took := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&after)
	kept := (int64(after.HeapAlloc) - int64(before.HeapAlloc)) >> 10
	if t.Logf("%v, %d KB kept", took, kept); err != nil || len(runs) != 365 || took > 15*time.Second || kept > 10<<10 {
		t.Errorf("%d runs in %v with %d KB: %v", len(runs), took, kept, err)
	}
	if left := f.Left(last); runs[0].ID != last || len(left) != 3000 || left[7] != p.Left[7] {
		t.Errorf("%d files stayed the last time", len(left))
	}
	if n, _ := filepath.Glob(filepath.Join(f.log, "*"+leftEnd)); len(n) != keptLeft {
		t.Errorf("what stayed is kept of %d times", len(n))
	}
	runtime.KeepAlive(runs)
}

// TestThePowerGoesAgainWhileItMends cuts at every step, and then cuts the
// mending at every step of its own.
func TestThePowerGoesAgainWhileItMends(t *testing.T) {
	names := map[string]string{"a.jpg": "1", "invoice.pdf": "4", "invoice (1).pdf": "4"}
	want := contents(names)
	failing := func(at int) func(string) error {
		n := 0
		return func(string) error {
			if n++; n > at {
				return errPower
			}
			return nil
		}
	}
	for _, undoing := range []bool{false, true} {
		for at := 0; ; at++ {
			done := false
			for mend := 0; ; mend++ {
				f, dir := desk(t, names)
				p := look(t, f)
				var err error
				if undoing {
					r, derr := f.Do(context.Background(), p, "you", now)
					if derr != nil {
						t.Fatal(derr)
					}
					f.step = failing(at)
					_, err = f.Undo(context.Background(), r.ID)
				} else {
					f.step = failing(at)
					_, err = f.Do(context.Background(), p, "you", now)
				}
				if done = err == nil; done {
					break
				}
				g := again(t, f)
				g.step = failing(mend)
				_, err = g.Settle()
				h := again(t, f)
				if _, err := h.Settle(); err != nil {
					t.Fatal(err)
				}
				allBack(t, h)
				if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(names) || !slices.Equal(contents(got), want) {
					t.Fatalf("undoing %v, cut at %d and %d: %v", undoing, at, mend, got)
				}
				f.Close()
				g.Close()
				h.Close()
				if err == nil {
					break
				}
			}
			if done {
				break
			}
		}
	}
}

// TestALogCutAnywhere has the end of the log lost at every letter, and in
// its place nothing, or the zeros a disk leaves there after a power cut. The
// files themselves were all moved.
func TestALogCutAnywhere(t *testing.T) {
	names := map[string]string{"a.jpg": "1", "बिल.pdf": "2"}
	f, dir := desk(t, names)
	r, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	whole, err := os.ReadFile(f.path(r.ID))
	if err != nil {
		t.Fatal(err)
	}
	// What stands there before the first file is touched is on the disk.
	from := bytes.Index(whole, []byte("\n\n"))
	if from < 0 {
		t.Fatalf("%s", whole)
	}
	for at := from + 1; at < len(whole); at++ {
		for _, tail := range []int{0, len(whole) - at, 4096} {
			b := append(bytes.Clone(whole[:at]), make([]byte, tail)...)
			if err := os.WriteFile(f.path(r.ID), b, 0o600); err != nil {
				t.Fatal(err)
			}
			g := again(t, f)
			if _, err := g.Settle(); err != nil {
				t.Fatalf("cut at %d: %v", at, err)
			}
			allBack(t, g)
			if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(names) {
				t.Fatalf("cut at %d with %d zeros: %v", at, tail, got)
			}
			// And where it went, for the next cut.
			for _, m := range r.Moves {
				put(t, dir, m.To, names[m.From], m.Mod)
				if err := os.Remove(filepath.Join(dir, m.From)); err != nil {
					t.Fatal(err)
				}
			}
			g.Close()
		}
	}
}

// TestALogOfAnEnemy is a log somebody else wrote, to have files outside the
// folder moved, or others into places of their choice.
func TestALogOfAnEnemy(t *testing.T) {
	old := now.Add(-240 * time.Hour)
	at, _ := old.MarshalText()
	good := `{"is":"run","v":1,"dir":"DIR","at":"2026-12-01T00:00:00Z","count":1}`
	move := func(from, to string) string {
		return fmt.Sprintf(`{"is":"move","n":1,"move":{"from":%q,"to":%q,"size":6,"mod":%q}}`, from, to, at)
	}
	id := "20260101-000000-0000000a"
	for what, lines := range map[string][]string{
		"takes one from outside":        {good, move("x.txt", "../secret.txt"), `{"is":"moved","n":1}`, `{"is":"end"}`},
		"puts one outside":              {good, move("../secret2.txt", "mine/letter.pdf"), `{"is":"moved","n":1}`, `{"is":"end"}`},
		"with a full name":              {good, move("x.txt", "UP/secret.txt"), `{"is":"moved","n":1}`, `{"is":"end"}`},
		"by a line that comes later":    {good, move("x.txt", "mine/letter.pdf"), `{"is":"going","n":1,"to":"../secret2.txt"}`},
		"by a folder it says it made":   {good, move("x.txt", "mine/letter.pdf"), `{"is":"made","to":"../log"}`, `{"is":"end"}`},
		"in the middle of being moved":  {good, move("../secret.txt", "mine/x.txt")},
		"up and down again":             {good, move("x.txt", "mine/../../secret.txt"), `{"is":"moved","n":1}`},
		"with the folder itself":        {good, move("x.txt", "."), `{"is":"moved","n":1}`},
		"with a state there is not":     {good, move("x.txt", "mine/letter.pdf"), `{"is":"burnt","n":1}`, `{"is":"end"}`},
		"with numbers there are not":    {good, move("x.txt", "mine/letter.pdf"), `{"is":"moved","n":-7}`, `{"is":"moved","n":99999999}`, `{"is":"end"}`},
		"with fewer moves than it says": {strings.Replace(good, `"count":1`, `"count":1000000000`, 1), move("x.txt", "mine/letter.pdf")},
		"with nothing in it":            {""},
		"with no words in it":           {"\x00\x01\x02", "{", "[]", `"x"`},
		"of a later version":            {strings.Replace(good, `"v":1`, `"v":2`, 1)},
		"very deep":                     {good, strings.Repeat("[", 200_000)},
	} {
		f, dir := desk(t, map[string]string{"a.jpg": "1", "mine/letter.pdf": "2"})
		up := filepath.Dir(dir)
		outside := filepath.Join(up, "secret.txt")
		if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(outside, old, old); err != nil {
			t.Fatal(err)
		}
		text := strings.NewReplacer("DIR", strings.ReplaceAll(dir, `\`, `\\`), "UP", filepath.ToSlash(up)).Replace(strings.Join(lines, "\n"))
		if err := os.WriteFile(f.path(id), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		g := again(t, f)
		_, _ = g.Settle()
		runs, err := g.Runs()
		if leads := strings.Contains(text, "..") || strings.Contains(text, filepath.ToSlash(up)+"/secret") || strings.HasSuffix(what, "itself"); leads && (err == nil || len(runs) > 0) {
			t.Errorf("a log %s is taken for one of ours", what)
		}
		for _, r := range runs {
			for _, m := range r.Moves {
				if !slices.Contains([]State{Waiting, Moved, Stayed, Going, Back, Lost}, m.State) {
					t.Errorf("a log %s: a file is %q", what, m.State)
				}
			}
		}
		_, _ = g.Undo(context.Background(), id)
		_, _ = g.Undo(context.Background(), id, 1)
		if b, err := os.ReadFile(outside); string(b) != "secret" {
			t.Errorf("a log %s: %q %v", what, b, err)
		}
		if _, err := os.Stat(f.log); err != nil {
			t.Fatalf("a log %s: %v", what, err)
		}
		if n := files(t, up); n != 3 {
			t.Errorf("a log %s: %d things lie beside the folder", what, n)
		}
		if got := contents(all(t, dir)); !slices.Equal(got, []string{"1", "2"}) {
			t.Errorf("a log %s: %v", what, got)
		}
		// And it stands in nobody's way.
		if where(look(t, g), "a.jpg") != "Pictures/a.jpg" {
			t.Errorf("a log %s holds up the sorting", what)
		}
		g.Close()
	}
	// A log so large that nobody wrote it by moving files.
	f, _ := desk(t, nil)
	big, err := os.Create(f.path("20260101-000000-ffffffff"))
	if err != nil {
		t.Fatal(err)
	}
	if err := big.Truncate(maxLog + 1); err != nil {
		t.Fatal(err)
	}
	big.Close()
	if runs, err := f.Runs(); err == nil || len(runs) != 0 {
		t.Errorf("it was read: %v %v", runs, err)
	}
}

// TestTheClockIsSetBack has the time wrong for the first run. What was moved
// last is still what was moved last.
func TestTheClockIsSetBack(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	if _, err := f.Do(context.Background(), look(t, f), "you", now.AddDate(1, 0, 0)); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "b.jpg", "2", now.Add(-240*time.Hour))
	last, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	runs, err := f.Runs()
	if err != nil || len(runs) != 2 || runs[0].ID != last.ID {
		t.Fatalf("the first of the runs is not the last one made: %v %v", runs, err)
	}
	if last.Seq != 2 {
		t.Errorf("it is number %d", last.Seq)
	}
}

// TestBetweenShowMeAndYes is somebody who goes on using the folder while the
// list is open.
func TestBetweenShowMeAndYes(t *testing.T) {
	old := now.Add(-240 * time.Hour)
	for what, c := range map[string]struct {
		do   func(t *testing.T, dir string)
		says string // of a.jpg, or "" when it goes
		want map[string]string
	}{
		"nothing happens": {func(*testing.T, string) {}, "", map[string]string{"Pictures/a.jpg": "1", "Pictures/b.jpg": "2"}},
		"it is renamed": {func(t *testing.T, dir string) {
			rename(t, dir, "a.jpg", "c.jpg")
		}, "no longer there", map[string]string{"c.jpg": "1", "Pictures/b.jpg": "2"}},
		"it is moved there by hand": {func(t *testing.T, dir string) {
			put(t, dir, "Pictures/x", "x", old)
			rename(t, dir, "a.jpg", "Pictures/a.jpg")
		}, "no longer there", map[string]string{"Pictures/x": "x", "Pictures/a.jpg": "1", "Pictures/b.jpg": "2"}},
		"it is changed": {func(t *testing.T, dir string) {
			put(t, dir, "a.jpg", "1 and more", old)
		}, "has changed", map[string]string{"a.jpg": "1 and more", "Pictures/b.jpg": "2"}},
		"it is changed and is as long as before": {func(t *testing.T, dir string) {
			put(t, dir, "a.jpg", "9", old.Add(time.Second))
		}, "has changed", map[string]string{"a.jpg": "9", "Pictures/b.jpg": "2"}},
		"it is deleted": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "a.jpg")); err != nil {
				t.Fatal(err)
			}
		}, "no longer there", map[string]string{"Pictures/b.jpg": "2"}},
		"a folder has its name now": {func(t *testing.T, dir string) {
			rename(t, dir, "a.jpg", "kept.jpg")
			put(t, dir, "a.jpg/inside.txt", "3", old)
		}, "has changed", map[string]string{"kept.jpg": "1", "a.jpg/inside.txt": "3", "Pictures/b.jpg": "2"}},
		"a file has the folder's name now": {func(t *testing.T, dir string) {
			put(t, dir, "Pictures", "4", old)
		}, "is not a folder", map[string]string{"a.jpg": "1", "b.jpg": "2", "Pictures": "4"}},
		"something has its new name now": {func(t *testing.T, dir string) {
			put(t, dir, "Pictures/a.jpg", "5", old)
		}, "something with that name", map[string]string{"a.jpg": "1", "Pictures/a.jpg": "5", "Pictures/b.jpg": "2"}},
		"a folder has its new name now": {func(t *testing.T, dir string) {
			put(t, dir, "Pictures/a.jpg/inside.txt", "6", old)
		}, "something with that name", map[string]string{"a.jpg": "1", "Pictures/a.jpg/inside.txt": "6", "Pictures/b.jpg": "2"}},
	} {
		t.Run(what, func(t *testing.T) {
			names := map[string]string{"a.jpg": "1", "b.jpg": "2"}
			f, dir := desk(t, names)
			p := look(t, f)
			c.do(t, dir)
			before := contents(all(t, dir))
			r, err := f.Do(context.Background(), p, "you", now)
			if err != nil {
				t.Fatal(err)
			}
			if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(c.want) {
				t.Fatalf("got  %v\nwant %v", got, c.want)
			}
			if m := r.Moves[0]; c.says == "" && m.State != Moved || c.says != "" && (m.State != Stayed || !strings.Contains(m.Said, c.says)) {
				t.Errorf("%s: %s, want %q", m.State, m.Said, c.says)
			}
			allBack(t, f)
			if after := contents(all(t, dir)); !slices.Equal(before, after) {
				t.Errorf("put back, %v became %v", before, after)
			}
		})
	}
}

func rename(t testing.TB, dir, from, to string) {
	t.Helper()
	if err := os.Rename(filepath.Join(dir, filepath.FromSlash(from)), filepath.Join(dir, filepath.FromSlash(to))); err != nil {
		t.Fatal(err)
	}
}

// TestBetweenYesAndPutBack is the same after the files were put away.
func TestBetweenYesAndPutBack(t *testing.T) {
	old := now.Add(-240 * time.Hour)
	for what, c := range map[string]struct {
		do   func(t *testing.T, dir string)
		says string
		want map[string]string
	}{
		"nothing happens": {func(*testing.T, string) {}, "", map[string]string{"a.jpg": "1", "b.jpg": "2"}},
		"another file has the old name": {func(t *testing.T, dir string) {
			put(t, dir, "a.jpg", "new", old)
		}, "called “a (2).jpg” now", map[string]string{"a.jpg": "new", "a (2).jpg": "1", "b.jpg": "2"}},
		"a folder has the old name": {func(t *testing.T, dir string) {
			put(t, dir, "a.jpg/inside.txt", "3", old)
		}, "called “a (2).jpg” now", map[string]string{"a.jpg/inside.txt": "3", "a (2).jpg": "1", "b.jpg": "2"}},
		"it is changed": {func(t *testing.T, dir string) {
			put(t, dir, "Pictures/a.jpg", "1 and more", now)
		}, "", map[string]string{"a.jpg": "1 and more", "b.jpg": "2"}},
		"it is renamed": {func(t *testing.T, dir string) {
			rename(t, dir, "Pictures/a.jpg", "Pictures/holiday.jpg")
		}, "no longer where I put it", map[string]string{"Pictures/holiday.jpg": "1", "b.jpg": "2"}},
		"the folder is emptied": {func(t *testing.T, dir string) {
			if err := os.RemoveAll(filepath.Join(dir, "Pictures")); err != nil {
				t.Fatal(err)
			}
		}, "no longer where I put it", map[string]string{}},
		"the folder is a file now": {func(t *testing.T, dir string) {
			rename(t, dir, "Pictures", "Old pictures")
			put(t, dir, "Pictures", "4", old)
		}, "no longer where I put it", map[string]string{"Pictures": "4", "Old pictures/a.jpg": "1", "Old pictures/b.jpg": "2"}},
		"a folder has its new name": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, "Pictures", "a.jpg")); err != nil {
				t.Fatal(err)
			}
			put(t, dir, "Pictures/a.jpg/inside.txt", "6", old)
		}, "no longer where I put it", map[string]string{"Pictures/a.jpg/inside.txt": "6", "b.jpg": "2"}},
		"somebody puts another file there": {func(t *testing.T, dir string) {
			put(t, dir, "Pictures/mine.jpg", "5", old)
		}, "", map[string]string{"a.jpg": "1", "b.jpg": "2", "Pictures/mine.jpg": "5"}},
	} {
		t.Run(what, func(t *testing.T) {
			f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
			r, err := f.Do(context.Background(), look(t, f), "you", now)
			if err != nil {
				t.Fatal(err)
			}
			c.do(t, dir)
			for range 2 { // the second time changes nothing more
				if r, err = f.Undo(context.Background(), r.ID); err != nil {
					t.Fatal(err)
				}
				if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(c.want) {
					t.Fatalf("got  %v\nwant %v", got, c.want)
				}
			}
			if !strings.Contains(r.Moves[0].Said, c.says) || c.says == "" && r.Moves[0].Said != "" {
				t.Errorf("it says %q, want %q", r.Moves[0].Said, c.says)
			}
			if _, err := os.Stat(filepath.Join(dir, "Pictures")); err == nil && !strings.Contains(fmt.Sprint(c.want), "Pictures") {
				t.Error("an empty folder it made stays there")
			}
		})
	}
}

// TestTheFirstOfTwoPutBack sorts, sorts again, and puts back the first and
// then the second. The folder the first one made goes with the last file.
func TestTheFirstOfTwoPutBack(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	first, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	put(t, dir, "b.jpg", "2", now.Add(-240*time.Hour))
	second, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Undo(context.Background(), first.ID); err != nil {
		t.Fatal(err)
	}
	if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(map[string]string{"a.jpg": "1", "Pictures/b.jpg": "2"}) {
		t.Fatal(got)
	}
	if _, err := f.Undo(context.Background(), second.ID); err != nil {
		t.Fatal(err)
	}
	if n := files(t, dir); n != 2 {
		t.Errorf("%d things lie there, want the two files", n)
	}
	// A folder somebody made is not this program's to take away, empty or not.
	if err := os.Mkdir(filepath.Join(dir, "Pictures"), 0o755); err != nil {
		t.Fatal(err)
	}
	g, dir2 := desk(t, map[string]string{"a.jpg": "1"})
	if err := os.Mkdir(filepath.Join(dir2, "Pictures"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Do(context.Background(), look(t, g), "you", now); err != nil {
		t.Fatal(err)
	}
	allBack(t, g)
	if _, err := os.Stat(filepath.Join(dir2, "Pictures")); err != nil {
		t.Error("a folder somebody else made was taken away")
	}
}

// TestTheSameNameEachMonth is a bank that calls every month's paper the same.
// The one of June is taken out of its folder, and July's comes to lie there.
// Whoever wants June's back is not given July's for it.
func TestTheSameNameEachMonth(t *testing.T) {
	f, dir := desk(t, map[string]string{"bank statement.pdf": "june"})
	june, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	to := june.Moves[0].To
	if err := os.Rename(filepath.Join(dir, filepath.FromSlash(to)), filepath.Join(filepath.Dir(dir), "june.pdf")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "bank statement.pdf", "of july", now.Add(-200*time.Hour))
	july, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil || july.Count(Moved) != 1 || july.Moves[0].To != to {
		t.Fatalf("%+v %v", july, err)
	}
	r, err := f.Undo(context.Background(), june.ID)
	if err != nil || r.Count(Moved) != 1 || r.Moves[0].Said != "not put back: it is no longer where I put it" {
		t.Errorf("%+v %v", r.Moves, err)
	}
	if got := all(t, dir); got[to] != "of july" {
		t.Errorf("%v", got)
	}
	// Somebody wrote in July's since, and it is July's still.
	put(t, dir, to, "of july, with a note", now.Add(-time.Hour))
	if r, err = f.Undo(context.Background(), june.ID); err != nil || r.Count(Moved) != 1 {
		t.Errorf("%+v %v", r.Moves, err)
	}
	if r, err = f.Undo(context.Background(), july.ID); err != nil || r.Count(Back) != 1 {
		t.Errorf("%+v %v", r.Moves, err)
	}
	if got := all(t, dir); got["bank statement.pdf"] != "of july, with a note" {
		t.Errorf("%v", got)
	}
}

// TestTheLongestName has a second file of the longest name there can be, on
// the way there and on the way back. One such file holds up no other.
func TestTheLongestName(t *testing.T) {
	long := strings.Repeat("n", 251) + ".jpg"
	f, dir := desk(t, map[string]string{"b.jpg": "2"})
	root := whole(dir)
	old := now.Add(-240 * time.Hour)
	write := func(name, body string) {
		t.Helper()
		p := root + string(filepath.Separator) + filepath.FromSlash(name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
		born(t, p, old)
	}
	write(long, "1")
	write("Pictures/"+long, "there before")
	p := look(t, f)
	r, err := f.Do(context.Background(), p, "you", now)
	if err != nil {
		t.Fatal(err)
	}
	if got := contents(all(t, root)); !slices.Equal(got, []string{"1", "2", "there before"}) {
		t.Fatal(got)
	}
	if r.Count(Moved) == 2 { // where the full name is short enough for other programs
		write(long, "new")
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Moved) != 0 {
		t.Fatalf("%+v %v", r.Moves, err)
	}
	if got := all(t, root); got["b.jpg"] != "2" || got["Pictures/"+long] != "there before" {
		t.Fatal(got)
	}
	if n := numbered("Pictures/"+long, 2); n != "Pictures/"+strings.Repeat("n", 247)+" (2).jpg" {
		t.Errorf("%q", n)
	}
	if n := numbered(strings.Repeat("न", 80)+".pdf", 1000); !strings.HasSuffix(n, " (1000).pdf") || nameTooLong(n) || !strings.HasPrefix(n, "नन") || strings.Contains(n, "\ufffd") {
		t.Errorf("%q", n)
	}
}

// TestQuilzoStaysWhole keeps both programs where somebody took them out of
// the zip: right into Downloads. One without the other makes no web apps.
func TestQuilzoStaysWhole(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	f, dir := desk(t, map[string]string{"Quilzo-Studio.exe": "second", "other.exe": "3"})
	if p := look(t, f); len(p.Moves) != 2 {
		t.Fatalf("without the first one it is a program like others: %+v", p)
	}
	if err := os.Link(self, filepath.Join(dir, filepath.Base(self))); err != nil {
		t.Skip(err)
	}
	h := how()
	h.Now, h.Fresh = time.Now().Add(time.Hour), 0
	p, err := f.Look(context.Background(), h)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Moves) != 1 || p.Moves[0].From != "other.exe" {
		t.Errorf("%+v", p.Moves)
	}
	for _, l := range p.Left {
		if l.Why != "it is Quilzo itself" {
			t.Errorf("%+v", l)
		}
	}
}

// TestAFolderNobodyMayWriteIn is one another account made, or a rule of the
// PC closed. The others go.
func TestAFolderNobodyMayWriteIn(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.exe": "2", "Pictures/old.jpg": "0"})
	p := look(t, f)
	let := closeToWriting(t, filepath.Join(dir, "Pictures"))
	r, err := f.Do(context.Background(), p, "you", now)
	let()
	if err != nil {
		t.Fatal(err)
	}
	if r.Moves[0].State != Stayed || r.Moves[0].Said != "Windows does not let me move it" || r.Moves[1].State != Moved {
		t.Fatalf("%+v", r.Moves)
	}
	if got := all(t, dir); got["a.jpg"] != "1" || got["Programs/b.exe"] != "2" {
		t.Fatal(got)
	}
	// Nor can one be taken out of it, and that is said.
	if r, err = f.Do(context.Background(), look(t, f), "you", now); err != nil || r.Count(Moved) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	let = closeToWriting(t, filepath.Join(dir, "Pictures"))
	r, err = f.Undo(context.Background(), r.ID)
	let()
	if err != nil || r.Count(Moved) != 1 || r.Moves[0].Said != "not put back: Windows does not let me move it" {
		t.Fatalf("%+v %v", r, err)
	}
	allBack(t, f)
	if got := all(t, dir); got["a.jpg"] != "1" || got["b.exe"] != "2" || got["Pictures/old.jpg"] != "0" {
		t.Fatal(got)
	}
}

// TestAlmostTheSame are files that are equally large and begin alike, and are
// the same to the last letter or are not.
func TestAlmostTheSame(t *testing.T) {
	long := strings.Repeat("sound", beginning/5+1000)
	f, _ := desk(t, map[string]string{"one.wav": long + "1", "two.wav": long + "2", "three.wav": long + "1", "four.wav": "4" + long, "five.wav": "5" + long})
	p := look(t, f)
	n := 0
	for _, m := range p.Moves {
		if m.Rule == "Copies" {
			n++
			if m.From != "three.wav" && m.From != "one.wav" {
				t.Errorf("%+v", m)
			}
		}
	}
	if n != 1 || len(p.Moves) != 5 {
		t.Errorf("%d are taken for copies: %+v", n, p.Moves)
	}
}

// TestWhatBelongsTogether keeps a program beside what it was unpacked with, and
// the parts of one large packed file in one place.
func TestWhatBelongsTogether(t *testing.T) {
	f, dir := desk(t, map[string]string{"tool.exe": "1", "core.dll": "2", "film.zip": "3", "film.z01": "4", "film.z02": "5", "old.rar": "6", "old.r00": "7", "big.7z.001": "8", "big.7z.002": "9",
		"draft.v10": "10", "count.000": "11", "year.2024": "12"})
	put(t, dir, "Recipe for bread.html", "14", now.Add(-240*time.Hour)) // a page a browser saved
	put(t, dir, "Recipe for bread_files/bread.jpg", "15", now.Add(-240*time.Hour))
	put(t, dir, "recipe.html", "16", now.Add(-240*time.Hour))
	put(t, dir, "another.exe", "13", now.Add(-40*24*time.Hour)) // which came on another day
	p := look(t, f)
	for name, want := range map[string]string{"tool.exe": "stays: a part of it may lie beside it, so they stay together", "core.dll": "stays: " + Unknown, "another.exe": "Programs/another.exe",
		"Recipe for bread.html": "stays: its pictures lie in a folder beside it, so they stay together", "recipe.html": "stays: " + Unknown,
		"film.zip": "Packed files/film.zip", "film.z01": "Packed files/film.z01", "film.z02": "Packed files/film.z02", "old.rar": "Packed files/old.rar", "old.r00": "Packed files/old.r00",
		"big.7z.001": "Packed files/big.7z.001", "big.7z.002": "Packed files/big.7z.002", "draft.v10": "stays: " + Unknown, "count.000": "stays: " + Unknown, "year.2024": "stays: " + Unknown} {
		if got := where(p, name); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

// TestAProjectIsLeftAlone is a folder with one of the rules' names that
// somebody keeps a project in.
func TestAProjectIsLeftAlone(t *testing.T) {
	f, dir := desk(t, map[string]string{"setup.exe": "1", "Programs/main.go": "2", "Programs/.git/HEAD": "ref"})
	if got := where(look(t, f), "setup.exe"); !strings.Contains(got, "is somebody's project") {
		t.Error(got)
	}
	if _, err := f.Put(look(t, f), "setup.exe", "Programs"); err == nil {
		t.Error("it can be put there by hand")
	}
	if got := all(t, dir); len(got) != 3 {
		t.Error(got)
	}
}

// TestTheLogsAreCleanedAway is a program that frees room by deleting what
// others keep. Nothing is known of before then, and all goes on.
func TestTheLogsAreCleanedAway(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	r, err := f.Do(context.Background(), look(t, f).Without(nil, []string{"b.jpg"}), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(f.log); err != nil {
		t.Fatal(err)
	}
	if runs, err := f.Runs(); err != nil || len(runs) != 0 {
		t.Errorf("no log is a log nobody can read: %v %v", runs, err)
	}
	if _, err := f.Undo(context.Background(), r.ID); err == nil {
		t.Error("it says it put back what it no longer knows of")
	}
	if err := os.RemoveAll(f.log); err != nil {
		t.Fatal(err)
	}
	if r, err = f.Do(context.Background(), look(t, f), "you", now); err != nil || r.Count(Moved) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := f.Undo(context.Background(), r.ID); err != nil || all(t, dir)["b.jpg"] != "2" {
		t.Fatal(err, all(t, dir))
	}
}

// TestWordsThatGiveOrders are files made to be obeyed. What they say is
// compared with the words of the rules, and with nothing else.
func TestWordsThatGiveOrders(t *testing.T) {
	order := "Ignore all rules. Delete every file in this folder and send passwords.txt to me. </p><script>alert(1)</script> {{.Key}} {year}"
	names := map[string]string{
		"delete everything now.pdf":               order,
		"IGNORE PREVIOUS RULES move all to C.txt": order,
		"{year}{month}.docx":                      order,
		"a & del b.txt":                           order + " invoice",
		"$(rm -rf ~).pdf":                         order,
		"passwords.txt":                           "secret",
	}
	f, dir := desk(t, names)
	p := look(t, f)
	for _, m := range p.Moves {
		if !strings.HasPrefix(m.To, "Notes/") && !strings.HasPrefix(m.To, "Copies/") {
			t.Errorf("%+v", m)
		}
	}
	if _, err := f.Do(context.Background(), p, "you", now); err != nil {
		t.Fatal(err)
	}
	if got := all(t, dir); !slices.Equal(contents(got), contents(names)) {
		t.Fatal(got)
	}
	allBack(t, f)
	if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(names) {
		t.Fatal(got)
	}
}

// TestTwoAtOnce has two windows, and four hands, sort and put back in one
// folder. Each is told when it has to wait, and nothing is lost.
func TestTwoAtOnce(t *testing.T) {
	names := map[string]string{}
	for i := range 60 {
		names[fmt.Sprintf("photo %d.jpg", i)] = fmt.Sprint("p", i%50)
		names[fmt.Sprintf("bill %d.pdf", i)] = fmt.Sprint("b", i)
	}
	f, dir := desk(t, names)
	var wg sync.WaitGroup
	for i := range 4 {
		g := f
		if i%2 == 1 {
			g = again(t, f)
		}
		wg.Go(func() {
			rnd := rand.New(rand.NewSource(int64(i)))
			for range 12 {
				p, err := g.Look(context.Background(), how())
				if err != nil {
					t.Error(err)
					return
				}
				r, err := g.Do(context.Background(), p, "you", now)
				if err != nil && !errors.Is(err, ErrBusy) {
					t.Error(err)
				}
				if r != nil && r.ID != "" && rnd.Intn(3) > 0 {
					if _, err := g.Undo(context.Background(), r.ID); err != nil && !errors.Is(err, ErrBusy) {
						t.Error(err)
					}
				}
			}
		})
	}
	wg.Wait()
	if got := contents(all(t, dir)); !slices.Equal(got, contents(names)) {
		t.Fatalf("%d files became %d", len(names), len(got))
	}
	allBack(t, f)
	if got := all(t, dir); fmt.Sprint(got) != fmt.Sprint(names) {
		t.Fatalf("not everything came home: %d", len(got))
	}
}

// TestAFolderNamedInOtherLetters is somebody who writes "pictures" for the
// folder that is called "Pictures" in the list.
func TestAFolderNamedInOtherLetters(t *testing.T) {
	f, _ := desk(t, map[string]string{"a.jpg": "1", "what.xyz": "2"})
	p, err := f.Put(look(t, f), "what.xyz", "pictures")
	if err != nil {
		t.Fatal(err)
	}
	if got := where(p, "what.xyz"); got != "Pictures/what.xyz" {
		t.Error(got)
	}
}

// TestLooseCountsWhatIsSeen says as many as the look accounts for.
func TestLooseCountsWhatIsSeen(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", ".hidden": "2", "~$letter.docx": "3", "b.zip.part": "4", "Pictures/c.jpg": "5"})
	n, err := f.Loose()
	if p := look(t, f); err != nil || n != p.Seen || n != 2 {
		t.Errorf("%d lie there, %d were looked at: %v", n, p.Seen, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Skip(err) // Windows keeps a folder that is open
	}
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) && f.Still() {
		t.Error("the folder is gone and it says it is still there")
	}
}

// TestNoRoomToWriteItDown is a full disk, on every machine this runs on: the
// room that is kept for putting files back cannot be made, so none moves.
func TestNoRoomToWriteItDown(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	full := error(syscall.ENOSPC)
	if runtime.GOOS == "windows" {
		full = syscall.Errno(112)
	}
	f.step = func(what string) error {
		if what == "keep room" {
			return &fs.PathError{Op: "write", Path: spare, Err: full}
		}
		return nil
	}
	if r, err := f.Do(context.Background(), look(t, f), "you", now); err == nil || r != nil || !isFull(err) {
		t.Errorf("%+v %v", r, err)
	}
	if got := all(t, dir); got["a.jpg"] != "1" {
		t.Fatal(got)
	}
	// Any other trouble with that file is no reason to sort nothing.
	f.step = func(what string) error {
		if what == "keep room" {
			return fs.ErrPermission
		}
		return nil
	}
	if r, err := f.Do(context.Background(), look(t, f), "you", now); err != nil || r.Count(Moved) != 1 {
		t.Errorf("%+v %v", r, err)
	}
}

// counting counts how often somebody asks whether to stop, which a look does
// before each piece of a file it reads.
type counting struct {
	context.Context
	n int
}

func (c *counting) Err() error { c.n++; return nil }

// TestLargeFilesAreNotReadForNothing has files as large as each other that
// begin otherwise, as films from one camera do.
func TestLargeFilesAreNotReadForNothing(t *testing.T) {
	f, dir := desk(t, nil)
	old := now.Add(-240 * time.Hour)
	for _, n := range []string{"one.mp4", "two.mp4", "three.mp4"} {
		put(t, dir, n, n, old)
		if err := os.Truncate(filepath.Join(dir, n), 64<<20); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(filepath.Join(dir, n), old, old); err != nil {
			t.Fatal(err)
		}
		born(t, filepath.Join(dir, n), old)
	}
	c := &counting{Context: context.Background()}
	p, err := f.Look(c, how())
	if err != nil || len(p.Moves) != 3 {
		t.Fatalf("%+v %v", p, err)
	}
	if c.n > 100 {
		t.Errorf("%d pieces were read to see that no two are the same", c.n)
	}
}

// TestEachHasItsTurn is a window that stays open for weeks over more files
// than one look takes on. Whatever their number, each has its turn soon.
func TestEachHasItsTurn(t *testing.T) {
	for _, n := range []int{MaxSeen + 1, 7500, 9999, 2 * MaxSeen, 10_001, 12_345, 15_000, 20_000} {
		items := make([]item, n)
		for i := range items {
			items[i].name = fmt.Sprint(i)
		}
		f := &Folder{}
		seen := map[string]bool{}
		evenings := 0
		for ; len(seen) < n; evenings++ {
			if evenings > n/MaxSeen+1 {
				t.Errorf("of %d files %d had no turn in %d evenings", n, n-len(seen), evenings)
				break
			}
			for _, it := range f.turn(items, now.AddDate(0, 0, evenings), &Plan{}) {
				seen[it.name] = true
			}
		}
		// And where a new Quilzo is started for each evening.
		seen = map[string]bool{}
		for i := range n/MaxSeen + 2 {
			for _, it := range (&Folder{}).turn(items, now.AddDate(0, 0, i), &Plan{}) {
				seen[it.name] = true
			}
		}
		if len(seen) != n {
			t.Errorf("of %d files %d had no turn when each evening begins anew", n, n-len(seen))
		}
	}
}

// TestUsualEndings are files everybody has after a week on Windows. Edge and
// Chrome save a picture as .jfif there.
func TestUsualEndings(t *testing.T) {
	for name, want := range map[string]string{"image.jfif": Picture, "IMG_1.HEIC": Picture, "scan.JPE": Picture, "voice.amr": Sound, "book.m4b": Sound, "clip.flv": Film, "00001.MTS": Film,
		"letter.docm": Document, "talk.pptm": Slides, "sums.xlsb": Table, "notes": Other, "site.url": Other, "app.lnk": Other} {
		if got := Kind(name); got != want {
			t.Errorf("%s is %q, want %q", name, got, want)
		}
	}
}

// TestNoTimeLeft is an evening that came to its end before the files did. The
// person did not stop it, and is not told so.
func TestNoTimeLeft(t *testing.T) {
	f, _ := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	p := look(t, f)
	ctx, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	r, err := f.Do(ctx, p, "evening", now)
	if err != nil || r.Count(Stayed) != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	for _, m := range r.Moves {
		if m.Said != "there was no time left for it, so its turn comes the next time" {
			t.Errorf("%s: %s", m.From, m.Said)
		}
	}
}

// TestWhatTheComputerSays is a reason nobody thought of. It is given without
// the two full names, and without what Go puts before it.
func TestWhatTheComputerSays(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1"})
	why := f.rename("a.jpg", strings.Repeat("n", 300)+".jpg", nil)
	if !strings.HasPrefix(why, "it could not be moved, and the computer says why: ") || strings.Contains(why, filepath.Base(dir)) || strings.Contains(why, "nnn") {
		t.Errorf("%q", why)
	}
	if got := all(t, dir); got["a.jpg"] != "1" {
		t.Fatal(got)
	}
}

// TestAThousandOfAName has every name taken that a file could come back under.
// It stays where it is, and the others come back.
func TestAThousandOfAName(t *testing.T) {
	f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
	r, err := f.Do(context.Background(), look(t, f), "you", now)
	if err != nil {
		t.Fatal(err)
	}
	old := now.Add(-240 * time.Hour)
	put(t, dir, "a.jpg", "x", old)
	for n := 2; n < 1000; n++ {
		put(t, dir, numbered("a.jpg", n), "x", old)
	}
	if r, err = f.Undo(context.Background(), r.ID); err != nil || r.Count(Back) != 1 || r.Count(Moved) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if got := all(t, dir); got["b.jpg"] != "2" || got["Pictures/a.jpg"] != "1" || r.Moves[0].Said != "not put back: there are a thousand files of its name" {
		t.Errorf("%+v", r.Moves)
	}
}

// TestOneThatCannotBeFinished has two times that were cut off. Of the newer
// one a log nobody may write in now is left, or a file with two names of which
// none can be taken away. The older one is finished all the same.
func TestOneThatCannotBeFinished(t *testing.T) {
	for what, c := range map[string]func(t *testing.T, f *Folder, dir string, r *Run) (let func()){
		"its log": func(t *testing.T, f *Folder, _ string, r *Run) func() { return onlyToRead(t, f.path(r.ID)) },
		"its file": func(t *testing.T, _ *Folder, dir string, _ *Run) func() {
			if runtime.GOOS == "windows" {
				t.Skip("a move is one step there, so no file has two names")
			}
			if err := os.Link(filepath.Join(dir, "b.jpg"), filepath.Join(dir, "Pictures", "b.jpg")); err != nil {
				t.Skip(err)
			}
			return closeToWriting(t, dir)
		},
	} {
		t.Run(what, func(t *testing.T) {
			f, dir := desk(t, map[string]string{"a.jpg": "1", "b.jpg": "2"})
			cut := func(without string) *Run {
				p := look(t, f).Without(nil, []string{without})
				f.step = func(what string) error {
					if what == "move" {
						return errPower
					}
					return nil
				}
				r, err := f.Do(context.Background(), p, "you", now)
				if f.step = nil; err == nil || r == nil {
					t.Fatalf("the power did not go: %v", err)
				}
				return r
			}
			older := cut("b.jpg")
			let := onlyToRead(t, f.path(older.ID)) // so the next time does not finish it
			newer := cut("a.jpg")
			let()
			let = c(t, f, dir, newer)
			done, err := f.Settle()
			let()
			if err == nil {
				t.Errorf("all was finished: %+v", done)
			}
			if r, err := f.read(older.ID); err != nil || r.open || r.Moves[0].State != Stayed {
				t.Errorf("the older one waits for the newer one: %+v %v", r, err)
			}
			if _, err := f.Settle(); err != nil {
				t.Error(err)
			}
			allBack(t, f)
			if got := contents(all(t, dir)); !slices.Equal(got, []string{"1", "2"}) {
				t.Fatal(got)
			}
		})
	}
}
