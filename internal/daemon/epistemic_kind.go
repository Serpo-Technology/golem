package daemon

import (
	"fmt"
	"strings"
	"time"

	"golem/internal/events"
	"golem/internal/grammar"
	"golem/internal/memory"
)

// Graph-level epistemic kinds and kind-dispatched propose-and-dispose.
//
// GOLEM represents the nature of knowledge (observed, theoretical, inferred,
// executed) as first-class concepts in the memory graph linked via RelEpistemic
// rather than burying the distinction only in hardcoded edge weights. Each kind
// selects its own disposer:
//   - observed:    perception (grounded sensory prototypes and ostensive categories)
//   - executed:    execution (verified computation or operational run artifacts)
//   - theoretical: coherence (cycle-safe transitive climbing of RelToldIsA and
//                  grounded superordinates, checked against grounded denials and
//                  spoken with calibrated hedging)
//   - inferred:    coherence + derivation (kind ladders and relational rules)

const (
	EpistemicObserved    = "observed"
	EpistemicTheoretical = "theoretical"
	EpistemicInferred    = "inferred"
	EpistemicExecuted    = "executed"

	epistemicCategory = "epistemic"
	maxCoherenceDepth = 8
)

var validEpistemicKinds = map[string]bool{
	EpistemicObserved:    true,
	EpistemicTheoretical: true,
	EpistemicInferred:    true,
	EpistemicExecuted:    true,
}

func epistemicTemplate(kind string) string { return "epistemic:" + kind }

// ensureEpistemicKind returns the graph concept representing an epistemic kind
// (observed, theoretical, inferred, executed), minting it and its English word
// node on first use.
func (d *Daemon) ensureEpistemicKind(kind string) (*memory.Fragment, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if !validEpistemicKinds[kind] {
		return nil, fmt.Errorf("unknown epistemic kind %q", kind)
	}
	tpl := epistemicTemplate(kind)
	if c, err := d.store.ConceptByTemplate(tpl); err == nil && c != nil {
		return c, nil
	}
	now := time.Now()
	c := &memory.Fragment{
		Kind:     memory.KindConcept,
		Channel:  "concept",
		Content:  kind,
		Template: tpl,
		Category: epistemicCategory,
		Limbic:   d.chem.Snapshot(),
		Time:     now,
	}
	if _, err := d.store.Encode(c); err != nil {
		return nil, err
	}
	if w, _, err := d.store.WordNode(kind, "en", d.chem.Snapshot(), now); err == nil && w != nil {
		_ = d.store.SetLinkRel(w.ID, c.ID, memory.RelNames, 1.0)
	}
	return c, nil
}

// tagEpistemicKind attaches a RelEpistemic edge from fragmentID to the graph
// concept for kind, making the knowledge's epistemic nature explicit and
// inspectable in the graph.
func (d *Daemon) tagEpistemicKind(fragmentID uint64, kind string) {
	if fragmentID == 0 || !validEpistemicKinds[kind] {
		return
	}
	kc, err := d.ensureEpistemicKind(kind)
	if err != nil || kc == nil {
		return
	}
	if err := d.store.SetLinkRel(fragmentID, kc.ID, memory.RelEpistemic, 1.0); err == nil {
		d.event(events.Event{Ev: "link", From: fragmentID, To: kc.ID, Rel: memory.RelEpistemic, Weight: 1.0})
	}
}

// epistemicKindOf reads a fragment's epistemic kind from explicit RelEpistemic
// edges first, falling back transparently to the graph's own structural
// evidence so existing brains report accurate epistemic kinds with no migration.
func (d *Daemon) epistemicKindOf(fragmentID uint64) string {
	if fragmentID == 0 {
		return ""
	}
	if edges, err := d.store.LinksFromRel([]uint64{fragmentID}, memory.RelEpistemic); err == nil && len(edges) > 0 {
		ids := make([]uint64, 0, len(edges))
		for _, e := range edges {
			ids = append(ids, e.To)
		}
		if frags, err := d.store.FragmentsByIDs(ids); err == nil {
			byID := make(map[uint64]*memory.Fragment, len(frags))
			for _, f := range frags {
				byID[f.ID] = f
			}
			// Prefer stronger empirical kinds if multiple tags exist.
			best := ""
			rank := map[string]int{
				EpistemicExecuted:    4,
				EpistemicObserved:    3,
				EpistemicInferred:    2,
				EpistemicTheoretical: 1,
			}
			for _, e := range edges {
				if f := byID[e.To]; f != nil && f.Category == epistemicCategory {
					if rank[f.Content] > rank[best] {
						best = f.Content
					}
				}
			}
			if best != "" {
				return best
			}
		}
	}
	// Structural fallback for untagged legacy fragments.
	if edges, err := d.store.LinksFromRel([]uint64{fragmentID}, memory.RelComputedBy); err == nil && len(edges) > 0 {
		return EpistemicExecuted
	}
	if d.hasSensoryGrounding(fragmentID) {
		return EpistemicObserved
	}
	if edges, err := d.store.LinksFromRel([]uint64{fragmentID}, memory.RelToldIsA); err == nil && len(edges) > 0 {
		return EpistemicTheoretical
	}
	if edges, err := d.store.LinksToRel([]uint64{fragmentID}, memory.RelToldIsA); err == nil && len(edges) > 0 {
		return EpistemicTheoretical
	}
	if edges, err := d.store.LinksFromRel([]uint64{fragmentID}, memory.RelKindOf); err == nil && len(edges) > 0 {
		return EpistemicInferred
	}
	return ""
}

// hasSensoryGrounding reports whether conceptID grounds directly in at least
// one sensory episodic prototype (not an utterance or thought).
func (d *Daemon) hasSensoryGrounding(conceptID uint64) bool {
	grounds, err := d.store.LinksFromRel([]uint64{conceptID}, memory.RelGrounds)
	if err != nil || len(grounds) == 0 {
		return false
	}
	ids := make([]uint64, 0, len(grounds))
	for _, g := range grounds {
		ids = append(ids, g.To)
	}
	frags, err := d.store.FragmentsByIDs(ids)
	if err != nil {
		return false
	}
	for _, f := range frags {
		if f.Kind == memory.KindEpisodic && f.Channel != "tell" && f.Channel != "thought" && f.Channel != procedureChannel {
			return true
		}
	}
	return false
}

// isTheoreticalCategory reports whether catID acts as a told-only or explicit
// theoretical category (tagged theoretical or already holding incoming RelToldIsA
// members), allowing coherent told hierarchies even without sensory percepts.
func (d *Daemon) isTheoreticalCategory(catID uint64) bool {
	if d.epistemicKindOf(catID) == EpistemicTheoretical {
		return true
	}
	edges, err := d.store.LinksToRel([]uint64{catID}, memory.RelToldIsA)
	return err == nil && len(edges) > 0
}

// coherentToldIsA is the coherence disposer for told and theoretical
// memberships. Starting from memberID and its grounded categories, it performs
// a cycle-safe bounded BFS across RelToldIsA edges, climbing into grounded isA
// and kind-ladder superordinates at every hop. It never promotes a told fact
// into grounded perception; callers speak its result hedged ("Probably").
func (d *Daemon) coherentToldIsA(memberID, catID uint64) bool {
	if memberID == 0 || catID == 0 || memberID == catID {
		return false
	}
	type node struct {
		id    uint64
		depth int
	}
	visited := map[uint64]bool{memberID: true}
	queue := []node{{id: memberID, depth: 0}}
	for _, c := range d.categoriesOf(memberID) {
		if !visited[c] {
			visited[c] = true
			queue = append(queue, node{id: c, depth: 0})
		}
	}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.depth >= maxCoherenceDepth {
			continue
		}
		edges, err := d.store.LinksFromRel([]uint64{cur.id}, memory.RelToldIsA)
		if err != nil {
			continue
		}
		for _, e := range edges {
			if e.To == catID || d.isA(e.To, catID) {
				return true
			}
			if d.cfg.KindLadderEnabled && d.kindSupersOf(e.To)[catID] {
				return true
			}
			if !visited[e.To] {
				visited[e.To] = true
				queue = append(queue, node{id: e.To, depth: cur.depth + 1})
			}
		}
	}
	return false
}

// planEpistemicKind handles statements and questions explicitly about what
// kind of knowledge a concept is ("a theorem is theoretical", "is a theorem
// theoretical?", "what kind of knowledge is a cat?").
func (d *Daemon) planEpistemicKind(frame grammar.Frame, raw string, momentID uint64) (string, bool) {
	low := strings.ToLower(strings.TrimSpace(strings.TrimRight(raw, ".!? ")))
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}

	// 1. Open query: "what kind of knowledge is <X>"
	for _, prefix := range []string{"what kind of knowledge is ", "what epistemic kind is "} {
		if strings.HasPrefix(low, prefix) {
			phrase := stripLeadingArticle(strings.TrimSpace(low[len(prefix):]))
			c := d.resolveConcept(phrase)
			if c == nil {
				return d.realizeAs(lang, grammar.Frame{
					Force:   grammar.ForceStatement,
					Action:  grammar.Term{Phrase: "know"},
					Negate:  true,
					Patient: grammar.Term{Phrase: "what kind of knowledge " + phrase + " is"},
				}, d.chem.Snapshot()), true
			}
			kind := d.epistemicKindOf(c.ID)
			if kind == "" {
				return d.realizeAs(lang, grammar.Frame{
					Force:   grammar.ForceStatement,
					Action:  grammar.Term{Phrase: "know"},
					Negate:  true,
					Patient: grammar.Term{Phrase: "what kind of knowledge " + phrase + " is"},
				}, d.chem.Snapshot()), true
			}
			name := grammar.Indefinite(d.conceptName(c.ID, c.Content, lang))
			return upperFirst(name) + " is " + kind + ".", true
		}
	}

	// 2. Polar query: "is <X> theoretical / observed / inferred / executed?"
	if frame.Force == grammar.ForceQuestion && strings.HasPrefix(low, "is ") {
		fields := strings.Fields(low[3:])
		if len(fields) >= 2 && validEpistemicKinds[fields[len(fields)-1]] {
			askedKind := fields[len(fields)-1]
			subjPhrase := stripLeadingArticle(strings.Join(fields[:len(fields)-1], " "))
			subj := d.resolveConcept(subjPhrase)
			if subj == nil {
				return d.realizeAs(lang, grammar.Frame{
					Force:   grammar.ForceStatement,
					Action:  grammar.Term{Phrase: "know"},
					Negate:  true,
					Patient: grammar.Term{Phrase: "whether " + subjPhrase + " is " + askedKind},
				}, d.chem.Snapshot()), true
			}
			actual := d.epistemicKindOf(subj.ID)
			name := grammar.Indefinite(d.conceptName(subj.ID, subj.Content, lang))
			if actual == askedKind {
				return "Yes, " + lowerFirst(name) + " is " + askedKind + ".", true
			}
			if actual != "" {
				return "No, " + lowerFirst(name) + " is " + actual + ".", true
			}
			return d.realizeAs(lang, grammar.Frame{
				Force:   grammar.ForceStatement,
				Action:  grammar.Term{Phrase: "know"},
				Negate:  true,
				Patient: grammar.Term{Phrase: "whether " + name + " is " + askedKind},
			}, d.chem.Snapshot()), true
		}
	}

	// 3. Explicit tagging statement: "<X> is theoretical / observed / inferred / executed"
	if frame.Force == grammar.ForceStatement && !frame.Negate && !frame.Comparative && frame.LocPrep == "" {
		if left, right, ok := strings.Cut(low, " is "); ok {
			askedKind := strings.TrimSpace(right)
			subjPhrase := stripLeadingArticle(strings.TrimSpace(left))
			if validEpistemicKinds[askedKind] && subjPhrase != "" && d.momentTrust(momentID) >= defaultSourceTrust {
				subj := d.resolveConcept(subjPhrase)
				if subj == nil {
					subj = d.mintNounConcept(subjPhrase, lang)
				}
				if subj == nil {
					return "", false
				}
				d.tagEpistemicKind(subj.ID, askedKind)
				d.noteFocus(subj)
				name := grammar.Indefinite(d.conceptName(subj.ID, subj.Content, lang))
				return upperFirst(d.gram.Word(lang, "isee")) + " " + lowerFirst(name) + " is " + askedKind + ".", true
			}
		}
	}

	return "", false
}

func stripLeadingArticle(s string) string {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) >= 2 && (f[0] == "a" || f[0] == "an" || f[0] == "the") {
		return strings.Join(f[1:], " ")
	}
	return strings.TrimSpace(s)
}
