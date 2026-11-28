package grammar

import (
	"strings"
	"testing"

	"golem/internal/memory"
)

// Speak renders an answer's surface from the tongue's data, not from literals:
// a given referent takes the tongue's pronoun, a definite one its article,
// coordinated co-arguments its coordinator. English reads "It chased the cat
// and the mouse"; Turkish carries its own pronoun and coordinator and no
// English article, the surface words all read from the seed.
func TestSpeakRendersSurfaceFromData(t *testing.T) {
	p := Builtin()
	en, ok := p.Speak("en", Meaning{
		Relation: Term{Phrase: "chase"},
		Roles: map[string]Term{
			"agent":   {Given: true},
			"patient": {Phrase: "cat", With: []string{"mouse"}, Definite: true},
		}, Past: true})
	if !ok || en != "It chased the cat and the mouse." {
		t.Fatalf("english surface should come from data: %q (%v)", en, ok)
	}
	tr, ok := p.Speak("tr", Meaning{
		Relation: Term{Phrase: "kovala"},
		Roles: map[string]Term{
			"agent":   {Phrase: "köpek", Definite: true},
			"patient": {Phrase: "kedi", With: []string{"fare"}, Definite: true},
		}, Past: true})
	if !ok {
		t.Fatal("turkish should speak")
	}
	if strings.Contains(tr, " the ") || strings.Contains(tr, " and ") {
		t.Fatalf("turkish should carry no english article or coordinator: %q", tr)
	}
	if !strings.Contains(tr, "ve") {
		t.Fatalf("turkish should coordinate with its own word: %q", tr)
	}
}

// A Turkish clause is rendered with Turkish morphology: the definite object
// takes the accusative ("kedi" -> "kediyi"), the verb conjugates to the past
// ("kovala" -> "kovaladı"), and the verb closes the clause. The subject stays
// nominative. The verb here is one the curriculum never spelled, so it runs the
// regular paradigm.
func TestSpeakTurkishCasesAndConjugates(t *testing.T) {
	p := Builtin()
	tr, ok := p.Speak("tr", Meaning{
		Relation: Term{Phrase: "kovala"},
		Roles: map[string]Term{
			"agent":   {Phrase: "köpek", Definite: true},
			"patient": {Phrase: "kedi", Definite: true},
		}, Past: true})
	if !ok || tr != "Köpek kediyi kovaladı." {
		t.Fatalf("turkish clause should case the object and conjugate the verb: %q", tr)
	}
}

// A denied proposition speaks through the same construction, the negative
// formed by each tongue's morphology: English do-support ("did not chase") and
// the Turkish negative suffix folded into the conjugation ("kovalamadı"). The
// negation is the meaning's, so one flag drives both tongues.
func TestSpeakRendersNegation(t *testing.T) {
	p := Builtin()
	en, ok := p.Speak("en", Meaning{
		Relation: Term{Phrase: "chase"},
		Roles: map[string]Term{
			"agent":   {Phrase: "the dog"},
			"patient": {Phrase: "the cat"},
		}, Past: true, Negate: true})
	if !ok || en != "The dog did not chase the cat." {
		t.Fatalf("english denial should use do-support: %q", en)
	}
	tr, ok := p.Speak("tr", Meaning{
		Relation: Term{Phrase: "kovala"},
		Roles: map[string]Term{
			"agent":   {Phrase: "köpek", Definite: true},
			"patient": {Phrase: "kedi", Definite: true},
		}, Past: true, Negate: true})
	if !ok || tr != "Köpek kediyi kovalamadı." {
		t.Fatalf("turkish denial should suffix the negative onto the verb: %q", tr)
	}
}

// Turkish consonant softening round-trips a stop-final stem through the
// accusative. Generation voices "köpek" to "köpeği" for the definite object,
// and comprehension hardens it back so a köpek-as-object clause grounds the
// dog. A vowel-final object keeps its buffer y ("kediyi"), unchanged.
func TestTurkishAccusativeSofteningRoundTrip(t *testing.T) {
	p := Builtin()
	tr, ok := p.Speak("tr", Meaning{
		Relation: Term{Phrase: "kovala"},
		Roles: map[string]Term{
			"agent":   {Phrase: "kedi", Definite: true},
			"patient": {Phrase: "köpek", Definite: true},
		}, Past: true})
	if !ok || tr != "Kedi köpeği kovaladı." {
		t.Fatalf("the stop-final object should soften to köpeği: %q", tr)
	}
	dog := &memory.Fragment{ID: 1, Content: "köpek"}
	kedi := &memory.Fragment{ID: 2, Content: "kedi"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "köpek":
			return dog
		case "kedi":
			return kedi
		}
		return nil
	}
	m, ok := p.Comprehend("tr", "kedi köpeği kovaladı", resolve, nil)
	if !ok {
		t.Fatal("the clause should comprehend")
	}
	if m.Roles["agent"].Concept != kedi {
		t.Fatalf("kedi should be the agent: %+v", m.Roles["agent"])
	}
	if m.Roles["patient"].Concept != dog {
		t.Fatalf("köpeği should harden to köpek and ground the dog: %+v", m.Roles["patient"])
	}
}

// Tokenizing for the lexicon filters the utterance tongue's closed class, not
// only English: the Turkish question particle "mı" is kept out of the content
// words so it is never minted as a noun, while the open-class words stay.
func TestContentTokensFilterTongueFunctionWords(t *testing.T) {
	p := Builtin()
	got := p.ContentTokensLang("tr", "köpek kediyi kovaladı mı")
	köpek := false
	for _, tok := range got {
		if tok == "mı" {
			t.Fatalf("the Turkish particle mı should be filtered: %v", got)
		}
		if tok == "köpek" {
			köpek = true
		}
	}
	if !köpek {
		t.Fatalf("an open-class word should survive tokenizing: %v", got)
	}
}

// The transitive construction runs meaning to form: a proposition of a
// relation over an agent and a patient lays out in the language's word
// order and the verb is conjugated by the morphology engine, so the brain
// can say a chasing it has in mind.
func TestSpeakTransitive(t *testing.T) {
	p := Builtin()
	m := Meaning{
		Relation: Term{Phrase: "chase"},
		Roles: map[string]Term{
			"agent":   {Phrase: "the dog"},
			"patient": {Phrase: "the cat"},
		},
		Past: true,
	}
	got, ok := p.Speak("en", m)
	if !ok || got != "The dog chased the cat." {
		t.Fatalf("the transitive should speak past SVO: got %q ok %v", got, ok)
	}
}

// The intransitive construction binds an agent and no patient, so a
// one-place relation speaks through the same engine: agreement still flows
// from the subject's number.
func TestSpeakIntransitive(t *testing.T) {
	p := Builtin()
	m := Meaning{
		Relation: Term{Phrase: "sleep"},
		Roles:    map[string]Term{"agent": {Phrase: "the dog"}},
	}
	got, ok := p.Speak("en", m)
	if !ok || got != "The dog sleeps." {
		t.Fatalf("the intransitive should agree in the present: got %q ok %v", got, ok)
	}
}

// Word order is data, not code: editing the order parameter to verb-final
// reorders the same construction to SOV with no change to the engine, the
// claim that one construction speaks several tongues.
func TestSpeakWordOrderIsData(t *testing.T) {
	seed := Curriculum()
	for i := range seed {
		if seed[i].Key == "order:en" {
			seed[i].Value = "sov"
		}
	}
	p := Compile(seed, nil).SetArgConstructions(Constructions())
	m := Meaning{
		Relation: Term{Phrase: "chase"},
		Roles: map[string]Term{
			"agent":   {Phrase: "the dog"},
			"patient": {Phrase: "the cat"},
		},
		Past: true,
	}
	got, ok := p.Speak("en", m)
	if !ok || got != "The dog the cat chased." {
		t.Fatalf("verb-final order should close the clause with the verb: got %q ok %v", got, ok)
	}
}

// A meaning no construction binds fails cleanly, so the caller can fall
// back to the procedural realizer rather than speak a broken clause.
func TestSpeakFailsClean(t *testing.T) {
	p := Builtin()
	if _, ok := p.Speak("en", Meaning{Relation: Term{Phrase: "chase"}}); ok {
		t.Fatal("a meaning with no bound roles should not match a construction")
	}
	if _, ok := p.Speak("xx", Meaning{Relation: Term{Phrase: "chase"},
		Roles: map[string]Term{"agent": {Phrase: "the dog"}}}); ok {
		t.Fatal("a language with no argument constructions should fail to the fallback")
	}
}

// The transitive construction runs form to meaning, the engine reversed: a
// told "a dog chased a cat" binds the chaser and the chased into the roles
// and recovers the relation's lemma and tense, the meaning the brain can
// then write down.
func TestComprehendTransitive(t *testing.T) {
	p := Builtin()
	dog := &memory.Fragment{ID: 1, Content: "dog"}
	cat := &memory.Fragment{ID: 2, Content: "cat"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "dog":
			return dog
		case "cat":
			return cat
		}
		return nil
	}
	m, ok := p.Comprehend("en", "a dog chased a cat", resolve, nil)
	if !ok {
		t.Fatal("the transitive clause should comprehend")
	}
	if m.Roles["agent"].Concept != dog {
		t.Fatalf("the dog should be the agent: %+v", m.Roles["agent"])
	}
	if m.Roles["patient"].Concept != cat {
		t.Fatalf("the cat should be the patient: %+v", m.Roles["patient"])
	}
	if m.Relation.Phrase != "chase" {
		t.Fatalf("the relation should lemmatize to chase: %q", m.Relation.Phrase)
	}
	if !m.Past {
		t.Fatal("the past inflection should read as a settled clause")
	}
}

// A multi-word noun phrase still binds, the determiners marking where the
// agent ends and the patient begins, so an adjective rides along into the
// role's phrase.
// The construction-traversal reading of a copular question matches the coded parser: "is a cat an
// animal" is a yes/no question predicating "be", the inverted subject (cat) the patient and the
// complement (animal) the agent, the way the post-verb role assignment fills them.
func TestComprehendCopularQuestionMatchesParse(t *testing.T) {
	p := Builtin()
	cat := &memory.Fragment{ID: 1, Content: "cat"}
	animal := &memory.Fragment{ID: 2, Content: "animal"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "cat":
			return cat
		case "animal":
			return animal
		}
		return nil
	}
	coded := p.Parse("is a cat an animal", resolve)
	walked, ok := p.comprehendCopularQuestion("en", "is a cat an animal", resolve)
	if !ok {
		t.Fatal("the traversal should read the copular question")
	}
	if walked.Force != ForceQuestion || coded.Force != ForceQuestion {
		t.Fatalf("both should be questions: walked %v coded %v", walked.Force, coded.Force)
	}
	if walked.Action.Phrase != "be" || coded.Action.Phrase != "be" {
		t.Fatalf("both should predicate be: walked %q coded %q", walked.Action.Phrase, coded.Action.Phrase)
	}
	same := func(a, b Term) bool {
		if a.Concept == nil || b.Concept == nil {
			return a.Concept == b.Concept
		}
		return a.Concept.ID == b.Concept.ID
	}
	if !same(walked.Agent, coded.Agent) || !same(walked.Patient, coded.Patient) {
		t.Fatalf("roles should match the coded reading: walked agent=%v patient=%v vs coded agent=%v patient=%v",
			walked.Agent.Concept, walked.Patient.Concept, coded.Agent.Concept, coded.Patient.Concept)
	}
	if walked.Patient.Concept != cat || walked.Agent.Concept != animal {
		t.Fatalf("the member (cat) should be the patient and the category (animal) the agent: %+v", walked)
	}
}

// The construction-traversal recognition of a wh role-question matches the coded parser: a
// wh-fronted question ("who chased the cat", "what did the dog chase") reads as a question of that
// interrogative. The verb and the known argument are the planner's token walk, so the frame's job
// here is the recognition (force and interrogative).
func TestComprehendWhQuestionMatchesParse(t *testing.T) {
	p := Builtin()
	resolve := func(string) *memory.Fragment { return nil }
	for _, c := range []struct{ in, wh string }{
		{"who chased the cat", "who"},
		{"what did the dog chase", "what"},
	} {
		coded := p.Parse(c.in, resolve)
		walked, ok := p.comprehendWhQuestion("en", c.in, resolve)
		if !ok {
			t.Fatalf("%q: the traversal should read the wh question", c.in)
		}
		if walked.Force != ForceQuestion || coded.Force != ForceQuestion {
			t.Fatalf("%q: both should be questions: walked %v coded %v", c.in, walked.Force, coded.Force)
		}
		if walked.Wh != c.wh || coded.Wh != c.wh {
			t.Fatalf("%q: interrogative should be %q: walked %q coded %q", c.in, c.wh, walked.Wh, coded.Wh)
		}
		if walked.Action.Phrase != coded.Action.Phrase {
			t.Fatalf("%q: predicate should match: walked %q coded %q", c.in, walked.Action.Phrase, coded.Action.Phrase)
		}
	}
	// A copula wh is the definition question, declined to the coded path.
	if _, ok := p.comprehendWhQuestion("en", "what is a cat", resolve); ok {
		t.Fatal("a copula wh should be declined")
	}
}

// The construction-traversal recognition of an asked comparison matches the coded parser across both
// tongues and the analytic forms: the relation fills the predicate, the subject the agent, and the
// standard the patient, with "less" inverting the pair. The bare statement comparison is declined to
// the statement path, so only the inverted (asked) form reads as a question.
func TestComprehendComparativeQuestionMatchesParse(t *testing.T) {
	p := Builtin()
	frag := map[string]*memory.Fragment{
		"cat": {ID: 1, Content: "cat"}, "mouse": {ID: 2, Content: "mouse"}, "dog": {ID: 3, Content: "dog"},
		"kedi": {ID: 4, Content: "kedi"}, "fare": {ID: 5, Content: "fare"},
	}
	resolve := func(s string) *memory.Fragment { return frag[s] }
	same := func(a, b Term) bool {
		if a.Concept == nil || b.Concept == nil {
			return a.Concept == b.Concept
		}
		return a.Concept.ID == b.Concept.ID
	}
	for _, c := range []struct {
		lang, in, rel string
		agent, std    *memory.Fragment
	}{
		{"en", "is the cat bigger than the mouse", "bigger", frag["cat"], frag["mouse"]},
		{"en", "is the cat more clever than the dog", "more clever", frag["cat"], frag["dog"]},
		{"en", "is the cat less big than the mouse", "less big", frag["cat"], frag["mouse"]}, // raw token; the daemon flips the sign
		{"tr", "kedi fareden büyük mü", "büyük", frag["kedi"], frag["fare"]},
		{"tr", "kedi fareden daha büyük mü", "büyük", frag["kedi"], frag["fare"]},
	} {
		coded := p.ParseHint(c.in, c.lang, resolve)
		walked, ok := p.comprehendComparativeQuestion(c.lang, c.in, resolve)
		if !ok {
			t.Fatalf("%q: the traversal should read the comparison question", c.in)
		}
		if walked.Force != ForceQuestion || coded.Force != ForceQuestion {
			t.Fatalf("%q: both should be questions: walked %v coded %v", c.in, walked.Force, coded.Force)
		}
		if !walked.Comparative || !coded.Comparative {
			t.Fatalf("%q: both should be comparative: walked %v coded %v", c.in, walked.Comparative, coded.Comparative)
		}
		if walked.Action.Phrase != c.rel || coded.Action.Phrase != c.rel {
			t.Fatalf("%q: relation should be %q: walked %q coded %q", c.in, c.rel, walked.Action.Phrase, coded.Action.Phrase)
		}
		if !same(walked.Agent, coded.Agent) || !same(walked.Patient, coded.Patient) {
			t.Fatalf("%q: roles should match the coded reading: walked agent=%v patient=%v vs coded agent=%v patient=%v",
				c.in, walked.Agent.Concept, walked.Patient.Concept, coded.Agent.Concept, coded.Patient.Concept)
		}
		if walked.Agent.Concept != c.agent || walked.Patient.Concept != c.std {
			t.Fatalf("%q: subject should be the agent and standard the patient: %+v", c.in, walked)
		}
	}
	// The bare statement comparison is declined; only the asked (inverted) form is a question.
	for _, c := range []struct{ lang, text string }{
		{"en", "the cat is bigger than the mouse"},
		{"tr", "kedi fareden büyük"},
	} {
		if _, ok := p.comprehendComparativeQuestion(c.lang, c.text, resolve); ok {
			t.Fatalf("%q: the statement comparison should be declined", c.text)
		}
	}
}

// The construction-traversal recognition of a degree question ("how much bigger is the lion than the
// mouse") matches the coded parser: it reads as both comparative and magnitude, the relation in the
// predicate, the subject the agent, the standard the patient. A plain comparison and a degree clause
// missing its standard are declined.
func TestComprehendMagnitudeQuestionMatchesParse(t *testing.T) {
	p := Builtin()
	lion := &memory.Fragment{ID: 1, Content: "lion"}
	mouse := &memory.Fragment{ID: 2, Content: "mouse"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "lion":
			return lion
		case "mouse":
			return mouse
		}
		return nil
	}
	const in = "how much bigger is the lion than the mouse"
	coded := p.ParseHint(in, "en", resolve)
	walked, ok := p.comprehendMagnitudeQuestion("en", in, resolve)
	if !ok {
		t.Fatalf("%q: the traversal should read the degree question", in)
	}
	if walked.Force != ForceQuestion || coded.Force != ForceQuestion {
		t.Fatalf("%q: both should be questions: walked %v coded %v", in, walked.Force, coded.Force)
	}
	if !walked.Magnitude || !coded.Magnitude || !walked.Comparative || !coded.Comparative {
		t.Fatalf("%q: both should be comparative+magnitude: walked %+v coded %+v", in, walked, coded)
	}
	if walked.Action.Phrase != coded.Action.Phrase || walked.Action.Phrase != "bigger" {
		t.Fatalf("%q: relation should be bigger: walked %q coded %q", in, walked.Action.Phrase, coded.Action.Phrase)
	}
	if walked.Agent.Concept != lion || walked.Patient.Concept != mouse {
		t.Fatalf("%q: subject should be the agent and standard the patient: %+v", in, walked)
	}
	if walked.Agent.Concept != coded.Agent.Concept || walked.Patient.Concept != coded.Patient.Concept {
		t.Fatalf("%q: roles should match the coded reading: walked %+v coded %+v", in, walked, coded)
	}
	// A plain comparison is not a degree question, and a degree clause needs its standard.
	for _, text := range []string{"is the lion bigger than the mouse", "how much bigger is the lion"} {
		if _, ok := p.comprehendMagnitudeQuestion("en", text, resolve); ok {
			t.Fatalf("%q: should be declined as not a degree question", text)
		}
	}
}

// The seed's argument-structure constructions parse into their form-meaning structures, and the
// read-only accessor returns them, so the same parse can feed the engine and a graph representation.
func TestParseArgConstructionsRoundTrips(t *testing.T) {
	reg := ParseArgConstructions(Constructions())
	var transitive ArgConstruction
	for _, c := range reg["en"] {
		if c.Name == "transitive" {
			transitive = c
		}
	}
	if transitive.Name != "transitive" || transitive.Pred != "rel" {
		t.Fatalf("the transitive construction should parse with predicate rel: %+v", transitive)
	}
	want := []ArgSlot{{Role: "agent", Syn: "np", Prefer: "animate"}, {Role: "rel", Syn: "v"}, {Role: "patient", Syn: "np"}}
	if len(transitive.Slots) != len(want) {
		t.Fatalf("transitive slots: got %v want %v", transitive.Slots, want)
	}
	for i := range want {
		if transitive.Slots[i] != want[i] {
			t.Fatalf("slot %d: got %+v want %+v", i, transitive.Slots[i], want[i])
		}
	}
	// The accessor reads the compiled constructions back for a cross-check.
	p := Builtin().SetArgConstructions(Constructions())
	if got := p.ArgConstructions("en"); len(got) == 0 {
		t.Fatal("the accessor should return the English constructions")
	}
}

func TestComprehendMultiWordPhrases(t *testing.T) {
	p := Builtin()
	resolve := func(string) *memory.Fragment { return nil }
	m, ok := p.Comprehend("en", "the big dog chased the small cat", resolve, nil)
	if !ok {
		t.Fatal("the clause should comprehend")
	}
	if m.Roles["agent"].Phrase != "big dog" || m.Roles["patient"].Phrase != "small cat" {
		t.Fatalf("the phrases should split at the determiner: %+v", m.Roles)
	}
}

// The intransitive construction binds an agent and no patient, the present
// tense reading as unsettled, so a one-place clause comprehends through the
// same engine.
func TestComprehendIntransitive(t *testing.T) {
	p := Builtin()
	dog := &memory.Fragment{ID: 1, Content: "dog"}
	resolve := func(s string) *memory.Fragment {
		if s == "dog" {
			return dog
		}
		return nil
	}
	m, ok := p.Comprehend("en", "a dog barks", resolve, nil)
	if !ok {
		t.Fatal("the intransitive clause should comprehend")
	}
	if m.Roles["agent"].Concept != dog {
		t.Fatal("the dog should be the agent")
	}
	if _, ok := m.Roles["patient"]; ok {
		t.Fatal("an intransitive clause has no patient")
	}
	if m.Relation.Phrase != "bark" || m.Past {
		t.Fatalf("the relation should be a present bark: %q past %v", m.Relation.Phrase, m.Past)
	}
}

// Best fit refines what the word order proposed: an animate concept the
// order stranded in the patient slot is read as the agent instead, the
// feature signatures constraining the binding. When position already agrees
// the order stands.
func TestComprehendBestFitPrefersAnimateAgent(t *testing.T) {
	p := Builtin()
	dog := &memory.Fragment{ID: 1, Content: "dog"}
	rock := &memory.Fragment{ID: 2, Content: "rock"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "dog":
			return dog
		case "rock":
			return rock
		}
		return nil
	}
	animate := map[uint64]bool{dog.ID: true}
	fit := func(c *memory.Fragment, role string) float64 {
		if role == "agent" && animate[c.ID] {
			return 1
		}
		return 0.3
	}
	m, ok := p.Comprehend("en", "a rock chased a dog", resolve, fit)
	if !ok {
		t.Fatal("should comprehend")
	}
	if m.Roles["agent"].Concept != dog || m.Roles["patient"].Concept != rock {
		t.Fatalf("best fit should hand the agent role to the dog: %+v", m.Roles)
	}
	// When the order already seats the animate concept as the agent, the
	// margin is not met and position stands.
	m2, _ := p.Comprehend("en", "a dog chased a rock", resolve, fit)
	if m2.Roles["agent"].Concept != dog {
		t.Fatalf("position should stand when it already agrees: %+v", m2.Roles)
	}
}

// A filler that has merely been an agent more often does not unseat a perfectly
// good agent the order named first: "a dog chased a rabbit" stays the dog
// chasing the rabbit even when the rabbit's agent history is the larger.
func TestComprehendKeepsOrderAgentOverHistory(t *testing.T) {
	p := Builtin()
	dog := &memory.Fragment{ID: 1, Content: "dog"}
	rabbit := &memory.Fragment{ID: 2, Content: "rabbit"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "dog":
			return dog
		case "rabbit":
			return rabbit
		}
		return nil
	}
	// Both are good agents; the rabbit's history is larger, as on a trained brain.
	fit := func(c *memory.Fragment, role string) float64 {
		if role != "agent" {
			return 0.3
		}
		if c.ID == rabbit.ID {
			return 1.5
		}
		return 1.0
	}
	m, ok := p.Comprehend("en", "a dog chased a rabbit", resolve, fit)
	if !ok {
		t.Fatal("should comprehend")
	}
	if m.Roles["agent"].Concept != dog || m.Roles["patient"].Concept != rabbit {
		t.Fatalf("the order's agent should stand against a larger history: %+v", m.Roles)
	}
}

// On a trained graph a heavily grounded concept fits both roles highly through
// its feature kin, so the order's agent can read as fitting the patient role by
// a hair while remaining the strongest available agent. The order must still
// stand: "a dog chased a rabbit" stays the dog chasing even when the dog's
// patient fit just edges its agent fit, because the dog out-fits the rabbit for
// the agent role. These fit values mirror what a trained brain produced live.
func TestComprehendKeepsOrderAgentInNearTie(t *testing.T) {
	p := Builtin()
	dog := &memory.Fragment{ID: 1, Content: "dog"}
	rabbit := &memory.Fragment{ID: 2, Content: "rabbit"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "dog":
			return dog
		case "rabbit":
			return rabbit
		}
		return nil
	}
	// The dog fits both roles highly (patient a hair above agent through kin);
	// the rabbit is a weaker agent and a poor patient. The dog is the better
	// agent, so the order holds.
	fit := func(c *memory.Fragment, role string) float64 {
		switch {
		case c.ID == dog.ID && role == "agent":
			return 2.513
		case c.ID == dog.ID:
			return 2.541
		case c.ID == rabbit.ID && role == "agent":
			return 2.227
		default:
			return 0.831
		}
	}
	m, ok := p.Comprehend("en", "a dog chased a rabbit", resolve, fit)
	if !ok {
		t.Fatal("should comprehend")
	}
	if m.Roles["agent"].Concept != dog || m.Roles["patient"].Concept != rabbit {
		t.Fatalf("the order's agent should stand in a near tie when it is the better agent: %+v", m.Roles)
	}
}

// Even when the co-argument genuinely out-fits the order's agent for the agent
// role, the order stands unless the co-argument is the better agent by a clear
// multiple: on a trained graph feature kin lifts every animate filler, so a
// central concept edges ahead as an agent without being the right subject. These
// fit values are what a trained brain produced for "a dog chased a cat", where
// the cat, the most-grounded animal, out-fits the dog as an agent yet the dog is
// the chaser.
func TestComprehendKeepsOrderAgentWhenCoArgEdgesAhead(t *testing.T) {
	p := Builtin()
	dog := &memory.Fragment{ID: 1, Content: "dog"}
	cat := &memory.Fragment{ID: 2, Content: "cat"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "dog":
			return dog
		case "cat":
			return cat
		}
		return nil
	}
	fit := func(c *memory.Fragment, role string) float64 {
		switch {
		case c.ID == dog.ID && role == "agent":
			return 2.513
		case c.ID == dog.ID:
			return 2.541
		case c.ID == cat.ID && role == "agent":
			return 3.215
		default:
			return 1.990
		}
	}
	m, ok := p.Comprehend("en", "a dog chased a cat", resolve, fit)
	if !ok {
		t.Fatal("should comprehend")
	}
	if m.Roles["agent"].Concept != dog || m.Roles["patient"].Concept != cat {
		t.Fatalf("the order's agent should stand when the co-argument only edges ahead: %+v", m.Roles)
	}
}

// The same construction both says and understands: a meaning generated to a
// surface string comprehends back into the same roles over the same relation,
// the round trip through one inventory read each way that is the whole point.
func TestArgConstructionRoundTrip(t *testing.T) {
	p := Builtin()
	dog := &memory.Fragment{ID: 1, Content: "dog"}
	cat := &memory.Fragment{ID: 2, Content: "cat"}
	resolve := func(s string) *memory.Fragment {
		switch s {
		case "dog":
			return dog
		case "cat":
			return cat
		}
		return nil
	}
	said, ok := p.Speak("en", Meaning{
		Relation: Term{Phrase: "chase"},
		Roles:    map[string]Term{"agent": {Phrase: "the dog"}, "patient": {Phrase: "the cat"}},
		Past:     true,
	})
	if !ok || said != "The dog chased the cat." {
		t.Fatalf("generation should speak the proposition: %q", said)
	}
	back, ok := p.Comprehend("en", said, resolve, nil)
	if !ok {
		t.Fatal("the said sentence should comprehend back")
	}
	if back.Roles["agent"].Concept != dog || back.Roles["patient"].Concept != cat {
		t.Fatalf("the round trip should recover the roles: %+v", back.Roles)
	}
	if back.Relation.Phrase != "chase" || !back.Past {
		t.Fatalf("the round trip should recover the relation and tense: %q past %v", back.Relation.Phrase, back.Past)
	}
}

// A verb-medial clause with a bare subject and a single determiner opening the
// object or predicate ("toronto is a city", "alice chased a cat") splits around
// the token before the determiner rather than misreading the trailing noun as an
// intransitive verb.
func TestComprehendBareSubjectBeforeDeterminer(t *testing.T) {
	p := Builtin()
	resolve := func(string) *memory.Fragment { return nil }

	cop, ok := p.Comprehend("en", "toronto is a city", resolve, nil)
	if !ok {
		t.Fatal("bare-subject copular clause should split into three spans")
	}
	if cop.Roles["agent"].Phrase != "toronto" || cop.Roles["patient"].Phrase != "city" {
		t.Fatalf("expected agent=toronto patient=city, got %+v", cop.Roles)
	}
	if cop.Relation.Phrase == "city" {
		t.Fatalf("trailing predicate noun must not become the relation: %+v", cop.Relation)
	}

	svo, ok := p.Comprehend("en", "alice chased a cat", resolve, nil)
	if !ok {
		t.Fatal("bare-subject transitive clause should comprehend")
	}
	if svo.Roles["agent"].Phrase != "alice" || svo.Relation.Phrase != "chase" || svo.Roles["patient"].Phrase != "cat" {
		t.Fatalf("unexpected bare-subject SVO parse: agent=%q rel=%q patient=%q",
			svo.Roles["agent"].Phrase, svo.Relation.Phrase, svo.Roles["patient"].Phrase)
	}
}
