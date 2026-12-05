package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/stack"
)

type stubSiteService struct {
	mu      sync.Mutex
	sites   map[string]*site.Site
	secrets map[string]map[site.SecretKind]string
	jobSvc  *fakeJobService
	failFor map[string]string // slug -> step failure message (creates rolled_back job)
}

func newStubSiteService(j *fakeJobService) *stubSiteService {
	return &stubSiteService{
		sites:   map[string]*site.Site{},
		secrets: map[string]map[site.SecretKind]string{},
		jobSvc:  j,
		failFor: map[string]string{},
	}
}

func (s *stubSiteService) Create(_ context.Context, raw site.CreateRequest, _ string) (jobs.JobID, string, error) {
	req, domain, err := site.NormalizeCreateRequest(raw, ".localhost", "php-8.3")
	if err != nil {
		return "", "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.sites[req.Slug]; exists {
		return "", "", core.ConflictError("slug already exists", "", nil)
	}
	id := jobs.JobID("j_create_" + req.Slug)
	if failMsg, shouldFail := s.failFor[req.Slug]; shouldFail {
		s.jobSvc.seed(&jobs.Job{
			ID:           id,
			Type:         "site.create",
			TargetID:     req.Slug,
			Status:       jobs.StatusRolledBack,
			ProgressPct:  45,
			ErrorMessage: failMsg,
			Steps: []jobs.JobStepView{
				{Seq: 0, Name: site.StepValidateAndAllocate, Status: jobs.StepRolledBack},
				{Seq: 1, Name: site.StepProvisionDatabase, Status: jobs.StepFailed, ErrorMessage: failMsg},
			},
		})
		return id, req.Slug, nil
	}

	s.sites[req.Slug] = &site.Site{
		ID:        "s_" + req.Slug,
		Slug:      req.Slug,
		Name:      req.Name,
		Domain:    domain,
		Kind:      req.Kind,
		RuntimeID: req.RuntimeID,
		UID:       20001,
		DBName:    "wp_" + strings.ReplaceAll(req.Slug, "-", "_"),
		DBUser:    "u_" + strings.ReplaceAll(req.Slug, "-", "_"),
		Enabled:   true,
		Lifecycle: site.LifecycleReady,
		WPVersion: req.WPVersion,
		WPEnvType: "local",
	}
	s.secrets[req.Slug] = map[site.SecretKind]string{
		site.SecretWPAdminUser:     req.AdminUser,
		site.SecretWPAdminPassword: "generated-secret-pass-99",
		site.SecretDBPassword:      "db-secret-pass-32chars",
	}
	s.jobSvc.seed(&jobs.Job{
		ID:          id,
		Type:        "site.create",
		TargetID:    req.Slug,
		Status:      jobs.StatusSucceeded,
		ProgressPct: 100,
		Steps: []jobs.JobStepView{
			{Seq: 0, Name: site.StepValidateAndAllocate, Status: jobs.StepDone},
			{Seq: 1, Name: site.StepVerifyHealth, Status: jobs.StepDone},
		},
	})
	return id, req.Slug, nil
}

func (s *stubSiteService) Get(_ context.Context, slug string) (*site.Site, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, ok := s.sites[slug]
	if !ok {
		return nil, core.NotFoundError("site not found", "", nil)
	}
	cp := *st
	return &cp, nil
}

func (s *stubSiteService) List(_ context.Context, f site.ListFilter) ([]site.Site, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := strings.ToLower(strings.TrimSpace(f.Query))
	out := make([]site.Site, 0, len(s.sites))
	for _, st := range s.sites {
		if q != "" && !strings.Contains(strings.ToLower(st.Name), q) && !strings.Contains(strings.ToLower(st.Slug), q) && !strings.Contains(strings.ToLower(st.Domain), q) {
			continue
		}
		if f.Status != "" && f.Status != "all" && string(st.Lifecycle) != f.Status {
			continue
		}
		if f.RuntimeID != "" && f.RuntimeID != "all" && st.RuntimeID != f.RuntimeID {
			continue
		}
		out = append(out, *st)
	}
	sort.Slice(out, func(i, j int) bool {
		switch f.SortBy {
		case "name":
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		case "domain":
			return out[i].Domain < out[j].Domain
		case "lifecycle":
			return out[i].Lifecycle < out[j].Lifecycle
		default:
			if out[i].CreatedAt == out[j].CreatedAt {
				return out[i].Slug < out[j].Slug
			}
			return out[i].CreatedAt > out[j].CreatedAt
		}
	})
	return out, nil
}

func (s *stubSiteService) Enable(_ context.Context, slug, _ string) (jobs.JobID, error) {
	return jobs.JobID("j_enable_" + slug), nil
}

func (s *stubSiteService) Disable(_ context.Context, slug, _ string) (jobs.JobID, error) {
	return jobs.JobID("j_disable_" + slug), nil
}

func (s *stubSiteService) Delete(_ context.Context, slug string, _ bool, _ string) (jobs.JobID, error) {
	return jobs.JobID("j_delete_" + slug), nil
}

func (s *stubSiteService) RevealSecret(_ context.Context, slug string, kind site.SecretKind) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.secrets[slug]; ok {
		return m[kind], nil
	}
	return "", core.NotFoundError("secret not found", "", nil)
}

func TestSiteCreateFormValidationAndSubmitHandlers(t *testing.T) {
	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.failFor["boom-site"] = "mariadb unreachable"

	srv := NewServer(18094, "site04-tok", nil)
	srv.Jobs = fakeJobs
	srv.Sites = stubSites
	srv.Stack = &stubStackService{
		initialized: true,
		jobSvc:      fakeJobs,
		snap: stack.Snapshot{
			DockerReachable: true,
			StackHealth:     "healthy",
			Services: []stack.ServiceStatus{
				{Name: "nginx", Observed: "running", Health: "healthy"},
				{Name: "mariadb", Observed: "running", Health: "healthy"},
				{Name: "php-8.3", Observed: "running", Health: "healthy"},
			},
		},
	}

	// Authenticate
	authReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18094/auth?token=site04-tok", nil)
	authReq.Host = "127.0.0.1:18094"
	authRec := httptest.NewRecorder()
	srv.HTTP.Handler.ServeHTTP(authRec, authReq)
	cookies := authRec.Result().Cookies()
	var csrfVal string
	for _, c := range cookies {
		if c.Name == csrfCookieName {
			csrfVal = c.Value
		}
	}

	doPost := func(path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:18094"+path, strings.NewReader(form.Encode()))
		req.Host = "127.0.0.1:18094"
		req.Header.Set("Origin", "http://127.0.0.1:18094")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-CSRF-Token", csrfVal)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		srv.HTTP.Handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Inline validate valid slug
	valOK := doPost("/sites/validate", url.Values{"slug": {"acme-shop"}, "domain_suffix": {".localhost"}})
	if valOK.Code != http.StatusOK || !strings.Contains(valOK.Body.String(), "http://acme-shop.localhost:8080") {
		t.Fatalf("validate ok: code=%d body=%q", valOK.Code, valOK.Body.String())
	}

	// 2. Inline validate reserved slug -> Invalid feedback
	valBad := doPost("/sites/validate", url.Values{"slug": {"nginx"}, "domain_suffix": {".localhost"}})
	if valBad.Code != http.StatusOK || !strings.Contains(valBad.Body.String(), `data-domain-valid="false"`) {
		t.Fatalf("validate reserved: code=%d body=%q", valBad.Code, valBad.Body.String())
	}

	// 3. Submit reserved slug -> 422 with inline field error
	subBad := doPost("/sites", url.Values{"name": {"Nginx Test"}, "slug": {"nginx"}, "kind": {"wp"}})
	if subBad.Code != http.StatusUnprocessableEntity || !strings.Contains(subBad.Body.String(), "reserved") {
		t.Fatalf("submit reserved: code=%d body=%q", subBad.Code, subBad.Body.String())
	}

	// 4. Submit valid WooCommerce site -> 200 with Ready Summary Box & credentials
	subOK := doPost("/sites", url.Values{"name": {"Acme Store"}, "slug": {"acme-store"}, "kind": {"woo"}, "wp_debug": {"true"}})
	if subOK.Code != http.StatusOK || !strings.Contains(subOK.Body.String(), "site-created-summary") || !strings.Contains(subOK.Body.String(), "generated-secret-pass-99") {
		t.Fatalf("submit ok: code=%d body=%q", subOK.Code, subOK.Body.String())
	}

	// 5. Submit failing job -> displays rollback confirmation + Edit Form button
	subFail := doPost("/sites", url.Values{"name": {"Boom Site"}, "slug": {"boom-site"}, "kind": {"wp"}})
	if subFail.Code != http.StatusOK || !strings.Contains(subFail.Body.String(), "rolled back cleanly") || !strings.Contains(subFail.Body.String(), "mariadb unreachable") {
		t.Fatalf("submit fail: code=%d body=%q", subFail.Code, subFail.Body.String())
	}
}
