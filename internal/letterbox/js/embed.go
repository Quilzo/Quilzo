// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package js holds the letterbox's program and the scripts of the pages that
// write to it.
package js

import (
	"embed"
	"strings"
)

// Version is the letterbox's own, raised with every change of what it
// answers. It only goes forward.
const Version = 2

// Its files. The program of a web app with forms and bookings is plain, and
// parts are beside it for one that has more online (parts.js).
var (
	//go:embed box.js sign.js times.js
	//go:embed parts.js people.js shelves.js judge.js doors.js text.js letters.js ask.js money.js bell.js later.js
	files embed.FS

	plain = []string{"box.js", "sign.js", "times.js"}
	parts = strings.Fields("parts.js people.js shelves.js judge.js doors.js text.js letters.js ask.js money.js bell.js later.js")
)

// Modules is the program that is put there: its modules by name, and the one
// that is run. whole is that the web app has more online than forms and
// bookings.
func Modules(whole bool) (run string, all map[string]string) {
	run, all = "box.js", map[string]string{}
	for _, name := range plain {
		all[name] = file(name)
	}
	if whole {
		run = "parts.js"
		for _, name := range parts {
			all[name] = file(name)
		}
	}
	return run, all
}

func file(name string) string {
	b, err := files.ReadFile(name)
	if err != nil {
		panic(err) // it is named above
	}
	return string(b)
}
