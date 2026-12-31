// SPDX-FileCopyrightText: 2026 Rashik Adhikari
// SPDX-License-Identifier: Apache-2.0

// Package aigov works out what the EU AI Act asks of one AI system, from
// typed answers about it, by code.
//
// AI governance tools ask the same questions this package does and hand the
// answers to a person to turn into a category and a list of duties. That is
// where they go wrong: two people reading the same answers reach different
// categories, the list is kept by hand, and nobody can say afterwards why a
// system was "limited risk". Here the answers are typed (Use), the category
// and the duties follow from them by rules a reader can find (Assess), and the
// same answers always give the same result, so the result can be checked
// again by anybody holding the record.
//
// Two things are never decided here. Whether a use is a practice Article 5
// prohibits needs a lawyer and the facts, so a use that may be one is flagged
// for a person (RiskProhibitedFlagged), not cleared or condemned. And the
// Article 6(3) exception, which takes an Annex III system out of the high-risk
// category, is the provider's documented claim; it is taken only when the
// answers make it and never for a system that profiles people, and the
// documentation it needs is named as a duty.
//
// The law is Regulation (EU) 2024/1689, as amended by Regulation (EU)
// 2026/1744 (the Digital Omnibus on AI), which moved the high-risk duties to 2
// December 2027 for Annex III systems and 2 August 2028 for Annex I. Nothing
// here is legal advice, and the package says so where its result is shown.
package aigov

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// Role is the organisation's role for a system under the Act.
type Role string

// The roles, as Article 3 defines them.
const (
	Provider    Role = "provider"
	Deployer    Role = "deployer"
	Importer    Role = "importer"
	Distributor Role = "distributor"
)

// Roles lists them.
func Roles() []string {
	return []string{string(Provider), string(Deployer), string(Importer), string(Distributor)}
}

// Risk is the category of duties a system falls under.
type Risk string

// The categories. RiskProhibitedFlagged is a use that may be prohibited,
// waiting for a person; it is never "prohibited", because code does not
// decide that.
const (
	RiskProhibitedFlagged Risk = "prohibited-flagged"
	RiskHigh              Risk = "high-risk"
	RiskTransparency      Risk = "transparency"
	RiskOther             Risk = "other"
)

// Risks lists them, most serious first.
func Risks() []string {
	return []string{string(RiskProhibitedFlagged), string(RiskHigh), string(RiskTransparency), string(RiskOther)}
}

// Use is one typed answer about a system: what it does, where, for whom.
// Its prefix says which part of the Act asks.
type Use string

// Article 5: practices that may be prohibited.
const (
	Manipulation            Use = "art5:manipulation"
	ExploitsVulnerability   Use = "art5:vulnerability"
	SocialScoring           Use = "art5:social-scoring"
	CrimePrediction         Use = "art5:crime-prediction"
	FacialScraping          Use = "art5:facial-scraping"
	EmotionAtWorkOrSchool   Use = "art5:emotion-at-work-or-school"
	SensitiveCategorisation Use = "art5:sensitive-categorisation"
	RealTimeIdentification  Use = "art5:real-time-identification"
)

// Article 6(1) and Annex I: a safety component of a regulated product.
const SafetyComponent Use = "annex1:safety-component"

// Article 6(2) and Annex III: the areas where a system is high-risk.
const (
	Biometrics             Use = "annex3:biometrics"
	CriticalInfrastructure Use = "annex3:critical-infrastructure"
	Education              Use = "annex3:education"
	Employment             Use = "annex3:employment"
	EssentialServices      Use = "annex3:essential-services"
	CreditOrInsurance      Use = "annex3:credit-or-insurance"
	LawEnforcement         Use = "annex3:law-enforcement"
	Migration              Use = "annex3:migration"
	JusticeOrElections     Use = "annex3:justice-or-elections"
)

// Article 6(3): the exception, and what rules it out.
const (
	// NarrowTask is a system in an Annex III area that only performs a
	// narrow procedural task, improves the result of work a person already
	// did, detects patterns without replacing a person's assessment, or
	// prepares an assessment; the provider documents that it is so.
	NarrowTask Use = "art6.3:narrow-task"
	// Profiling is a system that profiles people. Article 6(3) never applies
	// to one.
	Profiling Use = "art6.3:profiling"
)

// Article 50: transparency.
const (
	TalksToPeople      Use = "art50:talks-to-people"
	GeneratesContent   Use = "art50:generates-content"
	EmotionRecognition Use = "art50:emotion-recognition"
	DeepFake           Use = "art50:deep-fake"
	PublicInterestText Use = "art50:public-interest-text"
)

// Where and how it is used.
const (
	// OwnUse is a system the organisation itself uses: an agent it declared
	// and runs is put into service for its own use, so it is both the
	// provider and a deployer of it.
	OwnUse Use = "context:own-use"
	// PublicAuthority is a deployer that is a public authority (Articles
	// 26(8) and 27).
	PublicAuthority Use = "context:public-authority"
	// PublicService is a deployer that is a private body providing a
	// public service (Article 27).
	PublicService Use = "context:public-service"
	// AtWork is a system used at the workplace (Article 26(7)).
	AtWork Use = "context:at-work"
	// DecidesAboutPeople is a system whose output a decision about a
	// person rests on (Articles 26(11) and 86).
	DecidesAboutPeople Use = "context:decides-about-people"
)

// Article 25: when a deployer, importer or distributor becomes the provider
// of a high-risk system.
const (
	OwnName    Use = "art25:own-name"
	Modified   Use = "art25:substantially-modified"
	Repurposed Use = "art25:repurposed"
)

// question is one Use with the question a person answers to give it.
type question struct {
	Use Use
	Ask string
}

// questions is every Use, in the order a person is asked them.
var questions = []question{
	{OwnUse, "Does your organisation use it itself?"},
	{TalksToPeople, "Does it talk with people, in writing or by voice?"},
	{GeneratesContent, "Does it generate or change text, images, audio or video?"},
	{DeepFake, "Does it make images, audio or video that look like real people, places or events?"},
	{PublicInterestText, "Does it write text published to inform the public on matters of public interest?"},
	{EmotionRecognition, "Does it recognise emotions or sort people into categories by their biometric data?"},
	{AtWork, "Is it used at work, on or about the people who work for you?"},
	{DecidesAboutPeople, "Does a decision about a person rest on what it produces?"},
	{PublicAuthority, "Are you a public authority?"},
	{PublicService, "Are you a private organisation providing a public service?"},
	{Biometrics, "Does it identify people remotely, or categorise them, by their biometric data?"},
	{CriticalInfrastructure, "Is it a safety component in running critical infrastructure (traffic, water, gas, heating, electricity, digital infrastructure)?"},
	{Education, "Does it decide admission, assess learning, or watch students in tests?"},
	{Employment, "Does it recruit, select, promote, dismiss, allocate work to or monitor workers?"},
	{EssentialServices, "Does it decide public benefits or services, or triage emergency calls?"},
	{CreditOrInsurance, "Does it assess creditworthiness, or price life or health insurance?"},
	{LawEnforcement, "Is it used by or for law enforcement?"},
	{Migration, "Is it used for migration, asylum or border control?"},
	{JusticeOrElections, "Does it assist a court, or could it influence an election or how people vote?"},
	{SafetyComponent, "Is it a safety component of a product under EU product-safety law (machinery, toys, medical devices, vehicles and the like)?"},
	{NarrowTask, "In that area, does it only do a narrow procedural task, improve work a person already did, spot patterns without replacing a person's judgement, or prepare an assessment?"},
	{Profiling, "Does it profile people: evaluate their work, finances, health, preferences, behaviour, location or movements?"},
	{OwnName, "Do you put your name or trademark on a high-risk system somebody else made?"},
	{Modified, "Have you substantially modified a high-risk system somebody else made?"},
	{Repurposed, "Have you changed the purpose of a system so that it becomes high-risk?"},
	{Manipulation, "Could it use subliminal, manipulative or deceptive techniques that distort what people decide?"},
	{ExploitsVulnerability, "Could it exploit people's age, disability or social or economic situation?"},
	{SocialScoring, "Does it score people by their social behaviour or personal traits, leading to unfair treatment?"},
	{CrimePrediction, "Does it predict that a person will commit a crime from profiling or personality alone?"},
	{FacialScraping, "Does it build facial recognition databases by scraping images from the internet or CCTV?"},
	{EmotionAtWorkOrSchool, "Does it infer the emotions of people at work or in education, other than for medical or safety reasons?"},
	{SensitiveCategorisation, "Does it infer race, political opinions, union membership, beliefs, sex life or orientation from biometric data?"},
	{RealTimeIdentification, "Does it identify people remotely and in real time in public spaces for law enforcement?"},
}

// Uses lists every Use, in the order a person is asked them.
func Uses() []string {
	out := make([]string, len(questions))
	for i, q := range questions {
		out[i] = string(q.Use)
	}
	return out
}

// Question is what a person is asked to give a Use, or "" for none.
func Question(u Use) string {
	for _, q := range questions {
		if q.Use == u {
			return q.Ask
		}
	}
	return ""
}

// Known reports whether u is a Use.
func Known(u Use) bool { return Question(u) != "" }

func (u Use) part() string {
	part, _, _ := strings.Cut(string(u), ":")
	return part
}

// The dates the duties apply from.
var (
	// Articles 4 and 5.
	FromFeb2025 = time.Date(2025, time.February, 2, 0, 0, 0, 0, time.UTC)
	// Article 50.
	FromAug2026 = time.Date(2026, time.August, 2, 0, 0, 0, 0, time.UTC)
	// High-risk duties for Annex III systems, as Regulation (EU) 2026/1744
	// moved them.
	FromDec2027 = time.Date(2027, time.December, 2, 0, 0, 0, 0, time.UTC)
	// High-risk duties for Annex I systems, likewise.
	FromAug2028 = time.Date(2028, time.August, 2, 0, 0, 0, 0, time.UTC)
)

// Obligation is one duty the Act puts on the organisation for a system.
type Obligation struct {
	// Ref is the article, as "Art. 26(6)".
	Ref string `json:"ref"`
	// Duty is what it asks, in plain words.
	Duty string `json:"duty"`
	// As is the role the duty falls on the organisation as.
	As Role `json:"as"`
	// From is when it applies.
	From time.Time `json:"from"`
	// Quilzo is what Quilzo does toward it for an agent Quilzo runs; empty
	// where the duty is the organisation's alone, and for a system that
	// runs elsewhere.
	Quilzo string `json:"quilzo,omitempty"`
}

// Applies reports whether the duty applies at now.
func (o Obligation) Applies(now time.Time) bool { return !now.Before(o.From) }

// Assessment is what follows from the answers.
type Assessment struct {
	Risk Risk `json:"risk"`
	// Roles are the roles the organisation holds for it: the one declared,
	// a provider's too where Article 25 makes it one, and a deployer's where
	// it uses the system itself.
	Roles []Role `json:"roles"`
	// Obligations are the duties, in the order of the Act.
	Obligations []Obligation `json:"obligations"`
	// Flags are what a person has to decide, and that code does not.
	Flags []string `json:"flags,omitempty"`
	// Why says how the category was reached, a sentence a reader can check
	// against the answers.
	Why string `json:"why"`
}

// Disclaimer is said wherever an assessment is shown.
const Disclaimer = "Worked out by rules from the answers given, under Regulation (EU) 2024/1689 as amended by " +
	"Regulation (EU) 2026/1744. It is not legal advice; a person decides what is flagged."

// Assess works out the category and duties for a system the organisation
// holds role for, given the answers. here says the system is an agent this
// instance runs, so what Quilzo does toward each duty is said.
func Assess(role Role, uses []Use, here bool) (Assessment, error) {
	if !slices.Contains([]Role{Provider, Deployer, Importer, Distributor}, role) {
		return Assessment{}, fmt.Errorf("%q is not a role under the Act; it is one of %s", role, strings.Join(Roles(), ", "))
	}
	has := map[Use]bool{}
	for _, u := range uses {
		if !Known(u) {
			return Assessment{}, fmt.Errorf("%q is not an answer this assessment knows", u)
		}
		has[u] = true
	}
	if here {
		has[OwnUse] = true
	}
	var a Assessment

	var prohibited []string
	for _, q := range questions {
		if q.Use.part() == "art5" && has[q.Use] {
			prohibited = append(prohibited, strings.TrimPrefix(string(q.Use), "art5:"))
		}
	}
	var areas []string
	for _, q := range questions {
		if q.Use.part() == "annex3" && has[q.Use] {
			areas = append(areas, strings.TrimPrefix(string(q.Use), "annex3:"))
		}
	}
	transparency := has[TalksToPeople] || has[GeneratesContent] || has[EmotionRecognition] || has[DeepFake] || has[PublicInterestText]
	exempt := len(areas) > 0 && has[NarrowTask] && !has[Profiling]
	highFrom := FromDec2027
	// Some duties are only for Annex III systems, and some of those not
	// for critical infrastructure (point 2 of Annex III).
	var annex3, beyondInfrastructure bool

	switch {
	case len(prohibited) > 0:
		a.Risk = RiskProhibitedFlagged
		a.Why = "an answer describes a practice Article 5 may prohibit (" + strings.Join(prohibited, ", ") + ")"
		a.Flags = append(a.Flags, "A person with the facts and legal advice decides whether this use is prohibited under Article 5, "+
			"which has applied since 2 February 2025. Until then it does not go live.")
	case has[SafetyComponent]:
		a.Risk, highFrom = RiskHigh, FromAug2028
		a.Why = "it is a safety component of a product under the legislation in Annex I (Article 6(1))"
	case len(areas) > 0 && !exempt:
		a.Risk, annex3 = RiskHigh, true
		beyondInfrastructure = len(areas) > 1 || areas[0] != "critical-infrastructure"
		a.Why = "it is used in an area Annex III lists (" + strings.Join(areas, ", ") + ")"
		if has[NarrowTask] && has[Profiling] {
			a.Why += ", and profiles people, so the Article 6(3) exception cannot apply"
		}
	case transparency:
		a.Risk = RiskTransparency
		a.Why = "it talks with people or makes content, which Article 50 covers"
	default:
		a.Risk = RiskOther
		a.Why = "none of the answers puts it in a category with duties of its own"
	}
	if exempt && a.Risk != RiskProhibitedFlagged {
		a.Why += "; it is in an Annex III area (" + strings.Join(areas, ", ") + ") but taken out of the high-risk category " +
			"by Article 6(3), as it only does a narrow task and does not profile people"
		a.Flags = append(a.Flags, "The Article 6(3) exception holds only on the provider's documented assessment, made before the "+
			"system is placed on the market or put into service, and the system is still registered (Articles 6(4) and 49(2)).")
	}

	// The roles. Article 25 makes a deployer, importer or distributor the
	// provider of a high-risk system it puts its name on, substantially
	// modifies, or repurposes into one.
	roles := []Role{role}
	if role != Provider && (a.Risk == RiskHigh || has[Repurposed]) && (has[OwnName] || has[Modified] || has[Repurposed]) {
		roles = append(roles, Provider)
		a.Flags = append(a.Flags, "Article 25 makes you the provider of this system: the provider's duties are yours, "+
			"and the original provider's end with what you changed.")
	}
	if has[OwnUse] && !slices.Contains(roles, Deployer) {
		roles = append(roles, Deployer)
	}
	a.Roles = roles
	is := func(r Role) bool { return slices.Contains(roles, r) }

	add := func(ref, duty string, as Role, from time.Time, quilzo string) {
		o := Obligation{Ref: ref, Duty: duty, As: as, From: from}
		if here {
			o.Quilzo = quilzo
		}
		a.Obligations = append(a.Obligations, o)
	}
	first := roles[0]
	add("Art. 4", "Take measures so the staff who operate and use it have enough AI literacy", first, FromFeb2025,
		"names who answers for each agent and who approved it; the training is yours")
	if a.Risk == RiskProhibitedFlagged {
		add("Art. 5", "Do not place on the market, put into service or use a prohibited practice", first, FromFeb2025,
			"keeps it from going live until a person decides")
	}

	if a.Risk == RiskHigh {
		if is(Provider) {
			add("Art. 9", "A risk management system, run for the system's whole life", Provider, highFrom, "")
			add("Art. 10", "Data governance for the data it is trained, validated and tested on", Provider, highFrom, "")
			add("Art. 11", "Technical documentation, drawn up before it is placed on the market or put into service", Provider, highFrom,
				"keeps the agent's declaration, every change to it, and who approved each, in the signed record")
			add("Art. 12", "Logs recorded automatically over its life", Provider, highFrom,
				"records every run, action, refusal and approval in a signed, hash-chained log")
			add("Art. 13", "Instructions for use that let deployers understand and use it", Provider, highFrom, "")
			add("Art. 14", "Designed for effective human oversight, with a way to stop it", Provider, highFrom,
				"stops actions the declaration says ask first, and lets a person stop a run or suspend the agent")
			add("Art. 15", "Accuracy, robustness and cybersecurity, declared and kept", Provider, highFrom,
				"enforces the declaration outside the model, marks a run that read untrusted text, and refuses sending private data out after it")
			add("Art. 17", "A quality management system", Provider, highFrom, "")
			add("Art. 43", "A conformity assessment before it is placed on the market or put into service", Provider, highFrom, "")
			add("Art. 47, 48", "An EU declaration of conformity and the CE marking", Provider, highFrom, "")
			if beyondInfrastructure {
				add("Art. 49(1)", "Registered in the EU database before it is placed on the market or put into service", Provider, highFrom, "")
			} else if annex3 {
				add("Art. 49(5)", "Registered at national level before it is placed on the market or put into service", Provider, highFrom, "")
			}
			add("Art. 72", "Post-market monitoring", Provider, highFrom, "keeps what each run did, for monitoring")
			add("Art. 73", "Serious incidents reported to the market surveillance authority", Provider, highFrom, "")
		}
		if is(Importer) {
			add("Art. 23", "Check the provider's conformity assessment, documentation and marking before placing it on the market", Importer, highFrom, "")
		}
		if is(Distributor) {
			add("Art. 24", "Check the marking, declaration and instructions before making it available", Distributor, highFrom, "")
		}
		if is(Deployer) {
			add("Art. 26(1)", "Use it in accordance with its instructions for use", Deployer, highFrom,
				"holds every agent to its declaration at one gate")
			add("Art. 26(2)", "Human oversight by people with the competence, training and authority for it", Deployer, highFrom,
				"names a sponsor for each agent, who must still have access for it to run")
			add("Art. 26(4)", "Input data relevant and representative, as far as you control it", Deployer, highFrom, "")
			add("Art. 26(5)", "Monitor it, and suspend it and tell the provider when it presents a risk", Deployer, highFrom,
				"suspends an agent at once when its go-live decision is suspended")
			add("Art. 26(6)", "Keep the logs it generates for at least six months", Deployer, highFrom,
				"keeps the signed log without end, and no setting shortens it")
			if has[AtWork] {
				add("Art. 26(7)", "Tell workers and their representatives before putting it to use at work", Deployer, highFrom, "")
			}
			if has[PublicAuthority] && annex3 {
				add("Art. 26(8), 49(3)", "As a public authority, register your use of it in the EU database before using it", Deployer, highFrom, "")
			}
			if has[DecidesAboutPeople] && annex3 {
				add("Art. 26(11)", "Tell people that a high-risk system decides, or helps decide, about them", Deployer, highFrom, "")
				if beyondInfrastructure {
					add("Art. 86", "Give a person affected by a decision a clear explanation of the system's role in it", Deployer, highFrom,
						"keeps what each run read and cited, which an explanation can be built from")
				}
			}
			if annex3 && ((has[PublicAuthority] || has[PublicService]) && beyondInfrastructure || has[CreditOrInsurance]) {
				add("Art. 27", "A fundamental rights impact assessment before first use", Deployer, highFrom, "")
			}
		}
	}

	if is(Provider) && has[TalksToPeople] {
		add("Art. 50(1)", "People are told they are talking with an AI system, unless it is obvious", Provider, FromAug2026,
			"chatbots and agents that answer visitors say so in their first reply")
	}
	if is(Provider) && has[GeneratesContent] {
		add("Art. 50(2)", "What it generates is marked, machine-readably, as made by AI", Provider, FromAug2026,
			"marks what agents write in the page's metadata and its signed provenance")
	}
	if is(Deployer) && has[EmotionRecognition] {
		add("Art. 50(3)", "People exposed to emotion recognition or biometric categorisation are told", Deployer, FromAug2026, "")
	}
	if is(Deployer) && has[DeepFake] {
		add("Art. 50(4)", "Deep fakes are disclosed as artificially generated or manipulated", Deployer, FromAug2026, "")
	}
	if is(Deployer) && has[PublicInterestText] {
		add("Art. 50(4)", "Text published to inform the public is disclosed as AI-generated, unless a person reviewed it and answers for it", Deployer, FromAug2026,
			"publishing waits for a person, who answers for what is published")
	}
	return a, nil
}

// Sorted is uses deduplicated and in the order a person is asked them, so
// two records with the same answers hold the same list.
func Sorted(uses []Use) []Use {
	order := map[Use]int{}
	for i, q := range questions {
		order[q.Use] = i
	}
	seen := map[Use]bool{}
	var out []Use
	for _, u := range uses {
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		oi, iok := order[out[i]]
		oj, jok := order[out[j]]
		if iok != jok {
			return iok
		}
		if oi != oj {
			return oi < oj
		}
		return out[i] < out[j]
	})
	return out
}
