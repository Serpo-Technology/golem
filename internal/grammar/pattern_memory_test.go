package grammar

import (
	"testing"

	"golem/internal/memory"
)

func TestClausePatternsAndPolarStripAcrossTypologies(t *testing.T) {
	// Start from the seeded builtin curriculum and add Spanish (es) and German (de)
	// purely as Param rows, with zero Go language branches.
	entries := append([]Param(nil), Curriculum()...)
	extra := []Param{
		// Spanish (SVO, intonation polar questions, prepositions, analytic comparative)
		{Key: "order:es", Value: "svo", Lang: "es", Weight: 1},
		{Key: "profile:es:adposition", Value: "pre", Lang: "es", Weight: 1},
		{Key: "profile:es:article", Value: "pre", Lang: "es", Weight: 1},
		{Key: "profile:es:polar_q", Value: "intonation", Lang: "es", Weight: 1},
		{Key: "profile:es:negation", Value: "pre_verb", Lang: "es", Weight: 1},
		{Key: "profile:es:copula_present", Value: "required", Lang: "es", Weight: 1},
		{Key: "fw:es:el", Category: "det", Lang: "es", Weight: 1},
		{Key: "fw:es:la", Category: "det", Lang: "es", Weight: 1},
		{Key: "fw:es:un", Category: "det", Lang: "es", Weight: 1},
		{Key: "fw:es:una", Category: "det", Lang: "es", Weight: 1},
		{Key: "fw:es:es", Category: "cop", Lang: "es", Weight: 1},
		{Key: "fw:es:está", Category: "cop", Lang: "es", Weight: 1},
		{Key: "fw:es:qué", Category: "wh:what", Lang: "es", Weight: 1},
		{Key: "fw:es:que", Category: "than", Lang: "es", Weight: 1},
		{Key: "fw:es:no", Category: "neg", Lang: "es", Weight: 1},
		{Key: "prep:es:on", Value: "sobre", Lang: "es", Weight: 1},
		{Key: "prep:es:in", Value: "en", Lang: "es", Weight: 1},
		{Key: "prep:es:under", Value: "bajo", Lang: "es", Weight: 1},
		{Key: "poss:es:tener", Value: "tener", Lang: "es", Weight: 1},
		{Key: "cop:es:1sg", Value: "soy", Lang: "es", Weight: 1},
		{Key: "cop:es:1sg.neg", Value: "no soy", Lang: "es", Weight: 1},
		{Key: "cop:es:3sg", Value: "es", Lang: "es", Weight: 1},
		{Key: "cop:es:3sg.neg", Value: "no es", Lang: "es", Weight: 1},
		{Key: "surface:es:article", Value: "el", Lang: "es", Weight: 1},
		{Key: "surface:es:cop", Value: "está", Lang: "es", Weight: 1},
		{Key: "surface:es:more", Value: "más", Lang: "es", Weight: 1},
		{Key: "surface:es:less", Value: "menos", Lang: "es", Weight: 1},
		{Key: "surface:es:than", Value: "que", Lang: "es", Weight: 1},
		{Key: "pat:es:locative:prep", Value: "{figure} {cop} {prep:loc} {ground}", Lang: "es", Weight: 1},
		{Key: "pat:es:locative:say", Value: "{figure:def} {cop} {prep:loc} {ground:def}", Lang: "es", Weight: 1},

		// German (SVO/V2 inversion polar questions, prepositions, suffix comparative)
		{Key: "order:de", Value: "svo", Lang: "de", Weight: 1},
		{Key: "profile:de:adposition", Value: "pre", Lang: "de", Weight: 1},
		{Key: "profile:de:article", Value: "pre", Lang: "de", Weight: 1},
		{Key: "profile:de:polar_q", Value: "inversion", Lang: "de", Weight: 1},
		{Key: "profile:de:negation", Value: "post_verb", Lang: "de", Weight: 1},
		{Key: "profile:de:copula_present", Value: "required", Lang: "de", Weight: 1},
		{Key: "fw:de:der", Category: "det", Lang: "de", Weight: 1},
		{Key: "fw:de:die", Category: "det", Lang: "de", Weight: 1},
		{Key: "fw:de:das", Category: "det", Lang: "de", Weight: 1},
		{Key: "fw:de:dem", Category: "det", Lang: "de", Weight: 1},
		{Key: "fw:de:ist", Category: "cop", Lang: "de", Weight: 1},
		{Key: "fw:de:als", Category: "than", Lang: "de", Weight: 1},
		{Key: "fw:de:was", Category: "wh:what", Lang: "de", Weight: 1},
		{Key: "prep:de:on", Value: "auf", Lang: "de", Weight: 1},
		{Key: "prep:de:in", Value: "in", Lang: "de", Weight: 1},
		{Key: "prep:de:under", Value: "unter", Lang: "de", Weight: 1},
		{Key: "poss:de:haben", Value: "haben", Lang: "de", Weight: 1},
		{Key: "cop:de:3sg", Value: "ist", Lang: "de", Weight: 1},
		{Key: "cop:de:3sg.neg", Value: "ist nicht", Lang: "de", Weight: 1},
		{Key: "surface:de:article", Value: "der", Lang: "de", Weight: 1},
		{Key: "surface:de:than", Value: "als", Lang: "de", Weight: 1},
		{Key: "pat:de:locative:prep", Value: "{figure} {cop} {prep:loc} {ground}", Lang: "de", Weight: 1},
	}
	entries = append(entries, extra...)
	p := Compile(entries, nil)

	// 1. Unicode punctuation stripping preserves accented letters.
	toks, q := Tokenize("¿Está el gato sobre la mesa?")
	if !q {
		t.Fatal("expected inverted Spanish question mark to set question=true")
	}
	if len(toks) != 6 || toks[0] != "está" || toks[5] != "mesa" {
		t.Fatalf("unexpected Spanish tokens: %v", toks)
	}

	// 2. PolarStrip across all four typology strategies.
	if cl, past, ok := p.PolarStrip("en", "did the dog chase the cat?"); !ok || !past || cl != "the dog chase the cat" {
		t.Fatalf("en polar strip failed: cl=%q past=%v ok=%v", cl, past, ok)
	}
	if cl, _, ok := p.PolarStrip("tr", "köpek kediyi kovaladı mı"); !ok || cl != "köpek kediyi kovaladı" {
		t.Fatalf("tr polar strip failed: cl=%q ok=%v", cl, ok)
	}
	if cl, _, ok := p.PolarStrip("la", "amatne puella rosam?"); !ok || cl != "amat puella rosam" {
		t.Fatalf("la polar strip failed: cl=%q ok=%v", cl, ok)
	}
	if cl, _, ok := p.PolarStrip("es", "¿el perro persigue al gato?"); !ok || cl != "el perro persigue al gato" {
		t.Fatalf("es intonation polar strip failed: cl=%q ok=%v", cl, ok)
	}
	if _, _, ok := p.PolarStrip("es", "¿es un perro un animal?"); ok {
		t.Fatal("es copula-initial question should decline PolarStrip so planIsA handles it")
	}
	if cl, _, ok := p.PolarStrip("de", "jagt der hund die katze?"); !ok || cl != "der hund jagt die katze" {
		t.Fatalf("de V2 inversion polar strip failed: cl=%q ok=%v", cl, ok)
	}

	// 3. Clause pattern comprehension and realization in Spanish, German, and Latin.
	concepts := map[string]*memory.Fragment{
		"gato":  {ID: 1, Content: "cat"},
		"mesa":  {ID: 2, Content: "table"},
		"katze": {ID: 1, Content: "cat"},
		"tisch": {ID: 2, Content: "table"},
		"rosa":  {ID: 3, Content: "rose"},
		"mensa": {ID: 2, Content: "table"},
	}
	resolve := func(s string) *memory.Fragment { return concepts[s] }

	esToks, _ := Tokenize("el gato está sobre la mesa")
	esMatch, ok := p.MatchClausePattern("es", "locative", esToks, resolve)
	if !ok || esMatch.Concepts["figure"].ID != 1 || esMatch.Concepts["ground"].ID != 2 || esMatch.Strings["prep"] != "on" {
		t.Fatalf("es locative pattern failed: ok=%v match=%+v", ok, esMatch)
	}
	esLine, ok := p.RealizeClausePattern("es", "locative", "say", map[string]string{
		"figure": "gato", "prep": "on", "ground": "mesa",
	})
	if !ok || esLine != "El gato está sobre el mesa." {
		t.Fatalf("es locative realization unexpected: ok=%v line=%q", ok, esLine)
	}

	deToks, _ := Tokenize("die katze ist auf dem tisch")
	deMatch, ok := p.MatchClausePattern("de", "locative", deToks, resolve)
	if !ok || deMatch.Concepts["figure"].ID != 1 || deMatch.Concepts["ground"].ID != 2 || deMatch.Strings["prep"] != "on" {
		t.Fatalf("de locative pattern failed: ok=%v match=%+v", ok, deMatch)
	}

	laToks, _ := Tokenize("rosa super mensa est")
	laMatch, ok := p.MatchClausePattern("la", "locative", laToks, resolve)
	if !ok || laMatch.Concepts["figure"].ID != 3 || laMatch.Concepts["ground"].ID != 2 || laMatch.Strings["prep"] != "on" {
		t.Fatalf("la locative pattern failed: ok=%v match=%+v", ok, laMatch)
	}

	// 4. Comparative frame parsing in Spanish ("más ... que") and German ("... als").
	fES := p.ParseHint("el perro es más grande que el gato", "es", resolve)
	if !fES.Comparative || fES.Action.Phrase != "más grande" || fES.Agent.Phrase != "perro" || fES.Patient.Phrase != "gato" {
		t.Fatalf("es comparative parse failed: %+v", fES)
	}
	fDE := p.ParseHint("der hund ist schneller als die katze", "de", resolve)
	if !fDE.Comparative || fDE.Action.Phrase != "schneller" || fDE.Agent.Phrase != "hund" || fDE.Patient.Phrase != "katze" {
		t.Fatalf("de comparative parse failed: %+v", fDE)
	}
}
