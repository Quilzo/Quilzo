// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/quilzo/quilzo/internal/atomicfile"
	"github.com/quilzo/quilzo/internal/connect"
	"github.com/quilzo/quilzo/internal/upkeep"
	"github.com/quilzo/quilzo/internal/vault"
)

// Keeping connected accounts working: their tokens used by many calls at
// once, renewed once when they are due, tried again when a service refuses
// one early, and renewed now and then when nobody uses them.

// connectionToken is the access token of a person's account at a provider,
// renewed when due, for a call to host. A token that was only due to be
// renewed (Meta's, a day after the last renewal) and could not be still
// works, and is used as it is: the renewal is tried again at the next use,
// rather than the call failing while the token is good.
//
// A token that is not due is read and used, with nothing locked and nothing
// written. Every call used to take the one lock over every account and
// write the file again, and to hold the lock while a provider was asked for
// a new token: one slow provider kept every agent's call to every other
// service waiting.
func connectionToken(ctx context.Context, root, provider, person, host string) (string, error) {
	return useConnection(ctx, root, provider, person, host, "")
}

// connectionTokenAgain is another token in place of one a service refused:
// renewed whatever its date says. The account's own when it has been
// renewed since, so several calls refused at once renew it once.
func connectionTokenAgain(ctx context.Context, root, provider, person, host, refused string) (string, error) {
	return useConnection(ctx, root, provider, person, host, refused)
}

func useConnection(ctx context.Context, root, provider, person, host, refused string) (string, error) {
	set, err := loadConnectProviders(root)
	if err != nil {
		return "", err
	}
	p, ok := set.get(provider)
	if !ok {
		return "", fmt.Errorf("%s is not a provider here", provider)
	}
	if !p.Allows(host) {
		return "", fmt.Errorf("a %s token goes to %s, not to %s", p.Title, strings.Join(p.Hosts, ", "), host)
	}
	if person == "" {
		return "", errors.New("this acts for nobody, and a connected account is somebody's")
	}
	key := accountKey(provider, person)
	a, tok, err := readAccount(root, key)
	if errors.Is(err, errNotConnected) {
		return "", fmt.Errorf("%s has not connected an account at %s: Connections in the admin, or quilzo connect start %s",
			person, p.Title, p.Name)
	}
	if err != nil {
		return "", fmt.Errorf("%s's account at %s cannot be opened here (%w): connect it again", person, p.Title, err)
	}
	now := time.Now()
	if !tok.Due(now) && (refused == "" || tok.Access != refused) && a.Ends == tok.Ends() && a.Trouble == "" {
		return tok.Access, nil
	}
	tok, err = renewAccount(ctx, root, p, key, func(t connect.Token) bool {
		return t.Due(time.Now()) || refused != "" && t.Access == refused
	})
	if err != nil {
		return "", fmt.Errorf("%s's account at %s could not be refreshed (%w): connect it again", person, p.Title, err)
	}
	if refused != "" && tok.Access == refused {
		return "", fmt.Errorf("%s no longer takes %s's account: connect it again", p.Title, person)
	}
	return tok.Access, nil
}

var errNotConnected = errors.New("no account is connected")

// readAccount is one account as it is kept, with its tokens.
func readAccount(root, key string) (account, connect.Token, error) {
	f, err := loadAccounts(root)
	if err != nil {
		return account{}, connect.Token{}, err
	}
	a, ok := f.Accounts[key]
	if !ok {
		return account{}, connect.Token{}, errNotConnected
	}
	kr, err := credentialReader(root)
	if err != nil {
		return a, connect.Token{}, err
	}
	if kr == nil {
		return a, connect.Token{}, errors.New("the key it is sealed with is not here")
	}
	tok, err := openToken(kr, key, a.Sealed)
	return a, tok, err
}

// renewLockPath is what holds one account while it is renewed: among the
// connections in progress, which no backup takes either.
func renewLockPath(root, key string) string {
	return filepath.Join(connectPendingDir(root), "renew-"+strings.ReplaceAll(key, "/", "-")+".lock")
}

// renewAccount renews one account when want still says so once it is held,
// and returns the tokens to use.
//
// Held by itself, and the accounts not at all, while its provider is asked:
// the other accounts are used and renewed meanwhile. And kept only over
// what it was renewed from, so an account connected again or disconnected
// while the provider was answering stays as its person left it.
func renewAccount(ctx context.Context, root string, p connect.Provider, key string, want func(connect.Token) bool) (connect.Token, error) {
	if err := os.MkdirAll(connectPendingDir(root), 0o700); err != nil {
		return connect.Token{}, err
	}
	unlock, err := atomicfile.Lock(renewLockPath(root, key))
	if err != nil {
		return connect.Token{}, err
	}
	defer unlock()
	was, tok, err := readAccount(root, key)
	if err != nil {
		return tok, err
	}
	fresh, failed := tok, error(nil)
	if want(tok) {
		secret, err := clientSecret(root, p)
		// A renewal that cannot be asked for, the client secret being
		// unreadable here (a process started without the variable that
		// carries it), is one that failed: the call failed a day after
		// connecting, with a token that worked for weeks more.
		if err == nil {
			var got connect.Token
			if got, err = connect.Refresh(ctx, connectPoster, connectGetter, p, secret, tok, time.Now()); err == nil {
				// A refresh token kept as it was ends when it did: the
				// answer that kept it says nothing new of that. (LinkedIn's
				// dialect keeps its own year from the first issue, which
				// using it does not renew.)
				if got.Refresh == tok.Refresh && got.RefreshExpiry.IsZero() {
					got.RefreshExpiry = tok.RefreshExpiry
				}
				fresh = got
			}
		}
		// One that failed with a token that still works, and was only due,
		// is tried again at the next use.
		if err != nil && (tok.Lapsing(time.Now()) || !tok.Due(time.Now())) {
			failed = err
		}
	}
	err = changeAccounts(root, func(f *accounts, kr *vault.Keyring) error {
		a, ok := f.Accounts[key]
		if !ok || !bytes.Equal(a.Sealed, was.Sealed) {
			return errAccountMoved
		}
		if fresh != tok {
			sealed, err := sealToken(kr, key, fresh)
			if err != nil {
				return err
			}
			a.Sealed, a.Refreshed = sealed, time.Now().UTC()
		}
		// Kept only when it was a no, which its person has to put right. A
		// provider that is down is asked again, and is nobody's to mend.
		a.Trouble, a.Ends = "", fresh.Ends()
		var no *connect.Refused
		if errors.As(failed, &no) {
			a.Trouble = clip(no.Error(), 300)
		}
		f.Accounts[key] = a
		return nil
	})
	switch {
	case errors.Is(err, errAccountMoved):
		// Connected again, or disconnected, while this was asked.
		_, now, err := readAccount(root, key)
		return now, err
	case err != nil:
		return fresh, err
	}
	return fresh, failed
}

var errAccountMoved = errors.New("the account changed while it was renewed")

// idleRenewal is how long an account goes unused before it is renewed all
// the same. A refresh token nobody uses lapses at many services after a
// month or a few, and the first anybody heard of it was a job that failed.
const idleRenewal = 7 * 24 * time.Hour

// connectionsJob renews the accounts nobody has used for a week, and the
// ones whose refresh token is about to end, so a connection keeps working
// and one that has stopped is said to have before something needs it. It
// clears up connections somebody began and did not finish.
func connectionsJob(root string) upkeep.Job {
	return upkeep.Job{Name: "connections", Do: func(now time.Time) (int, error) {
		sweepPending(root, now)
		set, err := loadConnectProviders(root)
		if err != nil {
			return 0, err
		}
		f, err := loadAccounts(root)
		if err != nil {
			return 0, err
		}
		n := 0
		var failed error
		for key, a := range f.Accounts {
			p, ok := set.get(a.Provider)
			if !ok || !a.idle(now) {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			_, err := renewAccount(ctx, root, p, key, func(t connect.Token) bool {
				return t.Refresh != "" || t.Due(now)
			})
			cancel()
			if err != nil {
				failed = fmt.Errorf("%s: %w", p.Title, err)
				continue
			}
			n++
		}
		return n, failed
	}}
}

// idle reports whether an account is due for a renewal nobody's use of it
// has made. One in trouble is not: it was tried, and waits for its person.
func (a account) idle(now time.Time) bool {
	last := a.Connected
	if a.Refreshed.After(last) {
		last = a.Refreshed
	}
	if !a.Renews || a.Trouble != "" || now.Sub(last) < 24*time.Hour {
		return false
	}
	return now.Sub(last) >= idleRenewal || a.LapsesSoon(now)
}

// sweepPending removes connections somebody began and never came back from:
// each holds a verifier nothing will ask for again.
func sweepPending(root string, now time.Time) {
	files, _ := filepath.Glob(filepath.Join(connectPendingDir(root), "*.json"))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && now.Sub(fi.ModTime()) > 2*connect.MaxPending {
			_ = os.Remove(f)
		}
	}
}
