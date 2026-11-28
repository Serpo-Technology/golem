package grammar

import "testing"

func TestInduceMorphRulesPrefixCircumfixAndConditional(t *testing.T) {
	// 1. Prefix rule induction.
	rules, irregs, ok := InduceMorphRules("repeat", [][2]string{
		{"do", "redo"},
		{"make", "remake"},
		{"write", "rewrite"},
	})
	if !ok || len(rules) != 1 || len(irregs) != 0 {
		t.Fatalf("expected 1 prefix rule and 0 irregs, got rules=%v irregs=%v ok=%v", rules, irregs, ok)
	}
	p := Compile([]Param{{Key: "infl:xx:repeat:50", Value: rules[0], Lang: "xx", Weight: 1}}, nil)
	if got, ok := p.InflectMemory("xx", "repeat", "build"); !ok || got != "rebuild" {
		t.Fatalf("prefix rule failed to generalize: got=%q ok=%v", got, ok)
	}

	// 2. Circumfix rule induction (German weak past participle ge-...-t).
	rules, irregs, ok = InduceMorphRules("participle", [][2]string{
		{"machen", "gemacht"},
		{"spielen", "gespielt"},
		{"kaufen", "gekauft"},
	})
	if !ok || len(rules) != 1 || len(irregs) != 0 {
		t.Fatalf("expected 1 circumfix rule, got rules=%v irregs=%v ok=%v", rules, irregs, ok)
	}
	p = Compile([]Param{{Key: "infl:de:participle:50", Value: rules[0], Lang: "de", Weight: 1}}, nil)
	if got, ok := p.InflectMemory("de", "participle", "sagen"); !ok || got != "gesagt" {
		t.Fatalf("circumfix rule failed to generalize: got=%q ok=%v", got, ok)
	}
	if stems := p.AnalyzeFeature("de", "participle", "gesagt"); len(stems) == 0 || stems[0] != "sagen" {
		t.Fatalf("circumfix reverse analysis failed: %v", stems)
	}

	// 3. Conditional suffix classes + irregular exception (Romance -ar / -er past + 1 irregular).
	rules, irregs, ok = InduceMorphRules("past3", [][2]string{
		{"hablar", "habló"},
		{"caminar", "caminó"},
		{"comer", "comió"},
		{"correr", "corrió"},
		{"ir", "fue"},
	})
	if !ok || len(rules) != 2 || len(irregs) != 1 || irregs[0][0] != "ir" || irregs[0][1] != "fue" {
		t.Fatalf("expected 2 conditional rules + 1 irregular (ir->fue), got rules=%v irregs=%v ok=%v", rules, irregs, ok)
	}
	var params []Param
	for i, r := range rules {
		params = append(params, Param{Key: "infl:es:past3:" + itoa((i+1)*10), Value: r, Lang: "es", Weight: 1})
	}
	for _, irr := range irregs {
		params = append(params, Param{Key: "irreg:es:past3:" + irr[0], Value: irr[1], Lang: "es", Weight: 1})
	}
	p = Compile(params, nil)
	if got, ok := p.InflectMemory("es", "past3", "mirar"); !ok || got != "miró" {
		t.Fatalf("es -ar rule failed: got=%q ok=%v", got, ok)
	}
	if got, ok := p.InflectMemory("es", "past3", "beber"); !ok || got != "bebió" {
		t.Fatalf("es -er rule failed: got=%q ok=%v", got, ok)
	}
	if got, ok := p.InflectMemory("es", "past3", "ir"); !ok || got != "fue" {
		t.Fatalf("es irregular failed: got=%q ok=%v", got, ok)
	}
}
