package daemon

import (
	"sort"
	"strings"
	"time"

	"golem/internal/grammar"
	"golem/internal/memory"
)

// Unified semantic comprehension for perceptual, multimodal, deictic, and
// ostensive utterances. Rather than matching fixed surface strings like
// `q == "what do you see"`, this decomposes an utterance into semantic roles
// (modality cues, attribute targets, deictic anchors, and candidate concepts)
// so paraphrases like "what do you see here?", "what is in this photo?",
// "what colour is this?", "is this a pear?", "this is a pear", and Turkish
// "burada ne görüyorsun?" / "bu bir armut" all resolve through one meaning layer.

var (
	visualCueWords = map[string]bool{
		"see": true, "saw": true, "seen": true, "seeing": true,
		"look": true, "looks": true, "looking": true,
		"show": true, "shown": true, "describe": true,
		"picture": true, "image": true, "photo": true, "video": true, "screen": true, "frame": true,
		"gör": true, "görüyor": true, "görüyorsun": true, "gördün": true, "gördü": true,
		"resim": true, "resimde": true, "fotoğraf": true, "fotoğrafta": true, "görüntü": true, "görüntüde": true, "videoda": true,
	}
	audioCueWords = map[string]bool{
		"hear": true, "heard": true, "hearing": true, "listen": true,
		"sound": true, "sounds": true, "audio": true, "noise": true, "tone": true,
		"duy": true, "duyuyor": true, "duyuyorsun": true, "duydun": true,
		"ses": true, "sesi": true,
	}
	eventCueWords = map[string]bool{
		"happen": true, "happened": true, "happening": true,
		"move": true, "moved": true, "moving": true, "motion": true, "change": true, "changed": true,
		"oldu": true, "oluyor": true, "hareket": true,
	}
	shapeCueWords = map[string]bool{
		"shape": true, "shaped": true, "form": true, "şekil": true, "şekli": true,
	}
	textureCueWords = map[string]bool{
		"texture": true, "pattern": true, "patterned": true, "doku": true, "desen": true, "desenli": true,
	}
	deicticCueWords = map[string]bool{
		"this": true, "that": true, "here": true, "there": true, "it": true, "its": true,
		"bu": true, "şu": true, "burada": true, "orada": true, "bunu": true, "bunun": true,
	}
	// Known non-noun clause words that must never be echoed back as an unknown
	// noun in "I do not know <phrase> yet".
	clauseBoilerplateWords = map[string]bool{
		"i": true, "you": true, "we": true, "they": true, "he": true, "she": true, "it": true, "me": true, "us": true, "them": true,
		"this": true, "that": true, "these": true, "those": true, "here": true, "there": true, "now": true,
		"do": true, "does": true, "did": true, "can": true, "could": true, "would": true, "will": true, "may": true, "might": true,
		"be": true, "is": true, "am": true, "are": true, "was": true, "were": true, "have": true, "has": true, "had": true,
		"see": true, "saw": true, "seen": true, "hear": true, "heard": true, "think": true, "know": true, "tell": true, "say": true,
		"look": true, "looks": true, "describe": true, "show": true, "mean": true, "means": true, "happen": true, "happened": true,
		"what": true, "which": true, "who": true, "where": true, "when": true, "why": true, "how": true,
		"in": true, "on": true, "at": true, "of": true, "to": true, "for": true, "with": true, "about": true, "from": true,
		"a": true, "an": true, "the": true, "and": true, "or": true, "not": true, "no": true, "yes": true,
		"ben": true, "sen": true, "o": true, "biz": true, "bu": true, "şu": true, "burada": true, "orada": true,
		"ne": true, "kim": true, "nerede": true, "nasıl": true, "neden": true, "hangi": true, "var": true, "yok": true,
		"mı": true, "mi": true, "mu": true, "mü": true, "bir": true, "ve": true, "ya": true, "da": true, "de": true,
	}
)

type semanticIntent struct {
	lang       string
	tokens     []string
	hasVisual  bool
	hasAudio   bool
	hasEvent   bool
	hasColour  bool
	hasShape   bool
	hasTexture bool
	hasDeictic bool
	isQuestion bool
	isWh       bool
	isCopular  bool
}

func (d *Daemon) analyzeSemanticIntent(frame grammar.Frame, raw string) semanticIntent {
	lang := normalizeTongue(frame.Lang)
	toks, _ := grammar.Tokenize(raw)
	in := semanticIntent{
		lang:       lang,
		tokens:     toks,
		isQuestion: frame.Force == grammar.ForceQuestion || strings.Contains(raw, "?"),
		isWh:       frame.Wh != "",
		isCopular:  frame.Action.Phrase == "be",
	}
	for _, t := range toks {
		if visualCueWords[t] {
			in.hasVisual = true
		}
		if audioCueWords[t] {
			in.hasAudio = true
		}
		if eventCueWords[t] {
			in.hasEvent = true
		}
		if colourAnchors[t] {
			in.hasColour = true
		}
		if shapeCueWords[t] {
			in.hasShape = true
		}
		if textureCueWords[t] {
			in.hasTexture = true
		}
		if deicticCueWords[t] {
			in.hasDeictic = true
		}
		if t == "ne" || t == "nasıl" || t == "hangi" || t == "what" || t == "which" || t == "how" {
			in.isWh = true
			in.isQuestion = true
		}
		if t == "mı" || t == "mi" || t == "mu" || t == "mü" {
			in.isQuestion = true
		}
	}
	if len(toks) > 0 && (toks[0] == "describe" || toks[0] == "tell") && (in.hasVisual || in.hasAudio || in.hasDeictic) {
		in.isQuestion = true
		in.isWh = true
	}
	return in
}

// planSemanticPerceptual routes any natural question or ostensive naming about
// freshly perceived visual or auditory media through semantic role analysis.
func (d *Daemon) planSemanticPerceptual(frame grammar.Frame, raw string) (string, bool) {
	recentSee := d.sawFragID != 0 && time.Since(d.sawAt) <= colourFocusWindow
	recentHear := d.heardFragID != 0 && time.Since(d.heardAt) <= hearingFocusWindow
	if !recentSee && !recentHear {
		return "", false
	}

	in := d.analyzeSemanticIntent(frame, raw)
	freshTurn := d.turnHadMedia ||
		(d.sawFragID != 0 && time.Since(d.sawAt) <= 15*time.Second) ||
		(d.heardFragID != 0 && time.Since(d.heardAt) <= 15*time.Second)

	// 1. Live ostensive object naming right after seeing an image:
	// "this is a pear", "it is a pear", "that is an apple", "bu bir armut".
	if !in.isQuestion && recentSee && in.hasDeictic && !in.hasColour && !in.hasAudio {
		if ans, ok := d.planVisualObjectNaming(frame, in, raw); ok {
			return ans, true
		}
	}

	if !in.isQuestion {
		return "", false
	}

	// 2. Perceptual attribute questions about the freshly seen image:
	// "what colour is this?", "what shape is it?", "what texture is this?", "bu ne renk?"
	if recentSee && (in.hasDeictic || freshTurn) {
		if in.hasColour {
			return d.realizePerceptAttribute(in.lang, d.colorWordIn(d.sawSight, in.lang)), true
		}
		if in.hasShape {
			sh := d.sawSight.cv.ContourKind
			if sh == "" {
				sh = d.sawSight.shape
			}
			if sh != "" {
				return d.realizePerceptAttribute(in.lang, sh), true
			}
		}
		if in.hasTexture {
			tx := d.sawSight.texture
			if tx == "" {
				tx = "plain"
			}
			return d.realizePerceptAttribute(in.lang, tx), true
		}
	}

	// 3. Polar identity / attribute check about fresh media:
	// "is this a pear?", "is this a fruit?", "is this orange?", "bu bir armut mu?"
	if recentSee && !in.isWh && (in.hasDeictic || freshTurn) && (in.isCopular || d.hasLeadingCopulaOrTrPolar(in)) {
		if ans, ok := d.planVisualPolarCheck(in); ok {
			return ans, true
		}
	}

	// 4. Open perceptual questions:
	// "what do you see here?", "what's in this image?", "describe this photo",
	// "what do you hear?", "what happened?", "burada ne görüyorsun?"
	wantSee := in.hasVisual || (in.hasEvent && recentSee) || (in.isWh && freshTurn && in.hasDeictic && !in.hasAudio && !in.hasOtherNamedTopic(d))
	wantHear := in.hasAudio || (in.hasEvent && recentHear) || (in.isWh && freshTurn && in.hasDeictic && !recentSee)
	if !wantSee && !wantHear {
		return "", false
	}

	var parts []string
	if wantSee && recentSee {
		parts = append(parts, d.realizeVisualPercept(in.lang, d.sawSight, d.sawCaption, d.sawRecognized, d.sawMotion))
	}
	if wantHear && recentHear {
		parts = append(parts, d.realizeAuditoryPercept(in.lang, d.heardDesc, d.heardCaption, d.heardRecognized))
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " "), true
}

func (in semanticIntent) hasOtherNamedTopic(d *Daemon) bool {
	for _, t := range in.tokens {
		if clauseBoilerplateWords[t] || visualCueWords[t] || audioCueWords[t] || eventCueWords[t] || deicticCueWords[t] {
			continue
		}
		if d.resolveConceptLang(t, in.lang) != nil {
			return true
		}
	}
	return false
}

func (d *Daemon) hasLeadingCopulaOrTrPolar(in semanticIntent) bool {
	if len(in.tokens) < 2 {
		return false
	}
	if d.gram.WordClass(in.lang, in.tokens[0]) == "cop" {
		return true
	}
	last := in.tokens[len(in.tokens)-1]
	return last == "mı" || last == "mi" || last == "mu" || last == "mü"
}

// planVisualPolarCheck answers "is this a pear?", "is this a fruit?", or
// "is this orange?" against the freshly perceived visual state.
func (d *Daemon) planVisualPolarCheck(in semanticIntent) (string, bool) {
	// Extract the candidate predicate noun/adjective (the last non-boilerplate content word).
	targetWord := ""
	for i := len(in.tokens) - 1; i >= 0; i-- {
		t := in.tokens[i]
		if clauseBoilerplateWords[t] || visualCueWords[t] || deicticCueWords[t] {
			continue
		}
		targetWord = t
		break
	}
	if targetWord == "" {
		return "", false
	}
	// Check measured colour first ("is this orange?" / "is this red?").
	if cell, ok := d.colourCellForWord(targetWord, in.lang); ok {
		measured := d.colorFor(d.sawSight, in.lang)
		if cell.Content == d.sawSight.cell || strings.EqualFold(targetWord, measured) {
			if in.lang == "tr" {
				return "Evet, bu " + measured + ".", true
			}
			return "Yes, it is " + measured + ".", true
		}
		if in.lang == "tr" {
			return "Hayır, bu " + measured + ".", true
		}
		return "No, it is " + measured + ".", true
	}
	// Check recognized concept identity or category membership ("is this a pear?", "is this a fruit?").
	targetC := d.resolveConceptLang(targetWord, in.lang)
	if d.sawRecognized != nil && targetC != nil {
		if d.sawRecognized.ID == targetC.ID || d.isA(d.sawRecognized.ID, targetC.ID) {
			recName := d.conceptName(d.sawRecognized.ID, d.sawRecognized.Content, in.lang)
			if in.lang == "tr" {
				return "Muhtemelen, " + recName + " gibi görünüyor.", true
			}
			return "Probably, it looks like " + d.gram.IndefiniteIn(in.lang, recName) + ".", true
		}
	}
	// Honest calibrated uncertainty: describe what was measured and admit unsureness.
	seenLine := d.realizeVisualPercept(in.lang, d.sawSight, d.sawCaption, d.sawRecognized, nil)
	if in.lang == "tr" {
		return seenLine + " Bunun " + d.gram.IndefiniteIn("tr", targetWord) + " olup olmadığından emin değilim.", true
	}
	return seenLine + " I am not sure whether it is " + d.gram.IndefiniteIn(in.lang, targetWord) + ".", true
}

// planVisualObjectNaming grounds an ostensive object label told right after
// seeing an image ("this is a pear", "it is a pear", "bu bir armut") so future
// similar images recognize the concept via visual feature resemblance.
func (d *Daemon) planVisualObjectNaming(frame grammar.Frame, in semanticIntent, raw string) (string, bool) {
	if frame.Force != grammar.ForceStatement || frame.Negate || frame.Comparative {
		return "", false
	}
	// Require an explicit indefinite predicate ("this is a pear", "bu bir armut")
	// so bare adjectives ("it is crimson") still route to planColorNaming.
	if !d.hasIndefPredicate(in.lang, raw) {
		return "", false
	}
	if len(in.tokens) < 3 {
		return "", false
	}
	if !deicticCueWords[in.tokens[0]] {
		return "", false
	}
	label := in.tokens[len(in.tokens)-1]
	if label == "" || clauseBoilerplateWords[label] || visualCueWords[label] || colourAnchors[label] {
		return "", false
	}
	// Strip Turkish copular suffix -dur/-dır/-tur/-tır on final noun if present.
	if in.lang == "tr" {
		for _, suf := range []string{"dur", "dür", "dır", "dir", "tur", "tür", "tır", "tir"} {
			if len(label) > len(suf)+2 && strings.HasSuffix(label, suf) {
				label = strings.TrimSuffix(label, suf)
				break
			}
		}
	}
	// Resolve existing concept for label or mint a fresh noun concept.
	c := d.resolveConceptLang(label, in.lang)
	if c == nil || d.scaffoldingConcept(c.ID) || c.Category == "relation" {
		c = d.mintNounConcept(label, in.lang)
	}
	if c == nil {
		return "", false
	}
	// Ground this concept directly to the freshly perceived visual moment and
	// attach the measured classical CV features so future similar images match!
	_ = d.store.LinkRel(c.ID, d.sawFragID, memory.RelGrounds, deliberateName)
	d.attachVisualFeatures(c.ID, d.sawSight)
	if w, _, err := d.mintWordNode(label, in.lang, d.chem.Snapshot(), time.Now()); err == nil {
		_ = d.store.LinkRel(w.ID, c.ID, memory.RelNames, deliberateName)
	}
	d.sawRecognized = c
	d.noteFocus(c)
	return d.realizeOstensiveAck(in.lang, "vision", label), true
}

// recognizeVisual finds the best matching known concept for a seen image by
// combining text-caption feature resemblance with direct classical-CV RelFeature
// (`vis:*`) overlap (so ostensively taught visual objects like "this is a pear"
// recognize immediately on future photos).
func (d *Daemon) recognizeVisual(caption string, s sighting) *memory.Fragment {
	// 1. Check direct vis:* feature overlap against grounded noun concepts first.
	visFeats := s.visualFeatureWeights()
	if len(visFeats) > 0 {
		names := make([]string, 0, len(visFeats))
		for k := range visFeats {
			names = append(names, k)
		}
		if nodes, err := d.store.FeatureNodesByName(names, time.Now()); err == nil && len(nodes) > 0 {
			fIDs := make([]uint64, 0, len(nodes))
			fNameByID := make(map[uint64]string, len(nodes))
			for nm, fid := range nodes {
				if fid != 0 {
					fIDs = append(fIDs, fid)
					fNameByID[fid] = nm
				}
			}
			if edges, err := d.store.LinksToRel(fIDs, memory.RelFeature); err == nil && len(edges) > 0 {
				scores := map[uint64]float64{}
				counts := map[uint64]int{}
				for _, e := range edges {
					if e.From == d.sawFragID {
						continue
					}
					w := visFeats[fNameByID[e.To]]
					scores[e.From] += w * e.Weight
					counts[e.From]++
				}
				candIDs := make([]uint64, 0, len(scores))
				for cid, cnt := range counts {
					if cnt >= 3 {
						candIDs = append(candIDs, cid)
					}
				}
				if len(candIDs) > 0 {
					if frags, err := d.store.FragmentsByIDs(candIDs); err == nil {
						var best *memory.Fragment
						bestScore := 0.0
						for _, f := range frags {
							if f.Kind != memory.KindConcept || f.Category == "relation" || d.scaffoldingConcept(f.ID) {
								continue
							}
							if sc := scores[f.ID]; sc > bestScore {
								best = f
								bestScore = sc
							}
						}
						if best != nil && bestScore >= 1.5 {
							return best
						}
					}
				}
			}
		}
	}
	// 2. Fall back to caption-feature resemblance walk.
	resembled := d.recognize(caption)
	if len(resembled) > 0 {
		return resembled[0]
	}
	return nil
}

// extractGenuineUnknown filters a fallback topic phrase so GOLEM only says
// "I do not know <X> yet" for an actual unknown word (like "flibber"), never
// for a multi-word clause fragment of known pronouns, verbs, and adverbs
// ("you see here").
func (d *Daemon) extractGenuineUnknown(lang, phrase string) (string, bool) {
	lang = normalizeTongue(lang)
	trimmed := strings.TrimSpace(phrase)
	if trimmed == "" {
		return "", false
	}
	toks, _ := grammar.Tokenize(trimmed)
	if len(toks) == 0 {
		return "", false
	}
	// Single token: keep unless it is pure clause boilerplate.
	if len(toks) == 1 {
		if clauseBoilerplateWords[toks[0]] || d.gram.IsFunctionWord(lang, toks[0]) {
			return "", false
		}
		return trimmed, true
	}
	// Multi-token span: only surface a token that is genuinely unknown in memory
	// and not boilerplate/function/known concept/known relation.
	var unknowns []string
	for _, t := range toks {
		if clauseBoilerplateWords[t] || d.gram.IsFunctionWord(lang, t) {
			continue
		}
		if d.resolveConceptLang(t, lang) != nil || d.resolveRelationSurface(lang, t) != nil {
			continue
		}
		unknowns = append(unknowns, t)
	}
	if len(unknowns) == 1 {
		return unknowns[0], true
	}
	sort.Strings(unknowns)
	if len(unknowns) > 1 {
		return unknowns[0], true
	}
	return "", false
}
