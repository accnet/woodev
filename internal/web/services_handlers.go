package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

// HardeningService exposes HRD-01..HRD-04 (drift detect/repair, crash-loop recovery, CPU/RAM stats, port migration).
type HardeningService interface {
	DetectDrift(ctx context.Context) ([]stack.DriftItem, error)
	RepairDrift(ctx context.Context, actor string) (jobs.JobID, error)
	DetectServiceRecoveryAlerts(ctx context.Context) []stack.RecoveryAlert
	SampleServiceStats(ctx context.Context) map[string]stack.ServiceStats
	MigratePorts(ctx context.Context, newHTTP, newHTTPS, newMailpit int, actor string) (jobs.JobID, error)
}

// ServiceImpact describes sites affected by stopping or restarting a shared service (STK-04).
type ServiceImpact struct {
	Service       string
	Action        string
	Summary       string
	AffectedSites []components.AffectedSiteItem
}

// StackService is the narrow application-layer interface required by /services and /stack routes.
type StackService interface {
	IsInitialized(ctx context.Context) bool
	Snapshot(ctx context.Context) stack.Snapshot
	HTTPPort(ctx context.Context) int
	ServiceImpact(ctx context.Context, service, action string) (ServiceImpact, error)
	StartStack(ctx context.Context, actor string) (jobs.JobID, error)
	StopStack(ctx context.Context, actor string) (jobs.JobID, error)
	RestartStack(ctx context.Context, actor string) (jobs.JobID, error)
	StartService(ctx context.Context, service, actor string) (jobs.JobID, error)
	StopService(ctx context.Context, service, actor string) (jobs.JobID, error)
	RestartService(ctx context.Context, service, actor string) (jobs.JobID, error)
}

func (s *Server) stackShellMeta(ctx context.Context) (tone, label string, httpPort int, activeJobs int) {
	tone, label = "muted", "Stack: Not initialized"
	if s.Stack != nil {
		httpPort = s.Stack.HTTPPort(ctx)
		if s.Stack.IsInitialized(ctx) {
			snap := s.Stack.Snapshot(ctx)
			switch snap.StackHealth {
			case "healthy":
				tone, label = "ok", "Stack: Healthy"
			case "degraded":
				tone, label = "warn", "Stack: Degraded"
			case "docker_unavailable":
				tone, label = "err", "Docker: Offline"
			default:
				tone, label = "muted", "Stack: Stopped"
			}
		}
	}
	if s.Jobs != nil {
		if list, err := s.Jobs.List(ctx, 50); err == nil {
			for _, j := range list {
				if j.Status == jobs.StatusQueued || j.Status == jobs.StatusRunning {
					activeJobs++
				}
			}
		}
	}
	return tone, label, httpPort, activeJobs
}

func (s *Server) activeStackJob(ctx context.Context) (*components.JobProgressProps, bool) {
	if s.Jobs == nil {
		return nil, false
	}
	list, err := s.Jobs.List(ctx, 20)
	if err != nil {
		return nil, false
	}
	for _, j := range list {
		if (j.Status == jobs.StatusQueued || j.Status == jobs.StatusRunning) &&
			(strings.HasPrefix(j.Type, "stack.") || strings.HasPrefix(j.Type, "service.")) {
			full, err := s.Jobs.Get(ctx, j.ID)
			if err == nil {
				p := jobToProgressProps(full)
				return &p, true
			}
			return nil, true
		}
	}
	return nil, false
}

func (s *Server) handleServicesPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	initOK := false
	var snap stack.Snapshot
	if s.Stack != nil {
		initOK = s.Stack.IsInitialized(ctx)
		snap = s.Stack.Snapshot(ctx)
	}
	activeJob, busy := s.activeStackJob(ctx)
	tone, label, httpPort, activeCount := s.stackShellMeta(ctx)

	var (
		driftItems     []stack.DriftItem
		recoveryAlerts []stack.RecoveryAlert
		svcStats       map[string]stack.ServiceStats
	)
	if s.Hardening != nil && initOK {
		if items, err := s.Hardening.DetectDrift(ctx); err == nil {
			driftItems = items
		}
		recoveryAlerts = s.Hardening.DetectServiceRecoveryAlerts(ctx)
		svcStats = s.Hardening.SampleServiceStats(ctx)
	}

	props := views.ServicesPageProps{
		Shell: components.ShellProps{
			Title:           "Services",
			ActiveNav:       "services",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        httpPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Initialized:    initOK,
		Snapshot:       snap,
		DriftItems:     driftItems,
		RecoveryAlerts: recoveryAlerts,
		ServiceStats:   svcStats,
		ActiveJob:      activeJob,
		Busy:           busy,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Target") == "main-content" {
		_ = views.ServicesContent(props).Render(ctx, w)
		return
	}
	_ = views.ServicesPage(props).Render(ctx, w)
}

func (s *Server) handleServicesTable(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	initOK := false
	var snap stack.Snapshot
	if s.Stack != nil {
		initOK = s.Stack.IsInitialized(ctx)
		snap = s.Stack.Snapshot(ctx)
	}
	_, busy := s.activeStackJob(ctx)
	var (
		driftItems     []stack.DriftItem
		recoveryAlerts []stack.RecoveryAlert
		svcStats       map[string]stack.ServiceStats
	)
	if s.Hardening != nil && initOK {
		if items, err := s.Hardening.DetectDrift(ctx); err == nil {
			driftItems = items
		}
		recoveryAlerts = s.Hardening.DetectServiceRecoveryAlerts(ctx)
		svcStats = s.Hardening.SampleServiceStats(ctx)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.ServicesTableWrap(initOK, snap, driftItems, recoveryAlerts, svcStats, busy).Render(ctx, w)
}

func (s *Server) handleStackRepairDrift(w http.ResponseWriter, r *http.Request) {
	if s.Hardening == nil {
		http.Error(w, "drift repair unavailable", http.StatusServiceUnavailable)
		return
	}
	jobID, err := s.Hardening.RepairDrift(r.Context(), "web")
	if err != nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(core.HTTPStatus(err))
		_, _ = fmt.Fprintf(w, `<div role="alert" class="rounded-md border border-[var(--status-err-fg)]/35 bg-[var(--status-err-bg)] px-4 py-2.5 text-[12.5px] text-[var(--status-err-fg)]">%s</div>`, err.Error())
		return
	}
	s.renderJobProgressFragment(w, r, jobID)
}

func (s *Server) handleServiceImpact(w http.ResponseWriter, r *http.Request) {
	if s.Stack == nil {
		http.Error(w, "stack service unavailable", http.StatusServiceUnavailable)
		return
	}
	svcName := r.PathValue("name")
	action := strings.TrimSpace(r.URL.Query().Get("action"))
	if action != "stop" && action != "restart" {
		action = "restart"
	}
	impact, err := s.Stack.ServiceImpact(r.Context(), svcName, action)
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}
	verb := "Restart"
	if action == "stop" {
		verb = "Stop"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = components.ImpactAnalysisDialog(components.ImpactAnalysisProps{
		ID:            fmt.Sprintf("impact-%s-%s", svcName, action),
		Title:         fmt.Sprintf("%s shared service %s?", verb, svcName),
		Summary:       impact.Summary,
		AffectedSites: impact.AffectedSites,
		DowntimeNote:  fmt.Sprintf("%d sites affected. Brief interruption (~1-3s) while container restarts.", len(impact.AffectedSites)),
		ActionLabel:   fmt.Sprintf("%s %s", verb, svcName),
		PostURL:       fmt.Sprintf("/services/%s/%s", svcName, action),
		Target:        "#services-active-job",
	}).Render(r.Context(), w)
}

func (s *Server) handleServiceAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Stack == nil {
			http.Error(w, "stack service unavailable", http.StatusServiceUnavailable)
			return
		}
		svcName := r.PathValue("name")
		var (
			id  jobs.JobID
			err error
		)
		switch action {
		case "start":
			id, err = s.Stack.StartService(r.Context(), svcName, "web")
		case "stop":
			id, err = s.Stack.StopService(r.Context(), svcName, "web")
		case "restart":
			id, err = s.Stack.RestartService(r.Context(), svcName, "web")
		default:
			http.Error(w, "invalid action", http.StatusBadRequest)
			return
		}
		s.respondStackJob(w, r, fmt.Sprintf("Service %s %s", svcName, action), id, err)
	}
}

func (s *Server) handleStackAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Stack == nil {
			http.Error(w, "stack service unavailable", http.StatusServiceUnavailable)
			return
		}
		var (
			id  jobs.JobID
			err error
		)
		switch action {
		case "start":
			id, err = s.Stack.StartStack(r.Context(), "web")
		case "stop":
			id, err = s.Stack.StopStack(r.Context(), "web")
		case "restart":
			id, err = s.Stack.RestartStack(r.Context(), "web")
		default:
			http.Error(w, "invalid action", http.StatusBadRequest)
			return
		}
		s.respondStackJob(w, r, fmt.Sprintf("Stack %s", action), id, err)
	}
}

func (s *Server) respondStackJob(w http.ResponseWriter, r *http.Request, title string, id jobs.JobID, err error) {
	if err != nil {
		trig, _ := json.Marshal(map[string]any{
			"woodev:modal-close": true,
			"woodev:toast": map[string]string{
				"tone":    "err",
				"title":   title + " failed",
				"message": err.Error(),
			},
		})
		w.Header().Set("HX-Trigger", string(trig))
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}

	trig, _ := json.Marshal(map[string]any{
		"woodev:modal-close":      true,
		"woodev:jobs-refresh":     true,
		"woodev:services-refresh": true,
		"woodev:toast": map[string]string{
			"tone":    "info",
			"title":   title,
			"message": fmt.Sprintf("Job %s started.", id),
		},
	})
	w.Header().Set("HX-Trigger", string(trig))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if s.Jobs != nil {
		if j, gErr := s.Jobs.Get(r.Context(), id); gErr == nil {
			_ = components.JobProgress(jobToProgressProps(j)).Render(r.Context(), w)
			return
		}
	}
	_, _ = fmt.Fprintf(w, `<div class="text-[12.5px] text-[var(--text-secondary)]">Started job %s.</div>`, id)
}
