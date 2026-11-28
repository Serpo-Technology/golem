package daemon

import (
	"bytes"
	"testing"
	"time"

	"golem/internal/memory"
	"golem/internal/senses"
)

// Untrusted open-world web observations must stay strictly quarantined from
// trusted episodic adjacency (cannot link to shell actions), recent naming
// anchors, and working-memory focus, while still encoding lightly.
func TestUntrustedWebQuarantinedFromRecentAndWorkspace(t *testing.T) {
	d, s := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	now := time.Now()
	// Ground a concept whose template a web page might try to echo to hijack focus.
	feedShape(t, s, "vision", "a red alert banner", 4, now.Add(-time.Hour))
	if _, err := s.MergeDuplicates(); err != nil {
		t.Fatal(err)
	}
	calm(d)
	d.growConcepts()
	bannerC, _ := s.ConceptByTemplate("a red alert banner")
	if bannerC == nil {
		t.Fatal("banner concept should exist")
	}

	// Record a recent trusted shell action right before the web line arrives.
	shellRes := d.process(senses.Observation{
		Channel: "shell",
		Content: senses.ActionPrefix + "echo deploy",
		At:      now,
	}, true, true)
	if shellRes.FragmentID == 0 {
		t.Fatal("shell observation should encode")
	}
	// Warm the web predictor past cold-start so the novel web line clears the
	// surprise threshold and actually encodes.
	for i := range 10 {
		d.process(senses.Observation{
			Channel: "web",
			Content: "routine page header",
			At:      now.Add(-time.Duration(20-i) * time.Second),
		}, false, true)
	}
	d.ws.clear()

	// Process an untrusted web observation echoing the concept template.
	webRes := d.process(senses.Observation{
		Channel: "web",
		Content: "a red alert banner",
		At:      now.Add(time.Second),
	}, false, true)
	if webRes.FragmentID == 0 {
		t.Fatal("web observation should still encode lightly")
	}

	// 1. Web moment must NOT warm the workspace.
	if warm := d.ws.warmest(5); len(warm) != 0 {
		t.Fatalf("untrusted web observation must not warm workspace, got %+v", warm)
	}

	// 2. Web moment must NOT link temporally to the preceding trusted shell action.
	links, err := s.LinksFromRel([]uint64{webRes.FragmentID}, memory.RelTemporal)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 0 {
		t.Fatalf("untrusted web moment must not link to trusted recent moments, got %+v", links)
	}

	// 3. Web moment must NOT enter d.recent.
	for _, r := range d.recent {
		if r.id == webRes.FragmentID || r.channel == "web" {
			t.Fatalf("untrusted web moment must not enter recent window: %+v", r)
		}
	}
}

// Arbitrary API sense observations route through the normal predictor and
// calibrator, habituating on steady-state health checks and waking on outages.
func TestAPISenseHabituatesAndWakesOnOutage(t *testing.T) {
	d, _ := testDaemon(t)
	var logBuf bytes.Buffer
	d.out = &logBuf

	now := time.Now()
	for i := range 35 {
		d.process(senses.Observation{
			Channel: "api:payments",
			Content: "api:payments status=ok",
			At:      now.Add(time.Duration(i) * time.Second),
		}, false, true)
	}
	steady := d.process(senses.Observation{
		Channel: "api:payments",
		Content: "api:payments status=ok",
		At:      now.Add(40 * time.Second),
	}, false, true)
	if steady.Conscious {
		t.Fatalf("steady API heartbeat should habituate below consciousness: %+v", steady)
	}

	outage := d.process(senses.Observation{
		Channel: "api:payments",
		Content: "api:payments http_status=503",
		At:      now.Add(45 * time.Second),
	}, false, true)
	if !outage.Conscious || outage.FragmentID == 0 {
		t.Fatalf("API 503 outage must wake consciousness and encode: %+v", outage)
	}
}
