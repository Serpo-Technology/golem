package attention

import (
	"maps"
	"math"
	"sort"
	"strings"
)

// Predictor is the PFC stand-in for one channel. It keeps a decaying
// hierarchical sequence model over normalized templates and scores each new
// observation by genuine Shannon surprise:
//
//	surprise = -log2( P(template | context) )
//
// Three interpretable levels compose into one comparable bit score:
//  1. Sequential transitions P(tpl | prev): captures event ordering so a
//     common shape arriving after the wrong predecessor still spikes, while
//     regular multi-step cycles habituate below the flat unigram floor.
//  2. Template unigrams P(tpl): captures baseline event frequency and regime
//     drift across the habituation window.
//  3. Structural token skeletons P(skel): when a template is brand new,
//     moderates surprise slightly if its structural family is already familiar
//     without masking truly novel shapes.
//
// Counts halve across all levels whenever the window fills, keeping memory
// strictly bounded and putting habituation on a chosen timescale.
type Predictor struct {
	counts     map[string]float64
	total      float64
	window     float64
	last       string
	trans      map[string]map[string]float64
	transTot   map[string]float64
	skelCounts map[string]float64
	skelTotal  float64
}

// NextPrediction reports one expected successor template and its conditional
// probability after a given predecessor, for inspection and planning.
type NextPrediction struct {
	Template    string
	Probability float64
	Count       float64
}

const (
	// seqAlphaScale controls how quickly transition context weight alpha =
	// prevTot / (prevTot + seqAlphaScale) rises as a predecessor recurs.
	seqAlphaScale = 4.0
	// seqMinContext is the minimum outgoing mass a predecessor must accrue
	// before its transition surprise blends with the template prior.
	seqMinContext = 3.0
	// skelBlendWeight is the weight given to structural-skeleton backoff when a
	// placeholder-bearing template is unseen, keeping unseen variants clearly
	// surprising while distinguishing familiar structural families from alien ones.
	skelBlendWeight = 0.15
	// skelMinSupport requires a structural family to recur before backoff fires.
	skelMinSupport = 3.0
	// Export key prefixes for persisting transition and skeleton counts inside
	// the existing flat (template -> count) model table with zero schema change.
	exportSeqPrefix  = "\x00seq\x1f"
	exportSkelPrefix = "\x00skel\x1f"
)

// NewPredictor sizes the model's memory: the habituation timescale is
// roughly `window` observations on this channel.
func NewPredictor(window float64) *Predictor {
	if window < 16 {
		window = 16
	}
	return &Predictor{
		counts:     make(map[string]float64),
		window:     window,
		trans:      make(map[string]map[string]float64),
		transTot:   make(map[string]float64),
		skelCounts: make(map[string]float64),
	}
}

// Surprise returns the information content of a template BEFORE learning it.
//
// Cold-start semantics: with no prior, there is no expectation, and the first
// observation is unremarkable (0.5 bits).
func (p *Predictor) Surprise(tpl string) float64 {
	if p.total == 0 {
		return 0.5 // no prior yet
	}
	// Level 2: exact template unigram prior (Laplace smoothed).
	pUni := (p.counts[tpl] + 1) / (p.total + 1)

	// Level 3: structural-skeleton backoff when the exact template is unseen.
	pBase := pUni
	if p.counts[tpl] == 0 && p.skelTotal > 0 {
		if skel := templateSkeleton(tpl); skel != "" && p.skelCounts[skel] >= skelMinSupport {
			pSkel := (p.skelCounts[skel] + 1) / (p.skelTotal + 1)
			pBase = (1-skelBlendWeight)*pUni + skelBlendWeight*pSkel
		}
	}

	// Level 1: first-order Markov transition surprise blended linearly in bits
	// with the template prior so novel unigrams are never double-counted while
	// strong sequence contexts flag unexpected orderings and habituate cycles.
	bits := -math.Log2(pBase)
	if p.last != "" {
		if prevTot := p.transTot[p.last]; prevTot >= seqMinContext {
			cTrans := 0.0
			if nexts := p.trans[p.last]; nexts != nil {
				cTrans = nexts[tpl]
			}
			pTrans := (cTrans + 1) / (prevTot + 1)
			if pTrans > 1 {
				pTrans = 1
			}
			bitsTrans := -math.Log2(pTrans)
			alpha := prevTot / (prevTot + seqAlphaScale)
			bits = (1-alpha)*bits + alpha*bitsTrans
		}
	}
	if bits <= 0 {
		return 0 // a certainty is zero bits, never negative zero
	}
	return bits
}

// Learn folds reality into all three levels of the model and advances the
// channel's sequence context.
func (p *Predictor) Learn(tpl string) {
	p.counts[tpl]++
	p.total++
	if p.last != "" {
		nexts := p.trans[p.last]
		if nexts == nil {
			nexts = make(map[string]float64)
			p.trans[p.last] = nexts
		}
		nexts[tpl]++
		p.transTot[p.last]++
	}
	if skel := templateSkeleton(tpl); skel != "" {
		p.skelCounts[skel]++
		p.skelTotal++
	}
	p.last = tpl
	if p.total > p.window {
		p.compact()
	}
}

// PredictNext returns the highest-probability successors expected after prev,
// ordered strongest first. Returns nil when prev has no recorded successors.
func (p *Predictor) PredictNext(prev string, limit int) []NextPrediction {
	nexts := p.trans[prev]
	tot := p.transTot[prev]
	if len(nexts) == 0 || tot <= 0 {
		return nil
	}
	out := make([]NextPrediction, 0, len(nexts))
	for tpl, c := range nexts {
		out = append(out, NextPrediction{
			Template:    tpl,
			Probability: c / tot,
			Count:       c,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Template < out[j].Template
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Vocabulary reports how many distinct unigram templates the model holds, the
// number compaction keeps bounded.
func (p *Predictor) Vocabulary() int { return len(p.counts) }

// Window reports the habituation timescale the model was sized with.
func (p *Predictor) Window() float64 { return p.window }

// Export returns a flat copy of unigram, transition, and skeleton counts for
// persistence inside the existing model store.
func (p *Predictor) Export() map[string]float64 {
	out := make(map[string]float64, len(p.counts)+len(p.skelCounts))
	maps.Copy(out, p.counts)
	for prev, nexts := range p.trans {
		for next, c := range nexts {
			out[exportSeqPrefix+prev+"\x1f"+next] = c
		}
	}
	for skel, c := range p.skelCounts {
		out[exportSkelPrefix+skel] = c
	}
	return out
}

// Seed restores a persisted model, accepting both legacy unigram-only maps and
// hierarchical exports carrying transition and skeleton entries.
func (p *Predictor) Seed(counts map[string]float64) {
	p.counts = make(map[string]float64, len(counts))
	p.total = 0
	p.trans = make(map[string]map[string]float64)
	p.transTot = make(map[string]float64)
	p.skelCounts = make(map[string]float64)
	p.skelTotal = 0
	p.last = ""

	hasExplicitSkel := false
	for k, c := range counts {
		if c <= 0 {
			continue
		}
		switch {
		case strings.HasPrefix(k, exportSeqPrefix):
			rest := k[len(exportSeqPrefix):]
			prev, next, ok := strings.Cut(rest, "\x1f")
			if !ok || prev == "" || next == "" {
				continue
			}
			nexts := p.trans[prev]
			if nexts == nil {
				nexts = make(map[string]float64)
				p.trans[prev] = nexts
			}
			nexts[next] = c
			p.transTot[prev] += c
		case strings.HasPrefix(k, exportSkelPrefix):
			skel := k[len(exportSkelPrefix):]
			if skel == "" {
				continue
			}
			hasExplicitSkel = true
			p.skelCounts[skel] = c
			p.skelTotal += c
		default:
			p.counts[k] = c
			p.total += c
		}
	}
	if !hasExplicitSkel {
		for tpl, c := range p.counts {
			if skel := templateSkeleton(tpl); skel != "" {
				p.skelCounts[skel] += c
				p.skelTotal += c
			}
		}
	}
}

// compact halves every count across unigrams, transitions, and structural
// skeletons so recent observations dominate and memory stays strictly bounded.
func (p *Predictor) compact() {
	p.total = 0
	for tpl, c := range p.counts {
		c /= 2
		if c < 0.25 {
			delete(p.counts, tpl)
			continue
		}
		p.counts[tpl] = c
		p.total += c
	}
	for prev, nexts := range p.trans {
		tot := 0.0
		for next, c := range nexts {
			c /= 2
			if c < 0.25 {
				delete(nexts, next)
				continue
			}
			nexts[next] = c
			tot += c
		}
		if len(nexts) == 0 {
			delete(p.trans, prev)
			delete(p.transTot, prev)
		} else {
			p.transTot[prev] = tot
		}
	}
	p.skelTotal = 0
	for skel, c := range p.skelCounts {
		c /= 2
		if c < 0.25 {
			delete(p.skelCounts, skel)
			continue
		}
		p.skelCounts[skel] = c
		p.skelTotal += c
	}
}

// templateSkeleton extracts a coarse structural signature for a normalized
// template carrying variable placeholders: the leading non-placeholder word
// paired with its placeholder shape (e.g. "Ping seq=<n> latency=<n>ms" ->
// "ping:<n>:<n>"). Plain-text templates without placeholders carry no separate
// family skeleton so distinct plain lines do not alias each other.
func templateSkeleton(tpl string) string {
	fields := strings.Fields(tpl)
	if len(fields) < 2 {
		return ""
	}
	head := ""
	var placeholders []string
	for _, f := range fields {
		low := strings.ToLower(f)
		if idx := strings.IndexByte(low, '<'); idx >= 0 {
			if end := strings.IndexByte(low[idx:], '>'); end > 1 {
				placeholders = append(placeholders, low[idx:idx+end+1])
				continue
			}
		}
		if head == "" {
			head = strings.Trim(low, ":=,.;!?()[]{}")
		}
	}
	if head == "" || len(placeholders) == 0 {
		return ""
	}
	return head + ":" + strings.Join(placeholders, ":")
}
