package daemon

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"golem/internal/memory"
	"golem/wire"
)

func TestSemanticPerceptualComprehensionAndOstensiveVisualLearning(t *testing.T) {
	d, _ := testDaemon(t)
	orange := color.RGBA{235, 130, 20, 255}
	// Tall orange pear-like box on white background.
	pearImg1 := synthBoxPNG(64, 64, 22, 8, 42, 56, orange)
	pearImg2 := synthBoxPNG(64, 64, 20, 10, 40, 54, orange)

	// 1. Paraphrased visual question WITH attached image ("what do you see here?").
	resp, _, _ := d.handle(wire.Request{
		Cmd:     "tell",
		Content: "what do you see here?",
		Frames: []wire.MediaPart{
			{Kind: "image", Channel: "vision", Mime: "image/png", Data: pearImg1},
		},
	}, nil)
	if !resp.OK || !strings.HasPrefix(resp.Say, "I see ") || !strings.Contains(strings.ToLower(resp.Say), "orange") {
		t.Fatalf("paraphrased 'what do you see here?' should describe image, got %q", resp.Say)
	}

	// 2. Further paraphrases and Turkish visual comprehension.
	if got := say(t, d, "can you describe this picture?").Say; !strings.HasPrefix(got, "I see ") {
		t.Fatalf("describe paraphrase failed: %q", got)
	}
	if got := sayLang(t, d, "tr", "burada ne görüyorsun?").Say; !strings.Contains(strings.ToLower(got), "görüyorum") || !strings.Contains(strings.ToLower(got), "turuncu") {
		t.Fatalf("Turkish visual comprehension failed: %q", got)
	}

	// 3. Attribute questions about the freshly seen image.
	if got := say(t, d, "what colour is this?").Say; !strings.Contains(strings.ToLower(got), "orange") {
		t.Fatalf("colour attribute question failed: %q", got)
	}
	if got := say(t, d, "what shape is it?").Say; !strings.Contains(strings.ToLower(got), "tall") {
		t.Fatalf("shape attribute question failed: %q", got)
	}
	if got := sayLang(t, d, "tr", "bu ne renk?").Say; !strings.Contains(strings.ToLower(got), "turuncu") {
		t.Fatalf("Turkish colour attribute question failed: %q", got)
	}

	// 4. Polar identity check before teaching -> calibrated uncertainty, not false Yes.
	if got := say(t, d, "is this a pear?").Say; !strings.Contains(strings.ToLower(got), "not sure") {
		t.Fatalf("unrecognized object should admit uncertainty, got %q", got)
	}
	if got := say(t, d, "is this orange?").Say; !strings.HasPrefix(got, "Yes") {
		t.Fatalf("colour polar check should answer Yes, got %q", got)
	}

	// 5. Live ostensive object teaching ("this is a pear") binds visual features to pear.
	if got := say(t, d, "this is a pear").Say; !strings.Contains(strings.ToLower(got), "pear") {
		t.Fatalf("ostensive visual naming failed: %q", got)
	}

	// 6. Showing a second similar pear image now recognizes pear automatically!
	resp2, _, _ := d.handle(wire.Request{
		Cmd:     "tell",
		Content: "what is in this photo?",
		Frames: []wire.MediaPart{
			{Kind: "image", Channel: "vision", Mime: "image/png", Data: pearImg2},
		},
	}, nil)
	if !resp2.OK || !strings.Contains(strings.ToLower(resp2.Say), "looks like a pear") {
		t.Fatalf("second pear image should recognize pear via visual features, got %q", resp2.Say)
	}
	if got := say(t, d, "is this a pear?").Say; !strings.HasPrefix(got, "Probably") || !strings.Contains(strings.ToLower(got), "pear") {
		t.Fatalf("recognized pear should answer Probably on polar check, got %q", got)
	}
}

func TestUnknownFilterNeverEchoesKnownClauseBoilerplate(t *testing.T) {
	d, _ := testDaemon(t)
	// With NO image seen, asking "what do you see here?" must NEVER reply
	// "I do not know you see here yet."
	if got := say(t, d, "what do you see here?").Say; strings.Contains(strings.ToLower(got), "you see here") {
		t.Fatalf("must not echo known clause boilerplate as unknown noun: %q", got)
	}
	// Genuine unknown words still invite teaching cleanly.
	if got := say(t, d, "what is flibber?").Say; got != "I do not know flibber yet. Tell me, if you know." {
		t.Fatalf("genuine unknown word should still invite teaching, got %q", got)
	}
}

func TestOpenDomainSemanticComprehensionENAndTR(t *testing.T) {
	d, s := testDaemon(t)
	now := time.Now()
	wolf := groundNoun(t, d, "wolf")
	fox := groundNoun(t, d, "fox")
	deer := groundNoun(t, d, "deer")
	rabbit := groundNoun(t, d, "rabbit")
	eagle := groundNoun(t, d, "eagle")
	penguin := groundNoun(t, d, "penguin")
	sparrow := groundNoun(t, d, "sparrow")
	forest := groundNoun(t, d, "forest")
	lemon := groundNoun(t, d, "lemon")
	cherry := groundNoun(t, d, "cherry")
	rock := groundNoun(t, d, "rock")
	cloud := groundNoun(t, d, "cloud")
	_ = rabbit
	_ = forest

	// Grounded categories (EN + TR names on the same concepts).
	mammal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "mammal",
		Template: "abs:en:mammal", Category: "noun", Time: now}
	bird := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "bird",
		Template: "abs:en:bird", Category: "noun", Time: now}
	_, _ = s.Encode(mammal)
	_, _ = s.Encode(bird)
	d.nameConceptWord(mammal.ID, "mammal", "en")
	d.nameConceptWord(mammal.ID, "memeli", "tr")
	d.nameConceptWord(bird.ID, "bird", "en")
	d.nameConceptWord(bird.ID, "kuş", "tr")
	_ = s.SetLinkRel(mammal.ID, wolf.ID, memory.RelGrounds, 0.8)
	_ = s.SetLinkRel(mammal.ID, fox.ID, memory.RelGrounds, 0.8)
	_ = s.SetLinkRel(bird.ID, eagle.ID, memory.RelGrounds, 0.8)

	// Turkish names for shared bilingual concepts.
	for _, pair := range []struct {
		c  *memory.Fragment
		tr string
	}{
		{wolf, "kurt"}, {fox, "tilki"}, {deer, "geyik"}, {forest, "orman"},
		{eagle, "kartal"}, {penguin, "penguen"}, {lemon, "limon"}, {cherry, "kiraz"},
	} {
		d.nameConceptWord(pair.c.ID, pair.tr, "tr")
	}

	// Size scale (EN + TR).
	d.handle(wire.Request{Cmd: "scale", Content: "size", Query: "big", Command: "small", Lang: "en"}, nil)
	d.handle(wire.Request{Cmd: "scale", Content: "size", Query: "büyük", Command: "küçük", Lang: "tr"}, nil)
	d.handle(wire.Request{Cmd: "cmpform", Content: "big", Query: "bigger", Lang: "en"}, nil)
	d.handle(wire.Request{Cmd: "cmpform", Content: "small", Query: "smaller", Lang: "en"}, nil)
	d.handle(wire.Request{Cmd: "cmpform", Content: "büyük", Query: "daha büyük", Lang: "tr"}, nil)

	// Teach grounded facts, colours, comparisons, and defeasible intransitives.
	say(t, d, "a wolf hunts a deer")
	sayLang(t, d, "tr", "kurt geyiği avlar")
	say(t, d, "a fox hunts a rabbit")
	say(t, d, "a wolf is in a forest")
	say(t, d, "a fox is in a forest")
	say(t, d, "a wolf is bigger than a fox")
	say(t, d, "a bird can fly")
	sayLang(t, d, "tr", "kuş uçar")
	say(t, d, "a sparrow is a bird")
	say(t, d, "a penguin is a bird")
	say(t, d, "a penguin cannot fly")
	say(t, d, "a lemon is yellow")
	say(t, d, "a cherry is red")
	_ = rock
	_ = cloud
	_ = penguin
	_ = sparrow
	_ = lemon
	_ = cherry

	// 1. Opinion & elaboration paraphrases (must NOT trigger inner-loop introspection).
	t.Run("opinion_and_elaboration_paraphrases", func(t *testing.T) {
		if got := say(t, d, "what were you thinking?").Say; !strings.Contains(strings.ToLower(got), "thinking") {
			t.Fatalf("bare introspection should still report inner loop: %q", got)
		}
		if got := say(t, d, "what do you think about wolves?").Say; !strings.Contains(strings.ToLower(got), "mammal") || !strings.Contains(strings.ToLower(got), "deer") {
			t.Fatalf("opinion paraphrase on wolves failed: %q", got)
		}
		if got := say(t, d, "what do you think about it?").Say; !strings.Contains(strings.ToLower(got), "wolf") && !strings.Contains(strings.ToLower(got), "mammal") {
			t.Fatalf("opinion paraphrase with pronoun failed: %q", got)
		}
		if got := say(t, d, "tell me more about that").Say; !strings.Contains(strings.ToLower(got), "wolf") && !strings.Contains(strings.ToLower(got), "deer") && !strings.Contains(strings.ToLower(got), "mammal") {
			t.Fatalf("'tell me more about that' failed: %q", got)
		}
		if got := say(t, d, "what do you know about it?").Say; !strings.Contains(strings.ToLower(got), "mammal") {
			t.Fatalf("'what do you know about it?' should describe active topic, not dump summary: %q", got)
		}
		if got := say(t, d, "what do you think about flibber?").Say; !strings.Contains(strings.ToLower(got), "do not know flibber") {
			t.Fatalf("unknown opinion topic should admit ignorance cleanly: %q", got)
		}
		if got := sayLang(t, d, "tr", "kurt hakkında ne düşünüyorsun?").Say; !strings.Contains(strings.ToLower(got), "memeli") {
			t.Fatalf("TR opinion paraphrase failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "onun hakkında ne biliyorsun?").Say; !strings.Contains(strings.ToLower(got), "memeli") {
			t.Fatalf("TR pronoun know-about failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "onun hakkında daha fazla anlat").Say; !strings.Contains(strings.ToLower(got), "memeli") && !strings.Contains(strings.ToLower(got), "geyik") {
			t.Fatalf("TR pronoun elaborate-more failed: %q", got)
		}
	})

	// 2. Defeasible intransitive denial and Turkish modal/potential ability.
	t.Run("defeasible_intransitive_and_turkish_modal", func(t *testing.T) {
		if got := say(t, d, "can a bird fly?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("bird fly should be firm Yes: %q", got)
		}
		if got := say(t, d, "can a sparrow fly?").Say; !strings.HasPrefix(got, "Probably") {
			t.Fatalf("sparrow (told bird) should inherit fly as Probably: %q", got)
		}
		if got := say(t, d, "can a penguin fly?").Say; !strings.HasPrefix(got, "No") {
			t.Fatalf("penguin explicit intransitive denial must override bird fly: %q", got)
		}
		if got := sayLang(t, d, "tr", "kuş uçabilir mi?").Say; !strings.HasPrefix(got, "Evet") {
			t.Fatalf("TR potential modal 'kuş uçabilir mi?' failed: %q", got)
		}
		sayLang(t, d, "tr", "penguen uçamaz")
		if got := sayLang(t, d, "tr", "penguen uçabilir mi?").Say; !strings.HasPrefix(got, "Hayır") {
			t.Fatalf("TR negated potential denial failed: %q", got)
		}
	})

	// 3. Cross-turn pronouns (EN + TR, colour, patient pronoun, where-live, pro-drop).
	t.Run("cross_turn_pronouns_en_and_tr", func(t *testing.T) {
		say(t, d, "what is a lemon?")
		if got := say(t, d, "what colour is it?").Say; !strings.Contains(strings.ToLower(got), "yellow") {
			t.Fatalf("pronoun colour question failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "onun rengi ne?").Say; !strings.Contains(strings.ToLower(got), "sarı") && !strings.Contains(strings.ToLower(got), "yellow") {
			t.Fatalf("TR pronoun colour question failed: %q", got)
		}
		// Patient pronoun ("what is a deer?" -> "does a wolf hunt it?").
		say(t, d, "what is a deer?")
		if got := say(t, d, "does a wolf hunt it?").Say; !strings.Contains(strings.ToLower(got), "yes") || !strings.Contains(strings.ToLower(got), "wolf hunts the deer") {
			t.Fatalf("patient pronoun polar failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "kurt onu avlar mı?").Say; !strings.Contains(strings.ToLower(got), "evet") {
			t.Fatalf("TR patient pronoun polar failed: %q", got)
		}
		// Turkish subject pronoun chain anchored on kurt.
		sayLang(t, d, "tr", "kurt nedir?")
		if got := sayLang(t, d, "tr", "o bir memeli mi?").Say; !strings.HasPrefix(got, "Evet") {
			t.Fatalf("TR pronoun is-a failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "o geyik avlar mı?").Say; !strings.Contains(strings.ToLower(got), "evet") {
			t.Fatalf("TR pronoun polar failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "o tilkiden daha büyük mü?").Say; !strings.HasPrefix(got, "Evet") {
			t.Fatalf("TR pronoun comparative failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "o nerede?").Say; !strings.Contains(strings.ToLower(got), "orman") {
			t.Fatalf("TR pronoun where failed: %q", got)
		}
		// Where does X live + pronoun.
		if got := say(t, d, "where does a wolf live?").Say; !strings.Contains(strings.ToLower(got), "forest") {
			t.Fatalf("'where does a wolf live?' failed: %q", got)
		}
		if got := say(t, d, "where does it live?").Say; !strings.Contains(strings.ToLower(got), "forest") {
			t.Fatalf("'where does it live?' failed: %q", got)
		}
		// Turkish pro-drop single-verb follow-up after talking about bird.
		sayLang(t, d, "tr", "kuş nedir?")
		if got := sayLang(t, d, "tr", "uçabilir mi?").Say; !strings.HasPrefix(got, "Evet") {
			t.Fatalf("TR pro-drop modal follow-up failed: %q", got)
		}
	})

	// 4. Concept similarity and contrast (EN + TR).
	t.Run("concept_similarity_and_contrast", func(t *testing.T) {
		if got := say(t, d, "how are a wolf and a fox alike?").Say; !strings.Contains(strings.ToLower(got), "mammals") || !strings.Contains(strings.ToLower(got), "forest") {
			t.Fatalf("EN similarity walk failed: %q", got)
		}
		if got := say(t, d, "are a wolf and a fox alike?").Say; !strings.HasPrefix(got, "Yes") {
			t.Fatalf("EN polar similarity should affirm firmly: %q", got)
		}
		if got := say(t, d, "how do a wolf and a fox differ?").Say; !strings.Contains(strings.ToLower(got), "bigger") {
			t.Fatalf("EN scale difference walk failed: %q", got)
		}
		if got := say(t, d, "how do a wolf and an eagle differ?").Say; !strings.Contains(strings.ToLower(got), "mammal") || !strings.Contains(strings.ToLower(got), "bird") {
			t.Fatalf("EN category difference walk failed: %q", got)
		}
		if got := say(t, d, "how do a lemon and a cherry differ?").Say; !strings.Contains(strings.ToLower(got), "yellow") || !strings.Contains(strings.ToLower(got), "red") {
			t.Fatalf("EN colour difference walk failed: %q", got)
		}
		if got := say(t, d, "how are a rock and a cloud alike?").Say; !strings.Contains(strings.ToLower(got), "do not know") {
			t.Fatalf("unrelated concepts should admit ignorance honestly: %q", got)
		}
		if got := say(t, d, "how are a wolf and a flibber alike?").Say; !strings.Contains(strings.ToLower(got), "do not know flibber") {
			t.Fatalf("unknown comparison term should admit ignorance on unknown word: %q", got)
		}
		if got := sayLang(t, d, "tr", "kurt ile tilki nasıl benzer?").Say; !strings.Contains(strings.ToLower(got), "memeli") {
			t.Fatalf("TR similarity walk failed: %q", got)
		}
		if got := sayLang(t, d, "tr", "kurt ile tilki arasındaki fark ne?").Say; !strings.Contains(strings.ToLower(got), "daha büyük") {
			t.Fatalf("TR difference walk failed: %q", got)
		}
	})

	// 5. Coordinated multi-clause questions (EN + TR).
	t.Run("coordinated_multi_clause_questions", func(t *testing.T) {
		got := say(t, d, "is a wolf a mammal and does it hunt deer?").Say
		if !strings.Contains(got, "Yes, a wolf is a mammal.") || !strings.Contains(strings.ToLower(got), "wolf hunts the deer") {
			t.Fatalf("EN compound polar question failed: %q", got)
		}
		got2 := say(t, d, "what is a wolf and where does it live?").Say
		if !strings.Contains(strings.ToLower(got2), "mammal") || !strings.Contains(strings.ToLower(got2), "forest") {
			t.Fatalf("EN compound wh question failed: %q", got2)
		}
		gotTR := sayLang(t, d, "tr", "kurt bir memeli mi ve o geyik avlar mı?").Say
		if !strings.Contains(gotTR, "Evet") || !strings.Contains(strings.ToLower(gotTR), "memeli") || !strings.Contains(strings.ToLower(gotTR), "avlar") {
			t.Fatalf("TR compound question failed: %q", gotTR)
		}
	})
}

func TestCompositionalRealizationVariationAndLanguagePack(t *testing.T) {
	d, s := testDaemon(t)
	now := time.Now()
	wolf := groundNoun(t, d, "wolf")
	fox := groundNoun(t, d, "fox")
	mammal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "mammal",
		Template: "abs:en:mammal", Category: "noun", Time: now}
	_, _ = s.Encode(mammal)
	d.nameConceptWord(mammal.ID, "mammal", "en")
	_ = s.SetLinkRel(mammal.ID, wolf.ID, memory.RelGrounds, 0.8)
	_ = s.SetLinkRel(mammal.ID, fox.ID, memory.RelGrounds, 0.8)

	// 1. Peer constructions rotate across turns while preserving calibrated honesty.
	r1 := say(t, d, "how are a wolf and a fox alike?").Say
	r2 := say(t, d, "how are a wolf and a fox alike?").Say
	if r1 == r2 {
		t.Fatalf("expected peer construction variants to rotate across turns, got identical %q", r1)
	}
	if !strings.Contains(strings.ToLower(r1), "mammals") || !strings.Contains(strings.ToLower(r2), "mammals") {
		t.Fatalf("both rotated phrasings must preserve grounded meaning: %q vs %q", r1, r2)
	}

	nm1 := say(t, d, "what else").Say
	nm2 := say(t, d, "what else").Say
	if nm1 == nm2 {
		t.Fatalf("expected nothing_more peer variants to rotate, got identical %q", nm1)
	}

	// 2. A newly loaded language pack (Spanish) speaks compositionally through
	// KindConstruction nodes with zero Go language branches.
	esPack := strings.Join([]string{
		"profile:es:article\tpre\tes",
		"infl:es:indef:90\trule|90|prefix||un \tes",
		"infl:es:plural:90\trule|90|suffix||s\tes",
		"surface:es:yes\tsí\tes",
		"surface:es:probably\tprobablemente\tes",
		"surface:es:no\tno\tes",
		"cxn:es:polar_clause:plain\t{lead}, {clause}\tes\t",
		"cxn:es:compare_both_kind:plain\tTanto {a} como {b} son {kind}.\tes\t",
		"cxn:es:ostensive_ack_vision:plain\tEntiendo, esto es {target}.\tes\t",
	}, "\n")
	if _, _, err := d.LoadLanguagePack(esPack); err != nil {
		t.Fatalf("LoadLanguagePack(es) failed: %v", err)
	}
	if got := d.realizeBothKind("es", "lobo", "zorro", "mamífero", true); got != "Tanto un lobo como un zorro son mamíferos." {
		t.Fatalf("Spanish compositional realization failed: %q", got)
	}
	if got := d.realizeBothKind("es", "lobo", "zorro", "mamífero", false); got != "Probablemente, tanto un lobo como un zorro son mamíferos." {
		t.Fatalf("Spanish hedged compositional realization failed: %q", got)
	}
	if got := d.realizeOstensiveAck("es", "vision", "pera"); got != "Entiendo, esto es un pera." {
		t.Fatalf("Spanish ostensive construction realization failed: %q", got)
	}

	// 3. A basic concept must not be spoken by a superordinate category word
	// ("mammal") that co-occurred with it at equal or slightly higher weight.
	wMammal, _, _ := d.mintWordNode("mammal", "en", d.chem.Snapshot(), now)
	_ = s.SetLinkRel(wMammal.ID, wolf.ID, memory.RelNames, 1.0)
	if got := d.conceptName(wolf.ID, wolf.Content, "en"); got != "wolf" {
		t.Fatalf("basic concept should speak its own name over superordinate, got %q", got)
	}
}

func TestRecentImageDoesNotHijackTwoNounIsAOrNamedColourQuestion(t *testing.T) {
	d, s := testDaemon(t)
	now := time.Now()

	dog := groundNoun(t, d, "dog")
	_ = groundNoun(t, d, "cherry")
	animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
		Template: "abs:en:animal", Category: "noun", Time: now}
	if _, err := s.Encode(animal); err != nil {
		t.Fatal(err)
	}
	d.nameConceptWord(animal.ID, "animal", "en")
	if err := s.SetLinkRel(animal.ID, dog.ID, memory.RelGrounds, 0.85); err != nil {
		t.Fatal(err)
	}
	say(t, d, "a cherry is red")

	// Feed a fresh orange image so d.sawAt is within the 15s freshTurn window.
	orangeImg := synthBoxPNG(64, 64, 0, 0, 64, 64, color.RGBA{235, 130, 20, 255})
	resp, _, _ := d.handle(wire.Request{
		Cmd:     "tell",
		Content: "what colour is it?",
		Frames:  []wire.MediaPart{{Kind: "image", Channel: "vision", Mime: "image/png", Data: orangeImg}},
	}, nil)
	if !resp.OK || !strings.Contains(strings.ToLower(resp.Say), "orange") {
		t.Fatalf("expected orange reply for attached image, got %q", resp.Say)
	}

	// Deictic follow-ups still inspect the fresh image.
	if got := say(t, d, "is this orange?").Say; !strings.HasPrefix(got, "Yes") {
		t.Fatalf("deictic colour check should still use fresh image, got %q", got)
	}

	// Non-deictic two-noun is-a and named-topic colour questions must NOT be hijacked by the image.
	if got := say(t, d, "is a dog an animal").Say; got != "Yes, a dog is an animal." {
		t.Fatalf("two-noun is-a question was hijacked by recent image: got %q", got)
	}
	if got := say(t, d, "what colour is a cherry?").Say; !strings.Contains(strings.ToLower(got), "red") {
		t.Fatalf("named-topic colour question was hijacked by recent image: got %q", got)
	}
}
