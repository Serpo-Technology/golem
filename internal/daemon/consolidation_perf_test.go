package daemon

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"golem/internal/memory"
	"gonum.org/v1/gonum/mat"
)

// Unchanged embedding inputs must hash identically and skip redundant SVD
// work on subsequent nights, while any change to a feature, category grounding,
// or role filler invalidates the fingerprint and recomputes fresh vectors.
func TestEmbeddingDirtySkipAndInvalidation(t *testing.T) {
	d, s := testDaemon(t)
	base := time.Now().Add(-time.Hour)
	for i, cap := range []string{"a small black cat", "a small brown dog", "a gray wolf"} {
		feedShape(t, s, "vision", cap, 4, base.Add(time.Duration(i)*time.Minute))
	}
	d.sleepCycle()
	if !d.lastEmbValid {
		t.Fatal("expected lastEmbValid to be set after first sleepCycle")
	}
	h1 := d.lastEmbHash

	// A second growEmbeddings with identical inputs keeps the exact same hash.
	d.growEmbeddings()
	if d.lastEmbHash != h1 {
		t.Fatalf("embedding fingerprint drifted on unchanged graph: %x != %x", d.lastEmbHash, h1)
	}

	// Adding a new feature edge must change the input fingerprint and recompute.
	cat, _ := s.ConceptByTemplate("a small black cat")
	feat, err := s.FeatureNode("tok:whiskered", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(cat.ID, feat.ID, memory.RelFeature, 0.9); err != nil {
		t.Fatal(err)
	}
	d.growEmbeddings()
	if d.lastEmbHash == h1 {
		t.Fatal("adding a feature edge must invalidate the embedding fingerprint")
	}
	if vec, ok := s.Vector(cat.ID); !ok || len(vec) == 0 {
		t.Fatal("cat should have an embedding vector after recomputation")
	}
}

// growHolographic must encode qualifying multi-relation concepts via the
// candidate filter and drop stale records when a concept drops below threshold.
func TestGrowHolographicCandidateFilterAndStaleDrop(t *testing.T) {
	d, s := testDaemon(t)
	mk := func(content, tpl, cat string) *memory.Fragment {
		f := &memory.Fragment{Kind: memory.KindConcept, Channel: "concept", Content: content,
			Template: tpl, Category: cat, Time: time.Now()}
		if _, err := s.Encode(f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	america := mk("america", "america", "noun")
	dollar := mk("dollar", "dollar", "noun")
	washington := mk("washington", "washington", "noun")
	relUses := mk("uses", "rel:en:uses", "relation")
	relCap := mk("capital", "rel:en:capital", "relation")
	for _, pair := range []struct {
		w   string
		rel *memory.Fragment
	}{{"uses", relUses}, {"capital", relCap}} {
		wn, _, err := s.WordNode(pair.w, "en", d.chem.Snapshot(), time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetLinkRel(wn.ID, pair.rel.ID, memory.RelNames, 0.9); err != nil {
			t.Fatal(err)
		}
	}
	m1 := &memory.Fragment{Kind: memory.KindEpisodic, Channel: "tell", Content: "m1", Template: "m1", Weight: 1, Time: time.Now()}
	m2 := &memory.Fragment{Kind: memory.KindEpisodic, Channel: "tell", Content: "m2", Template: "m2", Weight: 1, Time: time.Now()}
	s.Encode(m1)
	s.Encode(m2)
	s.Propose(relUses.ID, m1.ID, america.ID, dollar.ID, 0.9)
	s.Propose(relCap.ID, m2.ID, america.ID, washington.ID, 0.9)

	d.growHolographic()
	if vec, ok := s.Holo(america.ID); !ok || len(vec) != holoDim {
		t.Fatalf("america should have a %d-dim holo record, got ok=%v len=%d", holoDim, ok, len(vec))
	}
	if _, ok := s.Holo(dollar.ID); ok {
		t.Fatal("dollar has only one relation and should not have a holo record")
	}

	// Dropping one relation drops america below holoMinRelations; ReplaceHoloBatch must remove it.
	if err := s.DropRelFrom([]uint64{m2.ID}, memory.RelAgent); err != nil {
		t.Fatal(err)
	}
	d.growHolographic()
	if _, ok := s.Holo(america.ID); ok {
		t.Fatal("stale holo record should be deleted once concept drops below threshold")
	}
}

// Sparse randomized SVD (factorTopK above randThreshold) must match exact thin
// SVD's leading singular values and pairwise concept cosine similarities on a
// large sparse concept-by-trait matrix.
func TestFactorTopKMatchesExactSVD(t *testing.T) {
	const (
		nRows = 140
		nCols = 180
		k     = embedDim
	)
	rng := rand.New(rand.NewSource(42))
	val := map[[2]int]float64{}
	data := make([]float64, nRows*nCols)
	// Build 10 clustered categories (strong columns) plus sparse features.
	for r := 0; r < nRows; r++ {
		catCol := r % 10
		val[[2]int{r, catCol}] = categoryTraitWeight
		data[r*nCols+catCol] = categoryTraitWeight
		for range 6 {
			c := 10 + rng.Intn(nCols-10)
			v := 0.4 + rng.Float64()*0.6
			val[[2]int{r, c}] = v
			data[r*nCols+c] = v
		}
	}

	uRand, svRand, ok := factorTopK(nRows, nCols, val, k)
	if !ok {
		t.Fatal("factorTopK failed")
	}
	var exact mat.SVD
	if !exact.Factorize(mat.NewDense(nRows, nCols, data), mat.SVDThinU) {
		t.Fatal("exact SVD failed")
	}
	var uExact mat.Dense
	exact.UTo(&uExact)
	svExact := exact.Values(nil)

	for j := 0; j < 10; j++ {
		relErr := math.Abs(svRand[j]-svExact[j]) / svExact[j]
		if relErr > 1e-3 {
			t.Fatalf("singular value %d diverged: rand=%.6f exact=%.6f (relErr=%.5f)", j, svRand[j], svExact[j], relErr)
		}
	}

	vecOf := func(u *mat.Dense, sv []float64, row int) []float32 {
		v := make([]float32, k)
		for j := 0; j < k; j++ {
			v[j] = float32(u.At(row, j) * math.Sqrt(sv[j]))
		}
		return v
	}
	for i := 0; i < 20; i++ {
		for j := i + 1; j < 20; j++ {
			cRand := memory.Cosine(vecOf(uRand, svRand, i), vecOf(uRand, svRand, j))
			cExact := memory.Cosine(vecOf(&uExact, svExact, i), vecOf(&uExact, svExact, j))
			tol := 0.03
			if i%10 == j%10 {
				tol = 0.01
			}
			if math.Abs(cRand-cExact) > tol {
				t.Fatalf("cosine(%d,%d) diverged: rand=%.4f exact=%.4f (tol=%.2f)", i, j, cRand, cExact, tol)
			}
		}
	}
}

