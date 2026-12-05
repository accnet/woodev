package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/stack"
	"github.com/accnet/woodev/internal/web/components"
)

type stubStackService struct {
	initialized bool
	snap        stack.Snapshot
	impact      ServiceImpact
	lastAction  string
	jobSvc      *fakeJobService
}

func (s *stubStackService) IsInitialized(context.Context) bool { return s.initialized }
func (s *stubStackService) Snapshot(context.Context) stack.Snapshot {
	return s.snap
}
func (s *stubStackService) HTTPPort(context.Context) int { return 8080 }
func (s *stubStackService) ServiceImpact(_ context.Context, service, action string) (ServiceImpact, error) {
	imp := s.impact
	imp.Service = service
	imp.Action = action
	return imp, nil
}
func (s *stubStackService) submitAction(kind, target string) (jobs.JobID, error) {
	s.lastAction = kind + ":" + target
	id := jobs.JobID("j_stk_1")
	s.jobSvc.seed(&jobs.Job{
		ID:          id,
		Type:        kind,
		TargetID:    target,
		Status:      jobs.StatusRunning,
		ProgressPct: 30,
	})
	return id, nil
}
func (s *stubStackService) StartStack(context.Context, string) (jobs.JobID, error) {
	return s.submitAction("stack.start", "woodev")
}
func (s *stubStackService) StopStack(context.Context, string) (jobs.JobID, error) {
	return s.submitAction("stack.stop", "woodev")
}
func (s *stubStackService) RestartStack(context.Context, string) (jobs.JobID, error) {
	return s.submitAction("stack.restart", "woodev")
}
func (s *stubStackService) StartService(_ context.Context, svc, _ string) (jobs.JobID, error) {
	return s.submitAction("service.start", svc)
}
func (s *stubStackService) StopService(_ context.Context, svc, _ string) (jobs.JobID, error) {
	return s.submitAction("service.stop", svc)
}
func (s *stubStackService) RestartService(_ context.Context, svc, _ string) (jobs.JobID, error) {
	return s.submitAction("service.restart", svc)
}

func TestServicesPageStatesAndImpactDialog(t *testing.T) {
	fakeJobs := newFakeJobService()
	stub := &stubStackService{
		initialized: false,
		jobSvc:      fakeJobs,
	}
	srv := NewServer(18090, "stk04-tok", nil)
	srv.Jobs = fakeJobs
	srv.Stack = stub

	// Auth
	authReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18090/auth?token=stk04-tok", nil)
	authReq.Host = "127.0.0.1:18090"
	authRec := httptest.NewRecorder()
	srv.HTTP.Handler.ServeHTTP(authRec, authReq)
	cookies := authRec.Result().Cookies()
	var csrfVal string
	for _, c := range cookies {
		if c.Name == csrfCookieName {
			csrfVal = c.Value
		}
	}

	doReq := func(method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1:18090"+path, nil)
		req.Host = "127.0.0.1:18090"
		for _, c := range cookies {
			req.AddCookie(c)
		}
		if method == http.MethodPost {
			req.Header.Set("Origin", "http://127.0.0.1:18090")
			req.Header.Set("X-CSRF-Token", csrfVal)
		}
		rec := httptest.NewRecorder()
		srv.HTTP.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Empty / not initialized state shows onboarding CTA
	rec1 := doReq(http.MethodGet, "/services")
	if rec1.Code != http.StatusOK || !strings.Contains(rec1.Body.String(), "not initialized yet") {
		t.Fatalf("empty state mismatch: code=%d", rec1.Code)
	}

	// 2. Docker unreachable error banner
	stub.initialized = true
	stub.snap = stack.Snapshot{
		DockerReachable: false,
		DockerError:     "dial unix /var/run/docker.sock: connection refused",
		StackHealth:     "docker_unavailable",
	}
	rec2 := doReq(http.MethodGet, "/services/table")
	if !strings.Contains(rec2.Body.String(), "Docker Engine is unreachable") {
		t.Fatalf("docker error banner missing")
	}

	// 3. Running services table + unexpected stopped row
	stub.snap = stack.Snapshot{
		DockerReachable: true,
		StackHealth:     "degraded",
		Services: []stack.ServiceStatus{
			{Name: "php-8.3", Role: "php", Image: "woodev/php-8.3:local", Ports: "unix-socket", Observed: "running", Health: "healthy", DisplayState: "running", Since: time.Now().Add(-5 * time.Minute)},
			{Name: "mariadb", Role: "database", Image: "mariadb:11.4", Ports: "internal:3306", Observed: "stopped", Health: "none", Unexpected: true, DisplayState: "stopped (unexpected)", LastError: "exited unexpectedly"},
		},
	}
	rec3 := doReq(http.MethodGet, "/services/table")
	body3 := rec3.Body.String()
	if !strings.Contains(body3, "php-8.3") || !strings.Contains(body3, "stopped (unexpected)") {
		t.Fatalf("services table missing rows: %s", body3)
	}

	// 4. Impact dialog lists affected sites
	stub.impact = ServiceImpact{
		Summary: "Websites on php-8.3 will briefly pause.",
		AffectedSites: []components.AffectedSiteItem{
			{Name: "My Shop", Domain: "my-shop.localhost:8080", Status: "ready"},
		},
	}
	rec4 := doReq(http.MethodGet, "/services/php-8.3/impact?action=restart")
	body4 := rec4.Body.String()
	if rec4.Code != http.StatusOK || !strings.Contains(body4, "My Shop") || !strings.Contains(body4, "my-shop.localhost:8080") {
		t.Fatalf("impact dialog missing site details: code=%d body=%s", rec4.Code, body4)
	}

	// 5. POST /services/php-8.3/restart triggers job and returns JobProgress + modal-close header
	rec5 := doReq(http.MethodPost, "/services/php-8.3/restart")
	if rec5.Code != http.StatusOK || stub.lastAction != "service.restart:php-8.3" {
		t.Fatalf("restart action failed: code=%d lastAction=%q", rec5.Code, stub.lastAction)
	}
	if !strings.Contains(rec5.Header().Get("HX-Trigger"), "woodev:modal-close") {
		t.Errorf("expected woodev:modal-close in HX-Trigger, got %q", rec5.Header().Get("HX-Trigger"))
	}
}
