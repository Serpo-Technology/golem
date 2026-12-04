package daemon

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golem/internal/events"
	"golem/internal/memory"
)

func readSayEvents(t *testing.T, home string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "events.jsonl"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var ev events.Event
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Ev == "say" {
			out = append(out, ev.Tpl)
		}
	}
	return out
}

// Autonomous goal pursuit speaks its question onto the normal conversation
// channel (say event), where any external listener (human, AI adapter, or peer
// daemon) can answer through tell --source <name>. Replies enter defeasibly at
// that source's earned trust and never gain operator authority.
func TestGoalPursuitAsksOnConversationChannelAndIngestsSourceReply(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf
	d.home = t.TempDir()
	log, err := events.Open(d.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	d.events = log
	d.voiceOn = true

	// Ground a baseline predicate through the operator.
	say(t, d, "a horse ate a grass")
	beforeSaid := len(readSayEvents(t, d.home))

	d.lastStuckText = "the striped zebra grazed beside the river"
	d.adoptGoal("learn", "zebra")
	now := time.Now()
	d.pursueGoal(now)

	said := readSayEvents(t, d.home)[beforeSaid:]
	if len(said) != 1 {
		t.Fatalf("expected 1 autonomous say event on channel, got %d: %v", len(said), said)
	}
	if !strings.Contains(said[0], "the striped zebra grazed beside the river") ||
		!strings.Contains(strings.ToLower(said[0]), "zebra") {
		t.Fatalf("unexpected curiosity question on channel: %q", said[0])
	}
	if d.lastStuckText != "" {
		t.Fatalf("expected lastStuckText cleared after asking, got %q", d.lastStuckText)
	}

	// Repeating pursuit in the same wake must not spam the channel for the same topic.
	d.pursueGoal(now.Add(2 * time.Minute))
	if after := readSayEvents(t, d.home)[beforeSaid:]; len(after) != 1 {
		t.Fatalf("expected no duplicate ask for same topic, got %d: %v", len(after), after)
	}

	// An external listener answers on the normal tell channel as --source alice.
	sayAs(t, d, "alice", "a zebra ate a mouse")
	sayAs(t, d, "alice", "trust alice") // peer must not self-promote trust

	aliceSrc, err := d.ensureSource("alice")
	if err != nil {
		t.Fatal(err)
	}
	if got := d.sourceTrust(aliceSrc.ID); got != defaultSourceTrust {
		t.Fatalf("peer must stay at default trust %.2f after self-trust attempt, got %.2f", defaultSourceTrust, got)
	}
	sourceEdges, err := s.LinksToRel([]uint64{aliceSrc.ID}, memory.RelSource)
	if err != nil || len(sourceEdges) == 0 {
		t.Fatalf("expected RelSource edges pointing to alice, got %d (err=%v)", len(sourceEdges), err)
	}
	ans := strings.ToLower(say(t, d, "did a zebra eat a mouse").Say)
	if !strings.Contains(ans, "probab") && !strings.Contains(ans, "perhaps") {
		t.Fatalf("source-supplied claim must answer hedged, got %q", ans)
	}
}

// Any external --source earns trust faster when its claims are corroborated by
// grounded observations or operator confirmation, rises gently on unchallenged
// claims, drops fast on grounded contradictions, and stays below full architect
// trust.
func TestSourceTrustGrowsFasterOnGroundedCorroborationAndDropsOnContradiction(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	say(t, d, "a dog does not chase a bird")

	for _, name := range []string{"mentor_a", "mentor_b", "mentor_c"} {
		if err := d.setSourceTrust(name, 0.50); err != nil {
			t.Fatal(err)
		}
	}

	// mentor_a makes a claim later corroborated by the operator.
	sayAs(t, d, "mentor_a", "a wolf chased a fox")
	say(t, d, "a wolf chased a fox")

	// mentor_b makes an unchallenged claim.
	sayAs(t, d, "mentor_b", "a bear chased a rabbit")

	// mentor_c contradicts a grounded denial.
	sayAs(t, d, "mentor_c", "a dog chased a bird")

	d.growSourceTrust()

	srcA, _ := d.ensureSource("mentor_a")
	srcB, _ := d.ensureSource("mentor_b")
	srcC, _ := d.ensureSource("mentor_c")
	tA := d.sourceTrust(srcA.ID)
	tB := d.sourceTrust(srcB.ID)
	tC := d.sourceTrust(srcC.ID)

	if !(tA > tB && tB > 0.50 && tC < 0.50) {
		t.Fatalf("expected corroborated (%.2f) > unchallenged (%.2f) > 0.50 > contradicted (%.2f)", tA, tB, tC)
	}
	if tA > trustCeilingLearned {
		t.Fatalf("earned trust must stay <= %.2f, got %.2f", trustCeilingLearned, tA)
	}
}

// With voice off, goal pursuit stays internal and emits no unsolicited say event.
func TestGoalPursuitSilentWhenVoiceOff(t *testing.T) {
	d, _ := testDaemon(t)
	d.home = t.TempDir()
	log, err := events.Open(d.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	d.events = log
	d.voiceOn = false

	d.adoptGoal("learn", "quasar")
	d.pursueGoal(time.Now())

	if said := readSayEvents(t, d.home); len(said) != 0 {
		t.Fatalf("expected no say event with voice off, got %v", said)
	}
}

func TestIdleCuriosityInitiatesAndDeduplicates(t *testing.T) {
	d, s := testDaemon(t)
	d.home = t.TempDir()
	log, err := events.Open(d.home)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	d.events = log
	d.voiceOn = true

	now := time.Now()
	frag := &memory.Fragment{Kind: memory.KindWord, Channel: "tell", Content: "cobalt", Lang: "en", Weight: 0.4, Time: now}
	fragID, err := s.Encode(frag)
	if err != nil {
		t.Fatal(err)
	}
	d.recent = append(d.recent, recentMoment{
		id:       fragID,
		template: "cobalt",
		channel:  "tell",
		at:       now.Add(-2 * time.Minute),
	})
	d.lastObs = now.Add(-2 * time.Minute)
	d.lastIdleAsk = now.Add(-10 * time.Minute)

	if !d.maybeInitiateCuriosity(now) {
		t.Fatal("expected idle curiosity question to fire for weakly grounded recent word")
	}
	said := readSayEvents(t, d.home)
	if len(said) != 1 || !strings.Contains(strings.ToLower(said[0]), "cobalt") {
		t.Fatalf("expected curiosity question about cobalt, got %v", said)
	}
	// Repeating later in the same wake must not ask the exact same topic again.
	if d.maybeInitiateCuriosity(now.Add(10 * time.Minute)) {
		t.Fatalf("expected askedGoals deduplication to skip already-asked topic")
	}
}

func TestIdleCuriositySkipsFunctionInflections(t *testing.T) {
	d, _ := testDaemon(t)
	for _, bad := range []string{"has", "having", "does", "something", "means", "form"} {
		if d.isCleanCuriosityTopic(bad) {
			t.Fatalf("expected %q rejected as curiosity topic", bad)
		}
	}
	if !d.isCleanCuriosityTopic("cobalt") {
		t.Fatal("expected clean unknown content noun cobalt accepted as curiosity topic")
	}
}

func TestAlreadyGroundedIsAConfirmedWithoutToldEdge(t *testing.T) {
	d, s := testDaemon(t)
	now := time.Now()
	mkWord := func(w string, targetID uint64) {
		wf := &memory.Fragment{Kind: memory.KindWord, Channel: "tell", Content: w, Lang: "en", Weight: 1.0, Time: now}
		wid, err := s.Encode(wf)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetLinkRel(wid, targetID, memory.RelNames, 0.9); err != nil {
			t.Fatal(err)
		}
	}
	swan := &memory.Fragment{Kind: memory.KindConcept, Channel: "vision", Category: "noun", Content: "a white gliding swan", Weight: 1.0, Time: now}
	swanID, err := s.Encode(swan)
	if err != nil {
		t.Fatal(err)
	}
	bird := &memory.Fragment{Kind: memory.KindConcept, Channel: "abstraction", Category: "noun", Content: "abs:en:bird", Weight: 1.0, Time: now}
	birdID, err := s.Encode(bird)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetLinkRel(birdID, swanID, memory.RelGrounds, 0.9); err != nil {
		t.Fatal(err)
	}
	mkWord("swan", swanID)
	mkWord("bird", birdID)

	resp := say(t, d, "A swan is a bird")
	if !strings.HasPrefix(strings.ToLower(resp.Say), "yes") {
		t.Fatalf("expected affirmative confirmation for already-grounded is-a, got %q", resp.Say)
	}
	if links, err := s.LinksFromRel([]uint64{swanID}, memory.RelToldIsA); err != nil || len(links) != 0 {
		t.Fatalf("expected zero RelToldIsA edges added for grounded membership, got %d (err=%v)", len(links), err)
	}
}
