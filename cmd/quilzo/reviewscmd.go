// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/admin"
	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/audit"
	"github.com/quilzo/quilzo/internal/auth"
	"github.com/quilzo/quilzo/internal/letters"
	"github.com/quilzo/quilzo/internal/public"
	"github.com/quilzo/quilzo/internal/rated"
	"github.com/quilzo/quilzo/internal/throttle"
	"github.com/quilzo/quilzo/internal/webhook"
)

// Reviews (internal/rated): asked for by the thank-you letter, said on the
// site, and answered here.
//
// What customers say is in reviews/, which the site writes. What the owner
// answered and kept off the page is in reviews.json, which it cannot: a site
// somebody broke into can add a review and cannot speak as the owner.

func saidStore(root string) rated.Store { return rated.Store{Dir: filepath.Join(root, "reviews")} }

func reviewAnswersPath(root string) string { return filepath.Join(root, "reviews.json") }

func loadReviewAnswers(root string) (rated.Answers, error) {
	b, err := atomicfile.Read(reviewAnswersPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return rated.Answers{}, nil
	}
	if err != nil {
		return nil, err
	}
	return rated.ParseAnswers(b)
}

// publicReviews is what the site takes and shows them with.
func publicReviews(root string) *public.Reviews {
	return &public.Reviews{
		Store:   saidStore(root),
		Answers: func() (rated.Answers, error) { return loadReviewAnswers(root) },
		Limit:   throttle.New(throttlePolicy(mustConfig(root))),
		Audit: func(action, of, source string, ok bool) {
			outcome := audit.Success
			if !ok {
				outcome = audit.Denied
			}
			record(root, audit.Record{Action: action, Resource: "/reviews/" + of, Outcome: outcome, Principal: source, Kind: audit.KindUnknown})
		},
		Notify: func(of, id string) {
			_, name, _ := strings.Cut(of, ":")
			tellOfVisitor(root, webhook.Event{Type: "reviewed", Service: name, Ref: id})
		},
	}
}

// -- who is asked ---------------------------------------------------------------

// letterKey is what an address is turned into somebody with no name by. It
// is the owner's part's alone, so what the site keeps says nothing of who.
func letterKey(root string) ([]byte, error) {
	path := filepath.Join(root, "letters", "key")
	b, err := atomicfile.Read(path)
	if err == nil && len(b) == 32 {
		return b, nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	b = make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return b, atomicfile.Write(path, b, 0o600)
}

func reviewWho(root, email string) (string, error) {
	key, err := letterKey(root)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strings.ToLower(strings.TrimSpace(email))))
	return hex.EncodeToString(m.Sum(nil)[:12]), nil
}

// links are where somebody says how it was, and asks not to be asked.
func (p *postman) links(kind string, a letters.About, now time.Time) (letters.Links, error) {
	if kind != letters.Thanks {
		return letters.Links{}, nil
	}
	who, err := reviewWho(p.root, a.Email)
	if err != nil {
		return letters.Links{}, err
	}
	day := a.Start
	if a.Order {
		day = a.Made
	}
	end, err := saidStore(p.root).Ask(a.ID, a.What, a.Of, who, day.In(p.from.Zone), now)
	if err != nil {
		return letters.Links{}, err
	}
	at := p.from.Base + public.SaidPath + end
	return letters.Links{Say: at, Stop: at + "?stop", Friend: p.passOn(now)}, nil
}

func (p *postman) stopped(email string) bool {
	who, err := reviewWho(p.root, email)
	return err != nil || saidStore(p.root).Stopped(who)
}

// -- what the owner does ----------------------------------------------------------

func mayAnswerReviews(root string, caller *Caller) error {
	if caller.aJob() {
		return errBlocked{errors.New("a review is answered by a person, and no job")}
	}
	if err := authorise(root, caller, auth.ActPublish, "/"); err != nil {
		return fmt.Errorf("an answer is on the site at once in the business's name, as publishing is: %w", err)
	}
	return nil
}

// answerReview keeps what the owner did about one: words answers it, and
// hidden, when it is not nil, keeps its own words off the page or puts them
// back.
func answerReview(root, id string, words, hidden *string, caller *Caller) error {
	if err := mayAnswerReviews(root, caller); err != nil {
		return err
	}
	all, err := saidStore(root).All()
	if err != nil {
		return err
	}
	id, err = fullReviewID(all, id)
	if err != nil {
		return err
	}
	detail := map[string]string{"review": id}
	if err := changeReviewAnswer(root, id, func(one *rated.Answer) error {
		if words != nil {
			one.Words, one.At = *words, time.Now().UTC()
			if strings.TrimSpace(*words) == "" {
				one.At = time.Time{}
			}
			detail["answered"] = strconv.FormatBool(!one.At.IsZero())
		}
		if hidden != nil {
			one.Hidden = *hidden
			detail["hidden"] = *hidden
		}
		return nil
	}); err != nil {
		return err
	}
	return recordE(root, caller.auditRecord("review.answered", "/reviews", audit.Success, detail))
}

// changeReviewAnswer changes what the owner did about one review, with nobody
// else at it. nil forgets it.
func changeReviewAnswer(root, id string, do func(*rated.Answer) error) error {
	unlock, err := atomicfile.Lock(reviewAnswersPath(root) + ".lock")
	if err != nil {
		return err
	}
	defer unlock()
	a, err := loadReviewAnswers(root)
	if err != nil {
		return err
	}
	if do != nil {
		a, err = a.With(id, do)
	} else if _, ok := a[id]; ok {
		a = maps.Clone(a)
		delete(a, id)
	} else {
		return nil
	}
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(reviewAnswersPath(root), append(b, '\n'), 0o600)
}

// forgetReviews takes reviews away for good, with what was answered: they are
// their writer's, who asked to be forgotten.
func forgetReviews(root string, ids []string, caller *Caller) (int, error) {
	n := 0
	for _, id := range ids {
		if err := saidStore(root).Forget(id); err != nil && !errors.Is(err, rated.ErrNoEntry) {
			return n, err
		}
		if err := changeReviewAnswer(root, id, nil); err != nil {
			return n, err
		}
		n++
		if err := recordE(root, caller.auditRecord("review.forgotten", "/reviews", audit.Success, map[string]string{"review": id})); err != nil {
			return n, err
		}
	}
	return n, nil
}

// dropAnswers takes away the owner's answers to what is no longer there: taken
// back, and its link let go since. Done where the owner's part runs, which
// alone may write them. An answer that is younger than a link's life cannot be
// to one of those, so a review that has yet to arrive from the site's part
// loses nothing.
func dropAnswers(root string, now time.Time) error {
	all, err := loadReviewAnswers(root)
	if err != nil || len(all) == 0 {
		return err
	}
	if there, err := os.ReadDir(saidStore(root).Dir); err != nil || len(there) == 0 {
		return nil // nothing to go by
	}
	for id, a := range all {
		if !a.At.IsZero() && now.Sub(a.At) > rated.Keep && saidStore(root).Gone(id) {
			err = errors.Join(err, changeReviewAnswer(root, id, nil))
		}
	}
	return err
}

// fullReviewID is the one review an id, or the start of one, names.
func fullReviewID(all []rated.Entry, id string) (string, error) {
	found := ""
	for _, e := range all {
		if len(id) >= 6 && strings.HasPrefix(e.ID, id) {
			if found != "" {
				return "", fmt.Errorf("more than one review starts with %s", id)
			}
			found = e.ID
		}
	}
	if found == "" {
		return "", errNotFound{fmt.Errorf("there is no review %q", id)}
	}
	return found, nil
}

func reviewsNow(root string) (admin.ReviewsNow, error) {
	var now admin.ReviewsNow
	all, err := saidStore(root).All()
	if err != nil {
		return now, err
	}
	now.Answers, err = loadReviewAnswers(root)
	now.All, now.Sum = all, rated.Sum(all, "")
	now.NoPlace = !layoutDraws("reviews")
	if s, lerr := loadLetters(root); lerr == nil {
		now.Asking = s.Sends(letters.Thanks)
	}
	if d, berr := loadBusiness(root); berr == nil && d != nil {
		now.Map = d.Map
	}
	return now, err
}

func reviewsHooks(root string, signedIn func(admin.Actor) *Caller) *admin.ReviewHooks {
	return &admin.ReviewHooks{
		Now: func() (admin.ReviewsNow, error) { return reviewsNow(root) },
		Answer: func(id string, words, hidden *string, by admin.Actor) error {
			return answerReview(root, id, words, hidden, signedIn(by))
		},
	}
}

const reviewsUsage = "usage: quilzo reviews list\n" +
	"       quilzo reviews answer ID TEXT\n" +
	"       quilzo reviews hide ID --because private | abuse | advert\n" +
	"       quilzo reviews unhide ID"

// cmdReviews is `quilzo reviews …`.
func cmdReviews(root string, args []string) error {
	if len(args) == 0 {
		args = []string{bareRuns["reviews"]}
	}
	caller := resolveCaller(root, flagToken)
	switch args[0] {
	case "list":
		if err := noArguments(args[1:]); err != nil {
			return err
		}
		now, err := reviewsNow(root)
		if err != nil {
			return err
		}
		if w.JSON(now) {
			return nil
		}
		if now.Sum.Count == 0 {
			w.Human("Nobody has said how it was yet.\n")
			if !now.Asking {
				w.Human("Customers are asked by the thank-you letter: quilzo letters on\n")
			}
			return nil
		}
		w.Human("%s out of 5, from %s\n", now.Sum.Average(), count(now.Sum.Count, "customer"))
		for _, e := range now.All {
			who := e.Said.Name
			if who == "" {
				who = "A customer"
			}
			w.Human("\n%s  %s  %s, %s, %s\n", e.ID[:8], rated.Stars(e.Said.Stars), printable(who), printable(e.What), e.Day.Format("2 January 2006"))
			for _, line := range strings.Split(e.Said.Words, "\n") {
				if line != "" {
					w.Human("  %s\n", printable(line))
				}
			}
			a := now.Answers[e.ID]
			if a.Hidden != "" {
				w.Human("  (the words are not shown: %s)\n", a.Hidden)
			}
			if a.Words != "" {
				w.Human("  You answered: %s\n", printable(strings.Join(strings.Fields(a.Words), " ")))
			}
		}
		return nil
	case "answer":
		if len(args) != 3 {
			return errMisused{errors.New(reviewsUsage)}
		}
		if err := answerReview(root, args[1], &args[2], nil, caller); err != nil {
			return err
		}
		w.Human("Your answer is on the site under it.\n")
		return nil
	case "hide":
		pos, flags := leadingArgs(args[1:], 1)
		fs := flag.NewFlagSet("reviews hide", flag.ContinueOnError)
		because := fs.String("because", "", "private, abuse or advert")
		if err := parseFlags(fs, flags, &pos, 1); err != nil {
			return err
		}
		if len(pos) != 1 || *because == "" {
			return errMisused{errors.New(reviewsUsage)}
		}
		if err := answerReview(root, pos[0], nil, because, caller); err != nil {
			return err
		}
		w.Human("Its words are off the page, which says why. Its stars are still counted.\n")
		return nil
	case "unhide":
		if len(args) != 2 {
			return errMisused{errors.New(reviewsUsage)}
		}
		none := ""
		if err := answerReview(root, args[1], nil, &none, caller); err != nil {
			return err
		}
		w.Human("Its words are on the page again.\n")
		return nil
	}
	return errMisused{fmt.Errorf("unknown reviews command %q\n%s", args[0], reviewsUsage)}
}
