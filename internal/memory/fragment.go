// Package memory is the hippocampus and the archive: moments, words,
// concepts, thought operations, and grammar parameters as nodes of one
// typed graph, persisted in sqlite, with a RAM working set in front and
// consolidation rewriting it at sleep.
package memory

import (
	"time"

	"golem/internal/limbic"
)

// A node's kind decides which life it lives in the one shared graph: an
// episodic node is a moment and fades unless practiced, a word node is a
// surface form in some language, a concept node is the amodal hub that
// words name and episodes instantiate, an operation node is one setting
// of the think primitive whose weight is the learned preference for that
// kind of thought, a grammar node is one entrenched parameter of the
// language faculty, a feature node is one interpretable attribute that
// concepts share, the sparse layer similarity reads, and a construction
// node is one sentence pattern the planner fills, the form of an answer
// lifted out of the realizer into memory.
const (
	KindEpisodic     = "episodic"
	KindWord         = "word"
	KindConcept      = "concept"
	KindOperation    = "operation"
	KindGrammar      = "grammar"
	KindFeature      = "feature"
	KindConstruction = "construction"
	// KindCodeNode is a node of a durable code-meaning subgraph (an operation, a
	// conditional, a leaf token, a function node, or an ordered slot). It is semantic
	// scaffolding like a construction: non-episodic, so it is never weight-pruned, and
	// held out of the concept and word space so cognition never sees it.
	KindCodeNode = "codenode"
)

// An edge's relation types the association: temporal is co-occurrence
// (bidirectional), successor is order (directed, earlier to later), names
// points a word at its concept, grounds points a concept at the episodes
// that instantiate it, and feature points a concept at an attribute its
// lived experience exhibits, weighted by how much of it does. A relation
// reified as a concept grounds in the moments that instantiate it like any
// other, and those moments point at what filled each role: agent at what
// acted, patient at what was acted on, so a proposition is a moment with its
// roles named.
const (
	RelTemporal  = "temporal"
	RelSuccessor = "successor"
	RelNames     = "names"
	RelGrounds   = "grounds"
	RelFeature   = "feature"
	RelAgent     = "agent"
	RelPatient   = "patient"
	// RelOpposite links the two pole adjectives of one gradable scale (big and small),
	// so a reader that wants the opposite end of a scale gets it in one hop. It is one
	// source of truth with the scale membership and the pole roles: taught directly and
	// rebuilt at every recompile from same-scale-opposite-role, a derived fast index
	// rather than a second authoritative store to drift against. It joins the adjectives,
	// not the things they order.
	RelOpposite = "opposite"
	// RelTransitive marks a relation concept as transitive: a self-edge that
	// records a learned property of the relation, so a told ordering chains
	// (A before B and B before C entail A before C). It is set when GOLEM is
	// told the relation is transitive, not baked into any construction, so the
	// chaining is a fact about the relation rather than the grammar.
	RelTransitive = "transitive"
	// RelSymmetric marks a relation concept as symmetric: a self-edge recording the learned
	// property that the relation holds both ways ("meet is symmetric", so the cat meeting the
	// dog entails the dog meeting the cat). Like RelTransitive it is set when GOLEM is told the
	// property, and the inference it fires is a graph-stored reasoning rule run against the
	// graph rather than a hardcoded walk, so the reasoning is a taught data artifact.
	RelSymmetric = "symmetric"
	// RelLocative marks a relation concept as locative: a self-edge that records
	// the learned property that the relation places its figure at its ground
	// ("on", "in", "under"). It is set when GOLEM is told the relation is a place,
	// so a "where" query reads it and the clause renders as a copula with a
	// prepositional complement rather than a verb. Like RelTransitive, the
	// character is a fact about the relation in the graph, not baked into a
	// construction.
	RelLocative = "locative"
	// RelPossessive marks a relation concept as possessive: a self-edge recording
	// that the relation holds one thing as another's ("the tree has a leaf"). It lets
	// a Turkish possession ("ağacın yaprağı var"), which marks possession by case and
	// the existential "var" rather than a verb, render and unify across tongues with
	// the English "have"/"own" the same property names.
	RelPossessive = "possessive"
	// RelPartWhole marks a relation concept as part-whole: a self-edge recording that the
	// relation holds one thing as part of another ("the leaf is part of the tree"). A part is
	// located where its whole is, so the containment walk steps through it: a leaf part of a tree
	// that is in the forest is in the forest. Like the others, the character is a fact about the
	// relation in the graph, not baked into a construction.
	RelPartWhole = "partwhole"
	// RelScale links a gradable pole adjective to the dimension it grades along, so "big"
	// and "small" both point at size and a comparison is an ordering on the shared scale
	// rather than a fact hung off a per-tongue comparative relation. The two poles of a
	// scale name its opposite ends; which end each names is a pole role read to orient an
	// ordering and to derive the numeric sign, so the scale is the one place a magnitude
	// comparison lives across tongues.
	RelScale = "scale"
	// RelComparativeForm links a gradable pole adjective to a surface node holding its
	// comparative realization in one tongue ("big" -> "bigger", "daha büyük", "maior"). The
	// serve path reads this stored surface rather than running a morphology rule, so a
	// comparison speaks the same word every time, gate-independent, and the reverse read
	// never mints a per-tongue comparative relation. The edge is spared the nightly decay
	// by its rel (the sibling of the RelNames exclusion in Sleep), so an offline-derived
	// surface stays durable across nights rather than thinning to the link floor.
	RelComparativeForm = "cmpform"
	// RelMarks links a closed-class word to a concept it marks, so a grammatical
	// category the engine reads is derived from the graph rather than a seeded
	// string. A speech-act verb marks the discourse move it carries (clarify,
	// recall), the first colon-class category moved into the graph.
	RelMarks = "marks"
	// RelTrust records how far GOLEM trusts a source: a self-edge on a source node
	// whose weight is the trust, so a telling from that source is weighed by it. It
	// mirrors RelTransitive and RelLocative, a learned property held in the graph
	// rather than a field, so trust is auditable and adjustable like any other weight.
	RelTrust = "trust"
	// RelSource links a told moment to the source that spoke it, so a proposition is
	// auditable back to who said it and its weight can be scaled by that source's
	// trust. A moment with no source edge was the local operator's, trusted.
	RelSource = "source"
	// RelToldIsA records a membership GOLEM was TOLD but has not grounded: told "a zebra
	// is an animal", it links the zebra to the animal category so an is-a question reads a
	// hedged yes. It is kept apart from the grounding edges the categories are built from
	// (RelGrounds), so a told membership is answered defeasibly without ever pulling a
	// thing into a category the way a lived grounding does; the grounded machinery never
	// reads it.
	RelToldIsA = "toldisa"
	// RelKindOf links a narrower category to a broader one it falls under, derived from
	// the percept groundings alone: when a kind holding a settled core of its own grounds
	// mostly percepts a strictly broader abstraction grounds as well (nearly every mammal
	// seen was seen as an animal too), the kind is-a the broader one. Most rather than all,
	// since one stray grounding on a lived graph would otherwise hide a real kind, and a
	// core of its own, since a handful of percepts nest inside all sorts of unrelated sets.
	// It is DEFEASIBLE (an inductive read of finite samples,
	// not a lived grounding), so it is read ONLY by the hedged is-a branch and answers
	// "probably", never the firm "yes" a grounding earns; the grounded machinery
	// (categoriesOf, isA, the firm-derived facts) never reads it, so a wrong or stale kind
	// edge can only soften an answer, never assert a false membership. It lets a member
	// reach a superordinate up the kind ladder even after the superordinate's own thin
	// percept grounding has faded.
	RelKindOf = "kindof"
	// RelOstends links a word to the percept it was pointed at when it was uttered
	// to name it: the freshly attended episode of an ostensive naming, weighted by
	// how fresh that percept was. It is the salience the uniform naming company
	// throws away. A word's temporal company spreads to whatever lingered warm in
	// the scene, so it cannot tell a name said over one constant percept from a
	// category said over varying members; its ostension does, since only what is
	// freshly pointed at earns the edge. The abstraction pass reads it to bind a
	// diluted cross-tongue name to its referent rather than splitting a phantom.
	RelOstends = "ostends"
	// RelCause links a proposition's moment to the moment of the proposition it
	// was told explains it: "the dog chased the cat because the cat took the bone"
	// lays the edge from the chase to the taking, so a why can walk from the fact
	// to its told reason. It is a telling like any other, defeasible and decaying,
	// never a grounded causal model.
	RelCause = "cause"
	// RelPrecondition links a procedure or rule moment to its guard condition
	// moment ("if the disk is full, ..." or "unless the service is healthy, ...").
	RelPrecondition = "precondition"
	// RelStep links a compound procedure moment to each ordered step moment;
	// adjacent steps also link forward via RelSuccessor so the execution order
	// reads straight off the graph.
	RelStep = "step"
	// RelFallback links a procedure or guarded action moment to its fallback or
	// rollback branch moment ("..., otherwise roll back the patch").
	RelFallback = "fallback"
	// RelEpistemic links a concept or proposition moment to an epistemic-kind
	// concept (observed, theoretical, inferred, executed) so the knowledge's
	// nature lives in the graph and selects which disposer checks it.
	RelEpistemic = "epistemic"
	// RelValue links a computed fact to the number its computation evaluated to,
	// the result half of "6 + 7 = 13" held apart from the operand roles so the
	// value reads off the fact directly.
	RelValue = "value"
	// RelComputedBy links a computed fact to the program artifact whose run
	// grounded it, so a value GOLEM computed is auditable back to the very code
	// and the run record that produced it.
	RelComputedBy = "computedby"
	// RelSaidRel, RelSaidAgent, and RelSaidPatient identify the proposition a
	// spoken claim asserted: a trace moment points at the relation and at the
	// concepts that filled its roles. They are deliberately not the proposition
	// shape (grounds into the moment, agent and patient out of it), so a trace
	// of a guess can never be read back as an observed fact by the walks that
	// look for that shape.
	RelSaidRel     = "saidrel"
	RelSaidAgent   = "saidagent"
	RelSaidPatient = "saidpatient"
	// RelDrewOn points a trace moment at a fragment that supported the claim
	// when it was spoken: the moment that holds the proposition, the telling it
	// rests on, or the concept whose resemblance or membership lent the guess.
	// The support's own nature says how it justifies (a told moment carries its
	// source, a percept its channel), so the edge carries no evidence kind. It
	// appears in no prune predicate: a trace never keeps its evidence alive.
	RelDrewOn = "drewon"
)

// Fragment is the atomic unit of GOLEM's memory: one "moment."
//
// This struct is the most important thing in the whole project. It is the
// REPRESENTATION CONTRACT: the membrane every specialized module reads from
// and writes to. The predictor, the hippocampus, and the basal ganglia all
// agree on this shape. Get it right and the parts compose; get it wrong
// and you rewrite everything. Expect to fight with this file.
type Fragment struct {
	ID       uint64       // assigned by the hippocampus on encode
	Channel  string       // the "labeled line" it arrived on (which sense)
	Content  string       // the raw observation that points at the experience
	Template string       // normalized shape of Content; what prediction runs on
	Surprise float64      // information-theoretic surprise (bits) that birthed it
	Limbic   limbic.State // neurochemical snapshot at the instant of encoding
	Time     time.Time
	Weight   float64  // synaptic weight; decays during sleep, drives pruning
	Count    int      // occurrences this fragment stands for; above 1 it is a prototype
	Mass     float64  // salience-weighted occurrence mass: a conscious occurrence weighs 1, a subliminal one less, and genesis gates on the summed mass so routine ambient repetition alone cannot mint a concept
	Submass  float64  // the decayable part of Mass, carried only by sub-conscious traces: it fades each night so a percept mints only when it recurs across episodes faster than the bleed; conscious mass carries none and never fades
	Kind     string   // episodic, word, or concept; empty means episodic
	Lang     string   // language tag on word nodes ("en", "tr"); empty elsewhere
	Category string   // lemma category on concept nodes ("verb", "noun")
	Edited   bool     // hand-touched through the editor, so a shaped memory and a lived one stay distinguishable
	Links    []uint64 // synaptic links to other fragments (the association hook)
}
