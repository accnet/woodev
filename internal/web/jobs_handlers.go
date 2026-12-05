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
	"github.com/accnet/woodev/internal/web/views"
)

// JobService is the narrow application-layer interface required by web job handlers.
type JobService interface {
	Get(ctx context.Context, id jobs.JobID) (*jobs.Job, error)
	List(ctx context.Context, limit int) ([]jobs.Job, error)
	Cancel(id jobs.JobID) error
	Submit(ctx context.Context, spec jobs.Spec) (jobs.JobID, error)
}

// JobActionService provides Retry, Resume, and Rollback actions for failed/interrupted jobs (LOG-03).
type JobActionService interface {
	RetryJob(ctx context.Context, id jobs.JobID, actor string) (jobs.JobID, error)
	ResumeJob(ctx context.Context, id jobs.JobID) error
	RollbackJob(ctx context.Context, id jobs.JobID) error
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

func (s *Server) handleJobsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var items []components.JobSummaryItem
	var selected *components.JobProgressProps

	if s.Jobs != nil {
		if list, err := s.Jobs.List(ctx, 50); err == nil {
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
			selID := strings.TrimSpace(r.URL.Query().Get("job_id"))
			if selID == "" && len(list) > 0 {
				selID = string(list[0].ID)
			}
			if selID != "" {
				if j, gErr := s.Jobs.Get(ctx, jobs.JobID(selID)); gErr == nil {
					p := jobToProgressProps(j)
					selected = &p
				}
			}
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.URL.Query().Get("list_only") == "1" {
		_, _ = fmt.Fprint(w, `<div id="jobs-page-list" hx-get="/jobs?list_only=1" hx-trigger="woodev:jobs-refresh from:body delay:150ms" hx-swap="outerHTML" class="lg:col-span-5 rounded-md border border-[var(--border-default)] bg-[var(--bg-surface)] overflow-hidden">`)
		_ = views.JobsPageList(items).Render(ctx, w)
		_, _ = fmt.Fprint(w, `</div>`)
		return
	}

	tone, label, httpPort, activeCount := s.stackShellMeta(ctx)
	props := views.JobsPageProps{
		Shell: components.ShellProps{
			Title:           "Activity & Jobs",
			ActiveNav:       "activity",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        httpPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Jobs:     items,
		Selected: selected,
	}
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.JobsContent(props).Render(ctx, w)
		return
	}
	_ = views.JobsPage(props).Render(ctx, w)
}

func (s *Server) handleJobAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if s.Jobs == nil || s.JobActions == nil {
			http.Error(w, "job actions unavailable", http.StatusServiceUnavailable)
			return
		}
		id := jobs.JobID(r.PathValue("id"))
		targetID := id
		var (
			err   error
			title string
			msg   string
		)
		switch action {
		case "retry":
			title = "Job retried"
			targetID, err = s.JobActions.RetryJob(ctx, id, "web")
			msg = fmt.Sprintf("Submitted retry job %s.", targetID)
		case "resume":
			title = "Job resumed"
			err = s.JobActions.ResumeJob(ctx, id)
			msg = fmt.Sprintf("Resumed job %s from first incomplete step.", id)
		case "rollback":
			title = "Job rollback started"
			err = s.JobActions.RollbackJob(ctx, id)
			msg = fmt.Sprintf("Rolling back job %s.", id)
		}

		if err != nil {
			trig, _ := json.Marshal(map[string]any{
				"woodev:toast": map[string]string{
					"tone":    "err",
					"title":   "Job action failed",
					"message": err.Error(),
				},
			})
			w.Header().Set("HX-Trigger", string(trig))
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if j, gErr := s.Jobs.Get(ctx, id); gErr == nil {
				_ = components.JobProgress(jobToProgressProps(j)).Render(ctx, w)
				return
			}
			http.Error(w, err.Error(), core.HTTPStatus(err))
			return
		}

		trig, _ := json.Marshal(map[string]any{
			"woodev:jobs-refresh": true,
			"woodev:toast": map[string]string{
				"tone":    "ok",
				"title":   title,
				"message": msg,
			},
		})
		w.Header().Set("HX-Trigger", string(trig))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if j, gErr := s.Jobs.Get(ctx, targetID); gErr == nil {
			_ = components.JobProgress(jobToProgressProps(j)).Render(ctx, w)
			return
		}
		_ = components.JobProgress(components.JobProgressProps{
			JobID:  string(targetID),
			Title:  action + " · " + string(targetID),
			Status: "queued",
		}).Render(ctx, w)
	}
}

func jobToProgressProps(j *jobs.Job) components.JobProgressProps {
	title := j.Type
	if j.TargetID != "" {
		title = fmt.Sprintf("%s · %s", j.Type, j.TargetID)
	}
	steps := make([]components.JobStepDisplay, 0, len(j.Steps))
	for _, st := range j.Steps {
		steps = append(steps, components.JobStepDisplay{
			Name:         st.Name,
			Status:       string(st.Status),
			Duration:     formatStepDuration(st.StartedAt, st.FinishedAt),
			StartedAtISO: st.StartedAt,
			IsRunning:    st.Status == jobs.StepRunning,
			OutputTail:   tailLines(st.Output, 12),
			ErrorMsg:     st.ErrorMessage,
		})
	}
	canCancel := j.Status == jobs.StatusQueued || j.Status == jobs.StatusRunning
	canRetry := j.Status == jobs.StatusFailed || j.Status == jobs.StatusRolledBack || j.Status == jobs.StatusFailedRollback || j.Status == jobs.StatusCancelled || j.Status == jobs.StatusInterrupted
	canResume := j.Status == jobs.StatusInterrupted || j.Status == jobs.StatusFailed
	canRollback := j.Status == jobs.StatusInterrupted || j.Status == jobs.StatusFailed || j.Status == jobs.StatusFailedRollback
	return components.JobProgressProps{
		JobID:        string(j.ID),
		Title:        title,
		Status:       string(j.Status),
		Percent:      j.ProgressPct,
		Steps:        steps,
		ErrorMessage: j.ErrorMessage,
		CanCancel:    canCancel,
		CanRetry:     canRetry,
		CanResume:    canResume,
		CanRollback:  canRollback,
		CancelURL:    fmt.Sprintf("/jobs/%s/cancel", j.ID),
		RetryURL:     fmt.Sprintf("/jobs/%s/retry", j.ID),
		ResumeURL:    fmt.Sprintf("/jobs/%s/resume", j.ID),
		RollbackURL:  fmt.Sprintf("/jobs/%s/rollback", j.ID),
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
