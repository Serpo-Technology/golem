package senses

import (
	"context"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Sense is the standard read-only interface every sensory channel implements,
// whether built into the daemon (vitals, files, screen, web), polled over HTTP
// (APISense), or pushed via webhooks (WebhookSense). Mutating actions never
// belong on a Sense; they route through the decision and effector gates.
type Sense interface {
	// Name returns a human-readable identifier for this sense instance.
	Name() string
	// Channel returns the sensory channel label emitted on Observations.
	Channel() string
	// Kind categorizes the transport ("builtin", "api-poll", "api-webhook", "external").
	Kind() string
	// Trusted reports whether observations from this sense carry operator trust.
	// Untrusted senses are quarantined from cueing habits or exciting focus.
	Trusted() bool
	// Start runs the sense until ctx is cancelled, calling emit for each
	// observation. Implementations should block until ctx is done or a fatal
	// setup error occurs.
	Start(ctx context.Context, emit func(Observation)) error
}

// Status is a live telemetry snapshot of one registered sense.
type Status struct {
	Name      string    `json:"name"`
	Channel   string    `json:"channel"`
	Kind      string    `json:"kind"`
	Trusted   bool      `json:"trusted"`
	Running   bool      `json:"running"`
	Emitted   int64     `json:"emitted"`
	Dropped   int64     `json:"dropped"`
	LastAt    time.Time `json:"last_at,omitempty"`
	LastError string    `json:"last_error,omitempty"`
}

type senseEntry struct {
	sense     Sense
	drops     *atomic.Int64
	emitted   atomic.Int64
	running   atomic.Bool
	mu        sync.RWMutex
	lastAt    time.Time
	lastError string
}

// Registry owns the lifecycle and live status of all registered senses.
type Registry struct {
	mu      sync.RWMutex
	entries []*senseEntry
}

// NewRegistry returns an empty sense registry.
func NewRegistry() *Registry {
	return &Registry{}
}

// Register adds s to the registry before StartAll is called.
func (r *Registry) Register(s Sense) {
	if r == nil || s == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries = append(r.entries, &senseEntry{sense: s})
}

// StartAll launches every registered sense under ctx, forwarding observations
// non-blockingly into out while tracking per-sense emission and drop counts.
func (r *Registry) StartAll(ctx context.Context, out chan Observation, dropFor func(channel string) *atomic.Int64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	entries := append([]*senseEntry(nil), r.entries...)
	r.mu.Unlock()

	for _, e := range entries {
		ch := strings.TrimSpace(e.sense.Channel())
		if ch == "" {
			ch = "sense"
		}
		var drops *atomic.Int64
		if dropFor != nil {
			drops = dropFor(ch)
		}
		if drops == nil {
			drops = new(atomic.Int64)
		}
		e.drops = drops
		e.running.Store(true)

		go func(entry *senseEntry, defaultCh string, d *atomic.Int64) {
			defer entry.running.Store(false)
			err := entry.sense.Start(ctx, func(o Observation) {
				if strings.TrimSpace(o.Channel) == "" {
					o.Channel = defaultCh
				}
				if o.At.IsZero() {
					o.At = time.Now()
				}
				entry.emitted.Add(1)
				entry.mu.Lock()
				entry.lastAt = o.At
				entry.mu.Unlock()
				emit(out, d, o)
			})
			if err != nil && ctx.Err() == nil {
				entry.mu.Lock()
				entry.lastError = err.Error()
				entry.mu.Unlock()
			}
		}(e, ch, drops)
	}
}

// Snapshot returns a sorted status slice for every registered sense.
func (r *Registry) Snapshot() []Status {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	entries := append([]*senseEntry(nil), r.entries...)
	r.mu.RUnlock()

	out := make([]Status, 0, len(entries))
	for _, e := range entries {
		var dropped int64
		if e.drops != nil {
			dropped = e.drops.Load()
		}
		e.mu.RLock()
		lastAt := e.lastAt
		lastErr := e.lastError
		e.mu.RUnlock()
		out = append(out, Status{
			Name:      e.sense.Name(),
			Channel:   e.sense.Channel(),
			Kind:      e.sense.Kind(),
			Trusted:   e.sense.Trusted(),
			Running:   e.running.Load(),
			Emitted:   e.emitted.Load(),
			Dropped:   dropped,
			LastAt:    lastAt,
			LastError: lastErr,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Channel != out[j].Channel {
			return out[i].Channel < out[j].Channel
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// IsUntrusted reports whether channel matches any registered sense marked
// untrusted (including sub-channels like "hook:deploy:ci").
func (r *Registry) IsUntrusted(channel string) bool {
	if r == nil || channel == "" {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, e := range r.entries {
		if e.sense.Trusted() {
			continue
		}
		ch := strings.TrimSpace(e.sense.Channel())
		if ch != "" && (channel == ch || strings.HasPrefix(channel, ch+":")) {
			return true
		}
	}
	return false
}

// FuncSense wraps a legacy sensor function into the standard Sense interface.
type FuncSense struct {
	SenseName    string
	SenseChannel string
	SenseKind    string
	SenseTrusted bool
	Run          func(out chan Observation, stop <-chan struct{}, dropped *atomic.Int64)
}

func (f FuncSense) Name() string {
	if f.SenseName != "" {
		return f.SenseName
	}
	return f.SenseChannel
}

func (f FuncSense) Channel() string { return f.SenseChannel }

func (f FuncSense) Kind() string {
	if f.SenseKind != "" {
		return f.SenseKind
	}
	return "builtin"
}

func (f FuncSense) Trusted() bool { return f.SenseTrusted }

func (f FuncSense) Start(ctx context.Context, emitFn func(Observation)) error {
	if f.Run == nil {
		return nil
	}
	localOut := make(chan Observation, 64)
	stop := make(chan struct{})
	var localDropped atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.Run(localOut, stop, &localDropped)
	}()
	for {
		select {
		case <-ctx.Done():
			close(stop)
			<-done
			return nil
		case o := <-localOut:
			emitFn(o)
		case <-done:
			// Drain any buffered observations before exiting.
			for {
				select {
				case o := <-localOut:
					emitFn(o)
				default:
					return nil
				}
			}
		}
	}
}
