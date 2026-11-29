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
// and recognizes familiar sounds by feature resemblance.
func (d *Daemon) hearClip(channel string, data []byte, mime string) (hearOutcome, error) {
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
	desc := ExtractAcousticDescriptors(samples, sr)
	caption := renderHearing(desc)
	res := d.process(senses.Observation{Channel: ch, Content: caption, At: time.Now()}, true, true)
	if res.FragmentID == 0 {
		return hearOutcome{}, fmt.Errorf("the sound could not be stored")
	}
	d.attachAcousticFeatures(res.FragmentID, desc)
	if d.media != nil {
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

	say := "I hear " + caption + "."
	recognized := ""
	if resembled := d.recognize(caption); len(resembled) > 0 {
		recognized = resembled[0].Content
		say += " It sounds like " + recognized + "."
		d.noteFocus(resembled[0])
	}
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
	lang := frame.Lang
	if lang == "" {
		lang = "en"
	}
	c, err := d.store.ConceptByTemplate(d.heardCaption)
	if err != nil || c == nil {
		// Promote the heard sound caption into a concept node so future clips
		// with matching acoustic features recognize it immediately.
		c = &memory.Fragment{
			Kind:     memory.KindConcept,
			Category: "noun",
			Channel:  "hearing",
			Content:  d.heardCaption,
			Template: d.heardCaption,
			Weight:   deliberateName,
			Time:     time.Now(),
		}
		if _, err := d.store.Encode(c); err != nil {
			return "", false
		}
		d.attachAcousticFeatures(c.ID, d.heardDesc)
		_ = d.store.LinkRel(c.ID, d.heardFragID, memory.RelGrounds, deliberateName)
	}
	w, _, err := d.mintWordNode(label, lang, d.chem.Snapshot(), time.Now())
	if err != nil {
		return "", false
	}
	if err := d.store.LinkRel(w.ID, c.ID, memory.RelNames, deliberateName); err != nil {
		return "", false
	}
	d.noteFocus(c)
	return fmt.Sprintf("I hear, that sound is %s.", d.gram.IndefiniteIn(lang, label)), true
}

// planMediaQuestion answers immediate perceptual questions about media just
// seen or heard in the current turn or recent focus window ("what is this?",
// "what do you see?", "what do you hear?", "what happened?").
func (d *Daemon) planMediaQuestion(frame grammar.Frame, raw string) (string, bool) {
	if frame.Force != grammar.ForceQuestion {
		return "", false
	}
	q := strings.ToLower(strings.TrimSpace(strings.TrimRight(raw, " ?!.")))
	recentSee := d.sawFragID != 0 && time.Since(d.sawAt) <= colourFocusWindow
	recentHear := d.heardFragID != 0 && time.Since(d.heardAt) <= hearingFocusWindow
	if !recentSee && !recentHear {
		return "", false
	}
	askSee := q == "what do you see" || q == "what did you see" || q == "describe this" || q == "ne görüyorsun"
	askHear := q == "what do you hear" || q == "what did you hear" || q == "ne duyuyorsun"
	askWhat := q == "what is this" || q == "what is that" || q == "what happened" || q == "what is happening" || q == "bu nedir" || q == "ne oldu"
	if !askSee && !askHear && !askWhat {
		return "", false
	}
	// Only intercept generic "what is this/that" when fresh media arrived very
	// recently (for example attached to this chat turn or within 15 seconds) so
	// ordinary deictic conversation ("what is that?" about a text topic) stays intact.
	if askWhat && !((d.sawFragID != 0 && time.Since(d.sawAt) <= 15*time.Second) ||
		(d.heardFragID != 0 && time.Since(d.heardAt) <= 15*time.Second)) {
		return "", false
	}
	var parts []string
	if (askSee || askWhat) && recentSee && d.sawSummary != "" {
		parts = append(parts, d.sawSummary)
	}
	if (askHear || askWhat) && recentHear && d.heardSummary != "" {
		parts = append(parts, d.heardSummary)
	}
	if len(parts) == 0 {
		return "", false
	}
	return strings.Join(parts, " "), true
}

// ingestMediaParts processes one or more visual and/or audio attachments on a
// request (single image, camera/screen frame, video keyframe sequence + audio
// track, or standalone audio clip), linking co-occurring sight and sound moments
// via RelTemporal and returning a combined PerceptInfo and spoken summary.
func (d *Daemon) ingestMediaParts(req wire.Request) (*wire.PerceptInfo, string, uint64, error) {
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
		return nil, "", 0, nil
	}

	var (
		percept      = &wire.PerceptInfo{}
		featSet      = map[string]bool{}
		motionSet    = map[string]bool{}
		visualIDs    []uint64
		audioIDs     []uint64
		lastFragID   uint64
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
			out, err := d.hearClip(ch, p.Data, p.Mime)
			if err != nil {
				return nil, "", 0, err
			}
			hasAudio = true
			lastAudio = out
			lastFragID = out.FragID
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
			out, ok := d.seeFrame(ch, p.Data, req.Lang, p.Caption)
			if !ok {
				return nil, "", 0, fmt.Errorf("the image could not be made out")
			}
			visualFrames++
			hasVisual = true
			lastVisual = out
			lastFragID = out.FragID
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
		visSay := "I see " + lastVisual.Caption + "."
		if lastVisual.Recognized != "" {
			visSay += " It looks like " + lastVisual.Recognized + "."
		}
		if len(percept.MotionEvents) > 0 {
			human := make([]string, len(percept.MotionEvents))
			for i, ev := range percept.MotionEvents {
				human[i] = strings.ReplaceAll(ev, "_", " ")
			}
			visSay += " Motion: " + strings.Join(human, ", ") + "."
		}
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
		d.heardSummary = lastAudio.Say
		sayParts = append(sayParts, lastAudio.Say)
	}
	for f := range featSet {
		percept.Features = append(percept.Features, f)
	}
	sort.Strings(percept.Features)
	return percept, strings.Join(sayParts, " "), lastFragID, nil
}
