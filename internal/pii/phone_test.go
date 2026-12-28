// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package pii

import (
	"strings"
	"testing"
)

// A person agreed to a job that reads what people send because their phone
// numbers "are taken out first", and only one written with a + was.
func TestAPhoneNumberIsMaskedHoweverItIsWritten(t *testing.T) {
	for _, s := range []string{
		"+44 7911 123456", "07911 123456", "07911123456", "07911-123-456", "020 7123 4567", "(020) 7123 4567", "0114 278 1234", "(0114) 278 1234",
		"(415) 262-7788", "415-262-7788", "415.262.7788", "1 415 262 7788", "+1 415 262 7788", "01 42 68 53 00", "01.42.68.53.00", "030 12345678",
		"0176/12345678", "0049 30 12345678", "9812345678", "98123 45678", "Phone: 612 345 679", "WhatsApp 612345678", "mi móvil es 612 34 56 78", "ring me: 555-0192 88",
		"\"asked\": \"Telephone\",\n          \"said\": \"21 234 5678\"",
	} {
		for _, around := range []string{"%", "Call me on % after six.", "Ann,%,ann", "(%)", "%\n"} {
			text := strings.Replace(around, "%", s, 1)
			m := &Masker{}
			got := m.Mask(text, false)
			if m.Counts[Phone] != 1 || strings.Contains(got, "123") || strings.Contains(got, "262") || strings.Contains(got, "345") || strings.Contains(got, "53") {
				t.Errorf("%q left as %q", text, got)
			}
			if back := m.Restore(got); back != text {
				t.Errorf("%q came back as %q", text, back)
			}
			if (&Masker{}).Mask(text, true) != text {
				t.Errorf("%q is masked for a route that may have it", text)
			}
		}
	}
}

func TestWhatIsNoPhoneNumberIsLeft(t *testing.T) {
	for _, s := range []string{
		"2026-12-28", "28.12.2026", "01/02/2026 10:30", "01.02.2026 10 30", "2026-01-05 09:00", "2026-12-28T03:22:15Z", "10:00 to 22:00", "09:00-17:30",
		"£1,250.00", "0.123456789", "12 climbers at 10:00", "192.168.100.200", "10.0.0.1:8080", "d45c4e02684e87c1aecdea8220acd19b",
		"01234567-8901-4abc-9def-0123456789ab", "0-306-40615-2", "08123456", "1735355000", "v0.4.1", "0000000012", "/orders/0123456789", "SKU-0123456789",
		"Call us between 10:00 and 22:00 on 28 December 2026", "ring 3 times", "text 2026-12-28", "51.5074, 0.1278", "The hotel has 1200 rooms in 34 towns",
	} {
		m := &Masker{}
		if got := m.Mask(s, false); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}
