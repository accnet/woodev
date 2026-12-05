package events

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Topic identifies an event stream category matching docs/contracts/htmx.md.
type Topic string

const (
	TopicJobs     Topic = "jobs"
	TopicSites    Topic = "sites"
	TopicServices Topic = "services"
	TopicLogs     Topic = "logs"
)

// EventType is the SSE event name.
type EventType string

const (
	EventJobUpdated           EventType = "JobUpdated"
	EventSiteStatusChanged    EventType = "SiteStatusChanged"
	EventServiceStatusChanged EventType = "ServiceStatusChanged"
	EventLogLine              EventType = "LogLine"
)

// Event is a typed envelope delivered over the in-process bus.
type Event struct {
	Topic     Topic     `json:"topic"`
	Type      EventType `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload"`
}

// JobUpdatedPayload matches docs/contracts/htmx.md.
type JobUpdatedPayload struct {
	JobID       string `json:"job_id"`
	Type        string `json:"type"`
	Target      string `json:"target"`
	Status      string `json:"status"`
	ProgressPct int    `json:"progress_pct"`
	CurrentStep string `json:"current_step,omitempty"`
	Error       string `json:"error,omitempty"`
}

// SiteStatusChangedPayload matches docs/contracts/htmx.md.
type SiteStatusChangedPayload struct {
	Slug              string `json:"slug"`
	Lifecycle         string `json:"lifecycle"`
	SiteHealth        string `json:"site_health"`
	DependencyWarning string `json:"dependency_warning,omitempty"`
}

// ServiceStatusChangedPayload matches docs/contracts/htmx.md.
type ServiceStatusChangedPayload struct {
	Service  string `json:"service"`
	Desired  string `json:"desired"`
	Observed string `json:"observed"`
	Health   string `json:"health"`
	Error    string `json:"error,omitempty"`
}

// LogLinePayload matches docs/contracts/htmx.md.
type LogLinePayload struct {
	Source string `json:"source"`
	Level  string `json:"level"`
	Line   string `json:"line"`
}

type subscriber struct {
	id      uint64
	topics  map[Topic]bool // empty = all topics
	ch      chan Event
	dropped atomic.Uint64
}

// Bus is a thread-safe in-process pub/sub hub where slow subscribers never block publishers.
type Bus struct {
	logger     *slog.Logger
	bufSize    int
	mu         sync.RWMutex
	nextID     uint64
	subs       map[uint64]*subscriber
	totalDrops atomic.Uint64
}

// NewBus creates an event bus with the given per-subscriber buffer size (default 64).
func NewBus(logger *slog.Logger, bufSize int) *Bus {
	if logger == nil {
		logger = slog.Default()
	}
	if bufSize <= 0 {
		bufSize = 64
	}
	return &Bus{
		logger:  logger,
		bufSize: bufSize,
		subs:    make(map[uint64]*subscriber),
	}
}

// Subscribe registers a listener for the given topics (no topics = subscribe to all).
// Call the returned unsubscribe function when done to avoid leaking channels.
func (b *Bus) Subscribe(topics ...Topic) (<-chan Event, func()) {
	topicSet := make(map[Topic]bool, len(topics))
	for _, t := range topics {
		topicSet[t] = true
	}

	b.mu.Lock()
	b.nextID++
	id := b.nextID
	sub := &subscriber{
		id:     id,
		topics: topicSet,
		ch:     make(chan Event, b.bufSize),
	}
	b.subs[id] = sub
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if s, ok := b.subs[id]; ok {
				delete(b.subs, id)
				close(s.ch)
			}
			b.mu.Unlock()
		})
	}
	return sub.ch, unsub
}

// Publish dispatches an event to all matching subscribers without ever blocking.
// If a subscriber's buffer is full, the event is dropped and a warning is logged.
func (b *Bus) Publish(ev Event) {
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()

	for _, sub := range b.subs {
		if len(sub.topics) > 0 && !sub.topics[ev.Topic] {
			continue
		}
		select {
		case sub.ch <- ev:
		default:
			n := sub.dropped.Add(1)
			b.totalDrops.Add(1)
			if n == 1 || n%50 == 0 {
				b.logger.Warn("slow event subscriber dropped event",
					slog.Uint64("subscriber_id", sub.id),
					slog.String("topic", string(ev.Topic)),
					slog.String("type", string(ev.Type)),
					slog.Uint64("dropped_count", n),
				)
			}
		}
	}
}

func (b *Bus) PublishJobUpdated(p JobUpdatedPayload) {
	b.Publish(Event{Topic: TopicJobs, Type: EventJobUpdated, Payload: p})
}

func (b *Bus) PublishSiteStatus(p SiteStatusChangedPayload) {
	b.Publish(Event{Topic: TopicSites, Type: EventSiteStatusChanged, Payload: p})
}

func (b *Bus) PublishServiceStatus(p ServiceStatusChangedPayload) {
	b.Publish(Event{Topic: TopicServices, Type: EventServiceStatusChanged, Payload: p})
}

func (b *Bus) PublishLogLine(p LogLinePayload) {
	b.Publish(Event{Topic: TopicLogs, Type: EventLogLine, Payload: p})
}

// DroppedTotal returns total dropped events across all subscribers (useful for diagnostics/tests).
func (b *Bus) DroppedTotal() uint64 { return b.totalDrops.Load() }
