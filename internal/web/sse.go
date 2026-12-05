package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/events"
)

func parseTopicsParam(raw string) []events.Topic {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []events.Topic{events.TopicJobs, events.TopicSites, events.TopicServices}
	}
	seen := make(map[events.Topic]bool)
	var out []events.Topic
	for _, part := range strings.Split(raw, ",") {
		switch events.Topic(strings.TrimSpace(part)) {
		case events.TopicJobs:
			if !seen[events.TopicJobs] {
				seen[events.TopicJobs] = true
				out = append(out, events.TopicJobs)
			}
		case events.TopicSites:
			if !seen[events.TopicSites] {
				seen[events.TopicSites] = true
				out = append(out, events.TopicSites)
			}
		case events.TopicServices:
			if !seen[events.TopicServices] {
				seen[events.TopicServices] = true
				out = append(out, events.TopicServices)
			}
		case events.TopicLogs:
			if !seen[events.TopicLogs] {
				seen[events.TopicLogs] = true
				out = append(out, events.TopicLogs)
			}
		}
	}
	if len(out) == 0 {
		return []events.Topic{events.TopicJobs, events.TopicSites, events.TopicServices}
	}
	return out
}

// handleEvents serves GET /events?topics=jobs,sites,services&job_id=... as text/event-stream (FND-11).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// Advise browser EventSource to reconnect quickly after daemon restart.
	_, _ = fmt.Fprintf(w, "retry: 1000\n\n")

	hello, _ := json.Marshal(map[string]string{
		"server_time":    time.Now().UTC().Format(time.RFC3339),
		"daemon_version": s.Version,
	})
	_, _ = fmt.Fprintf(w, "event: connected\ndata: %s\n\n", hello)
	flusher.Flush()

	if s.Bus == nil {
		// No bus configured: keep stream alive with heartbeat until client disconnects or shutdown.
		hb := s.heartbeatDuration()
		ticker := time.NewTicker(hb)
		defer ticker.Stop()
		for {
			select {
			case <-r.Context().Done():
				return
			case <-s.sseDone:
				return
			case <-ticker.C:
				_, _ = fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			}
		}
	}

	topics := parseTopicsParam(r.URL.Query().Get("topics"))
	jobFilter := strings.TrimSpace(r.URL.Query().Get("job_id"))
	ch, unsub := s.Bus.Subscribe(topics...)
	defer unsub()

	ticker := time.NewTicker(s.heartbeatDuration())
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.sseDone:
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev, open := <-ch:
			if !open {
				return
			}
			if jobFilter != "" && ev.Topic == events.TopicJobs {
				if jp, ok := ev.Payload.(events.JobUpdatedPayload); ok && jp.JobID != jobFilter {
					continue
				}
			}
			data, err := json.Marshal(ev.Payload)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.Type, data)
			flusher.Flush()
		}
	}
}

func (s *Server) heartbeatDuration() time.Duration {
	if s.SSEHeartbeat > 0 {
		return s.SSEHeartbeat
	}
	return 15 * time.Second
}
