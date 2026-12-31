// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package siem

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/audit"
)

var now = time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)

func log(t *testing.T, key []byte, records ...audit.Record) []audit.Event {
	t.Helper()
	dir := t.TempDir()
	l, err := audit.New(audit.Options{
		Path: dir + "/audit.jsonl", Source: "test-host", Key: key})
	if err != nil {
		t.Fatal(err)
	}
	if len(records) == 0 {
		records = []audit.Record{
			{Action: "publish", Resource: "/", Outcome: audit.Success,
				Principal: "dana", Kind: audit.KindHuman, Verified: true},
			{Action: "token.issue", Resource: "/", Outcome: audit.Success,
				Principal: "dana", Kind: audit.KindHuman, Verified: true},
			{Action: "publish", Resource: "/legal", Outcome: audit.Denied,
				Principal: "kit", Kind: audit.KindHuman, Verified: false},
			{Action: "mcp.write_page", Resource: "/news", Outcome: audit.Success,
				Principal: "assistant", Kind: audit.KindAI, Model: "ticket-triage-model",
				Verified: false},
		}
	}
	for _, r := range records {
		if _, err := l.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	events, err := audit.Read(dir + "/audit.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// -- the evidence surviving the export ---------------------------------------

// A SIEM re-serialises what it ingests, which normally destroys whatever
// integrity the source had. From then on the log is trusted because it is in
// the SIEM rather than because anything checks out.
func TestAnExportCanBeVerifiedWithoutTheOriginal(t *testing.T) {
	events := log(t, nil)
	res, err := Export(JSONL, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}

	// Reconstruct what a receiving system would hold, from the export alone.
	var received []audit.Event
	for _, line := range strings.Split(strings.TrimSpace(res.Body), "\n") {
		var e audit.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatal(err)
		}
		received = append(received, e)
	}
	if err := VerifyEnvelope(received, res.Chain); err != nil {
		t.Fatalf("an untouched export does not verify: %v", err)
	}
}

func TestAlteringAnExportedEventIsDetected(t *testing.T) {
	events := log(t, nil)
	res, err := Export(JSONL, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	altered := append([]audit.Event{}, events...)
	altered[2].Outcome = audit.Success // turn a denial into a success

	err = VerifyEnvelope(altered, res.Chain)
	if err == nil {
		t.Fatal("a denial rewritten as a success passed verification")
	}
	if !strings.Contains(err.Error(), "does not verify") &&
		!strings.Contains(err.Error(), "altered") {
		t.Errorf("detected, but the message does not say what happened: %v", err)
	}
}

// Dropping the inconvenient record is the most likely tampering, and a digest
// over the whole set would catch it without saying which one went.
func TestRemovingAnEventIsDetected(t *testing.T) {
	events := log(t, nil)
	res, err := Export(JSONL, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	shortened := append(append([]audit.Event{}, events[:2]...), events[3:]...)

	if err := VerifyEnvelope(shortened, res.Chain); err == nil {
		t.Fatal("an export with an event removed passed verification")
	}
}

// Exporting a broken chain launders it: from then on the receiving system
// trusts the events because they arrived, not because they check out.
func TestABrokenChainIsNotExportedAtAll(t *testing.T) {
	events := log(t, nil)
	events[1].Action = "something else"

	for _, f := range Formats() {
		if _, err := Export(f, events, Options{}, now); err == nil {
			t.Errorf("%s exported a chain that does not verify", f)
		}
	}
	_, err := Export(JSONL, events, Options{}, now)
	if !strings.Contains(err.Error(), "launder") {
		t.Errorf("the refusal does not explain the consequence: %v", err)
	}
}

// -- privacy -----------------------------------------------------------------

// Pseudonymisation is worth nothing if the export undoes it, and an export is
// exactly where it gets undone — the receiving system asks for usernames and
// somebody adds a flag.
func TestAPseudonymousLogExportsPseudonymously(t *testing.T) {
	key, err := audit.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	events := log(t, key)

	for _, f := range Formats() {
		res, err := Export(f, events, Options{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(res.Body, "dana") || strings.Contains(res.Body, "kit") {
			t.Errorf("%s: a real identifier reached the export", f)
		}
		if !res.Redacted {
			t.Errorf("%s: the export does not report itself as redacted", f)
		}
		if !res.Chain.Pseudonymous {
			t.Errorf("%s: the envelope does not tell the receiving system it is "+
				"holding pseudonymous data", f)
		}
	}
}

// Reveal cannot recover what was never stored. A caller passing it on a
// pseudonymous log should not come away believing they have names.
func TestRevealCannotUndoPseudonymisation(t *testing.T) {
	key, err := audit.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	events := log(t, key)

	res, err := Export(JSONL, events, Options{Reveal: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Body, "dana") {
		t.Error("Reveal produced a name that the log never held; the HMAC is " +
			"one-way and nothing here can invert it")
	}
}

// -- OCSF --------------------------------------------------------------------

func TestOCSFRecordsCarryTheRequiredClassAndCategory(t *testing.T) {
	events := log(t, nil)
	res, err := Export(OCSF, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(res.Body), "\n")
	if len(lines) != len(events) {
		t.Fatalf("%d lines from %d events", len(lines), len(events))
	}
	for i, line := range lines {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d is not JSON: %v", i, err)
		}
		for _, required := range []string{
			"class_uid", "category_uid", "activity_id", "type_uid", "time",
			"severity_id", "status_id", "metadata", "actor",
		} {
			if _, ok := rec[required]; !ok {
				t.Errorf("line %d has no %s, so a SIEM will file it wrongly",
					i, required)
			}
		}
	}
}

// A token issue is authentication; a page write is API activity. Filing them
// under one class makes the authentication dashboard useless.
func TestOCSFClassesDistinguishAuthenticationFromContentChanges(t *testing.T) {
	events := log(t, nil)
	res, _ := Export(OCSF, events, Options{}, now)

	classes := map[string]float64{}
	for _, line := range strings.Split(strings.TrimSpace(res.Body), "\n") {
		var rec map[string]any
		_ = json.Unmarshal([]byte(line), &rec)
		classes[rec["activity_name"].(string)] = rec["class_uid"].(float64)
	}
	if classes["token.issue"] != classAuthentication {
		t.Errorf("token.issue is class %v, not authentication", classes["token.issue"])
	}
	if classes["publish"] != classAPIActivity {
		t.Errorf("publish is class %v, not API activity", classes["publish"])
	}
}

// OCSF has no field for whether an identity was proved or merely asserted,
// which is itself telling. It goes in unmapped rather than being dropped: a log
// that cannot tell a proved identity from a claimed one is cryptographically
// intact and substantively false.
func TestVerificationStateSurvivesIntoOCSF(t *testing.T) {
	events := log(t, nil)
	res, _ := Export(OCSF, events, Options{}, now)

	var sawVerified, sawUnverified bool
	for _, line := range strings.Split(strings.TrimSpace(res.Body), "\n") {
		var rec map[string]any
		_ = json.Unmarshal([]byte(line), &rec)
		unmapped, ok := rec["unmapped"].(map[string]any)
		if !ok {
			t.Fatal("no unmapped block")
		}
		v, present := unmapped["identity_verified"]
		if !present {
			t.Fatal("identity_verified was dropped on the way out")
		}
		if v == true {
			sawVerified = true
		} else {
			sawUnverified = true
		}
	}
	if !sawVerified || !sawUnverified {
		t.Error("both states should appear; the distinction was flattened")
	}
}

// A model acting is not a service acting, and collapsing them loses exactly
// what the log exists to record.
func TestAnAIActorIsNotReportedAsAService(t *testing.T) {
	events := log(t, nil)
	res, _ := Export(OCSF, events, Options{}, now)

	var found bool
	for _, line := range strings.Split(strings.TrimSpace(res.Body), "\n") {
		var rec map[string]any
		_ = json.Unmarshal([]byte(line), &rec)
		actor := rec["actor"].(map[string]any)["user"].(map[string]any)
		if actor["type"] == "AI" {
			found = true
			if um, ok := rec["unmapped"].(map[string]any); ok {
				if um["model"] != "ticket-triage-model" {
					t.Errorf("the model was lost: %v", um["model"])
				}
			}
		}
	}
	if !found {
		t.Error("the AI actor was reported as something else")
	}
}

// -- CEF ---------------------------------------------------------------------

// An unescaped = inside a value ends it and starts a new key, so a principal
// called `x= suser=admin` parses as a different user. CEF's format makes this
// easy, which is why it needs its own test.
func TestCEFEscapesLogInjectionInValues(t *testing.T) {
	events := log(t, nil, audit.Record{
		Action: "publish", Resource: "/", Outcome: audit.Success,
		Principal: "x= suser=admin cs1=spoofed", Kind: audit.KindHuman,
		Verified: false,
	})
	res, err := Export(CEF, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	// The injected pairs must appear escaped, never as separate keys.
	if strings.Contains(res.Body, " suser=admin") {
		t.Errorf("a second suser was injected: %s", res.Body)
	}
	if !strings.Contains(res.Body, `\=`) {
		t.Errorf("the equals signs were not escaped: %s", res.Body)
	}
}

// An export says what made it, by the product's own name and the version
// that wrote it. Every event named the vendor rsh1k and version 1.
func TestAnExportSaysWhatMadeIt(t *testing.T) {
	old := Build
	Build = "9.8.7"
	t.Cleanup(func() { Build = old })
	events := log(t, nil, audit.Record{Action: "publish", Resource: "/", Outcome: audit.Success, Principal: "dana", Kind: audit.KindHuman})
	for format, want := range map[Format]string{CEF: "CEF:0|Quilzo|quilzo|9.8.7|", OCSF: `"vendor_name":"Quilzo"`} {
		res, err := Export(format, events, Options{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.Body, want) || !strings.Contains(res.Body, "9.8.7") {
			t.Errorf("%s does not say %s: %s", format, want, res.Body)
		}
	}
}

// A pipe in a header field ends it, so a crafted action would shift every
// subsequent field one place left and change the reported severity.
func TestCEFEscapesPipesInHeaders(t *testing.T) {
	events := log(t, nil, audit.Record{
		Action: "publish|0|evil|1|pwn", Resource: "/", Outcome: audit.Success,
		Principal: "dana", Kind: audit.KindHuman, Verified: true,
	})
	res, err := Export(CEF, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	header := strings.SplitN(res.Body, "|", 8)
	if len(header) < 8 {
		t.Fatalf("the header has %d fields, not 7 plus extension: %q",
			len(header)-1, res.Body)
	}
	if !strings.Contains(res.Body, `\|`) {
		t.Error("the pipes were not escaped, so the header fields shifted")
	}
}

// A newline in a header splits one event into two, and the second half is
// parsed as a fresh record with attacker-chosen fields.
func TestCEFRefusesToSplitAnEventInTwo(t *testing.T) {
	events := log(t, nil, audit.Record{
		Action: "publish\nCEF:0|evil|evil|1|x|x|10|", Resource: "/",
		Outcome: audit.Success, Principal: "dana", Kind: audit.KindHuman,
		Verified: true,
	})
	res, err := Export(CEF, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(res.Body), "\n")
	if len(lines) != 1 {
		t.Errorf("one event produced %d lines: %q", len(lines), res.Body)
	}
}

// A denial is the record somebody looks for after an incident. Burying it among
// successful reads is how it stops being findable.
func TestDenialsAreRaisedAboveInformational(t *testing.T) {
	events := log(t, nil)
	res, _ := Export(CEF, events, Options{}, now)
	var sawHigh bool
	for _, line := range strings.Split(strings.TrimSpace(res.Body), "\n") {
		if strings.Contains(line, "outcome=denied") {
			parts := strings.Split(line, "|")
			if parts[6] == "6" {
				sawHigh = true
			} else {
				t.Errorf("a denial has severity %s", parts[6])
			}
		}
	}
	if !sawHigh {
		t.Error("no denial appeared in the export")
	}
}

// -- shape -------------------------------------------------------------------

func TestSequenceRangesBoundTheExport(t *testing.T) {
	events := log(t, nil)
	res, err := Export(JSONL, events, Options{Since: 2, Until: 3}, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Count != 2 {
		t.Errorf("exported %d events from a range of 2", res.Count)
	}
	if res.Chain.FirstSeq != 2 || res.Chain.LastSeq != 3 {
		t.Errorf("the envelope says %d-%d", res.Chain.FirstSeq, res.Chain.LastSeq)
	}
}

func TestAnEmptyRangeIsAnErrorNotAnEmptyFile(t *testing.T) {
	events := log(t, nil)
	if _, err := Export(JSONL, events, Options{Since: 900, Until: 999}, now); err == nil {
		t.Error("an empty export was produced silently")
	}
}

// LEEF is deliberately absent: QRadar-specific, and QRadar reads CEF.
func TestOnlyTheFormatsWorthMaintainingAreOffered(t *testing.T) {
	if len(Formats()) != 3 {
		t.Errorf("%d formats", len(Formats()))
	}
	for _, f := range Formats() {
		if _, err := Export(f, log(t, nil), Options{}, now); err != nil {
			t.Errorf("%s is offered but does not work: %v", f, err)
		}
	}
	if _, err := Export("leef", log(t, nil), Options{}, now); err == nil {
		t.Error("an unsupported format silently produced output")
	}
}

// A format nobody has is said to be that, whatever the events are.
//
// The format was looked at last, after the chain was verified and the range
// applied, so an empty log, a range with nothing in it or a chain that does
// not verify each answered for the format instead: `quilzo siem zzbogus` on
// a new store said "no events in that range" and exited 3, a gate refusing,
// where a format nobody has is the command used wrongly, 2.
func TestAnUnknownFormatIsSaidWhateverTheEvents(t *testing.T) {
	broken := log(t, nil)
	broken[1].Action = "something else"
	for name, c := range map[string]struct {
		events []audit.Event
		opt    Options
	}{
		"no events":         {nil, Options{}},
		"an empty range":    {log(t, nil), Options{Since: 900, Until: 999}},
		"a broken chain":    {broken, Options{}},
		"the log as stored": {log(t, nil), Options{AsStored: true}},
	} {
		if _, err := Export("zzbogus", c.events, c.opt, now); !errors.Is(err, ErrUnknownFormat) {
			t.Errorf("%s: an unknown format was refused for something else: %v", name, err)
		}
	}
}

// A partial export is the normal case — last week's events, not all of them.
// The first version verified only the selected range, which verifies nothing:
// each event links to the one before it, so a slice cannot be checked against
// events that were filtered out, and an attacker choosing the range would
// choose one that passes.
func TestAPartialExportIsVerifiableAndAnchored(t *testing.T) {
	events := log(t, nil)
	res, err := Export(JSONL, events, Options{Since: 2, Until: 3}, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Chain.AnchorPrev != events[0].Hash {
		t.Errorf("the anchor is %q; it should name the event before the range",
			res.Chain.AnchorPrev)
	}
	if err := VerifyEnvelope(events[1:3], res.Chain); err != nil {
		t.Fatalf("a valid partial export does not verify: %v", err)
	}

	// A range that claims to start elsewhere must be caught.
	wrong := res.Chain
	wrong.AnchorPrev = "0000000000000000"
	if err := VerifyEnvelope(events[1:3], wrong); err == nil {
		t.Error("an export claiming a different starting point verified")
	}
}

// The tampering somebody competent would do: edit an event and update its hash
// field so it is internally consistent. Comparing against the envelope catches
// it, and recomputing the content hash catches it again.
func TestARewrittenEventWithAMatchingHashIsStillCaught(t *testing.T) {
	events := log(t, nil)
	res, err := Export(JSONL, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}

	tampered := append([]audit.Event{}, events...)
	tampered[2].Outcome = audit.Success
	// Give it a hash consistent with nothing, to stand in for an attacker who
	// recomputed it — the envelope still holds the original.
	tampered[2].Hash = strings.Repeat("a", 64)

	if err := VerifyEnvelope(tampered, res.Chain); err == nil {
		t.Fatal("an event edited and re-hashed passed verification")
	}
}

// Exporting is itself an event worth recording, and it must not be possible to
// export in a way that hides that it happened.
func TestTheEnvelopeSaysWhetherItHoldsPersonalData(t *testing.T) {
	plain := log(t, nil)
	res, err := Export(OCSF, plain, Options{Reveal: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Chain.Pseudonymous {
		t.Error("a revealed export claims to be pseudonymous")
	}
	if res.Chain.ExportedAt == "" {
		t.Error("the envelope has no export time")
	}

	key, _ := audit.NewKey()
	res, err = Export(OCSF, log(t, key), Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Chain.Pseudonymous {
		t.Error("a pseudonymous export does not say so, so the receiving " +
			"system has to guess whether it is holding personal data")
	}
}

// The chain survives into the export, in the schema's own terms.
//
// OCSF 1.9.0 added record_integrity for exactly this, and almost nothing can
// fill it in honestly: a product that writes its log to a file has nothing to
// attest with, and a fingerprint computed at export time proves only that it
// hashed what it was about to send. This log is a hash chain by construction,
// so the attestation is a restatement of something that was already true.
func TestTheChainIsExportedAsAnOCSFAttestation(t *testing.T) {
	events := log(t, nil)
	res, err := Export(OCSF, events, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	recs := records(t, res.Body)
	if len(recs) != len(events) {
		t.Fatalf("%d record(s) for %d event(s)", len(recs), len(events))
	}

	for i, r := range recs {
		meta, _ := r["metadata"].(map[string]any)
		if meta == nil {
			t.Fatalf("record %d has no metadata", i)
		}
		if got := meta["version"]; got != "1.9.0" {
			t.Errorf("record %d claims OCSF %v", i, got)
		}
		// Without metadata.uid the chain below has nothing to point at:
		// prev_event refers to the previous record *by its metadata.uid*.
		if meta["uid"] != events[i].Hash {
			t.Errorf("record %d is identified as %v, not by its hash",
				i, meta["uid"])
		}

		list, _ := r["attestation_list"].([]any)
		if len(list) != 1 {
			t.Fatalf("record %d carries %d attestation(s)", i, len(list))
		}
		att, _ := list[0].(map[string]any)
		fp, _ := att["fingerprint"].(map[string]any)
		if fp == nil || fp["value"] != events[i].Hash {
			t.Errorf("record %d does not attest its own hash: %v", i, fp)
		}
		// algorithm_id 3 is SHA-256 and is required by the schema. Without it
		// a consumer cannot recompute anything.
		if fp != nil && fp["algorithm_id"] != float64(3) {
			t.Errorf("record %d names algorithm %v, and the chain is SHA-256",
				i, fp["algorithm_id"])
		}

		back, _ := att["prev_event"].(map[string]any)
		if events[i].Prev == "" {
			// The genesis record. It links to nothing because there is
			// nothing, and inventing a predecessor for it would be the one
			// lie this profile exists to make impossible.
			if back != nil {
				t.Errorf("record %d is the start of the chain and claims a "+
					"predecessor: %v", i, back)
			}
			continue
		}
		if back == nil {
			t.Fatalf("record %d has a predecessor and links to nothing", i)
		}
		if back["uid"] != events[i].Prev {
			t.Errorf("record %d links back to %v, and its predecessor is %s",
				i, back["uid"], events[i].Prev)
		}
		// type_uid only where this export holds the previous record. For a
		// partial export the first predecessor is the anchor, an event
		// outside the range: naming a class for it would point a consumer at
		// the wrong table.
		if _, named := back["type_uid"]; i > 0 && !named {
			t.Errorf("record %d does not say which class its predecessor is "+
				"in, and this export holds it", i)
		}
	}
}

// The profile is declared, because that is how a consumer knows to look.
func TestTheRecordIntegrityProfileIsDeclared(t *testing.T) {
	res, err := Export(OCSF, log(t, nil), Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	meta, _ := records(t, res.Body)[0]["metadata"].(map[string]any)
	profiles, _ := meta["profiles"].([]any)
	var found bool
	for _, p := range profiles {
		if p == "record_integrity" {
			found = true
		}
	}
	if !found {
		t.Errorf("the record carries an attestation and declares profiles %v; "+
			"a consumer keys off the declaration", profiles)
	}
}

// Nothing is claimed about signatures.
//
// The log is signed -- Ed25519 and ML-DSA-65 over a Merkle head -- and the
// exporter cannot see them, because signing is over a Head and an export does
// not carry one. An empty or invented signatures array would be worse than an
// absent optional field, since non-repudiation is the profile's whole subject.
func TestNoSignatureIsClaimedThatTheExportCannotShow(t *testing.T) {
	res, err := Export(OCSF, log(t, nil), Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	list, _ := records(t, res.Body)[0]["attestation_list"].([]any)
	att, _ := list[0].(map[string]any)
	if _, claimed := att["signatures"]; claimed {
		t.Error("the export claims signatures it does not hold")
	}
	// And the constraint the schema states is still met: at least one of
	// fingerprint or signatures.
	if _, ok := att["fingerprint"]; !ok {
		t.Error("neither fingerprint nor signatures is present, and the " +
			"schema requires one of them")
	}
}

// records decodes a JSONL export into maps.
func records(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for i, line := range strings.Split(strings.TrimSpace(body), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("line %d is not JSON: %v", i, err)
		}
		out = append(out, rec)
	}
	return out
}

// A call through the agent interface exports as what it was: a read or a
// write of a named operation, by an app acting for a person.
func TestAgentInterfaceCallsExportAsReadsAndWrites(t *testing.T) {
	events := log(t, nil,
		audit.Record{Action: "mcp.call", Resource: "/mcp", Outcome: audit.Success, Principal: "app:qzc_1",
			Kind: audit.KindAI, Model: "qzc_1", Verified: true,
			Detail: map[string]string{"tool": "quilzo_read", "operation": "list_pages", "on_behalf_of": "dana"}},
		audit.Record{Action: "mcp.call", Resource: "/mcp", Outcome: audit.Denied, Principal: "app:qzc_1",
			Kind: audit.KindAI, Model: "qzc_1", Verified: true,
			Detail: map[string]string{"tool": "quilzo_write", "operation": "write_page", "on_behalf_of": "dana"}},
		audit.Record{Action: "mcp.call", Resource: "/mcp", Outcome: audit.Success, Principal: "app:qzc_1",
			Kind: audit.KindAI, Model: "qzc_1", Verified: true,
			Detail: map[string]string{"tool": "quilzo_publish", "operation": "publish", "on_behalf_of": "dana"}},
		audit.Record{Action: "oauth.disconnected", Resource: "/mcp", Outcome: audit.Success, Principal: "dana",
			Kind: audit.KindHuman, Verified: true},
	)
	res, err := Export(OCSF, events, Options{Reveal: true}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(res.Body), "\n")
	var recs []map[string]any
	for _, l := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		recs = append(recs, m)
	}
	if len(recs) != 4 {
		t.Fatalf("%d records", len(recs))
	}
	want := []struct {
		activity float64
		op       string
	}{{2, "list_pages"}, {3, "write_page"}, {3, "publish"}, {4, "oauth.disconnected"}}
	for i, w := range want {
		api := recs[i]["api"].(map[string]any)
		if recs[i]["activity_id"] != w.activity || api["operation"] != w.op || recs[i]["class_uid"] != float64(6003) {
			t.Errorf("record %d: activity %v op %v", i, recs[i]["activity_id"], api["operation"])
		}
	}
	actor := recs[0]["actor"].(map[string]any)
	if actor["app_name"] != "qzc_1" {
		t.Errorf("the app is not the actor's application: %v", actor)
	}
	if _, ok := recs[3]["actor"].(map[string]any)["app_name"]; ok {
		t.Error("a person's record names an application")
	}
}

// The envelope says whether the identifiers in the export are protected, so
// the receiver knows whether it holds personal data, and it said what was
// asked for rather than what was sent: a log kept with a key, exported with
// identifiers asked for, carried nothing but pseudonyms and an envelope
// saying it was not pseudonymous, in the GUI, the CLI and the stream alike.
// Asking cannot recover what the log never stored in the clear, so the
// envelope says what the export holds.
func TestAskingForIdentifiersDoesNotMakeAPseudonymousExportClaimOtherwise(t *testing.T) {
	key, _ := audit.NewKey()
	for _, f := range Formats() {
		res, err := Export(f, log(t, key), Options{Reveal: true}, now)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Chain.Pseudonymous {
			t.Errorf("%s: an export of pseudonyms says it is not pseudonymous because identifiers were asked for", f)
		}
		if f == OCSF && !strings.Contains(res.Body, `"pseudonymous":true`) {
			t.Errorf("the OCSF records say otherwise:\n%s", res.Body)
		}
	}
	// And a log that names people as they are does not become pseudonymous
	// by nobody asking.
	res, err := Export(JSONL, log(t, nil), Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Chain.Pseudonymous {
		t.Error("an export that names people in the clear says it is pseudonymous")
	}
}

// Result.Redacted says whether identifiers were withheld, and it was the
// request turned round as the envelope's flag was. Asked for identifiers on
// a log kept with a key, `quilzo --json siem --reveal` answered
// "redacted": false beside an envelope saying the export was pseudonymous,
// while every principal in it was a handle; on a log that names people as
// they are, asking for nothing answered that they had been withheld, with
// every name in the export.
func TestRedactedSaysWhatTheExportHolds(t *testing.T) {
	key, _ := audit.NewKey()
	res, err := Export(JSONL, log(t, key), Options{Reveal: true}, now)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Redacted {
		t.Error("an export of nothing but handles says its identifiers were not withheld, because they were asked for")
	}
	res, err = Export(JSONL, log(t, nil), Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if res.Redacted {
		t.Error("an export that names people as they are says their identifiers were withheld")
	}
}

// A grant or revocation recorded under the name the People screen used to
// write, access.grant or access.revoke, exports as identity and access
// management, as the same act recorded as auth.granted or auth.revoke does.
// The names the log was written with stay in the export; only what they are
// filed under follows the act.
func TestAnActRecordedUnderItsOldNameIsClassifiedAsTheAct(t *testing.T) {
	var rs []audit.Record
	for _, a := range []string{"access.grant", "auth.granted", "access.revoke", "auth.revoke"} {
		rs = append(rs, audit.Record{Action: a, Resource: "/", Outcome: audit.Success,
			Principal: "dana", Kind: audit.KindHuman, Verified: true})
	}
	res, err := Export(OCSF, log(t, nil, rs...), Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][2]float64{}
	for _, rec := range records(t, res.Body) {
		got[rec["activity_name"].(string)] = [2]float64{rec["class_uid"].(float64), rec["activity_id"].(float64)}
	}
	for old, now := range map[string]string{"access.grant": "auth.granted", "access.revoke": "auth.revoke"} {
		if got[old] != got[now] {
			t.Errorf("%s exports as class and activity %v, and %s as %v", old, got[old], now, got[now])
		}
	}
	if got["access.grant"][0] != classAuthentication {
		t.Errorf("access.grant is class %v, not identity", got["access.grant"][0])
	}
}
