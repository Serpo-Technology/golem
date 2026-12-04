package daemon

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golem/internal/config"
	"golem/internal/events"
	"golem/internal/memory"
	"golem/wire"
)

// golem voice flips the runtime switch, picks the preferred voice, and
// persists both to the config so a restart agrees with the menu. Speaking is
// emit-only now: a sample is a say event for an external speaker to render,
// not a subprocess the brain runs.
func TestVoiceControl(t *testing.T) {
	d, _ := testDaemon(t)
	d.home = t.TempDir()
	log, err := events.Open(d.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	d.events = log
	saidSamples := func() int {
		raw, _ := os.ReadFile(filepath.Join(d.home, "events.jsonl"))
		return strings.Count(string(raw), `"ev":"say"`)
	}

	resp := d.handleVoice(wire.Request{Arg: "status"})
	if !resp.OK || resp.Voice == nil || resp.Voice.Enabled {
		t.Fatalf("voice should start off: %+v", resp)
	}

	if resp = d.handleVoice(wire.Request{Arg: "on"}); !resp.OK || !resp.Voice.Enabled {
		t.Fatalf("voice on failed: %+v", resp)
	}
	if cfg, err := config.Load(d.home); err != nil || !cfg.Channels.Voice {
		t.Fatalf("voice on did not persist: %v %+v", err, cfg.Channels)
	}

	// Choosing a voice while on emits one say event (the sample), not a process.
	if resp = d.handleVoice(wire.Request{Arg: "use", Content: "Yelda"}); !resp.OK || resp.Voice.Name != "Yelda" {
		t.Fatalf("voice use failed: %+v", resp)
	}
	if saidSamples() != 1 {
		t.Fatalf("choosing a voice while on should emit one say event, got %d", saidSamples())
	}
	if cfg, _ := config.Load(d.home); cfg.Channels.VoiceName != "Yelda" {
		t.Fatal("voice name did not persist")
	}

	// An empty name returns to the default; a malformed one is refused.
	if resp = d.handleVoice(wire.Request{Arg: "use", Content: ""}); !resp.OK || resp.Voice.Name != "" {
		t.Fatalf("clearing the voice name failed: %+v", resp)
	}
	if resp = d.handleVoice(wire.Request{Arg: "use", Content: "a\nb"}); resp.Error == "" {
		t.Fatal("a control character in a voice name must be refused")
	}

	// Off, speaking emits nothing.
	if resp = d.handleVoice(wire.Request{Arg: "off"}); !resp.OK || resp.Voice.Enabled {
		t.Fatalf("voice off failed: %+v", resp)
	}
	before := saidSamples()
	d.speak("this should be silent")
	if saidSamples() != before {
		t.Fatal("a muted voice must not emit a say event")
	}
	if cfg, _ := config.Load(d.home); cfg.Channels.Voice {
		t.Fatal("voice off did not persist")
	}
	if resp = d.handleVoice(wire.Request{Arg: "louder"}); resp.Error == "" {
		t.Fatal("an unknown subcommand must be refused")
	}
}

func TestVoiceChannelsSeparateSpeechThoughtAndPercept(t *testing.T) {
	d, _ := testDaemon(t)
	d.home = t.TempDir()
	log, err := events.Open(d.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	d.events = log
	d.voiceOn = true

	d.speak("Direct answer.")
	d.sayLine("I was thinking: quiet topic")
	d.speakOn("percept", "I see a tall gray form.")

	raw, err := os.ReadFile(filepath.Join(d.home, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	if !strings.Contains(s, `"channel":"speech"`) || !strings.Contains(s, `"tpl":"Direct answer."`) {
		t.Fatalf("expected direct speech tagged with channel speech, got:\n%s", s)
	}
	if !strings.Contains(s, `"channel":"thought"`) || !strings.Contains(s, `"tpl":"I was thinking: quiet topic"`) {
		t.Fatalf("expected inner thought tagged with channel thought, got:\n%s", s)
	}
	if !strings.Contains(s, `"channel":"percept"`) || !strings.Contains(s, `"tpl":"I see a tall gray form."`) {
		t.Fatalf("expected ambient percept tagged with channel percept, got:\n%s", s)
	}
}

func makeTestWAV(samples []int16, sampleRate int) []byte {
	var buf bytes.Buffer
	dataSize := uint32(len(samples) * 2)
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36)+dataSize)
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataSize)
	_ = binary.Write(&buf, binary.LittleEndian, samples)
	return buf.Bytes()
}

func TestEphemeralSeeAndHearSkipDiskMediaWrite(t *testing.T) {
	d, s := testDaemon(t)
	d.home = t.TempDir()
	ms, err := memory.OpenMediaStore(d.home)
	if err != nil {
		t.Fatal(err)
	}
	d.media = ms

	pngBytes, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC")
	if err != nil {
		t.Fatal(err)
	}
	seeRes, ok := d.seeFrameWithStorage("vision:camera", pngBytes, "en", "", false)
	if !ok || seeRes.FragID == 0 {
		t.Fatalf("expected ephemeral seeFrameWithStorage to encode fragment, got ok=%v frag=%d", ok, seeRes.FragID)
	}
	if _, _, has := s.Media(seeRes.FragID); has {
		t.Fatal("ephemeral vision frame should not record disk media reference")
	}

	wavBytes := makeTestWAV(make([]int16, 800), 16000)
	hearRes, err := d.hearClipWithStorage("hearing:mic", wavBytes, "audio/wav", "en", false)
	if err != nil || hearRes.FragID == 0 {
		t.Fatalf("expected ephemeral hearClipWithStorage to encode fragment: frag=%d err=%v", hearRes.FragID, err)
	}
	if _, _, has := s.Media(hearRes.FragID); has {
		t.Fatal("ephemeral hearing clip should not record disk media reference")
	}

	entries, err := os.ReadDir(filepath.Join(d.home, "media"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 media files written to disk for ephemeral stream percepts, got %d", len(entries))
	}
}

func TestRealizePerceptSkipsTautologicalSelfMatch(t *testing.T) {
	d, s := testDaemon(t)
	now := time.Now()

	selfVis := &memory.Fragment{Kind: memory.KindEpisodic, Channel: "vision", Content: "a tall gray spotted form", Weight: 0.5, Time: now}
	if _, err := s.Encode(selfVis); err != nil {
		t.Fatal(err)
	}
	gotSelfVis := d.realizeVisualPercept("en", sighting{}, "a tall gray spotted form", selfVis, nil)
	if strings.Contains(gotSelfVis, "It looks like") {
		t.Fatalf("expected self-caption match omitted, got %q", gotSelfVis)
	}

	namedVis := &memory.Fragment{Kind: memory.KindConcept, Channel: "tell", Content: "ball", Weight: 0.9, Time: now}
	if _, err := s.Encode(namedVis); err != nil {
		t.Fatal(err)
	}
	gotNamedVis := d.realizeVisualPercept("en", sighting{}, "a round red form", namedVis, nil)
	if !strings.Contains(gotNamedVis, "It looks like a ball.") {
		t.Fatalf("expected named visual recognition kept, got %q", gotNamedVis)
	}

	selfAud := &memory.Fragment{Kind: memory.KindEpisodic, Channel: "hearing", Content: "a quiet low warm tonal burst", Weight: 0.5, Time: now}
	if _, err := s.Encode(selfAud); err != nil {
		t.Fatal(err)
	}
	gotSelfAud := d.realizeAuditoryPercept("en", AcousticDescriptors{}, "a quiet low warm tonal burst", selfAud)
	if strings.Contains(gotSelfAud, "It sounds like") {
		t.Fatalf("expected auditory self-caption match omitted, got %q", gotSelfAud)
	}
}

func TestHabituatedAmbientPerceptSuppressesBroadcast(t *testing.T) {
	d, _ := testDaemon(t)
	d.home = t.TempDir()
	log, err := events.Open(d.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	d.events = log
	d.voiceOn = true

	tone := synthSineWAV(440, 0.25, 0.25, 16000)
	firstResp, _, _ := d.handle(wire.Request{
		Cmd:       "hear",
		Channel:   "hearing:mic",
		Media:     tone,
		Mime:      "audio/wav",
		Ephemeral: true,
	}, nil)
	if !firstResp.OK || firstResp.Observe == nil || firstResp.Observe.FragmentID == 0 {
		t.Fatalf("expected first ambient sound to encode, got %+v", firstResp)
	}
	if !strings.Contains(readEventFile(t, d.home), `"channel":"percept"`) {
		t.Fatalf("expected first ambient sound to broadcast percept")
	}

	// Immediate repeat is suppressed by repeat cooldown even when predictor is young.
	beforeRepeat := readEventFile(t, d.home)
	repResp, _, _ := d.handle(wire.Request{
		Cmd:       "hear",
		Channel:   "hearing:mic",
		Media:     tone,
		Mime:      "audio/wav",
		Ephemeral: true,
	}, nil)
	if !repResp.OK {
		t.Fatalf("repeat hear failed: %+v", repResp)
	}
	afterRepeat := readEventFile(t, d.home)
	if strings.Contains(afterRepeat[len(beforeRepeat):], `"channel":"percept"`) {
		t.Fatalf("immediate repeat must not broadcast percept, added:\n%s", afterRepeat[len(beforeRepeat):])
	}

	// After >=4 observations, low-surprise background sound remains suppressed even past cooldown.
	for i := 0; i < 4; i++ {
		_, _, _ = d.handle(wire.Request{
			Cmd:       "hear",
			Channel:   "hearing:mic",
			Media:     tone,
			Mime:      "audio/wav",
			Ephemeral: true,
		}, nil)
	}
	prev := d.lastPercept["hearing:mic"]
	prev.at = time.Now().Add(-ambientPerceptCooldown - time.Minute)
	d.lastPercept["hearing:mic"] = prev

	beforeHab := readEventFile(t, d.home)
	habResp, _, _ := d.handle(wire.Request{
		Cmd:       "hear",
		Channel:   "hearing:mic",
		Media:     tone,
		Mime:      "audio/wav",
		Ephemeral: true,
	}, nil)
	if !habResp.OK {
		t.Fatalf("habituated hear failed: %+v", habResp)
	}
	afterHab := readEventFile(t, d.home)
	if strings.Contains(afterHab[len(beforeHab):], `"channel":"percept"`) {
		t.Fatalf("habituated hearing:mic clip must not broadcast percept even past cooldown, added:\n%s", afterHab[len(beforeHab):])
	}

	// Explicit user-initiated "hearing" channel still emits direct "speech".
	beforeExplicit := readEventFile(t, d.home)
	expResp, _, _ := d.handle(wire.Request{
		Cmd:     "hear",
		Channel: "hearing",
		Media:   tone,
		Mime:    "audio/wav",
	}, nil)
	if !expResp.OK {
		t.Fatalf("explicit hear failed: %+v", expResp)
	}
	afterExplicit := readEventFile(t, d.home)
	if !strings.Contains(afterExplicit[len(beforeExplicit):], `"channel":"speech"`) {
		t.Fatalf("explicit hearing channel should emit speech event, added:\n%s", afterExplicit[len(beforeExplicit):])
	}
}

func readEventFile(t *testing.T, home string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
