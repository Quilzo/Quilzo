// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package media

import "github.com/quilzo/quilzo/internal/lazyre"

// reLang matches a BCP 47 tag conservatively.
//
// This value becomes an attribute a browser reads to decide what to offer in
// a language menu, so it is matched rather than trusted — and the subset here
// covers every tag a caption file realistically carries.
var reLang = lazyre.New(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8}){0,2}$`)

// ValidTrackLang reports whether a track may say it is in this language.
func ValidTrackLang(tag string) bool { return reLang.MatchString(tag) }

// WithTrack is a video's tracks with next among them.
//
// Replaced rather than added twice. Attaching the same file again is
// somebody correcting its label or its language, and two tracks pointing
// at one file would put the same language in the menu twice.
func (f File) WithTrack(next Track) []Track {
	kept := make([]Track, 0, len(f.Tracks)+1)
	for _, t := range f.Tracks {
		if t.ID == next.ID {
			continue
		}
		if next.Default {
			// One default, or a browser picks for itself and the answer
			// depends on which it read first.
			t.Default = false
		}
		kept = append(kept, t)
	}
	return append(kept, next)
}
