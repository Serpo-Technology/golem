package daemon

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golem/internal/attention"
	"golem/internal/grammar"
	"golem/internal/memory"
	"golem/internal/senses"
	"golem/wire"
)

// A plain request drives the matching internal act: "recall the disk"
// runs the recall faculty, answers with what came to mind, and the
// firing is on the trail as an asked act.
func TestRecallIntentDrivesAct(t *testing.T) {
	d, _ := testDaemon(t)
	d.process(senses.Observation{Channel: "syslog",
		Content: "Disk full on /dev/disk1s9", At: time.Now().Add(-time.Hour)}, true, true)
	d.recent = nil

	resp := say(t, d, "recall the disk")
	if !strings.Contains(resp.Say, "I remember:") || !strings.Contains(resp.Say, "Disk full") {
		t.Fatalf("the spoken request should drive recall and speak the moment: %q", resp.Say)
	}
	outcome, ok := auditHas(t, d.store, "act:recall")
	if !ok || !strings.HasPrefix(outcome, "asked:") {
		t.Fatalf("the asked recall should land on the trail: %q %v", outcome, ok)
	}
}

// A recall request about nothing remembered admits the gap instead of
// bluffing.
func TestRecallIntentAdmitsGap(t *testing.T) {
	d, _ := testDaemon(t)
	resp := say(t, d, "recall the flurble")
	if resp.Say != "I do not know flurble yet." {
		t.Fatalf("an empty recall should admit it: %q", resp.Say)
	}
}

// "Remember this as a bell" grounds: the pro-form picks the warm
// referent, the word comes to name it, and the word recalls the same
// concept afterwards.
func TestRememberAsNamesWarmConcept(t *testing.T) {
	d, s := testDaemon(t)
	c := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "brass shape",
		Template: "brass shape", Category: "noun", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := s.Encode(c); err != nil {
		t.Fatal(err)
	}
	d.ws.excite(c.ID, 1.0)

	resp := say(t, d, "remember this as a bell")
	if resp.Say != "Bell names brass shape." {
		t.Fatalf("the naming should be confirmed: %q", resp.Say)
	}
	named := d.resolveConcept("bell")
	if named == nil || named.ID != c.ID {
		t.Fatalf("the word should now name the warm concept: %+v", named)
	}
	if _, ok := auditHas(t, s, "act:ground"); !ok {
		t.Fatal("deliberate naming is the ground act and belongs on the trail")
	}
}

// A deliberate label binds only to a FRESHLY ATTENDED referent. A concept that is
// merely warm from an earlier scene (mulled internally, never attended) must not
// receive a firm name, or the name would outlive the workspace on the wrong
// concept; the label declines instead.
func TestRememberAsDeclinesOnStaleWarmth(t *testing.T) {
	d, s := testDaemon(t)
	c := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "brass shape",
		Template: "brass shape", Category: "noun", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := s.Encode(c); err != nil {
		t.Fatal(err)
	}
	d.ws.mull(c.ID, 1.0) // warm, but not freshly attended (no seenAt)

	say(t, d, "remember this as a bell")
	if named := d.resolveConcept("bell"); named != nil {
		t.Fatalf("a label must not bind to a merely-warm, unattended concept: %+v", named)
	}
}

// "What were you thinking" reads the inner loop, the same report the
// introspect act and verb give.
func TestIntrospectIntent(t *testing.T) {
	d, _ := testDaemon(t)
	d.lastThought = "thought: after make test, make deploy"
	d.lastThoughtAt = time.Now()

	resp := say(t, d, "what were you thinking")
	if resp.Say != "I was thinking: after make test, make deploy" {
		t.Fatalf("the question should read the inner loop: %q", resp.Say)
	}
	resp = say(t, d, "introspect")
	if !strings.Contains(resp.Say, "after make test, make deploy") {
		t.Fatalf("the imperative should drive the same act: %q", resp.Say)
	}

	d2, _ := testDaemon(t)
	resp = say(t, d2, "what were you thinking")
	if resp.Say != "I have not been thinking about anything." {
		t.Fatalf("an empty inner loop admits it: %q", resp.Say)
	}
}

// "Tidy" consolidates on request, the same night the sleep verb runs,
// and says what it did.
func TestConsolidateIntent(t *testing.T) {
	d, _ := testDaemon(t)
	resp := say(t, d, "tidy")
	if !strings.Contains(resp.Say, "I consolidated") {
		t.Fatalf("the request should consolidate and report: %q", resp.Say)
	}
	if d.sleeps != 1 {
		t.Fatalf("the intent should run the same cycle the sleep verb runs, sleeps=%d", d.sleeps)
	}
	outcome, ok := auditHas(t, d.store, "act:consolidate")
	if !ok || !strings.HasPrefix(outcome, "asked:") {
		t.Fatalf("the asked consolidation should land on the trail: %q %v", outcome, ok)
	}
}

// An unknown command admits incomprehension instead of bluffing.
func TestUnknownCommandAdmits(t *testing.T) {
	d, _ := testDaemon(t)
	resp := say(t, d, "do the flurble dance")
	if !strings.Contains(resp.Say, "do not know how to") {
		t.Fatalf("an ungrounded command should admit it: %q", resp.Say)
	}
}

// The workspace carries reference across turns: "it" resolves to the
// warmest concept, "the other one" to the concept past it.
func TestProAndOtherResolveAcrossTurns(t *testing.T) {
	d, s := testDaemon(t)
	first := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "brass bell",
		Template: "brass bell", Category: "noun", Limbic: d.chem.Snapshot(), Time: time.Now()}
	second := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "small dog",
		Template: "small dog", Category: "noun", Limbic: d.chem.Snapshot(), Time: time.Now()}
	for _, c := range []*memory.Fragment{first, second} {
		if _, err := s.Encode(c); err != nil {
			t.Fatal(err)
		}
	}
	d.ws.excite(second.ID, 0.9)
	d.ws.excite(first.ID, 1.0)

	resp := say(t, d, "what is it?")
	if !strings.Contains(resp.Say, "Brass bell is a thing.") {
		t.Fatalf("a bare pro-form should resolve to the warmest concept: %q", resp.Say)
	}
	resp = say(t, d, "what is the other one?")
	if !strings.Contains(resp.Say, "Small dog is a thing.") {
		t.Fatalf("the other one should resolve past the warmest: %q", resp.Say)
	}
}

// A genuine gap earns a follow-up question when curiosity is high:
// GOLEM decides what to say next rather than only answering.
func TestFollowUpQuestionOnGap(t *testing.T) {
	d, _ := testDaemon(t)
	d.process(senses.Observation{Channel: "syslog",
		Content: "Disk full on /dev/disk1s9", At: time.Now().Add(-time.Hour)}, true, true)
	d.recent = nil
	d.chem.SpikeDopamine(0.6)

	resp := say(t, d, "when did the flurble arrive near the disk")
	if !strings.Contains(resp.Say, "What is flurble") {
		t.Fatalf("a high-dopamine gap should earn a follow-up question: %q", resp.Say)
	}
}

// The done-when: a multi-turn exchange about a grounded topic holds the
// thread. The answer's subject becomes the warm referent, "it" keeps
// pointing at it across turns, and "do it again" reaches that same
// topic's grounded command with no cue text at all.
func TestConversationHoldsThread(t *testing.T) {
	d, s := testDaemon(t)
	feedSequence(t, d, "run: make test", "run: make deploy", 4, time.Now().Add(-4*time.Hour))
	if _, err := s.MergeDuplicates(); err != nil {
		t.Fatal(err)
	}
	calm(d)
	d.growConcepts()
	d.recent = nil

	resp := say(t, d, "what usually happens after make test?")
	if !strings.Contains(resp.Say, "make deploy") {
		t.Fatalf("the exchange should open with the grounded answer: %q", resp.Say)
	}
	resp = say(t, d, "when did it happen?")
	if !strings.Contains(resp.Say, "Make deploy last happened on") {
		t.Fatalf("the pro-form should follow the answer's subject: %q", resp.Say)
	}
	resp = say(t, d, "do it again")
	if resp.Decision == nil || !resp.Decision.Grounded || resp.Decision.Proposed != "make deploy" {
		t.Fatalf("the thread should reach the topic's command: %+v", resp.Decision)
	}
	if !strings.Contains(resp.Say, "make deploy") {
		t.Fatalf("the proposal should be spoken: %q", resp.Say)
	}
}

// The new innate forms parse: faculty intents, the naming shape, the
// think question, and the alt pro-form.
func TestIntentParses(t *testing.T) {
	g := grammar.Builtin()
	f := g.Parse("recall the dog", nil)
	if f.Force != grammar.ForceCommand || f.Action.Phrase != "recall" || f.Patient.Phrase != "dog" {
		t.Fatalf("recall intent misparsed: %+v", f)
	}
	f = g.Parse("remember this as a bell", nil)
	if f.Action.Phrase != "recall" || !f.Pro || f.Patient.Phrase != "bell" {
		t.Fatalf("naming shape misparsed: %+v", f)
	}
	f = g.Parse("what were you thinking", nil)
	if f.Force != grammar.ForceQuestion || f.Action.Phrase != "think" || !f.Past {
		t.Fatalf("think question misparsed: %+v", f)
	}
	f = g.Parse("what is the other one?", nil)
	if f.Force != grammar.ForceQuestion || !f.Alt || !f.Pro {
		t.Fatalf("alt pro-form misparsed: %+v", f)
	}
	f = g.Parse("tidy", nil)
	if f.Force != grammar.ForceCommand || f.Action.Phrase != "consolidate" {
		t.Fatalf("tidy intent misparsed: %+v", f)
	}
}

// A store trained by an earlier build tops up: missing curriculum forms
// seed in at boot while held parameters keep their learned weights.
func TestGrammarTopUp(t *testing.T) {
	s, err := memory.OpenStore(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	// An older build's memory: the curriculum without the recall form,
	// and a form whose weight the nightly competition has eroded.
	for _, p := range grammar.Curriculum() {
		if p.Key == "fw:en:recall" {
			continue
		}
		f := &memory.Fragment{Kind: memory.KindGrammar, Channel: "grammar",
			Content: p.Value, Template: p.Key, Lang: p.Lang, Category: p.Category, Time: time.Now()}
		if _, err := s.Encode(f); err != nil {
			t.Fatal(err)
		}
		if p.Key == "fw:en:what" {
			if err := s.SetWeight(f.ID, 0.4); err != nil {
				t.Fatal(err)
			}
		}
	}

	d := testDaemonOn(t, s)
	reloaded, err := s.NodesByKind(memory.KindGrammar)
	if err != nil {
		t.Fatal(err)
	}
	var recallBack, whatKept bool
	for _, n := range reloaded {
		if n.Template == "fw:en:recall" {
			recallBack = true
		}
		if n.Template == "fw:en:what" && n.Weight == 0.4 {
			whatKept = true
		}
	}
	if !recallBack {
		t.Fatal("a missing curriculum form should seed in at boot")
	}
	if !whatKept {
		t.Fatal("a held parameter must keep its learned weight through the top-up")
	}
	frame := d.gram.Parse("recall the dog", d.resolveConcept)
	if frame.Action.Phrase != "recall" {
		t.Fatalf("the topped-up grammar should carry the intent: %+v", frame)
	}
}

// The thought channel never hijacks an introspection answer into an
// anchor: asking about thinking is not asking about the word thought.
func TestThinkQuestionDoesNotAnchor(t *testing.T) {
	d, _ := testDaemon(t)
	d.process(senses.Observation{Channel: thoughtChannel,
		Content: "thought: a stray association", At: time.Now()}, true, true)
	d.recent = nil
	d.lastThought = "thought: a stray association"
	d.lastThoughtAt = time.Now()

	resp := say(t, d, "what were you thinking")
	if !strings.Contains(resp.Say, "a stray association") {
		t.Fatalf("the introspection should report the thought: %q", resp.Say)
	}
	if tpl := attention.Normalize("what were you thinking"); tpl == "" {
		t.Fatal("normalize sanity")
	}
}

// A greeting is met with the tongue's greeting and a farewell with its
// farewell, in every seeded tongue, so the exchange opens and closes as a
// social move rather than in silence. The words route as grounded speech
// acts; the replies are the seeded greeting surfaces.
func TestGreetingMet(t *testing.T) {
	d, _ := testDaemon(t)
	for _, c := range []struct{ say, want string }{
		{"hello", "Hello."},
		{"hi", "Hello."},
		{"merhaba", "Merhaba."},
		{"salve", "Salve."},
		{"goodbye", "Goodbye."},
		{"hoşçakal", "Hoşçakal."},
		{"vale", "Vale."},
	} {
		if got := say(t, d, c.say).Say; got != c.want {
			t.Fatalf("%q should be met with %q, got %q", c.say, c.want, got)
		}
	}
}

// A clause that carries more than the greeting is not swallowed by it: the
// question rides through to its own answer, and a greeting leaves the topic
// in play untouched.
func TestGreetingDoesNotSwallowContent(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "dog")
	if got := strings.ToLower(say(t, d, "hello what is a dog").Say); !strings.Contains(got, "dog") {
		t.Fatalf("a greeting-opened question should still answer: %q", got)
	}
	say(t, d, "what is a dog") // the dog is the topic in mind
	before := d.topic
	say(t, d, "hello")
	if d.topic != before {
		t.Fatalf("a greeting should not displace the topic: %d then %d", before, d.topic)
	}
}

// A pro-form in a role question resolves against working memory: after "a fox
// chased a rabbit", "it" is the fox when the question seats it as the chaser
// and the rabbit when it seats it as the chased, read off the roles each
// concept lately played rather than off animacy.
func TestRoleQuestionResolvesProForm(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "fox")
	groundNoun(t, d, "rabbit")
	say(t, d, "a fox chased a rabbit")
	if got := say(t, d, "what did it chase").Say; got != "The fox chased the rabbit." {
		t.Fatalf("\"it\" should resolve to the fox that chased: %q", got)
	}
	if got := say(t, d, "who chased it").Say; got != "The fox chased the rabbit." {
		t.Fatalf("\"it\" should resolve to the rabbit that was chased: %q", got)
	}
}

// A role gap invites the telling that would fill it: the admission trails the
// tongue's invitation, and the filled gap is still followed up through the open
// question the admission recorded.
func TestRoleGapInvitesTeaching(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "dog")
	groundNoun(t, d, "cat")
	groundNoun(t, d, "spoon")
	say(t, d, "a dog chased a cat")
	got := say(t, d, "what did the spoon chase").Say
	if !strings.HasPrefix(got, "I do not know what yet.") || !strings.Contains(got, "Tell me, if you know.") {
		t.Fatalf("a role gap should admit and invite: %q", got)
	}
}

// The invitation rides the admission whatever the chemistry: the curiosity
// follow-up never re-asks a word the admission already speaks, so the invite
// is what keeps the gap open to the speaker at any dopamine.
func TestInviteAtHighDopamine(t *testing.T) {
	d, _ := testDaemon(t)
	d.chem.SpikeDopamine(0.6)
	got := say(t, d, "what is flibber").Say
	if got != "I do not know flibber yet. Tell me, if you know." {
		t.Fatalf("the admission should invite at high dopamine too: %q", got)
	}
}

// A participant's identity is taught by talk and read back by the who
// question: "you are golem" names the self, "I am Ada" names the speaker,
// and each answers from its own side of the conversation afterward.
func TestIdentityToldAndAsked(t *testing.T) {
	d, _ := testDaemon(t)
	if got := say(t, d, "who are you").Say; !strings.HasPrefix(got, "I do not know who yet.") {
		t.Fatalf("unnamed self should admit the gap: %q", got)
	}
	if got := say(t, d, "you are golem").Say; got != "I am golem." {
		t.Fatalf("the naming should confirm the identity: %q", got)
	}
	if got := say(t, d, "who are you").Say; got != "I am golem." {
		t.Fatalf("the who question should answer the given name: %q", got)
	}
	if got := say(t, d, "I am Ada").Say; got != "You are ada." {
		t.Fatalf("the speaker's name should land on the speaker: %q", got)
	}
	if got := say(t, d, "who am i").Say; got != "You are ada." {
		t.Fatalf("the speaker's who question should answer their name: %q", got)
	}
}

// An articled predicate is a kind and stays on the told-membership path; a
// judgement word does not rename a participant already named.
func TestIdentityKindAndJudgementStayMembership(t *testing.T) {
	d, _ := testDaemon(t)
	if got := say(t, d, "you are a daemon").Say; !strings.Contains(got, "I am a daemon") {
		t.Fatalf("an articled predicate is a membership: %q", got)
	}
	say(t, d, "you are golem")
	say(t, d, "you are right") // a judgement, not a rename
	if got := say(t, d, "who are you").Say; got != "I am golem." {
		t.Fatalf("a bare judgement word must not rename the self: %q", got)
	}
}

// Identity is the architect's to give: a peer's bare claim lands as the
// defeasible told-identity, never as the name.
func TestPeerCannotNameParticipant(t *testing.T) {
	d, _ := testDaemon(t)
	sayAs(t, d, "llm", "you are hal")
	if got := say(t, d, "who are you").Say; !strings.HasPrefix(got, "I do not know who yet.") {
		t.Fatalf("a peer's claim must not become the name: %q", got)
	}
}

// A because-compound teaches both clauses and the cause between them, and a
// later why answers from the told cause rather than the succession walk.
func TestBecauseTeachesAndWhyReads(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "dog")
	groundNoun(t, d, "cat")
	groundNoun(t, d, "bone")
	if got := say(t, d, "a dog chased a cat because the cat grabbed a bone").Say; got != "I see." {
		t.Fatalf("the compound telling should be acknowledged: %q", got)
	}
	if got := say(t, d, "what did the dog chase").Say; got != "The dog chased the cat." {
		t.Fatalf("the main clause should have taught: %q", got)
	}
	if got := say(t, d, "why did the dog chase the cat").Say; got != "Because the cat grabbed the bone." {
		t.Fatalf("why should answer the told cause: %q", got)
	}
	// A second compound and a night: each cause stays on its own moment (an
	// untemplated cause moment once merged into another compound's and answered
	// with its cause), and the told causes survive the consolidation.
	say(t, d, "a cat chased a mouse because the mouse grabbed a cheese")
	d.sleepCycle()
	if got := say(t, d, "why did the dog chase the cat").Say; got != "Because the cat grabbed the bone." {
		t.Fatalf("the first cause should hold its own moment across the night: %q", got)
	}
	if got := say(t, d, "why did the cat chase the mouse").Say; got != "Because the mouse grabbed the cheese." {
		t.Fatalf("the second cause should hold its own moment across the night: %q", got)
	}
	// A fact with no told cause keeps the old succession answer.
	say(t, d, "a dog fetched a ball")
	if got := say(t, d, "why did the dog fetch the ball").Say; strings.HasPrefix(got, "Because") {
		t.Fatalf("a fact without a told cause must not invent one: %q", got)
	}
}

// An untagged Turkish clause is placed by the lexicon GOLEM has grown: once
// Turkish words exist, a bare Turkish telling answers in its own tongue.
func TestUntaggedTurkishSniffed(t *testing.T) {
	d, _ := testDaemon(t)
	sayLang(t, d, "tr", "köpek kediyi kovaladı")
	if got := say(t, d, "kedi köpeği kovaladı").Say; got != "Anladım." {
		t.Fatalf("an untagged Turkish clause should answer in Turkish: %q", got)
	}
	// An English clause with no closed-class token keeps the English default.
	groundNoun(t, d, "dog")
	if got := say(t, d, "dog chased cat").Say; got == "Anladım." {
		t.Fatalf("an English clause must not read as Turkish: %q", got)
	}
}

// A given identity survives the night: the participant is spared the grounding
// prune and its name the statistical rewrite, so "who are you" answers the
// same after consolidations as before them.
func TestIdentitySurvivesSleep(t *testing.T) {
	d, _ := testDaemon(t)
	say(t, d, "you are golem")
	d.sleepCycle()
	d.sleepCycle()
	if got := say(t, d, "who are you").Say; got != "I am golem." {
		t.Fatalf("the given name should survive consolidation: %q", got)
	}
}

// A participant asked about with any interrogative answers its identity:
// "what are you" is the who-question in other clothes, never the pointer
// shape "You names GOLEM".
func TestWhatAreYouAnswersIdentity(t *testing.T) {
	d, _ := testDaemon(t)
	if got := say(t, d, "what are you").Say; !strings.HasPrefix(got, "I do not know who yet.") {
		t.Fatalf("an unnamed self should admit the identity gap: %q", got)
	}
	say(t, d, "you are golem")
	if got := say(t, d, "what are you").Say; got != "I am golem." {
		t.Fatalf("the what-question should answer identity: %q", got)
	}
}

// A definition leads with the grounded kind and closes on what the thing
// does, so "what is X" reads the knowledge the graph holds and not only the
// caption pointer or the vacuous kind.
func TestDefinitionLeadsWithKindAndFacts(t *testing.T) {
	d, s := testDaemon(t)
	dog := groundNoun(t, d, "dog")
	groundNoun(t, d, "cat")
	animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
		Template: "abs:en:animal", Category: "noun", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := s.Encode(animal); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkRel(animal.ID, dog.ID, memory.RelGrounds, 0.8); err != nil {
		t.Fatal(err)
	}
	say(t, d, "a dog chased a cat")
	d.sleepCycle() // the fresh fact entrenches; the appendix reads the graph
	got := say(t, d, "what is a dog").Say
	if !strings.Contains(got, "Dog is an animal") {
		t.Fatalf("the definition should lead with the grounded kind: %q", got)
	}
	if !strings.Contains(got, "chase") {
		t.Fatalf("the definition should close on what the dog does: %q", got)
	}
}

// A clause the grammar cannot frame is admitted and the missing word asked,
// never met with silence: incomprehension is audible.
func TestUnframedClauseAdmitsAndAsks(t *testing.T) {
	d, _ := testDaemon(t)
	if got := say(t, d, "take it down").Say; got != "I did not understand that. What is take?" {
		t.Fatalf("an unframed clause should admit and ask: %q", got)
	}
}

// A pro-form two referents fit equally is asked about, the conflict veto
// applied to reference, and the next turn naming one settles the parked
// question.
func TestAmbiguousReferentAskedAndSettled(t *testing.T) {
	d, _ := testDaemon(t)
	for _, n := range []string{"dog", "cat", "fox", "rabbit"} {
		groundNoun(t, d, n)
	}
	say(t, d, "a dog chased a cat")
	say(t, d, "a fox chased a rabbit")
	got := say(t, d, "what did it chase").Say
	if !strings.Contains(got, "Do you mean the ") || !strings.Contains(got, "fox") || !strings.Contains(got, "dog") {
		t.Fatalf("two equally warm chasers should be asked about: %q", got)
	}
	if got := say(t, d, "the fox").Say; got != "The fox chased the rabbit." {
		t.Fatalf("naming a candidate should answer the parked question: %q", got)
	}
	if got := say(t, d, "what did the dog chase").Say; got != "The dog chased the cat." {
		t.Fatalf("ordinary questions should be untouched after the reply: %q", got)
	}
}

// A why about a proposition with no told cause is admitted and invites, never
// answered with scene order; the event-succession why is untouched.
func TestWhyWithoutCauseAdmits(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "dog")
	groundNoun(t, d, "cat")
	say(t, d, "a dog chased a cat")
	if got := say(t, d, "why did the dog chase the cat").Say; got != "I do not know why yet. Tell me, if you know." {
		t.Fatalf("an uncaused proposition why should admit and invite: %q", got)
	}
}

// A description opens with the grounded kind the way a definition does.
func TestDescribeLeadsWithKind(t *testing.T) {
	d, s := testDaemon(t)
	dog := groundNoun(t, d, "dog")
	animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
		Template: "abs:en:animal", Category: "noun", Limbic: d.chem.Snapshot(), Time: time.Now()}
	if _, err := s.Encode(animal); err != nil {
		t.Fatal(err)
	}
	if err := s.LinkRel(animal.ID, dog.ID, memory.RelGrounds, 0.8); err != nil {
		t.Fatal(err)
	}
	if got := say(t, d, "tell me about the dog").Say; !strings.Contains(got, "Dog is an animal") {
		t.Fatalf("the description should open with the grounded kind: %q", got)
	}
}

// The Turkish aorist reaches its relation: a present-tense fact joins the stem
// a past telling grounded instead of minting a parallel relation, and the
// present-tense role question resolves and answers the same way.
func TestTurkishAoristReachesRelation(t *testing.T) {
	d, s := testDaemon(t)
	groundNounLang(t, d, "aslan", "tr")
	groundNounLang(t, d, "et", "tr")
	sayLang(t, d, "tr", "aslan eti yedi")
	sayLang(t, d, "tr", "aslan eti yer")
	if c, _ := s.ConceptByTemplate("rel:tr:yer"); c != nil {
		t.Fatal("the aorist must not mint a parallel relation")
	}
	if got := sayLang(t, d, "tr", "aslan ne yer").Say; got != "Aslan eti yer." {
		t.Fatalf("the aorist role question should answer in the present: %q", got)
	}
}

// A denied proposition stops surfacing in role answers: the walk reads the
// told negative the way the polar answer does.
func TestRoleAnswerSkipsDenied(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "dog")
	groundNoun(t, d, "cat")
	groundNoun(t, d, "bird")
	say(t, d, "a dog chased a cat")
	say(t, d, "a dog chased a bird")
	say(t, d, "the dog does not chase the bird")
	got := say(t, d, "what did the dog chase").Say
	if !strings.Contains(got, "cat") || strings.Contains(got, "bird") {
		t.Fatalf("the denied chase must not be spoken: %q", got)
	}
}

// A kind told of a participant survives the night: the perceptless concept it
// minted is spared the grounding prune while a participant vouches for it.
func TestToldKindOnParticipantSurvivesSleep(t *testing.T) {
	d, _ := testDaemon(t)
	say(t, d, "you are a daemon")
	d.sleepCycle()
	d.sleepCycle()
	if got := say(t, d, "are you a daemon").Say; !strings.Contains(got, "I am a daemon") {
		t.Fatalf("the told kind should survive consolidation: %q", got)
	}
}

// An aorist beside a same-surface noun still reaches its relation: the
// predicate slot takes only a relation, so the noun cannot shadow the verb
// and no junk relation mints under it.
func TestAoristBesideNounShadow(t *testing.T) {
	d, s := testDaemon(t)
	groundNounLang(t, d, "aslan", "tr")
	groundNounLang(t, d, "et", "tr")
	groundNounLang(t, d, "yer", "tr") // the place-noun sharing the aorist surface
	sayLang(t, d, "tr", "aslan eti yedi")
	sayLang(t, d, "tr", "aslan eti yer")
	if c, _ := s.ConceptByTemplate("rel:tr:yer"); c != nil {
		t.Fatal("the place-noun must not shadow the verb into a junk relation")
	}
	if got := sayLang(t, d, "tr", "aslan ne yer").Say; got != "Aslan eti yer." {
		t.Fatalf("the aorist question should still reach the relation: %q", got)
	}
}

// A Turkish role gap speaks its own interrogative, never the English type name.
func TestTurkishGapAdmissionSpeaksTurkish(t *testing.T) {
	d, _ := testDaemon(t)
	groundNounLang(t, d, "aslan", "tr")
	groundNounLang(t, d, "et", "tr")
	sayLang(t, d, "tr", "aslan eti yedi")
	got := sayLang(t, d, "tr", "et ne yedi").Say
	if strings.Contains(got, "What") || !strings.Contains(got, "bilmiyorum") {
		t.Fatalf("the Turkish admission should speak Turkish: %q", got)
	}
}

// A part-whole question reads the stored proposition instead of being
// misread as a membership question and denied.
func TestPartWholePolar(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "wing")
	groundNoun(t, d, "bird")
	groundNoun(t, d, "fish")
	say(t, d, "the wing is part of the bird")
	if got := say(t, d, "is the wing part of the bird").Say; got != "Yes, the wing is part of the bird." {
		t.Fatalf("the stored part-whole should affirm: %q", got)
	}
	if got := say(t, d, "is the wing part of the fish").Say; got != "No, the wing is not part of the fish." {
		t.Fatalf("an untold part-whole should deny: %q", got)
	}
}

// A guess is spoken at the confidence it was drawn with, but never firmer than
// "probably": a thin guess just above the floor reads tentative, an ordinary and
// even a strong one the plain word, since certainty is reserved for what is
// grounded. An unknown confidence falls to the plain word.
func TestHedgeWordGradesByConfidence(t *testing.T) {
	d, _ := testDaemon(t)
	cases := []struct {
		conf float64
		want string
	}{
		{0.9, "probably"},
		{0.55, "probably"},
		{0.3, "perhaps"},
		{0, "probably"},
	}
	for _, c := range cases {
		if got := d.hedgeWord("en", c.conf); got != c.want {
			t.Errorf("hedgeWord(%.2f) = %q, want %q", c.conf, got, c.want)
		}
	}
}

func TestSelfStateReflectsLiveLimbicChemistry(t *testing.T) {
	d, s := testDaemon(t)

	// Calm baseline: English and untagged Turkish both report calm and rested,
	// and "nasılsın?" does not mint a bogus English word node.
	if got := say(t, d, "how are you?").Say; got != "I am calm and rested." {
		t.Fatalf("expected calm baseline in English, got %q", got)
	}
	d.chem.WakeRested()
	if got := say(t, d, "nasılsın?").Say; got != "Sakin ve dinçim." {
		t.Fatalf("expected calm baseline in Turkish, got %q", got)
	}
	if words, err := s.WordNodesByForms([]string{"nasılsın"}); err == nil {
		for _, w := range words {
			if w.Lang == "en" {
				t.Fatalf("nasılsın should never be minted as an English word node: %+v", w)
			}
		}
	}

	// Asking about the speaker admits GOLEM cannot observe the speaker's state.
	if got := say(t, d, "how am I?").Say; got != "I cannot tell how you feel." {
		t.Fatalf("expected honest boundary on speaker state, got %q", got)
	}

	// Live chemistry changes move the spoken answer directly.
	d.chem.BuildSleepNeed(0.75)
	if got := say(t, d, "how are you?").Say; got != "I am tired; I need to sleep soon." {
		t.Fatalf("high adenosine should report tired in English, got %q", got)
	}
	if got := say(t, d, "nasılsın?").Say; got != "Yorgunum, yakında uyumam gerekiyor." {
		t.Fatalf("high adenosine should report tired in Turkish, got %q", got)
	}

	d.chem.WakeRested()
	d.chem.SpikeNoradrenaline(0.80)
	if got := say(t, d, "how are you?").Say; got != "I am tense and alert." {
		t.Fatalf("high noradrenaline should report tense, got %q", got)
	}

	d2, _ := testDaemon(t)
	d2.chem.SpikeDopamine(0.60)
	if got := say(t, d2, "how are you?").Say; got != "I am curious and engaged." {
		t.Fatalf("high dopamine should report curious, got %q", got)
	}
}

func TestConversationalWiringFixes(t *testing.T) {
	// 1. Irregular past verbs and prepositional relations never double-inflect or
	// conjugate prepositions as verbs ("helded", "bented", "oned", "fromed").
	t.Run("irregular_verbs_and_prepositions", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "gale")
		groundNoun(t, d, "tree")
		groundNoun(t, d, "forest")
		groundNoun(t, d, "cherry")
		say(t, d, "the gale bent the tree")
		say(t, d, "the forest held the tree")
		say(t, d, "the cherry is on the tree")
		got := say(t, d, "what do you know about a tree?").Say
		for _, bad := range []string{"bented", "helded", "oned", " ons "} {
			if strings.Contains(strings.ToLower(got), bad) {
				t.Fatalf("broken verb/preposition inflection %q in %q", bad, got)
			}
		}
		if !strings.Contains(strings.ToLower(got), "bent") || !strings.Contains(strings.ToLower(got), "held") {
			t.Fatalf("expected irregular past verbs bent/held in %q", got)
		}
		if !strings.Contains(strings.ToLower(got), "is on the tree") {
			t.Fatalf("expected copular locative realization in %q", got)
		}
	})

	// 2. Untagged English spatial "the book is on the table" marks locative and
	// answers "where is the book?"; unknown spatial location admits ignorance
	// instead of reporting the vision channel; "lamp" does not match "clamp".
	t.Run("spatial_where_and_word_boundaries", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "book")
		groundNoun(t, d, "table")
		groundNoun(t, d, "wolf")
		sayRaw := func(text string) string {
			resp, _, _ := d.handle(wire.Request{Cmd: "tell", Content: text}, nil)
			return resp.Say
		}
		sayRaw("the book is on the table")
		if got := sayRaw("where is the book?"); got != "The book is on the table." {
			t.Fatalf("untagged English where-is failed: got %q", got)
		}
		if got := sayRaw("where is the wolf?"); strings.Contains(strings.ToLower(got), "channel") {
			t.Fatalf("spatial where-is must not fall back to channel history: got %q", got)
		}
		if containsWholePhrase("a tight metal clamp", "lamp") {
			t.Fatalf("whole-phrase check must not match lamp inside clamp")
		}
		if !containsWholePhrase("a bright brass lamp", "lamp") {
			t.Fatalf("whole-phrase check should match lamp as a whole word")
		}
	})

	// 3. Scale pole lookup resolves structurally even when the pole word also
	// names a noun ("light"), and RelScale / RelLocative survive sleep cycles.
	t.Run("scale_pole_structural_and_sleep_durable", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "light")
		resp, _, _ := d.handle(wire.Request{Cmd: "scale", Content: "weight", Query: "heavy", Command: "light", Lang: "en"}, nil)
		if !resp.OK {
			t.Fatalf("scale command failed: %+v", resp)
		}
		if r1, _, _ := d.handle(wire.Request{Cmd: "cmpform", Content: "heavy", Query: "heavier", Lang: "en"}, nil); !r1.OK {
			t.Fatalf("cmpform heavy failed: %+v", r1)
		}
		if r2, _, _ := d.handle(wire.Request{Cmd: "cmpform", Content: "light", Query: "lighter", Lang: "en"}, nil); !r2.OK {
			t.Fatalf("cmpform light failed: %+v", r2)
		}
		for range 5 {
			d.sleepCycle()
		}
		groundNoun(t, d, "light")
		groundNoun(t, d, "feather")
		groundNoun(t, d, "rock")
		if got := say(t, d, "a feather is lighter than a rock").Say; got != "I see." {
			t.Fatalf("lighter comparison should succeed even when light is also a noun: %q", got)
		}
		if got := say(t, d, "is a rock heavier than a feather?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("expected Yes for converse heavier query, got %q", got)
		}
	})

	// 4. Intransitive causal "the cat ran because the dog barked" answers "why did the cat run?".
	t.Run("intransitive_because_why", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "cat")
		groundNoun(t, d, "dog")
		if got := say(t, d, "the cat ran because the dog barked").Say; got != "I see." {
			t.Fatalf("intransitive because should be acknowledged, got %q", got)
		}
		if got := say(t, d, "why did the cat run?").Say; got != "Because the dog barked." {
			t.Fatalf("expected intransitive causal answer, got %q", got)
		}
	})

	// 5. Subject-repair retracts the overturned subject proposition as well as
	// teaching the replacement subject.
	t.Run("subject_repair_retraction", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "wolf")
		groundNoun(t, d, "fox")
		groundNoun(t, d, "rabbit")
		say(t, d, "the wolf chased the rabbit")
		if got := say(t, d, "did the wolf chase the rabbit?").Say; got != "Yes, the wolf chased the rabbit." {
			t.Fatalf("expected wolf chase affirmed, got %q", got)
		}
		if got := say(t, d, "no, the fox chased the rabbit").Say; !strings.Contains(got, "The fox chased the rabbit.") {
			t.Fatalf("expected fox repair confirmation, got %q", got)
		}
		if got := say(t, d, "did the wolf chase the rabbit?").Say; got != "No, the wolf did not chase the rabbit." {
			t.Fatalf("overturned wolf claim should be retracted, got %q", got)
		}
		if got := say(t, d, "did the fox chase the rabbit?").Say; got != "Yes, the fox chased the rabbit." {
			t.Fatalf("repaired fox claim should be affirmed, got %q", got)
		}
	})

	// 6. Plural role argument ("what has wings?"), preposition role ("what lives in the forest?"),
	// and colour attribute questions ("what colour is the lemon?", "what is red?").
	t.Run("what_verb_and_colour_questions", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "bird")
		groundNoun(t, d, "wing")
		groundNoun(t, d, "bear")
		groundNoun(t, d, "forest")
		groundNoun(t, d, "lemon")
		groundNoun(t, d, "cherry")
		groundNoun(t, d, "rose")
		say(t, d, "a bird has a wing")
		say(t, d, "a bear is in a forest")
		say(t, d, "a lemon is yellow")
		say(t, d, "a cherry is red")
		say(t, d, "a rose is red")

		if got := say(t, d, "what has wings?").Say; !strings.Contains(strings.ToLower(got), "bird") {
			t.Fatalf("what has wings should answer bird, got %q", got)
		}
		if got := say(t, d, "what lives in the forest?").Say; !strings.Contains(strings.ToLower(got), "bear") {
			t.Fatalf("what lives in the forest should answer bear, got %q", got)
		}
		if got := say(t, d, "what colour is the lemon?").Say; got != "The lemon is yellow." {
			t.Fatalf("what colour is the lemon failed: got %q", got)
		}
		if got := say(t, d, "what is red?").Say; got != "The cherry and the rose are red." {
			t.Fatalf("what is red failed: got %q", got)
		}
	})

	// 7. Calm conversational turns settle instead of pegging NA at 1.0 ("tense and alert").
	t.Run("calm_conversation_limbic_settling", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "wolf")
		say(t, d, "hello")
		say(t, d, "what is a wolf?")
		say(t, d, "what is a wolf?")
		if got := say(t, d, "how are you?").Say; got != "I am calm and rested." {
			t.Fatalf("calm multi-turn chat should remain calm, got %q", got)
		}
	})
}

func TestNaturalConversationAndAbstractCategories(t *testing.T) {
	// 1. Polar is-a with an unknown category admits ignorance instead of defining the subject.
	t.Run("unknown_predicate_polar_isa_admits_ignorance", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "miner")
		got := say(t, d, "is a miner a landform").Say
		if !strings.HasPrefix(strings.ToLower(got), "i do not know landform") {
			t.Fatalf("expected honest unknown on landform, got %q", got)
		}
	})

	// 2. Articled abstract predicates bootstrap theoretical categories with transitive
	// coherence while leaving bare adjectives ("a lemon is yellow") untouched.
	t.Run("abstract_told_isa_bootstrapping", func(t *testing.T) {
		d, _ := testDaemon(t)
		groundNoun(t, d, "lemon")
		say(t, d, "a feeling is an idea")
		say(t, d, "an anger is a feeling")
		say(t, d, "a courage is a quality")
		say(t, d, "a lemon is yellow")

		if got := say(t, d, "is an anger a feeling").Say; !strings.HasPrefix(got, "Probably") {
			t.Fatalf("expected hedged yes for direct abstract membership, got %q", got)
		}
		if got := say(t, d, "is an anger an idea").Say; !strings.HasPrefix(got, "Probably") {
			t.Fatalf("expected hedged yes for transitive abstract membership, got %q", got)
		}
		if got := say(t, d, "is a courage a quality").Say; !strings.HasPrefix(got, "Probably") {
			t.Fatalf("expected hedged yes for courage/quality, got %q", got)
		}
		if got := say(t, d, "what colour is the lemon?").Say; got != "The lemon is yellow." {
			t.Fatalf("bare colour predicate should still answer colour query, got %q", got)
		}
	})

	// 3. Plural subjects, bare-plural polar questions, and modal capability ("can X Y?").
	t.Run("plurals_and_modal_capability", func(t *testing.T) {
		d, s := testDaemon(t)
		wolf := groundNoun(t, d, "wolf")
		deer := groundNoun(t, d, "deer")
		whale := groundNoun(t, d, "whale")
		eagle := groundNoun(t, d, "eagle")
		mammal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "mammal",
			Template: "abs:en:mammal", Category: "noun", Time: time.Now()}
		bird := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "bird",
			Template: "abs:en:bird", Category: "noun", Time: time.Now()}
		_, _ = s.Encode(mammal)
		_, _ = s.Encode(bird)
		d.nameConceptWord(mammal.ID, "mammal", "en")
		d.nameConceptWord(bird.ID, "bird", "en")
		_ = s.SetLinkRel(mammal.ID, whale.ID, memory.RelGrounds, 0.8)
		_ = s.SetLinkRel(mammal.ID, wolf.ID, memory.RelGrounds, 0.8)
		_ = s.SetLinkRel(bird.ID, eagle.ID, memory.RelGrounds, 0.8)
		_ = deer

		say(t, d, "wolves hunt deer")
		say(t, d, "a bird can fly")

		if got := say(t, d, "are whales mammals?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("plural is-a failed: %q", got)
		}
		if got := say(t, d, "do wolves hunt deer?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("plural do-question failed: %q", got)
		}
		if got := say(t, d, "can a bird fly?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("direct modal capability failed: %q", got)
		}
		if got := say(t, d, "can an eagle fly?").Say; !strings.HasPrefix(got, "Probably") {
			t.Fatalf("inherited modal capability should hedge: %q", got)
		}
		if got := say(t, d, "can a whale fly?").Say; !strings.HasPrefix(got, "No") {
			t.Fatalf("absent modal capability should deny: %q", got)
		}
	})

	// 4. Filtered class queries ("which animals live in the forest?", "what animals are bigger than a dog?").
	t.Run("filtered_class_queries", func(t *testing.T) {
		d, s := testDaemon(t)
		bear := groundNoun(t, d, "bear")
		horse := groundNoun(t, d, "horse")
		dog := groundNoun(t, d, "dog")
		mouse := groundNoun(t, d, "mouse")
		tree := groundNoun(t, d, "tree")
		forest := groundNoun(t, d, "forest")
		animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
			Template: "abs:en:animal", Category: "noun", Time: time.Now()}
		_, _ = s.Encode(animal)
		d.nameConceptWord(animal.ID, "animal", "en")
		for _, id := range []uint64{bear.ID, horse.ID, dog.ID, mouse.ID} {
			_ = s.SetLinkRel(animal.ID, id, memory.RelGrounds, 0.8)
		}
		d.handle(wire.Request{Cmd: "scale", Content: "size", Query: "big", Command: "small", Lang: "en"}, nil)
		d.handle(wire.Request{Cmd: "cmpform", Content: "big", Query: "bigger", Lang: "en"}, nil)
		d.handle(wire.Request{Cmd: "cmpform", Content: "small", Query: "smaller", Lang: "en"}, nil)
		_ = tree
		_ = forest

		say(t, d, "a bear is in a forest")
		say(t, d, "a tree is in a forest")
		say(t, d, "a horse is bigger than a dog")
		say(t, d, "a dog is bigger than a mouse")

		if got := say(t, d, "which animals live in the forest?").Say; !strings.Contains(strings.ToLower(got), "bear") || strings.Contains(strings.ToLower(got), "tree") {
			t.Fatalf("filtered locative class query should include bear and exclude tree, got %q", got)
		}
		if got := say(t, d, "what animals are bigger than a dog?").Say; !strings.Contains(strings.ToLower(got), "horse") || strings.Contains(strings.ToLower(got), "mouse") {
			t.Fatalf("filtered comparative class query should include horse and exclude mouse, got %q", got)
		}
	})

	// 5. Relative clauses, compound-and statements, and multi-turn pronoun continuity.
	t.Run("relative_compound_and_pronoun_chain", func(t *testing.T) {
		d, s := testDaemon(t)
		wolf := groundNoun(t, d, "wolf")
		fox := groundNoun(t, d, "fox")
		deer := groundNoun(t, d, "deer")
		cat := groundNoun(t, d, "cat")
		dog := groundNoun(t, d, "dog")
		mouse := groundNoun(t, d, "mouse")
		rabbit := groundNoun(t, d, "rabbit")
		forest := groundNoun(t, d, "forest")
		mammal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "mammal",
			Template: "abs:en:mammal", Category: "noun", Time: time.Now()}
		_, _ = s.Encode(mammal)
		d.nameConceptWord(mammal.ID, "mammal", "en")
		_ = s.SetLinkRel(mammal.ID, wolf.ID, memory.RelGrounds, 0.8)
		d.handle(wire.Request{Cmd: "scale", Content: "size", Query: "big", Command: "small", Lang: "en"}, nil)
		d.handle(wire.Request{Cmd: "cmpform", Content: "big", Query: "bigger", Lang: "en"}, nil)
		d.handle(wire.Request{Cmd: "cmpform", Content: "small", Query: "smaller", Lang: "en"}, nil)
		_ = fox
		_ = deer
		_ = cat
		_ = dog
		_ = mouse
		_ = rabbit
		_ = forest

		// Relative clause teaches both membership and action.
		say(t, d, "a lynx is a mammal that chases rabbits")
		if got := say(t, d, "is a lynx a mammal?").Say; !strings.HasPrefix(got, "Probably") {
			t.Fatalf("relative clause membership failed: %q", got)
		}
		if got := say(t, d, "what does a lynx chase?").Say; !strings.Contains(strings.ToLower(got), "rabbit") {
			t.Fatalf("relative clause action failed: %q", got)
		}

		// Compound "and" teaches both independent clauses.
		say(t, d, "dogs chase cats and cats chase mice")
		if got := say(t, d, "do dogs chase cats?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("compound-and first clause failed: %q", got)
		}
		if got := say(t, d, "do cats chase mice?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("compound-and second clause failed: %q", got)
		}

		// Multi-turn pronoun continuity anchored on wolf.
		say(t, d, "a wolf hunts a deer")
		say(t, d, "a wolf is bigger than a fox")
		say(t, d, "a wolf is in a forest")
		say(t, d, "what is a wolf?")
		if got := say(t, d, "is it a mammal?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("pronoun is-a failed: %q", got)
		}
		if got := say(t, d, "does it hunt deer?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("pronoun polar failed: %q", got)
		}
		if got := say(t, d, "is it bigger than a fox?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("pronoun comparative failed: %q", got)
		}
		if got := say(t, d, "where is it?").Say; !strings.Contains(strings.ToLower(got), "forest") {
			t.Fatalf("pronoun where failed: %q", got)
		}
	})

	t.Run("alternative_comparative_questions_en_and_tr", func(t *testing.T) {
		d, _ := testDaemon(t)
		horse := groundNoun(t, d, "horse")
		dog := groundNoun(t, d, "dog")
		wAt, _, _ := d.mintWordNode("at", "tr", d.chem.Snapshot(), time.Now())
		wKopek, _, _ := d.mintWordNode("köpek", "tr", d.chem.Snapshot(), time.Now())
		_ = d.store.LinkRel(wAt.ID, horse.ID, memory.RelNames, 0.9)
		_ = d.store.LinkRel(wKopek.ID, dog.ID, memory.RelNames, 0.9)
		if r, _, _ := d.handle(wire.Request{Cmd: "scale", Content: "size", Query: "big", Command: "small", Lang: "en"}, nil); !r.OK {
			t.Fatalf("scale en failed: %+v", r)
		}
		if r, _, _ := d.handle(wire.Request{Cmd: "scale", Content: "size", Query: "büyük", Command: "küçük", Lang: "tr"}, nil); !r.OK {
			t.Fatalf("scale tr failed: %+v", r)
		}
		d.handle(wire.Request{Cmd: "cmpform", Content: "big", Query: "bigger", Lang: "en"}, nil)
		d.handle(wire.Request{Cmd: "cmpform", Content: "büyük", Query: "daha büyük", Lang: "tr"}, nil)
		say(t, d, "a horse is bigger than a dog")

		if got := say(t, d, "which is bigger, a horse or a dog?").Say; !strings.Contains(strings.ToLower(got), "horse is bigger than the dog") {
			t.Fatalf("EN alternative comparative failed: %q", got)
		}
		if got := say(t, d, "which is bigger, a dog or a horse?").Say; !strings.Contains(strings.ToLower(got), "horse is bigger than the dog") {
			t.Fatalf("EN reversed alternative comparative failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "at mı büyük yoksa köpek mi").Say; !strings.Contains(strings.ToLower(got), "köpekten daha büyük") {
			t.Fatalf("TR alternative comparative failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "at mı büyük yoksa eşek mi").Say; strings.HasPrefix(got, "Hayır") || !strings.Contains(strings.ToLower(got), "eşek") {
			t.Fatalf("TR unknown alternative comparative should admit ignorance on eşek, not say Hayır: %q", got)
		}
	})
}
