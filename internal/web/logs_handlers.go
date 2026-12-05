package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/web/components"
)

// LogService is the narrow interface consumed by /logs/* HTTP endpoints (LOG-01 / LOG-02).
type LogService interface {
	ListSources(ctx context.Context, siteSlug string) ([]logs.Source, error)
	Stream(ctx context.Context, sourceID string, filter logs.Filter, onEntry func(logs.LogEntry) error) error
	Download(ctx context.Context, sourceID string, w io.Writer) (string, error)
}

func (s *Server) handleLogSources(w http.ResponseWriter, r *http.Request) {
	if s.Logs == nil {
		http.Error(w, "log service unavailable", http.StatusServiceUnavailable)
		return
	}
	sources, err := s.Logs.ListSources(r.Context(), strings.TrimSpace(r.URL.Query().Get("site")))
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	if sources == nil {
		sources = []logs.Source{}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"sources": sources})
}

func (s *Server) handleLogStream(w http.ResponseWriter, r *http.Request) {
	if s.Logs == nil {
		http.Error(w, "log service unavailable", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	sourceID := strings.TrimSpace(r.URL.Query().Get("source"))
	if sourceID == "" {
		http.Error(w, "source query parameter is required", http.StatusBadRequest)
		return
	}

	tail := 200
	if raw := r.URL.Query().Get("tail"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			tail = n
		}
	}
	follow := r.URL.Query().Get("follow") != "false" && r.URL.Query().Get("follow") != "0"

	filter := logs.Filter{
		Level:  r.URL.Query().Get("level"),
		Query:  r.URL.Query().Get("q"),
		Tail:   tail,
		Follow: follow,
	}

	streamCtx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		select {
		case <-s.sseDone:
			cancel()
		case <-streamCtx.Done():
		}
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	_, _ = fmt.Fprintf(w, "event: connected\ndata: {\"source\":%q}\n\n", sourceID)
	flusher.Flush()

	hb := s.SSEHeartbeat
	if hb <= 0 {
		hb = 15 * time.Second
	}
	entryCh := make(chan logs.LogEntry, 128)
	errCh := make(chan error, 1)
	go func() {
		errCh <- s.Logs.Stream(streamCtx, sourceID, filter, func(e logs.LogEntry) error {
			select {
			case entryCh <- e:
				return nil
			case <-streamCtx.Done():
				return streamCtx.Err()
			}
		})
		close(entryCh)
	}()

	ticker := time.NewTicker(hb)
	defer ticker.Stop()

	for {
		select {
		case <-streamCtx.Done():
			return
		case <-ticker.C:
			_, _ = fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case e, ok := <-entryCh:
			if !ok {
				if err := <-errCh; err != nil && streamCtx.Err() == nil {
					rawErr, _ := json.Marshal(map[string]string{"error": err.Error()})
					_, _ = fmt.Fprintf(w, "event: LogError\ndata: %s\n\n", rawErr)
					flusher.Flush()
				}
				return
			}
			raw, _ := json.Marshal(e)
			_, _ = fmt.Fprintf(w, "event: LogLine\ndata: %s\n\n", raw)
			flusher.Flush()
		}
	}
}

func (s *Server) handleLogDownload(w http.ResponseWriter, r *http.Request) {
	if s.Logs == nil {
		http.Error(w, "log service unavailable", http.StatusServiceUnavailable)
		return
	}
	sourceID := strings.TrimSpace(r.URL.Query().Get("source"))
	if sourceID == "" {
		http.Error(w, "source query parameter is required", http.StatusBadRequest)
		return
	}
	safeName := strings.NewReplacer(":", "-", "/", "-").Replace(sourceID) + ".log"
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName))
	if _, err := s.Logs.Download(r.Context(), sourceID, w); err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
	}
}

func (s *Server) handleLogsDrawer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	selected := strings.TrimSpace(r.URL.Query().Get("source"))
	siteSlug := strings.TrimSpace(r.URL.Query().Get("site"))
	var sources []logs.Source
	if s.Logs != nil {
		if list, err := s.Logs.ListSources(ctx, siteSlug); err == nil {
			sources = list
		}
	}
	if selected == "" && len(sources) > 0 {
		selected = sources[0].ID
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = components.LogViewer(components.LogViewerProps{
		ID:             "drawer-log-viewer",
		Sources:        sources,
		SelectedSource: selected,
		Compact:        true,
	}).Render(ctx, w)
}
