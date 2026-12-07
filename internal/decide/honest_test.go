// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

package decide

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/quilzo/quilzo/internal/assist"
)

// Each ask carries a mark of its own, after the state, so no two asks are
// the same prompt and a reply says which ask it answers; and each is
// marked as a sample, so the gateway sends it to no route that answers
// every ask alike.
func TestSamplesCarryNonce(t *testing.T) {
	m := &seq{replies: []string{reply("returns", 0.95, "yes", 0.8)}}
	res, err := Decide(context.Background(), triage, m, ticket)
	if err != nil || res.Escalate {
		t.Fatalf("%+v, %v", res, err)
	}
	marks := map[string]bool{}
	for _, u := range m.users {
		got := reMark.FindStringSubmatch(u)
		if got == nil || len(got[1]) < 24 {
			t.Fatalf("an ask carried no mark of its own:\n%s", u)
		}
		if strings.Index(u, got[0]) < strings.Index(u, "END UNTRUSTED CONTENT") {
			t.Errorf("the mark is inside the state, where the state's own words are")
		}
		marks[got[1]] = true
	}
	if len(m.users) != 3 || len(marks) != 3 {
		t.Errorf("%d asks carried %d marks", len(m.users), len(marks))
	}
	sampled := &sampledModel{}
	if _, err := Decide(context.Background(), triage, sampled, ticket); err != nil {
		t.Fatal(err)
	}
	if !sampled.all {
		t.Error("an ask was not marked as a sample, so a route answering every ask alike could serve it")
	}
}

type sampledModel struct {
	mu  sync.Mutex
	all bool
	n   int
}

func (s *sampledModel) Name() string { return "sampled" }
func (s *sampledModel) Complete(ctx context.Context, _, user string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = (s.n == 0 || s.all) && assist.Sampling(ctx)
	s.n++
	return marked(user, reply("returns", 0.95, "yes", 0.8)), nil
}

// A reply that does not carry its own ask's mark is not a sample: one
// answer given to every ask — by a cache, or a stand-in that answers
// everything alike — agrees with itself perfectly and measures nothing.
// Agreement over such replies is unknown, and a person decides.
func TestIdenticalSamplesUnknownAgreement(t *testing.T) {
	same := reply("returns", 0.99, "yes", 0.8)
	for name, m := range map[string]Model{
		"one reply, no mark":      fixed{same},
		"one reply, its own mark": fixed{strings.Replace(same, "{", `{"mark": "0123456789abcdef01234567", `, 1)},
	} {
		res, err := Decide(context.Background(), triage, m, ticket)
		if err != nil {
			t.Fatal(err)
		}
		if !res.Escalate || !strings.Contains(res.Note, "agreement is unknown") {
			t.Errorf("%s: decided on replies that could be one answer: %+v", name, res)
		}
		for _, a := range res.Answers {
			if !a.Escalate || a.Agreement != nil {
				t.Errorf("%s: %s was given an agreement of %v", name, a.Question, a.Agreement)
			}
		}
	}
	// The first ask's reply given again to the others: one reply counts, of
	// three asks, and a third agreeing is no agreement.
	replay := &replayed{}
	res, _ := Decide(context.Background(), triage, replay, ticket)
	if q, _ := res.Get("queue"); !q.Escalate || q.Agreement == nil || *q.Agreement > 0.34 {
		t.Errorf("a reply given three times counted more than once: %+v", q)
	}
}

type fixed struct{ out string }

func (f fixed) Name() string                                             { return "fixed" }
func (f fixed) Complete(context.Context, string, string) (string, error) { return f.out, nil }

// replayed answers the first ask, and gives every later ask that answer.
type replayed struct {
	mu    sync.Mutex
	first string
}

func (r *replayed) Name() string { return "replayed" }
func (r *replayed) Complete(_ context.Context, _, user string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.first == "" {
		r.first = marked(user, reply("returns", 0.99, "yes", 0.8))
	}
	return r.first, nil
}

// A question asked once has nothing to agree with: its agreement is null,
// not 1, and its confidence is the model's own number, said as such.
func TestAQuestionAskedOnceHasNoAgreement(t *testing.T) {
	d := triage
	d.Samples = 1
	res, err := Decide(context.Background(), d, &seq{replies: []string{reply("returns", 0.95, "yes", 0.8)}}, ticket)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := res.Get("queue")
	if q.Escalate || q.Agreement != nil || q.Confidence != 0.95 || !strings.Contains(q.Why, "asked once") {
		t.Errorf("asked once: %+v", q)
	}
	b, _ := json.Marshal(q)
	if !strings.Contains(string(b), `"agreement":null`) {
		t.Errorf("an unknown agreement was written as %s", b)
	}
}

// The asks are made at once: a model that answers only once every ask has
// arrived answers them all.
func TestSamplesAreAskedAtOnce(t *testing.T) {
	m := &barrier{want: 3, arrived: make(chan struct{})}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := Decide(ctx, triage, m, ticket)
	if err != nil || res.Escalate {
		t.Fatalf("the asks were not made at once: %+v, %v", res, err)
	}
}

type barrier struct {
	mu      sync.Mutex
	want, n int
	arrived chan struct{}
}

func (b *barrier) Name() string { return "barrier" }
func (b *barrier) Complete(ctx context.Context, _, user string) (string, error) {
	b.mu.Lock()
	b.n++
	if b.n == b.want {
		close(b.arrived)
	}
	b.mu.Unlock()
	select {
	case <-b.arrived:
		return marked(user, reply("returns", 0.95, "yes", 0.8)), nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// renewal asks of a contract when it renews, how many seats it covers,
// the words naming who may end it, and which services it covers.
var renewal = Decider{Name: "contract", Title: "Contract", Questions: []Question{
	{Name: "renews", Ask: "When does it renew?", Kind: Date},
	{Name: "seats", Ask: "How many seats?", Kind: Count},
	{Name: "ends", Ask: "Who may end it?", Kind: Span},
	{Name: "covers", Ask: "Which services does it cover?", Kind: List, Options: []string{"hosting", "support", "training"}},
}}

const contract = "This agreement renews on 31 March 2027 for 14 seats.\n" +
	"Either   party may end it with ninety days' notice.\nIt covers support and hosting."

func contractReply(renews string, seats any, ends string, covers ...string) string {
	b, _ := json.Marshal(map[string]any{"answers": map[string]any{
		"renews": map[string]any{"value": renews, "confidence": 0.9},
		"seats":  map[string]any{"value": seats, "confidence": 0.9},
		"ends":   map[string]any{"value": ends, "confidence": 0.9},
		"covers": map[string]any{"value": covers, "confidence": 0.9},
	}})
	return string(b)
}

// A date is a day, a count a whole number, a span words found in the state
// word for word, and a list one or more of its options; each written one
// way, so asks that say the same agree however they wrote it.
func TestNewAnswerKinds(t *testing.T) {
	m := &seq{replies: []string{
		contractReply("31 March 2027", 14, "Either party may end it", "support", "hosting"),
		contractReply("2027-03-31", "fourteen", "Either party may\nend it", "hosting", "support"),
		contractReply("March 31, 2027", "14", "Either   party may end it", "support", "hosting"),
	}}
	res, err := Decide(context.Background(), renewal, m, contract)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"renews": "2027-03-31", "seats": "14", "ends": "Either party may end it", "covers": "hosting, support"}
	for q, v := range want {
		a, _ := res.Get(q)
		if a.Escalate || a.Value != v || a.Agreement == nil || *a.Agreement != 1 {
			t.Errorf("%s: %+v, want %q agreed by every ask", q, a, v)
		}
	}
	if a, _ := res.Get("covers"); strings.Join(a.Values, "|") != "hosting|support" {
		t.Errorf("the list's options: %v", a.Values)
	}
	// Words not in the state, a list naming what it does not offer, two
	// dates, and a number that is not whole are no answers.
	bad := &seq{replies: []string{contractReply("31 March 2027 or 1 April 2027", 14.5, "the landlord may end it", "catering")}}
	res, _ = Decide(context.Background(), renewal, bad, contract)
	for _, a := range res.Answers {
		if !a.Escalate || a.Value != "" {
			t.Errorf("%s took %q", a.Question, a.Value)
		}
	}
	// No value is no answer, a score or a count of nothing included: read
	// as numbers, they were 0.
	blank := &seq{replies: []string{`{"answers": {"queue": {"value": null, "confidence": 0.9},
	  "angry": {"value": null, "confidence": 0.9}, "urgency": {"value": null, "confidence": 0.9}}}`}}
	res, _ = Decide(context.Background(), triage, blank, ticket)
	for _, a := range res.Answers {
		if !a.Escalate || a.Value != "" {
			t.Errorf("no value for %s was taken as %q", a.Question, a.Value)
		}
	}
	res, _ = Decide(context.Background(), renewal, &seq{replies: []string{`{"answers": {"seats": {"value": null, "confidence": 0.9}}}`}}, contract)
	if a, _ := res.Get("seats"); !a.Escalate || a.Value != "" {
		t.Errorf("no value for a count was taken as %q", a.Value)
	}
	// The state was shown as its words, not as a JSON string.
	if strings.Contains(m.user, `\n`) || !strings.Contains(m.user, "Either   party may end it") {
		t.Errorf("the state was not shown as written:\n%s", m.user)
	}

	for name, d := range map[string]Decider{
		"a date with options":       {Name: "a", Title: "A", Questions: []Question{{Name: "q", Ask: "x", Kind: Date, Options: []string{"a", "b"}}}},
		"a list of one":             {Name: "a", Title: "A", Questions: []Question{{Name: "q", Ask: "x", Kind: List, Options: []string{"a"}}}},
		"a list option with commas": {Name: "a", Title: "A", Questions: []Question{{Name: "q", Ask: "x", Kind: List, Options: []string{"a, b", "c"}}}},
	} {
		if d.Validate() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := renewal.Validate(); err != nil {
		t.Fatal(err)
	}

	// A person answers in the same shapes, written the same way.
	for _, c := range []struct {
		q          string
		given, got string
	}{
		{"renews", "31 March 2027", "2027-03-31"},
		{"seats", "fourteen", "14"},
		{"ends", "  either party,\n with notice ", "either party, with notice"},
		{"covers", "support, hosting", "hosting, support"},
	} {
		q := renewal.Questions[indexOf(renewal, c.q)]
		if got, err := AnswerOf(q, c.given); err != nil || got != c.got {
			t.Errorf("%s answered %q: %q, %v", c.q, c.given, got, err)
		}
	}
	for q, given := range map[string]string{"renews": "soon", "seats": "a few", "covers": "catering", "ends": strings.Repeat("x ", MaxAnswer)} {
		if _, err := AnswerOf(renewal.Questions[indexOf(renewal, q)], given); err == nil {
			t.Errorf("%s took %q", q, given)
		}
	}

	// An evaluation holds the answer to the person's, written the same way.
	rep, err := Evaluate(context.Background(), renewal, &seq{replies: []string{
		contractReply("2027-03-31", 14, "Either party may end it", "support", "hosting")}},
		[]Case{{State: contract, Expect: map[string]string{"renews": "31 March 2027", "seats": "fourteen",
			"ends": "Either party may end it", "covers": "support, hosting"}}})
	if err != nil || rep.AutoRight != 4 {
		t.Errorf("the evaluation: %+v, %v", rep, err)
	}
}

func indexOf(d Decider, name string) int {
	for i, q := range d.Questions {
		if q.Name == name {
			return i
		}
	}
	return -1
}

// A state too long to ask at once is asked in parts when the decider says
// so: every part is asked, a part that does not settle a question says so,
// and the parts that do must agree.
func TestALongStateIsAskedInParts(t *testing.T) {
	d := Decider{Name: "lease", Title: "Lease", Parts: 6, Questions: []Question{
		{Name: "renews", Ask: "When does it renew?", Kind: Date},
		{Name: "ends", Ask: "Who may end it?", Kind: Span}}}
	words := strings.Repeat("nothing about renewal here ", 2000)
	// The words naming who may end it cross the first part's end, where a
	// cut falls between two of them.
	pre := words[:MaxState-12]
	pre = pre[:strings.LastIndexByte(pre, ' ')+1]
	long := pre + "the tenant alone may end it " + words + "It renews on 2027-01-15. " + words
	parts, err := partsOf(d, long)
	if err != nil || len(parts) < 4 {
		t.Fatalf("%d parts: %v", len(parts), err)
	}
	for i, p := range parts {
		if len(p) > MaxState {
			t.Errorf("part %d is %d bytes", i+1, len(p))
		}
	}
	if strings.Contains(parts[0], "the tenant alone may end it") || !strings.Contains(parts[1], "the tenant alone may end it") {
		t.Errorf("the words a cut divides are not whole in the next part")
	}
	m := &byPart{}
	res, err := Decide(context.Background(), d, m, long)
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := res.Get("renews"); a.Escalate || a.Value != "2027-01-15" {
		t.Errorf("the date in one part: %+v", a)
	}
	if a, _ := res.Get("ends"); a.Escalate || a.Value != "the tenant alone may end it" {
		t.Errorf("words a cut divided: %+v", a)
	}
	if m.asks() != len(parts)*3 {
		t.Errorf("%d asks for %d parts of three", m.asks(), len(parts))
	}

	// Two parts that answer differently hand it to a person.
	twice := long + "It renews on 2028-01-15.\n"
	res, _ = Decide(context.Background(), d, &byPart{}, twice)
	if a, _ := res.Get("renews"); !a.Escalate || !strings.Contains(a.Why, "differently") {
		t.Errorf("parts that disagree: %+v", a)
	}
	// A part whose asks gave no usable answer might have been the one that
	// settles it, so a person decides.
	garbled := &byPart{garble: "nothing about renewal here the tenant"}
	res, _ = Decide(context.Background(), d, garbled, long)
	if a, _ := res.Get("renews"); !a.Escalate || !strings.Contains(a.Why, "no usable answer") {
		t.Errorf("a part with no usable answer: %+v", a)
	}
	// Too long for the parts declared, or for a decider that declares none.
	if _, err := partsOf(Decider{Name: "lease", Parts: 3}, long); err == nil {
		t.Error("a state over its parts was taken")
	}
	if _, err := Decide(context.Background(), triage, &byPart{}, long); err == nil {
		t.Error("a decider that declares no parts took a long state")
	}
	// A score is not asked in parts.
	if err := (Decider{Name: "a", Title: "A", Parts: 2, Questions: []Question{{Name: "q", Ask: "x", Kind: Score}}}).Validate(); err == nil {
		t.Error("a score asked in parts was declared")
	}
}

// byPart answers from the part it is shown: a date and the words naming
// who may end it where the part has them, and null where it has not.
type byPart struct {
	mu sync.Mutex
	n  int
	// garble, when set, is words in the first part only, where every ask
	// answers the date with two dates, which is no date.
	garble string
}

func (b *byPart) asks() int { b.mu.Lock(); defer b.mu.Unlock(); return b.n }

func (b *byPart) Name() string { return "by-part" }
func (b *byPart) Complete(_ context.Context, _, user string) (string, error) {
	b.mu.Lock()
	b.n++
	b.mu.Unlock()
	answer := func(v any) map[string]any { return map[string]any{"value": v, "confidence": 0.9} }
	renews, ends := answer(nil), answer(nil)
	for _, d := range []string{"2027-01-15", "2028-01-15"} {
		if strings.Contains(user, "It renews on "+d) {
			renews = answer(d)
		}
	}
	if strings.Contains(user, "the tenant alone may end it") {
		ends = answer("the tenant alone may end it")
	}
	if b.garble != "" && strings.Contains(user, "part 1 of") {
		renews = answer("2027-01-15 or 2027-02-15")
	}
	out, _ := json.Marshal(map[string]any{"answers": map[string]any{"renews": renews, "ends": ends}})
	return marked(user, string(out)), nil
}
