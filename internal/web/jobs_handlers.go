package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/web/components"
)

// JobService is the narrow application-layer interface required by web job handlers.
type JobService interface {
	Get(ctx context.Context, id jobs.JobID) (*jobs.Job, error)
	List(ctx context.Context, limit int) ([]jobs.Job, error)
	Cancel(id jobs.JobID) error
	Submit(ctx context.Context, spec jobs.Spec) (jobs.JobID, error)
}

func (s *Server) handleJobsDrawer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var items []components.JobSummaryItem
	var selected *components.JobProgressProps

	if s.Jobs != nil {
		list, err := s.Jobs.List(r.Context(), 25)
		if err == nil {
			items = make([]components.JobSummaryItem, 0, len(list))
			for _, j := range list {
				items = append(items, components.JobSummaryItem{
					JobID:     string(j.ID),
					Type:      j.Type,
					Target:    j.TargetID,
					Status:    string(j.Status),
					Percent:   j.ProgressPct,
					CreatedAt: j.CreatedAt,
					ErrorMsg:  j.ErrorMessage,
				})
			}
		}
		if selID := strings.TrimSpace(r.URL.Query().Get("job_id")); selID != "" {
			if j, err := s.Jobs.Get(r.Context(), jobs.JobID(selID)); err == nil {
				p := jobToProgressProps(j)
				selected = &p
			}
		}
	}

	if r.URL.Query().Get("list_only") == "1" {
		_, _ = fmt.Fprint(w, `<div id="activity-drawer-list" hx-get="/jobs/drawer?list_only=1" hx-trigger="woodev:jobs-refresh from:body delay:120ms" hx-swap="outerHTML" class="lg:col-span-5">`)
		_ = components.ActivityDrawerList(items).Render(r.Context(), w)
		_, _ = fmt.Fprint(w, `</div>`)
		return
	}

	_ = components.ActivityDrawer(items, selected).Render(r.Context(), w)
}

func (s *Server) handleJobsBadge(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	active := 0
	if s.Jobs != nil {
		if list, err := s.Jobs.List(r.Context(), 50); err == nil {
			for _, j := range list {
				if j.Status == jobs.StatusRunning || j.Status == jobs.StatusQueued {
					active++
				}
			}
		}
	}
	_ = components.TopBarJobsBadge(active, true).Render(r.Context(), w)
}

func (s *Server) handleJobDetail(w http.ResponseWriter, r *http.Request) {
	if s.Jobs == nil {
		http.Error(w, "job service unavailable", http.StatusServiceUnavailable)
		return
	}
	id := jobs.JobID(r.PathValue("id"))
	j, err := s.Jobs.Get(r.Context(), id)
	if err != nil {
		status := core.HTTPStatus(err)
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = components.JobProgress(jobToProgressProps(j)).Render(r.Context(), w)
}

func (s *Server) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	if s.Jobs == nil {
		http.Error(w, "job service unavailable", http.StatusServiceUnavailable)
		return
	}
	id := jobs.JobID(r.PathValue("id"))
	err := s.Jobs.Cancel(id)
	tone := "warn"
	msg := fmt.Sprintf("Cancellation requested for %s.", id)
	if err != nil {
		var ce *core.AppError
		if errors.As(err, &ce) {
			msg = ce.Message
		} else {
			msg = err.Error()
		}
		tone = "err"
	}

	trig, _ := json.Marshal(map[string]any{
		"woodev:jobs-refresh": true,
		"woodev:toast": map[string]string{
			"tone":    tone,
			"title":   "Job cancellation",
			"message": msg,
		},
	})
	w.Header().Set("HX-Trigger", string(trig))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	j, getErr := s.Jobs.Get(r.Context(), id)
	if getErr != nil {
		http.Error(w, getErr.Error(), core.HTTPStatus(getErr))
		return
	}
	_ = components.JobProgress(jobToProgressProps(j)).Render(r.Context(), w)
}

func jobToProgressProps(j *jobs.Job) components.JobProgressProps {
	title := j.Type
	if j.TargetID != "" {
		title = fmt.Sprintf("%s · %s", j.Type, j.TargetID)
	}
	steps := make([]components.JobStepDisplay, 0, len(j.Steps))
	for _, st := range j.Steps {
		steps = append(steps, components.JobStepDisplay{
			Name:       st.Name,
			Status:     string(st.Status),
			Duration:   formatStepDuration(st.StartedAt, st.FinishedAt),
			OutputTail: tailLines(st.Output, 6),
			ErrorMsg:   st.ErrorMessage,
		})
	}
	canCancel := j.Status == jobs.StatusQueued || j.Status == jobs.StatusRunning
	return components.JobProgressProps{
		JobID:        string(j.ID),
		Title:        title,
		Status:       string(j.Status),
		Percent:      j.ProgressPct,
		Steps:        steps,
		ErrorMessage: j.ErrorMessage,
		CanCancel:    canCancel,
		CancelURL:    fmt.Sprintf("/jobs/%s/cancel", j.ID),
	}
}

func formatStepDuration(started, finished string) string {
	if started == "" {
		return ""
	}
	t0, err := time.Parse(time.RFC3339Nano, started)
	if err != nil {
		t0, err = time.Parse(time.RFC3339, started)
		if err != nil {
			return ""
		}
	}
	var t1 time.Time
	if finished != "" {
		t1, err = time.Parse(time.RFC3339Nano, finished)
		if err != nil {
			t1, err = time.Parse(time.RFC3339, finished)
			if err != nil {
				return ""
			}
		}
	} else {
		t1 = time.Now().UTC()
	}
	d := t1.Sub(t0)
	if d < 0 {
		return ""
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

func tailLines(s string, maxLines int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}
