package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/site"
)

const (
	DefaultIdleTimeout = 30 * time.Minute
	minSiteUID         = 20001
	maxSiteUID         = 59999
)

// ControlMessage represents a JSON control frame sent by xterm.js over WebSocket.
type ControlMessage struct {
	Type string `json:"type"` // resize | ping
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// SiteLookup fetches site metadata for terminal session authorization.
type SiteLookup func(ctx context.Context, slug string) (*site.Site, error)

// Service bridges authenticated WebSocket connections to non-root per-site container PTY exec sessions (TERM-01, SPK-09).
type Service struct {
	Project     string
	Docker      docker.Engine
	LookupSite  SiteLookup
	IdleTimeout time.Duration
	Logger      *slog.Logger
}

// NewService creates a terminal bridge service.
func NewService(project string, eng docker.Engine, lookup SiteLookup, logger *slog.Logger) *Service {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		Project:     project,
		Docker:      eng,
		LookupSite:  lookup,
		IdleTimeout: DefaultIdleTimeout,
		Logger:      logger,
	}
}

// BuildSiteExecConfig constructs a hardened, non-root interactive TTY ExecConfig for site s (SPK-09 critical security finding).
// Always enforces explicit "<uid>:<uid>" (never root, never missing GID) and scopes WorkingDir & HOME strictly inside the site.
func BuildSiteExecConfig(s site.Site) (docker.ExecConfig, error) {
	if err := site.ValidateSlug(s.Slug); err != nil {
		return docker.ExecConfig{}, err
	}
	if s.UID < minSiteUID || s.UID > maxSiteUID {
		return docker.ExecConfig{}, core.ValidationError(
			"uid",
			fmt.Sprintf("refusing terminal session with non-site UID %d (must be in %d..%d)", s.UID, minSiteUID, maxSiteUID),
			"Terminal sessions never run as root or host users.",
			nil,
		)
	}
	tmpDir := "/srv/sites/" + s.Slug + "/tmp"
	return docker.ExecConfig{
		User:       fmt.Sprintf("%d:%d", s.UID, s.UID),
		WorkingDir: "/srv/sites/" + s.Slug + "/public",
		TTY:        true,
		Cmd:        []string{"bash", "--norc", "--noprofile", "-i"},
		Env: []string{
			"TERM=xterm-256color",
			"HOME=" + tmpDir,
			"WP_CLI_CACHE_DIR=" + tmpDir + "/.wp-cli/cache",
			fmt.Sprintf(`PS1=woodev@%s:\w$ `, s.Slug),
		},
	}, nil
}

// ParseControlFrame inspects a WebSocket text frame to detect resize/ping JSON control messages.
func ParseControlFrame(data []byte) (ControlMessage, bool) {
	trimmed := strings.TrimSpace(string(data))
	if !strings.HasPrefix(trimmed, "{") || !strings.HasSuffix(trimmed, "}") {
		return ControlMessage{}, false
	}
	var msg ControlMessage
	if err := json.Unmarshal([]byte(trimmed), &msg); err != nil {
		return ControlMessage{}, false
	}
	switch msg.Type {
	case "resize":
		if msg.Cols < 10 || msg.Cols > 500 || msg.Rows < 2 || msg.Rows > 200 {
			return ControlMessage{}, false
		}
		return msg, true
	case "ping":
		return msg, true
	default:
		return ControlMessage{}, false
	}
}

// OpenSession validates site state, finds its running PHP runtime container, and attaches an isolated non-root PTY.
func (s *Service) OpenSession(ctx context.Context, slug string) (*site.Site, *docker.ExecSession, error) {
	if s.LookupSite == nil || s.Docker == nil {
		return nil, nil, core.PreconditionError("terminal service is unavailable", "", nil)
	}
	st, err := s.LookupSite(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if st.Lifecycle != site.LifecycleReady {
		return nil, nil, core.ConflictError(
			fmt.Sprintf("site %q is %s; terminal requires a ready site", st.Slug, st.Lifecycle),
			"Enable the site first.",
			nil,
		)
	}
	cfg, err := BuildSiteExecConfig(*st)
	if err != nil {
		return nil, nil, err
	}
	cid, err := s.findRunningPHP(ctx, st.RuntimeID)
	if err != nil {
		return nil, nil, err
	}
	sess, err := s.Docker.ExecAttachTTY(ctx, cid, cfg)
	if err != nil {
		return nil, nil, err
	}
	return st, sess, nil
}

// Bridge streams bidirectional I/O between ws and the container PTY exec session until either side closes
// or the idle timeout expires, guaranteeing clean process teardown on exit (SPK-09 / TERM-01).
func (s *Service) Bridge(ctx context.Context, ws *websocket.Conn, st *site.Site, sess *docker.ExecSession) {
	idle := s.IdleTimeout
	if idle <= 0 {
		idle = DefaultIdleTimeout
	}

	bridgeCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var activityMu sync.Mutex
	lastActive := time.Now()
	touch := func() {
		activityMu.Lock()
		lastActive = time.Now()
		activityMu.Unlock()
	}

	// Clean teardown helper: send Ctrl-C + exit to prevent orphaned bash processes inside container.
	var closeOnce sync.Once
	cleanupExec := func() {
		closeOnce.Do(func() {
			if sess.Conn != nil {
				_, _ = sess.Conn.Write([]byte{0x03})
				_, _ = sess.Conn.Write([]byte("\nexit\n"))
				time.Sleep(120 * time.Millisecond)
				_ = sess.Conn.Close()
			}
			// Wait briefly for exec process to report Running=false.
			checkCtx, checkCancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer checkCancel()
			for i := 0; i < 6; i++ {
				info, err := s.Docker.ExecInspect(checkCtx, sess.ExecID)
				if err != nil || !info.Running {
					break
				}
				time.Sleep(80 * time.Millisecond)
			}
		})
	}
	defer cleanupExec()

	// Idle watchdog
	go func() {
		ticker := time.NewTicker(min(30*time.Second, max(idle/4, 100*time.Millisecond)))
		defer ticker.Stop()
		for {
			select {
			case <-bridgeCtx.Done():
				return
			case <-ticker.C:
				activityMu.Lock()
				elapsed := time.Since(lastActive)
				activityMu.Unlock()
				if elapsed >= idle {
					s.Logger.Info("closing idle terminal session", slog.String("op", "terminal.idle_close"), slog.String("site", st.Slug))
					_ = ws.Close(websocket.StatusNormalClosure, "idle timeout")
					cancel()
					return
				}
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(2)

	// 1. Container PTY -> WebSocket (binary frames)
	go func() {
		defer wg.Done()
		defer cancel()
		buf := make([]byte, 4096)
		for {
			n, err := sess.Reader.Read(buf)
			if n > 0 {
				touch()
				if wErr := ws.Write(bridgeCtx, websocket.MessageBinary, buf[:n]); wErr != nil {
					return
				}
			}
			if err != nil {
				if !errors.Is(err, io.EOF) && bridgeCtx.Err() == nil {
					s.Logger.Debug("terminal PTY read ended", slog.String("site", st.Slug), slog.Any("err", err))
				}
				_ = ws.Close(websocket.StatusNormalClosure, "session ended")
				return
			}
		}
	}()

	// 2. WebSocket -> Container PTY (input + resize control frames)
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			msgType, data, err := ws.Read(bridgeCtx)
			if err != nil {
				return
			}
			touch()
			if msgType == websocket.MessageText {
				if ctrl, ok := ParseControlFrame(data); ok {
					if ctrl.Type == "resize" {
						rCtx, rCancel := context.WithTimeout(bridgeCtx, 3*time.Second)
						_ = s.Docker.ExecResize(rCtx, sess.ExecID, ctrl.Rows, ctrl.Cols)
						rCancel()
					}
					continue
				}
			}
			if len(data) > 0 {
				if _, wErr := sess.Conn.Write(data); wErr != nil {
					return
				}
			}
		}
	}()

	<-bridgeCtx.Done()
	cleanupExec()
	wg.Wait()
}

// ServeSiteWS enforces strict Origin allowlist, opens a non-root container PTY session,
// upgrades to WebSocket, and bridges I/O cleanly until close or idle timeout (TERM-01 / ADR-013).
func (s *Service) ServeSiteWS(w http.ResponseWriter, r *http.Request, slug string, allowedOrigins []string) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if !isAllowedOrigin(origin, allowedOrigins) {
		http.Error(w, "forbidden websocket origin", http.StatusForbidden)
		return
	}

	st, sess, err := s.OpenSession(r.Context(), slug)
	if err != nil {
		http.Error(w, err.Error(), core.HTTPStatus(err))
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true, // Origin already strictly validated against allowedOrigins above.
	})
	if err != nil {
		if sess.Conn != nil {
			_ = sess.Conn.Close()
		}
		return
	}
	defer func() { _ = ws.CloseNow() }()

	s.Logger.Info("terminal session opened",
		slog.String("op", "terminal.open"),
		slog.String("site", st.Slug),
		slog.Int("uid", st.UID),
	)
	s.Bridge(r.Context(), ws, st, sess)
	s.Logger.Info("terminal session closed",
		slog.String("op", "terminal.close"),
		slog.String("site", st.Slug),
	)
}

func isAllowedOrigin(origin string, allowed []string) bool {
	if origin == "" {
		return false
	}
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(origin), strings.TrimSpace(a)) {
			return true
		}
	}
	return false
}

func (s *Service) findRunningPHP(ctx context.Context, runtimeID string) (string, error) {
	list, err := s.Docker.ListContainers(ctx, s.Project)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == runtimeID && c.State == "running" {
			return c.ID, nil
		}
	}
	return "", core.PreconditionError(
		fmt.Sprintf("running PHP container %q not found in project %q", runtimeID, s.Project),
		"Start the shared stack first.",
		nil,
	)
}
