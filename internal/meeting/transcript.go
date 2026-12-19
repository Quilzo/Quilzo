// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package meeting

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Reading a transcript as the tools that hold meetings export one.
//
// Teams exports WebVTT with each speaker in a voice tag (<v Name>); Zoom
// exports WebVTT with "Name: " at the start of each cue; captioning tools
// write SubRip (SRT) the same way; Google Meet's transcript is text, a
// timestamp on a line of its own and "Name: words" under it; and a speech
// service returns JSON, a list of segments with a speaker, a start and an
// end. Those are what is read, and anything else is refused with what was
// expected, rather than read as one long speech by nobody.
//
// Consecutive cues by one speaker are joined into one span while it stays
// short (MaxJoin), because Teams splits a sentence across cues and a line
// of the minutes citing five fragments of it cites one remark.

// Limits on what is read.
const (
	MaxTranscript = 8 << 20
	MaxSpans      = 20000
	// MaxJoin is the longest stretch consecutive cues are joined into.
	MaxJoin = 30 * time.Second
	// maxSpanText is the most of one span that is kept.
	maxSpanText = 4000
	maxName     = 80
)

// Parse reads a transcript. name is its file's name, which settles the
// format when the content alone does not.
func Parse(name string, data []byte) (format string, spans []Span, err error) {
	if len(data) > MaxTranscript {
		return "", nil, fmt.Errorf("a transcript is at most %d MB", MaxTranscript>>20)
	}
	if !utf8.Valid(data) {
		return "", nil, errors.New("the transcript is not UTF-8 text")
	}
	text := strings.ReplaceAll(strings.TrimPrefix(string(data), "\ufeff"), "\r\n", "\n")
	trimmed := strings.TrimSpace(text)
	lower := strings.ToLower(name)
	switch {
	case strings.HasPrefix(trimmed, "WEBVTT"):
		format = "vtt"
		spans, err = cues(trimmed, false)
	case strings.HasSuffix(lower, ".srt") || reSRTStart.MatchString(trimmed):
		format = "srt"
		spans, err = cues(trimmed, true)
	case strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{"):
		format = "json"
		spans, err = segments([]byte(trimmed))
	default:
		format = "text"
		spans, err = lines(trimmed)
	}
	if err != nil {
		return "", nil, err
	}
	spans = join(spans)
	if len(spans) == 0 {
		return "", nil, errors.New("the transcript has nothing anybody said in it")
	}
	if len(spans) > MaxSpans {
		return "", nil, fmt.Errorf("a transcript is at most %d spans; this one has %d", MaxSpans, len(spans))
	}
	return format, spans, nil
}

var (
	reTiming   = regexp.MustCompile(`^((?:\d+:)?\d{1,2}:\d{2}[.,]\d{1,3})\s+-->\s+((?:\d+:)?\d{1,2}:\d{2}[.,]\d{1,3})`)
	reSRTStart = regexp.MustCompile(`^\d+\n(?:\d+:)?\d{1,2}:\d{2},\d{1,3}\s+-->`)
	reVoice    = regexp.MustCompile(`^<v(?:\.[^ >]*)?\s+([^>]+)>`)
	reTag      = regexp.MustCompile(`<[^>]*>`)
	reSaid     = regexp.MustCompile(`^([\p{L}][\p{L}\p{M}0-9 .'’()&-]{0,79}):\s+(.+)$`)
	reStamp    = regexp.MustCompile(`^[\[(]?((?:\d+:)?\d{1,2}:\d{2}(?:[.,]\d{1,3})?)[\])]?\s*(.*)$`)
)

// clock reads 01:02:03.456, 02:03,4 or 2:03 as a duration.
func clock(s string) (time.Duration, bool) {
	s = strings.ReplaceAll(s, ",", ".")
	frac := time.Duration(0)
	if whole, f, ok := strings.Cut(s, "."); ok {
		s = whole
		n, err := strconv.Atoi((f + "000")[:3])
		if err != nil {
			return 0, false
		}
		frac = time.Duration(n) * time.Millisecond
	}
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, false
		}
		total = total*60 + n
	}
	return time.Duration(total)*time.Second + frac, true
}

// speech is a cue's words, with the speaker a voice tag or a "Name: "
// prefix gives, and the markup taken out.
func speech(text string) (who, said string) {
	text = strings.TrimSpace(text)
	if m := reVoice.FindStringSubmatch(text); m != nil {
		who = strings.TrimSpace(m[1])
		text = text[len(m[0]):]
	}
	text = strings.TrimSpace(html.UnescapeString(reTag.ReplaceAllString(text, "")))
	if who == "" {
		if m := reSaid.FindStringSubmatch(text); m != nil {
			who, text = strings.TrimSpace(m[1]), m[2]
		}
	}
	return who, strings.Join(strings.Fields(text), " ")
}

// cues reads WebVTT or SubRip.
func cues(text string, srt bool) ([]Span, error) {
	var out []Span
	last := ""
	for _, block := range strings.Split(text, "\n\n") {
		ls := strings.Split(strings.TrimSpace(block), "\n")
		at := -1
		for i, l := range ls {
			if reTiming.MatchString(strings.TrimSpace(l)) {
				at = i
				break
			}
		}
		if at < 0 || at == len(ls)-1 {
			continue // the header, a NOTE, a STYLE block, or a cue with no words
		}
		m := reTiming.FindStringSubmatch(strings.TrimSpace(ls[at]))
		from, ok1 := clock(m[1])
		to, ok2 := clock(m[2])
		if !ok1 || !ok2 || to < from {
			return nil, fmt.Errorf("a cue's times cannot be read: %q", ls[at])
		}
		who, said := speech(strings.Join(ls[at+1:], " "))
		if said == "" {
			continue
		}
		if who == "" {
			who = last
		}
		if who == "" {
			return nil, errors.New("the transcript does not say who is speaking: a note-taker's minutes and " +
				"commitments are people's, so it needs a transcript with the speakers' names (Teams and Zoom " +
				"include them; switch on speaker names in the tool that made it)")
		}
		last = who
		out = append(out, Span{Speaker: who, From: from, To: to, Text: said})
	}
	return out, nil
}

// lines reads text: "Name: words" lines, with a timestamp at the start of
// a line or on a line of its own, and lines that are only words carrying
// on what the last speaker said.
//
// Lines before the first that names a speaker are the export's heading
// (Meet's starts with the meeting's name and "Transcript"), and are left
// out; a transcript in which no line names one is refused.
func lines(text string) ([]Span, error) {
	var out []Span
	var now time.Duration
	heading := 0
	for _, raw := range strings.Split(text, "\n") {
		l := strings.TrimSpace(raw)
		if l == "" {
			continue
		}
		if m := reStamp.FindStringSubmatch(l); m != nil {
			if d, ok := clock(m[1]); ok {
				now, l = d, strings.TrimSpace(m[2])
				if l == "" {
					continue
				}
			}
		}
		who, said := speech(l)
		if said == "" {
			continue
		}
		if who == "" {
			if len(out) == 0 {
				heading++
				continue
			}
			prev := &out[len(out)-1]
			prev.Text += " " + said
			continue
		}
		if n := len(out); n > 0 && out[n-1].To < now {
			out[n-1].To = now
		}
		out = append(out, Span{Speaker: who, From: now, To: now, Text: said})
	}
	if len(out) == 0 && heading > 0 {
		return nil, errors.New("the transcript does not say who is speaking: each line is read as " +
			"\"Name: what they said\", and no line names anybody")
	}
	return out, nil
}

// segment is one entry of a JSON transcript, under the names the common
// services use.
type segment struct {
	Speaker     string          `json:"speaker"`
	SpeakerName string          `json:"speaker_name"`
	Name        string          `json:"name"`
	Text        string          `json:"text"`
	Start       json.RawMessage `json:"start"`
	End         json.RawMessage `json:"end"`
}

// segments reads a JSON transcript: a list of segments, or an object
// holding one under segments, transcript, utterances or entries.
func segments(data []byte) ([]Span, error) {
	var list []segment
	if bytes.HasPrefix(data, []byte("{")) {
		var holder map[string]json.RawMessage
		if err := json.Unmarshal(data, &holder); err != nil {
			return nil, fmt.Errorf("the transcript is not JSON: %w", err)
		}
		found := false
		for _, k := range []string{"segments", "transcript", "utterances", "entries"} {
			if raw, ok := holder[k]; ok {
				if err := json.Unmarshal(raw, &list); err != nil {
					return nil, fmt.Errorf("%s is not a list of segments: %w", k, err)
				}
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("a JSON transcript is a list of segments, or an object with one under " +
				"segments, transcript, utterances or entries")
		}
	} else if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("the transcript is not a list of segments: %w", err)
	}
	var out []Span
	for i, s := range list {
		who := strings.TrimSpace(firstOf(s.Speaker, s.SpeakerName, s.Name))
		said := strings.Join(strings.Fields(s.Text), " ")
		if said == "" {
			continue
		}
		if who == "" {
			return nil, fmt.Errorf("segment %d does not say who spoke (speaker, speaker_name or name)", i)
		}
		from, err := moment(s.Start)
		if err != nil {
			return nil, fmt.Errorf("segment %d: start: %w", i, err)
		}
		to, err := moment(s.End)
		if err != nil {
			return nil, fmt.Errorf("segment %d: end: %w", i, err)
		}
		if to < from {
			to = from
		}
		out = append(out, Span{Speaker: who, From: from, To: to, Text: said})
	}
	return out, nil
}

// moment is a time given in seconds or as a clock.
func moment(raw json.RawMessage) (time.Duration, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, nil
	}
	var secs float64
	if json.Unmarshal(raw, &secs) == nil {
		if secs < 0 || secs > 7*24*3600 {
			return 0, fmt.Errorf("%v seconds is not a time in a meeting", secs)
		}
		return time.Duration(secs * float64(time.Second)), nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if d, ok := clock(s); ok {
			return d, nil
		}
	}
	return 0, fmt.Errorf("%s is neither seconds nor a clock", raw)
}

func firstOf(vs ...string) string {
	for _, v := range vs {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// join puts consecutive spans by one speaker together while the stretch
// stays within MaxJoin, and bounds each span's words and name.
func join(in []Span) []Span {
	var out []Span
	for _, s := range in {
		s.Speaker = clip(strings.Join(strings.Fields(s.Speaker), " "), maxName)
		if n := len(out); n > 0 {
			prev := &out[n-1]
			if prev.Speaker == s.Speaker && s.To-prev.From <= MaxJoin &&
				utf8.RuneCountInString(prev.Text)+utf8.RuneCountInString(s.Text) < maxSpanText {
				prev.Text += " " + s.Text
				if s.To > prev.To {
					prev.To = s.To
				}
				continue
			}
		}
		s.Text = clip(s.Text, maxSpanText)
		out = append(out, s)
	}
	return out
}
