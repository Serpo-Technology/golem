package daemon

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"  // register the decoders so a percept can arrive in any common form
	_ "image/jpeg" // the eye reads the bytes; it does not care which codec wrote them
	_ "image/png"
	"math"
	"sort"
	"strings"
	"time"

	"golem/internal/grammar"
	"golem/internal/limbic"
	"golem/internal/memory"
	"golem/internal/senses"
	"golem/wire"
)

// colourFocusWindow is how long the thing just seen stays in focus for a colour to be
// told about it: a conversational moment, so "its colour is crimson" a breath after
// seeing lands, while a stray colour word much later does not.
const colourFocusWindow = 2 * time.Minute

// innateColourWeight is how firmly a born-in colour word names its cell: a modest prior,
// below a deliberate label (deliberateName 0.9), so a taught colour word speaks over it.
const innateColourWeight = 0.5

// colourLearnRate is how far a cell's prototype moves toward a colour shown and named:
// enough to learn a category's centre over a handful of tellings, gently enough that one
// odd example does not redraw the boundary.
const colourLearnRate = 0.25

// maxColourDist is how far a colour may sit from the nearest prototype and still be
// classified by it. The prototypes cover the space, so this only guards against a
// degenerate reading; beyond it the born-in bands stand in.
const maxColourDist = 0.6

// innateColourRGB is the born-in centre of each colour category, the prior the learned
// prototypes start from before experience moves them. It is the one sensory given the eye
// keeps, seeded into the prototype store at boot and refined thereafter.
var innateColourRGB = map[string][3]float64{
	"red": {0.85, 0.12, 0.12}, "orange": {0.95, 0.55, 0.10}, "yellow": {0.92, 0.92, 0.20},
	"green": {0.15, 0.70, 0.20}, "blue": {0.15, 0.35, 0.85}, "purple": {0.55, 0.20, 0.75},
	"pink": {0.98, 0.65, 0.78}, "brown": {0.45, 0.28, 0.14}, "black": {0.05, 0.05, 0.05},
	"gray": {0.50, 0.50, 0.50}, "white": {0.95, 0.95, 0.95},
}

// innatePalette is the colour vocabulary the eye is born able to say, the outputs of its
// sensory classifier (colorWord). These are seeded into the graph as names of their colour
// cells, so naming lives in the graph like any learned word rather than in a fixed table.
var innatePalette = []string{"red", "orange", "yellow", "green", "blue", "purple", "pink", "brown", "black", "gray", "white"}

var colourAnchors = map[string]bool{"colour": true, "color": true, "renk": true, "rengi": true, "colorem": true}
var colourDeictics = map[string]bool{"it": true, "that": true, "this": true, "bu": true, "şu": true, "o": true, "id": true, "hoc": true}

// planColorNaming grounds a colour word told right after GOLEM has seen something: "its
// colour is crimson", "it is crimson", "bu renk kırmızı". The word binds to the
// perceptual cell the eye just measured, so a colour term is learned by being shown a
// thing and told its colour, dissolving the teaching into conversation rather than a
// command. It declines when nothing was freshly seen, or when the remark names a known
// kind ("it is a ball"), leaving those to the ordinary paths.
func (d *Daemon) planColorNaming(frame grammar.Frame, raw string) (string, bool) {
	if frame.Force != grammar.ForceStatement || frame.Negate || frame.Comparative {
		return "", false
	}
	if d.sawCell == "" || time.Since(d.sawAt) > colourFocusWindow {
		return "", false // nothing freshly seen to attach a colour to
	}
	words := strings.Fields(strings.ToLower(strings.Trim(raw, " .!?")))
	if len(words) < 2 {
		return "", false
	}
	colour := words[len(words)-1] // the colour word closes the clause in every form
	if colourAnchors[colour] || colourDeictics[colour] {
		return "", false // the clause named no colour, only the anchor or the deictic
	}
	anchored := false
	for _, w := range words {
		if colourAnchors[w] {
			anchored = true
			break
		}
	}
	// An explicit "colour is X" names a colour outright; a deictic "it is X" does
	// only for a bare adjective (no indefinite article like "this is a pear") when
	// X is a new word rather than a known kind, so "this is a pear" and "it is a
	// ball" route to object naming instead of renaming a colour cell.
	deictic := colourDeictics[words[0]] && !d.hasIndefPredicate(frame.Lang, raw) && d.resolveConcept(colour) == nil
	if !anchored && !deictic {
		return "", false
	}
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	if !d.groundColor(colour, lang, d.sawCell) {
		return "", false
	}
	// The colour just named is an example of its cell: move the cell's prototype toward
	// it, so the category's centre and its boundaries are learned from what GOLEM is told.
	d.learnColour(d.sawCell, d.sawColor)
	return fmt.Sprintf("I see, that colour is %s.", colour), true
}

// colourCellForWord returns the colour sense-cell (percept:col:*) that word
// names in lang, if any. It inspects RelNames edges directly so words that also
// appear as unary colour predicates (rel:en:red) still resolve to their cell.
func (d *Daemon) colourCellForWord(word, lang string) (*memory.Fragment, bool) {
	if len(d.colourCells) == 0 {
		return nil, false
	}
	key := strings.ToLower(strings.TrimSpace(word))
	if key == "" {
		return nil, false
	}
	words, err := d.store.WordNodesByForms([]string{key})
	if err != nil || len(words) == 0 {
		return nil, false
	}
	if lang != "" {
		words = preferTongue(words, lang)
	}
	ids := make([]uint64, 0, len(words))
	for _, w := range words {
		ids = append(ids, w.ID)
	}
	edges, err := d.store.LinksFromRel(ids, memory.RelNames)
	if err != nil {
		return nil, false
	}
	for _, e := range edges {
		if d.colourCells[e.To] {
			if frags, err := d.store.FragmentsByIDs([]uint64{e.To}); err == nil && len(frags) == 1 {
				return frags[0], true
			}
		}
	}
	return nil, false
}

// conceptColour reads the colour word grounded for a concept in lang: first from
// unary colour predicate propositions ("a lemon is yellow"), then from the colour
// words present in the concept's own visual caption ("a yellow sour lemon").
func (d *Daemon) conceptColour(c *memory.Fragment, lang string) (string, bool) {
	if c == nil {
		return "", false
	}
	if lang == "" {
		lang = "en"
	}
	// 1. Check unary colour predicate propositions where c is agent with no patient.
	if agEdges, err := d.store.LinksToRel([]uint64{c.ID}, memory.RelAgent); err == nil {
		for _, ae := range agEdges {
			if pats, err := d.store.LinksFromRel([]uint64{ae.From}, memory.RelPatient); err == nil && len(pats) > 0 {
				continue
			}
			grounds, err := d.store.LinksToRel([]uint64{ae.From}, memory.RelGrounds)
			if err != nil {
				continue
			}
			for _, g := range grounds {
				rf, err := d.store.FragmentsByIDs([]uint64{g.From})
				if err != nil || len(rf) != 1 || rf[0].Category != "relation" {
					continue
				}
				if cell, ok := d.colourCellForWord(rf[0].Content, "en"); ok {
					if name := d.learnedColorFor(cell.Content, lang); name != "" {
						return name, true
					}
					return rf[0].Content, true
				}
			}
		}
	}
	// 2. Check colour words in the concept's visual percept caption.
	toks, _ := grammar.Tokenize(c.Content)
	for _, tok := range toks {
		if cell, ok := d.colourCellForWord(tok, "en"); ok {
			if name := d.learnedColorFor(cell.Content, lang); name != "" {
				return name, true
			}
			return tok, true
		}
	}
	return "", false
}

// planColourQuestion answers attribute questions about colour from the graph:
//   - "what colour is the lemon?" / "limon ne renk?" -> "The lemon is yellow."
//   - "what is red?" (when "red" names a colour cell and not a grounded noun
//     percept like the fruit "orange") -> "The cherry, the rose, and the ruby are red."
func (d *Daemon) planColourQuestion(frame grammar.Frame, raw string) (string, bool) {
	if frame.Force != grammar.ForceQuestion || frame.Wh != "what" {
		return "", false
	}
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	toks, _ := grammar.Tokenize(raw)
	hasAnchor := false
	for _, t := range toks {
		if colourAnchors[t] {
			hasAnchor = true
			break
		}
	}
	// Case 1: "what colour is X?" / "X ne renk?" / "what colour is it?" / "onun rengi ne?"
	if hasAnchor {
		var target *memory.Fragment
		hasPro := frame.Pro || frame.Alt
		for _, t := range toks {
			if colourAnchors[t] {
				continue
			}
			if d.gram.WordClass(lang, t) == "pro" || deicticCueWords[t] {
				hasPro = true
				continue
			}
			if !d.gram.IsContentWord(lang, t) {
				continue
			}
			if c := d.resolveRoleArg(t, lang); c != nil {
				target = c
				break
			}
		}
		if target == nil && (hasPro || (d.gram.Profile(lang).ProDrop && d.topic != 0)) {
			target = d.resolveProRef(lang, "", frame.Alt, frame.ProType)
		}
		if target == nil {
			return "", false
		}
		d.noteFocus(target)
		col, ok := d.conceptColour(target, lang)
		if !ok {
			return d.realizeAs(frame.Lang, grammar.Frame{Force: grammar.ForceStatement, Action: grammar.Term{Phrase: "know"},
				Negate: true, Patient: grammar.Term{Phrase: d.gram.WhSurface(frame.Lang, frame.Wh)}}, d.chem.Snapshot()), true
		}
		name := d.conceptName(target.ID, target.Content, lang)
		if lang == "tr" {
			return upperFirst(name) + " " + col + ".", true
		}
		cop, _ := d.gram.CopulaPerson(lang, "3sg", false)
		if cop == "" {
			cop = "is"
		}
		return upperFirst(d.gram.DefiniteNP(lang, "agent", name)) + " " + cop + " " + col + ".", true
	}

	// Case 2: "what is red?" (bare colour word that does not also name a noun percept).
	topic := frame.Patient
	if topic.Empty() {
		topic = frame.Agent
	}
	word := strings.ToLower(strings.TrimSpace(topic.Phrase))
	if word == "" || strings.Contains(word, " ") {
		return "", false
	}
	// If the word names a grounded noun (e.g. the fruit "orange"), leave it to definition.
	if topic.Concept != nil && topic.Concept.Category == "noun" && !d.colourCells[topic.Concept.ID] {
		return "", false
	}
	cell, ok := d.colourCellForWord(word, lang)
	if !ok {
		return "", false
	}
	colEN := strings.TrimPrefix(cell.Content, "col:")
	colOut := d.learnedColorFor(cell.Content, lang)
	if colOut == "" {
		colOut = word
	}
	var names []string
	seen := map[string]bool{}
	if rel := d.resolveRelation(colEN); rel != nil {
		if grounds, err := d.store.LinksFromRel([]uint64{rel.ID}, memory.RelGrounds); err == nil {
			for _, g := range grounds {
				ags, err := d.store.LinksFromRel([]uint64{g.To}, memory.RelAgent)
				if err != nil || len(ags) == 0 {
					continue
				}
				if pats, err := d.store.LinksFromRel([]uint64{g.To}, memory.RelPatient); err == nil && len(pats) > 0 {
					continue
				}
				if frags, err := d.store.FragmentsByIDs([]uint64{ags[0].To}); err == nil && len(frags) == 1 {
					n := d.conceptName(frags[0].ID, frags[0].Content, lang)
					if n != "" && !seen[n] {
						seen[n] = true
						names = append(names, n)
					}
				}
			}
		}
	}
	if len(names) == 0 {
		return d.realizeColourIsKind(lang, colOut), true
	}
	sort.Strings(names)
	if len(names) > 4 {
		names = names[:4]
	}
	if lang == "tr" {
		return upperFirst(d.coordinatedNP(lang, names)) + " " + colOut + ".", true
	}
	defNames := make([]string, len(names))
	for i, n := range names {
		defNames[i] = d.gram.DefiniteNP(lang, "agent", n)
	}
	cop, _ := d.gram.CopulaPerson(lang, "3sg", false)
	if len(defNames) > 1 {
		cop, _ = d.gram.CopulaPerson(lang, "1pl", false)
	}
	if cop == "" {
		if len(defNames) > 1 {
			cop = "are"
		} else {
			cop = "is"
		}
	}
	return upperFirst(grammar.JoinAnd(defNames)) + " " + cop + " " + colOut + ".", true
}

// GOLEM's own eye. Perception is not a caption handed in from outside; it is measured
// here, from the pixels, in the same interpretable attributes its lessons are captioned
// with -- a dominant colour, a gross shape, a lightness -- so what it sees is described
// in its own vocabulary and can be reasoned over and recognized by resemblance like
// anything it was shown by hand. Every step is a plain rule over the bytes, auditable
// the way the rest of the substrate is, not a foreign model's verdict.

const (
	visionGrid        = 48   // the eye samples the image down to a grid this wide, enough for colour and gross shape
	visionTextureGrid = 96   // texture is read on a finer grid so marks smaller than a colour cell still register
	visionFgDist      = 0.22 // a sample this far from the background colour belongs to the subject, not the ground
	visionRoundFill   = 0.62 // a subject filling this much of its box but leaving its corners empty reads as round
	visionSquareCap   = 0.90 // above this its box is nearly full, so it is a block, not round
	// Texture: how varied a surface must be to count as patterned, how much a pattern
	// must flip to have a direction, and how lopsided the two axes' flip rates must be to
	// read as bands (striped) rather than scatter (spotted).
	textureFloor      = 0.02
	textureTransFloor = 0.15
	stripeRatio       = 2.5
)

// sighting is what the eye measured off an image before any word is put to it: the raw
// colour and the perceptual cell it falls in, the gross shape, and the codec, all plain
// numbers so naming and learning can work over the same measurement.
type sighting struct {
	color         [3]float64
	cell          string // the perceptual colour cell the measurement falls in, the key a learned word grounds to
	shape         string
	texture       string // a coarse pattern: striped, spotted, patterned, or none
	fill          float64
	aspect        float64 // width / height of bounding box
	uniformSwatch bool
	mime          string
	cv            VisualDescriptors
}

// measure reads an image into a sighting: the interpretable attributes worked out from
// the pixels by plain rule, with no word attached yet. ok is false when the bytes are
// not an image it can decode.
func (d *Daemon) measure(data []byte) (sighting, bool) {
	return d.measureChannel("vision", data)
}

func (d *Daemon) measureChannel(channel string, data []byte) (sighting, bool) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return sighting{}, false
	}
	px := sampleGrid(img, visionGrid)
	if len(px) == 0 {
		return sighting{}, false
	}
	bg := borderColor(px)
	fg, box, fill, uniformSwatch := foregroundAdaptive(px, bg)
	c := meanColor(fg)
	aspect := 1.0
	bw := float64(box[2]-box[0]) + 1
	bh := float64(box[3]-box[1]) + 1
	if bw > 0 && bh > 0 {
		aspect = bw / bh
	}
	prevLum := d.lastVisionLum
	var prevRegions []VisualRegion
	if tr, ok := d.visionTracks[channel]; ok {
		if len(tr.lum) > 0 {
			prevLum = tr.lum
		}
		if time.Since(tr.at) <= visionSequenceWindow {
			prevRegions = tr.regions
		}
	}
	cv := extractVisualDescriptors(px, fg, box, fill, bg, uniformSwatch, prevLum)
	if len(prevRegions) > 0 {
		cv.MotionEvents = trackRegionMotion(prevRegions, cv.Regions)
	}
	return sighting{
		color:         c,
		cell:          d.classifyColour(c),
		shape:         shapeWord(box, fill),
		texture:       measureTexture(img),
		fill:          fill,
		aspect:        aspect,
		uniformSwatch: uniformSwatch,
		mime:          "image/" + format,
		cv:            cv,
	}, true
}

type seeOutcome struct {
	FragID       uint64
	Channel      string
	Caption      string
	Recognized   string
	Features     []string
	MotionEvents []string
	Say          string
	Observe      wire.ObserveResult
}

// seeFrame perceives one visual frame on channel ("vision", "vision:camera",
// "vision:screen", "vision:video"), attaching classical CV descriptors,
// cross-frame motion events, temporal successor links across video/camera
// frames, and optional host-transduced screen text.
func (d *Daemon) seeFrame(channel string, data []byte, lang, screenText string) (seeOutcome, bool) {
	return d.seeFrameWithStorage(channel, data, lang, screenText, true)
}

func (d *Daemon) seeFrameWithStorage(channel string, data []byte, lang, screenText string, saveMedia bool) (seeOutcome, bool) {
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "vision"
	}
	sight, ok := d.measureChannel(ch, data)
	if !ok {
		return seeOutcome{}, false
	}
	prevTrack, hasPrev := d.visionTracks[ch]
	now := time.Now()
	d.sawCell, d.sawColor, d.sawAt = sight.cell, sight.color, now
	caption, mime := d.render(sight, lang), sight.mime
	res := d.process(senses.Observation{Channel: ch, Content: caption, At: now}, true, true)
	if res.FragmentID == 0 {
		return seeOutcome{}, false
	}
	d.attachVisualFeatures(res.FragmentID, sight)
	if d.visionTracks == nil {
		d.visionTracks = map[string]visionTrack{}
	}
	if hasPrev && prevTrack.fragID != 0 && prevTrack.fragID != res.FragmentID && now.Sub(prevTrack.at) <= visionSequenceWindow {
		_ = d.store.LinkRel(prevTrack.fragID, res.FragmentID, memory.RelSuccessor, 0.7)
	}
	d.visionTracks[ch] = visionTrack{
		lum:     sight.cv.LumGrid,
		regions: sight.cv.Regions,
		fragID:  res.FragmentID,
		at:      now,
	}
	if d.media != nil && saveMedia {
		if hash, err := d.media.Put(data); err != nil {
			fmt.Fprintf(d.out, "media store error: %v\n", err)
		} else if err := d.store.SetMedia(res.FragmentID, hash, mime); err != nil {
			fmt.Fprintf(d.out, "media reference error: %v\n", err)
		}
	}
	// If a screen capture also carries deterministic accessibility/OCR text,
	// encode it beside the visual frame and link them temporally.
	if st := strings.TrimSpace(screenText); st != "" {
		textRes := d.process(senses.Observation{Channel: ch + ":text", Content: st, At: now}, true, true)
		if textRes.FragmentID != 0 {
			_ = d.store.LinkRel(res.FragmentID, textRes.FragmentID, memory.RelTemporal, 0.8)
		}
	}
	for i := range sight.cv.Regions {
		sight.cv.Regions[i].Recognized = d.recognizeVisualRegion(sight.cv.Regions[i], res.FragmentID)
	}
	recognizedFrag := d.recognizeVisual(caption, sight, res.FragmentID)
	if recognizedFrag == nil && len(sight.cv.Regions) == 1 && sight.cv.Regions[0].Recognized != nil {
		recognizedFrag = sight.cv.Regions[0].Recognized
	}
	recognized := ""
	if recognizedFrag != nil {
		recognized = recognizedFrag.Content
		d.noteFocus(recognizedFrag)
	}
	d.sawFragID = res.FragmentID
	d.sawSight = sight
	d.sawCaption = caption
	d.sawRecognized = recognizedFrag
	d.sawMotion = sight.cv.MotionEvents
	say := d.realizeVisualPercept(lang, sight, caption, recognizedFrag, sight.cv.MotionEvents)
	d.sawSummary = say
	return seeOutcome{
		FragID:       res.FragmentID,
		Channel:      ch,
		Caption:      caption,
		Recognized:   recognized,
		Features:     sight.featureList(),
		MotionEvents: sight.cv.MotionEvents,
		Say:          say,
		Observe:      res,
	}, true
}

// measureTexture reads the coarse pattern on a grid finer than colour and shape use, so
// marks smaller than a colour cell, which the coarse sample blurs into a flat mean, still
// register. The subject is found again at the finer resolution the same way, by standing
// out from the border colour, and its pattern is read off those samples.
func measureTexture(img image.Image) string {
	fine := sampleGrid(img, visionTextureGrid)
	if len(fine) == 0 {
		return ""
	}
	bg := borderColor(fine)
	fg, _, _, _ := foregroundAdaptive(fine, bg)
	return textureWord(fg)
}

// render puts GOLEM's own words to a sighting: a noun phrase of the attributes it made
// out ("a round red form"), the head left generic because naming the kind is
// recognition's job, not the eye's. The colour word is the one GOLEM has learned for
// that cell if it has learned one, else the innate word it is born able to say.
func (d *Daemon) render(s sighting, lang string) string {
	adjs := make([]string, 0, 4)
	if s.shape != "" {
		adjs = append(adjs, s.shape)
	}
	adjs = append(adjs, d.colorFor(s, lang))
	if s.texture != "" {
		adjs = append(adjs, s.texture)
	}
	return "a " + strings.Join(adjs, " ") + " form"
}

// perceive is the whole eye in one step for callers that just want a caption: measure,
// then render in GOLEM's own words.
func (d *Daemon) perceive(data []byte) (caption, mime string, ok bool) {
	s, ok := d.measure(data)
	if !ok {
		return "", "", false
	}
	return d.render(s, ""), s.mime, true
}

// colorFor is the colour word GOLEM puts to a sighting: the word it has learned names
// this cell, preferring the tongue asked for, and failing that the innate word. So a
// colour term taught by grounding (in any tongue) speaks over the born-in one, and the
// born-in one is there from the first glance before anything is taught.
func (d *Daemon) colorFor(s sighting, lang string) string {
	if w := d.learnedColorFor(s.cell, lang); w != "" {
		return w
	}
	return colorWord(s.color)
}

// classifyColour puts a measured colour in a cell by its NEAREST learned prototype, so
// where one colour category ends and the next begins is learned from experience rather
// than a fixed table, the way a tongue carves the spectrum its own way. The born-in bands
// (colorWord) seed the prototypes at boot and stand in only if none is near, so the eye
// classifies from what it has learned once it has learned anything. The cell is still the
// colour's sense, the key a name grounds to and synonyms relate through.
func (d *Daemon) classifyColour(c [3]float64) string {
	if protos, err := d.store.ColourPrototypes(); err == nil && len(protos) > 0 {
		best, bestDist := "", maxColourDist
		for cell, p := range protos {
			if dist := colorDist(c[0], c[1], c[2], p[0], p[1], p[2]); dist < bestDist {
				best, bestDist = cell, dist
			}
		}
		if best != "" {
			return best
		}
	}
	return "col:" + colorWord(c)
}

// learnColour moves a cell's prototype toward a colour just shown and named, so the
// category's centre, and with it the boundary to its neighbours, is learned from what
// GOLEM is told rather than fixed.
func (d *Daemon) learnColour(cell string, c [3]float64) {
	p, ok := d.store.ColourPrototype(cell)
	if !ok {
		p = c
	} else {
		for i := range p {
			p[i] += colourLearnRate * (c[i] - p[i])
		}
	}
	if err := d.store.SetColourPrototype(cell, p); err != nil {
		fmt.Fprintf(d.out, "colour prototype error: %v\n", err)
	}
}

// groundColor learns a colour word by binding it to the perceptual cell the eye just
// measured: shown a thing and told its colour, the word comes to name that region of
// what GOLEM sees. The cell is a spared perceptual class, so the grounding stands
// across the night, and the bond is at deliberate-label strength, a told colour taken
// on GOLEM's word.
func (d *Daemon) groundColor(word, lang, cell string) bool {
	id := d.ensureClassConcept("percept:"+cell, cell)
	if id == 0 {
		return false
	}
	if d.colourCells == nil {
		d.colourCells = map[uint64]bool{}
	}
	d.colourCells[id] = true
	w, _, err := d.mintWordNode(word, lang, d.chem.Snapshot(), time.Now())
	if err != nil {
		return false
	}
	return d.store.LinkRel(w.ID, id, memory.RelNames, deliberateName) == nil
}

// learnedColorFor is the colour word GOLEM has learned for a cell, the strongest namer
// of that perceptual class, preferring the tongue asked for so a bilingual eye answers
// in the tongue of the moment. Empty when nothing has been grounded there yet.
func (d *Daemon) learnedColorFor(cell, lang string) string {
	c, err := d.store.ConceptByTemplate("percept:" + cell)
	if err != nil || c == nil {
		return ""
	}
	namers, err := d.store.LinksToRel([]uint64{c.ID}, memory.RelNames)
	if err != nil || len(namers) == 0 {
		return ""
	}
	ids := make([]uint64, 0, len(namers))
	weight := make(map[uint64]float64, len(namers))
	for _, e := range namers {
		ids = append(ids, e.From)
		weight[e.From] = e.Weight
	}
	words, err := d.store.FragmentsByIDs(ids)
	if err != nil {
		return ""
	}
	best, bestScore := "", -1.0
	for _, w := range words {
		score := weight[w.ID]
		if lang != "" && w.Lang == lang {
			score += 1 // the tongue of the moment wins a tie, and outranks a firmer word of another tongue
		}
		if score > bestScore {
			best, bestScore = w.Content, score
		}
	}
	return best
}

// ensureColourSenses dissolves the born-in colour vocabulary into the graph: each innate
// word names its colour cell at a modest weight, so the cell is a shared sense concept
// that word and any taught synonym relate through, and naming reads the graph rather than
// a fixed table. Idempotent, run at boot, so an existing brain gains it with no migration.
func (d *Daemon) ensureColourSenses() error {
	if d.colourCells == nil {
		d.colourCells = map[uint64]bool{}
	}
	for _, w := range innatePalette {
		id := d.ensureClassConcept("percept:col:"+w, "col:"+w)
		if id == 0 {
			continue
		}
		d.colourCells[id] = true
		// A colour word is scaffolding, not a lived moment, so it takes a bare limbic
		// state rather than the daemon's mood; this also lets the seed run on a chem-less
		// grammar-only boot.
		word, _, err := d.mintWordNode(w, "en", limbic.State{}, time.Now())
		if err != nil {
			return err
		}
		if err := d.store.LinkRel(word.ID, id, memory.RelNames, innateColourWeight); err != nil {
			return err
		}
		// Lay down the born-in centre of the category, only if experience has not already
		// learned one, so the eye classifies from the prior until it learns better.
		if rgb, ok := innateColourRGB[w]; ok {
			if err := d.store.SeedColourPrototype("col:"+w, rgb); err != nil {
				return err
			}
		}
	}
	return nil
}

// pixel is one sampled point: its position on the sampling grid and its colour.
type pixel struct {
	x, y    int
	r, g, b float64
}

// sampleGrid reduces an image to a small grid of colour samples, averaging up
// to a 2x2 sub-block per cell when the image is larger than the grid so sensor
// noise averages down without blurring object edges.
func sampleGrid(img image.Image, grid int) []pixel {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == 0 || h == 0 {
		return nil
	}
	cols, rows := grid, grid
	if w < cols {
		cols = w
	}
	if h < rows {
		rows = h
	}
	cellW, cellH := w/cols, h/rows
	subX, subY := 1, 1
	if cellW >= 2 {
		subX = 2
	}
	if cellH >= 2 {
		subY = 2
	}
	subN := float64(subX * subY)
	out := make([]pixel, 0, cols*rows)
	for gy := 0; gy < rows; gy++ {
		for gx := 0; gx < cols; gx++ {
			sx0 := b.Min.X + gx*w/cols
			sy0 := b.Min.Y + gy*h/rows
			var rSum, gSum, bSum float64
			for dy := 0; dy < subY; dy++ {
				sy := sy0 + dy*(cellH/2)
				if sy >= b.Max.Y {
					sy = b.Max.Y - 1
				}
				for dx := 0; dx < subX; dx++ {
					sx := sx0 + dx*(cellW/2)
					if sx >= b.Max.X {
						sx = b.Max.X - 1
					}
					r16, g16, b16, _ := img.At(sx, sy).RGBA()
					rSum += float64(r16) / 65535
					gSum += float64(g16) / 65535
					bSum += float64(b16) / 65535
				}
			}
			out = append(out, pixel{
				x: gx, y: gy,
				r: rSum / subN, g: gSum / subN, b: bSum / subN,
			})
		}
	}
	return out
}

// foregroundAdaptive separates foreground pixels from either uniform borders or
// multi-tone/gradient backgrounds via border-connected flood fill, plus isolated
// speck pruning. Returns uniformSwatch=true when the whole frame lacks contrast.
func foregroundAdaptive(px []pixel, bg [3]float64) (fg []pixel, box [4]int, fill float64, uniformSwatch bool) {
	if len(px) == 0 {
		return nil, [4]int{}, 0, false
	}
	cols, rows := 0, 0
	for _, p := range px {
		if p.x+1 > cols {
			cols = p.x + 1
		}
		if p.y+1 > rows {
			rows = p.y + 1
		}
	}
	if cols == 0 || rows == 0 {
		return nil, [4]int{}, 0, false
	}
	maxSpread := 0.0
	borderSpread := 0.0
	grid := make([]pixel, cols*rows)
	for _, p := range px {
		grid[p.y*cols+p.x] = p
		d := colorDist(p.r, p.g, p.b, bg[0], bg[1], bg[2])
		if d > maxSpread {
			maxSpread = d
		}
		if p.x == 0 || p.y == 0 || p.x == cols-1 || p.y == rows-1 {
			if d > borderSpread {
				borderSpread = d
			}
		}
	}
	if maxSpread < visionFgDist {
		afg, abox, afill := allPixels(px)
		return afg, abox, afill, true
	}

	fgMask := make([]bool, cols*rows)
	if borderSpread < 0.14 {
		// Clean uniform border: standard distance thresholding preserves exact
		// behavior on solid studio backgrounds.
		for _, p := range px {
			if colorDist(p.r, p.g, p.b, bg[0], bg[1], bg[2]) >= visionFgDist {
				fgMask[p.y*cols+p.x] = true
			}
		}
	} else {
		// Non-uniform border (wall + table, gradient, or border shadow):
		// border-connected BFS absorbs smoothly varying background regions while
		// stopping at object boundaries.
		bgVis := make([]bool, cols*rows)
		seeds := make([][3]float64, cols*rows)
		q := make([]int, 0, cols*4)
		for y := 0; y < rows; y++ {
			for x := 0; x < cols; x++ {
				if x == 0 || y == 0 || x == cols-1 || y == rows-1 {
					idx := y*cols + x
					bgVis[idx] = true
					p := grid[idx]
					seeds[idx] = [3]float64{p.r, p.g, p.b}
					q = append(q, idx)
				}
			}
		}
		for head := 0; head < len(q); head++ {
			cur := q[head]
			cx, cy := cur%cols, cur/cols
			cp := grid[cur]
			sp := seeds[cur]
			for _, dxy := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				nx, ny := cx+dxy[0], cy+dxy[1]
				if nx < 0 || ny < 0 || nx >= cols || ny >= rows {
					continue
				}
				nidx := ny*cols + nx
				if bgVis[nidx] {
					continue
				}
				np := grid[nidx]
				localDist := colorDist(cp.r, cp.g, cp.b, np.r, np.g, np.b)
				seedDist := colorDist(sp[0], sp[1], sp[2], np.r, np.g, np.b)
				if (localDist < 0.11 && seedDist < 0.30) || seedDist < 0.16 {
					bgVis[nidx] = true
					seeds[nidx] = sp
					q = append(q, nidx)
				}
			}
		}
		fgCount := 0
		for idx, vis := range bgVis {
			if !vis {
				fgMask[idx] = true
				fgCount++
			}
		}
		if fgCount < 6 || fgCount*100 > cols*rows*92 {
			fgMask = make([]bool, cols*rows)
			for _, p := range px {
				if colorDist(p.r, p.g, p.b, bg[0], bg[1], bg[2]) >= visionFgDist {
					fgMask[p.y*cols+p.x] = true
				}
			}
		}
	}

	// Prune isolated 1-pixel noise specks before computing bounding box and fill.
	rawCount := 0
	for _, on := range fgMask {
		if on {
			rawCount++
		}
	}
	if rawCount >= 16 {
		pruned := make([]bool, len(fgMask))
		copy(pruned, fgMask)
		for y := 0; y < rows; y++ {
			for x := 0; x < cols; x++ {
				idx := y*cols + x
				if !fgMask[idx] {
					continue
				}
				deg := 0
				for _, dxy := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nx, ny := x+dxy[0], y+dxy[1]
					if nx >= 0 && ny >= 0 && nx < cols && ny < rows && fgMask[ny*cols+nx] {
						deg++
					}
				}
				if deg == 0 {
					pruned[idx] = false
				}
			}
		}
		fgMask = pruned
	}

	minX, minY, maxX, maxY := math.MaxInt32, math.MaxInt32, 0, 0
	for y := 0; y < rows; y++ {
		for x := 0; x < cols; x++ {
			idx := y*cols + x
			if !fgMask[idx] {
				continue
			}
			fg = append(fg, grid[idx])
			if x < minX {
				minX = x
			}
			if y < minY {
				minY = y
			}
			if x > maxX {
				maxX = x
			}
			if y > maxY {
				maxY = y
			}
		}
	}
	if len(fg) == 0 {
		afg, abox, afill := allPixels(px)
		return afg, abox, afill, true
	}
	box = [4]int{minX, minY, maxX, maxY}
	area := float64((maxX - minX + 1) * (maxY - minY + 1))
	if area > 0 {
		fill = float64(len(fg)) / area
	}
	return fg, box, fill, false
}

// borderColor is the mean colour of the grid's edge, taken as the background the
// subject sits on: a photographed or drawn thing usually leaves its ground at the frame.
func borderColor(px []pixel) [3]float64 {
	if len(px) == 0 {
		return [3]float64{}
	}
	maxX, maxY := 0, 0
	for _, p := range px {
		if p.x > maxX {
			maxX = p.x
		}
		if p.y > maxY {
			maxY = p.y
		}
	}
	var sr, sg, sb float64
	n := 0
	for _, p := range px {
		if p.x == 0 || p.y == 0 || p.x == maxX || p.y == maxY {
			sr, sg, sb, n = sr+p.r, sg+p.g, sb+p.b, n+1
		}
	}
	if n == 0 {
		return [3]float64{}
	}
	return [3]float64{sr / float64(n), sg / float64(n), sb / float64(n)}
}

// foreground picks the samples that stand out from the background, and reports their
// bounding box and how much of that box they fill, the two numbers gross shape reads.
func foreground(px []pixel, bg [3]float64) (fg []pixel, box [4]int, fill float64) {
	minX, minY, maxX, maxY := math.MaxInt32, math.MaxInt32, 0, 0
	for _, p := range px {
		if colorDist(p.r, p.g, p.b, bg[0], bg[1], bg[2]) < visionFgDist {
			continue
		}
		fg = append(fg, p)
		if p.x < minX {
			minX = p.x
		}
		if p.y < minY {
			minY = p.y
		}
		if p.x > maxX {
			maxX = p.x
		}
		if p.y > maxY {
			maxY = p.y
		}
	}
	if len(fg) == 0 {
		return nil, [4]int{}, 0
	}
	box = [4]int{minX, minY, maxX, maxY}
	area := float64((maxX - minX + 1) * (maxY - minY + 1))
	if area > 0 {
		fill = float64(len(fg)) / area
	}
	return fg, box, fill
}

// allPixels treats the whole frame as the subject, for an image with no figure against
// a ground.
func allPixels(px []pixel) (fg []pixel, box [4]int, fill float64) {
	maxX, maxY := 0, 0
	for _, p := range px {
		if p.x > maxX {
			maxX = p.x
		}
		if p.y > maxY {
			maxY = p.y
		}
	}
	return px, [4]int{0, 0, maxX, maxY}, 1
}

func colorDist(r1, g1, b1, r2, g2, b2 float64) float64 {
	dr, dg, db := r1-r2, g1-g2, b1-b2
	return math.Sqrt((dr*dr + dg*dg + db*db) / 3)
}

func meanColor(px []pixel) [3]float64 {
	if len(px) == 0 {
		return [3]float64{}
	}
	var sr, sg, sb float64
	for _, p := range px {
		sr, sg, sb = sr+p.r, sg+p.g, sb+p.b
	}
	n := float64(len(px))
	return [3]float64{sr / n, sg / n, sb / n}
}

// shapeWord reads gross shape from the subject's box and how it fills it: a tall or long
// box by its sides, a plump box that leaves its corners empty as round, a nearly full
// box as a block. A subject with no clear shape gets no word rather than a guessed one.
func shapeWord(box [4]int, fill float64) string {
	w := float64(box[2]-box[0]) + 1
	h := float64(box[3]-box[1]) + 1
	if w <= 1 || h <= 1 {
		return ""
	}
	switch {
	case h >= 1.5*w:
		return "tall"
	case w >= 1.5*h:
		return "long"
	case fill >= visionRoundFill && fill < visionSquareCap:
		return "round"
	}
	return ""
}

// textureWord reads a coarse pattern off the subject. A surface with little contrast is
// plain and gets no word. A varied one is called striped when its contrast runs in bands
// along one axis and holds along the other, spotted when it flips along both and so
// scatters, and patterned when it is varied without a clear direction. It is a rough
// sense, enough to tell a marked thing from a solid one and lend that difference to
// recognition, not to read a coat in detail.
func textureWord(fg []pixel) string {
	if len(fg) < 16 {
		return ""
	}
	lum := func(p pixel) float64 { return 0.299*p.r + 0.587*p.g + 0.114*p.b }
	var sum, sumsq float64
	for _, p := range fg {
		l := lum(p)
		sum += l
		sumsq += l * l
	}
	n := float64(len(fg))
	mean := sum / n
	if sumsq/n-mean*mean < textureFloor {
		return "" // plain: too little contrast to call a pattern
	}
	byRow := map[int][]pixel{}
	byCol := map[int][]pixel{}
	for _, p := range fg {
		byRow[p.y] = append(byRow[p.y], p)
		byCol[p.x] = append(byCol[p.x], p)
	}
	// The flip rate along an axis: scanning a line of the subject, how often the surface
	// crosses from lighter to darker than its mean.
	rate := func(lines map[int][]pixel, byX bool) float64 {
		trans, pairs := 0, 0
		for _, line := range lines {
			if len(line) < 2 {
				continue
			}
			sort.Slice(line, func(i, j int) bool {
				if byX {
					return line[i].x < line[j].x
				}
				return line[i].y < line[j].y
			})
			prev := lum(line[0]) >= mean
			for _, p := range line[1:] {
				cur := lum(p) >= mean
				if cur != prev {
					trans++
				}
				prev = cur
				pairs++
			}
		}
		if pairs == 0 {
			return 0
		}
		return float64(trans) / float64(pairs)
	}
	h := rate(byRow, true)  // flips scanning across a row
	v := rate(byCol, false) // flips scanning down a column
	hi, lo := math.Max(h, v), math.Min(h, v)
	if hi < textureTransFloor {
		return "patterned" // varied, but no clear bands or scatter
	}
	if lo == 0 || hi/lo >= stripeRatio {
		return "striped" // runs in bands along one axis
	}
	return "spotted" // flips along both axes: scattered
}

// namedColor pairs a colour with the word GOLEM knows it by. The table is a small,
// readable sensory given, the visible band cut where the common colour words fall, the
// way the closed-class words are given; it is the one built-in the eye leans on, and it
// can be refined by grounding later.
type namedColor struct {
	name string
	hMin float64
	hMax float64
}

var hueBands = []namedColor{
	{"red", 345, 360}, {"red", 0, 15}, {"orange", 15, 45}, {"yellow", 45, 70},
	{"green", 70, 170}, {"blue", 170, 255}, {"purple", 255, 300}, {"pink", 300, 345},
}

// colorWord names a colour the way a caption would: an unsaturated colour by its
// lightness (black, gray, white), a dark warm one as brown, otherwise by the hue band
// it falls in. These are the colour words the lessons use, so a percept's colour is a
// feature the resemblance walk already understands.
func colorWord(c [3]float64) string {
	r, g, b := c[0], c[1], c[2]
	maxc := math.Max(r, math.Max(g, b))
	minc := math.Min(r, math.Min(g, b))
	var sat float64
	if maxc > 0 {
		sat = (maxc - minc) / maxc
	}
	if sat < 0.16 { // no colour to speak of, only lightness
		switch {
		case maxc < 0.25:
			return "black"
		case maxc < 0.72:
			return "gray"
		default:
			return "white"
		}
	}
	h := hue(r, g, b, maxc, minc)
	// A dark, warm, muted colour reads as brown rather than a dim orange.
	if h < 45 && maxc < 0.5 {
		return "brown"
	}
	for _, band := range hueBands {
		if h >= band.hMin && h < band.hMax {
			return band.name
		}
	}
	return "gray"
}

func hue(r, g, b, maxc, minc float64) float64 {
	d := maxc - minc
	if d == 0 {
		return 0
	}
	var h float64
	switch maxc {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h
}

// recognize reports the known concepts a just-seen percept most resembles, by the
// features its caption shares with them: the eye made out the attributes, the
// resemblance walk says what thing tends to carry them. It is GOLEM's own recognition,
// not a label read off the image.
func (d *Daemon) recognize(caption string) []*memory.Fragment {
	resembled, _ := d.featureSeeds(caption)
	sort.SliceStable(resembled, func(i, j int) bool { return resembled[i].Weight > resembled[j].Weight })
	return resembled
}
