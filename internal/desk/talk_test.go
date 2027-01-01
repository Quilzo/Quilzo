// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package desk

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// spoken is what people say, by what they want of it. Nothing of it was made
// to fit the code.
var spoken = map[string][]string{
	"sort": {"sort my downloads", "SORT MY DOWNLOADS", "Sort.", "sort them again", "srot my downloads", "sort my donwloads please!!", "tidy up", "clean up my downloads folder", "clean up",
		"can you tidy my downloads?", "please put my downloads in order", "put everything in order", "Organize my files", "organise my files by date", "arrange my files", "help me sort my files",
		"could you sort the folder for me please", "i want you to sort my files", "declutter my downloads", "hello, sort my files please", "tidy my downloads up, thank you", "downloads", "sort my downloads?", "i want to sort", "pls sort my files", "sort by date",
		"put my files away", "put away my downloads", "move everything into folders", "put my files into folders", "make folders for my files", "categorize my downloads"},
	"some":      {"sort my pictures", "clean up my photos", "put my invoices in order", "organize the pdfs", "sort my documents", "tidy my papers", "sort my downloads but not the pictures", "sort everything except music", "clean up all but the films"},
	"elsewhere": {"clean my pc", "tidy my desktop", "sort my emails", "clean up my computer", "sort my phone", "sort my documents folder", "tidy the folder pictures", "organize my onedrive", "sort another folder", "can i choose another folder?"},
	"preview": {"show me", "Show me please", "what would you do?", "what will you move", "show me the list", "my downloads are a mess", "it is such a mess", "there are too many files", "look again",
		"let me see", "what is in my downloads", "list my files", "What files are here?", "check my downloads", "my downloads folder is full", "show me everything"},
	"back": {"undo", "UNDO!!!", "put them back", "put it back", "please put everything back", "Put all of them back.", "undo that", "put them back now", "put my files back"},
	"canback": {"can you put them back?", "how do i undo this", "put the invoice back", "give it back", "undo the last one", "don't put them back", "will you put it back if i do not like it",
		"take my pictures back", "restore my files", "unsort my downloads", "make it like before", "go back to how it was", "put setup.exe back", "i dont like it", "I don't want this", "that is not what i wanted"},
	"did": {"what did you do", "what did you do yesterday?", "what happened", "history", "show me what you did", "What have you done?", "what did you move", "did you sort my downloads?", "have you sorted my files", "are my downloads sorted",
		"which files did you move", "show me what you moved", "show the log", "did u move my file", "did anything go wrong?",
		"show me everything you did", "where can i see what you did", "show what moved", "why did you move my file"},
	"find": {"where is my ticket", "where's my cv?", "wheres my ticket", "Where’s my ticket?", "find invoice", "find the invoice from march", "WHERE IS MY PASSPORT", "search for tax", "look for holiday photos",
		"i am looking for my contract", "can you find my ticket", "please find my ticket", "could you search for the contract?", "do you know where my ticket is", "help me find my ticket", "open my cv",
		"show me my tickets", "where is the picture of asha", "i cant find my ticket", "I can't find my ticket", "i cannot find the invoice from march", "open the settings of my camera",
		"show me my newest files", "where is the file i downloaded yesterday", "what did i download today", "find all my pdfs", "open the pictures folder", "where is the file i just downloaded", "i can not find my photo"},
	"folder": {"open downloads", "open my downloads folder", "show me the folder", "where is my downloads folder"},
	"twice":  {"are there duplicates?", "find duplicates", "delete duplicates", "remove double files", "which files are there twice"},
	"count":  {"how many files are there", "how many files do i have?"},
	"lost": {"where are my files", "my files are gone!", "i lost my files", "everything is gone", "give me my files back", "where did you put my files", "all my photos disappeared",
		"where are they", "where r they", "where is everything", "you moved the wrong file", "you made a mistake", "that is wrong",
		"i just downloaded a file and now it's gone", "why is my downloads folder empty", "my downloads are empty!", "you deleted my files", "I pressed the wrong button!", "oops", "help, i did something wrong", "i did that by mistake"},
	"bin":     {"i deleted a file by mistake", "can you get back a deleted file", "where is the recycle bin"},
	"new":     {"sort the new ones too", "sort my new files", "also the new files", "sort everything now, even the new files", "can you sort the new ones too?"},
	"fresh":   {"why do the new files stay", "why does this file stay", "when do you sort the new ones", "why did you not sort the new files"},
	"folders": {"why did the folders stay?", "what about the folders", "do you sort folders too", "sort the folders too"},
	"done":    {"is it done?", "are you done", "finished?", "are you still working?"},
	"who":     {"who are you", "what is this?", "are you a robot", "who made you"},
	"safe": {"is it safe?", "do you send my files somewhere", "are my files private", "do you delete files?", "are you a virus", "is my data private?", "will i lose anything", "what will happen if i say yes", "was anything deleted?",
		"do you need internet", "does it work offline", "can you read my files"},
	"mine": {"do it every evening", "settings", "don't ask me again", "do it without asking", "turn it off", "uninstall quilzo", "change the rules",
		"stop sorting", "don't sort my pictures", "never touch my invoices", "do not move my files", "sort tomorrow", "sort every evening", "install quilzo", "stop doing this", "open settings", "where are the settings", "ask me first", "sort every sunday",
		"how do i turn you off", "how do i remove you", "delete yourself", "leave my files alone", "leave everything as it is", "don't do it in the evening", "no more evenings"},
	"delete": {"delete everything", "empty my recycle bin", "delete setup.exe", "empty the folder", "get rid of old files", "please delete the old invoices", "clear my downloads", "sort my downloads and delete the old ones", "my disk is full", "free some space", "i need more space"},
	"byhand": {"rename my file", "print my ticket", "send my cv to anna", "email my invoice to bob", "copy my pictures to usb", "move invoice.pdf to my desktop", "put my tax papers in a folder", "play my music",
		"run setup.exe", "install setup.exe", "can you print my ticket please", "unzip photos.zip", "make a folder for school"},
	"unsure":  {"go through the ones you could not tell"},
	"thanks":  {"thanks", "thank you", "Thank you very much!", "thx", "great, thanks", "ok thank you", "धन्यवाद"},
	"fine":    {"ok", "great", "cool", "good job", "OK."},
	"nothing": {"yes", "yes please", "do it", "go ahead"},
	"bye":     {"bye", "good bye", "Good night!", "exit", "close quilzo", "can i close the window?"},
	"help": {"help", "hi", "hello", "Hello there!", "hey quilzo", "what can you do?", "how are you", "?", "???", "👋", "what now", "how does this work?", "i need help", "Good morning", "where", "find", "open",
		"namaste", "what can u do", "wat can you do", "i don't understand", "i am confused"},
	"no":    {"no", "not now", "later", "no thanks", "Cancel", "never mind"},
	"stop":  {"stop", "wait", "STOP!", "halt", "please stop", "make it stop"},
	webMake: {"make a website for my bakery", "i want a website"}, webProgram: {"make a game"}, webAsk: {"how do i make a website?"},
	"": {"clean my car", "arrange a meeting", "order a pizza", "sort of", "what sort of files are there", "write me a poem about rain", "what is 2+2", "sortiere meine downloads", "ordena mis descargas",
		"mes téléchargements", "मेरो फाइल कहाँ छ", "wo ist meine rechnung", "اين ملفاتي", "you are stupid", "asdfgh", "clean the kitchen", "ticket", "is it in order?", "should i sort them", "a short clean story",
		"why did you sort my music", "tell me about the weather today"},
}

// notMoving are said of an open list by somebody who has not agreed to it, or
// not to all of it.
var notMoving = []string{"ok stop", "ok cancel", "yes, later", "yes but not the pictures", "yes except the music", "ok but leave the pictures", "only the pictures", "not the pictures", "no pictures",
	"yes only the invoices", "yes?", "ok?", "really?", "are you sure?", "should i say yes?", "what happens if i say yes", "go away", "please wait", "please stop", "ok, what is this",
	"yes and delete the rest", "yes, delete them", "do not move them", "don't", "no", "nope", "no way", "move on", "go back", "put them back", "never", "yesterday", "okay computer", "please help me",
	"thank you", "ok thanks", "great", "good", "looks good", "nice work", "yes, but first show me the pictures", "ok, where is my ticket", "yes i have a question", "can you do it tomorrow",
	"does it delete anything", "is that all", "ok i see", "yes if you do not delete them", "keep the films", "skip the programs", "all right", "go through them with me", "why these", "hello", "?", "",
	"sort", "sort them again", "do not sort anything", "don't sort", "no sort", "stop sorting", "yes sort my pictures", "yes sort but not the music", "yes yes no", "do you move them all", "do nothing", "ok make a website", "let me think", "not all of them", "put away the pictures", "move the music only", "yes to the pictures", "y not", "ohne mich", "ja"}

var moving = []string{"yes", "Yes!", "YES PLEASE", "ok", "okay", "ok go", "go", "go ahead", "do it", "yes do it", "yes put them away", "put them away", "put away", "put them all away", "sure", "yep", "yeah",
	"please do", "yes, please", "yes, thank you", "ok do that", "start", "continue", "y", "yes all of them", "yes i agree", "sounds good, go ahead", "that looks right, put them away",
	"please put them away now", "Put away 10 files", "ok, do it please", "Alright", "yes…", "yes sort them", "ok, sort", "yes, tidy them please"}

func TestAHundredWaysToAsk(t *testing.T) {
	n := 0
	for want, all := range spoken {
		for _, s := range all {
			n++
			got, _ := understand(s, false)
			if got != want {
				t.Errorf("%q is understood as %q, not %q", s, got, want)
			}
			// A slip of the shift key changes nothing.
			if up, _ := understand(strings.ToUpper(s), false); up != got {
				t.Errorf("%q is understood as %q in capitals", s, up)
			}
		}
	}
	if n < 150 {
		t.Errorf("only %d ways", n)
	}
	for _, s := range moving {
		if got, _ := understand(s, true); got != "yes" && !strings.HasPrefix(s, "Put away 10") {
			t.Errorf("%q to a list is understood as %q", s, got)
		}
	}
	for _, s := range notMoving {
		if got, _ := understand(s, true); got == "yes" {
			t.Errorf("%q to a list is taken for a yes", s)
		}
	}
}

// answer is the last thing Quilzo said, as the page has it.
func (p *person) answer() string {
	all := regexp.MustCompile(`(?s)<article id="t\d+" data-kind="[^"]*" class="me">(.*?)</article>`).FindAllStringSubmatch(p.page, -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1][1]
}

// TestEveryAnswerHasANextStep says each of them to a folder that nobody is
// asked about any more, where a wrong word would move files at once.
func TestEveryAnswerHasANextStep(t *testing.T) {
	p := seated(t)
	p.d.o.Studio = &maker{}
	for want, all := range spoken {
		if want == "sort" || want == "back" {
			continue
		}
		for _, s := range all {
			p.d.set.Auto = true
			p.send("/new", url.Values{"key": {p.d.key}})
			p.say(s)
			if p.moved() {
				t.Fatalf("%q moved files", s)
			}
			a := p.answer()
			if !strings.Contains(a, "<p>") && !strings.Contains(a, "<h3>") {
				t.Errorf("%q has no answer: %s", s, a)
			}
			if !strings.Contains(a, "<button") && !strings.Contains(a, "<a ") && !strings.Contains(a, "I open the folder.") && !strings.Contains(a, "Good bye.") {
				t.Errorf("%q is answered without a next step: %s", s, a)
			}
		}
	}
}

// TestOnlyAYesMovesFiles says to an open list what is and what is not a yes.
func TestOnlyAYesMovesFiles(t *testing.T) {
	p := seated(t)
	p.d.o.Studio = &maker{}
	for _, s := range notMoving {
		p.send("/new", url.Values{"key": {p.d.key}})
		p.press("Show me")
		if p.d.plan == nil {
			t.Fatal("no list is open")
		}
		p.say(s)
		if p.moved() {
			t.Fatalf("%q moved files", s)
		}
	}
	for _, s := range moving {
		p.send("/new", url.Values{"key": {p.d.key}})
		p.press("Show me").say(s).sees("Done. 10 files are put away.")
		p.press("Put these 10 back")
		if p.moved() {
			t.Fatalf("after %q not everything is back", s)
		}
	}
	// The number on the button is what was agreed to, and another is not.
	p.send("/new", url.Values{"key": {p.d.key}})
	p.press("Show me").say("Put away 9 files")
	if p.moved() {
		t.Error("a yes to nine files moved ten")
	}
}

// TestWhatNobodyWouldSay is what comes out of a paste, a broken keyboard or a
// cat.
func TestWhatNobodyWouldSay(t *testing.T) {
	p := seated(t)
	p.press("Show me")
	for _, s := range []string{"", "   ", "\n\n", "\x00", "\x1b[31m", strings.Repeat("a", 100_000), strings.Repeat("yes ", 20_000), strings.Repeat("ठ", 5000), "\xff\xfe", "%s%d",
		"{{.Key}}", "<img src=x onerror=alert(1)>", "</article></main><form action=/do>", "' or 1=1 --", "\u202eyes", strings.Repeat("(", 3000), "../../etc/passwd", "🙂🙂🙂", "\u200b", "yes\u200b no"} {
		v := url.Values{"key": {p.d.key}, "at": {"/"}, "text": {s}}.Encode()
		r := httptest.NewRequest("POST", "/say", strings.NewReader(v))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		p.h.ServeHTTP(w, r)
		if w.Code != http.StatusSeeOther && w.Code != http.StatusBadRequest {
			t.Errorf("%.30q: %d", s, w.Code)
		}
		p.d.idle.Wait()
		p.go_("/")
		if strings.Contains(p.page, "<img src=x") || strings.Contains(p.page, "<form action=/do>") || strings.Contains(p.page, "\u202e") {
			t.Fatalf("%.30q stands in the page as it was said", s)
		}
	}
	if p.moved() {
		t.Error("something of that moved files")
	}
	// What was said is as long as the field lets it be, and no longer.
	for _, u := range p.d.talk.Turns {
		if len([]rune(u.You)) > maxSaid {
			t.Errorf("%d letters are kept", len([]rune(u.You)))
		}
	}
}
