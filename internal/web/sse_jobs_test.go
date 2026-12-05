package web

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
)

type fakeJobService struct {
	mu        sync.Mutex
	items     map[jobs.JobID]*jobs.Job
	order     []jobs.JobID
	cancelled map[jobs.JobID]bool
}

func newFakeJobService() *fakeJobService {
	return &fakeJobService{
		items:     make(map[jobs.JobID]*jobs.Job),
		cancelled: make(map[jobs.JobID]bool),
	}
}

func (f *fakeJobService) seed(j *jobs.Job) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.items[j.ID] = j
	f.order = append([]jobs.JobID{j.ID}, f.order...)
}

func (f *fakeJobService) Get(_ context.Context, id jobs.JobID) (*jobs.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.items[id]
	if !ok {
		return nil, core.NotFoundError("not found", "", nil)
	}
	cp := *j
	return &cp, nil
}

func (f *fakeJobService) List(_ context.Context, limit int) ([]jobs.Job, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]jobs.Job, 0, len(f.order))
	for _, id := range f.order {
		if len(out) >= limit {
			break
		}
		out = append(out, *f.items[id])
	}
	return out, nil
}

func (f *fakeJobService) Cancel(id jobs.JobID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	j, ok := f.items[id]
	if !ok {
		return core.NotFoundError("not found", "", nil)
	}
	f.cancelled[id] = true
	j.Status = jobs.StatusCancelled
	return nil
}

func (f *fakeJobService) Submit(_ context.Context, spec jobs.Spec) (jobs.JobID, error) {
	id := jobs.JobID("j_fake_01")
	f.seed(&jobs.Job{
		ID:          id,
		Type:        spec.Type,
		TargetID:    spec.TargetID,
		Status:      jobs.StatusRunning,
		ProgressPct: 25,
	})
	return id, nil
}

func TestSSETopicFilteringAndHeartbeat(t *testing.T) {
	bus := events.NewBus(nil, 16)
	srv := NewServer(18081, "sse-tok", nil)
	srv.Bus = bus
	srv.SSEHeartbeat = 40 * time.Millisecond

	ts := httptest.NewServer(srv.HTTP.Handler)
	defer ts.Close()

	// Auth via /auth
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	authReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth?token=sse-tok", nil)
	authReq.Host = "127.0.0.1:18081"
	authResp, err := client.Do(authReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = authResp.Body.Close()
	cookies := authResp.Cookies()

	// Subscribe only to topic=jobs and job_id=j_target
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/events?topics=jobs&job_id=j_target", nil)
	sseReq.Host = "127.0.0.1:18081"
	for _, c := range cookies {
		sseReq.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	// Publish filtered-out events + target event after brief pause
	go func() {
		time.Sleep(60 * time.Millisecond)
		bus.PublishSiteStatus(events.SiteStatusChangedPayload{Slug: "ignored-topic"})
		bus.PublishJobUpdated(events.JobUpdatedPayload{JobID: "j_other", Status: "running", ProgressPct: 50})
		bus.PublishJobUpdated(events.JobUpdatedPayload{JobID: "j_target", Status: "succeeded", ProgressPct: 100})
	}()

	scanner := bufio.NewScanner(resp.Body)
	var sawConnected, sawPing, sawTarget, sawUnwanted bool
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "event: connected") {
			sawConnected = true
		}
		if line == ": ping" {
			sawPing = true
		}
		if strings.Contains(line, "ignored-topic") || strings.Contains(line, "j_other") {
			sawUnwanted = true
		}
		if strings.Contains(line, `"job_id":"j_target"`) {
			sawTarget = true
			if sawConnected && sawPing {
				break
			}
		}
	}

	if !sawConnected {
		t.Error("did not receive connected event")
	}
	if !sawPing {
		t.Error("did not receive heartbeat ping")
	}
	if !sawTarget {
		t.Error("did not receive matching JobUpdated event")
	}
	if sawUnwanted {
		t.Error("received event that should have been filtered out")
	}
}

func TestJobHandlersDrawerDetailCancelAndSessionRestart(t *testing.T) {
	fake := newFakeJobService()
	fake.seed(&jobs.Job{
		ID:          "j_100",
		Type:        "site.create",
		TargetID:    "shop",
		Status:      jobs.StatusRunning,
		ProgressPct: 45,
		Steps: []jobs.JobStepView{
			{Seq: 1, Name: "Create workspace", Status: jobs.StepDone, Output: "dir ok"},
			{Seq: 2, Name: "Install WordPress", Status: jobs.StepRunning, Output: "downloading..."},
		},
	})

	srv1 := NewServer(18082, "persist-tok", nil)
	srv1.Jobs = fake
	srv1.RegisterDevRoutes()

	// Authenticate against srv1
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18082/auth?token=persist-tok", nil)
	req.Host = "127.0.0.1:18082"
	rec := httptest.NewRecorder()
	srv1.HTTP.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusFound {
		t.Fatalf("auth code = %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	var csrfVal string
	for _, c := range cookies {
		if c.Name == csrfCookieName {
			csrfVal = c.Value
		}
	}

	// Simulate server restart: new Server instance with same bootstrapToken, empty RAM session map!
	srv2 := NewServer(18082, "persist-tok", nil)
	srv2.Jobs = fake
	srv2.RegisterDevRoutes()

	// Drawer renders real seeded job using cookie from srv1
	drawerReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18082/jobs/drawer", nil)
	drawerReq.Host = "127.0.0.1:18082"
	for _, c := range cookies {
		drawerReq.AddCookie(c)
	}
	drawerRec := httptest.NewRecorder()
	srv2.HTTP.Handler.ServeHTTP(drawerRec, drawerReq)
	if drawerRec.Code != http.StatusOK {
		t.Fatalf("drawer after restart status = %d, want 200", drawerRec.Code)
	}
	if !strings.Contains(drawerRec.Body.String(), "site.create") || !strings.Contains(drawerRec.Body.String(), "j_100") {
		t.Fatalf("drawer body missing seeded job: %s", drawerRec.Body.String())
	}

	// Badge shows 1 running
	badgeReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18082/jobs/badge", nil)
	badgeReq.Host = "127.0.0.1:18082"
	for _, c := range cookies {
		badgeReq.AddCookie(c)
	}
	badgeRec := httptest.NewRecorder()
	srv2.HTTP.Handler.ServeHTTP(badgeRec, badgeReq)
	if !strings.Contains(badgeRec.Body.String(), "Jobs: 1 running") {
		t.Fatalf("badge body = %s, want Jobs: 1 running", badgeRec.Body.String())
	}

	// Cancel job via POST with CSRF
	cancelReq := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18082/jobs/j_100/cancel", nil)
	cancelReq.Host = "127.0.0.1:18082"
	cancelReq.Header.Set("Origin", "http://127.0.0.1:18082")
	cancelReq.Header.Set("X-CSRF-Token", csrfVal)
	for _, c := range cookies {
		cancelReq.AddCookie(c)
	}
	cancelRec := httptest.NewRecorder()
	srv2.HTTP.Handler.ServeHTTP(cancelRec, cancelReq)
	if cancelRec.Code != http.StatusOK {
		t.Fatalf("cancel status = %d, body = %s", cancelRec.Code, cancelRec.Body.String())
	}
	if !fake.cancelled["j_100"] {
		t.Error("expected j_100 to be cancelled")
	}
	if !strings.Contains(cancelRec.Body.String(), "cancelled") {
		t.Errorf("cancel response missing cancelled badge: %s", cancelRec.Body.String())
	}
}
