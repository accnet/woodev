package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/web/components"
)

// RegisterDevRoutes registers dev-only showcase & demo job routes (FND-10, FND-11).
func (s *Server) RegisterDevRoutes() {
	s.Mux.HandleFunc("GET /_components", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = components.ShowcasePage(CSRFTokenFromContext(r.Context())).Render(r.Context(), w)
	})

	s.Mux.HandleFunc("GET /_jobs-demo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = components.JobsDemoPage(CSRFTokenFromContext(r.Context())).Render(r.Context(), w)
	})

	s.Mux.HandleFunc("POST /_dev/demo-job", s.handleDevDemoJob)
}

func (s *Server) handleDevDemoJob(w http.ResponseWriter, r *http.Request) {
	if s.Jobs == nil {
		http.Error(w, "job service not configured", http.StatusServiceUnavailable)
		return
	}
	stepMS := 250
	if raw := r.URL.Query().Get("step_ms"); raw != "" {
		if v, err := strconv.Atoi(raw); err == nil && v >= 20 && v <= 5000 {
			stepMS = v
		}
	}
	stepDur := time.Duration(stepMS) * time.Millisecond

	makeSleepStep := func(name string, weight int, msg string) jobs.Step {
		return jobs.Step{
			Name:      name,
			Weight:    weight,
			Resumable: true,
			Do: func(ctx context.Context, sc *jobs.StepContext) error {
				sc.Logf("Starting %s...", name)
				select {
				case <-time.After(stepDur):
					sc.Logf("%s", msg)
					return nil
				case <-ctx.Done():
					sc.Logf("Cancelled during %s", name)
					return ctx.Err()
				}
			},
		}
	}

	id, err := s.Jobs.Submit(r.Context(), jobs.Spec{
		Type:       "dev.demo",
		TargetType: "demo",
		TargetID:   "sample-site",
		Actor:      "web",
		Steps: []jobs.Step{
			makeSleepStep("Prepare environment", 20, "Workspace directories verified."),
			makeSleepStep("Render configuration", 30, "Staged config validated cleanly."),
			makeSleepStep("Reload services", 30, "FPM & Nginx reloaded with zero dropped requests."),
			makeSleepStep("Verify health probe", 20, "HTTP 200 OK in 14ms."),
		},
	})
	if err != nil {
		http.Error(w, fmt.Sprintf("submit demo job: %v", err), http.StatusInternalServerError)
		return
	}

	j, err := s.Jobs.Get(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	trig, _ := json.Marshal(map[string]any{"woodev:jobs-refresh": true})
	w.Header().Set("HX-Trigger", string(trig))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = components.JobProgress(jobToProgressProps(j)).Render(r.Context(), w)
}
