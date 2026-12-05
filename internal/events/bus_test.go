package events

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBusTopicFilteringAndDelivery(t *testing.T) {
	bus := NewBus(nil, 16)
	jobCh, unsubJob := bus.Subscribe(TopicJobs)
	defer unsubJob()
	allCh, unsubAll := bus.Subscribe()
	defer unsubAll()

	bus.PublishSiteStatus(SiteStatusChangedPayload{Slug: "shop", Lifecycle: "ready", SiteHealth: "ok"})
	bus.PublishJobUpdated(JobUpdatedPayload{JobID: "j1", Type: "site.create", Status: "running", ProgressPct: 50})

	select {
	case ev := <-jobCh:
		if ev.Type != EventJobUpdated {
			t.Fatalf("expected JobUpdated, got %s", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for JobUpdated")
	}

	// allCh must receive both events in order.
	e1 := <-allCh
	e2 := <-allCh
	if e1.Type != EventSiteStatusChanged || e2.Type != EventJobUpdated {
		t.Fatalf("unexpected order on allCh: %s, %s", e1.Type, e2.Type)
	}
}

func TestSlowSubscriberDoesNotBlockPublisher(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn}))
	bus := NewBus(logger, 2)

	// Slow subscriber never reads from slowCh.
	slowCh, unsubSlow := bus.Subscribe(TopicJobs)
	defer unsubSlow()

	fastCh, unsubFast := bus.Subscribe(TopicJobs)
	defer unsubFast()

	start := time.Now()
	for i := range 20 {
		bus.PublishJobUpdated(JobUpdatedPayload{JobID: "j", ProgressPct: i * 5})
		select {
		case <-fastCh:
		case <-time.After(time.Second):
			t.Fatalf("fast subscriber did not receive event %d", i)
		}
	}
	elapsed := time.Since(start)
	if elapsed > 200*time.Millisecond {
		t.Fatalf("publisher blocked by slow subscriber: elapsed=%s", elapsed)
	}

	if len(slowCh) != 2 {
		t.Errorf("slowCh buffer len = %d, want 2", len(slowCh))
	}
	if bus.DroppedTotal() != 18 {
		t.Errorf("DroppedTotal = %d, want 18", bus.DroppedTotal())
	}
	if !strings.Contains(logBuf.String(), "slow event subscriber dropped event") {
		t.Errorf("expected warning log for slow subscriber, got %q", logBuf.String())
	}
}

func TestConcurrentPublishAndUnsubscribe(t *testing.T) {
	bus := NewBus(nil, 8)
	var wg sync.WaitGroup

	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				bus.PublishServiceStatus(ServiceStatusChangedPayload{Service: "nginx", Health: "healthy"})
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				ch, unsub := bus.Subscribe(TopicServices)
				select {
				case <-ch:
				default:
				}
				unsub()
			}
		}()
	}
	wg.Wait()
}
