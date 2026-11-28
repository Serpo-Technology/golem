package attention

import (
	"fmt"
	"testing"
)

// A fresh anomaly must clear the consciousness gate, and repetition must
// drag it back below the gate on the window's timescale.
// gateBits mirrors the configured default surprise threshold: the
// absolute floor an anomaly must clear.
const gateBits = 2.0

func TestHabituation(t *testing.T) {
	p := NewPredictor(100)
	for range 60 {
		p.Learn("Ping seq=<n> latency=<n>ms")
	}

	first := p.Surprise("Disk full on <path>")
	if first < gateBits {
		t.Fatalf("fresh anomaly should clear the gate, got %.2f bits", first)
	}

	for range 25 {
		p.Learn("Disk full on <path>")
	}
	after := p.Surprise("Disk full on <path>")
	if after >= gateBits {
		t.Fatalf("repeated anomaly should habituate below %.1f bits, got %.2f", gateBits, after)
	}
	if after >= first {
		t.Fatalf("surprise should fall with repetition: first %.2f, after %.2f", first, after)
	}
}

// When the channel's content changes wholesale, the old regime must fade
// from the model and become surprising again.
func TestForgettingDrift(t *testing.T) {
	p := NewPredictor(100)
	for range 300 {
		p.Learn("old normal")
	}
	if s := p.Surprise("old normal"); s > 0.5 {
		t.Fatalf("the current regime should be unsurprising, got %.2f bits", s)
	}

	for range 400 {
		p.Learn("new normal")
	}
	if s := p.Surprise("old normal"); s < gateBits {
		t.Fatalf("a forgotten regime should be surprising again, got %.2f bits", s)
	}
}

// A pathological stream of all-unique templates must not grow the model
// without bound across unigrams, transitions, or skeletons.
func TestBoundedMemory(t *testing.T) {
	p := NewPredictor(100)
	for i := range 10000 {
		p.Learn(fmt.Sprintf("unique line %d", i))
	}
	if len(p.counts) > 600 {
		t.Fatalf("vocabulary should stay bounded, got %d entries", len(p.counts))
	}
	if p.total > 101 {
		t.Fatalf("total mass should stay within the window, got %.1f", p.total)
	}
	if len(p.trans) > 600 {
		t.Fatalf("transition table should stay bounded, got %d contexts", len(p.trans))
	}
	if len(p.skelCounts) > 600 {
		t.Fatalf("skeleton table should stay bounded, got %d entries", len(p.skelCounts))
	}
}

// A familiar template arriving after the wrong predecessor must spike in
// surprise even though its flat unigram frequency is high.
func TestSequenceOrderAnomalyDetectsUnexpectedTransition(t *testing.T) {
	p := NewPredictor(256)
	for range 30 {
		p.Learn("test_pass")
		p.Learn("deploy")
		p.Learn("test_fail")
		p.Learn("rollback")
	}

	// Normal transition: test_pass -> deploy.
	p.Learn("test_pass")
	normal := p.Surprise("deploy")
	if normal > 0.5 {
		t.Fatalf("expected normal transition test_pass -> deploy to be unsurprising, got %.2f bits", normal)
	}

	// Anomalous order: test_fail -> deploy (deploy is common overall, never after test_fail).
	p.Learn("test_fail")
	anomaly := p.Surprise("deploy")
	if anomaly < gateBits {
		t.Fatalf("expected unexpected transition test_fail -> deploy to clear gate (%.1f bits), got %.2f bits", gateBits, anomaly)
	}
	if anomaly <= normal+2.0 {
		t.Fatalf("sequence anomaly (%.2f) should strongly exceed expected transition (%.2f)", anomaly, normal)
	}

	preds := p.PredictNext("test_fail", 2)
	if len(preds) == 0 || preds[0].Template != "rollback" || preds[0].Probability < 0.9 {
		t.Fatalf("expected PredictNext(test_fail) to predict rollback, got %+v", preds)
	}
}

// A repeating multi-step cycle should habituate well below the flat unigram
// entropy floor (log2(3) ~= 1.58 bits) because each step predicts the next.
func TestPeriodicCycleHabituatesBelowFlatUnigram(t *testing.T) {
	p := NewPredictor(256)
	cycle := []string{"step_a", "step_b", "step_c"}
	for range 25 {
		for _, step := range cycle {
			p.Learn(step)
		}
	}
	// Context is now step_c; step_a should be almost completely expected.
	got := p.Surprise("step_a")
	if got >= 0.4 {
		t.Fatalf("expected deterministic 3-step cycle to habituate below 0.4 bits, got %.2f bits", got)
	}
}

// When a template is unseen, sharing a familiar structural skeleton should
// rank strictly less surprising than an unrelated family while still clearing
// the novelty gate.
func TestStructuralSkeletonBackoffRanksFamiliarFamilyLower(t *testing.T) {
	p := NewPredictor(128)
	for range 60 {
		p.Learn("Ping seq=<n> latency=<n>ms")
	}
	sameFamily := p.Surprise("Ping seq=<n> jitter=<n>ms")
	alienFamily := p.Surprise("Disk full on <path>")
	if sameFamily < gateBits {
		t.Fatalf("unseen variant should still clear novelty gate, got %.2f bits", sameFamily)
	}
	if !(sameFamily < alienFamily) {
		t.Fatalf("same structural family (%.2f bits) should score lower than alien family (%.2f bits)", sameFamily, alienFamily)
	}
}

// Export and Seed must preserve unigrams, sequence transitions, and skeletons
// cleanly across daemon restarts, while still loading legacy flat unigram maps.
func TestExportSeedPreservesSequenceAndSkeletons(t *testing.T) {
	p := NewPredictor(256)
	for range 20 {
		p.Learn("build_ok")
		p.Learn("release")
	}
	exported := p.Export()

	restored := NewPredictor(256)
	restored.Seed(exported)
	if restored.Vocabulary() != p.Vocabulary() {
		t.Fatalf("vocabulary mismatch after restore: got %d, want %d", restored.Vocabulary(), p.Vocabulary())
	}
	preds := restored.PredictNext("build_ok", 1)
	if len(preds) != 1 || preds[0].Template != "release" || preds[0].Probability < 0.9 {
		t.Fatalf("transition prediction lost across Export/Seed: %+v", preds)
	}

	// Legacy unigram-only map still loads cleanly and populates skeletons.
	legacy := NewPredictor(128)
	legacy.Seed(map[string]float64{"Ping seq=<n> latency=<n>ms": 40})
	if legacy.Vocabulary() != 1 || legacy.Surprise("Ping seq=<n> latency=<n>ms") > 0.2 {
		t.Fatalf("legacy unigram seed failed: vocab=%d surprise=%.2f", legacy.Vocabulary(), legacy.Surprise("Ping seq=<n> latency=<n>ms"))
	}
}
