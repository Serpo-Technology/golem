package daemon

import (
	"math"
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
		"this": true, "that": true, "here": true, "there": true, "it": true, "its": true, "them": true, "they": true,
		"bu": true, "şu": true, "o": true, "onlar": true, "burada": true, "orada": true,
		"bunu": true, "bunun": true, "onu": true, "onun": true,
	}
	opinionCueWords = map[string]bool{
		"think": true, "opinion": true, "view": true,
		"düşün": true, "düşünüyorsun": true, "düşünürsün": true, "düşüncen": true, "fikir": true, "fikrin": true,
	}
	elaborateCueWords = map[string]bool{
		"about": true, "tell": true, "describe": true, "explain": true, "talk": true,
		"hakkında": true, "anlat": true, "bahset": true, "bilgi": true,
	}
	moreCueWords = map[string]bool{
		"more": true, "else": true, "further": true,
		"fazla": true, "başka": true,
	}
	alikeCueWords = map[string]bool{
		"alike": true, "similar": true, "similarity": true, "similarities": true, "common": true,
		"benzer": true, "benzerlik": true, "benzerler": true, "benziyor": true, "ortak": true,
	}
	differCueWords = map[string]bool{
		"differ": true, "different": true, "difference": true, "differences": true,
		"fark": true, "farkı": true, "farklı": true, "farklılık": true,
	}
	topicPrepWords = map[string]bool{
		"about": true, "of": true, "on": true, "hakkında": true,
	}
	spatialPosWords = map[string]string{
		"left": "left", "sol": "left", "solda": "left", "soldaki": "left", "solunda": "left",
		"right": "right", "sağ": "right", "sağda": "right", "sağdaki": "right", "sağında": "right",
		"top": "top", "üst": "top", "üstte": "top", "üstteki": "top", "üstünde": "top",
		"bottom": "bottom", "alt": "bottom", "altta": "bottom", "alttaki": "bottom", "altında": "bottom",
		"middle": "center", "center": "center", "centre": "center", "orta": "center", "ortada": "center", "ortadaki": "center",
	}
	spatialRelWords = map[string]string{
		"next": "next_to", "beside": "next_to", "near": "next_to", "yanında": "next_to", "yanındaki": "next_to",
		"above": "above", "below": "below", "solunda": "left_of", "sağında": "right_of", "üstünde": "above", "altında": "below",
	}
	objCountWords = map[string]bool{
		"many": true, "count": true, "objects": true, "things": true, "shapes": true,
		"kaç": true, "tane": true, "nesne": true, "biçim": true,
	}
	// Known non-noun clause words that must never be echoed back as an unknown
	// noun in "I do not know <phrase> yet".
	clauseBoilerplateWords = map[string]bool{
		"i": true, "you": true, "we": true, "they": true, "he": true, "she": true, "it": true, "me": true, "us": true, "them": true,
		"this": true, "that": true, "these": true, "those": true, "here": true, "there": true, "now": true, "one": true,
		"do": true, "does": true, "did": true, "can": true, "could": true, "would": true, "will": true, "may": true, "might": true,
		"be": true, "is": true, "am": true, "are": true, "was": true, "were": true, "have": true, "has": true, "had": true,
		"see": true, "saw": true, "seen": true, "hear": true, "heard": true, "think": true, "know": true, "tell": true, "say": true,
		"look": true, "looks": true, "describe": true, "explain": true, "talk": true, "show": true, "mean": true, "means": true, "happen": true, "happened": true,
		"what": true, "which": true, "who": true, "where": true, "when": true, "why": true, "how": true,
		"in": true, "on": true, "at": true, "of": true, "to": true, "for": true, "with": true, "about": true, "from": true, "between": true,
		"a": true, "an": true, "the": true, "and": true, "or": true, "not": true, "no": true, "yes": true,
		"more": true, "else": true, "further": true, "alike": true, "similar": true, "similarity": true, "similarities": true, "common": true,
		"differ": true, "different": true, "difference": true, "differences": true, "like": true, "opinion": true, "your": true, "my": true,
		"left": true, "right": true, "top": true, "bottom": true, "middle": true, "center": true, "centre": true,
		"next": true, "beside": true, "near": true, "above": true, "below": true, "many": true, "objects": true, "things": true, "shapes": true,
		"ben": true, "bana": true, "sen": true, "o": true, "onu": true, "onun": true, "onlar": true, "biz": true,
		"bu": true, "bunu": true, "bunun": true, "şu": true, "burada": true, "orada": true, "olan": true,
		"ne": true, "nedir": true, "neler": true, "kim": true, "nerede": true, "nasıl": true, "neden": true, "hangi": true, "var": true, "yok": true,
		"mı": true, "mi": true, "mu": true, "mü": true, "bir": true, "ve": true, "ile": true, "ya": true, "da": true, "de": true,
		"hakkında": true, "düşünüyorsun": true, "düşünürsün": true, "düşün": true, "biliyorsun": true, "anlat": true, "bahset": true, "bilgi": true, "ver": true,
		"daha": true, "fazla": true, "başka": true, "benzer": true, "benzerler": true, "benziyor": true, "ortak": true, "yön": true, "yönü": true, "yönleri": true,
		"fark": true, "farkı": true, "farklı": true, "farklılık": true, "arasında": true, "arasındaki": true,
		"sol": true, "solda": true, "soldaki": true, "solunda": true, "sağ": true, "sağda": true, "sağdaki": true, "sağında": true,
		"üst": true, "üstte": true, "üstteki": true, "üstünde": true, "alt": true, "altta": true, "alttaki": true, "altında": true,
		"orta": true, "ortada": true, "ortadaki": true, "yanında": true, "yanındaki": true, "kaç": true, "tane": true, "nesne": true, "biçim": true,
	}
)

type semanticIntent struct {
	lang         string
	tokens       []string
	hasVisual    bool
	hasAudio     bool
	hasEvent     bool
	hasColour    bool
	hasShape     bool
	hasTexture   bool
	hasDeictic   bool
	hasOpinion   bool
	hasElaborate bool
	hasMore      bool
	hasAlike     bool
	hasDiffer    bool
	hasTopicPrep bool
	hasObjCount  bool
	spatialPos   string
	spatialRel   string
	isQuestion   bool
	isWh         bool
	isCopular    bool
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
	hasLikeTok := false
	hasCopTok := in.isCopular
	hasDoAux := false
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
		if deicticCueWords[t] || d.gram.WordClass(lang, t) == "pro" {
			in.hasDeictic = true
		}
		if opinionCueWords[t] {
			in.hasOpinion = true
		}
		if elaborateCueWords[t] {
			in.hasElaborate = true
		}
		if moreCueWords[t] {
			in.hasMore = true
		}
		if alikeCueWords[t] {
			in.hasAlike = true
		}
		if differCueWords[t] {
			in.hasDiffer = true
		}
		if topicPrepWords[t] {
			in.hasTopicPrep = true
		}
		if objCountWords[t] {
			in.hasObjCount = true
		}
		if pos, ok := spatialPosWords[t]; ok && in.spatialPos == "" {
			in.spatialPos = pos
		}
		if rel, ok := spatialRelWords[t]; ok && in.spatialRel == "" {
			in.spatialRel = rel
		}
		if t == "like" {
			hasLikeTok = true
		}
		if d.gram.WordClass(lang, t) == "cop" {
			hasCopTok = true
		}
		if t == "do" || t == "does" || t == "did" {
			hasDoAux = true
		}
		if t == "ne" || t == "nedir" || t == "neler" || t == "nasıl" || t == "hangi" || t == "what" || t == "which" || t == "how" {
			in.isWh = true
			in.isQuestion = true
		}
		if t == "mı" || t == "mi" || t == "mu" || t == "mü" {
			in.isQuestion = true
		}
	}
	// Bare "like" only marks similarity in copular comparisons ("how is X like Y?",
	// "is X like Y?"), never in verbal clauses ("do dogs like bones?") or perception.
	if hasLikeTok && hasCopTok && !hasDoAux && !in.hasVisual && !in.hasAudio {
		in.hasAlike = true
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

	// 1. Live ostensive object or region naming right after seeing an image or hearing a sound:
	// "the one on the left is an apple", "soldaki bir elma", "this is a pear", "bu bir armut",
	// or "this is a chime" / "bu bir zil" right after hearing a clip.
	if !in.isQuestion {
		if recentSee && len(d.sawSight.cv.Regions) >= 2 && !in.hasAudio {
			if ans, ok := d.planVisualRegionNaming(frame, in, raw); ok {
				return ans, true
			}
		}
		if recentSee && in.hasDeictic && !in.hasColour && !in.hasAudio {
			if ans, ok := d.planVisualObjectNaming(frame, in, raw); ok {
				return ans, true
			}
		}
		if recentHear && !recentSee && in.hasDeictic && !in.hasColour {
			if ans, ok := d.planAudioDeicticNaming(frame, in, raw); ok {
				return ans, true
			}
		}
		return "", false
	}

	// 2a. Multi-object counting & spatial queries about the freshly seen image:
	// "how many objects do you see?", "what is next to the pear?", "what is on the left?",
	// "kaç nesne görüyorsun?", "soldaki ne?", "armudun yanında ne var?"
	if recentSee {
		if in.hasObjCount && (in.hasVisual || in.hasDeictic || freshTurn || len(d.sawSight.cv.Regions) > 0) {
			n := len(d.sawSight.cv.Regions)
			if n == 0 && d.sawCaption != "" {
				n = 1
			}
			return d.realizeObjectCount(in.lang, n), true
		}
		if len(d.sawSight.cv.Regions) >= 2 && (in.spatialRel != "" || in.spatialPos != "") {
			if ans, ok := d.planVisualRelativeQuery(in); ok {
				return ans, true
			}
		}
		if in.spatialPos != "" && (in.isWh || in.hasVisual || in.hasDeictic || freshTurn) {
			if ans, ok := d.planVisualPositionalQuery(in); ok {
				return ans, true
			}
		}
	}

	// 2. Perceptual attribute questions about the freshly seen image:
	// "what colour is this?", "what shape is it?", "what texture is this?", "bu ne renk?"
	if recentSee && (in.hasDeictic || in.hasVisual || d.turnHadMedia || (freshTurn && !in.hasOtherNamedTopic(d))) {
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
	if recentSee && !in.isWh && (in.hasDeictic || in.hasVisual || d.turnHadMedia) && (in.isCopular || d.hasLeadingCopulaOrTrPolar(in)) {
		if ans, ok := d.planVisualPolarCheck(in); ok {
			return ans, true
		}
	}

	// 4. Open perceptual questions:
	// "what do you see here?", "what's in this image?", "describe this photo",
	// "what do you hear?", "what happened?", "burada ne görüyorsun?"
	wantSee := in.hasVisual || (in.hasEvent && recentSee) ||
		(in.isWh && freshTurn && in.hasDeictic && !in.hasAudio && !in.hasOpinion && !in.hasTopicPrep && !in.hasMore && !in.hasOtherNamedTopic(d))
	wantHear := in.hasAudio || (in.hasEvent && recentHear) ||
		(in.isWh && freshTurn && in.hasDeictic && !recentSee && !in.hasOpinion && !in.hasTopicPrep && !in.hasMore)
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
	// Extract candidate content words; an explicit two-noun copular question
	// ("is a dog an animal?") without a deictic or visual cue belongs to planIsA,
	// not to the recent visual frame.
	var contentWords []string
	for _, t := range in.tokens {
		if clauseBoilerplateWords[t] || visualCueWords[t] || deicticCueWords[t] {
			continue
		}
		if d.gram.WordClass(in.lang, t) != "" {
			continue
		}
		contentWords = append(contentWords, t)
	}
	if len(contentWords) == 0 {
		return "", false
	}
	if !in.hasDeictic && !in.hasVisual && len(contentWords) >= 2 {
		return "", false
	}
	targetWord := contentWords[len(contentWords)-1]
	// Check measured colour first ("is this orange?" / "is this red?").
	if cell, ok := d.colourCellForWord(targetWord, in.lang); ok {
		measured := d.colorWordIn(d.sawSight, in.lang)
		match := cell.Content == d.sawSight.cell || strings.EqualFold(targetWord, measured)
		return d.realizePerceptPolarColour(in.lang, measured, match), true
	}
	// Check recognized concept identity or category membership ("is this a pear?", "is this a fruit?").
	targetC := d.resolveConceptLang(targetWord, in.lang)
	if d.sawRecognized != nil && targetC != nil {
		if d.sawRecognized.ID == targetC.ID || d.isA(d.sawRecognized.ID, targetC.ID) {
			recName := d.conceptName(d.sawRecognized.ID, d.sawRecognized.Content, in.lang)
			return d.realizePerceptPolarLooks(in.lang, recName), true
		}
	}
	// Honest calibrated uncertainty: describe what was measured and admit unsureness.
	seenLine := d.realizeVisualPercept(in.lang, d.sawSight, d.sawCaption, d.sawRecognized, nil)
	return seenLine + " " + d.realizePerceptUnsure(in.lang, targetWord), true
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
	// reinforce its intrinsic vis:* prototype so multiple angles/lighting
	// exemplars converge instead of overwriting earlier views.
	_ = d.store.LinkRel(c.ID, d.sawFragID, memory.RelGrounds, deliberateName)
	d.reinforceSensoryFeatures(c.ID, "vis:", intrinsicVisualFeatures(d.sawSight.visualFeatureWeights()))
	if w, _, err := d.mintWordNode(label, in.lang, d.chem.Snapshot(), time.Now()); err == nil {
		_ = d.store.LinkRel(w.ID, c.ID, memory.RelNames, deliberateName)
	}
	d.sawRecognized = c
	d.noteFocus(c)
	return d.realizeOstensiveAck(in.lang, "vision", label), true
}

// planAudioDeicticNaming grounds a bare deictic sound label ("this is a chime",
// "bu bir zil") when a freshly heard clip is in focus without a competing image.
func (d *Daemon) planAudioDeicticNaming(frame grammar.Frame, in semanticIntent, raw string) (string, bool) {
	if frame.Force != grammar.ForceStatement || frame.Negate || frame.Comparative {
		return "", false
	}
	if !d.hasIndefPredicate(in.lang, raw) || len(in.tokens) < 3 || !deicticCueWords[in.tokens[0]] {
		return "", false
	}
	label := in.tokens[len(in.tokens)-1]
	if label == "" || clauseBoilerplateWords[label] || audioCueWords[label] || colourAnchors[label] {
		return "", false
	}
	if in.lang == "tr" {
		for _, suf := range []string{"dur", "dür", "dır", "dir", "tur", "tür", "tır", "tir"} {
			if len(label) > len(suf)+2 && strings.HasSuffix(label, suf) {
				label = strings.TrimSuffix(label, suf)
				break
			}
		}
	}
	return d.groundSoundConcept(in.lang, label)
}

// selectRegionByPos picks the segmented VisualRegion best matching a spatial
// position key ("left", "right", "top", "bottom", "center").
func selectRegionByPos(regions []VisualRegion, pos string) (int, bool) {
	if len(regions) == 0 {
		return -1, false
	}
	bestIdx := -1
	bestScore := 0.0
	for i, r := range regions {
		var score float64
		ok := true
		switch pos {
		case "left":
			if len(regions) == 1 && r.CX >= 0.45 {
				ok = false
			}
			score = 1.0 - r.CX
		case "right":
			if len(regions) == 1 && r.CX <= 0.55 {
				ok = false
			}
			score = r.CX
		case "top":
			if len(regions) == 1 && r.CY >= 0.45 {
				ok = false
			}
			score = 1.0 - r.CY
		case "bottom":
			if len(regions) == 1 && r.CY <= 0.55 {
				ok = false
			}
			score = r.CY
		case "center":
			dx, dy := r.CX-0.5, r.CY-0.5
			dist := math.Sqrt(dx*dx + dy*dy)
			if len(regions) == 1 && dist > 0.25 {
				ok = false
			}
			score = 1.0 - dist
		default:
			ok = false
		}
		if ok && (bestIdx < 0 || score > bestScore) {
			bestIdx = i
			bestScore = score
		}
	}
	return bestIdx, bestIdx >= 0
}

// planVisualRegionNaming binds a label to one specific region in a multi-object
// scene ("the one on the left is an apple", "soldaki bir elma", "the red one is
// an apple"), reinforcing only that region's intrinsic vis:* features.
func (d *Daemon) planVisualRegionNaming(frame grammar.Frame, in semanticIntent, raw string) (string, bool) {
	if frame.Force != grammar.ForceStatement || frame.Negate || frame.Comparative {
		return "", false
	}
	if !d.hasIndefPredicate(in.lang, raw) || len(in.tokens) < 3 {
		return "", false
	}
	label := in.tokens[len(in.tokens)-1]
	if label == "" || clauseBoilerplateWords[label] || visualCueWords[label] || colourAnchors[label] {
		return "", false
	}
	if in.lang == "tr" {
		for _, suf := range []string{"dur", "dür", "dır", "dir", "tur", "tür", "tır", "tir"} {
			if len(label) > len(suf)+2 && strings.HasSuffix(label, suf) {
				label = strings.TrimSuffix(label, suf)
				break
			}
		}
	}
	regions := d.sawSight.cv.Regions
	idx := -1
	if in.spatialPos != "" {
		if i, ok := selectRegionByPos(regions, in.spatialPos); ok {
			idx = i
		}
	}
	// Allow colour-targeted region naming ("the red one is an apple", "kırmızı olan bir elma").
	if idx < 0 {
		for _, t := range in.tokens[:len(in.tokens)-1] {
			if cell, ok := d.colourCellForWord(t, in.lang); ok {
				enCol := strings.TrimPrefix(cell.Content, "col:")
				for i, r := range regions {
					if strings.EqualFold(r.Color, enCol) {
						idx = i
						break
					}
				}
				if idx >= 0 {
					break
				}
			}
		}
	}
	if idx < 0 {
		return "", false
	}
	c := d.resolveConceptLang(label, in.lang)
	if c == nil || d.scaffoldingConcept(c.ID) || c.Category == "relation" {
		c = d.mintNounConcept(label, in.lang)
	}
	if c == nil {
		return "", false
	}
	_ = d.store.LinkRel(c.ID, d.sawFragID, memory.RelGrounds, deliberateName)
	d.reinforceSensoryFeatures(c.ID, "vis:", regions[idx].visualFeatureWeights())
	if w, _, err := d.mintWordNode(label, in.lang, d.chem.Snapshot(), time.Now()); err == nil {
		_ = d.store.LinkRel(w.ID, c.ID, memory.RelNames, deliberateName)
	}
	d.sawSight.cv.Regions[idx].Recognized = c
	d.noteFocus(c)
	return d.realizeOstensiveAck(in.lang, "vision", label), true
}

// planVisualPositionalQuery answers "what is on the left?", "what is on the
// right?", "soldaki ne?", "üstte ne var?" from segmented scene regions.
func (d *Daemon) planVisualPositionalQuery(in semanticIntent) (string, bool) {
	if in.spatialPos == "" {
		return "", false
	}
	idx, ok := selectRegionByPos(d.sawSight.cv.Regions, in.spatialPos)
	if !ok {
		return d.realizeRegionNone(in.lang, in.spatialPos), true
	}
	r := d.sawSight.cv.Regions[idx]
	if r.Recognized != nil {
		d.noteFocus(r.Recognized)
	}
	return d.realizeRegionReport(in.lang, in.spatialPos, r), true
}

// planVisualRelativeQuery answers "what is next to the pear?", "what is to the
// left of the pear?", "armudun yanında ne var?" by locating the anchor object
// region and finding the neighbor in the requested direction.
func (d *Daemon) planVisualRelativeQuery(in semanticIntent) (string, bool) {
	regions := d.sawSight.cv.Regions
	if len(regions) < 2 {
		return "", false
	}
	// Find an explicit anchor concept or colour named in the query.
	anchorIdx := -1
	anchorName := ""
	for _, t := range in.tokens {
		if clauseBoilerplateWords[t] || visualCueWords[t] || colourAnchors[t] {
			continue
		}
		if c := d.resolveOpenConcept(t, in.lang); c != nil {
			for i, r := range regions {
				if r.Recognized != nil && (r.Recognized.ID == c.ID || d.isA(r.Recognized.ID, c.ID)) {
					anchorIdx = i
					anchorName = d.conceptName(c.ID, c.Content, in.lang)
					break
				}
			}
			if anchorIdx >= 0 {
				break
			}
		}
		if cell, ok := d.colourCellForWord(t, in.lang); ok {
			enCol := strings.TrimPrefix(cell.Content, "col:")
			for i, r := range regions {
				if strings.EqualFold(r.Color, enCol) {
					anchorIdx = i
					anchorName = t
					break
				}
			}
			if anchorIdx >= 0 {
				break
			}
		}
	}
	if anchorIdx < 0 {
		return "", false
	}
	relKey := in.spatialRel
	if relKey == "" {
		switch in.spatialPos {
		case "left":
			relKey = "left_of"
		case "right":
			relKey = "right_of"
		case "top":
			relKey = "above"
		case "bottom":
			relKey = "below"
		default:
			relKey = "next_to"
		}
	}
	anchor := regions[anchorIdx]
	bestIdx := -1
	bestDist := 1e9
	for i, r := range regions {
		if i == anchorIdx {
			continue
		}
		dx := r.CX - anchor.CX
		dy := r.CY - anchor.CY
		switch relKey {
		case "left_of":
			if dx >= -0.02 {
				continue
			}
		case "right_of":
			if dx <= 0.02 {
				continue
			}
		case "above":
			if dy >= -0.02 {
				continue
			}
		case "below":
			if dy <= 0.02 {
				continue
			}
		}
		dist := dx*dx + dy*dy
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		posFallback := "left"
		if relKey == "right_of" {
			posFallback = "right"
		} else if relKey == "above" {
			posFallback = "top"
		} else if relKey == "below" {
			posFallback = "bottom"
		}
		return d.realizeRegionNone(in.lang, posFallback), true
	}
	target := regions[bestIdx]
	if target.Recognized != nil {
		d.noteFocus(target.Recognized)
	}
	return d.realizeRegionRelative(in.lang, relKey, anchorName, target), true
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

// resolveOpenConcept resolves a single content token or phrase in lang through
// exact naming, plural singularization, Turkish case stems, and genitive stems.
func (d *Daemon) resolveOpenConcept(phrase, lang string) *memory.Fragment {
	lang = normalizeTongue(lang)
	if c := d.resolveCased(phrase, lang); c != nil && c.Category != "relation" && !d.scaffoldingConcept(c.ID) && !d.isParticipant(c.ID) {
		return c
	}
	if lang == "tr" {
		if cands, ok := d.gram.GenitiveGround(lang, phrase); ok {
			for _, cand := range cands {
				if c := d.resolveConceptLang(cand, lang); c != nil && c.Category != "relation" && !d.scaffoldingConcept(c.ID) && !d.isParticipant(c.ID) {
					return c
				}
			}
		}
	}
	return nil
}

// isPronounToken reports whether tok is an anaphoric or demonstrative pronoun
// in lang (excluding the numeral/indefinite "one").
func (d *Daemon) isPronounToken(lang, tok string) bool {
	tok = strings.ToLower(strings.TrimSpace(tok))
	if tok == "" || tok == "one" {
		return false
	}
	return d.gram.WordClass(lang, tok) == "pro" || deicticCueWords[tok]
}

// hasThinkTopic reports whether a "think" utterance names an explicit target
// ("what do you think about X?", "what do you think of it?") rather than
// introspecting GOLEM's inner loop ("what were you thinking?").
func hasThinkTopic(raw string) bool {
	toks, _ := grammar.Tokenize(raw)
	for i, t := range toks {
		if (t == "about" || t == "of" || t == "on") && i+1 < len(toks) {
			return true
		}
		if t == "hakkında" && i > 0 {
			return true
		}
	}
	return false
}

// extractOpenTopicTarget extracts the target span of an opinion or elaboration
// request ("what do you think about X?", "tell me more about that",
// "kurt hakkında ne düşünüyorsun?", "bana kurdu anlat") and reports whether the
// target is an anaphoric pronoun.
func (d *Daemon) extractOpenTopicTarget(lang string, toks []string) (target string, isPro bool) {
	lang = normalizeTongue(lang)
	// Turkish postpositional topic: "<X> hakkında ..."
	for i, t := range toks {
		if t == "hakkında" && i > 0 {
			cand := toks[i-1]
			if d.isPronounToken(lang, cand) {
				return cand, true
			}
			// Walk backwards past any determiner.
			if cand == "bir" && i >= 2 {
				cand = toks[i-2]
			}
			return cand, d.isPronounToken(lang, cand)
		}
	}
	// English prepositional topic: "... about/of/on <X>"
	for i, t := range toks {
		if (t == "about" || t == "of" || t == "on") && i+1 < len(toks) {
			rest := toks[i+1:]
			// Strip leading determiners.
			for len(rest) > 0 && (d.gram.WordClass(lang, rest[0]) == "det" || rest[0] == "a" || rest[0] == "an" || rest[0] == "the") {
				rest = rest[1:]
			}
			if len(rest) == 0 {
				continue
			}
			if len(rest) == 1 && d.isPronounToken(lang, rest[0]) {
				return rest[0], true
			}
			return strings.Join(rest, " "), false
		}
	}
	// Direct imperative / Turkish verb-final describe: "describe it", "onu anlat", "bana kurdu anlat"
	for _, t := range toks {
		if d.isPronounToken(lang, t) {
			return t, true
		}
	}
	for _, t := range toks {
		if clauseBoilerplateWords[t] || opinionCueWords[t] || elaborateCueWords[t] || moreCueWords[t] || d.gram.IsFunctionWord(lang, t) {
			continue
		}
		return t, false
	}
	return "", false
}

// planSemanticConversation handles open-domain conversational paraphrases for
// opinions and elaboration ("what do you think about it?", "what do you think
// about wolves?", "tell me more about that", "what can you tell me about it?",
// "kurt hakkında ne düşünüyorsun?", "onun hakkında daha fazla anlat").
func (d *Daemon) planSemanticConversation(frame grammar.Frame, raw string) (string, bool) {
	in := d.analyzeSemanticIntent(frame, raw)
	// Never steal perceptual questions or bare introspection ("what were you thinking?").
	if in.hasVisual || in.hasAudio || in.hasEvent || in.hasAlike || in.hasDiffer {
		return "", false
	}
	isOpinionQuery := in.hasOpinion && in.hasTopicPrep
	isElaborateQuery := in.hasElaborate && (in.hasTopicPrep || in.hasMore || in.hasDeictic ||
		(len(in.tokens) > 0 && (in.tokens[0] == "describe" || in.tokens[0] == "tell" || in.tokens[0] == "talk")) ||
		(in.lang == "tr" && (in.hasElaborate && (in.hasTopicPrep || in.hasDeictic || len(in.tokens) >= 2 && in.tokens[len(in.tokens)-1] == "anlat"))))
	if !isOpinionQuery && !isElaborateQuery {
		return "", false
	}
	// Bare "what were we talking about" / "tell me more" (no target) already ran
	// through planTopicRecall / planContinue; decline if no topic target exists.
	target, isPro := d.extractOpenTopicTarget(in.lang, in.tokens)
	if target == "" {
		return "", false
	}

	var focus *memory.Fragment
	if isPro {
		focus = d.resolveProRef(in.lang, "", frame.Alt, frame.ProType)
		if focus == nil {
			return d.realizeAs(in.lang, grammar.Frame{
				Force:   grammar.ForceStatement,
				Action:  grammar.Term{Phrase: "know"},
				Negate:  true,
				Patient: grammar.Term{Phrase: "that"},
			}, d.chem.Snapshot()), true
		}
	} else {
		focus = d.resolveOpenConcept(target, in.lang)
		if focus == nil {
			if unk, ok := d.extractGenuineUnknown(in.lang, target); ok {
				return d.withInvite(in.lang, d.realizeAs(in.lang, grammar.Frame{
					Force:   grammar.ForceStatement,
					Action:  grammar.Term{Phrase: "know"},
					Negate:  true,
					Patient: grammar.Term{Phrase: unk},
				}, d.chem.Snapshot())), true
			}
			return "", false
		}
	}

	d.noteFocus(focus)
	// "Tell me more about it/that" on the active topic first checks unvoiced
	// conclusions before falling back to a full concept description.
	if in.hasMore && focus.ID == d.topic {
		if remark, ok := d.volunteerRemark(in.lang); ok {
			return remark, true
		}
	}
	return d.describeConcept(frame, focus), true
}

// extractComparisonConcepts extracts the two concepts being compared in a
// similarity or contrast question ("how are a wolf and a fox alike?",
// "how is it like a fox?", "kurt ile tilki arasındaki fark ne?").
func (d *Daemon) extractComparisonConcepts(in semanticIntent, frame grammar.Frame) (a, b *memory.Fragment, unknownWord string) {
	seen := map[uint64]bool{}
	var found []*memory.Fragment
	var unknowns []string
	for _, t := range in.tokens {
		if clauseBoilerplateWords[t] || alikeCueWords[t] || differCueWords[t] ||
			deicticCueWords[t] || d.gram.IsFunctionWord(in.lang, t) {
			continue
		}
		if c := d.resolveOpenConcept(t, in.lang); c != nil {
			if !seen[c.ID] {
				seen[c.ID] = true
				found = append(found, c)
			}
			continue
		}
		if d.resolveRelationSurface(in.lang, t) == nil {
			unknowns = append(unknowns, t)
		}
	}
	if len(found) >= 2 {
		return found[0], found[1], ""
	}
	if len(found) == 1 && len(unknowns) == 0 && (in.hasDeictic || frame.Pro || d.gram.Profile(in.lang).ProDrop) {
		if ref := d.resolveProRef(in.lang, "", frame.Alt, frame.ProType); ref != nil && ref.ID != found[0].ID {
			return ref, found[0], ""
		}
	}
	if len(found) == 1 && len(unknowns) > 0 {
		return found[0], nil, unknowns[0]
	}
	return nil, nil, ""
}

// sharedCategory returns the narrowest category shared by concepts a and b in
// lang, together with whether both memberships are directly grounded (firm).
func (d *Daemon) sharedCategory(a, b *memory.Fragment, lang string) (cat *memory.Fragment, firm bool) {
	collect := func(id uint64) map[uint64]bool {
		m := map[uint64]bool{}
		for _, cid := range d.categoriesOf(id) {
			m[cid] = true // grounded
		}
		if d.cfg.KindLadderEnabled {
			for cid := range d.kindSupersOf(id) {
				if _, ok := m[cid]; !ok {
					m[cid] = false // derived
				}
			}
		}
		if told, err := d.store.LinksFromRel([]uint64{id}, memory.RelToldIsA); err == nil {
			for _, e := range told {
				if _, ok := m[e.To]; !ok {
					m[e.To] = false // told
				}
				// Include grounded supers of told categories too.
				for _, sup := range d.categoriesOf(e.To) {
					if _, ok := m[sup]; !ok {
						m[sup] = false
					}
				}
			}
		}
		return m
	}
	catsA := collect(a.ID)
	catsB := collect(b.ID)
	var commonIDs []uint64
	commonFirm := map[uint64]bool{}
	for cid, gA := range catsA {
		if cid == a.ID || cid == b.ID || d.isSystemConcept(cid) {
			continue
		}
		if gB, ok := catsB[cid]; ok {
			commonIDs = append(commonIDs, cid)
			commonFirm[cid] = gA && gB
		}
	}
	if len(commonIDs) == 0 {
		return nil, false
	}
	frags, err := d.store.FragmentsByIDs(commonIDs)
	if err != nil || len(frags) == 0 {
		return nil, false
	}
	cands := make([]*memory.Fragment, 0, len(frags))
	for _, f := range frags {
		if d.isCategory(f) && !d.isSystemConcept(f.ID) {
			cands = append(cands, f)
		}
	}
	if len(cands) == 0 {
		return nil, false
	}
	if inTongue := fragmentsInTongue(cands, lang); len(inTongue) > 0 {
		cands = inTongue
	} else if inEN := fragmentsInTongue(cands, "en"); len(inEN) > 0 {
		cands = inEN
	}
	aName := d.conceptName(a.ID, a.Content, lang)
	bName := d.conceptName(b.ID, b.Content, lang)
	var best *memory.Fragment
	bestWidth := 1 << 30
	bestFirm := false
	for _, f := range cands {
		cn := d.conceptName(f.ID, f.Content, lang)
		if cn == "" || strings.EqualFold(cn, aName) || strings.EqualFold(cn, bName) {
			continue
		}
		w := d.categoryWidth(f.ID)
		isFirm := commonFirm[f.ID]
		if best == nil || (isFirm && !bestFirm) || (isFirm == bestFirm && w < bestWidth) {
			best, bestWidth, bestFirm = f, w, isFirm
		}
	}
	return best, bestFirm
}

// intransitiveRelsOf returns the verbal relation concepts for which conceptID
// holds a direct intransitive fact (agent with no patient).
func (d *Daemon) intransitiveRelsOf(conceptID uint64) []*memory.Fragment {
	agentEdges, err := d.store.LinksToRel([]uint64{conceptID}, memory.RelAgent)
	if err != nil || len(agentEdges) == 0 {
		return nil
	}
	momIDs := make([]uint64, 0, len(agentEdges))
	for _, e := range agentEdges {
		momIDs = append(momIDs, e.From)
	}
	patEdges, _ := d.store.LinksFromRel(momIDs, memory.RelPatient)
	hasPat := make(map[uint64]bool, len(patEdges))
	for _, e := range patEdges {
		hasPat[e.From] = true
	}
	var intransMoms []uint64
	for _, mid := range momIDs {
		if !hasPat[mid] {
			intransMoms = append(intransMoms, mid)
		}
	}
	if len(intransMoms) == 0 {
		return nil
	}
	groundEdges, err := d.store.LinksToRel(intransMoms, memory.RelGrounds)
	if err != nil || len(groundEdges) == 0 {
		return nil
	}
	seen := map[uint64]bool{}
	var relIDs []uint64
	for _, e := range groundEdges {
		if !seen[e.From] {
			seen[e.From] = true
			relIDs = append(relIDs, e.From)
		}
	}
	frags, err := d.store.FragmentsByIDs(relIDs)
	if err != nil {
		return nil
	}
	var out []*memory.Fragment
	for _, f := range frags {
		if f.Category == "relation" && d.verbalRelation(f.ID) && !d.hasIntransitiveDenial(conceptID, f.ID, f.Content) {
			out = append(out, f)
		}
	}
	return out
}

// scaleDifference checks whether concepts a and b are transitively ordered on
// any taught gradable scale and returns a declarative comparative sentence.
func (d *Daemon) scaleDifference(a, b *memory.Fragment, lang string) (string, bool) {
	seenScale := map[uint64]bool{}
	for _, pole := range d.allPoles() {
		sign, ok := d.poleSign(pole)
		if !ok || sign != "gt" {
			continue
		}
		scaleID, ok := d.scaleOf(pole)
		if !ok || seenScale[scaleID] {
			continue
		}
		seenScale[scaleID] = true
		sf, err := d.store.FragmentsByIDs([]uint64{scaleID})
		if err != nil || len(sf) != 1 {
			continue
		}
		scale := sf[0]
		aName := d.conceptName(a.ID, a.Content, lang)
		bName := d.conceptName(b.ID, b.Content, lang)
		if d.comparesTransitively(scale, a.ID, b.ID) {
			if line, ok := d.comparativeClause(lang, aName, []string{pole.Content}, []string{bName}, false); ok {
				return line, true
			}
		}
		if d.comparesTransitively(scale, b.ID, a.ID) {
			if line, ok := d.comparativeClause(lang, bName, []string{pole.Content}, []string{aName}, false); ok {
				return line, true
			}
		}
	}
	return "", false
}

// planConceptComparison answers similarity and contrast questions between two
// concepts ("how are a wolf and a fox alike?", "what do a wolf and a fox have
// in common?", "how do a wolf and a fox differ?", "kurt ile tilki nasıl benzer?").
func (d *Daemon) planConceptComparison(frame grammar.Frame, raw string) (string, bool) {
	in := d.analyzeSemanticIntent(frame, raw)
	if !in.isQuestion || (!in.hasAlike && !in.hasDiffer) {
		return "", false
	}
	a, b, unk := d.extractComparisonConcepts(in, frame)
	if unk != "" {
		return d.withInvite(in.lang, d.realizeAs(in.lang, grammar.Frame{
			Force:   grammar.ForceStatement,
			Action:  grammar.Term{Phrase: "know"},
			Negate:  true,
			Patient: grammar.Term{Phrase: unk},
		}, d.chem.Snapshot())), true
	}
	if a == nil || b == nil {
		return "", false
	}
	d.noteFocus(a)
	d.ws.excite(b.ID, exciteSpeech)

	lang := in.lang
	aName := d.conceptName(a.ID, a.Content, lang)
	bName := d.conceptName(b.ID, b.Content, lang)
	coord := d.gram.Coordinator(lang)
	if coord == "" {
		coord = "and"
	}
	bothSubj := d.gram.DefiniteNP(lang, "agent", aName) + " " + coord + " " + d.gram.DefiniteNP(lang, "agent", bName)
	chem := d.chem.Snapshot()

	if in.hasDiffer {
		var parts []string
		// 1. Direct scale ordering ("The wolf is bigger than the fox.").
		if cmpLine, ok := d.scaleDifference(a, b, lang); ok {
			parts = append(parts, cmpLine)
		}
		// 2. Distinct grounded categories ("A wolf is a mammal, while an eagle is a bird.").
		catA := d.groundedKindIn(a.ID, lang)
		catB := d.groundedKindIn(b.ID, lang)
		if catA != nil && catB != nil && catA.ID != catB.ID &&
			!d.standingIsA(catA.ID, catB.ID) && !d.standingIsA(catB.ID, catA.ID) {
			parts = append(parts, d.realizeDifferKind(lang,
				aName, d.conceptName(catA.ID, catA.Content, lang),
				bName, d.conceptName(catB.ID, catB.Content, lang)))
		}
		// 3. Distinct colours.
		colA, okA := d.conceptColour(a, lang)
		colB, okB := d.conceptColour(b, lang)
		if okA && okB && !strings.EqualFold(colA, colB) {
			parts = append(parts, d.realizeDifferColour(lang, aName, colA, bName, colB))
		}
		// 4. Contrasting facts if we still have room (cap at 2 clauses total).
		if len(parts) < 2 {
			factsA := d.gatherFacts(a, "agent", "")
			factsB := d.gatherFacts(b, "agent", "")
			hasB := map[string]bool{}
			for _, f := range factsB {
				hasB[f.rel+"\x00"+f.coGloss] = true
			}
			hasA := map[string]bool{}
			for _, f := range factsA {
				hasA[f.rel+"\x00"+f.coGloss] = true
			}
			for _, f := range factsA {
				if d.factIsComparative(f.rel) || hasB[f.rel+"\x00"+f.coGloss] {
					continue
				}
				if line, ok := d.renderFactsCapped(lang, aName, []focusFact{f}, false, false, 1); ok {
					parts = append(parts, line)
					break
				}
			}
			if len(parts) < 2 {
				for _, f := range factsB {
					if d.factIsComparative(f.rel) || hasA[f.rel+"\x00"+f.coGloss] {
						continue
					}
					if line, ok := d.renderFactsCapped(lang, bName, []focusFact{f}, false, false, 1); ok {
						parts = append(parts, line)
						break
					}
				}
			}
		}
		if len(parts) == 0 {
			return d.realizeComparisonUnknown(lang, aName, bName, true), true
		}
		return strings.Join(parts, " "), true
	}

	// Similarity ("how are a wolf and a fox alike?", "what do they have in common?").
	var parts []string
	anyFirm := false
	if cat, firm := d.sharedCategory(a, b, lang); cat != nil {
		catName := d.conceptName(cat.ID, cat.Content, lang)
		parts = append(parts, d.realizeBothKind(lang, aName, bName, catName, firm))
		if firm {
			anyFirm = true
		}
	}
	colA, okA := d.conceptColour(a, lang)
	colB, okB := d.conceptColour(b, lang)
	if okA && okB && strings.EqualFold(colA, colB) {
		parts = append(parts, d.realizeBothColour(lang, aName, bName, colA))
		anyFirm = true
	}
	// Shared transitive / locative agent facts.
	type factPair struct {
		rel  string
		coID uint64
	}
	factsA := d.gatherFacts(a, "agent", "")
	factsB := d.gatherFacts(b, "agent", "")
	bKey := map[factPair]bool{}
	for _, f := range factsB {
		bKey[factPair{f.rel, f.coID}] = true
	}
	sharedFactCount := 0
	seenShared := map[factPair]bool{}
	for _, f := range factsA {
		if sharedFactCount >= 2 {
			break
		}
		if d.factIsComparative(f.rel) {
			continue
		}
		key := factPair{f.rel, f.coID}
		if !bKey[key] || seenShared[key] {
			continue
		}
		seenShared[key] = true
		coName := d.conceptName(f.coID, f.coGloss, lang)
		if d.factIsLocative(f.rel) {
			var line string
			var ok bool
			if lang == "tr" {
				line, ok = d.locativeClause(lang, bothSubj, f.rel, coName, false, false, chem)
			} else {
				prepWord, pok := d.gram.PrepositionFor(lang, f.rel)
				if !pok {
					prepWord = f.rel
				}
				pred := prepWord + " " + d.gram.DefiniteNP(lang, "patient", coName)
				line = d.realizeAs(lang, grammar.Frame{
					Force:   grammar.ForceStatement,
					Agent:   grammar.Term{Phrase: bothSubj, Plural: true},
					Action:  grammar.Term{Phrase: "be"},
					Patient: grammar.Term{Phrase: pred},
				}, chem)
				ok = line != ""
			}
			if ok {
				parts = append(parts, line)
				sharedFactCount++
				anyFirm = true
			}
			continue
		}
		if line, ok := d.gram.Speak(lang, grammar.Meaning{
			Relation: grammar.Term{Phrase: d.relationName(f.rel, lang)},
			Lang:     lang,
			Roles: map[string]grammar.Term{
				"agent":   {Phrase: bothSubj, Plural: true},
				"patient": {Phrase: coName, Definite: true},
			},
		}); ok && line != "" {
			parts = append(parts, line)
			sharedFactCount++
			anyFirm = true
		}
	}
	// Shared intransitive facts (e.g. both fly).
	if sharedFactCount < 2 {
		relsA := d.intransitiveRelsOf(a.ID)
		relsB := d.intransitiveRelsOf(b.ID)
		hasRelB := map[uint64]bool{}
		for _, r := range relsB {
			hasRelB[r.ID] = true
		}
		for _, r := range relsA {
			if sharedFactCount >= 2 {
				break
			}
			if !hasRelB[r.ID] {
				continue
			}
			if line, ok := d.gram.Speak(lang, grammar.Meaning{
				Relation: grammar.Term{Phrase: d.relationName(r.Content, lang)},
				Lang:     lang,
				Roles: map[string]grammar.Term{
					"agent": {Phrase: bothSubj, Plural: true},
				},
			}); ok && line != "" {
				parts = append(parts, line)
				sharedFactCount++
				anyFirm = true
			}
		}
	}
	if len(parts) == 0 {
		return d.realizeComparisonUnknown(lang, aName, bName, false), true
	}
	if !in.isWh {
		// Polar similarity question ("are a wolf and a fox alike?"): prefix with
		// Yes or Probably unless the leading sentence already carries a hedge.
		prob := strings.ToLower(d.gram.Word(lang, "probably"))
		if prob == "" || !strings.HasPrefix(strings.ToLower(parts[0]), prob) {
			parts[0] = d.realizePolarPrefix(lang, parts[0], anyFirm, !anyFirm, false)
		}
	}
	return strings.Join(parts, " "), true
}

// looksLikeQuestionClause reports whether a split half of a coordinated
// question stands as an independent question clause (preventing splits inside
// coordinated noun phrases like "a wolf and a fox" or temporal qualifiers like
// "follows X and precedes Y").
func (d *Daemon) looksLikeQuestionClause(lang string, toks []string) bool {
	if len(toks) < 2 {
		return false
	}
	lang = normalizeTongue(lang)
	if lang == "tr" {
		for _, t := range toks {
			if d.gram.IsPolarParticle(lang, t) || d.gram.WordClass(lang, t) == "wh" {
				return true
			}
		}
		return false
	}
	lead := toks[0]
	cls := d.gram.WordClass(lang, lead)
	if cls == "wh" || cls == "cop" {
		return true
	}
	switch lead {
	case "do", "does", "did", "can", "could", "will", "would", "have", "has":
		return true
	}
	return false
}

// planCompoundQuestion splits coordinated independent questions ("is a wolf a
// mammal and does it hunt deer?", "what is a wolf and where does it live?",
// "kurt bir memeli mi ve geyik avlar mı?"), updating the active topic between
// halves so anaphoric pronouns in the second clause bind to the first clause's
// subject.
func (d *Daemon) planCompoundQuestion(frame grammar.Frame, raw string) (string, bool) {
	if d.inCompoundQ {
		return "", false
	}
	if frame.Force != grammar.ForceQuestion && !strings.Contains(raw, "?") {
		return "", false
	}
	if strings.ContainsAny(raw, "0123456789") {
		return "", false
	}
	in := d.analyzeSemanticIntent(frame, raw)
	if in.hasAlike || in.hasDiffer {
		return "", false
	}
	lang := normalizeTongue(frame.Lang)
	coord := d.gram.Coordinator(lang)
	if coord == "" {
		coord = "and"
	}
	toks, _ := grammar.Tokenize(raw)
	if len(toks) < 5 {
		return "", false
	}
	split := -1
	for i := 2; i <= len(toks)-2; i++ {
		if toks[i] != coord {
			continue
		}
		if d.looksLikeQuestionClause(lang, toks[:i]) && d.looksLikeQuestionClause(lang, toks[i+1:]) {
			split = i
			break
		}
	}
	if split < 0 {
		return "", false
	}
	leftRaw := strings.Join(toks[:split], " ") + "?"
	rightRaw := strings.Join(toks[split+1:], " ") + "?"

	d.inCompoundQ = true
	defer func() { d.inCompoundQ = false }()

	lf := d.gram.ParseHint(leftRaw, lang, d.resolveIn(lang))
	if lf.Lang == "" {
		lf.Lang = lang
	}
	ans1, _ := d.plan(lf, leftRaw, 0)
	// Commit the first clause's focus to d.topic so pronouns in the second
	// clause ("does it hunt deer?", "where does it live?") resolve cleanly.
	d.trackTopic()
	savedTopic := d.topic

	rf := d.gram.ParseHint(rightRaw, lang, d.resolveIn(lang))
	if rf.Lang == "" {
		rf.Lang = lang
	}
	ans2, _ := d.plan(rf, rightRaw, 0)
	if d.turnFocus == 0 && savedTopic != 0 {
		d.turnFocus = savedTopic
	}

	var parts []string
	if strings.TrimSpace(ans1) != "" {
		parts = append(parts, strings.TrimSpace(ans1))
	}
	if strings.TrimSpace(ans2) != "" {
		parts = append(parts, strings.TrimSpace(ans2))
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " "), true
}
