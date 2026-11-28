package grammar

import (
	"slices"
	"testing"

	"golem/internal/memory"
)

// Memory-resident morphology rules seeded in seed.txt must reproduce English,
// Turkish, and Latin inflection and reverse lemmatization identically.
func TestMemoryMorphologyParityWithBuiltinRules(t *testing.T) {
	p := Builtin()

	// English plurals (regular + irregular).
	for _, noun := range []string{"cat", "box", "church", "city", "day", "leaf", "knife", "child", "mouse", "person", "sheep"} {
		want := pluralEN(noun)
		if got, ok := p.InflectMemory("en", "plural", noun); !ok || got != want {
			t.Errorf("en plural(%q) = (%q, %v), want %q", noun, got, ok, want)
		}
		if got := p.PluralNoun("en", noun); got != want {
			t.Errorf("PluralNoun(en, %q) = %q, want %q", noun, got, want)
		}
	}

	// English past and third-person singular.
	for _, verb := range []string{"walk", "chase", "try", "play", "watch", "go"} {
		if got, ok := p.InflectMemory("en", "past", verb); !ok || got != pastEN(verb) {
			t.Errorf("en past(%q) = (%q, %v), want %q", verb, got, ok, pastEN(verb))
		}
		if got, ok := p.InflectMemory("en", "pres3", verb); !ok || got != thirdPersonEN(verb) {
			t.Errorf("en pres3(%q) = (%q, %v), want %q", verb, got, ok, thirdPersonEN(verb))
		}
	}

	// English indefinite article selection.
	for _, np := range []string{"cat", "apple", "hour", "user", "uniform", "honest person", "owl"} {
		want := Indefinite(np)
		if got := p.IndefiniteIn("en", np); got != want {
			t.Errorf("IndefiniteIn(en, %q) = %q, want %q", np, got, want)
		}
	}

	// Turkish harmony, consonant devoicing, consonant softening, and reverse analysis.
	trCases := []struct{ feat, stem, want string }{
		{"past", "kovala", "kovaladı"},
		{"past", "gel", "geldi"},
		{"past", "bak", "baktı"},
		{"past", "gör", "gördü"},
		{"acc", "kedi", "kediyi"},
		{"acc", "köpek", "köpeği"},
		{"abl", "ağaç", "ağaçtan"},
		{"loc", "masa", "masada"},
	}
	for _, tc := range trCases {
		got, ok := p.InflectMemory("tr", tc.feat, tc.stem)
		if !ok || got != tc.want {
			t.Errorf("tr %s(%q) = (%q, %v), want %q", tc.feat, tc.stem, got, ok, tc.want)
		}
		lemmas := p.AnalyzeFeature("tr", tc.feat, tc.want)
		if !slices.Contains(lemmas, tc.stem) {
			t.Errorf("tr AnalyzeFeature(%s, %q) = %v, want %q", tc.feat, tc.want, lemmas, tc.stem)
		}
	}

	// Latin case forward + backward.
	if got, ok := p.InflectMemory("la", "acc", "rosa"); !ok || got != "rosam" {
		t.Fatalf("la acc(rosa) = (%q, %v), want rosam", got, ok)
	}
	if got, ok := p.InflectMemory("la", "acc", "lupus"); !ok || got != "lupum" {
		t.Fatalf("la acc(lupus) = (%q, %v), want lupum", got, ok)
	}
	if lemmas := p.AnalyzeFeature("la", "acc", "rosam"); !slices.Contains(lemmas, "rosa") {
		t.Fatalf("la AnalyzeFeature(acc, rosam) = %v, want rosa", lemmas)
	}
}

// A completely new language (Spanish and German) compiled purely from Param
// rows with zero Go branches must inflect, pluralize, lemmatize, conjugate,
// negate, and fold diacritics out of the box.
func TestNewLanguagesFromMemoryParamsOnly(t *testing.T) {
	entries := []Param{
		// Spanish (SVO, pre-verb negation, diacritic fold, -ar/-er/-ir past).
		{Key: "order:es", Value: "svo", Lang: "es", Weight: 1.0},
		{Key: "profile:es:negation", Value: "pre_verb", Lang: "es", Weight: 1.0},
		{Key: "phon:es:diacritic_fold", Value: "a:á,e:é,i:í,o:ó,u:ú,n:ñ", Lang: "es", Weight: 1.0},
		{Key: "fw:es:el", Value: "el", Lang: "es", Category: "det", Weight: 1.0},
		{Key: "fw:es:la", Value: "la", Lang: "es", Category: "det", Weight: 1.0},
		{Key: "fw:es:un", Value: "un", Lang: "es", Category: "det", Weight: 1.0},
		{Key: "surface:es:article", Value: "el", Lang: "es", Weight: 1.0},
		{Key: "surface:es:coord", Value: "y", Lang: "es", Weight: 1.0},
		{Key: "surface:es:not", Value: "no", Lang: "es", Weight: 1.0},
		{Key: "infl:es:plural:10", Value: "rule|10|suffix||es|cond=C", Lang: "es", Weight: 1.0},
		{Key: "infl:es:plural:90", Value: "rule|90|suffix||s", Lang: "es", Weight: 1.0},
		{Key: "infl:es:past.3sg:10", Value: "rule|10|suffix|ar|ó|cond=ar", Lang: "es", Weight: 1.0},
		{Key: "infl:es:past.3sg:20", Value: "rule|20|suffix|er|ió|cond=er", Lang: "es", Weight: 1.0},
		{Key: "infl:es:past.3sg:30", Value: "rule|30|suffix|ir|ió|cond=ir", Lang: "es", Weight: 1.0},
		{Key: "infl:es:pres.3sg:10", Value: "rule|10|suffix|ar|a|cond=ar", Lang: "es", Weight: 1.0},
		{Key: "infl:es:pres.3sg:20", Value: "rule|20|suffix|er|e|cond=er", Lang: "es", Weight: 1.0},
		// German (SVO, post-verb negation, umlaut fold, regular -t/-te verb).
		{Key: "order:de", Value: "svo", Lang: "de", Weight: 1.0},
		{Key: "profile:de:negation", Value: "post_verb", Lang: "de", Weight: 1.0},
		{Key: "phon:de:diacritic_fold", Value: "a:ä,o:ö,u:ü", Lang: "de", Weight: 1.0},
		{Key: "fw:de:der", Value: "der", Lang: "de", Category: "det", Weight: 1.0},
		{Key: "fw:de:die", Value: "die", Lang: "de", Category: "det", Weight: 1.0},
		{Key: "surface:de:article", Value: "der", Lang: "de", Weight: 1.0},
		{Key: "surface:de:not", Value: "nicht", Lang: "de", Weight: 1.0},
		{Key: "infl:de:past.3sg:10", Value: "rule|10|suffix|en|te|cond=en", Lang: "de", Weight: 1.0},
		{Key: "infl:de:pres.3sg:10", Value: "rule|10|suffix|en|t|cond=en", Lang: "de", Weight: 1.0},
		{Key: "infl:de:plural:10", Value: "rule|10|suffix||e", Lang: "de", Weight: 1.0},
	}
	cxns := []Param{
		{Key: "acxn:es:transitive", Value: "agent/np/animate rel/v patient/np", Lang: "es", Category: "rel", Weight: 1.0},
		{Key: "acxn:de:transitive", Value: "agent/np/animate rel/v patient/np", Lang: "de", Category: "rel", Weight: 1.0},
	}
	p := Compile(entries, nil).SetArgConstructions(cxns)

	// Spanish generation, negation, plural, reverse lemmatization, and comprehension.
	if got := p.PluralNoun("es", "perro"); got != "perros" {
		t.Fatalf("es plural(perro) = %q, want perros", got)
	}
	if got := p.PluralNoun("es", "animal"); got != "animales" {
		t.Fatalf("es plural(animal) = %q, want animales", got)
	}
	if got := p.Lemma("es", "cazó"); got != "cazar" {
		t.Fatalf("es Lemma(cazó) = %q, want cazar", got)
	}
	if !p.VerbPast("es", "cazó") {
		t.Fatal("es VerbPast(cazó) should be true")
	}
	dog := &memory.Fragment{ID: 1, Content: "perro"}
	cat := &memory.Fragment{ID: 2, Content: "gato"}
	hunt := &memory.Fragment{ID: 3, Content: "cazar", Category: "relation"}
	resolveES := func(s string) *memory.Fragment {
		switch s {
		case "perro":
			return dog
		case "gato":
			return cat
		case "cazar":
			return hunt
		}
		return nil
	}
	m, ok := p.Comprehend("es", "el perro cazó el gato", resolveES, nil)
	if !ok || m.Roles["agent"].Concept != dog || m.Roles["patient"].Concept != cat || m.Relation.Concept != hunt || !m.Past {
		t.Fatalf("Spanish comprehension failed: ok=%v m=%+v", ok, m)
	}
	said, ok := p.Speak("es", Meaning{
		Relation: Term{Phrase: "cazar"},
		Roles:    map[string]Term{"agent": {Phrase: "perro", Definite: true}, "patient": {Phrase: "gato", Definite: true}},
		Past:     true,
		Negate:   true,
	})
	if !ok || said != "El perro no cazó el gato." {
		t.Fatalf("Spanish Speak negated past = (%q, %v), want %q", said, ok, "El perro no cazó el gato.")
	}
	if fold := p.DiacriticFold("es"); len(fold['n']) != 2 {
		t.Fatalf("Spanish diacritic fold missing n/ñ: %+v", fold)
	}

	// German post-verb negation, conjugation, and lemmatization.
	if got := p.Lemma("de", "jagte"); got != "jagen" {
		t.Fatalf("de Lemma(jagte) = %q, want jagen", got)
	}
	if !p.VerbPast("de", "jagte") {
		t.Fatal("de VerbPast(jagte) should be true")
	}
	saidDE, ok := p.Speak("de", Meaning{
		Relation: Term{Phrase: "jagen"},
		Roles:    map[string]Term{"agent": {Phrase: "hund", Definite: true}, "patient": {Phrase: "katze", Definite: true}},
		Past:     true,
		Negate:   true,
	})
	if !ok || saidDE != "Der hund jagte nicht der katze." {
		t.Fatalf("German Speak negated past = (%q, %v)", saidDE, ok)
	}
}
