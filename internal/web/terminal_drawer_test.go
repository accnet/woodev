package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/site"
)

func TestTerminalDrawerHandler(t *testing.T) {
	fakeJobs := newFakeJobService()
	stubSites := newStubSiteService(fakeJobs)
	stubSites.sites["shop-ready"] = &site.Site{
		ID: "s1", Slug: "shop-ready", Name: "Shop Ready", Domain: "shop-ready.localhost",
		Kind: site.KindWordPress, RuntimeID: "php-8.3", UID: 20001,
		Lifecycle: site.LifecycleReady,
	}
	stubSites.sites["shop-disabled"] = &site.Site{
		ID: "s2", Slug: "shop-disabled", Name: "Shop Disabled", Domain: "shop-disabled.localhost",
		Kind: site.KindWordPress, RuntimeID: "php-8.3", UID: 20002,
		Lifecycle: site.LifecycleDisabled,
	}

	srv := NewServer(18480, "drawer-tok", nil)
	srv.Sites = stubSites

	// Authenticate via /auth to get valid session cookie.
	authReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18480/auth?token=drawer-tok", nil)
	authReq.Host = "127.0.0.1:18480"
	authRec := httptest.NewRecorder()
	srv.HTTP.Handler.ServeHTTP(authRec, authReq)
	cookies := authRec.Result().Cookies()

	// 1. Default drawer lists ready sites only and does not auto-open.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18480/terminal/drawer", nil)
	req.Host = "127.0.0.1:18480"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	srv.HTTP.Handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /terminal/drawer status=%d body=%s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `data-terminal-workspace="true"`) {
		t.Errorf("missing terminal workspace root")
	}
	if !strings.Contains(body, "shop-ready") {
		t.Errorf("expected ready site in select options")
	}
	if strings.Contains(body, "shop-disabled") {
		t.Errorf("disabled site should not appear in terminal site selector")
	}
	if !strings.Contains(body, `data-auto-open="false"`) {
		t.Errorf("expected auto-open=false when slug query omitted")
	}

	// 2. Request with ?slug=shop-ready&mode=wp auto-opens WP-CLI mode.
	req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:18480/terminal/drawer?slug=shop-ready&mode=wp", nil)
	req2.Host = "127.0.0.1:18480"
	for _, c := range cookies {
		req2.AddCookie(c)
	}
	rec2 := httptest.NewRecorder()
	srv.HTTP.Handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("GET /terminal/drawer?slug=shop-ready&mode=wp status=%d", rec2.Code)
	}
	body2 := rec2.Body.String()
	if !strings.Contains(body2, `data-auto-open="true"`) || !strings.Contains(body2, `data-initial-mode="wp"`) {
		t.Errorf("expected auto-open=true and initial-mode=wp, got:\n%s", body2)
	}
}
