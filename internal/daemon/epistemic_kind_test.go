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
