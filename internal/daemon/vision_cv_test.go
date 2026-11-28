package daemon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"golem/internal/memory"
	"golem/wire"
)

func twoRegionPNG(t *testing.T, shiftRight int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	white := color.RGBA{250, 250, 250, 255}
	red := color.RGBA{220, 30, 30, 255}
	blue := color.RGBA{30, 70, 220, 255}
	for y := 0; y < 160; y++ {
		for x := 0; x < 160; x++ {
			img.Set(x, y, white)
		}
	}
	// Left red disc.
	cx, cy, r := 45+shiftRight, 80, 25
	for y := 0; y < 160; y++ {
		for x := 0; x < 160; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= r*r {
				img.Set(x, y, red)
			}
		}
	}
	// Right blue square.
	for y := 55; y <= 105; y++ {
		for x := 95; x <= 145; x++ {
			img.Set(x, y, blue)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestVisionCVExtractsHSVEdgesContoursRegionsAndMotion(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	// 1. Single round red disc vs solid green square contour classification.
	disc := discPNG(t, 160, 160, 80, 80, 50, color.RGBA{210, 30, 30, 255})
	sDisc, ok := d.measure(disc)
	if !ok {
		t.Fatal("disc image should decode")
	}
	if sDisc.cv.ContourKind != "round" {
		t.Fatalf("disc ContourKind = %q, want round (circularity=%.2f)", sDisc.cv.ContourKind, sDisc.cv.Circularity)
	}
	if sDisc.cv.EdgeDensity <= 0 || sDisc.cv.SpatialLayout != "centered" {
		t.Fatalf("unexpected disc CV descriptors: edge=%.3f layout=%q", sDisc.cv.EdgeDensity, sDisc.cv.SpatialLayout)
	}

	sq := rectPNG(t, 160, 160, 40, 40, 120, 120, color.RGBA{30, 180, 50, 255})
	sSq, ok := d.measure(sq)
	if !ok {
		t.Fatal("square image should decode")
	}
	if sSq.cv.ContourKind != "square" {
		t.Fatalf("square ContourKind = %q, want square", sSq.cv.ContourKind)
	}

	// 2. Multi-region scene: red disc left + blue square right.
	frame1 := twoRegionPNG(t, 0)
	resp1, _, _ := d.handle(wire.Request{Cmd: "see", Media: frame1}, nil)
	if !resp1.OK || resp1.Observe == nil || resp1.Observe.FragmentID == 0 {
		t.Fatalf("see frame1 failed: %+v", resp1)
	}
	if kind := d.epistemicKindOf(resp1.Observe.FragmentID); kind != EpistemicObserved {
		t.Fatalf("seen moment should be tagged %q, got %q", EpistemicObserved, kind)
	}

	// Verify interpretable RelFeature graph nodes were attached directly.
	featEdges, err := s.LinksFromRel([]uint64{resp1.Observe.FragmentID}, memory.RelFeature)
	if err != nil || len(featEdges) == 0 {
		t.Fatalf("expected RelFeature edges on seen moment, got %d (err=%v)", len(featEdges), err)
	}
	fIDs := make([]uint64, 0, len(featEdges))
	for _, e := range featEdges {
		fIDs = append(fIDs, e.To)
	}
	fNodes, err := s.FragmentsByIDs(fIDs)
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, f := range fNodes {
		have[f.Template] = true
	}
	for _, want := range []string{"vis:hue:red", "vis:hue:blue", "vis:regions:multi", "vis:spatial:side_by_side"} {
		if !have[want] {
			t.Fatalf("missing expected visual graph feature %q in %v", want, have)
		}
	}

	// 3. Frame-diff motion detection: identical frame -> static; shifted frame -> motion.
	sStatic, ok := d.measure(frame1)
	if !ok || sStatic.cv.MotionBand != "static" {
		t.Fatalf("identical frame should report static motion, got band=%q delta=%.4f", sStatic.cv.MotionBand, sStatic.cv.FrameDelta)
	}

	// Full-frame shift from white/colored scene to dark-filled rectangle triggers major motion.
	frameDark := rectPNG(t, 160, 160, 5, 5, 155, 155, color.RGBA{20, 20, 20, 255})
	sMoved, ok := d.measure(frameDark)
	if !ok || sMoved.cv.MotionBand != "major" {
		t.Fatalf("large scene change should report major motion, got band=%q delta=%.4f", sMoved.cv.MotionBand, sMoved.cv.FrameDelta)
	}
}
