package daemon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"golem/wire"
)

func synthTwoObjectScenePNG(t *testing.T, leftDisc bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 160, 160))
	white := color.RGBA{252, 252, 252, 255}
	red := color.RGBA{215, 30, 30, 255}
	orange := color.RGBA{235, 130, 20, 255}
	for y := 0; y < 160; y++ {
		for x := 0; x < 160; x++ {
			img.SetRGBA(x, y, white)
		}
	}
	discCX, boxX0, boxX1 := 42, 102, 136
	if !leftDisc {
		discCX, boxX0, boxX1 = 118, 24, 58
	}
	// Round red disc (radius 24).
	for y := 0; y < 160; y++ {
		for x := 0; x < 160; x++ {
			dx, dy := x-discCX, y-80
			if dx*dx+dy*dy <= 24*24 {
				img.SetRGBA(x, y, red)
			}
		}
	}
	// Tall orange box (34x96).
	for y := 32; y < 128; y++ {
		for x := boxX0; x < boxX1; x++ {
			img.SetRGBA(x, y, orange)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMultiExemplarVisualRecognitionAcrossLightingAndPosition(t *testing.T) {
	d, _ := testDaemon(t)
	brightOrange := color.RGBA{235, 130, 20, 255}
	dimOrange := color.RGBA{185, 102, 18, 255}
	red := color.RGBA{215, 30, 30, 255}
	green := color.RGBA{30, 175, 50, 255}

	// Exemplar 1: centered bright orange tall pear.
	pear1 := synthBoxPNG(120, 120, 44, 16, 76, 104, brightOrange)
	d.handle(wire.Request{Cmd: "see", Media: pear1}, nil)
	if got := say(t, d, "this is a pear").Say; !strings.Contains(strings.ToLower(got), "pear") {
		t.Fatalf("first pear naming failed: %q", got)
	}

	// Exemplar 2: slightly dimmer orange tall pear reinforces the same concept.
	pear2 := synthBoxPNG(120, 120, 42, 18, 74, 102, dimOrange)
	d.handle(wire.Request{Cmd: "see", Media: pear2}, nil)
	if got := say(t, d, "this is a pear").Say; !strings.Contains(strings.ToLower(got), "pear") {
		t.Fatalf("second pear naming failed: %q", got)
	}

	// Teach a contrasting category: round red apple.
	apple1 := discPNG(t, 120, 120, 60, 60, 34, red)
	d.handle(wire.Request{Cmd: "see", Media: apple1}, nil)
	if got := say(t, d, "this is an apple").Say; !strings.Contains(strings.ToLower(got), "apple") {
		t.Fatalf("apple naming failed: %q", got)
	}

	// Unseen shifted orange tall pear (on the left edge -> different spatial layout)
	// must still recognize pear via intrinsic vis:* cosine similarity.
	pearShifted := synthBoxPNG(120, 120, 8, 16, 40, 104, brightOrange)
	resp, _, _ := d.handle(wire.Request{Cmd: "see", Media: pearShifted}, nil)
	if !resp.OK || !strings.Contains(strings.ToLower(resp.Say), "looks like a pear") {
		t.Fatalf("shifted unseen pear should recognize pear, got %q", resp.Say)
	}

	// Unseen green square must NOT falsely recognize either pear or apple.
	greenSq := rectPNG(t, 120, 120, 30, 30, 90, 90, green)
	respG, _, _ := d.handle(wire.Request{Cmd: "see", Media: greenSq}, nil)
	lowG := strings.ToLower(respG.Say)
	if strings.Contains(lowG, "pear") || strings.Contains(lowG, "apple") {
		t.Fatalf("unseen green square must not falsely recognize pear or apple, got %q", respG.Say)
	}
}

func TestMultiExemplarAcousticRecognitionAcrossVolume(t *testing.T) {
	d, _ := testDaemon(t)

	// Teach "chime" from two loud high tonal sine exemplars.
	chime1 := synthSineWAV(1000, 0.50, 0.45, 16000)
	d.handle(wire.Request{Cmd: "hear", Media: chime1, Mime: "audio/wav"}, nil)
	if got := say(t, d, "that sound is a chime").Say; !strings.Contains(strings.ToLower(got), "chime") {
		t.Fatalf("first chime naming failed: %q", got)
	}
	chime2 := synthSineWAV(980, 0.45, 0.45, 16000)
	d.handle(wire.Request{Cmd: "hear", Media: chime2, Mime: "audio/wav"}, nil)
	if got := say(t, d, "this is a chime").Say; !strings.Contains(strings.ToLower(got), "chime") {
		t.Fatalf("second deictic chime naming failed: %q", got)
	}

	// Teach a contrasting low dark hum.
	hum1 := synthSineWAV(130, 0.30, 0.45, 16000)
	d.handle(wire.Request{Cmd: "hear", Media: hum1, Mime: "audio/wav"}, nil)
	if got := say(t, d, "that sound is a hum").Say; !strings.Contains(strings.ToLower(got), "hum") {
		t.Fatalf("hum naming failed: %q", got)
	}

	// Unseen QUIETER high chime (different loudness band!) must still match chime.
	chimeQuiet := synthSineWAV(1020, 0.04, 0.45, 16000)
	resp, _, _ := d.handle(wire.Request{Cmd: "hear", Media: chimeQuiet, Mime: "audio/wav"}, nil)
	if !resp.OK || !strings.Contains(strings.ToLower(resp.Say), "sounds like a chime") {
		t.Fatalf("quiet chime should recognize chime via aud:* cosine matching, got %q", resp.Say)
	}

	// Broadband noise must NOT falsely recognize chime or hum.
	noise := synthNoiseWAV(16000)
	respN, _, _ := d.handle(wire.Request{Cmd: "hear", Media: noise, Mime: "audio/wav"}, nil)
	lowN := strings.ToLower(respN.Say)
	if strings.Contains(lowN, "chime") || strings.Contains(lowN, "hum") {
		t.Fatalf("broadband noise must not falsely match chime or hum, got %q", respN.Say)
	}
}

func TestMultiRegionSpatialQueriesAndRegionOstensiveNaming(t *testing.T) {
	d, _ := testDaemon(t)

	// Scene 1: round red disc on the LEFT, tall orange box on the RIGHT.
	scene1 := synthTwoObjectScenePNG(t, true)
	resp, _, _ := d.handle(wire.Request{Cmd: "see", Media: scene1}, nil)
	if !resp.OK {
		t.Fatalf("see scene1 failed: %+v", resp)
	}

	// 1. Object counting in EN and TR.
	if got := say(t, d, "how many objects do you see?").Say; got != "I see 2 objects." {
		t.Fatalf("EN object count failed: %q", got)
	}
	if got := sayLang(t, d, "tr", "kaç nesne görüyorsun?").Say; got != "2 nesne görüyorum." {
		t.Fatalf("TR object count failed: %q", got)
	}

	// 2. Positional spatial queries before naming.
	if got := say(t, d, "what is on the left?").Say; !strings.Contains(strings.ToLower(got), "red") {
		t.Fatalf("EN left region query should see red shape: %q", got)
	}
	if got := sayLang(t, d, "tr", "soldaki ne?").Say; !strings.Contains(strings.ToLower(got), "kırmızı") {
		t.Fatalf("TR left region query should see red shape: %q", got)
	}
	if got := say(t, d, "what is on the right?").Say; !strings.Contains(strings.ToLower(got), "orange") {
		t.Fatalf("EN right region query should see orange shape: %q", got)
	}

	// 3. Region-targeted ostensive naming (EN left -> apple, TR right -> armut).
	if got := say(t, d, "the one on the left is an apple").Say; !strings.Contains(strings.ToLower(got), "apple") {
		t.Fatalf("EN left region naming failed: %q", got)
	}
	if got := sayLang(t, d, "tr", "sağdaki bir armut").Say; !strings.Contains(strings.ToLower(got), "armut") {
		t.Fatalf("TR right region naming failed: %q", got)
	}

	// 4. Scene 2: SWAPPED positions (tall orange pear now on LEFT, round red apple on RIGHT).
	scene2 := synthTwoObjectScenePNG(t, false)
	resp2, _, _ := d.handle(wire.Request{Cmd: "see", Media: scene2}, nil)
	if !resp2.OK {
		t.Fatalf("see scene2 failed: %+v", resp2)
	}
	if got := sayLang(t, d, "tr", "soldaki ne?").Say; !strings.Contains(strings.ToLower(got), "armut") {
		t.Fatalf("swapped scene left region should recognize armut: %q", got)
	}
	if got := say(t, d, "what is on the right?").Say; !strings.Contains(strings.ToLower(got), "apple") {
		t.Fatalf("swapped scene right region should recognize apple: %q", got)
	}
	if got := say(t, d, "what is next to the apple?").Say; !strings.Contains(strings.ToLower(got), "orange") || !strings.Contains(strings.ToLower(got), "armut") {
		t.Fatalf("relative 'next to the apple' query failed: %q", got)
	}
	if got := say(t, d, "what is to the right of the armut?").Say; !strings.Contains(strings.ToLower(got), "apple") {
		t.Fatalf("relative 'to the right of the armut' query failed: %q", got)
	}
}
