// Package wire is the boundary between the daemon and anything that
// talks to it: the request and response shapes on the unix socket, the
// display forms of memory, and the client side of one round trip.
package wire

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"golem/internal/authkey"
)

// Chem is the wire form of the limbic chemistry: the four levels a client reads,
// mirroring the daemon's internal state so the wire types carry no dependency on
// it and a separate program can import them. The field names match the internal
// shape, so the JSON is the same on both sides.
type Chem struct {
	Dopamine      float64
	Noradrenaline float64
	Serotonin     float64
	Oxytocin      float64
	Adenosine     float64
}

// The CLI talks to the daemon over a unix socket with one JSON request and
// one JSON response per connection. The daemon is the only process that
// touches the database; every command routes through its single brain loop.

type Request struct {
	Cmd     string `json:"cmd"`
	Channel string `json:"channel,omitempty"`
	Content string `json:"content,omitempty"`
	Query   string `json:"query,omitempty"`
	Command string `json:"command,omitempty"`
	Lang    string `json:"lang,omitempty"` // language tag for tell; empty means English
	// Source names who is speaking on the channel, so GOLEM can weigh a telling by
	// that source's trust rather than accepting every voice equally. Empty means the
	// local operator, trusted; a peer (an LLM watching the channel) declares its name
	// ("llm") and is heard at that source's trust.
	Source string `json:"source,omitempty"`
	// Sig is the architect's Ed25519 signature over this request, base64. Ts is
	// the moment it was signed, unix nanoseconds, folded into the signed bytes
	// so a captured request cannot be replayed once its timestamp goes stale. A
	// request carrying authority (setting trust, retuning the source) must be
	// signed, and every request over the network transport must be signed; the
	// local unix socket trusts the operator by locality and needs neither.
	Sig     string `json:"sig,omitempty"`
	Ts      int64  `json:"ts,omitempty"`
	Mind    bool   `json:"mind,omitempty"`    // teach: ground the word to a thought operation, not a command
	Say     bool   `json:"say,omitempty"`     // teach: add a construction (Content is the intent, Command the template)
	Inflect bool   `json:"inflect,omitempty"` // teach: induce an inflection (Content is the feature, Command the base:inflected pairs)
	Force   bool   `json:"force,omitempty"`   // observe: a deliberate teaching percept, encoded past the attention gate (ambient senses leave this off)
	Arg     string `json:"arg,omitempty"`     // voice subcommand: status, on, off, use (the name rides in Content)
	// The editor's raw surgery names a node by id and carries the new value:
	// Content for an edit, Weight for a reweight.
	ID     uint64  `json:"id,omitempty"`
	Weight float64 `json:"weight,omitempty"`
	// Media carries the raw bytes a perceptual observe was captioned from (an
	// image, an audio clip), base64 over the wire. The daemon keeps them in the
	// content-addressed media store and references them from the moment; the
	// brain still reasons only over Content, the caption. Mime is the type hint.
	Media []byte `json:"media,omitempty"`
	Mime  string `json:"mime,omitempty"`
	// Ephemeral marks continuous stream percepts whose descriptors and
	// memories should be encoded without writing raw media bytes to disk.
	Ephemeral bool `json:"ephemeral,omitempty"`
	// Frames carries one or more media parts for multimodal turns (an image,
	// video keyframes plus audio track, or audio clip alongside a chat message).
	Frames []MediaPart `json:"frames,omitempty"`
}

// MediaPart is one visual or audio attachment on a multimodal request.
type MediaPart struct {
	Kind      string `json:"kind,omitempty"`    // "image" or "audio" (inferred from Mime if empty)
	Channel   string `json:"channel,omitempty"` // optional override ("vision:camera", "vision:screen", "vision:video", "hearing:mic", "hearing:video")
	Mime      string `json:"mime,omitempty"`
	Data      []byte `json:"data,omitempty"`
	Caption   string `json:"caption,omitempty"` // optional host-transduced screen/accessibility text
	Ephemeral bool   `json:"ephemeral,omitempty"`
}

// SenseInfo is the wire form of one registered sense in the daemon's Sense registry.
type SenseInfo struct {
	Name      string `json:"name"`
	Channel   string `json:"channel"`
	Kind      string `json:"kind"`
	Trusted   bool   `json:"trusted"`
	Running   bool   `json:"running"`
	Emitted   int64  `json:"emitted"`
	Dropped   int64  `json:"dropped"`
	LastAt    string `json:"last_at,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

// PerceptInfo surfaces the glass-box descriptors GOLEM extracted from a seen
// image/video or heard audio clip so clients can inspect what the engine measured.
type PerceptInfo struct {
	Channel      string   `json:"channel,omitempty"`
	Caption      string   `json:"caption,omitempty"`
	Recognized   string   `json:"recognized,omitempty"`
	Features     []string `json:"features,omitempty"`
	MotionEvents []string `json:"motion_events,omitempty"`
	AudioSummary string   `json:"audio_summary,omitempty"`
	FrameCount   int      `json:"frame_count,omitempty"`
}

type Response struct {
	OK        bool            `json:"ok"`
	Error     string          `json:"error,omitempty"`
	Status    *StatusInfo     `json:"status,omitempty"`
	Chem      *Chem           `json:"chem,omitempty"`
	Fragments []*FragmentInfo `json:"fragments,omitempty"`
	Links     []*LinkInfo     `json:"links,omitempty"`
	Observe   *ObserveResult  `json:"observe,omitempty"`
	Decision  *DecisionInfo   `json:"decision,omitempty"`
	Action    *ActionResult   `json:"action,omitempty"`
	Habits    []*HabitInfo    `json:"habits,omitempty"`
	Audit     []*AuditInfo    `json:"audit,omitempty"`
	Concepts  []*ConceptInfo  `json:"concepts,omitempty"`
	Cognition *CognitionInfo  `json:"cognition,omitempty"`
	Health    *Health         `json:"health,omitempty"`
	Say       string          `json:"say,omitempty"` // a sentence GOLEM built in reply
	Voice     *VoiceInfo      `json:"voice,omitempty"`
	Senses    []*SenseInfo    `json:"senses,omitempty"`
	Percept   *PerceptInfo    `json:"percept,omitempty"`
}

// VoiceInfo is the wire form of the voice state: whether spoken replies are
// emitted as say events for an external speaker, and the voice an adapter
// should prefer (empty leaves the choice to the adapter).
type VoiceInfo struct {
	Enabled bool   `json:"enabled"`
	Name    string `json:"name,omitempty"`
}

// ConceptInfo is the wire form of one concept node: its gloss, its lemma
// category, the words that name it tagged by language, how much
// experience grounds it, how warm it currently sits in the workspace,
// and the sparse feature signature its experience earned.
type ConceptInfo struct {
	ID       uint64   `json:"id"`
	Gloss    string   `json:"gloss"`
	Category string   `json:"category"`
	Names    []string `json:"names,omitempty"`
	Grounded int      `json:"grounded"`
	Heat     float64  `json:"heat,omitempty"`
	Features []string `json:"features,omitempty"`
}

// Health is the wire form of a naming-graph audit: the two shapes consolidation
// pollution takes, surfaced so a teaching pass can be checked before it is kept.
// A clean brain reports neither. It reads the graph and changes nothing.
type Health struct {
	Concepts    int           `json:"concepts"`              // grown concepts examined
	Duplicates  []*DupConcept `json:"duplicates,omitempty"`  // one meaning split across nodes
	Promiscuous []*LooseWord  `json:"promiscuous,omitempty"` // one word naming several concepts
}

// DupConcept is several concept nodes that share one gloss and category, the
// duplication a percept-less concept once gathered when an abstraction was minted
// beside it.
type DupConcept struct {
	Gloss    string   `json:"gloss"`
	Category string   `json:"category"`
	IDs      []uint64 `json:"ids"`
}

// LooseWord is a word that names more than one concept, the cross-naming a word
// gathers when it bonds to whatever it merely kept company with. The targets carry
// their bond weight so a strong true name reads apart from a weak strayed one.
type LooseWord struct {
	Word    string        `json:"word"`
	Lang    string        `json:"lang"`
	Targets []*NameTarget `json:"targets"`
}

// NameTarget is one concept a word names and how strongly.
type NameTarget struct {
	Gloss  string  `json:"gloss"`
	Weight float64 `json:"weight"`
}

// CognitionInfo is the wire form of GOLEM's reasoning state: how richly its
// concepts resemble one another, the gate every inference rides, and what it
// currently believes and has come to keep, the inferred layer that lives beside
// the observed graph. It is the view for watching a brain grow rich enough to
// reason: when resemblance crosses the floor, the guesses begin.
type CognitionInfo struct {
	Concepts    int                `json:"concepts"`
	Features    int                `json:"features"`
	Floor       float64            `json:"floor"`       // the resemblance an inference must cross to fire
	AboveFloor  int                `json:"above_floor"` // concept pairs whose resemblance crosses it
	Resemblance []*ResemblancePair `json:"resemblance,omitempty"`
	Universal   []string           `json:"universal,omitempty"` // features carried by ~all concepts, named and passed over
	Held        []*BeliefInfo      `json:"held,omitempty"`      // working-memory beliefs and suppositions
	Promoted    []*BeliefInfo      `json:"promoted,omitempty"`  // long-term beliefs kept across the night
}

// ResemblancePair is two concepts and how strongly they resemble each other by
// shared features, the stronger of the two directions.
type ResemblancePair struct {
	A      string  `json:"a"`
	B      string  `json:"b"`
	Weight float64 `json:"weight"`
}

// BeliefInfo is the wire form of one inferred proposition GOLEM holds: who it is
// about, how firmly, how far from observation, and how it is held.
type BeliefInfo struct {
	Agent   string  `json:"agent"`
	Rel     string  `json:"rel"`
	Patient string  `json:"patient"`
	Conf    float64 `json:"conf"`
	Depth   int     `json:"depth"`
	Status  string  `json:"status"`           // inferred or hypothetical
	Voiced  bool    `json:"voiced,omitempty"` // GOLEM has spoken it
	Kept    bool    `json:"kept,omitempty"`   // promoted to long-term memory
}

// LinkInfo is the wire form of one association edge, set on dump so the
// graph can be exported whole.
type LinkInfo struct {
	From   uint64  `json:"from"`
	To     uint64  `json:"to"`
	Rel    string  `json:"rel,omitempty"`
	Weight float64 `json:"weight"`
}

// DecisionInfo is the wire form of a proposal: a winning command, or a
// conflict to resolve, or nothing grounded.
type DecisionInfo struct {
	Cue          string   `json:"cue"`
	Grounded     bool     `json:"grounded"`
	Proposed     string   `json:"proposed,omitempty"`
	Saliency     float64  `json:"saliency,omitempty"`
	Status       string   `json:"status,omitempty"`
	Denylisted   bool     `json:"denylisted,omitempty"`
	Conflict     bool     `json:"conflict,omitempty"`
	Question     string   `json:"question,omitempty"`
	Alternatives []string `json:"alternatives,omitempty"`
	Autonomous   bool     `json:"autonomous,omitempty"`
	Outcome      string   `json:"outcome,omitempty"`
	Demoted      bool     `json:"demoted,omitempty"`
}

// ActionResult is the wire form of an approve or deny outcome.
type ActionResult struct {
	Command   string `json:"command"`
	Outcome   string `json:"outcome"`
	Status    string `json:"status"`
	Approvals int    `json:"approvals"`
	Denials   int    `json:"denials"`
}

type HabitInfo struct {
	Cue       string `json:"cue"`
	Action    string `json:"action"`
	Status    string `json:"status"`
	Approvals int    `json:"approvals"`
	Denials   int    `json:"denials"`
}

type AuditInfo struct {
	AtUnix  int64  `json:"at_unix"`
	Cue     string `json:"cue"`
	Action  string `json:"action"`
	Outcome string `json:"outcome"`
}

type StatusInfo struct {
	PID            int                     `json:"pid"`
	UptimeSec      float64                 `json:"uptime_sec"`
	Fragments      int                     `json:"fragments"`
	HotFragments   int                     `json:"hot_fragments"`
	Concepts       int                     `json:"concepts"`
	Words          int                     `json:"words"`
	Channels       map[string]*ChannelStat `json:"channels"`
	Sleeps         int                     `json:"sleeps"`
	LastSleepUnix  int64                   `json:"last_sleep_unix"`
	Chem           Chem                    `json:"chem"`
	PromotionBar   int                     `json:"promotion_bar"`
	ExecuteEnabled bool                    `json:"execute_enabled"`
	AllowlistSize  int                     `json:"allowlist_size"`
	VoiceEnabled   bool                    `json:"voice_enabled"`
	VoiceName      string                  `json:"voice_name,omitempty"`
	Running        []string                `json:"running,omitempty"` // in-flight actions, oldest first
	Queued         int                     `json:"queued,omitempty"`  // actions waiting on claims or a slot
	Warm           []*WarmInfo             `json:"warm,omitempty"`    // workspace concepts, hottest first
	Goal           string                  `json:"goal,omitempty"`    // the held intention, when one is open
}

// WarmInfo is one workspace entry: a concept gloss and its activation.
type WarmInfo struct {
	Gloss string  `json:"gloss"`
	Heat  float64 `json:"heat"`
}

type ChannelStat struct {
	Observed   int   `json:"observed"`
	Conscious  int   `json:"conscious"`
	Subliminal int   `json:"subliminal"` // encoded below consciousness (habituated but still learned)
	Deduped    int   `json:"deduped"`    // a sub-conscious repeat folded into the current episode, not re-encoded
	Suppressed int   `json:"suppressed"`
	Dropped    int64 `json:"dropped"`
}

// FragmentInfo is the wire form of a Fragment. Activation is set on recall
// results: 1.0 marks a direct match, lower values mark moments reached
// through the link graph. LinkCount is the fragment's degree, set on dump.
type FragmentInfo struct {
	ID         uint64  `json:"id"`
	Channel    string  `json:"channel"`
	Content    string  `json:"content"`
	Template   string  `json:"template"`
	Surprise   float64 `json:"surprise"`
	Limbic     Chem    `json:"limbic"`
	AtUnix     int64   `json:"at_unix"`
	Weight     float64 `json:"weight"`
	Count      int     `json:"count,omitempty"` // above 1 the fragment is a prototype
	Kind       string  `json:"kind,omitempty"`  // word and concept nodes; empty means episodic
	Lang       string  `json:"lang,omitempty"`
	Category   string  `json:"category,omitempty"`
	Activation float64 `json:"activation,omitempty"`
	LinkCount  int     `json:"links,omitempty"`
	Edited     bool    `json:"edited,omitempty"` // hand-touched through the editor
	// Media references the raw bytes a percept was captioned from, so a recalled
	// percept can show what was actually seen, not only how it was described. The hash
	// keys the content-addressed store; Mime is the type. Empty when nothing was kept.
	Media string `json:"media,omitempty"`
	Mime  string `json:"mime,omitempty"`
}

type ObserveResult struct {
	Bits       float64 `json:"bits"`
	Conscious  bool    `json:"conscious"`
	FragmentID uint64  `json:"fragment_id,omitempty"`
}

// Home resolves the daemon's state directory the same way the daemon does:
// GOLEM_HOME when set, otherwise ~/.golem. A client uses it to find the socket
// without depending on the daemon's configuration package.
func Home() (string, error) {
	if h := os.Getenv("GOLEM_HOME"); h != "" {
		return h, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".golem"), nil
}

// SocketPath is where a home directory keeps its daemon socket.
func SocketPath(home string) string { return filepath.Join(home, "golem.sock") }

// CanonicalBytes is the exact byte string a request is signed over: the request
// with its signature blanked, marshaled the one deterministic way the Go json
// encoder marshals a struct. The signer blanks Sig before signing and the
// verifier blanks it before checking, so the signature binds every other field,
// the timestamp included, and any tampering breaks it. Only Go ever produces
// this form, so signer and verifier are always byte-identical.
func CanonicalBytes(req Request) []byte {
	req.Sig = ""
	b, _ := json.Marshal(req)
	return b
}

// SignRequest stamps a request with the signing moment and the architect's
// signature over its canonical bytes. A caller that has not set Ts gets the
// current time; the private key is base64.
func SignRequest(privB64 string, req *Request) error {
	if req.Ts == 0 {
		req.Ts = time.Now().UnixNano()
	}
	msg := CanonicalBytes(*req)
	if len(msg) == 0 {
		return fmt.Errorf("the request cannot be canonicalized for signing")
	}
	sig, err := authkey.Sign(privB64, msg)
	if err != nil {
		return err
	}
	req.Sig = sig
	return nil
}

// Call performs one request round trip against the daemon's socket.
func Call(home string, req Request) (Response, error) {
	return CallAddr("unix", SocketPath(home), req)
}

// CallAddr performs one request round trip against any transport the daemon
// serves, the unix socket or a TCP address, so a process outside the daemon
// (a sense bridge, a speaker) speaks the same protocol over the network. The
// wire is one JSON request and one JSON reply, newline-delimited.
func CallAddr(network, addr string, req Request) (Response, error) {
	var resp Response
	conn, err := net.DialTimeout(network, addr, 2*time.Second)
	if err != nil {
		return resp, err
	}
	defer conn.Close()
	// Generous, because an approve or propose may run a command for as
	// long as the daemon's execution timeout allows.
	conn.SetDeadline(time.Now().Add(120 * time.Second))

	payload, err := json.Marshal(req)
	if err != nil {
		return resp, err
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		return resp, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return resp, err
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return resp, err
	}
	if !resp.OK && resp.Error != "" {
		return resp, fmt.Errorf("%s", resp.Error)
	}
	return resp, nil
}

// Clip keeps display lines readable and log files honest; stored
// content is never affected.
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
