// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package phrase

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/quilzo/quilzo/internal/lazyre"
)

// The dates, days and hours this program writes in English: "Friday 1
// January", "3 May 2026", "Monday to Friday", "09:00 to 17:30".

const (
	aDay   = `(?:Monday|Tuesday|Wednesday|Thursday|Friday|Saturday|Sunday)`
	aMonth = `(?:January|February|March|April|May|June|July|August|September|October|November|December)`
	aDate  = `(?:` + aDay + ` )?[0-9]{1,2} ` + aMonth + `(?: [0-9]{4})?`
	aTime  = `[0-9]{1,2}(?:[:.][0-9]{2})?(?: ?[ap]m)?`
)

var (
	oneDate  = lazyre.New(aDate)
	allDates = lazyre.New(`^` + aDate + `(?:,? (?:at )?` + aTime + `)?(?:(?: to |–)(?:` + aDate + `(?:, ` + aTime + `)?|` + aTime + `))?,?$`)
	someDays = lazyre.New(`^(` + aDay + `)(?: (to|and) (` + aDay + `))?$`)
	// monthLast is a month and its year after something else.
	monthLast = lazyre.New(`, (` + aMonth + `) ([0-9]{4})$`)
	hours     = lazyre.New(`^` + aTime + ` to ` + aTime + `(?:, ` + aTime + ` to ` + aTime + `)*$`)
)

var (
	enDays   = strings.Fields("Monday Tuesday Wednesday Thursday Friday Saturday Sunday")
	enMonths = strings.Fields("January February March April May June July August September October November December")
)

// calendar is how a language writes days, months and dates: with W for the
// day of the week, D the day, M the month and Y the year, a date with all of
// them and without the week's day, and each of those without the year.
type calendar struct {
	days, months            string
	full, date, week, short string
	to, and                 string
	// zone is the time of a place, Z.
	zone string
}

var calendars = map[string]calendar{
	"es": {"lunes martes miércoles jueves viernes sábado domingo", "enero febrero marzo abril mayo junio julio agosto septiembre octubre noviembre diciembre",
		"W D de M de Y", "D de M de Y", "W D de M", "D de M", "de A a B", "A y B", "hora de Z"},
	"fr": {"lundi mardi mercredi jeudi vendredi samedi dimanche", "janvier février mars avril mai juin juillet août septembre octobre novembre décembre",
		"W D M Y", "D M Y", "W D M", "D M", "du A au B", "A et B", "heure de Z"},
	"de": {"Montag Dienstag Mittwoch Donnerstag Freitag Samstag Sonntag", "Januar Februar März April Mai Juni Juli August September Oktober November Dezember",
		"W, D. M Y", "D. M Y", "W, D. M", "D. M", "A bis B", "A und B", "Ortszeit Z"},
	"it": {"lunedì martedì mercoledì giovedì venerdì sabato domenica", "gennaio febbraio marzo aprile maggio giugno luglio agosto settembre ottobre novembre dicembre",
		"W D M Y", "D M Y", "W D M", "D M", "A – B", "A e B", "ora di Z"},
	"pt": {"segunda-feira terça-feira quarta-feira quinta-feira sexta-feira sábado domingo", "janeiro fevereiro março abril maio junho julho agosto setembro outubro novembro dezembro",
		"W, D de M de Y", "D de M de Y", "W, D de M", "D de M", "A a B", "A e B", "hora de Z"},
	"nl": {"maandag dinsdag woensdag donderdag vrijdag zaterdag zondag", "januari februari maart april mei juni juli augustus september oktober november december",
		"W D M Y", "D M Y", "W D M", "D M", "A tot en met B", "A en B", "tijd in Z"},
	"pl": {"poniedziałek wtorek środa czwartek piątek sobota niedziela", "stycznia lutego marca kwietnia maja czerwca lipca sierpnia września października listopada grudnia",
		"W, D M Y", "D M Y", "W, D M", "D M", "A – B", "A i B", "czas: Z"},
	"ar": {"الاثنين الثلاثاء الأربعاء الخميس الجمعة السبت الأحد", "يناير فبراير مارس أبريل مايو يونيو يوليو أغسطس سبتمبر أكتوبر نوفمبر ديسمبر",
		"W D M Y", "D M Y", "W D M", "D M", "من A إلى B", "A وB", "بتوقيت Z"},
	"hi": {"सोमवार मंगलवार बुधवार गुरुवार शुक्रवार शनिवार रविवार", "जनवरी फ़रवरी मार्च अप्रैल मई जून जुलाई अगस्त सितंबर अक्टूबर नवंबर दिसंबर",
		"W, D M Y", "D M Y", "W, D M", "D M", "A से B", "A और B", "Z का समय"},
	"ne": {"सोमबार मङ्गलबार बुधबार बिहीबार शुक्रबार शनिबार आइतबार", "जनवरी फेब्रुअरी मार्च अप्रिल मे जुन जुलाई अगस्ट सेप्टेम्बर अक्टोबर नोभेम्बर डिसेम्बर",
		"W, D M Y", "D M Y", "W, D M", "D M", "Aदेखि B", "A र B", "Z को समय"},
	"zh": {"星期一 星期二 星期三 星期四 星期五 星期六 星期日", "1月 2月 3月 4月 5月 6月 7月 8月 9月 10月 11月 12月",
		"Y年MD日W", "Y年MD日", "MD日W", "MD日", "A至B", "A和B", "Z 时间"},
	"ja": {"月曜日 火曜日 水曜日 木曜日 金曜日 土曜日 日曜日", "1月 2月 3月 4月 5月 6月 7月 8月 9月 10月 11月 12月",
		"Y年MD日W", "Y年MD日", "MD日W", "MD日", "A～B", "AとB", "Z 時間"},
}

// dates is a text that is all dates, days or hours in a language, whether it
// is one, and whether the language is known here.
func dates(lang, in, text string) (out string, is, ok bool) {
	if len(text) > 90 || !strings.ContainsAny(text, "0123456789") && in != "dt" && in != "span" {
		return "", false, false
	}
	c, ok := calendars[lang]
	switch {
	case allDates.MatchString(text):
		if !ok {
			return "", true, false
		}
		out = oneDate.ReplaceAllStringFunc(text, c.date1)
		out = strings.NewReplacer(" to ", " – ", " at ", ", ").Replace(out)
	case in == "dt" && someDays.MatchString(text):
		if !ok {
			return "", true, false
		}
		m := someDays.FindStringSubmatch(text)
		out = pick(c.days, enDays, m[1])
		if m[3] != "" {
			how := c.to
			if m[2] == "and" {
				how = c.and
			}
			out = strings.NewReplacer("A", out, "B", pick(c.days, enDays, m[3])).Replace(how)
		}
	case in == "span" && len(text) == 3 && shortMonth(text) >= 0:
		if !ok {
			return "", true, false
		}
		return c.short3(shortMonth(text)), true, true
	case hours.MatchString(text):
		// Read the same in every language once the word between is a line.
		out, ok = strings.ReplaceAll(text, " to ", "–"), true
	default:
		return "", false, false
	}
	if in != "" {
		first, n := utf8.DecodeRuneInString(out)
		out = string(unicode.ToUpper(first)) + out[n:]
	}
	return out, true, ok
}

// monthOf is a month and its year.
func (c calendar) monthOf(month, year string) string {
	name := pick(c.months, enMonths, month)
	switch {
	case strings.Contains(c.date, "年"):
		return year + "年" + name
	case strings.Contains(c.date, "de"):
		return name + " de " + year
	case strings.HasPrefix(c.months, "stycznia"):
		// The table's names are those of a day of the month, which Polish
		// says otherwise on their own.
		return fmt.Sprintf("%02d.%s", slices.Index(enMonths, month)+1, year)
	}
	return name + " " + year
}

// shortMonth is which month a word such as "Jan" is, or -1.
func shortMonth(text string) int {
	return slices.IndexFunc(enMonths, func(m string) bool { return m[:3] == text })
}

// short3 is a month's name as a little calendar leaf has room for it.
func (c calendar) short3(month int) string {
	name := strings.Fields(c.months)[month]
	switch name {
	case "juin":
		return name
	case "juillet":
		return "juil"
	case "maart":
		return "mrt"
	}
	if r := []rune(name); len(r) > 3 && r[0] < 0x250 {
		return string(r[:3])
	}
	return name
}

// date1 is one English date as the language writes it.
func (c calendar) date1(text string) string {
	w := strings.Fields(text)
	week, year := "", ""
	if len(w[0]) > 2 {
		week, w = pick(c.days, enDays, w[0]), w[1:]
	}
	if len(w) > 2 {
		year = w[2]
	}
	how := c.short
	switch {
	case week != "" && year != "":
		how = c.full
	case week != "":
		how = c.week
	case year != "":
		how = c.date
	}
	day := w[0]
	if n, _ := strconv.Atoi(day); n == 1 && c.to == "du A au B" {
		day = "1er" // only French counts the first of a month
	}
	return strings.NewReplacer("W", week, "D", day, "M", pick(c.months, enMonths, w[1]), "Y", year).Replace(how)
}

// pick is the word of a list that stands where the English one does in its.
func pick(list string, english []string, word string) string {
	for i, w := range strings.Fields(list) {
		if english[i] == word {
			return w
		}
	}
	return word
}
