// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package a11y

// Said is a finding as somebody who runs a website is told it: what is wrong,
// who is shut out by it and what to do. The rule and its criterion are for
// whoever looks them up.
type Said struct {
	Title, Why string
}

// Plain is a finding in plain words.
//
// The Review screen said "video-has-no-captions (WCAG 1.2.2)" and "an image
// has no alt attribute" to a baker, who learnt that something was wrong and
// not what.
func (f Finding) Plain() Said {
	if s, ok := plain[f.Rule]; ok {
		return s
	}
	return Said{Title: f.Rule, Why: f.Detail}
}

// OfTheLook reports whether the cause is the site's design and not what is
// on the page.
func (f Finding) OfTheLook() bool {
	switch f.Rule {
	case "theme-contrast", "theme-unreadable", "backdrop-contrast", "layout-not-found", "no-page-language":
		return true
	}
	return false
}

// OfMedia reports whether it is mended on the file in the media library, for
// every page that shows it.
func (f Finding) OfMedia() bool {
	return f.Rule == "video-has-no-captions"
}

// plain has every rule there is; TestEveryRuleIsSaidPlainly looks.
var plain = map[string]Said{
	"image-missing-alt": {"A picture has no description",
		"Somebody who cannot see it is not told that it is there. Write one sentence that says what it shows, or leave the description empty if it is only decoration."},
	"image-alt-is-the-sample": {"A picture still has the example description",
		"Somebody who cannot see it hears the example. Say what is in the picture, or leave it empty if it is only decoration."},
	"image-alt-is-not-a-description": {"A picture's description says nothing",
		"Somebody who cannot see it hears a file name or a word that could be about any picture. Say what this one shows, in one sentence."},
	"multiple-h1": {"The page has more than one main heading",
		"Somebody who listens to a page goes to its main heading first, and cannot tell which this is. Keep one, and make the others headings of a part."},
	"heading-level-skipped": {"A heading skips a step",
		"Somebody who listens goes from heading to heading, and looks for one that is missing. Write a heading over that part too, or make this one the size that comes next after the one above it."},
	"no-h1": {"The page has no main heading",
		"Somebody who listens goes to the main heading first, to hear where they are. Give the page an opening, or a title."},
	"image-link-has-no-name": {"A picture you can press does not say where it goes",
		"Somebody who cannot see it hears only “link”. Write where it goes as the picture's description."},
	"link-has-no-text": {"A link has no words",
		"Somebody who cannot see it hears only “link”. Write where it goes."},
	"link-text-is-not-descriptive": {"A link does not say where it goes",
		"Many people hear only the links of a page, one after another, and this one says the same as any other. Write where it goes, such as “Our prices”."},
	"new-tab-not-announced": {"A link opens a new tab and does not say so",
		"Somebody who cannot see the new tab finds that going back does nothing. Add “(opens in a new tab)” to its words."},
	"no-page-language": {"The page does not say what language it is in",
		"A screen reader has to guess how to say every word. The layout of the page has to name its language."},
	"empty-title": {"The page's title is empty",
		"It is the first thing somebody hears, and what the tab and a search show. Write one."},
	"no-title": {"The page has no title",
		"It is the first thing somebody hears, and what the tab and a search show. Write one."},
	"input-has-no-label": {"A box to fill in does not say what it is for",
		"Somebody who cannot see it hears only “edit”. Give it a label."},
	"label-has-no-words": {"The label of a box is empty",
		"Somebody who cannot see it hears only “edit”. Write what the box is for."},
	"button-has-no-name": {"A button has no words",
		"Somebody who cannot see it hears only “button”. Write what it does."},
	"id-used-twice": {"Two parts of the page have the same id",
		"Pressing the words beside one box goes to another, and somebody who listens hears no name for the second. Give each its own id in the HTML you wrote."},
	"positive-tabindex": {"The tab key goes through the page out of order",
		"Somebody who uses the keyboard jumps about. Take the tabindex out of the HTML you wrote."},
	"table-has-no-headers": {"A table has no headings",
		"Somebody who listens hears the cells and not what they are about. Give the columns headings."},
	"table-heading-is-empty": {"A heading of a table is empty",
		"Somebody who listens hears the cells under it and not what they are about. Write what the column holds."},
	"backdrop-has-sound": {"A moving background has sound nobody can hear",
		"It plays with the sound off, so whatever is said in it is lost to everybody. Choose a recording with no sound, or show this one in a video part, with captions."},
	"backdrop-cannot-be-stopped": {"A moving background cannot be stopped",
		"Movement makes some people ill, and others cannot read beside it. The layout has to have the button that stops it."},
	"silent-video-has-no-alternative": {"A video does not say what it shows",
		"It has no sound, so somebody who cannot see it learns nothing from it. Write one sentence about it, as its description or under it."},
	"video-has-no-captions": {"A video has no captions",
		"Somebody who cannot hear it misses what is said. Add a captions file to the video, and it has them on every page."},
	"media-autoplays": {"Something plays sound by itself",
		"It talks over the voice that reads the page to somebody who cannot see it, and is hard to stop. Let people start it themselves."},
	"frame-has-no-title": {"A page shown inside this one has no name",
		"Somebody who cannot see it hears only “frame”. Give it a title that says what is in it."},
	"theme-contrast": {"Some of the colours are too close to read",
		"Somebody who sees poorly, or stands in the sun, cannot read the words. Choose colours further apart."},
	"backdrop-contrast": {"The words on a picture are hard to read",
		"Somebody who sees poorly cannot make them out on the picture behind. Choose a darker or lighter veil, or take the picture out."},
	"theme-unreadable": {"The colours could not be checked",
		"The file with the site's design cannot be read. Open Design and save it again."},
	"layout-not-found": {"The page asks for a layout this site does not have",
		"Nobody would see anything on it. Choose one of the layouts there are."},
}
