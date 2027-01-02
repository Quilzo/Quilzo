// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package beside

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Keeper has the studio run while somebody uses it: it is started when a
// page of it is wanted, only one runs at a time, and it ends a while after
// nobody looks at it any more, so its memory comes back.
type Keeper struct {
	Studio Studio
	// After is how long it stays when nobody looks.
	After time.Duration
	// Fell is called when it ended by itself.
	Fell func()

	do      sync.Mutex // starting and stopping, one after the other
	mu      sync.Mutex
	runs    *Running
	sites   map[string]bool // where the site was, each time
	idle    *time.Timer
	idleAt  int // counts the times it was wanted, so that an old wait ends nothing
	closing bool
	stop    context.CancelFunc // ends a start that is under way
}

// Door gives an address that opens a page of the studio, which is started
// for it where it does not run, and the places its pages are at.
func (k *Keeper) Door(path string) (door string, sites []string, err error) {
	k.wanted()
	k.do.Lock()
	defer k.do.Unlock()
	for try := 0; ; try++ {
		k.mu.Lock()
		r, closing := k.runs, k.closing
		k.mu.Unlock()
		if closing {
			return "", nil, context.Canceled
		}
		if r == nil {
			if r, err = k.start(); err != nil {
				return "", nil, err
			}
			if path == "/" {
				return r.First, r.sites(), nil
			}
		}
		if door, err = r.Open(path); err == nil {
			return door, r.sites(), nil
		}
		if errors.Is(err, errSilent) && !r.Busy() {
			// It runs, and would not answer the next time either. It is ended,
			// which is told as a fall, and the next door is a new one's.
			r.Stop()
			return "", nil, err
		}
		select {
		case <-r.Done(): // it fell just now: once more, with a new one
			if try == 0 {
				k.gone(r)
				continue
			}
		default:
		}
		return "", nil, err
	}
}

func (r *Running) sites() []string { return []string{r.Studio, r.Site} }

// start runs a new one and watches for its end. do is held.
func (k *Keeper) start() (*Running, error) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	k.mu.Lock()
	k.stop = stop
	if k.closing {
		stop()
	}
	k.mu.Unlock()
	r, err := k.Studio.Start(ctx)
	if err != nil {
		return nil, err
	}
	k.mu.Lock()
	k.runs, k.stop = r, nil
	if k.sites == nil {
		k.sites = map[string]bool{}
	}
	k.sites[r.Site] = true
	k.mu.Unlock()
	go func() {
		<-r.Done()
		if k.gone(r) && k.Fell != nil {
			k.Fell()
		}
	}()
	return r, nil
}

// gone forgets one that has ended, and says whether that was news.
func (k *Keeper) gone(r *Running) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.runs != r {
		return false
	}
	k.runs = nil
	return true
}

// Use says which program the next start runs.
func (k *Keeper) Use(exe string) {
	k.do.Lock()
	defer k.do.Unlock()
	k.Studio.Exe = exe
}

// OfSite says whether an address like http://localhost:8080 was the site's,
// now or with one that ran before: a number can be taken meanwhile, and the
// next one has another.
func (k *Keeper) OfSite(at string) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.sites[at]
}

// Runs gives the one that runs, or nothing.
func (k *Keeper) Runs() *Running {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.runs
}

// wanted ends the wait for its end.
func (k *Keeper) wanted() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.idleAt++
	if k.idle != nil {
		k.idle.Stop()
		k.idle = nil
	}
}

// Idle says that nobody looks at the studio now.
func (k *Keeper) Idle() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.idle != nil {
		k.idle.Stop()
	}
	k.idleAt++
	at := k.idleAt
	end := time.Now().Add(k.After + patience)
	var ends func()
	ends = func() {
		k.do.Lock()
		defer k.do.Unlock()
		k.mu.Lock()
		r, still := k.runs, k.idleAt == at
		if still && r != nil && r.Busy() && time.Now().Before(end) {
			// Something of the person's is on its way. It is let arrive.
			k.idle = time.AfterFunc(min(k.After, time.Second), ends)
			still = false
		}
		if still {
			k.runs = nil // what ends now was asked to
		}
		k.mu.Unlock()
		if still && r != nil {
			r.Stop()
		}
	}
	k.idle = time.AfterFunc(k.After, ends)
}

// patience is how long something that is being sent keeps the studio when
// nobody looks.
const patience = 10 * time.Minute

// Renew ends the one that runs, so that the next page wanted starts another.
func (k *Keeper) Renew() {
	k.do.Lock()
	defer k.do.Unlock()
	k.mu.Lock()
	r := k.runs
	k.runs = nil
	k.mu.Unlock()
	if r != nil {
		r.Stop()
	}
}

// Close ends the studio, and nothing starts one again.
func (k *Keeper) Close() {
	k.wanted()
	k.mu.Lock()
	k.closing = true
	if k.stop != nil {
		k.stop()
	}
	k.mu.Unlock()
	k.do.Lock()
	defer k.do.Unlock()
	k.mu.Lock()
	r := k.runs
	k.runs = nil
	k.mu.Unlock()
	if r != nil {
		r.Stop()
	}
}
