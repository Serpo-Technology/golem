package daemon

import (
	"strings"
	"testing"
	"time"

	"golem/internal/memory"
)

func TestProperNounIsAOmitsArticle(t *testing.T) {
	d, s := testDaemon(t)
	now := time.Now()

	encodeCat := func(name string) *memory.Fragment {
		t.Helper()
		c := &memory.Fragment{
			Kind: memory.KindConcept, Channel: "concept", Content: name,
			Template: "abs:en:" + name, Category: "noun", Time: now,
		}
		if _, err := s.Encode(c); err != nil {
			t.Fatal(err)
		}
		w, _, err := d.mintWordNode(name, "en", d.chem.Snapshot(), now)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetLinkRel(w.ID, c.ID, memory.RelNames, deliberateName); err != nil {
			t.Fatal(err)
		}
		return c
	}

	mountain := encodeCat("mountain")
	landform := encodeCat("landform")
	animal := encodeCat("animal")
	everest := groundNoun(t, d, "everest")
	dog := groundNoun(t, d, "dog")

	if err := s.SetLinkRel(mountain.ID, everest.ID, memory.RelGrounds, 0.85); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(landform.ID, everest.ID, memory.RelGrounds, 0.85); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(landform.ID, mountain.ID, memory.RelGrounds, 0.85); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(animal.ID, dog.ID, memory.RelGrounds, 0.85); err != nil {
		t.Fatal(err)
	}

	gotEverest := say(t, d, "is everest a landform").Say
	if gotEverest != "Yes, Everest is a landform." {
		t.Fatalf("proper entity should omit indefinite article and keep capitalization: got %q", gotEverest)
	}
	gotMountain := say(t, d, "is a mountain a landform").Say
	if gotMountain != "Yes, a mountain is a landform." {
		t.Fatalf("category noun should keep indefinite article: got %q", gotMountain)
	}
	gotDog := say(t, d, "is a dog an animal").Say
	if gotDog != "Yes, a dog is an animal." {
		t.Fatalf("common noun should keep indefinite article: got %q", gotDog)
	}
}

func TestCrossTongueSpatialGlossHygiene(t *testing.T) {
	d, s := testDaemon(t)
	now := time.Now()

	book := groundNoun(t, d, "book")
	box := groundNoun(t, d, "box")

	// Visual percept concept with a multi-word English caption named only in English ("shelf").
	shelf := &memory.Fragment{
		Kind: memory.KindConcept, Channel: "vision",
		Content: "a narrow floating shelf", Template: "a narrow floating shelf",
		Category: "noun", Time: now,
	}
	if _, err := s.Encode(shelf); err != nil {
		t.Fatal(err)
	}
	wShelf, _, err := d.mintWordNode("shelf", "en", d.chem.Snapshot(), now)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(wShelf.ID, shelf.ID, memory.RelNames, deliberateName); err != nil {
		t.Fatal(err)
	}

	nameLA := func(word string, cid uint64) {
		t.Helper()
		w, _, err := d.mintWordNode(word, "la", d.chem.Snapshot(), now)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetLinkRel(w.ID, cid, memory.RelNames, deliberateName); err != nil {
			t.Fatal(err)
		}
	}
	nameLA("liber", book.ID)
	nameLA("arca", box.ID)

	// Place the book on the English-only visual shelf first.
	say(t, d, "the book is on the shelf")

	// With only an English-named ground, Latin falls back cleanly to the short noun
	// rather than leaking the raw multi-word caption "a narrow floating shelf".
	fallback := sayLang(t, d, "la", "liber ubi est?").Say
	if strings.Contains(fallback, "narrow floating") {
		t.Fatalf("Latin spatial fallback leaked raw English caption: %q", fallback)
	}
	if !strings.Contains(strings.ToLower(fallback), "shelf") {
		t.Fatalf("Latin spatial fallback should use clean noun head: %q", fallback)
	}

	// Once a Latin-named spatial fact is also known, Latin answers exclusively in Latin.
	sayLang(t, d, "la", "liber in arca est")
	native := sayLang(t, d, "la", "liber ubi est?").Say
	if native != "Liber in arca est." {
		t.Fatalf("Latin spatial query should prefer native Latin fact: got %q", native)
	}
}
