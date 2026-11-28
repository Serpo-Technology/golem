package daemon

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"golem/internal/memory"
)

// Settled semantic structure (sensory prototypes, their concepts and names,
// ostended categories, covered class-over-class rungs, and live propositions)
// must survive 160 nights of moving on to other domains without external
// rehearsal, while transient noise and ambient sub-conscious fragments still
// decay and prune cleanly.
func TestSemanticCoreSurvivesLongSequentialDrift(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.cfg.OstensiveCoreEnabled = true
	s.SpareOstension = true

	base := time.Now().Add(-2 * time.Hour)
	shapes := []struct {
		caption string
		name    string
		trName  string
	}{
		{"a small black cat", "cat", ""},
		{"a small brown dog", "dog", "köpek"},
		{"a gray wolf", "wolf", ""},
		{"a golden lion", "lion", ""},
	}
	// Teach before merge, matching real waking experience: each showing earns
	// temporal and ostension edges that fold onto the prototype during merge.
	for i, sh := range shapes {
		moments := feedShape(t, s, "vision", sh.caption, 4, base.Add(time.Duration(i)*time.Minute))
		for _, m := range moments {
			anc := []recentMoment{{id: m.id, template: sh.caption, channel: "vision", at: m.at}}
			for _, pair := range []struct{ word, lang string }{
				{sh.name, "en"},
				{sh.trName, "tr"},
				{"mammal", "en"},
				{"animal", "en"},
			} {
				if pair.word == "" {
					continue
				}
				ws := d.mintWords(pair.word, pair.lang, 0, anc, true)
				for _, w := range ws {
					if err := s.LinkRel(w.ID, m.id, memory.RelOstends, linkWeight); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	d.sleepCycle()
	d.sleepCycle()

	// Record original concept IDs and verify all English + Turkish names bonded
	// before the drift begins.
	origIDs := make(map[string]uint64, len(shapes))
	for _, sh := range shapes {
		c, err := s.ConceptByTemplate(sh.caption)
		if err != nil || c == nil {
			t.Fatalf("concept %q should exist after initial sleep", sh.caption)
		}
		origIDs[sh.caption] = c.ID
		if got := d.resolveConcept(sh.name); got == nil || got.ID != c.ID {
			t.Fatalf("name %q should resolve to %q before drift: got %v", sh.name, sh.caption, got)
		}
		if sh.trName != "" {
			if got := d.resolveConcept(sh.trName); got == nil || got.ID != c.ID {
				t.Fatalf("Turkish name %q should resolve to %q before drift: got %v", sh.trName, sh.caption, got)
			}
		}
	}
	mammal, _ := s.ConceptByTemplate("abs:en:mammal")
	animal, _ := s.ConceptByTemplate("abs:en:animal")
	if mammal == nil || animal == nil {
		t.Fatalf("expected abs:en:mammal and abs:en:animal after initial sleep, got %v %v (log: %s)", mammal, animal, logBuf.String())
	}
	// Wire the class-over-class rung by telling animal in mammal's company.
	wAnimal, _, err := s.WordNode("animal", "en", d.chem.Snapshot(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(wAnimal.ID, mammal.ID, memory.RelTemporal, 0.9); err != nil {
		t.Fatal(err)
	}

	// Add a live proposition ("a dog chased a cat"), a told-is-a, and a denial.
	relChase := &memory.Fragment{
		Kind: memory.KindConcept, Channel: "concept", Content: "chase",
		Template: "rel:en:chase", Category: "relation", Time: time.Now(),
	}
	if _, err := s.Encode(relChase); err != nil {
		t.Fatal(err)
	}
	propMoment := &memory.Fragment{
		Kind: memory.KindEpisodic, Channel: "tell", Content: "a dog chased a cat",
		Template: "a dog chased a cat", Weight: 1.0, Surprise: 1.0, Time: time.Now(),
	}
	if _, err := s.Encode(propMoment); err != nil {
		t.Fatal(err)
	}
	dogID := origIDs["a small brown dog"]
	catID := origIDs["a small black cat"]
	if err := s.Propose(relChase.ID, propMoment.ID, dogID, catID, 0.75); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(catID, mammal.ID, memory.RelToldIsA, 0.65); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(catID, dogID, denyRel("fly"), 0.70); err != nil {
		t.Fatal(err)
	}

	// Add transient unconsolidated noise and a sub-conscious ambient trace.
	if _, err := s.Encode(&memory.Fragment{
		Kind: memory.KindEpisodic, Channel: "syslog", Content: "transient hallway noise",
		Template: "transient hallway noise", Weight: 0.6, Surprise: 0.5, Time: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Encode(&memory.Fragment{
		Kind: memory.KindEpisodic, Channel: "vitals", Content: "ambient hum",
		Template: "ambient hum", Weight: 0.35, Mass: 0.3, Submass: 0.3, Surprise: 0.5, Time: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}

	d.sleepCycle()
	if strings.Contains(logBuf.String(), "sleep error:") {
		t.Fatalf("unexpected sleep error: %s", logBuf.String())
	}
	if w := edgeWeightRel(t, s, animal.ID, mammal.ID, memory.RelGrounds); w < absPwcFloor {
		t.Fatalf("expected animal->mammal rung before drift, got %.3f", w)
	}

	// Simulate 160 nights in unrelated domains with zero rehearsal of Domain 1.
	for night := range 160 {
		if night == 50 {
			other := feedShape(t, s, "vision", "a tall green pine", 4, time.Now())
			for _, m := range other {
				d.mintWords("pine", "en", 0, []recentMoment{m}, true)
			}
		}
		d.sleepCycle()
	}
	if strings.Contains(logBuf.String(), "sleep error:") {
		t.Fatalf("unexpected sleep error during drift: %s", logBuf.String())
	}

	// Verify Domain 1 sensory concepts kept their original IDs and names.
	for _, sh := range shapes {
		c, err := s.ConceptByTemplate(sh.caption)
		if err != nil || c == nil {
			t.Fatalf("concept %q disappeared after 160 nights", sh.caption)
		}
		if c.ID != origIDs[sh.caption] {
			t.Fatalf("concept %q died and re-minted: id %d -> %d", sh.caption, origIDs[sh.caption], c.ID)
		}
		if got := d.resolveConcept(sh.name); got == nil || got.ID != c.ID {
			t.Fatalf("name %q no longer resolves to %q after 160 nights: got %v", sh.name, sh.caption, got)
		}
		if sh.trName != "" {
			if got := d.resolveConcept(sh.trName); got == nil || got.ID != c.ID {
				t.Fatalf("Turkish name %q no longer resolves to %q after 160 nights: got %v", sh.trName, sh.caption, got)
			}
		}
		if w := edgeWeightRel(t, s, mammal.ID, c.ID, memory.RelGrounds); w < absPwcFloor {
			t.Fatalf("mammal lost grounding to %q after 160 nights: w=%.4f", sh.caption, w)
		}
		if w := edgeWeightRel(t, s, animal.ID, c.ID, memory.RelGrounds); w < absPwcFloor {
			t.Fatalf("animal lost grounding to %q after 160 nights: w=%.4f", sh.caption, w)
		}
	}

	// Covered class-over-class rung animal -> mammal must still stand firmly.
	if w := edgeWeightRel(t, s, animal.ID, mammal.ID, memory.RelGrounds); w < absPwcFloor {
		t.Fatalf("covered class rung animal->mammal eroded after 160 nights: w=%.4f", w)
	}

	// Live proposition, told-is-a, and denial must preserve their weights.
	if w := edgeWeightRel(t, s, relChase.ID, propMoment.ID, memory.RelGrounds); w < 0.74 {
		t.Fatalf("proposition grounds edge eroded after 160 nights: w=%.4f", w)
	}
	if w := edgeWeightRel(t, s, propMoment.ID, dogID, memory.RelAgent); w < 0.74 {
		t.Fatalf("proposition agent edge eroded after 160 nights: w=%.4f", w)
	}
	if w := edgeWeightRel(t, s, propMoment.ID, catID, memory.RelPatient); w < 0.74 {
		t.Fatalf("proposition patient edge eroded after 160 nights: w=%.4f", w)
	}
	if w := edgeWeightRel(t, s, catID, mammal.ID, memory.RelToldIsA); w < 0.64 {
		t.Fatalf("told_isa edge eroded after 160 nights: w=%.4f", w)
	}
	if w := edgeWeightRel(t, s, catID, dogID, denyRel("fly")); w < 0.69 {
		t.Fatalf("deny edge eroded after 160 nights: w=%.4f", w)
	}

	// Transient noise and sub-conscious ambient fragments must still prune.
	if held(t, s, memory.KindEpisodic, "transient hallway noise") {
		t.Fatal("transient unconsolidated episode should have pruned after 160 nights")
	}
	if held(t, s, memory.KindEpisodic, "ambient hum") {
		t.Fatal("sub-conscious ambient fragment should have pruned after 160 nights")
	}
}

// Retracting a proposition drops its role edges; consolidated sleep must NOT
// spare the orphaned relation->moment grounding edge, letting it decay away
// and the retracted moment prune once disconnected.
func TestRetractedPropositionStillDecaysUnderConsolidatedSleep(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	dog := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "a small brown dog",
		Template: "a small brown dog", Category: "noun", Time: time.Now()}
	cat := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "a small black cat",
		Template: "a small black cat", Category: "noun", Time: time.Now()}
	rel := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "chase",
		Template: "rel:en:chase", Category: "relation", Time: time.Now()}
	for _, f := range []*memory.Fragment{dog, cat, rel} {
		if _, err := s.Encode(f); err != nil {
			t.Fatal(err)
		}
	}
	wChase, _, err := s.WordNode("chase", "en", d.chem.Snapshot(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(wChase.ID, rel.ID, memory.RelNames, 0.9); err != nil {
		t.Fatal(err)
	}
	propMoment := &memory.Fragment{
		Kind: memory.KindEpisodic, Channel: "tell", Content: "a dog chased a cat",
		Template: "a dog chased a cat", Weight: 0.8, Surprise: 0.5, Time: time.Now(),
	}
	if _, err := s.Encode(propMoment); err != nil {
		t.Fatal(err)
	}
	if err := s.Propose(rel.ID, propMoment.ID, dog.ID, cat.ID, 0.8); err != nil {
		t.Fatal(err)
	}

	retracted := d.retractProposition("chase", dog.ID, cat.ID)
	if len(retracted) != 1 {
		t.Fatalf("expected 1 retracted moment, got %d", len(retracted))
	}
	// Decay the orphaned relation->moment grounds edge below linkFloor (~138 nights)
	// and then let the disconnected moment prune below PruneFloor.
	for range 180 {
		d.sleepCycle()
	}
	if strings.Contains(logBuf.String(), "sleep error:") {
		t.Fatalf("unexpected sleep error: %s", logBuf.String())
	}
	if w := edgeWeightRel(t, s, rel.ID, propMoment.ID, memory.RelGrounds); w != 0 {
		t.Fatalf("retracted proposition grounds edge should have decayed away, got %.4f", w)
	}
	if held(t, s, memory.KindEpisodic, "a dog chased a cat") {
		t.Fatal("retracted proposition moment should prune once disconnected")
	}
}

// Once a category word's transient temporal links fade completely, its surviving
// ostension edges must still drive growAbstractions across many nights so the
// category stays grounded above absPwcFloor.
func TestOstendedCategorySurvivesAfterTemporalDecay(t *testing.T) {
	d, s := testDaemon(t)
	d.cfg.OstensiveCoreEnabled = true
	s.SpareOstension = true

	base := time.Now().Add(-time.Hour)
	cities := []struct {
		caption string
		name    string
	}{
		{"a sunlit marble plaza in rome", "rome"},
		{"a canal bridge in venice", "venice"},
		{"a riverside tower in paris", "paris"},
	}
	for i, c := range cities {
		moments := feedShape(t, s, "vision", c.caption, 4, base.Add(time.Duration(i)*time.Minute))
		for _, m := range moments {
			anc := []recentMoment{{id: m.id, template: c.caption, channel: "vision", at: m.at}}
			for _, word := range []string{c.name, "city"} {
				ws := d.mintWords(word, "en", 0, anc, true)
				for _, w := range ws {
					if err := s.LinkRel(w.ID, m.id, memory.RelOstends, linkWeight); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	d.sleepCycle()
	d.sleepCycle()

	wCity, _, err := s.WordNode("city", "en", d.chem.Snapshot(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Simulate complete decay of all temporal links on "city", then run 60 nights.
	if err := s.DropRelFrom([]uint64{wCity.ID}, memory.RelTemporal); err != nil {
		t.Fatal(err)
	}
	for range 60 {
		d.sleepCycle()
	}

	absCity, err := s.ConceptByTemplate("abs:en:city")
	if err != nil || absCity == nil {
		t.Fatal("abs:en:city should still exist after 60 nights without temporal links")
	}
	for _, c := range cities {
		con, _ := s.ConceptByTemplate(c.caption)
		if con == nil {
			t.Fatalf("missing concept %q", c.caption)
		}
		if w := edgeWeightRel(t, s, absCity.ID, con.ID, memory.RelGrounds); w < absPwcFloor {
			t.Fatalf("abs:en:city lost member %q after 60 nights without temporal links: w=%.4f", c.caption, w)
		}
	}
}

// A dual-exemplar basic noun with live direct ostension must not have its
// earned RelNames bonds crushed under namesWriteFloor while transient
// RelTemporal links decay toward namesEvidenceFloor against namesSmoothing.
func TestOstendedDualExemplarRelNamesSurvivesLongSleep(t *testing.T) {
	d, s := testDaemon(t)
	d.cfg.OstensiveCoreEnabled = true
	d.cfg.OstensiveNamingEnabled = true
	s.SpareOstension = true

	base := time.Now().Add(-time.Hour)
	exemplars := []string{"a barn owl on a branch", "a snowy owl in flight"}
	for i, cap := range exemplars {
		moments := feedShape(t, s, "vision", cap, 4, base.Add(time.Duration(i)*time.Minute))
		for _, m := range moments {
			anc := []recentMoment{{id: m.id, template: cap, channel: "vision", at: m.at}}
			ws := d.mintWords("owl", "en", 0, anc, true)
			for _, w := range ws {
				if err := s.LinkRel(w.ID, m.id, memory.RelOstends, linkWeight); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	d.sleepCycle()
	d.sleepCycle()

	wOwl, _, err := s.WordNode("owl", "en", d.chem.Snapshot(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for range 80 {
		d.sleepCycle()
	}
	for _, cap := range exemplars {
		con, _ := s.ConceptByTemplate(cap)
		if con == nil {
			t.Fatalf("missing exemplar concept %q", cap)
		}
		if w := edgeWeightRel(t, s, wOwl.ID, con.ID, memory.RelNames); w < namesWriteFloor {
			t.Fatalf("owl RelNames weight to %q eroded below namesWriteFloor after 80 sleeps: w=%.4f", cap, w)
		}
	}
}
