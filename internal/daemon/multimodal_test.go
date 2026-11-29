package daemon

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"strings"
	"testing"

	"golem/internal/memory"
	"golem/internal/senses"
	"golem/wire"
)

func synthSineWAV(freq, amp, durSec float64, sampleRate int) []byte {
	n := int(durSec * float64(sampleRate))
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(sampleRate)
		samples[i] = amp * math.Sin(2*math.Pi*freq*t)
	}
	return EncodeWAV16(samples, sampleRate)
}

func synthPercussiveWAV(sampleRate int) []byte {
	n := int(0.4 * float64(sampleRate))
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		t := float64(i) / float64(sampleRate)
		env := math.Exp(-t * 45.0)
		samples[i] = 0.9 * env * math.Sin(2*math.Pi*880*t)
	}
	return EncodeWAV16(samples, sampleRate)
}

func synthNoiseWAV(sampleRate int) []byte {
	rng := rand.New(rand.NewSource(7))
	n := int(0.5 * float64(sampleRate))
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		samples[i] = 0.35 * (2*rng.Float64() - 1)
	}
	return EncodeWAV16(samples, sampleRate)
}

func synthBoxPNG(w, h, x0, y0, x1, y1 int, col color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{255, 255, 255, 255}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := bg
			if x >= x0 && x < x1 && y >= y0 && y < y1 {
				c = col
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestHearingDSPDescriptors(t *testing.T) {
	// 1. High tonal sine (1000 Hz, loud steady).
	highWAV := synthSineWAV(1000, 0.5, 0.5, 16000)
	samples, sr, err := DecodeWAV(highWAV)
	if err != nil || sr != 16000 || len(samples) != 8000 {
		t.Fatalf("DecodeWAV high sine failed: err=%v sr=%d n=%d", err, sr, len(samples))
	}
	hd := ExtractAcousticDescriptors(samples, sr)
	if hd.LoudnessBand != "loud" || hd.QualityBand != "tonal" || hd.PitchBand != "high" || hd.EnvelopeBand != "steady" {
		t.Fatalf("unexpected high sine descriptors: %+v", hd)
	}
	if math.Abs(hd.PitchHz-1000) > 40 {
		t.Fatalf("expected pitch near 1000Hz, got %.1fHz", hd.PitchHz)
	}

	// 2. Low dark sine (120 Hz, quiet steady).
	lowWAV := synthSineWAV(120, 0.03, 0.5, 16000)
	samples, sr, err = DecodeWAV(lowWAV)
	if err != nil {
		t.Fatal(err)
	}
	ld := ExtractAcousticDescriptors(samples, sr)
	if ld.LoudnessBand != "quiet" || ld.PitchBand != "low" || ld.TimbreBand != "dark" || ld.QualityBand != "tonal" {
		t.Fatalf("unexpected low sine descriptors: %+v", ld)
	}

	// 3. Percussive impulse burst.
	percWAV := synthPercussiveWAV(16000)
	samples, sr, err = DecodeWAV(percWAV)
	if err != nil {
		t.Fatal(err)
	}
	pd := ExtractAcousticDescriptors(samples, sr)
	if pd.EnvelopeBand != "percussive" {
		t.Fatalf("expected percussive envelope, got %+v", pd)
	}

	// 4. Broadband noise.
	noiseWAV := synthNoiseWAV(16000)
	samples, sr, err = DecodeWAV(noiseWAV)
	if err != nil {
		t.Fatal(err)
	}
	nd := ExtractAcousticDescriptors(samples, sr)
	if nd.QualityBand != "noisy" {
		t.Fatalf("expected noisy quality, got %+v", nd)
	}
}

func TestHearWireOstensiveNamingAndRecognition(t *testing.T) {
	d, s := testDaemon(t)
	chime := synthSineWAV(1000, 0.5, 0.5, 16000)

	// Hear the sound first via the wire "hear" command.
	resp, _, _ := d.handle(wire.Request{
		Cmd:     "hear",
		Channel: "hearing:mic",
		Media:   chime,
		Mime:    "audio/wav",
	}, nil)
	if !resp.OK || !strings.HasPrefix(resp.Say, "I hear ") || resp.Percept == nil {
		t.Fatalf("unexpected hear response: %+v", resp)
	}
	if len(resp.Percept.Features) == 0 {
		t.Fatalf("expected acoustic features on Percept, got %+v", resp.Percept)
	}
	if resp.Observe == nil || resp.Observe.FragmentID == 0 {
		t.Fatalf("expected stored audio fragment id")
	}
	// Verify KindFeature edges attached in memory.
	fEdges, err := s.LinksFromRel([]uint64{resp.Observe.FragmentID}, memory.RelFeature)
	if err != nil || len(fEdges) == 0 {
		t.Fatalf("expected RelFeature edges on heard fragment, got %v err=%v", fEdges, err)
	}

	// Name the freshly heard sound ostensively in conversation.
	tellResp, _, _ := d.handle(wire.Request{
		Cmd:     "tell",
		Content: "that sound is a chime",
	}, nil)
	if !tellResp.OK || !strings.Contains(strings.ToLower(tellResp.Say), "chime") {
		t.Fatalf("expected ostensive sound naming confirmation, got %+v", tellResp)
	}
}

func TestMultimodalVideoMotionAndAudioChat(t *testing.T) {
	d, s := testDaemon(t)
	red := color.RGBA{220, 30, 30, 255}
	// Frame 1: small red box on left. Frame 2: larger red box shifted right.
	frame1 := synthBoxPNG(64, 64, 6, 22, 18, 34, red)
	frame2 := synthBoxPNG(64, 64, 34, 16, 56, 38, red)
	audio := synthSineWAV(900, 0.45, 0.4, 16000)

	resp, _, _ := d.handle(wire.Request{
		Cmd:     "tell",
		Content: "what happened?",
		Frames: []wire.MediaPart{
			{Kind: "image", Channel: "vision:video", Mime: "image/png", Data: frame1},
			{Kind: "image", Channel: "vision:video", Mime: "image/png", Data: frame2},
			{Kind: "audio", Channel: "hearing:video", Mime: "audio/wav", Data: audio},
		},
	}, nil)
	if !resp.OK || resp.Percept == nil {
		t.Fatalf("multimodal tell failed: %+v", resp)
	}
	if resp.Percept.FrameCount != 2 {
		t.Fatalf("expected FrameCount=2, got %d", resp.Percept.FrameCount)
	}
	joinedMotion := strings.Join(resp.Percept.MotionEvents, ",")
	if !strings.Contains(joinedMotion, "moved_right") || !strings.Contains(joinedMotion, "approaching") {
		t.Fatalf("expected moved_right and approaching in motion events, got %v", resp.Percept.MotionEvents)
	}
	if resp.Percept.AudioSummary == "" {
		t.Fatalf("expected audio summary on video+audio percept, got %+v", resp.Percept)
	}
	if !strings.Contains(resp.Say, "I see ") || !strings.Contains(resp.Say, "I hear ") || !strings.Contains(resp.Say, "moved right") {
		t.Fatalf("expected combined sight+motion+sound reply, got %q", resp.Say)
	}

	// Verify temporal successor link exists between consecutive video frames.
	tr := d.visionTracks["vision:video"]
	succTo, err := s.LinksToRel([]uint64{tr.fragID}, memory.RelSuccessor)
	if err != nil || len(succTo) == 0 {
		t.Fatalf("expected RelSuccessor link into second video frame #%d, got %v err=%v", tr.fragID, succTo, err)
	}

	// Verify senses wire command returns registry snapshot cleanly.
	d.senses = senses.NewRegistry()
	d.senses.Register(senses.NewAPISense(senses.APISenseSpec{Name: "status", Channel: "api:status", URL: "http://127.0.0.1:1"}))
	sResp, _, _ := d.handle(wire.Request{Cmd: "senses"}, nil)
	if !sResp.OK || len(sResp.Senses) != 1 || sResp.Senses[0].Name != "status" {
		t.Fatalf("unexpected senses wire response: %+v", sResp)
	}
}
