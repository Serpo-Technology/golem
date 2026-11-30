package daemon

import (
	"image/color"
	"strings"
	"testing"

	"golem/wire"
)

func TestSemanticPerceptualComprehensionAndOstensiveVisualLearning(t *testing.T) {
	d, _ := testDaemon(t)
	orange := color.RGBA{235, 130, 20, 255}
	// Tall orange pear-like box on white background.
	pearImg1 := synthBoxPNG(64, 64, 22, 8, 42, 56, orange)
	pearImg2 := synthBoxPNG(64, 64, 20, 10, 40, 54, orange)

	// 1. Paraphrased visual question WITH attached image ("what do you see here?").
	resp, _, _ := d.handle(wire.Request{
		Cmd:     "tell",
		Content: "what do you see here?",
		Frames: []wire.MediaPart{
			{Kind: "image", Channel: "vision", Mime: "image/png", Data: pearImg1},
		},
	}, nil)
	if !resp.OK || !strings.HasPrefix(resp.Say, "I see ") || !strings.Contains(strings.ToLower(resp.Say), "orange") {
		t.Fatalf("paraphrased 'what do you see here?' should describe image, got %q", resp.Say)
	}

	// 2. Further paraphrases and Turkish visual comprehension.
	if got := say(t, d, "can you describe this picture?").Say; !strings.HasPrefix(got, "I see ") {
		t.Fatalf("describe paraphrase failed: %q", got)
	}
	if got := sayLang(t, d, "tr", "burada ne görüyorsun?").Say; !strings.Contains(strings.ToLower(got), "görüyorum") || !strings.Contains(strings.ToLower(got), "turuncu") {
		t.Fatalf("Turkish visual comprehension failed: %q", got)
	}

	// 3. Attribute questions about the freshly seen image.
	if got := say(t, d, "what colour is this?").Say; !strings.Contains(strings.ToLower(got), "orange") {
		t.Fatalf("colour attribute question failed: %q", got)
	}
	if got := say(t, d, "what shape is it?").Say; !strings.Contains(strings.ToLower(got), "tall") {
		t.Fatalf("shape attribute question failed: %q", got)
	}
	if got := sayLang(t, d, "tr", "bu ne renk?").Say; !strings.Contains(strings.ToLower(got), "turuncu") {
		t.Fatalf("Turkish colour attribute question failed: %q", got)
	}

	// 4. Polar identity check before teaching -> calibrated uncertainty, not false Yes.
	if got := say(t, d, "is this a pear?").Say; !strings.Contains(strings.ToLower(got), "not sure") {
		t.Fatalf("unrecognized object should admit uncertainty, got %q", got)
	}
	if got := say(t, d, "is this orange?").Say; !strings.HasPrefix(got, "Yes") {
		t.Fatalf("colour polar check should answer Yes, got %q", got)
	}

	// 5. Live ostensive object teaching ("this is a pear") binds visual features to pear.
	if got := say(t, d, "this is a pear").Say; !strings.Contains(strings.ToLower(got), "pear") {
		t.Fatalf("ostensive visual naming failed: %q", got)
	}

	// 6. Showing a second similar pear image now recognizes pear automatically!
	resp2, _, _ := d.handle(wire.Request{
		Cmd:     "tell",
		Content: "what is in this photo?",
		Frames: []wire.MediaPart{
			{Kind: "image", Channel: "vision", Mime: "image/png", Data: pearImg2},
		},
	}, nil)
	if !resp2.OK || !strings.Contains(strings.ToLower(resp2.Say), "looks like a pear") {
		t.Fatalf("second pear image should recognize pear via visual features, got %q", resp2.Say)
	}
	if got := say(t, d, "is this a pear?").Say; !strings.HasPrefix(got, "Probably") || !strings.Contains(strings.ToLower(got), "pear") {
		t.Fatalf("recognized pear should answer Probably on polar check, got %q", got)
	}
}

func TestUnknownFilterNeverEchoesKnownClauseBoilerplate(t *testing.T) {
	d, _ := testDaemon(t)
	// With NO image seen, asking "what do you see here?" must NEVER reply
	// "I do not know you see here yet."
	if got := say(t, d, "what do you see here?").Say; strings.Contains(strings.ToLower(got), "you see here") {
		t.Fatalf("must not echo known clause boilerplate as unknown noun: %q", got)
	}
	// Genuine unknown words still invite teaching cleanly.
	if got := say(t, d, "what is flibber?").Say; got != "I do not know flibber yet. Tell me, if you know." {
		t.Fatalf("genuine unknown word should still invite teaching, got %q", got)
	}
}
