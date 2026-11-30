package daemon

import (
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

// realizeVisualPercept composes a spoken visual report from structured sight
// meaning (measured caption, recognized concept, motion events) in lang.
func (d *Daemon) realizeVisualPercept(lang string, sight sighting, captionEN string, recognized *memory.Fragment, motion []string) string {
	lang = normalizeTongue(lang)
	caption := captionEN
	if lang == "tr" {
		caption = d.renderVisualCaptionIn(sight, "tr")
	}
	var clauses []string
	if lang == "tr" {
		clauses = append(clauses, upperFirst(caption)+" görüyorum.")
	} else {
		clauses = append(clauses, "I see "+caption+".")
	}
	if recognized != nil {
		recName := d.conceptName(recognized.ID, recognized.Content, lang)
		if recName == "" {
			recName = recognized.Content
		}
		if lang == "tr" {
			clauses = append(clauses, upperFirst(recName)+" gibi görünüyor.")
		} else {
			np := recName
			if !strings.HasPrefix(strings.ToLower(np), "a ") && !strings.HasPrefix(strings.ToLower(np), "an ") && !strings.HasPrefix(strings.ToLower(np), "the ") {
				np = d.gram.IndefiniteIn(lang, np)
			}
			clauses = append(clauses, "It looks like "+np+".")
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
		if lang == "tr" {
			clauses = append(clauses, "Hareket: "+strings.Join(human, ", ")+".")
		} else {
			clauses = append(clauses, "Motion: "+strings.Join(human, ", ")+".")
		}
	}
	return strings.Join(clauses, " ")
}

// realizeAuditoryPercept composes a spoken hearing report from structured
// acoustic meaning in lang.
func (d *Daemon) realizeAuditoryPercept(lang string, desc AcousticDescriptors, captionEN string, recognized *memory.Fragment) string {
	lang = normalizeTongue(lang)
	caption := captionEN
	if lang == "tr" {
		caption = renderHearingIn(desc, "tr")
	}
	var clauses []string
	if lang == "tr" {
		clauses = append(clauses, upperFirst(caption)+" duyuyorum.")
	} else {
		clauses = append(clauses, "I hear "+caption+".")
	}
	if recognized != nil {
		recName := d.conceptName(recognized.ID, recognized.Content, lang)
		if recName == "" {
			recName = recognized.Content
		}
		if lang == "tr" {
			clauses = append(clauses, upperFirst(recName)+" gibi geliyor.")
		} else {
			np := recName
			if !strings.HasPrefix(strings.ToLower(np), "a ") && !strings.HasPrefix(strings.ToLower(np), "an ") && !strings.HasPrefix(strings.ToLower(np), "the ") {
				np = d.gram.IndefiniteIn(lang, np)
			}
			clauses = append(clauses, "It sounds like "+np+".")
		}
	}
	return strings.Join(clauses, " ")
}

// realizePerceptAttribute composes a single attribute statement ("It is orange.",
// "Bu turuncu.") using the memory-resident declarative realizer.
func (d *Daemon) realizePerceptAttribute(lang, value string) string {
	lang = normalizeTongue(lang)
	if lang == "tr" {
		return "Bu " + value + "."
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

// realizeOstensiveAck acknowledges an ostensive visual or auditory naming.
func (d *Daemon) realizeOstensiveAck(lang, modality, label string) string {
	lang = normalizeTongue(lang)
	np := d.gram.IndefiniteIn(lang, label)
	if lang == "tr" {
		return "Anladım, bu " + np + "."
	}
	if modality == "hearing" {
		return "I hear, that sound is " + np + "."
	}
	return "I see, this is " + np + "."
}
