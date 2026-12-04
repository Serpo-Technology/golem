package daemon

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"golem/internal/events"
	"golem/internal/grammar"
	"golem/internal/memory"
	"golem/internal/senses"
	"golem/wire"
)

// hearingFocusWindow is how long a freshly heard sound stays in focus for
// ostensive naming ("that sound is a chime") or follow-up questions.
const hearingFocusWindow = 2 * time.Minute

type hearOutcome struct {
	FragID     uint64
	Channel    string
	Caption    string
	Recognized string
	Features   []string
	Say        string
	Observe    wire.ObserveResult
	Desc       AcousticDescriptors
}

// renderHearing puts GOLEM's own words to measured acoustic descriptors, leaving
// the head generic ("sound" or "tone" or "burst") because naming the specific
// source is recognition's job.
func renderHearing(desc AcousticDescriptors) string {
	if desc.LoudnessBand == "silent" {
		return "a silent sound"
	}
	adjs := make([]string, 0, 5)
	if desc.LoudnessBand != "" {
		adjs = append(adjs, desc.LoudnessBand)
	}
	if desc.PitchBand != "" {
		adjs = append(adjs, desc.PitchBand)
	}
	if desc.TimbreBand != "" {
		adjs = append(adjs, desc.TimbreBand)
	}
	if desc.QualityBand != "" && desc.QualityBand != "mixed" {
		adjs = append(adjs, desc.QualityBand)
	}
	head := "sound"
	switch desc.EnvelopeBand {
	case "percussive":
		head = "burst"
	case "steady":
		if desc.QualityBand == "tonal" {
			head = "tone"
		} else {
			adjs = append(adjs, "steady")
		}
	case "pulsing", "rising", "falling":
		adjs = append(adjs, desc.EnvelopeBand)
	}
	return "a " + strings.Join(adjs, " ") + " " + head
}

// attachAcousticFeatures stores measured DSP descriptors directly as
// interpretable KindFeature nodes linked to fragmentID via RelFeature and tags
// the moment EpistemicObserved.
func (d *Daemon) attachAcousticFeatures(fragmentID uint64, desc AcousticDescriptors) {
	if fragmentID == 0 {
		return
	}
	d.tagEpistemicKind(fragmentID, EpistemicObserved)
	feats := desc.featureWeights()
	if len(feats) == 0 {
		return
	}
	names := make([]string, 0, len(feats))
	for k := range feats {
		names = append(names, k)
	}
	sort.Strings(names)
	nodes, err := d.store.FeatureNodesByName(names, time.Now())
	if err != nil {
		return
	}
	edges := make([]memory.LinkEdge, 0, len(names))
	for _, nm := range names {
		fid, ok := nodes[nm]
		if !ok || fid == 0 {
			continue
		}
		edges = append(edges, memory.LinkEdge{
			From:   fragmentID,
			To:     fid,
			Rel:    memory.RelFeature,
			Weight: feats[nm],
		})
	}
	if len(edges) > 0 {
		if err := d.store.SetLinkRelBatch(edges); err == nil {
			for _, e := range edges {
				d.event(events.Event{Ev: "link", From: e.From, To: e.To, Rel: e.Rel, Weight: e.Weight})
			}
		}
	}
}

// hearClip decodes raw WAV bytes, computes deterministic DSP descriptors,
// stores the perceived sound moment + features + content-addressed audio bytes,
// and recognizes familiar sounds by acoustic feature prototype resemblance.
func (d *Daemon) hearClip(channel string, data []byte, mime, lang string) (hearOutcome, error) {
	return d.hearClipWithStorage(channel, data, mime, lang, true)
}

type perceptEcho struct {
	text string
	at   time.Time
}

const ambientPerceptCooldown = 3 * time.Minute

func isAmbientStreamChannel(ch string) bool {
	return ch == "vision:camera" || ch == "vision:screen" || ch == "hearing:mic"
}

func (d *Daemon) shouldBroadcastPercept(ch, text string, bits float64, hasMotion bool) bool {
	if text == "" {
		return false
	}
	if !isAmbientStreamChannel(ch) {
		return true
	}
	if d.lastPercept == nil {
		d.lastPercept = make(map[string]perceptEcho)
	}
	if hasMotion {
		d.lastPercept[ch] = perceptEcho{text: text, at: time.Now()}
		return true
	}
	if prev, ok := d.lastPercept[ch]; ok && prev.text == text && time.Since(prev.at) < ambientPerceptCooldown {
		return false
	}
	if d.stat(ch).Observed >= 4 && bits < d.cfg.SurpriseThreshold {
		return false
	}
	d.lastPercept[ch] = perceptEcho{text: text, at: time.Now()}
	return true
}

func (d *Daemon) hearClipWithStorage(channel string, data []byte, mime, lang string, saveMedia bool) (hearOutcome, error) {
	samples, sr, err := DecodeWAV(data)
	if err != nil {
		return hearOutcome{}, err
	}
	ch := strings.TrimSpace(channel)
	if ch == "" {
		ch = "hearing"
	}
	if strings.TrimSpace(mime) == "" {
		mime = "audio/wav"
	}
	lang = normalizeTongue(lang)
	desc := ExtractAcousticDescriptors(samples, sr)
	caption := renderHearing(desc)
	res := d.process(senses.Observation{Channel: ch, Content: caption, At: time.Now()}, true, true)
	if res.FragmentID == 0 {
		return hearOutcome{}, fmt.Errorf("the sound could not be stored")
	}
	d.attachAcousticFeatures(res.FragmentID, desc)
	if d.media != nil && saveMedia {
		if hash, err := d.media.Put(data); err != nil {
			fmt.Fprintf(d.out, "media store error: %v\n", err)
		} else if err := d.store.SetMedia(res.FragmentID, hash, mime); err != nil {
			fmt.Fprintf(d.out, "media reference error: %v\n", err)
		}
	}
	d.heardFragID = res.FragmentID
	d.heardCaption = caption
	d.heardDesc = desc
	d.heardAt = time.Now()

	recFrag := d.recognizeAuditory(caption, desc, res.FragmentID)
	recognized := ""
	if recFrag != nil {
		recognized = recFrag.Content
		d.noteFocus(recFrag)
	}
	d.heardRecognized = recFrag
	say := d.realizeAuditoryPercept(lang, desc, caption, recFrag)
	d.heardSummary = say
	return hearOutcome{
		FragID:     res.FragmentID,
		Channel:    ch,
		Caption:    caption,
		Recognized: recognized,
		Features:   desc.featureList(),
		Say:        say,
		Observe:    res,
		Desc:       desc,
	}, nil
}

var soundAnchors = map[string]bool{"sound": true, "noise": true, "tone": true, "voice": true, "ses": true}

// groundSoundConcept binds an ostensive sound label to the freshly heard clip,
// resolving an existing noun concept first so repeated exemplars of the same
// sound build one multi-exemplar acoustic prototype in memory.
func (d *Daemon) groundSoundConcept(lang, label string) (string, bool) {
	lang = normalizeTongue(lang)
	if d.heardFragID == 0 || time.Since(d.heardAt) > hearingFocusWindow || label == "" {
		return "", false
	}
	c := d.resolveConceptLang(label, lang)
	if c == nil || d.scaffoldingConcept(c.ID) || c.Category == "relation" {
		c = d.mintNounConcept(label, lang)
	}
	if c == nil {
		return "", false
	}
	_ = d.store.LinkRel(c.ID, d.heardFragID, memory.RelGrounds, deliberateName)
	d.reinforceSensoryFeatures(c.ID, "aud:", d.heardDesc.featureWeights())
	w, _, err := d.mintWordNode(label, lang, d.chem.Snapshot(), time.Now())
	if err != nil {
		return "", false
	}
	if err := d.store.LinkRel(w.ID, c.ID, memory.RelNames, deliberateName); err != nil {
		return "", false
	}
	d.heardRecognized = c
	d.noteFocus(c)
	return d.realizeOstensiveAck(lang, "hearing", label), true
}

// planSoundNaming grounds a sound name told right after GOLEM heard a clip
// ("that sound is a chime", "this sound is thunder"), linking the spoken word
// directly to the freshly heard percept so future similar clips recognize it by
// acoustic feature resemblance.
func (d *Daemon) planSoundNaming(frame grammar.Frame, raw string) (string, bool) {
	if frame.Force != grammar.ForceStatement || frame.Negate || frame.Comparative {
		return "", false
	}
	if d.heardFragID == 0 || time.Since(d.heardAt) > hearingFocusWindow {
		return "", false
	}
	words := strings.Fields(strings.ToLower(strings.Trim(raw, " .!?")))
	if len(words) < 3 {
		return "", false
	}
	hasAnchor := false
	for _, w := range words[:len(words)-1] {
		if soundAnchors[w] {
			hasAnchor = true
			break
		}
	}
	if !hasAnchor {
		return "", false
	}
	label := words[len(words)-1]
	if soundAnchors[label] || colourDeictics[label] || d.gram.IsFunctionWord(frame.Lang, label) {
		return "", false
	}
	lang := normalizeTongue(frame.Lang)
	if lang == "tr" {
		for _, suf := range []string{"dur", "dür", "dır", "dir", "tur", "tür", "tır", "tir"} {
			if len(label) > len(suf)+2 && strings.HasSuffix(label, suf) {
				label = strings.TrimSuffix(label, suf)
				break
			}
		}
	}
	return d.groundSoundConcept(lang, label)
}

// planMediaQuestion delegates to the unified semantic perceptual resolver.
func (d *Daemon) planMediaQuestion(frame grammar.Frame, raw string) (string, bool) {
	return d.planSemanticPerceptual(frame, raw)
}

// ingestMediaParts processes one or more visual and/or audio attachments on a
// request (single image, camera/screen frame, video keyframe sequence + audio
// track, or standalone audio clip), linking co-occurring sight and sound moments
// via RelTemporal and returning a combined PerceptInfo, spoken summary, last
// fragment ID, and whether any ingested part crossed the conscious gate.
func (d *Daemon) ingestMediaParts(req wire.Request) (*wire.PerceptInfo, string, uint64, float64, error) {
	parts := req.Frames
	if len(parts) == 0 && len(req.Media) > 0 {
		kind := "image"
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(req.Mime)), "audio/") {
			kind = "audio"
		}
		parts = []wire.MediaPart{{
			Kind:    kind,
			Channel: req.Channel,
			Mime:    req.Mime,
			Data:    req.Media,
		}}
	}
	if len(parts) == 0 {
		return nil, "", 0, 0, nil
	}

	var (
		percept      = &wire.PerceptInfo{}
		featSet      = map[string]bool{}
		motionSet    = map[string]bool{}
		visualIDs    []uint64
		audioIDs     []uint64
		lastFragID   uint64
		maxBits      float64
		lastVisual   seeOutcome
		hasVisual    bool
		lastAudio    hearOutcome
		hasAudio     bool
		visualFrames int
	)

	for _, p := range parts {
		if len(p.Data) == 0 {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(p.Kind))
		if kind == "" {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(p.Mime)), "audio/") {
				kind = "audio"
			} else {
				kind = "image"
			}
		}
		switch kind {
		case "audio":
			ch := p.Channel
			if ch == "" {
				if visualFrames > 0 {
					ch = "hearing:video"
				} else {
					ch = "hearing"
				}
			}
			saveMedia := !req.Ephemeral && !p.Ephemeral
			out, err := d.hearClipWithStorage(ch, p.Data, p.Mime, req.Lang, saveMedia)
			if err != nil {
				return nil, "", 0, 0, err
			}
			hasAudio = true
			lastAudio = out
			lastFragID = out.FragID
			if out.Observe.Bits > maxBits {
				maxBits = out.Observe.Bits
			}
			audioIDs = append(audioIDs, out.FragID)
			d.heardSummary = out.Say
			for _, f := range out.Features {
				featSet[f] = true
			}
		default:
			ch := p.Channel
			if ch == "" {
				if len(parts) > 1 {
					ch = "vision:video"
				} else {
					ch = req.Channel
				}
			}
			saveMedia := !req.Ephemeral && !p.Ephemeral
			out, ok := d.seeFrameWithStorage(ch, p.Data, req.Lang, p.Caption, saveMedia)
			if !ok {
				return nil, "", 0, 0, fmt.Errorf("the image could not be made out")
			}
			visualFrames++
			hasVisual = true
			lastVisual = out
			lastFragID = out.FragID
			if out.Observe.Bits > maxBits {
				maxBits = out.Observe.Bits
			}
			visualIDs = append(visualIDs, out.FragID)
			d.sawFragID = out.FragID
			d.sawSummary = out.Say
			for _, f := range out.Features {
				featSet[f] = true
			}
			for _, m := range out.MotionEvents {
				motionSet[m] = true
			}
		}
	}

	// Link co-occurring visual and auditory moments from the same clip/turn.
	if len(visualIDs) > 0 && len(audioIDs) > 0 {
		vRef := visualIDs[len(visualIDs)-1]
		for _, aID := range audioIDs {
			_ = d.store.LinkRel(vRef, aID, memory.RelTemporal, 0.85)
			_ = d.store.LinkRel(aID, vRef, memory.RelTemporal, 0.85)
		}
	}

	var sayParts []string
	if hasVisual {
		percept.Channel = lastVisual.Channel
		percept.Caption = lastVisual.Caption
		percept.Recognized = lastVisual.Recognized
		percept.FrameCount = visualFrames
		if len(motionSet) > 0 {
			for m := range motionSet {
				percept.MotionEvents = append(percept.MotionEvents, m)
			}
			sort.Strings(percept.MotionEvents)
		}
		d.sawMotion = percept.MotionEvents
		visSay := d.realizeVisualPercept(req.Lang, d.sawSight, lastVisual.Caption, d.sawRecognized, percept.MotionEvents)
		d.sawSummary = visSay
		sayParts = append(sayParts, visSay)
	}
	if hasAudio {
		if percept.Channel == "" {
			percept.Channel = lastAudio.Channel
		}
		percept.AudioSummary = lastAudio.Caption
		if percept.Caption == "" {
			percept.Caption = lastAudio.Caption
		}
		if percept.Recognized == "" {
			percept.Recognized = lastAudio.Recognized
		}
		audSay := d.realizeAuditoryPercept(req.Lang, d.heardDesc, lastAudio.Caption, d.heardRecognized)
		d.heardSummary = audSay
		sayParts = append(sayParts, audSay)
	}
	for f := range featSet {
		percept.Features = append(percept.Features, f)
	}
	sort.Strings(percept.Features)
	return percept, strings.Join(sayParts, " "), lastFragID, maxBits, nil
}
