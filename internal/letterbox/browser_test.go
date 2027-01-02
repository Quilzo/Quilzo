// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package letterbox_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/letterbox"
)

// job is one thing for js/test/both.mjs to lock or to open, and done what came
// of it.
type job struct {
	Pub    []byte    `json:"pub,omitempty"`
	Secret string    `json:"secret,omitempty"`
	App    string    `json:"app"`
	Key    uint32    `json:"key"`
	About  [5]string `json:"about"`
	Letter string    `json:"letter"`
	Sealed []byte    `json:"sealed,omitempty"`
}

type done struct {
	Sealed []byte
	Letter string
	Shut   bool
}

// browser has the page's own script lock, and a second program open, in Node.
func browser(t *testing.T, jobs []job) []done {
	t.Helper()
	in, err := json.Marshal(jobs)
	if err != nil {
		t.Fatal(err)
	}
	run := exec.CommandContext(t.Context(), os.Getenv("QZ_NODE"), "js/test/both.mjs")
	run.Stdin, run.Stderr = bytes.NewReader(in), os.Stderr
	out, err := run.Output()
	if err != nil {
		t.Fatal(err)
	}
	var all []done
	if err := json.Unmarshal(out, &all); err != nil || len(all) != len(jobs) {
		t.Fatalf("%d answers to %d: %v", len(all), len(jobs), err)
	}
	return all
}

// lines is what a letter is tied to, as the page writes it.
func lines(a letterbox.About) [5]string {
	switch a.Kind {
	case letterbox.KindForm:
		return [5]string{a.Kind, a.Name, a.Ver, a.ID, ""}
	case letterbox.KindBook:
		return [5]string{a.Kind, a.Name, fmt.Sprint(a.Start), a.ID, a.Code}
	}
	return [5]string{a.Kind, a.Name, fmt.Sprint(a.Start), a.ID, ""}
}

// The vectors of testdata/letters.json are two letters that never change. Here
// each half locks letters of every length and kind with keys made just now, and
// the other opens them, and neither opens one of which anything was changed.
func TestWhatOneHalfLocksTheOtherOpens(t *testing.T) {
	if os.Getenv("QZ_NODE") == "" {
		t.Skip("QZ_NODE does not say where Node is, so the browser's half was not asked")
	}
	k, err := letterbox.NewKeys(app)
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := k.Renew(time.Now(), false); err != nil {
			t.Fatal(err)
		}
	}
	// The highest number there is.
	k.Letters[3].N = 1<<32 - 1
	secret := hex.EncodeToString(k.Letters[3].Private)
	n, pub, err := k.Public()
	if err != nil {
		t.Fatal(err)
	}

	const code = "a-code_of-a-visitor"
	var (
		abouts  []letterbox.About
		letters []string
	)
	add := func(text string) {
		id := fmt.Sprintf("%032x", len(letters))
		a := letterbox.About{Kind: letterbox.KindForm, Name: "contact", Ver: version, ID: id}
		switch len(letters) % 3 {
		case 1:
			a = letterbox.About{Kind: letterbox.KindBook, Name: "cut", Start: 1798859700, ID: id, Code: letterbox.CodeHash(code)}
			b, err := json.Marshal(map[string]string{"code": code, "note": text[:min(len(text), 65000)]})
			if err != nil {
				t.Fatal(err)
			}
			text = string(b)
		case 2:
			a = letterbox.About{Kind: letterbox.KindOwn, Name: "", Start: 1798859700, ID: id}
		}
		abouts, letters = append(abouts, a), append(letters, text)
	}
	for _, size := range []int{0, 1, 700, 1020, 1021, 2044, 2045, 4092, 4093, 8188, 8189, 16380, 16381, 32764, 32765, 65532} {
		for range 3 {
			add(strings.Repeat("x", size))
		}
	}
	for _, text := range []string{"माया 😀 ü", "<b>=1+1</b>\n\t\x00", "\u2028\u2029\uffff", "{}"} {
		add(text)
	}

	// The page locks, and this opens.
	var jobs []job
	for i, a := range abouts {
		jobs = append(jobs, job{Pub: pub, App: app, Key: n, About: lines(a), Letter: letters[i]})
	}
	wrong := 0
	shut := func(what string, a letterbox.About, with *letterbox.Keys, sealed []byte) {
		t.Helper()
		if wrong++; len(sealed) == 0 {
			t.Fatal("there is nothing to open")
		}
		if plain, err := letterbox.Open(with, a, sealed); !errors.Is(err, letterbox.ErrLocked) {
			t.Errorf("it opens with %s: %.60q, %v", what, plain, err)
		}
	}
	for i, got := range browser(t, jobs) {
		a := abouts[i]
		if plain, err := letterbox.Open(k, a, got.Sealed); err != nil || string(plain) != letters[i] {
			t.Errorf("a %s of %d bytes opens as %.60q: %v", a.Kind, len(letters[i]), plain, err)
			continue
		}
		for what, change := range map[string]func(*letterbox.About){
			"another name": func(a *letterbox.About) { a.Name += "x" }, "another id": func(a *letterbox.About) { a.ID = strings.Repeat("f", 32) },
			"another version": func(a *letterbox.About) { a.Ver = strings.Repeat("0", 16) }, "another time": func(a *letterbox.About) { a.Start++ },
			"another code": func(a *letterbox.About) { a.Code = letterbox.CodeHash("x") },
			"another kind": func(a *letterbox.About) {
				a.Kind = map[string]string{letterbox.KindForm: letterbox.KindOwn, letterbox.KindBook: letterbox.KindOwn, letterbox.KindOwn: letterbox.KindBook}[a.Kind]
			},
		} {
			// A form has no time and no code, and the others have no version.
			b := a
			if change(&b); lines(b) != lines(a) {
				shut(what, b, k, got.Sealed)
			}
		}
		for _, at := range []int{0, 4, 5, 20, 69, 70, len(got.Sealed) - 17, len(got.Sealed) - 1} {
			b := bytes.Clone(got.Sealed)
			b[at] ^= 1
			shut(fmt.Sprintf("byte %d changed", at), a, k, b)
		}
		other := *k
		other.App = strings.Repeat("0", 24)
		shut("another web app", a, &other, got.Sealed)
		shut("its end cut off", a, k, got.Sealed[:len(got.Sealed)-1])
	}

	// And this locks, and the second program opens.
	jobs = nil
	for i, a := range abouts {
		sealed, err := letterbox.Seal(k, a, []byte(letters[i]))
		if err != nil {
			t.Fatal(err)
		}
		as := job{Secret: secret, App: app, About: lines(a), Sealed: sealed}
		jobs = append(jobs, as)
		for at := range as.About {
			b := as
			b.About[at] += "x"
			jobs = append(jobs, b)
		}
		b := as
		b.App = "x" + b.App
		c := as
		c.Sealed = bytes.Clone(sealed)
		c.Sealed[3] ^= 1 // the number of the key
		jobs = append(jobs, b, c)
	}
	each := len(jobs) / len(abouts)
	for i, got := range browser(t, jobs) {
		if want := letters[i/each]; i%each == 0 {
			if got.Shut || got.Letter != want {
				t.Errorf("a %s of %d bytes opens there as %.60q, %v", abouts[i/each].Kind, len(want), got.Letter, got.Shut)
			}
		} else if wrong++; !got.Shut {
			t.Errorf("the second program opens a letter of which something was changed: %d", i%each)
		}
	}
	t.Logf("%d letters each way, and %d that were changed", len(letters), wrong)

	// What is too long is locked by neither.
	long := strings.Repeat("x", 65533)
	if got := browser(t, []job{{Pub: pub, App: app, Key: n, About: lines(abouts[0]), Letter: long}}); got[0].Sealed != nil {
		t.Error("the page locks what is too long")
	}
	if _, err := letterbox.Seal(k, abouts[0], []byte(long)); err == nil {
		t.Error("this locks what is too long")
	}
}
