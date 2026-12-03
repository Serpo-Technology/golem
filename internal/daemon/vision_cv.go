package daemon

import (
	"math"
	"sort"
	"strings"
	"time"

	"golem/internal/events"
	"golem/internal/memory"
)

// Deterministic classical computer vision descriptors computed directly inside
// the Go engine over sampled pixel grids, with zero external models or
// captioners. Extracted descriptors attach directly to perceived moments as
// interpretable KindFeature graph nodes (RelFeature) so colour distributions,
// edges, contour geometry, segmented regions, spatial arrangements, and
// frame-to-frame visual motion remain inspectable in memory instead of being
// discarded at the text-render step.

// VisualRegion is one connected foreground component segmented from the grid.
type VisualRegion struct {
	Area        int
	CX          float64 // normalized horizontal centroid in [0, 1]
	CY          float64 // normalized vertical centroid in [0, 1]
	Fill        float64
	Color       string
	Shape       string
	Texture     string
	Circularity float64
	HSVHist     [12]float64
	Box         [4]int
	Recognized  *memory.Fragment
}

// VisualDescriptors holds deterministic classical CV measurements for one seen
// image.
type VisualDescriptors struct {
	// HSVHist stores 8 hue bins (red, orange, yellow, green, cyan, blue,
	// purple, pink) followed by 4 achromatic/saturation bins (dark, mid,
	// bright, vivid), normalized over foreground pixels.
	HSVHist       [12]float64
	EdgeDensity   float64
	EdgeBand      string
	Circularity   float64
	ContourKind   string
	Regions       []VisualRegion
	SpatialLayout string
	FrameDelta    float64 // mean abs luminance diff against previous frame; -1 if none
	MotionBand    string
	MotionEvents  []string
	LumGrid       []float64
}

// visionTrack holds the previous frame state for one visual channel ("vision",
// "vision:camera", "vision:screen", "vision:video") so cross-frame motion and
// video/camera trajectories stay isolated per stream.
type visionTrack struct {
	lum     []float64
	regions []VisualRegion
	fragID  uint64
	at      time.Time
}

const visionSequenceWindow = 30 * time.Second

// trackRegionMotion compares segmented foreground regions between two
// consecutive frames on the same visual channel and emits interpretable motion
// events ("moved_left", "moved_right", "moved_up", "moved_down", "approaching",
// "receding", "appeared", "disappeared").
func trackRegionMotion(prev, cur []VisualRegion) []string {
	if len(prev) == 0 && len(cur) == 0 {
		return nil
	}
	seen := map[string]bool{}
	add := func(ev string) {
		if !seen[ev] {
			seen[ev] = true
		}
	}
	if len(cur) > len(prev) {
		add("appeared")
	} else if len(cur) < len(prev) {
		add("disappeared")
	}
	used := make([]bool, len(prev))
	for _, r := range cur {
		bestIdx := -1
		bestDist := 1e9
		for i, p := range prev {
			if used[i] {
				continue
			}
			// Prefer matching same color when multiple regions exist.
			if len(cur) > 1 && len(prev) > 1 && r.Color != p.Color {
				continue
			}
			dx, dy := r.CX-p.CX, r.CY-p.CY
			dist := dx*dx + dy*dy
			if dist < bestDist {
				bestDist = dist
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			continue
		}
		used[bestIdx] = true
		p := prev[bestIdx]
		dx := r.CX - p.CX
		dy := r.CY - p.CY
		if dx >= 0.08 {
			add("moved_right")
		} else if dx <= -0.08 {
			add("moved_left")
		}
		if dy >= 0.08 {
			add("moved_down")
		} else if dy <= -0.08 {
			add("moved_up")
		}
		if p.Area > 0 {
			ratio := float64(r.Area) / float64(p.Area)
			if ratio >= 1.35 {
				add("approaching")
			} else if ratio <= 0.72 {
				add("receding")
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for ev := range seen {
		out = append(out, ev)
	}
	sort.Strings(out)
	return out
}

var hsvBinNames = [8]string{"red", "orange", "yellow", "green", "cyan", "blue", "purple", "pink"}

const (
	sobelEdgeThresh     = 0.22
	minRegionCells      = 4
	maxReportedRegions  = 6
	hsvFeatureThreshold = 0.14
)

// computeHSVHist computes the normalized 12-bin HSV histogram (8 hue bins +
// dark/mid/bright/vivid bins) over a set of foreground pixels.
func computeHSVHist(fg []pixel) [12]float64 {
	var hist [12]float64
	if len(fg) == 0 {
		return hist
	}
	totalN := float64(len(fg))
	for _, p := range fg {
		maxc := math.Max(p.r, math.Max(p.g, p.b))
		minc := math.Min(p.r, math.Min(p.g, p.b))
		var sat float64
		if maxc > 0 {
			sat = (maxc - minc) / maxc
		}
		if sat < 0.16 {
			switch {
			case maxc < 0.25:
				hist[8]++ // dark
			case maxc < 0.72:
				hist[9]++ // mid
			default:
				hist[10]++ // bright
			}
			continue
		}
		if sat >= 0.55 {
			hist[11]++ // vivid
		}
		h := hue(p.r, p.g, p.b, maxc, minc)
		hist[hsvHueBin(h)]++
	}
	for i := range hist {
		hist[i] /= totalN
	}
	return hist
}

// extractVisualDescriptors computes HSV histograms, Sobel edge density,
// contour circularity/shape, 4-connected region segmentation, spatial
// arrangement, and frame-diff motion from the sampled grid.
func extractVisualDescriptors(px, fg []pixel, box [4]int, fill float64, bg [3]float64, uniformSwatch bool, prevLum []float64) VisualDescriptors {
	var desc VisualDescriptors
	desc.FrameDelta = -1
	if len(px) == 0 {
		return desc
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
		return desc
	}

	lum := make([]float64, cols*rows)
	grid := make([]pixel, cols*rows)
	for _, p := range px {
		idx := p.y*cols + p.x
		grid[idx] = p
		lum[idx] = 0.299*p.r + 0.587*p.g + 0.114*p.b
	}
	desc.LumGrid = lum

	// 1. Frame-diff change detection when a same-size previous frame exists.
	if len(prevLum) == len(lum) {
		var diff float64
		for i := range lum {
			diff += math.Abs(lum[i] - prevLum[i])
		}
		desc.FrameDelta = diff / float64(len(lum))
		switch {
		case desc.FrameDelta < 0.03:
			desc.MotionBand = "static"
		case desc.FrameDelta < 0.15:
			desc.MotionBand = "subtle"
		default:
			desc.MotionBand = "major"
		}
	}

	// 2. HSV histogram over foreground pixels.
	desc.HSVHist = computeHSVHist(fg)

	// 3. Sobel edge magnitude density across interior grid pixels.
	if cols >= 3 && rows >= 3 {
		edges, interior := 0, 0
		for y := 1; y < rows-1; y++ {
			for x := 1; x < cols-1; x++ {
				tl := lum[(y-1)*cols+(x-1)]
				tc := lum[(y-1)*cols+x]
				tr := lum[(y-1)*cols+(x+1)]
				ml := lum[y*cols+(x-1)]
				mr := lum[y*cols+(x+1)]
				bl := lum[(y+1)*cols+(x-1)]
				bc := lum[(y+1)*cols+x]
				br := lum[(y+1)*cols+(x+1)]
				gx := -tl + tr - 2*ml + 2*mr - bl + br
				gy := -tl - 2*tc - tr + bl + 2*bc + br
				mag := math.Sqrt(gx*gx+gy*gy) / 4.0
				if mag >= sobelEdgeThresh {
					edges++
				}
				interior++
			}
		}
		if interior > 0 {
			desc.EdgeDensity = float64(edges) / float64(interior)
		}
		switch {
		case desc.EdgeDensity < 0.04:
			desc.EdgeBand = "smooth"
		case desc.EdgeDensity < 0.16:
			desc.EdgeBand = "crisp"
		default:
			desc.EdgeBand = "detailed"
		}
	}

	// 4. Foreground mask for contour circularity and 4-connected segmentation.
	fgMask := make([]bool, cols*rows)
	for _, p := range fg {
		fgMask[p.y*cols+p.x] = true
	}

	if len(fg) > 0 {
		perim := 0
		for _, p := range fg {
			if p.x == 0 || !fgMask[p.y*cols+(p.x-1)] ||
				p.x == cols-1 || !fgMask[p.y*cols+(p.x+1)] ||
				p.y == 0 || !fgMask[(p.y-1)*cols+p.x] ||
				p.y == rows-1 || !fgMask[(p.y+1)*cols+p.x] {
				perim++
			}
		}
		if perim > 0 {
			desc.Circularity = (4 * math.Pi * float64(len(fg))) / float64(perim*perim)
		}
		desc.ContourKind = classifyContour(box, fill, desc.Circularity)
	}

	// 5. Connected-component segmentation and spatial layout.
	visited := make([]bool, cols*rows)
	type pt struct{ x, y int }
	var regions []VisualRegion
	if !uniformSwatch {
		for y := 0; y < rows; y++ {
			for x := 0; x < cols; x++ {
				idx := y*cols + x
				if !fgMask[idx] || visited[idx] {
					continue
				}
				q := []pt{{x, y}}
				visited[idx] = true
				var comp []pixel
				minX, minY, maxX, maxY := x, y, x, y
				var sumX, sumY float64
				for len(q) > 0 {
					cur := q[0]
					q = q[1:]
					p := grid[cur.y*cols+cur.x]
					comp = append(comp, p)
					sumX += float64(cur.x)
					sumY += float64(cur.y)
					if cur.x < minX {
						minX = cur.x
					}
					if cur.y < minY {
						minY = cur.y
					}
					if cur.x > maxX {
						maxX = cur.x
					}
					if cur.y > maxY {
						maxY = cur.y
					}
					for _, dxy := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
						nx, ny := cur.x+dxy[0], cur.y+dxy[1]
						if nx < 0 || ny < 0 || nx >= cols || ny >= rows {
							continue
						}
						nidx := ny*cols + nx
						if fgMask[nidx] && !visited[nidx] {
							visited[nidx] = true
							q = append(q, pt{nx, ny})
						}
					}
				}
				if len(comp) < minRegionCells {
					continue
				}
				mc := meanColor(comp)
				compBox := [4]int{minX, minY, maxX, maxY}
				compAreaBox := float64((maxX - minX + 1) * (maxY - minY + 1))
				compFill := 0.0
				if compAreaBox > 0 {
					compFill = float64(len(comp)) / compAreaBox
				}
				compPerim := 0
				for _, cp := range comp {
					if cp.x == 0 || !fgMask[cp.y*cols+(cp.x-1)] ||
						cp.x == cols-1 || !fgMask[cp.y*cols+(cp.x+1)] ||
						cp.y == 0 || !fgMask[(cp.y-1)*cols+cp.x] ||
						cp.y == rows-1 || !fgMask[(cp.y+1)*cols+cp.x] {
						compPerim++
					}
				}
				compCirc := 0.0
				if compPerim > 0 {
					compCirc = (4 * math.Pi * float64(len(comp))) / float64(compPerim*compPerim)
				}
				regions = append(regions, VisualRegion{
					Area:        len(comp),
					CX:          sumX / (float64(len(comp)) * float64(cols)),
					CY:          sumY / (float64(len(comp)) * float64(rows)),
					Fill:        compFill,
					Color:       colorWord(mc),
					Shape:       classifyContour(compBox, compFill, compCirc),
					Texture:     textureWord(comp),
					Circularity: compCirc,
					HSVHist:     computeHSVHist(comp),
					Box:         compBox,
				})
			}
		}
	}
	sort.Slice(regions, func(i, j int) bool {
		if regions[i].Area != regions[j].Area {
			return regions[i].Area > regions[j].Area
		}
		return regions[i].CX < regions[j].CX
	})
	if len(regions) > maxReportedRegions {
		regions = regions[:maxReportedRegions]
	}
	desc.Regions = regions
	desc.SpatialLayout = classifySpatialLayout(regions)
	return desc
}

func hsvHueBin(h float64) int {
	switch {
	case h >= 345 || h < 15:
		return 0 // red
	case h < 45:
		return 1 // orange
	case h < 70:
		return 2 // yellow
	case h < 155:
		return 3 // green
	case h < 195:
		return 4 // cyan
	case h < 255:
		return 5 // blue
	case h < 300:
		return 6 // purple
	default:
		return 7 // pink
	}
}

func classifyContour(box [4]int, fill, circularity float64) string {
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
	case fill >= visionSquareCap:
		return "square"
	case fill >= visionRoundFill && circularity >= 0.65:
		return "round"
	case fill >= 0.40 && fill < visionRoundFill:
		return "triangular"
	default:
		return "irregular"
	}
}

func classifySpatialLayout(regions []VisualRegion) string {
	switch len(regions) {
	case 0:
		return ""
	case 1:
		r := regions[0]
		switch {
		case r.CX < 0.35:
			return "left"
		case r.CX > 0.65:
			return "right"
		case r.CY < 0.35:
			return "top"
		case r.CY > 0.65:
			return "bottom"
		default:
			return "centered"
		}
	case 2:
		dx := math.Abs(regions[0].CX - regions[1].CX)
		dy := math.Abs(regions[0].CY - regions[1].CY)
		if dx >= dy {
			return "side_by_side"
		}
		return "stacked"
	default:
		return "scattered"
	}
}

// visualFeatureWeights maps a sighting's classical CV descriptors to
// interpretable feature names and strengths for direct storage as RelFeature
// edges on the perceived fragment.
func appendVisualChromaAndGeom(feats map[string]float64, hist [12]float64, fill, aspect float64) {
	hueBins := 0
	for i, name := range hsvBinNames {
		if w := hist[i]; w >= hsvFeatureThreshold {
			feats["vis:hue:"+name] = w
			hueBins++
		}
	}
	if hist[8] >= 0.35 {
		feats["vis:tone:dark"] = hist[8]
	}
	if hist[10] >= 0.35 {
		feats["vis:tone:bright"] = hist[10]
	}
	if hist[11] >= 0.35 {
		feats["vis:tone:vivid"] = hist[11]
	}
	achrom := hist[8] + hist[9] + hist[10]
	switch {
	case hueBins >= 2:
		feats["vis:chroma:multi"] = 0.8
	case hueBins == 1:
		feats["vis:chroma:mono"] = 0.75
	case achrom >= 0.65:
		feats["vis:chroma:achromatic"] = 0.8
	}
	if fill >= 0.72 {
		feats["vis:fill:compact"] = 0.75
	} else if fill > 0 && fill < 0.56 {
		feats["vis:fill:open"] = 0.8
	}
	if aspect > 0 {
		switch {
		case aspect <= 1.0/1.35:
			feats["vis:aspect:tall"] = 0.75
		case aspect >= 1.35:
			feats["vis:aspect:wide"] = 0.75
		default:
			feats["vis:aspect:balanced"] = 0.7
		}
	}
}

func (s sighting) visualFeatureWeights() map[string]float64 {
	feats := map[string]float64{}
	if col := colorWord(s.color); col != "" {
		feats["vis:color:"+col] = 0.9
	}
	appendVisualChromaAndGeom(feats, s.cv.HSVHist, s.fill, s.aspect)
	if s.cv.ContourKind != "" {
		feats["vis:shape:"+s.cv.ContourKind] = 0.85
	} else if s.shape != "" {
		feats["vis:shape:"+s.shape] = 0.85
	}
	if s.cv.EdgeBand != "" {
		feats["vis:edge:"+s.cv.EdgeBand] = 0.7
	}
	if s.texture != "" {
		feats["vis:texture:"+s.texture] = 0.8
	} else {
		feats["vis:texture:plain"] = 0.5
	}
	if len(s.cv.Regions) == 1 {
		feats["vis:regions:single"] = 0.7
	} else if len(s.cv.Regions) > 1 {
		feats["vis:regions:multi"] = 0.8
	}
	if s.cv.SpatialLayout != "" {
		feats["vis:spatial:"+s.cv.SpatialLayout] = 0.75
	}
	if s.cv.MotionBand != "" {
		feats["vis:motion:"+s.cv.MotionBand] = 0.75
	}
	for _, ev := range s.cv.MotionEvents {
		feats["vis:event:"+ev] = 0.8
	}
	if len(s.cv.Regions) > 1 {
		for _, r := range s.cv.Regions {
			if r.Color != "" {
				feats["vis:region:"+r.Color] = 0.7
			}
		}
	}
	return feats
}

// visualFeatureWeights maps a single segmented VisualRegion's descriptors into
// the same intrinsic vis:* feature vocabulary used by single-object sightings,
// allowing region-named objects and whole-frame objects to match each other.
func (r VisualRegion) visualFeatureWeights() map[string]float64 {
	feats := map[string]float64{}
	if r.Color != "" {
		feats["vis:color:"+r.Color] = 0.9
	}
	bw := float64(r.Box[2]-r.Box[0]) + 1
	bh := float64(r.Box[3]-r.Box[1]) + 1
	aspect := 0.0
	if bw > 0 && bh > 0 {
		aspect = bw / bh
	}
	appendVisualChromaAndGeom(feats, r.HSVHist, r.Fill, aspect)
	if r.Shape != "" {
		feats["vis:shape:"+r.Shape] = 0.85
	}
	if r.Texture != "" {
		feats["vis:texture:"+r.Texture] = 0.8
	} else {
		feats["vis:texture:plain"] = 0.5
	}
	return feats
}

// intrinsicVisualFeatures strips scene-incidental layout, region-count, and
// motion features so object prototype matching generalizes across framing,
// angles, and multi-object scenes.
func intrinsicVisualFeatures(feats map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(feats))
	for k, w := range feats {
		if strings.HasPrefix(k, "vis:spatial:") || strings.HasPrefix(k, "vis:regions:") ||
			strings.HasPrefix(k, "vis:motion:") || strings.HasPrefix(k, "vis:event:") ||
			strings.HasPrefix(k, "vis:region:") {
			continue
		}
		out[k] = w
	}
	return out
}

func (s sighting) featureList() []string {
	feats := s.visualFeatureWeights()
	names := make([]string, 0, len(feats))
	for k := range feats {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// attachVisualFeatures stores a sighting's classical CV descriptors directly
// as interpretable KindFeature nodes linked to fragmentID via RelFeature, tags
// the moment as EpistemicObserved, and updates the daemon's previous frame
// buffer for motion detection.
func (d *Daemon) attachVisualFeatures(fragmentID uint64, s sighting) {
	if len(s.cv.LumGrid) > 0 {
		d.lastVisionLum = s.cv.LumGrid
	}
	if fragmentID == 0 {
		return
	}
	d.tagEpistemicKind(fragmentID, EpistemicObserved)
	feats := s.visualFeatureWeights()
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
