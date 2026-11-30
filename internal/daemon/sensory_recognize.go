package daemon

import (
	"math"
	"sort"
	"strings"
	"time"

	"golem/internal/events"
	"golem/internal/memory"
)

const (
	sensoryCosineMin     = 0.58
	sensoryMinSharedFeat = 2
)

// sensoryFeatureScale adjusts how strongly each interpretable feature family
// contributes to object/sound prototype matching. Intrinsic identity cues
// (colour, hue, shape, pitch, harmonicity, envelope, spectrum) carry full
// weight, while lighting- or volume-sensitive cues carry softer weight so
// recognition generalizes across lighting, framing, and microphone gain.
func sensoryFeatureScale(name string) float64 {
	switch {
	case name == "vis:texture:plain":
		return 0.40
	case strings.HasPrefix(name, "vis:tone:"):
		return 0.45
	case strings.HasPrefix(name, "vis:edge:"):
		return 0.55
	case strings.HasPrefix(name, "aud:loudness:"):
		return 0.40
	default:
		return 1.0
	}
}

// reinforceSensoryFeatures accumulates an exemplar's vis:* or aud:* features
// onto conceptID's RelFeature edges. On the first exemplar every feature enters
// at full measured weight; on subsequent exemplars consistent features are
// reinforced toward 1.0, absent features fade gently, and new variant features
// enter softly so one lighting or gain outlier never overwrites the prototype.
func (d *Daemon) reinforceSensoryFeatures(conceptID uint64, prefix string, feats map[string]float64) {
	if conceptID == 0 || len(feats) == 0 {
		return
	}
	now := time.Now()
	d.tagEpistemicKind(conceptID, EpistemicObserved)

	// Load existing RelFeature edges on conceptID under this modality prefix.
	existingByName := map[string]float64{}
	existingIDByName := map[string]uint64{}
	if edges, err := d.store.LinksFromRel([]uint64{conceptID}, memory.RelFeature); err == nil && len(edges) > 0 {
		fIDs := make([]uint64, 0, len(edges))
		wByID := make(map[uint64]float64, len(edges))
		for _, e := range edges {
			fIDs = append(fIDs, e.To)
			if e.Weight > wByID[e.To] {
				wByID[e.To] = e.Weight
			}
		}
		if frags, err := d.store.FragmentsByIDs(fIDs); err == nil {
			for _, f := range frags {
				if f.Kind == memory.KindFeature && strings.HasPrefix(f.Template, prefix) {
					existingByName[f.Template] = wByID[f.ID]
					existingIDByName[f.Template] = f.ID
				}
			}
		}
	}

	hasPrior := len(existingByName) > 0
	names := make([]string, 0, len(feats))
	for k := range feats {
		if strings.HasPrefix(k, prefix) {
			names = append(names, k)
		}
	}
	sort.Strings(names)
	nodes, err := d.store.FeatureNodesByName(names, now)
	if err != nil {
		return
	}

	var batch []memory.LinkEdge
	seenNew := make(map[string]bool, len(names))
	for _, nm := range names {
		fid, ok := nodes[nm]
		if !ok || fid == 0 {
			continue
		}
		seenNew[nm] = true
		w := feats[nm]
		if hasPrior {
			if oldW, had := existingByName[nm]; had {
				w = math.Min(1.0, 0.60*oldW+0.40*w+0.10)
			} else {
				w = math.Max(0.20, 0.55*w)
			}
		}
		batch = append(batch, memory.LinkEdge{
			From:   conceptID,
			To:     fid,
			Rel:    memory.RelFeature,
			Weight: w,
		})
	}
	if hasPrior {
		for nm, oldW := range existingByName {
			if seenNew[nm] {
				continue
			}
			fid := existingIDByName[nm]
			if fid == 0 {
				continue
			}
			decayed := math.Max(0.15, oldW*0.78)
			batch = append(batch, memory.LinkEdge{
				From:   conceptID,
				To:     fid,
				Rel:    memory.RelFeature,
				Weight: decayed,
			})
		}
	}
	if len(batch) > 0 {
		if err := d.store.SetLinkRelBatch(batch); err == nil {
			for _, e := range batch {
				d.event(events.Event{Ev: "link", From: e.From, To: e.To, Rel: e.Rel, Weight: e.Weight})
			}
		}
	}
}

// recognizeByFeatures matches a query's interpretable feature map against all
// grounded concepts holding RelFeature edges under prefix ("vis:" or "aud:")
// using IDF-weighted normalized cosine similarity.
func (d *Daemon) recognizeByFeatures(queryFeats map[string]float64, excludeID uint64, prefix string, minCosine float64) (*memory.Fragment, float64) {
	if len(queryFeats) == 0 {
		return nil, 0
	}
	names := make([]string, 0, len(queryFeats))
	for k := range queryFeats {
		if strings.HasPrefix(k, prefix) {
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return nil, 0
	}
	sort.Strings(names)
	nodes, err := d.store.FeatureNodesByName(names, time.Now())
	if err != nil || len(nodes) == 0 {
		return nil, 0
	}
	qIDs := make([]uint64, 0, len(nodes))
	qNameByID := make(map[uint64]string, len(nodes))
	for _, nm := range names {
		if fid := nodes[nm]; fid != 0 {
			qIDs = append(qIDs, fid)
			qNameByID[fid] = nm
		}
	}
	if len(qIDs) == 0 {
		return nil, 0
	}
	inEdges, err := d.store.LinksToRel(qIDs, memory.RelFeature)
	if err != nil || len(inEdges) == 0 {
		return nil, 0
	}

	// Count candidate matches and document frequency per query feature.
	candSet := map[uint64]int{}
	featOwners := map[uint64]map[uint64]bool{}
	for _, e := range inEdges {
		if e.From == excludeID {
			continue
		}
		candSet[e.From]++
		if featOwners[e.To] == nil {
			featOwners[e.To] = map[uint64]bool{}
		}
		featOwners[e.To][e.From] = true
	}
	candIDs := make([]uint64, 0, len(candSet))
	for cid, cnt := range candSet {
		if cnt >= sensoryMinSharedFeat {
			candIDs = append(candIDs, cid)
		}
	}
	if len(candIDs) == 0 {
		return nil, 0
	}
	frags, err := d.store.FragmentsByIDs(candIDs)
	if err != nil || len(frags) == 0 {
		return nil, 0
	}
	validCands := make([]*memory.Fragment, 0, len(frags))
	validIDs := make([]uint64, 0, len(frags))
	for _, f := range frags {
		if f.Kind != memory.KindConcept || f.Category == "relation" || d.scaffoldingConcept(f.ID) || d.colourCells[f.ID] {
			continue
		}
		validCands = append(validCands, f)
		validIDs = append(validIDs, f.ID)
	}
	if len(validCands) == 0 {
		return nil, 0
	}

	// Fetch all RelFeature edges of the surviving candidate concepts to compute
	// true normalized cosine similarity (never biased toward high-fan-out nodes).
	allCandEdges, err := d.store.LinksFromRel(validIDs, memory.RelFeature)
	if err != nil || len(allCandEdges) == 0 {
		return nil, 0
	}
	allFIDsSet := map[uint64]bool{}
	for _, e := range allCandEdges {
		allFIDsSet[e.To] = true
	}
	allFIDs := make([]uint64, 0, len(allFIDsSet))
	for fid := range allFIDsSet {
		allFIDs = append(allFIDs, fid)
	}
	fFrags, err := d.store.FragmentsByIDs(allFIDs)
	if err != nil {
		return nil, 0
	}
	fNameByID := make(map[uint64]string, len(fFrags))
	for _, f := range fFrags {
		if f.Kind == memory.KindFeature && strings.HasPrefix(f.Template, prefix) {
			if prefix == "vis:" {
				if strings.HasPrefix(f.Template, "vis:spatial:") || strings.HasPrefix(f.Template, "vis:regions:") ||
					strings.HasPrefix(f.Template, "vis:motion:") || strings.HasPrefix(f.Template, "vis:event:") ||
					strings.HasPrefix(f.Template, "vis:region:") {
					continue
				}
			}
			fNameByID[f.ID] = f.Template
		}
	}

	// Compute smooth IDF weight for each feature.
	idfFor := func(fid uint64, name string) float64 {
		df := len(featOwners[fid])
		if df < 1 {
			df = 1
		}
		return sensoryFeatureScale(name) / (1.0 + 0.35*math.Log(float64(df)))
	}

	// Precompute weighted query vector norm.
	qWeighted := make(map[string]float64, len(qIDs))
	qNormSq := 0.0
	for _, fid := range qIDs {
		nm := qNameByID[fid]
		qw := queryFeats[nm] * idfFor(fid, nm)
		qWeighted[nm] = qw
		qNormSq += qw * qw
	}
	if qNormSq <= 0 {
		return nil, 0
	}
	qNorm := math.Sqrt(qNormSq)

	// Group candidate feature edges.
	edgesByCand := make(map[uint64][]memory.LinkEdge, len(validIDs))
	for _, e := range allCandEdges {
		if _, ok := fNameByID[e.To]; ok {
			edgesByCand[e.From] = append(edgesByCand[e.From], e)
		}
	}

	var best *memory.Fragment
	bestScore := 0.0
	bestShared := 0
	for _, c := range validCands {
		edges := edgesByCand[c.ID]
		if len(edges) == 0 {
			continue
		}
		dot := 0.0
		cNormSq := 0.0
		shared := 0
		for _, e := range edges {
			nm := fNameByID[e.To]
			cw := e.Weight * idfFor(e.To, nm)
			cNormSq += cw * cw
			if qw, ok := qWeighted[nm]; ok {
				dot += qw * cw
				shared++
			}
		}
		if shared < sensoryMinSharedFeat || cNormSq <= 0 {
			continue
		}
		cos := dot / (qNorm * math.Sqrt(cNormSq))
		if cos >= minCosine && (best == nil || cos > bestScore+1e-6 ||
			(math.Abs(cos-bestScore) <= 1e-6 && (shared > bestShared || (shared == bestShared && c.ID > best.ID)))) {
			best = c
			bestScore = cos
			bestShared = shared
		}
	}
	return best, bestScore
}

// recognizeVisual matches a seen image against grounded concepts using
// IDF-weighted cosine similarity over intrinsic vis:* features, falling back
// to caption-feature resemblance when no direct visual prototype matches.
func (d *Daemon) recognizeVisual(caption string, s sighting, excludeID uint64) *memory.Fragment {
	feats := intrinsicVisualFeatures(s.visualFeatureWeights())
	if best, _ := d.recognizeByFeatures(feats, excludeID, "vis:", sensoryCosineMin); best != nil {
		return best
	}
	resembled := d.recognize(caption)
	if len(resembled) > 0 {
		return resembled[0]
	}
	return nil
}

// recognizeVisualRegion matches one segmented foreground region against
// grounded visual object concepts.
func (d *Daemon) recognizeVisualRegion(r VisualRegion, excludeID uint64) *memory.Fragment {
	best, _ := d.recognizeByFeatures(r.visualFeatureWeights(), excludeID, "vis:", sensoryCosineMin)
	return best
}

// recognizeAuditory matches a heard sound clip against grounded concepts using
// IDF-weighted cosine similarity over aud:* DSP features, falling back to
// acoustic caption resemblance.
func (d *Daemon) recognizeAuditory(caption string, desc AcousticDescriptors, excludeID uint64) *memory.Fragment {
	if best, _ := d.recognizeByFeatures(desc.featureWeights(), excludeID, "aud:", sensoryCosineMin); best != nil {
		return best
	}
	resembled := d.recognize(caption)
	if len(resembled) > 0 {
		return resembled[0]
	}
	return nil
}
