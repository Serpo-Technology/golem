package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golem/internal/memory"
	"golem/wire"
)

const spanishLanguagePackTSV = `
# Spanish (es) language pack loaded purely into memory with zero Go code edits.
order:es	svo	es
profile:es:adposition	pre	es
profile:es:article	pre	es
profile:es:prodrop	true	es
profile:es:polar_q	intonation	es
profile:es:negation	pre_verb	es
profile:es:copula_present	required	es
phon:es:diacritic_fold	a:á,e:é,i:í,o:ó,u:ú,n:ñ	es
fw:es:el	el	es	det
fw:es:la	la	es	det
fw:es:los	los	es	det
fw:es:las	las	es	det
fw:es:un	un	es	det
fw:es:una	una	es	det
fw:es:es	es	es	cop
fw:es:son	son	es	cop
fw:es:soy	soy	es	cop
fw:es:eres	eres	es	cop
fw:es:somos	somos	es	cop
fw:es:está	está	es	cop
fw:es:no	no	es	neg
fw:es:qué	qué	es	wh:what
fw:es:quién	quién	es	wh:who
fw:es:dónde	dónde	es	wh:where
fw:es:que	que	es	than
fw:es:yo	yo	es	deixis
fw:es:tú	tú	es	deixis
fw:es:nosotros	nosotros	es	deixis
fw:es:si	si	es	fn:cond
fw:es:luego	luego	es	fn:seq
fw:es:porque	porque	es	fn:cause
fw:es:sobre	sobre	es	fn:locative
fw:es:en	en	es	fn:locative
fw:es:bajo	bajo	es	fn:locative
fw:es:conoces	conoces	es	speech:know
prep:es:on	sobre	es
prep:es:in	en	es
prep:es:under	bajo	es
poss:es:tener	tener	es
poss:es:tiene	tiene	es
cop:es:1sg	soy	es
cop:es:1sg.neg	no soy	es
cop:es:2sg	eres	es
cop:es:2sg.neg	no eres	es
cop:es:1pl	somos	es
cop:es:1pl.neg	no somos	es
cop:es:3sg	es	es
cop:es:3sg.neg	no es	es
infl:es:indef:90	rule|90|prefix||un 	es
infl:es:plural:10	rule|10|suffix||es|cond=C	es
infl:es:plural:90	rule|90|suffix||s	es
infl:es:past:10	rule|10|suffix|ar|ó|cond=ar	es
infl:es:past:20	rule|20|suffix|er|ió|cond=er	es
infl:es:past:30	rule|30|suffix|ir|ió|cond=ir	es
infl:es:comp:90	rule|90|particle||más	es
pat:es:locative:prep	{figure} {cop} {prep:loc} {ground}	es
pat:es:locative:say	{figure:def} {cop} {prep:loc} {ground:def}	es
acxn:es:transitive	agent/np/animate rel/v patient/np	es	rel
acxn:es:intransitive	agent/np/animate rel/v	es	rel
surface:es:article	el	es
surface:es:cop	está	es
surface:es:coord	y	es
surface:es:yes	sí	es
surface:es:no	no	es
surface:es:probably	probablemente	es
surface:es:not	no	es
surface:es:more	más	es
surface:es:less	menos	es
surface:es:than	que	es
surface:es:thing	cosa	es
surface:es:action	acción	es
surface:es:firstperson	yo	es
surface:es:addressee	tú	es
surface:es:firstpersonpl	nosotros	es
surface:es:dontknow	no sé eso todavía	es
surface:es:if	si	es
surface:es:then	luego	es
surface:es:because	porque	es
surface:es:part_of	parte de	es
surface:es:know_yes	Sí, conozco {obj}.	es
surface:es:know_no	No, no conozco {obj}.	es
surface:es:suppose_leads	supongamos que	es
surface:es:suppose_ack	Supongamos que {clause}.	es
surface:es:release_phrases	olvídalo	es
surface:es:ack_release	De acuerdo.	es
`

const germanLanguagePackTSV = `
# German (de) language pack loaded purely into memory with zero Go code edits.
order:de	svo	de
profile:de:adposition	pre	de
profile:de:article	pre	de
profile:de:prodrop	false	de
profile:de:polar_q	inversion	de
profile:de:negation	post_verb	de
profile:de:copula_present	required	de
phon:de:diacritic_fold	a:ä,o:ö,u:ü	de
fw:de:der	der	de	det
fw:de:die	die	de	det
fw:de:das	das	de	det
fw:de:dem	dem	de	det
fw:de:ein	ein	de	det
fw:de:eine	eine	de	det
fw:de:ist	ist	de	cop
fw:de:sind	sind	de	cop
fw:de:bin	bin	de	cop
fw:de:bist	bist	de	cop
fw:de:nicht	nicht	de	neg
fw:de:was	was	de	wh:what
fw:de:wer	wer	de	wh:who
fw:de:wo	wo	de	wh:where
fw:de:als	als	de	than
fw:de:ich	ich	de	deixis
fw:de:du	du	de	deixis
fw:de:wir	wir	de	deixis
fw:de:auf	auf	de	fn:locative
fw:de:in	in	de	fn:locative
fw:de:unter	unter	de	fn:locative
prep:de:on	auf	de
prep:de:in	in	de
prep:de:under	unter	de
poss:de:haben	haben	de
poss:de:hat	hat	de
cop:de:1sg	bin	de
cop:de:1sg.neg	bin nicht	de
cop:de:2sg	bist	de
cop:de:2sg.neg	bist nicht	de
cop:de:1pl	sind	de
cop:de:1pl.neg	sind nicht	de
cop:de:3sg	ist	de
cop:de:3sg.neg	ist nicht	de
infl:de:indef:90	rule|90|prefix||ein 	de
infl:de:plural:90	rule|90|suffix||e	de
infl:de:past:10	rule|10|suffix|en|te|cond=en	de
infl:de:pres.3sg:10	rule|10|suffix|en|t|cond=en	de
irreg:de:pres.3sg:haben	hat	de
infl:de:comp:90	rule|90|suffix||er	de
irreg:de:comp:groß	größer	de
pat:de:locative:prep	{figure} {cop} {prep:loc} {ground}	de
pat:de:locative:say	{figure:def} {cop} {prep:loc} {ground:def}	de
acxn:de:transitive	agent/np/animate rel/v patient/np	de	rel
acxn:de:intransitive	agent/np/animate rel/v	de	rel
surface:de:article	der	de
surface:de:cop	ist	de
surface:de:coord	und	de
surface:de:yes	ja	de
surface:de:no	nein	de
surface:de:probably	wahrscheinlich	de
surface:de:not	nicht	de
surface:de:more	mehr	de
surface:de:less	weniger	de
surface:de:than	als	de
surface:de:thing	ding	de
surface:de:action	handlung	de
surface:de:firstperson	ich	de
surface:de:addressee	du	de
surface:de:firstpersonpl	wir	de
surface:de:dontknow	ich weiß das noch nicht	de
`

func TestZeroGoCodeLanguageBranchesForSpanishAndGerman(t *testing.T) {
	// Verify that no production Go source file under internal/ contains hardcoded
	// language branches for "es" or "de".
	roots := []string{"../grammar", "../daemon"}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			src := string(b)
			for _, pat := range []string{`lang == "es"`, `lang == "de"`, `Lang == "es"`, `Lang == "de"`, `case "es":`, `case "de":`} {
				if strings.Contains(src, pat) {
					t.Errorf("production Go file %s contains hardcoded language branch %q", path, pat)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestFourthAndFifthLanguagesEndToEndFromMemory(t *testing.T) {
	d, s := testDaemon(t)
	d.cfg.SettleTongueFirstEnabled = true

	// 1. Peer-signed or unauthorized remote requests cannot load language packs.
	d.reqPrincipal = principal{peerSource: "peer-bot"}
	resp, _, _ := d.handle(wire.Request{Cmd: "lang", Arg: "load", Content: spanishLanguagePackTSV}, nil)
	if resp.OK || !strings.Contains(resp.Error, "architect authority") {
		t.Fatalf("peer lang load should be refused, got ok=%v err=%q", resp.OK, resp.Error)
	}

	// 2. Load Spanish (es) and German (de) purely into memory via the wire command.
	d.reqPrincipal = principal{local: true, architectSigned: true}
	resp, _, _ = d.handle(wire.Request{Cmd: "lang", Arg: "load", Content: spanishLanguagePackTSV}, nil)
	if !resp.OK {
		t.Fatalf("Spanish language pack load failed: %s", resp.Error)
	}
	resp, _, _ = d.handle(wire.Request{Cmd: "lang", Arg: "load", Content: germanLanguagePackTSV}, nil)
	if !resp.OK {
		t.Fatalf("German language pack load failed: %s", resp.Error)
	}
	listResp, _, _ := d.handle(wire.Request{Cmd: "lang", Arg: "list"}, nil)
	for _, code := range []string{"en", "tr", "la", "es", "de"} {
		if !strings.Contains(listResp.Say, code) {
			t.Fatalf("expected lang list %q to contain %q", listResp.Say, code)
		}
	}

	// 3. Ground shared concepts in English, then attach Spanish & German words.
	dog := groundNoun(t, d, "dog")
	cat := groundNoun(t, d, "cat")
	table := groundNoun(t, d, "table")
	animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
		Template: "abs:en:animal", Category: "noun", Time: time.Now()}
	if _, err := s.Encode(animal); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(animal.ID, dog.ID, memory.RelGrounds, 0.8); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(animal.ID, cat.ID, memory.RelGrounds, 0.8); err != nil {
		t.Fatal(err)
	}
	nameIn := func(lang, word string, cid uint64) {
		t.Helper()
		w, _, err := d.mintWordNode(word, lang, d.chem.Snapshot(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetLinkRel(w.ID, cid, memory.RelNames, deliberateName); err != nil {
			t.Fatal(err)
		}
	}
	nameIn("en", "animal", animal.ID)
	nameIn("es", "perro", dog.ID)
	nameIn("es", "gato", cat.ID)
	nameIn("es", "mesa", table.ID)
	nameIn("es", "animal", animal.ID)
	nameIn("de", "hund", dog.ID)
	nameIn("de", "katze", cat.ID)
	nameIn("de", "tisch", table.ID)
	nameIn("de", "tier", animal.ID)

	// 4. Auto-detected cross-tongue is-a and definition questions (taught in English, asked in es/de).
	esIsA := say(t, d, "¿es un perro un animal?").Say
	if !strings.HasPrefix(strings.ToLower(esIsA), "sí,") || !strings.Contains(strings.ToLower(esIsA), "perro") {
		t.Fatalf("Spanish is-a failed: %q", esIsA)
	}
	esIsANo := say(t, d, "¿es una mesa un animal?").Say
	if !strings.HasPrefix(strings.ToLower(esIsANo), "no,") {
		t.Fatalf("Spanish negative is-a failed: %q", esIsANo)
	}
	deIsA := say(t, d, "ist ein hund ein tier?").Say
	if !strings.HasPrefix(strings.ToLower(deIsA), "ja,") || !strings.Contains(strings.ToLower(deIsA), "hund") {
		t.Fatalf("German is-a failed: %q", deIsA)
	}
	deIsANo := say(t, d, "ist ein tisch ein tier?").Say
	if !strings.HasPrefix(strings.ToLower(deIsANo), "nein,") {
		t.Fatalf("German negative is-a failed: %q", deIsANo)
	}

	// Definition in Spanish and German.
	esDef := say(t, d, "¿qué es un perro?").Say
	if !strings.Contains(strings.ToLower(esDef), "un animal") {
		t.Fatalf("Spanish definition failed: %q", esDef)
	}
	deDef := say(t, d, "was ist ein hund?").Say
	if !strings.Contains(strings.ToLower(deDef), "ein tier") {
		t.Fatalf("German definition failed: %q", deDef)
	}

	// 5. Bilingual bootstrapping aligns action relations across tongues.
	say(t, d, "the dog chased the cat")
	bound, err := d.BootstrapLanguagePair("en", "the dog chased the cat", "es", "el perro persiguió el gato")
	if err != nil || bound < 3 {
		t.Fatalf("Spanish bootstrap failed: bound=%d err=%v", bound, err)
	}
	boundDE, err := d.BootstrapLanguagePair("en", "the dog chased the cat", "de", "der hund jagte die katze")
	if err != nil || boundDE < 3 {
		t.Fatalf("German bootstrap failed: bound=%d err=%v", boundDE, err)
	}
	// Query the English-taught action in German via V2 inversion polar question.
	dePolar := say(t, d, "jagte der hund die katze?").Say
	if !strings.HasPrefix(strings.ToLower(dePolar), "ja") {
		t.Fatalf("German V2 polar question over English-taught fact failed: %q", dePolar)
	}

	// 6. Spatial locative taught in Spanish, queried in English AND Spanish.
	say(t, d, "el gato está sobre la mesa")
	enWhere := say(t, d, "where is the cat?").Say
	if !strings.Contains(strings.ToLower(enWhere), "on the table") {
		t.Fatalf("English where after Spanish locative failed: %q", enWhere)
	}
	esWhere := say(t, d, "¿dónde está el gato?").Say
	if !strings.Contains(strings.ToLower(esWhere), "sobre") || !strings.Contains(strings.ToLower(esWhere), "mesa") {
		t.Fatalf("Spanish where failed: %q", esWhere)
	}

	// 7. Scale comparison taught in Spanish ("más grande que"), queried in English, Spanish, and German.
	_, big, _ := teachSizeScale(t, d)
	nameIn("es", "grande", big.ID)
	nameIn("de", "groß", big.ID)

	say(t, d, "el perro es más grande que el gato")
	enCmp := say(t, d, "is the dog bigger than the cat?").Say
	if !strings.HasPrefix(strings.ToLower(enCmp), "yes,") {
		t.Fatalf("English comparison after Spanish teaching failed: %q", enCmp)
	}
	esCmp := say(t, d, "¿es el perro más grande que el gato?").Say
	if !strings.HasPrefix(strings.ToLower(esCmp), "sí,") {
		t.Fatalf("Spanish comparison question failed: %q", esCmp)
	}
	deCmp := say(t, d, "ist der hund größer als die katze?").Say
	if !strings.HasPrefix(strings.ToLower(deCmp), "ja,") {
		t.Fatalf("German comparison question failed: %q", deCmp)
	}

	// 8. Diacritic recovery in Spanish ("espanol" -> "español") via phon:es:diacritic_fold.
	spain := groundNoun(t, d, "spain")
	nameIn("es", "español", spain.ID)
	d.foldEnabled = true
	if resolved := d.resolveConceptLang("espanol", "es"); resolved == nil || resolved.ID != spain.ID {
		t.Fatalf("Spanish diacritic fold failed to resolve 'espanol' -> spain: got %+v", resolved)
	}

	// 9. Self-person identity in Spanish and German.
	esID := say(t, d, "tú eres golem").Say
	if esID != "Yo soy golem." {
		t.Fatalf("Spanish identity failed: got %q, want %q", esID, "Yo soy golem.")
	}
	deID := say(t, d, "du bist golem").Say
	if deID != "Ich bin golem." {
		t.Fatalf("German identity failed: got %q, want %q", deID, "Ich bin golem.")
	}

	// 10. Compound multi-clause parsing in Spanish.
	compF := d.gram.ParseHint("si el perro corre, luego el gato salta", "es", d.resolveIn("es"))
	if !compF.IsCompound() || compF.Cond == nil {
		t.Fatalf("Spanish compound conditional failed to parse: %+v", compF)
	}

	// 11. Ostensive vision-percept naming in Spanish (no manual mintWordNode):
	// observe a visual percept 4 times while naming it "zorro" in Spanish, then
	// sleep and verify "zorro" resolves to that visual percept.
	d.cfg.OstensiveCoreEnabled = true
	d.cfg.OstensiveNamingEnabled = true
	s.SpareOstension = true
	for i := 0; i < 4; i++ {
		d.handle(wire.Request{Cmd: "observe", Channel: "vision", Content: "a fluffy orange fox", Force: true}, nil)
		d.handle(wire.Request{Cmd: "tell", Lang: "es", Content: "zorro"}, nil)
	}
	d.sleepCycle()
	d.sleepCycle()
	foxConcept, _ := s.ConceptByTemplate("a fluffy orange fox")
	if foxConcept == nil {
		t.Fatal("expected visual percept concept 'a fluffy orange fox' to form")
	}
	if resolved := d.resolveConceptLang("zorro", "es"); resolved == nil || resolved.ID != foxConcept.ID {
		t.Fatalf("ostensive Spanish naming failed: 'zorro' resolved to %+v, want fox #%d", resolved, foxConcept.ID)
	}

	// 12. Live possession in Spanish ("el perro tiene el hueso") and German ("der hund hat der knochen")
	// marks the relation possessive and unifies onto the shared concept graph.
	bone := groundNoun(t, d, "bone")
	nameIn("es", "hueso", bone.ID)
	nameIn("de", "knochen", bone.ID)
	say(t, d, "el perro tiene el hueso")
	if !d.factIsPossessive("tiene") {
		t.Fatal("Spanish possession verb 'tiene' should mark its relation possessive")
	}
	say(t, d, "der hund hat der knochen")
	if !d.factIsPossessive("haben") {
		t.Fatal("German possession verb 'haben' (from irregular 'hat') should mark its relation possessive")
	}

	// 13. Part-whole, epistemic know, and suppose/release in Spanish purely from memory surfaces.
	wing := groundNoun(t, d, "wing")
	bird := groundNoun(t, d, "bird")
	nameIn("es", "ala", wing.ID)
	nameIn("es", "pájaro", bird.ID)
	say(t, d, "el ala es parte de el pájaro")
	esPart := say(t, d, "¿es el ala parte de el pájaro?").Say
	if !strings.HasPrefix(strings.ToLower(esPart), "sí,") {
		t.Fatalf("Spanish part-whole polar question failed: %q", esPart)
	}
	enPart := say(t, d, "is the wing part of the bird?").Say
	if !strings.HasPrefix(strings.ToLower(enPart), "yes,") {
		t.Fatalf("Cross-tongue English part-whole after Spanish telling failed: %q", enPart)
	}

	esKnow := say(t, d, "¿conoces el perro?").Say
	if esKnow != "Sí, conozco el perro." {
		t.Fatalf("Spanish epistemic know failed: got %q", esKnow)
	}
	esSupp := say(t, d, "supongamos que el perro persiguió el gato").Say
	if !strings.HasPrefix(esSupp, "Supongamos que ") {
		t.Fatalf("Spanish suppose ack failed: %q", esSupp)
	}
	esRel := say(t, d, "olvídalo").Say
	if esRel != "De acuerdo." {
		t.Fatalf("Spanish release ack failed: %q", esRel)
	}

	// 14. Survive 30 nights of consolidated sleep intact.
	for i := 0; i < 30; i++ {
		d.sleepCycle()
	}
	afterES := say(t, d, "¿es un perro un animal?").Say
	if !strings.HasPrefix(strings.ToLower(afterES), "sí,") {
		t.Fatalf("Spanish is-a did not survive 30 sleeps: %q", afterES)
	}
	afterDE := say(t, d, "ist ein hund ein tier?").Say
	if !strings.HasPrefix(strings.ToLower(afterDE), "ja,") {
		t.Fatalf("German is-a did not survive 30 sleeps: %q", afterDE)
	}
	afterWhere := say(t, d, "where is the cat?").Say
	if !strings.Contains(strings.ToLower(afterWhere), "on the table") {
		t.Fatalf("Cross-tongue locative did not survive 30 sleeps: %q", afterWhere)
	}
}

func TestBundledSpanishPackLoadsAndAnswers(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "teaching", "langpacks", "es.tsv"))
	if err != nil {
		t.Fatalf("read bundled Spanish pack: %v", err)
	}
	d, s := testDaemon(t)
	d.cfg.SettleTongueFirstEnabled = true
	d.reqPrincipal = principal{local: true, architectSigned: true}

	resp, _, _ := d.handle(wire.Request{Cmd: "lang", Arg: "load", Content: string(raw)}, nil)
	if !resp.OK {
		t.Fatalf("load es.tsv failed: %s", resp.Error)
	}

	dog := groundNoun(t, d, "dog")
	table := groundNoun(t, d, "table")
	animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
		Template: "abs:en:animal", Category: "noun", Time: time.Now()}
	if _, err := s.Encode(animal); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(animal.ID, dog.ID, memory.RelGrounds, 0.8); err != nil {
		t.Fatal(err)
	}
	nameIn := func(lang, word string, cid uint64) {
		t.Helper()
		w, _, err := d.mintWordNode(word, lang, d.chem.Snapshot(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetLinkRel(w.ID, cid, memory.RelNames, deliberateName); err != nil {
			t.Fatal(err)
		}
	}
	nameIn("en", "animal", animal.ID)
	nameIn("es", "perro", dog.ID)
	nameIn("es", "mesa", table.ID)
	nameIn("es", "animal", animal.ID)

	if got := say(t, d, "¿es un perro un animal?").Say; !strings.HasPrefix(strings.ToLower(got), "sí,") || !strings.Contains(strings.ToLower(got), "perro") {
		t.Fatalf("bundled es.tsv is-a failed: %q", got)
	}
	if got := say(t, d, "¿qué es un perro?").Say; !strings.Contains(strings.ToLower(got), "un animal") {
		t.Fatalf("bundled es.tsv definition failed: %q", got)
	}
	say(t, d, "el perro está sobre la mesa")
	if got := say(t, d, "¿dónde está el perro?").Say; !strings.Contains(strings.ToLower(got), "sobre") || !strings.Contains(strings.ToLower(got), "mesa") {
		t.Fatalf("bundled es.tsv spatial failed: %q", got)
	}
	d.sleepCycle()
	if got := say(t, d, "¿es un perro un animal?").Say; !strings.HasPrefix(strings.ToLower(got), "sí,") {
		t.Fatalf("bundled es.tsv failed after sleep: %q", got)
	}
}
