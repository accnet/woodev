package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/web/components"
	"github.com/accnet/woodev/internal/web/views"
)

// OnboardingInitRequest captures user selections from the first-run wizard form.
type OnboardingInitRequest struct {
	WorkspacePath    string
	HTTPPort         int
	HTTPSPort        int
	MailpitPort      int
	DomainSuffix     string
	DefaultRuntimeID string
	AutoStart        bool
}

// OnboardingService is the narrow application-layer interface required by /onboarding routes.
type OnboardingService interface {
	IsInitialized(ctx context.Context) bool
	WorkspacePath() string
	Preflight(ctx context.Context) platform.PreflightReport
	SuggestPorts(ctx context.Context) platform.PortPlan
	StartInitJob(ctx context.Context, req OnboardingInitRequest, actor string) (jobs.JobID, error)
}

func (s *Server) activeOnboardingJob(ctx context.Context) *components.JobProgressProps {
	if s.Jobs == nil {
		return nil
	}
	list, err := s.Jobs.List(ctx, 20)
	if err != nil {
		return nil
	}
	for _, j := range list {
		if j.Type == "onboarding.init" && (j.Status == jobs.StatusQueued || j.Status == jobs.StatusRunning) {
			if full, err := s.Jobs.Get(ctx, j.ID); err == nil {
				p := jobToProgressProps(full)
				return &p
			}
		}
	}
	return nil
}

func (s *Server) handleRootRedirect(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if s.Onboarding != nil && !s.Onboarding.IsInitialized(r.Context()) {
		http.Redirect(w, r, "/onboarding", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/sites", http.StatusFound)
}

func (s *Server) handleOnboardingPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var rep platform.PreflightReport
	plan := platform.PortPlan{HTTP: 8080, HTTPS: 8443, Mailpit: 8025, Adminer: 8081, Panel: 7070}
	wsPath := ""
	initOK := false
	if s.Onboarding != nil {
		rep = s.Onboarding.Preflight(ctx)
		plan = s.Onboarding.SuggestPorts(ctx)
		wsPath = s.Onboarding.WorkspacePath()
		initOK = s.Onboarding.IsInitialized(ctx)
	}
	activeJob := s.activeOnboardingJob(ctx)
	tone, label, httpPort, activeCount := s.stackShellMeta(ctx)

	props := views.OnboardingPageProps{
		Shell: components.ShellProps{
			Title:           "Setup Wizard",
			ActiveNav:       "websites",
			CSRFToken:       CSRFTokenFromContext(ctx),
			Version:         s.Version,
			StackTone:       tone,
			StackLabel:      label,
			HTTPPort:        httpPort,
			ActiveJobs:      activeCount,
			DrawerActiveTab: "activity",
			EnableSSE:       true,
		},
		Report: rep,
		Form: views.OnboardingFormValues{
			WorkspacePath:    wsPath,
			HTTPPort:         plan.HTTP,
			HTTPSPort:        plan.HTTPS,
			MailpitPort:      plan.Mailpit,
			DomainSuffix:     ".localhost",
			DefaultRuntimeID: "php-8.3",
			AutoStart:        rep.Platform.SystemdActive,
			FieldErrors:      map[string]string{},
		},
		ActiveJob:   activeJob,
		Initialized: initOK,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.OnboardingPage(props).Render(ctx, w)
}

func (s *Server) handleOnboardingPreflight(w http.ResponseWriter, r *http.Request) {
	var rep platform.PreflightReport
	if s.Onboarding != nil {
		rep = s.Onboarding.Preflight(r.Context())
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.OnboardingPreflightList(rep).Render(r.Context(), w)
}

func (s *Server) handleOnboardingInit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Onboarding == nil {
		http.Error(w, "onboarding service unavailable", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form data", http.StatusBadRequest)
		return
	}

	httpPort, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("http_port")))
	httpsPort, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("https_port")))
	mailpitPort, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("mailpit_port")))
	wsPath := strings.TrimSpace(r.FormValue("workspace_path"))
	suffix := strings.TrimSpace(r.FormValue("domain_suffix"))
	if suffix == "" {
		suffix = ".localhost"
	}
	rtID := strings.TrimSpace(r.FormValue("default_runtime_id"))
	if rtID == "" {
		rtID = "php-8.3"
	}
	autoStart := r.FormValue("auto_start") == "on" || r.FormValue("auto_start") == "true"

	formVals := views.OnboardingFormValues{
		WorkspacePath:    wsPath,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     suffix,
		DefaultRuntimeID: rtID,
		AutoStart:        autoStart,
		FieldErrors:      map[string]string{},
	}

	// Re-check preflight blockers server-side
	rep := s.Onboarding.Preflight(ctx)
	if rep.HasBlockers {
		formVals.FormError = "Preflight checks reported blocking issues. Resolve all blockers before initializing."
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = views.OnboardingForm(formVals, true).Render(ctx, w)
		return
	}

	if wsPath == "" || strings.HasPrefix(wsPath, "/mnt/") {
		formVals.FieldErrors["workspace_path"] = "Workspace must be a Linux filesystem path (cannot be under /mnt/*)."
	}
	if httpPort < 1 || httpPort > 65535 {
		formVals.FieldErrors["http_port"] = "Enter a valid TCP port (1..65535)."
	}
	if httpsPort < 1 || httpsPort > 65535 || httpsPort == httpPort {
		formVals.FieldErrors["https_port"] = "HTTPS port must be valid and distinct from HTTP port."
	}
	if mailpitPort < 1 || mailpitPort > 65535 {
		formVals.FieldErrors["mailpit_port"] = "Enter a valid Mailpit TCP port."
	}
	if suffix != ".localhost" && suffix != ".test" {
		formVals.FieldErrors["domain_suffix"] = "Choose '.localhost' or '.test'."
	}
	if len(formVals.FieldErrors) > 0 {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = views.OnboardingForm(formVals, false).Render(ctx, w)
		return
	}

	id, err := s.Onboarding.StartInitJob(ctx, OnboardingInitRequest{
		WorkspacePath:    wsPath,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     suffix,
		DefaultRuntimeID: rtID,
		AutoStart:        autoStart,
	}, "web")
	if err != nil {
		var ae *core.AppError
		if errors.As(err, &ae) && ae.Field != "" {
			formVals.FieldErrors[ae.Field] = ae.Message
		} else {
			formVals.FormError = err.Error()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = views.OnboardingForm(formVals, false).Render(ctx, w)
		return
	}

	trig, _ := json.Marshal(map[string]any{
		"woodev:jobs-refresh": true,
		"woodev:toast": map[string]string{
			"tone":    "info",
			"title":   "Initializing stack",
			"message": fmt.Sprintf("Job %s started.", id),
		},
	})
	w.Header().Set("HX-Trigger", string(trig))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")

	if s.Jobs != nil {
		if j, gErr := s.Jobs.Get(ctx, id); gErr == nil {
			_ = views.OnboardingJobPanel(jobToProgressProps(j)).Render(ctx, w)
			return
		}
	}
	_, _ = fmt.Fprintf(w, `<div>Started onboarding job %s.</div>`, id)
}

func (s *Server) handleOnboardingStatusCTA(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if s.Onboarding != nil && s.Onboarding.IsInitialized(r.Context()) && s.activeOnboardingJob(r.Context()) == nil {
		_ = views.OnboardingCompleteBanner().Render(r.Context(), w)
		return
	}
	_, _ = fmt.Fprint(w, `<div id="onboarding-complete-cta" hx-get="/onboarding/status-cta" hx-trigger="woodev:jobs-refresh from:body delay:150ms" hx-swap="outerHTML"></div>`)
}

func (s *Server) handleSitesPlaceholder(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if s.Onboarding != nil && !s.Onboarding.IsInitialized(ctx) {
		http.Redirect(w, r, "/onboarding", http.StatusFound)
		return
	}
	tone, label, httpPort, activeCount := s.stackShellMeta(ctx)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = views.WebsitesPlaceholderPage(components.ShellProps{
		Title:           "Websites",
		ActiveNav:       "websites",
		CSRFToken:       CSRFTokenFromContext(ctx),
		Version:         s.Version,
		StackTone:       tone,
		StackLabel:      label,
		HTTPPort:        httpPort,
		ActiveJobs:      activeCount,
		DrawerActiveTab: "activity",
		EnableSSE:       true,
	}).Render(ctx, w)
}
