package web

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookieName = "woodev_session"
	csrfCookieName    = "woodev_csrf"
	csrfHeaderName    = "X-CSRF-Token"
)

type ctxKey string

const (
	ctxKeyRequestID ctxKey = "request_id"
	ctxKeyCSRFToken ctxKey = "csrf_token"
)

// RequestIDFromContext returns the request ID assigned by middleware.
func RequestIDFromContext(ctx context.Context) string {
	v, _ := ctx.Value(ctxKeyRequestID).(string)
	return v
}

// CSRFTokenFromContext returns the active CSRF token for rendering into <body hx-headers>.
func CSRFTokenFromContext(ctx context.Context) string {
	v, _ := ctx.Value(ctxKeyCSRFToken).(string)
	return v
}

// SecurityConfig configures ADR-013 panel security controls.
type SecurityConfig struct {
	Port           int
	BootstrapToken string // if empty, generated randomly
	Logger         *slog.Logger
}

type sessionEntry struct {
	csrfToken string
	createdAt time.Time
}

// Security manages Host allowlist, Origin checks, sessions, CSRF, and bootstrap auth.
type Security struct {
	allowedHosts   map[string]bool
	allowedOrigins map[string]bool
	logger         *slog.Logger

	mu             sync.RWMutex
	bootstrapToken string
	sessions       map[string]sessionEntry
}

// NewSecurity creates the ADR-013 security controller bound to loopback on port.
func NewSecurity(cfg SecurityConfig) *Security {
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	tok := strings.TrimSpace(cfg.BootstrapToken)
	if tok == "" {
		tok = randomToken(32)
	}
	hosts := map[string]bool{
		fmt.Sprintf("127.0.0.1:%d", cfg.Port): true,
		fmt.Sprintf("localhost:%d", cfg.Port): true,
		fmt.Sprintf("[::1]:%d", cfg.Port):     true,
	}
	origins := map[string]bool{
		fmt.Sprintf("http://127.0.0.1:%d", cfg.Port): true,
		fmt.Sprintf("http://localhost:%d", cfg.Port): true,
		fmt.Sprintf("http://[::1]:%d", cfg.Port):     true,
	}
	return &Security{
		allowedHosts:   hosts,
		allowedOrigins: origins,
		logger:         cfg.Logger,
		bootstrapToken: tok,
		sessions:       make(map[string]sessionEntry),
	}
}

// BootstrapToken returns the current bootstrap token for `woodev open`.
func (s *Security) BootstrapToken() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.bootstrapToken
}

// BootstrapURL returns the local authentication URL for `woodev open`.
func (s *Security) BootstrapURL(port int) string {
	return fmt.Sprintf("http://127.0.0.1:%d/auth?token=%s", port, s.BootstrapToken())
}

// HandleBootstrapAuth handles GET /auth?token=... by setting HttpOnly session + CSRF cookies and redirecting to /.
func (s *Security) HandleBootstrapAuth(w http.ResponseWriter, r *http.Request) {
	provided := r.URL.Query().Get("token")
	s.mu.RLock()
	expected := s.bootstrapToken
	s.mu.RUnlock()

	if len(provided) == 0 || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		http.Error(w, "Invalid or expired bootstrap token. Run `woodev open` for a valid login link.", http.StatusForbidden)
		return
	}

	csrf := randomToken(24)
	sid := s.issueSignedSession(csrf)

	s.mu.Lock()
	s.sessions[sid] = sessionEntry{csrfToken: csrf, createdAt: time.Now().UTC()}
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   7 * 24 * 3600,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     csrfCookieName,
		Value:    csrf,
		Path:     "/",
		HttpOnly: false, // readable by HTMX/client if needed alongside meta/hx-headers
		SameSite: http.SameSiteStrictMode,
		MaxAge:   7 * 24 * 3600,
	})

	next := r.URL.Query().Get("next")
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") {
		next = "/"
	}
	http.Redirect(w, r, next, http.StatusFound)
}

// Wrap applies the full ADR-013 middleware stack:
// RequestID -> Recover -> StructuredLog -> HostAllowlist -> OriginCheck -> Session & CSRF.
func (s *Security) Wrap(next http.Handler) http.Handler {
	return s.withRequestID(
		s.withRecover(
			s.withLogging(
				s.withSecurityHeaders(
					s.withHostAllowlist(
						s.withOriginAndAuth(next),
					),
				),
			),
		),
	)
}

func (s *Security) withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := randomToken(8)
		w.Header().Set("X-Request-ID", rid)
		ctx := context.WithValue(r.Context(), ctxKeyRequestID, rid)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Security) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.logger.Error("http handler panic recovered",
					slog.String("request_id", RequestIDFromContext(r.Context())),
					slog.String("path", r.URL.Path),
					slog.Any("panic", rec),
				)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

func (sw *statusWriter) Flush() {
	if fl, ok := sw.ResponseWriter.(http.Flusher); ok {
		fl.Flush()
	}
}

func (sw *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	if hj, ok := sw.ResponseWriter.(http.Hijacker); ok {
		return hj.Hijack()
	}
	return nil, nil, errors.New("hijack not supported")
}

func (sw *statusWriter) Unwrap() http.ResponseWriter {
	return sw.ResponseWriter
}

func (s *Security) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		s.logger.Info("http request",
			slog.String("request_id", RequestIDFromContext(r.Context())),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", sw.status),
			slog.Duration("duration", time.Since(start)),
		)
	})
}

func (s *Security) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// withHostAllowlist defends against DNS-rebinding attacks (returns 421 Misdirected Request).
func (s *Security) withHostAllowlist(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := strings.ToLower(strings.TrimSpace(r.Host))
		if !s.allowedHosts[host] {
			s.logger.Warn("blocked disallowed Host header (possible DNS rebinding)",
				slog.String("host", r.Host),
				slog.String("path", r.URL.Path),
			)
			http.Error(w, "Disallowed Host header", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Security) withOriginAndAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Allow static assets, healthz, and bootstrap auth endpoint without session cookie.
		if r.URL.Path == "/auth" || r.URL.Path == "/healthz" || strings.HasPrefix(r.URL.Path, "/assets/") {
			next.ServeHTTP(w, r)
			return
		}

		isWS := isWebSocketUpgrade(r)
		isMutating := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions

		// Origin / Referer enforcement for all mutating requests AND WebSocket upgrades.
		if isMutating || isWS {
			if !s.validateOrigin(r, isWS) {
				s.logger.Warn("blocked cross-origin request",
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.String("origin", r.Header.Get("Origin")),
					slog.Bool("websocket", isWS),
				)
				http.Error(w, "Cross-origin request forbidden", http.StatusForbidden)
				return
			}
		}

		// Session verification
		c, err := r.Cookie(sessionCookieName)
		if err != nil || c.Value == "" {
			http.Error(w, "Authentication required. Open WooDev via `woodev open`.", http.StatusUnauthorized)
			return
		}
	s.mu.RLock()
	sess, ok := s.sessions[c.Value]
	s.mu.RUnlock()
	if !ok {
		if recoveredCSRF, valid := s.verifySignedSession(c.Value); valid {
			sess = sessionEntry{csrfToken: recoveredCSRF, createdAt: time.Now().UTC()}
			ok = true
		}
	}
	if !ok {
		http.Error(w, "Session invalid or expired. Open WooDev via `woodev open`.", http.StatusUnauthorized)
		return
	}

		// Double-submit CSRF check for mutating requests (non-WS).
		if isMutating && !isWS {
			gotToken := r.Header.Get(csrfHeaderName)
			if gotToken == "" {
				gotToken = r.FormValue("_csrf")
			}
			csrfCookie, cErr := r.Cookie(csrfCookieName)
			if cErr != nil ||
				subtle.ConstantTimeCompare([]byte(gotToken), []byte(sess.csrfToken)) != 1 ||
				subtle.ConstantTimeCompare([]byte(csrfCookie.Value), []byte(sess.csrfToken)) != 1 {
				http.Error(w, "Invalid or missing CSRF token", http.StatusForbidden)
				return
			}
		}

		ctx := context.WithValue(r.Context(), ctxKeyCSRFToken, sess.csrfToken)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Security) validateOrigin(r *http.Request, requireOrigin bool) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		return s.allowedOrigins[strings.ToLower(origin)]
	}
	if requireOrigin {
		return false
	}
	ref := strings.TrimSpace(r.Header.Get("Referer"))
	if ref == "" {
		return false
	}
	u, err := url.Parse(ref)
	if err != nil {
		return false
	}
	refOrigin := strings.ToLower(u.Scheme + "://" + u.Host)
	return s.allowedOrigins[refOrigin]
}

func isWebSocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Upgrade")), "websocket")
}

func (s *Security) issueSignedSession(csrf string) string {
	id := randomToken(16)
	payload := id + "." + csrf
	mac := s.signSession(payload)
	return payload + "." + mac
}

func (s *Security) verifySignedSession(raw string) (string, bool) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return "", false
	}
	expected := s.signSession(parts[0] + "." + parts[1])
	if subtle.ConstantTimeCompare([]byte(parts[2]), []byte(expected)) != 1 {
		return "", false
	}
	return parts[1], true
}

func (s *Security) signSession(payload string) string {
	s.mu.RLock()
	secret := s.bootstrapToken
	s.mu.RUnlock()
	h := hmac.New(sha256.New, []byte("woodev-session-v1:"+secret))
	_, _ = h.Write([]byte(payload))
	return hex.EncodeToString(h.Sum(nil))
}

func randomToken(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
