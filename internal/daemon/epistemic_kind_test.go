package daemon

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"golem/internal/limbic"
	"golem/internal/memory"
)

// Structural class-addressing lets a second-order category bind directly to
// classes (abs:en:fruit, abs:en:vegetable) even when thick concrete members
// (banana, carrot) carry multiple episodic prototypes AND lingering residual
// warmth in the workspace, and preserves pure second-order categories under
// OstensiveCoreEnabled without wiping them out under first-order percept
// coverage checks.
func TestSecondOrderClassBindingAtScaleBeatsThickMembers(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.OstensiveCoreEnabled = true
	s.SpareOstension = true

	base := time.Now().Add(-3 * time.Hour)
	// Build two classes with thick multi-prototype members (reproducing the
	// carrot/banana distractor failure from full-sized brains).
	bananaEps := feedShape(t, s, "vision", "a yellow curved banana", 5, base)
	feedShape(t, s, "vision", "a round red apple", 5, base.Add(time.Minute))
	carrotEps := feedShape(t, s, "vision", "a bright orange carrot", 5, base.Add(2*time.Minute))
	feedShape(t, s, "vision", "a small green pea", 5, base.Add(3*time.Minute))
	if _, err := s.MergeDuplicates(); err != nil {
		t.Fatal(err)
	}
	calm(d)
	d.growConcepts()

	bananaC, _ := s.ConceptByTemplate("a yellow curved banana")
	appleC, _ := s.ConceptByTemplate("a round red apple")
	carrotC, _ := s.ConceptByTemplate("a bright orange carrot")
	peaC, _ := s.ConceptByTemplate("a small green pea")
	if bananaC == nil || appleC == nil || carrotC == nil || peaC == nil {
		t.Fatal("all four sensory member concepts must distil")
	}

	// Ground two first-order classes (fruit and vegetable) in BOTH concepts AND
	// episodic prototypes (matching real grown brains) plus a weak residual
	// naming bond from "fruit" to banana.
	fruit := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "fruit",
		Template: "abs:en:fruit", Category: "noun", Time: base}
	veg := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "vegetable",
		Template: "abs:en:vegetable", Category: "noun", Time: base}
	if _, err := s.Encode(fruit); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Encode(veg); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uint64{bananaC.ID, appleC.ID, bananaEps[0].id} {
		_ = s.SetLinkRel(fruit.ID, id, memory.RelGrounds, 0.5)
	}
	for _, id := range []uint64{carrotC.ID, peaC.ID, carrotEps[0].id} {
		_ = s.SetLinkRel(veg.ID, id, memory.RelGrounds, 0.5)
	}
	wFruit, _, _ := s.WordNode("fruit", "en", limbic.State{}, base)
	wVeg, _, _ := s.WordNode("vegetable", "en", limbic.State{}, base)
	_ = s.SetLinkRel(wFruit.ID, fruit.ID, memory.RelNames, 0.8)
	_ = s.SetLinkRel(wFruit.ID, bananaC.ID, memory.RelNames, 0.2) // residual co-naming
	_ = s.SetLinkRel(wVeg.ID, veg.ID, memory.RelNames, 0.8)
	_ = s.SetLinkRel(wVeg.ID, carrotC.ID, memory.RelNames, 0.2)

	// Teach a second-order category word "produce" across fruit and vegetable
	// while thick concrete members (banana, carrot) are also warm in mind.
	for range 3 {
		d.ws.clear()
		d.warmConcepts([]*memory.Fragment{wFruit}, exciteSpeech)
		d.ws.excite(carrotC.ID, exciteSpeech*0.5) // lingering distractor
		anc := d.attentionAnchors()
		if len(anc) != 1 || anc[0].id != fruit.ID {
			t.Fatalf("expected structural class anchor on fruit (%d), got %+v", fruit.ID, anc)
		}
		d.mintWords("produce", "en", 0, anc, false)

		d.ws.clear()
		d.warmConcepts([]*memory.Fragment{wVeg}, exciteSpeech)
		d.ws.excite(bananaC.ID, exciteSpeech*0.5) // lingering distractor
		anc = d.attentionAnchors()
		if len(anc) != 1 || anc[0].id != veg.ID {
			t.Fatalf("expected structural class anchor on vegetable (%d), got %+v", veg.ID, anc)
		}
		d.mintWords("produce", "en", 0, anc, false)
	}

	d.growConcepts()
	d.growAbstractions()

	produce, err := s.ConceptByTemplate("abs:en:produce")
	if err != nil || produce == nil {
		t.Fatal("second-order category abs:en:produce should be minted")
	}
	if !d.isA(fruit.ID, produce.ID) || !d.isA(veg.ID, produce.ID) {
		t.Fatalf("produce should ground in fruit and vegetable classes; fruit=%v veg=%v",
			d.isA(fruit.ID, produce.ID), d.isA(veg.ID, produce.ID))
	}
	// Transitively, members of fruit and vegetable now climb to produce!
	if !d.isA(bananaC.ID, produce.ID) || !d.isA(carrotC.ID, produce.ID) {
		t.Fatalf("members should climb through second-order class produce; banana=%v carrot=%v",
			d.isA(bananaC.ID, produce.ID), d.isA(carrotC.ID, produce.ID))
	}
}

// Epistemic kinds live as first-class concepts in the graph (observed,
// theoretical, inferred, executed), survive consolidated sleep, answer
// direct epistemic queries, and dispatch theoretical chains through the
// coherence disposer (hedged "Probably", never faking firm "Yes").
func TestEpistemicKindsAndTheoreticalCoherenceClimbing(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	// Ground one observed concept via perception.
	base := time.Now().Add(-2 * time.Hour)
	feedShape(t, s, "vision", "a small black cat", 4, base)
	if _, err := s.MergeDuplicates(); err != nil {
		t.Fatal(err)
	}
	calm(d)
	d.growConcepts()
	catC, _ := s.ConceptByTemplate("a small black cat")
	if catC == nil {
		t.Fatal("cat concept should distil")
	}
	wCat, _, _ := s.WordNode("cat", "en", limbic.State{}, base)
	_ = s.SetLinkRel(wCat.ID, catC.ID, memory.RelNames, 0.8)

	// Explicitly mark a theoretical domain and build a 3-hop told-only hierarchy:
	// lemma -> theorem -> proposition (zero percepts!).
	say(t, d, "a proposition is theoretical")
	say(t, d, "a theorem is a proposition")
	say(t, d, "a lemma is a theorem")

	// Run 30 nights of consolidated sleep to verify epistemic nodes and edges persist.
	for range 30 {
		d.sleepCycle()
	}

	// Query epistemic kinds directly.
	qProp := strings.ToLower(say(t, d, "what kind of knowledge is a proposition?").Say)
	if !strings.Contains(qProp, "theoretical") {
		t.Fatalf("expected proposition to report theoretical, got %q", qProp)
	}
	qLemma := strings.ToLower(say(t, d, "is a lemma theoretical?").Say)
	if !strings.Contains(qLemma, "yes") || !strings.Contains(qLemma, "theoretical") {
		t.Fatalf("expected lemma to be tagged theoretical, got %q", qLemma)
	}
	qCat := strings.ToLower(say(t, d, "is a cat observed?").Say)
	if !strings.Contains(qCat, "yes") || !strings.Contains(qCat, "observed") {
		t.Fatalf("expected perceived cat to report observed, got %q", qCat)
	}
	qCatTheory := strings.ToLower(say(t, d, "is a cat theoretical?").Say)
	if !strings.Contains(qCatTheory, "no") || !strings.Contains(qCatTheory, "observed") {
		t.Fatalf("expected perceived cat not to be theoretical, got %q", qCatTheory)
	}

	// Coherence disposer climbs multi-hop theoretical chain (lemma -> theorem -> proposition)
	// and answers honestly hedged ("Probably"), never faking firm perception ("Yes").
	climb := strings.ToLower(say(t, d, "is a lemma a proposition?").Say)
	if !strings.Contains(climb, "probably") {
		t.Fatalf("expected multi-hop theoretical hierarchy to answer hedged 'probably', got %q", climb)
	}
	// Unrelated non-member still answers No.
	unrelated := strings.ToLower(say(t, d, "is a cat a proposition?").Say)
	if strings.Contains(unrelated, "yes") || strings.Contains(unrelated, "probably") {
		t.Fatalf("expected cat not to be a proposition, got %q", unrelated)
	}
}

// Copular statements ("a colour is a quality", "a living thing is a thing",
// "toronto is a city") must never bleed their words onto warm superordinate
// classes via bindAttention, never form mutual grounding cycles, and never
// mint a relation that shadows an already-grounded noun category.
func TestCopularTellingDoesNotBleedIntoWarmClassOrMintCategoryRelation(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.OstensiveCoreEnabled = true
	s.SpareOstension = true

	base := time.Now().Add(-2 * time.Hour)
	feedShape(t, s, "vision", "a bustling quarter toronto", 5, base)
	feedShape(t, s, "vision", "a tiled rooftop alexandria", 5, base.Add(time.Minute))
	feedShape(t, s, "vision", "a small brown dog", 5, base.Add(2*time.Minute))
	feedShape(t, s, "vision", "a tall green elm", 5, base.Add(3*time.Minute))
	if _, err := s.MergeDuplicates(); err != nil {
		t.Fatal(err)
	}
	calm(d)
	d.growConcepts()

	torontoC, _ := s.ConceptByTemplate("a bustling quarter toronto")
	alexC, _ := s.ConceptByTemplate("a tiled rooftop alexandria")
	dogC, _ := s.ConceptByTemplate("a small brown dog")
	elmC, _ := s.ConceptByTemplate("a tall green elm")
	if torontoC == nil || alexC == nil || dogC == nil || elmC == nil {
		t.Fatal("all four sensory concepts must distil")
	}

	city := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "city",
		Template: "abs:en:city", Category: "noun", Time: base}
	animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
		Template: "abs:en:animal", Category: "noun", Time: base}
	thing := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "thing",
		Template: "abs:en:thing", Category: "noun", Time: base}
	for _, c := range []*memory.Fragment{city, animal, thing} {
		if _, err := s.Encode(c); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.SetLinkRel(city.ID, torontoC.ID, memory.RelGrounds, 0.8)
	_ = s.SetLinkRel(city.ID, alexC.ID, memory.RelGrounds, 0.8)
	_ = s.SetLinkRel(animal.ID, dogC.ID, memory.RelGrounds, 0.8)
	for _, id := range []uint64{torontoC.ID, alexC.ID, dogC.ID, elmC.ID} {
		_ = s.SetLinkRel(thing.ID, id, memory.RelGrounds, 0.8)
	}

	wToronto, _, _ := s.WordNode("toronto", "en", limbic.State{}, base)
	wCity, _, _ := s.WordNode("city", "en", limbic.State{}, base)
	wAnimal, _, _ := s.WordNode("animal", "en", limbic.State{}, base)
	wThing, _, _ := s.WordNode("thing", "en", limbic.State{}, base)
	_ = s.SetLinkRel(wToronto.ID, torontoC.ID, memory.RelNames, 0.8)
	_ = s.SetLinkRel(wCity.ID, city.ID, memory.RelNames, 0.8)
	_ = s.SetLinkRel(wAnimal.ID, animal.ID, memory.RelNames, 0.8)
	_ = s.SetLinkRel(wThing.ID, thing.ID, memory.RelNames, 0.8)

	// 1. Bare proper-noun copular statements must never mint rel:en:city or
	// destroy abs:en:city across sleep.
	for range 3 {
		say(t, d, "toronto is a city")
	}
	if rel, _ := s.ConceptByTemplate("rel:en:city"); rel != nil {
		t.Fatalf("bare proper-noun copular statement must not mint rel:en:city, got %+v", rel)
	}

	// 2. Copular statements spoken while abs:en:thing and abs:en:animal sit
	// warm in workspace must not bind "colour" or "living" onto abs:en:thing.
	for range 5 {
		d.ws.clear()
		d.ws.excite(thing.ID, exciteSpeech)
		d.ws.excite(animal.ID, exciteSpeech)
		say(t, d, "a colour is a quality")
		say(t, d, "a living thing is a thing")
	}

	d.sleepCycle()

	if c, _ := s.ConceptByTemplate("abs:en:colour"); c != nil && d.isA(thing.ID, c.ID) {
		t.Fatalf("abs:en:colour must not ground abs:en:thing")
	}
	if c, _ := s.ConceptByTemplate("abs:en:living"); c != nil && d.isA(thing.ID, c.ID) {
		t.Fatalf("abs:en:living must not ground abs:en:thing")
	}
	if d.isA(dogC.ID, city.ID) {
		t.Fatalf("dog must not become a city")
	}
	if !d.isA(torontoC.ID, city.ID) {
		t.Fatalf("toronto must remain grounded in abs:en:city after sleep")
	}
}
