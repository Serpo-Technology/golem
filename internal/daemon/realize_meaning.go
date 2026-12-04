package daemon

import (
	"strconv"
	"strings"

	"golem/internal/grammar"
	"golem/internal/memory"
)

// Unified compositional surface realization over structured perceptual and
// discourse meanings. Handlers emit structured meanings (what was perceived,
// what it resembles, what moved, what attribute was measured, or what was
// named) and this layer turns them into sentences in the active tongue via
// GOLEM's memory-resident grammar rather than ad-hoc Go string concatenation.

func normalizeTongue(lang string) string {
	lang = strings.ToLower(strings.TrimSpace(lang))
	if lang == "" {
		return "en"
	}
	return lang
}

var trInnateColors = map[string]string{
	"red": "kırmızı", "orange": "turuncu", "yellow": "sarı", "green": "yeşil",
	"blue": "mavi", "purple": "mor", "pink": "pembe", "brown": "kahverengi",
	"black": "siyah", "gray": "gri", "white": "beyaz",
}

// colorWordIn returns the colour word for s in lang, preferring a learned word
// in lang and mapping innate English palette names into lang when no learned
// word exists in that tongue yet.
func (d *Daemon) colorWordIn(s sighting, lang string) string {
	lang = normalizeTongue(lang)
	if lang != "tr" {
		return d.colorFor(s, lang)
	}
	enCol := colorWord(s.color)
	if learned := d.learnedColorFor(s.cell, "tr"); learned != "" {
		if _, isENInnate := trInnateColors[strings.ToLower(learned)]; !isENInnate {
			return learned
		}
	}
	if mapped := trInnateColors[enCol]; mapped != "" {
		return mapped
	}
	return enCol
}

// renderVisualCaptionIn renders a sighting's measured attributes in lang using
// learned colour words and tongue-appropriate attribute terms.
func (d *Daemon) renderVisualCaptionIn(s sighting, lang string) string {
	lang = normalizeTongue(lang)
	if lang != "tr" {
		return d.render(s, lang)
	}
	trShape := map[string]string{
		"round": "yuvarlak", "square": "kare", "tall": "uzun", "long": "uzun",
		"wide": "geniş", "triangular": "üçgen", "irregular": "düzensiz",
	}
	trTex := map[string]string{
		"striped": "çizgili", "spotted": "benekli", "patterned": "desenli",
	}
	adjs := make([]string, 0, 4)
	if sh := trShape[s.shape]; sh != "" {
		adjs = append(adjs, sh)
	}
	if col := d.colorWordIn(s, "tr"); col != "" {
		adjs = append(adjs, col)
	}
	if tx := trTex[s.texture]; tx != "" {
		adjs = append(adjs, tx)
	}
	if len(adjs) == 0 {
		return "bir biçim"
	}
	return strings.Join(adjs, " ") + " bir biçim"
}

// renderHearingIn renders acoustic descriptors in lang.
func renderHearingIn(desc AcousticDescriptors, lang string) string {
	lang = normalizeTongue(lang)
	if lang != "tr" {
		return renderHearing(desc)
	}
	if desc.LoudnessBand == "silent" {
		return "sessiz bir ses"
	}
	trLoud := map[string]string{"quiet": "alçak", "moderate": "orta", "loud": "yüksek"}
	trPitch := map[string]string{"low": "kalın", "mid": "orta tonlu", "high": "tiz"}
	trTimbre := map[string]string{"dark": "koyu", "warm": "sıcak", "bright": "parlak"}
	trQual := map[string]string{"tonal": "tonal", "noisy": "gürültülü"}
	adjs := make([]string, 0, 4)
	if v := trLoud[desc.LoudnessBand]; v != "" {
		adjs = append(adjs, v)
	}
	if v := trPitch[desc.PitchBand]; v != "" {
		adjs = append(adjs, v)
	}
	if v := trTimbre[desc.TimbreBand]; v != "" {
		adjs = append(adjs, v)
	}
	if v := trQual[desc.QualityBand]; v != "" {
		adjs = append(adjs, v)
	}
	head := "ses"
	if desc.EnvelopeBand == "percussive" {
		head = "darbe sesi"
	} else if desc.QualityBand == "tonal" && desc.EnvelopeBand == "steady" {
		head = "ton"
	}
	if len(adjs) == 0 {
		return "bir " + head
	}
	return strings.Join(adjs, " ") + " bir " + head
}

// realizeIndefForProfile formats a concept name as an indefinite NP when the
// language's typology profile uses articles, leaving article-less tongues bare.
func (d *Daemon) realizeIndefForProfile(lang, name string) string {
	pr := d.gram.Profile(lang)
	if pr.Article == "none" {
		return name
	}
	low := strings.ToLower(strings.TrimSpace(name))
	if strings.HasPrefix(low, "a ") || strings.HasPrefix(low, "an ") || strings.HasPrefix(low, "the ") {
		return name
	}
	return d.gram.IndefiniteIn(lang, name)
}

// isSelfCaptionMatch reports whether a recognized concept label merely
// echoes the raw sensory caption that produced it.
func isSelfCaptionMatch(np, recName, caption, captionEN string) bool {
	norm := func(s string) string {
		s = stripLeadingArticle(strings.ToLower(strings.Trim(strings.TrimSpace(s), " .!?\"'")))
		return strings.TrimSpace(strings.TrimPrefix(s, "bir "))
	}
	cNorm := norm(caption)
	ceNorm := norm(captionEN)
	for _, cand := range []string{np, recName} {
		n := norm(cand)
		if n != "" && (n == cNorm || n == ceNorm) {
			return true
		}
	}
	return false
}

// realizeVisualPercept composes a spoken visual report from structured sight
// meaning (measured caption, recognized concept, motion events) in lang via
// memory-resident constructions (`see_report`, `looks_like`, `motion_report`).
func (d *Daemon) realizeVisualPercept(lang string, sight sighting, captionEN string, recognized *memory.Fragment, motion []string) string {
	lang = normalizeTongue(lang)
	caption := captionEN
	if lang == "tr" {
		caption = d.renderVisualCaptionIn(sight, "tr")
	}
	var clauses []string
	if line, ok := d.constructVary(lang, "see_report", map[string]string{"caption": caption}); ok {
		clauses = append(clauses, line)
	} else {
		clauses = append(clauses, "I see "+caption+".")
	}
	if recognized != nil {
		recName := d.conceptName(recognized.ID, recognized.Content, lang)
		if recName == "" {
			recName = recognized.Content
		}
		np := d.realizeIndefForProfile(lang, recName)
		if !isSelfCaptionMatch(np, recName, caption, captionEN) {
			if line, ok := d.constructVary(lang, "looks_like", map[string]string{"name": np}); ok {
				clauses = append(clauses, line)
			} else {
				clauses = append(clauses, "It looks like "+np+".")
			}
		}
	}
	if len(motion) > 0 {
		trMotion := map[string]string{
			"moved_right": "sağa hareket etti",
			"moved_left":  "sola hareket etti",
			"moved_up":    "yukarı hareket etti",
			"moved_down":  "aşağı hareket etti",
			"approaching": "yaklaşıyor",
			"receding":    "uzaklaşıyor",
			"appeared":    "göründü",
			"disappeared": "kayboldu",
		}
		human := make([]string, 0, len(motion))
		for _, ev := range motion {
			if lang == "tr" {
				if m := trMotion[ev]; m != "" {
					human = append(human, m)
					continue
				}
			}
			human = append(human, strings.ReplaceAll(ev, "_", " "))
		}
		joined := strings.Join(human, ", ")
		if line, ok := d.constructVary(lang, "motion_report", map[string]string{"events": joined}); ok {
			clauses = append(clauses, line)
		} else {
			clauses = append(clauses, "Motion: "+joined+".")
		}
	}
	return strings.Join(clauses, " ")
}

// realizeAuditoryPercept composes a spoken hearing report from structured
// acoustic meaning in lang via memory-resident constructions (`hear_report`,
// `sounds_like`).
func (d *Daemon) realizeAuditoryPercept(lang string, desc AcousticDescriptors, captionEN string, recognized *memory.Fragment) string {
	lang = normalizeTongue(lang)
	caption := captionEN
	if lang == "tr" {
		caption = renderHearingIn(desc, "tr")
	}
	var clauses []string
	if line, ok := d.constructVary(lang, "hear_report", map[string]string{"caption": caption}); ok {
		clauses = append(clauses, line)
	} else {
		clauses = append(clauses, "I hear "+caption+".")
	}
	if recognized != nil {
		recName := d.conceptName(recognized.ID, recognized.Content, lang)
		if recName == "" {
			recName = recognized.Content
		}
		np := d.realizeIndefForProfile(lang, recName)
		if !isSelfCaptionMatch(np, recName, caption, captionEN) {
			if line, ok := d.constructVary(lang, "sounds_like", map[string]string{"name": np}); ok {
				clauses = append(clauses, line)
			} else {
				clauses = append(clauses, "It sounds like "+np+".")
			}
		}
	}
	return strings.Join(clauses, " ")
}

// realizePerceptAttribute composes a single attribute statement ("It is orange.",
// "Bu turuncu.") using memory constructions first, then the declarative realizer.
func (d *Daemon) realizePerceptAttribute(lang, value string) string {
	lang = normalizeTongue(lang)
	if line, ok := d.constructVary(lang, "percept_attr", map[string]string{"value": value}); ok {
		return line
	}
	line := d.realizeAs(lang, grammar.Frame{
		Force:   grammar.ForceStatement,
		Agent:   grammar.Term{Phrase: "it"},
		Action:  grammar.Term{Phrase: "be"},
		Patient: grammar.Term{Phrase: value},
	}, d.chem.Snapshot())
	if line != "" {
		return line
	}
	return "It is " + value + "."
}

// realizePerceptPolarColour realizes a measured colour yes/no reply via memory
// constructions (`percept_polar_yes` / `percept_polar_no`).
func (d *Daemon) realizePerceptPolarColour(lang, measured string, match bool) string {
	lang = normalizeTongue(lang)
	intent := "percept_polar_no"
	if match {
		intent = "percept_polar_yes"
	}
	if line, ok := d.constructVary(lang, intent, map[string]string{"value": measured}); ok {
		return line
	}
	return d.realizePolarPrefix(lang, d.realizePerceptAttribute(lang, measured), match, false, !match)
}

// realizePerceptPolarLooks realizes a hedged recognition affirmation
// ("Probably, it looks like a pear.") via `percept_polar_looks`.
func (d *Daemon) realizePerceptPolarLooks(lang, recName string) string {
	lang = normalizeTongue(lang)
	np := d.realizeIndefForProfile(lang, recName)
	if line, ok := d.constructVary(lang, "percept_polar_looks", map[string]string{"name": np}); ok {
		return line
	}
	return d.realizePolarPrefix(lang, "it looks like "+np+".", false, true, false)
}

// realizePerceptUnsure realizes calibrated uncertainty over a fresh percept
// via `percept_unsure`.
func (d *Daemon) realizePerceptUnsure(lang, targetWord string) string {
	lang = normalizeTongue(lang)
	np := d.gram.IndefiniteIn(lang, targetWord)
	if line, ok := d.constructVary(lang, "percept_unsure", map[string]string{"target": np}); ok {
		return line
	}
	return "I am not sure whether it is " + np + "."
}

// realizeOstensiveAck acknowledges an ostensive visual or auditory naming via
// memory constructions (`ostensive_ack_vision` / `ostensive_ack_hearing`).
func (d *Daemon) realizeOstensiveAck(lang, modality, label string) string {
	lang = normalizeTongue(lang)
	np := d.gram.IndefiniteIn(lang, label)
	intent := "ostensive_ack_vision"
	if modality == "hearing" {
		intent = "ostensive_ack_hearing"
	}
	if line, ok := d.constructVary(lang, intent, map[string]string{"target": np}); ok {
		return line
	}
	if modality == "hearing" {
		return "I hear, that sound is " + np + "."
	}
	return "I see, this is " + np + "."
}

// realizePolarPrefix prefixes a clause with the tongue's calibrated epistemic
// stance ("Yes", "Probably", or "No") through memory constructions (`polar_clause`
// / `polar_bare`).
func (d *Daemon) realizePolarPrefix(lang, clause string, firm, hedged, deny bool) string {
	return d.realizePolarPrefixWithCase(lang, clause, firm, hedged, deny, false)
}

func (d *Daemon) realizePolarPrefixKeepCase(lang, clause string, firm, hedged, deny bool) string {
	return d.realizePolarPrefixWithCase(lang, clause, firm, hedged, deny, true)
}

func (d *Daemon) realizePolarPrefixWithCase(lang, clause string, firm, hedged, deny, preserveCase bool) string {
	lang = normalizeTongue(lang)
	leadKey := "yes"
	if hedged {
		leadKey = "probably"
	} else if deny {
		leadKey = "no"
	}
	lead := d.gram.Word(lang, leadKey)
	if lead == "" {
		lead = leadKey
	}
	clause = strings.TrimSpace(clause)
	if clause == "" {
		if line, ok := d.construct(lang, "polar_bare", map[string]string{"lead": lead}); ok {
			return line
		}
		return upperFirst(lead) + "."
	}
	body := clause
	if !preserveCase {
		body = lowerFirst(clause)
	}
	if line, ok := d.construct(lang, "polar_clause", map[string]string{"lead": lead, "clause": body}); ok {
		return line
	}
	return upperFirst(lead) + ", " + body
}

// isProperEntity reports whether c is a named individual (not itself a category)
// belonging to one of the language's memory-resident proper-entity categories
// (such as city, river, mountain, sea, country, person). Proper entities omit
// indefinite articles and keep initial capitalization in copular answers.
func (d *Daemon) isProperEntity(c *memory.Fragment, lang string) bool {
	if c == nil || d.isCategory(c) {
		return false
	}
	lang = normalizeTongue(lang)
	raw := d.gram.Word(lang, "proper_cats")
	if raw == "" && lang != "en" {
		raw = d.gram.Word("en", "proper_cats")
	}
	if raw == "" {
		return false
	}
	for _, catName := range strings.Split(raw, ",") {
		catName = strings.TrimSpace(catName)
		if catName == "" {
			continue
		}
		catC, err := d.store.ConceptByTemplate("abs:en:" + catName)
		if err != nil || catC == nil {
			catC = d.resolveConceptLang(catName, lang)
		}
		if catC == nil || catC.ID == c.ID {
			continue
		}
		if d.standingIsA(c.ID, catC.ID) || d.toldIsA(c.ID, catC.ID) {
			return true
		}
	}
	return false
}

// subjectNPForIsA formats a subject concept for a copular statement: proper
// entities appear capitalized without an indefinite article ("Everest"), while
// common nouns take the language's indefinite marker ("a dog", "an apple").
func (d *Daemon) subjectNPForIsA(c *memory.Fragment, lang string) (string, bool) {
	raw := d.conceptName(c.ID, c.Content, lang)
	if d.isProperEntity(c, lang) {
		return upperFirst(raw), true
	}
	return d.gram.IndefiniteIn(lang, raw), false
}

// realizeBothKind realizes a shared category between two concepts via memory
// constructions (`compare_both_kind`), preserving calibrated honesty.
func (d *Daemon) realizeBothKind(lang, aName, bName, catName string, firm bool) string {
	lang = normalizeTongue(lang)
	pr := d.gram.Profile(lang)
	aSlot, bSlot, kindSlot := aName, bName, d.gram.IndefiniteIn(lang, catName)
	if pr.Article != "none" {
		aSlot = d.gram.IndefiniteIn(lang, aName)
		bSlot = d.gram.IndefiniteIn(lang, bName)
		kindSlot = catName
		if pl, ok := d.gram.InflectMemory(lang, "plural", catName); ok && pl != "" {
			kindSlot = pl
		}
	}
	line, ok := d.constructVary(lang, "compare_both_kind", map[string]string{
		"a": aSlot, "b": bSlot, "kind": kindSlot,
	})
	if !ok {
		line = "Both " + aSlot + " and " + bSlot + " are " + kindSlot + "."
	}
	if !firm {
		return d.realizePolarPrefix(lang, line, false, true, false)
	}
	return line
}

// realizeBothColour realizes a shared colour between two concepts via
// `compare_both_colour`.
func (d *Daemon) realizeBothColour(lang, aName, bName, colour string) string {
	lang = normalizeTongue(lang)
	if line, ok := d.constructVary(lang, "compare_both_colour", map[string]string{"colour": colour}); ok {
		return line
	}
	return "Both are " + colour + "."
}

// realizeDifferKind realizes two concepts belonging to distinct categories via
// `compare_differ_kind`.
func (d *Daemon) realizeDifferKind(lang, aName, aCat, bName, bCat string) string {
	lang = normalizeTongue(lang)
	aSlot := d.realizeIndefForProfile(lang, aName)
	bSlot := d.realizeIndefForProfile(lang, bName)
	aKind := d.gram.IndefiniteIn(lang, aCat)
	bKind := d.gram.IndefiniteIn(lang, bCat)
	if line, ok := d.constructVary(lang, "compare_differ_kind", map[string]string{
		"a": aSlot, "a_kind": aKind, "b": bSlot, "b_kind": bKind,
	}); ok {
		return line
	}
	return upperFirst(aSlot) + " is " + aKind + ", while " + bSlot + " is " + bKind + "."
}

// realizeDifferColour realizes two concepts carrying distinct colours via
// `compare_differ_colour`.
func (d *Daemon) realizeDifferColour(lang, aName, aCol, bName, bCol string) string {
	lang = normalizeTongue(lang)
	aSlot := d.gram.DefiniteNP(lang, "agent", aName)
	bSlot := d.gram.DefiniteNP(lang, "agent", bName)
	if line, ok := d.constructVary(lang, "compare_differ_colour", map[string]string{
		"a": aSlot, "a_col": aCol, "b": bSlot, "b_col": bCol,
	}); ok {
		return line
	}
	return upperFirst(aSlot) + " is " + aCol + ", while " + bSlot + " is " + bCol + "."
}

// realizeComparisonUnknown honestly admits ignorance when no graph evidence
// connects or distinguishes two concepts, via `compare_alike_unknown` /
// `compare_differ_unknown`.
func (d *Daemon) realizeComparisonUnknown(lang, aName, bName string, differ bool) string {
	lang = normalizeTongue(lang)
	aSlot := d.realizeIndefForProfile(lang, aName)
	bSlot := d.realizeIndefForProfile(lang, bName)
	intent := "compare_alike_unknown"
	if differ {
		intent = "compare_differ_unknown"
	}
	if line, ok := d.constructVary(lang, intent, map[string]string{"a": aSlot, "b": bSlot}); ok {
		return line
	}
	if differ {
		return "I do not know how " + aSlot + " and " + bSlot + " differ yet."
	}
	return "I do not know how " + aSlot + " and " + bSlot + " are alike yet."
}

// realizeDoubtClaim voices a low-trust claim contradiction through memory
// constructions (`doubt_claim`).
func (d *Daemon) realizeDoubtClaim(lang string) string {
	lang = normalizeTongue(lang)
	if line, ok := d.constructVary(lang, "doubt_claim", nil); ok {
		return line
	}
	return "I have heard otherwise, so I doubt that."
}

// realizeNothingMore voices an exhausted continuation prompt via memory
// constructions (`nothing_more`) or tongue surface fallback.
func (d *Daemon) realizeNothingMore(lang string) string {
	lang = normalizeTongue(lang)
	if line, ok := d.constructVary(lang, "nothing_more", nil); ok {
		return line
	}
	if msg := d.gram.Word(lang, "nothing_more"); msg != "" {
		return msg
	}
	return "I have nothing more to add about it."
}

// realizeRecallHit voices a recalled moment and optional count of companion
// moments through memory constructions (`recall_hit`, `recall_more`).
func (d *Daemon) realizeRecallHit(lang, moment string, extra int) string {
	lang = normalizeTongue(lang)
	say, ok := d.constructVary(lang, "recall_hit", map[string]string{"moment": moment})
	if !ok {
		say = "I remember: " + moment + "."
	}
	if extra > 0 {
		more, ok := d.constructVary(lang, "recall_more", map[string]string{"count": strconv.Itoa(extra)})
		if !ok {
			more = "It keeps company with " + strconv.Itoa(extra) + " more moment(s)."
		}
		say += " " + more
	}
	return say
}

// realizeColourIsKind voices that a bare colour word names a colour via
// memory constructions (`colour_is_kind`).
func (d *Daemon) realizeColourIsKind(lang, col string) string {
	lang = normalizeTongue(lang)
	if line, ok := d.constructVary(lang, "colour_is_kind", map[string]string{"colour": col}); ok {
		return line
	}
	return upperFirst(col) + " is a colour."
}

// renderRegionCaptionIn describes one segmented VisualRegion's measured
// shape, colour, and texture in lang.
func (d *Daemon) renderRegionCaptionIn(r VisualRegion, lang string) string {
	lang = normalizeTongue(lang)
	if lang == "tr" {
		trShape := map[string]string{
			"round": "yuvarlak", "square": "kare", "tall": "uzun", "long": "uzun",
			"wide": "geniş", "triangular": "üçgen", "irregular": "düzensiz",
		}
		trTex := map[string]string{
			"striped": "çizgili", "spotted": "benekli", "patterned": "desenli",
		}
		adjs := make([]string, 0, 3)
		if sh := trShape[r.Shape]; sh != "" {
			adjs = append(adjs, sh)
		}
		if col := trInnateColors[r.Color]; col != "" {
			adjs = append(adjs, col)
		} else if r.Color != "" {
			adjs = append(adjs, r.Color)
		}
		if tx := trTex[r.Texture]; tx != "" {
			adjs = append(adjs, tx)
		}
		if len(adjs) == 0 {
			return "bir biçim"
		}
		return strings.Join(adjs, " ") + " bir biçim"
	}
	adjs := make([]string, 0, 3)
	if r.Shape != "" {
		adjs = append(adjs, r.Shape)
	}
	if r.Color != "" {
		adjs = append(adjs, r.Color)
	}
	if r.Texture != "" {
		adjs = append(adjs, r.Texture)
	}
	if len(adjs) == 0 {
		return "a shape"
	}
	return d.gram.IndefiniteIn(lang, strings.Join(adjs, " ")+" shape")
}

func spatialPosSurface(lang, posKey string) string {
	lang = normalizeTongue(lang)
	if lang == "tr" {
		switch posKey {
		case "left":
			return "solda"
		case "right":
			return "sağda"
		case "top":
			return "üstte"
		case "bottom":
			return "altta"
		case "center":
			return "ortada"
		}
	}
	switch posKey {
	case "left":
		return "on the left"
	case "right":
		return "on the right"
	case "top":
		return "at the top"
	case "bottom":
		return "at the bottom"
	case "center":
		return "in the middle"
	}
	return posKey
}

func spatialRelSurface(lang, relKey string) string {
	lang = normalizeTongue(lang)
	if lang == "tr" {
		switch relKey {
		case "left_of":
			return "solunda"
		case "right_of":
			return "sağında"
		case "above":
			return "üstünde"
		case "below":
			return "altında"
		default:
			return "yanında"
		}
	}
	switch relKey {
	case "left_of":
		return "to the left of"
	case "right_of":
		return "to the right of"
	case "above":
		return "above"
	case "below":
		return "below"
	default:
		return "next to"
	}
}

// realizeObjectCount voices how many segmented visual objects are visible.
func (d *Daemon) realizeObjectCount(lang string, n int) string {
	lang = normalizeTongue(lang)
	if n == 1 {
		if line, ok := d.constructVary(lang, "see_object_count_one", nil); ok {
			return line
		}
		return "I see 1 object."
	}
	if line, ok := d.constructVary(lang, "see_object_count", map[string]string{"count": strconv.Itoa(n)}); ok {
		return line
	}
	return "I see " + strconv.Itoa(n) + " objects."
}

// realizeRegionReport voices what is seen in a positional region plus its
// recognized object name if one matched.
func (d *Daemon) realizeRegionReport(lang, posKey string, r VisualRegion) string {
	lang = normalizeTongue(lang)
	pos := spatialPosSurface(lang, posKey)
	desc := d.renderRegionCaptionIn(r, lang)
	line, ok := d.constructVary(lang, "see_region_pos", map[string]string{"pos": pos, "desc": desc})
	if !ok {
		line = upperFirst(pos) + ", I see " + desc + "."
	}
	if r.Recognized != nil {
		recName := d.conceptName(r.Recognized.ID, r.Recognized.Content, lang)
		if recName == "" {
			recName = r.Recognized.Content
		}
		np := d.realizeIndefForProfile(lang, recName)
		if looks, ok := d.constructVary(lang, "looks_like", map[string]string{"name": np}); ok {
			line += " " + looks
		} else {
			line += " It looks like " + np + "."
		}
	}
	return line
}

// realizeRegionRelative voices what is seen next to or relative to an anchor
// object in the current scene.
func (d *Daemon) realizeRegionRelative(lang, relKey, anchorName string, r VisualRegion) string {
	lang = normalizeTongue(lang)
	rel := spatialRelSurface(lang, relKey)
	anchor := d.gram.DefiniteNP(lang, "agent", anchorName)
	if lang == "tr" {
		anchor = d.gram.Genitive(lang, anchorName)
	}
	desc := d.renderRegionCaptionIn(r, lang)
	line, ok := d.constructVary(lang, "see_region_rel", map[string]string{
		"rel": rel, "anchor": anchor, "desc": desc,
	})
	if !ok {
		line = upperFirst(rel) + " " + anchor + ", I see " + desc + "."
	}
	if r.Recognized != nil {
		recName := d.conceptName(r.Recognized.ID, r.Recognized.Content, lang)
		if recName == "" {
			recName = r.Recognized.Content
		}
		np := d.realizeIndefForProfile(lang, recName)
		if looks, ok := d.constructVary(lang, "looks_like", map[string]string{"name": np}); ok {
			line += " " + looks
		} else {
			line += " It looks like " + np + "."
		}
	}
	return line
}

// realizeRegionNone reports honestly when nothing occupies the asked region.
func (d *Daemon) realizeRegionNone(lang, posKey string) string {
	lang = normalizeTongue(lang)
	pos := spatialPosSurface(lang, posKey)
	if line, ok := d.constructVary(lang, "see_region_none", map[string]string{"pos": pos}); ok {
		return line
	}
	return "I do not see anything " + pos + "."
}

func trimSentencePunct(s string) string {
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(s), ".!?"))
}

// realizeWhyReason voices a single causal explanation through the memory-resident
// why_reason construction with calibrated fallback.
func (d *Daemon) realizeWhyReason(lang, reason string) string {
	lang = normalizeTongue(lang)
	clean := trimSentencePunct(reason)
	if clean == "" {
		return ""
	}
	if line, ok := d.construct(lang, "why_reason", map[string]string{"reason": lowerFirst(clean)}); ok {
		return line
	}
	because := d.gram.Word(lang, "because")
	if because == "" {
		return upperFirst(clean) + "."
	}
	return upperFirst(because) + " " + lowerFirst(clean) + "."
}

// realizeWhyChain voices a 1..N hop causal chain through memory-resident
// why_reason / why_chain constructions.
func (d *Daemon) realizeWhyChain(lang string, reasons []string) string {
	lang = normalizeTongue(lang)
	cleaned := make([]string, 0, len(reasons))
	for _, r := range reasons {
		if c := trimSentencePunct(r); c != "" {
			cleaned = append(cleaned, lowerFirst(c))
		}
	}
	if len(cleaned) == 0 {
		return ""
	}
	if len(cleaned) == 1 {
		return d.realizeWhyReason(lang, cleaned[0])
	}
	because := d.gram.Word(lang, "because")
	if because == "" {
		because = "because"
	}
	second := strings.Join(cleaned[1:], ", "+because+" ")
	if line, ok := d.construct(lang, "why_chain", map[string]string{
		"first": cleaned[0], "second": second,
	}); ok {
		return line
	}
	return d.realizeWhyReason(lang, cleaned[0]+", "+because+" "+second)
}

// realizeWhatIf voices a conditional or hypothetical consequence through
// memory-resident what_if_then / what_if_unless constructions.
func (d *Daemon) realizeWhatIf(lang, cond, outcome string, unless bool) string {
	lang = normalizeTongue(lang)
	c := lowerFirst(trimSentencePunct(cond))
	o := lowerFirst(trimSentencePunct(outcome))
	if c == "" || o == "" {
		return ""
	}
	intent := "what_if_then"
	if unless {
		intent = "what_if_unless"
	}
	if line, ok := d.construct(lang, intent, map[string]string{"cond": c, "outcome": o}); ok {
		return line
	}
	if unless {
		return "Unless " + c + ", " + o + "."
	}
	return "If " + c + ", then " + o + "."
}

// realizeWhatIfUnknown admits ignorance cleanly when no stored rule or verbal
// consequence covers a hypothetical condition.
func (d *Daemon) realizeWhatIfUnknown(lang, cond string) string {
	lang = normalizeTongue(lang)
	c := lowerFirst(trimSentencePunct(cond))
	if line, ok := d.construct(lang, "what_if_unknown", map[string]string{"cond": c}); ok {
		return line
	}
	return "I do not know what happens if " + c + " yet."
}

// realizeReasonedElaboration voices a single deduced elaboration clause via
// reasoned_elab.
func (d *Daemon) realizeReasonedElaboration(lang, clause string) (string, bool) {
	lang = normalizeTongue(lang)
	if line, ok := d.construct(lang, "reasoned_elab", map[string]string{"clause": lowerFirst(clause)}); ok {
		return line, true
	}
	if lang == "en" {
		return "I have reasoned that " + lowerFirst(clause), true
	}
	return "", false
}

// realizeWorkedOut voices a summary of derived facts via worked_out.
func (d *Daemon) realizeWorkedOut(lang, clauses string) (string, bool) {
	lang = normalizeTongue(lang)
	if line, ok := d.construct(lang, "worked_out", map[string]string{"clauses": clauses}); ok {
		return line, true
	}
	if lang == "en" {
		return "I have worked out that " + clauses, true
	}
	return "", false
}
