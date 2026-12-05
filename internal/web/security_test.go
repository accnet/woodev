package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecurityMiddlewareTable(t *testing.T) {
	srv := NewServer(7070, "test-bootstrap-secret", nil)
	srv.Mux.HandleFunc("GET /protected", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok:" + CSRFTokenFromContext(r.Context())))
	})
	srv.Mux.HandleFunc("POST /action", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("mutated"))
	})
	srv.Mux.HandleFunc("GET /terminal/site/shop", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ws-allowed"))
	})
	srv.Mux.HandleFunc("GET /panic", func(w http.ResponseWriter, r *http.Request) {
		panic("boom")
	})
	handler := srv.HTTP.Handler

	// First obtain a real session + CSRF cookie via /auth?token=...
	authReq := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7070/auth?token=test-bootstrap-secret", nil)
	authReq.Host = "127.0.0.1:7070"
	authRec := httptest.NewRecorder()
	handler.ServeHTTP(authRec, authReq)
	if authRec.Code != http.StatusFound {
		t.Fatalf("/auth status = %d, want 302", authRec.Code)
	}
	cookies := authRec.Result().Cookies()
	var sessCookie, csrfCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == sessionCookieName {
			sessCookie = c
		}
		if c.Name == csrfCookieName {
			csrfCookie = c
		}
	}
	if sessCookie == nil || !sessCookie.HttpOnly || sessCookie.SameSite != http.SameSiteStrictMode {
		t.Fatalf("invalid session cookie: %+v", sessCookie)
	}
	if csrfCookie == nil || csrfCookie.Value == "" {
		t.Fatalf("missing csrf cookie")
	}

	tests := []struct {
		name       string
		method     string
		path       string
		host       string
		origin     string
		upgradeWS  bool
		withSess   bool
		csrfHeader string
		wantCode   int
	}{
		{"DNS rebinding evil.com blocked", http.MethodGet, "/protected", "evil.com:7070", "", false, true, "", http.StatusMisdirectedRequest},
		{"Host evil.com on /auth blocked", http.MethodGet, "/auth?token=test-bootstrap-secret", "evil.com", "", false, false, "", http.StatusMisdirectedRequest},
		{"Invalid bootstrap token blocked", http.MethodGet, "/auth?token=wrong", "127.0.0.1:7070", "", false, false, "", http.StatusForbidden},
		{"Unauthenticated GET blocked", http.MethodGet, "/protected", "127.0.0.1:7070", "", false, false, "", http.StatusUnauthorized},
		{"Authenticated GET succeeds", http.MethodGet, "/protected", "127.0.0.1:7070", "", false, true, "", http.StatusOK},
		{"Authenticated GET via localhost succeeds", http.MethodGet, "/protected", "localhost:7070", "", false, true, "", http.StatusOK},
		{"POST missing Origin blocked", http.MethodPost, "/action", "127.0.0.1:7070", "", false, true, csrfCookie.Value, http.StatusForbidden},
		{"POST evil Origin blocked", http.MethodPost, "/action", "127.0.0.1:7070", "https://evil.com", false, true, csrfCookie.Value, http.StatusForbidden},
		{"POST missing CSRF blocked", http.MethodPost, "/action", "127.0.0.1:7070", "http://127.0.0.1:7070", false, true, "", http.StatusForbidden},
		{"POST wrong CSRF blocked", http.MethodPost, "/action", "127.0.0.1:7070", "http://127.0.0.1:7070", false, true, "wrong-csrf", http.StatusForbidden},
		{"POST valid Origin + Session + CSRF succeeds", http.MethodPost, "/action", "127.0.0.1:7070", "http://127.0.0.1:7070", false, true, csrfCookie.Value, http.StatusOK},
		{"WS missing Origin blocked", http.MethodGet, "/terminal/site/shop", "127.0.0.1:7070", "", true, true, "", http.StatusForbidden},
		{"WS evil Origin blocked", http.MethodGet, "/terminal/site/shop", "127.0.0.1:7070", "https://evil.com", true, true, "", http.StatusForbidden},
		{"WS valid Origin + Session succeeds", http.MethodGet, "/terminal/site/shop", "127.0.0.1:7070", "http://127.0.0.1:7070", true, true, "", http.StatusOK},
		{"Panic recovered cleanly", http.MethodGet, "/panic", "127.0.0.1:7070", "", false, true, "", http.StatusInternalServerError},
		{"Static asset accessible without session", http.MethodGet, "/assets/app.css", "127.0.0.1:7070", "", false, false, "", http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, nil)
			req.Host = tc.host
			if tc.origin != "" {
				req.Header.Set("Origin", tc.origin)
			}
			if tc.upgradeWS {
				req.Header.Set("Connection", "Upgrade")
				req.Header.Set("Upgrade", "websocket")
			}
			if tc.withSess {
				req.AddCookie(sessCookie)
				req.AddCookie(csrfCookie)
			}
			if tc.csrfHeader != "" {
				req.Header.Set(csrfHeaderName, tc.csrfHeader)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.wantCode {
				t.Errorf("status = %d, want %d (body=%q)", rec.Code, tc.wantCode, strings.TrimSpace(rec.Body.String()))
			}
			if rec.Header().Get("X-Request-ID") == "" {
				t.Errorf("missing X-Request-ID header")
			}
		})
	}
}
