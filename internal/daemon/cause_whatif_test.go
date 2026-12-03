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

func TestMultiHopCausalChainAndProcedureWhy(t *testing.T) {
	d, _ := testDaemon(t)
	groundNoun(t, d, "dog")
	groundNoun(t, d, "cat")
	groundNoun(t, d, "bone")
	groundNoun(t, d, "wolf")

	// Multi-hop verbal causal chain across two separately told causal links.
	say(t, d, "the dog chased the cat because the cat grabbed the bone")
	say(t, d, "the cat grabbed the bone because the wolf scared the cat")

	got := say(t, d, "why did the dog chase the cat?").Say
	low := strings.ToLower(got)
	if !strings.HasPrefix(low, "because ") || !strings.Contains(low, "grabbed") || !strings.Contains(low, "scared") {
		t.Fatalf("expected 2-hop causal chain explanation, got %q", got)
	}

	// Stored causal procedures answer non-verbal "why" queries and chain across procedures.
	say(t, d, "the worker restarted because the disk filled up")
	say(t, d, "the disk filled up because logs grew")
	procWhy := say(t, d, "why did the worker restart?").Say
	pLow := strings.ToLower(procWhy)
	if !strings.HasPrefix(pLow, "because ") || !strings.Contains(pLow, "disk filled up") || !strings.Contains(pLow, "logs grew") {
		t.Fatalf("expected chained procedure why explanation, got %q", procWhy)
	}
}

func TestWhatIfReasoningAndNoLongTermMutation(t *testing.T) {
	d, s := testDaemon(t)
	dog := groundNoun(t, d, "dog")
	cat := groundNoun(t, d, "cat")
	wolf := groundNoun(t, d, "wolf")
	animal := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: "animal",
		Template: "abs:en:animal", Category: "noun", Time: time.Now()}
	if _, err := s.Encode(animal); err != nil {
		t.Fatal(err)
	}
	d.nameConceptWord(animal.ID, "animal", "en")
	if err := s.SetLinkRel(animal.ID, cat.ID, memory.RelGrounds, 0.85); err != nil {
		t.Fatal(err)
	}
	say(t, d, "the dog chased the cat") // seed "chase" relation

	say(t, d, "if the disk is full, clean logs, restart worker, otherwise escalate")
	say(t, d, "unless the service is healthy, alert the operator")

	if got := say(t, d, "what if the disk is full?").Say; !strings.HasPrefix(got, "If ") ||
		!strings.Contains(got, "clean logs") || !strings.Contains(got, "restart worker") || !strings.Contains(got, "otherwise escalate") {
		t.Fatalf("unexpected what-if conditional reply: %q", got)
	}
	if got := say(t, d, "what if the service is healthy?").Say; !strings.HasPrefix(got, "Unless ") ||
		!strings.Contains(got, "alert operator") {
		t.Fatalf("unexpected what-if unless reply: %q", got)
	}
	if got := say(t, d, "what if a comet hits jupiter?").Say; !strings.Contains(strings.ToLower(got), "do not know") {
		t.Fatalf("unknown what-if should admit ignorance, got %q", got)
	}

	// Verbal hypothetical derives a hedged categorical consequence without asserting it to memory.
	whatIfCat := say(t, d, "what if the wolf chased the cat?").Say
	if !strings.Contains(strings.ToLower(whatIfCat), "probably") || !strings.Contains(strings.ToLower(whatIfCat), "animal") {
		t.Fatalf("expected hedged categorical consequence on verbal what-if, got %q", whatIfCat)
	}
	if d.propositionHolds(wolf, "chase", cat.ID) {
		t.Fatal("what-if hypothetical must never write a permanent positive fact into the graph")
	}
	_ = dog
}

func TestCompositionalCausalAndReasonedConstructionsAcrossTongues(t *testing.T) {
	rawES, err := os.ReadFile(filepath.Join("..", "..", "teaching", "langpacks", "es.tsv"))
	if err != nil {
		t.Fatalf("read es.tsv: %v", err)
	}
	d, _ := testDaemon(t)
	d.reqPrincipal = principal{local: true, architectSigned: true}
	if resp, _, _ := d.handle(wire.Request{Cmd: "lang", Arg: "load", Content: string(rawES)}, nil); !resp.OK {
		t.Fatalf("load es.tsv failed: %s", resp.Error)
	}

	for _, c := range []struct {
		lang string
		want string
	}{
		{"en", "Because a, which happened because b."},
		{"tr", "Çünkü a, bunun nedeni ise b."},
		{"la", "Quia a, quia b."},
		{"es", "Porque a, ya que b."},
	} {
		if got := d.realizeWhyChain(c.lang, []string{"a", "b"}); got != c.want {
			t.Errorf("%s realizeWhyChain = %q, want %q", c.lang, got, c.want)
		}
	}

	if got := d.realizeWhatIf("tr", "disk dolu", "işçiyi yeniden başlat", false); got != "Eğer disk dolu, o zaman işçiyi yeniden başlat." {
		t.Fatalf("TR realizeWhatIf = %q", got)
	}
	if got := d.realizeWhatIf("la", "ignis ardet", "aqua funditur", false); got != "Si ignis ardet, tum aqua funditur." {
		t.Fatalf("LA realizeWhatIf = %q", got)
	}
	if got := d.realizeWhatIf("es", "el disco está lleno", "reiniciar", false); got != "Si el disco está lleno, entonces reiniciar." {
		t.Fatalf("ES realizeWhatIf = %q", got)
	}
	if got, ok := d.realizeReasonedElaboration("tr", "kurt geyiği avlar."); !ok || !strings.Contains(got, "sonucuna vardım") {
		t.Fatalf("TR realizeReasonedElaboration = (%q, %v)", got, ok)
	}
	if got, ok := d.realizeReasonedElaboration("es", "el perro persiguió el gato."); !ok || !strings.Contains(got, "He razonado que") {
		t.Fatalf("ES realizeReasonedElaboration = (%q, %v)", got, ok)
	}
}
