package core

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// NewLogger creates a structured slog.Logger writing text to console and JSON to logFile (if non-empty).
// Sensitive attribute keys (password, secret, token, key) are automatically redacted.
func NewLogger(console io.Writer, logFilePath string, level slog.Level) (*slog.Logger, func() error, error) {
	if console == nil {
		console = os.Stderr
	}
	opts := &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: redactSensitiveAttr,
	}

	var handlers []slog.Handler
	handlers = append(handlers, slog.NewTextHandler(console, opts))

	closer := func() error { return nil }
	if logFilePath != "" {
		if err := os.MkdirAll(filepath.Dir(logFilePath), 0o700); err != nil {
			return nil, nil, ExternalError("fs", "failed to create log directory", "Check permissions on WooDev state directory.", err)
		}
		f, err := os.OpenFile(logFilePath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, nil, ExternalError("fs", "failed to open log file", "Check permissions on WooDev state directory.", err)
		}
		handlers = append(handlers, slog.NewJSONHandler(f, opts))
		closer = f.Close
	}

	return slog.New(&multiHandler{handlers: handlers}), closer, nil
}

// WithOp attaches standard structured fields (op, site, job_id) to a logger.
func WithOp(l *slog.Logger, op, site, jobID string) *slog.Logger {
	var args []any
	if op != "" {
		args = append(args, slog.String("op", op))
	}
	if site != "" {
		args = append(args, slog.String("site", site))
	}
	if jobID != "" {
		args = append(args, slog.String("job_id", jobID))
	}
	return l.With(args...)
}

func redactSensitiveAttr(_ []string, a slog.Attr) slog.Attr {
	k := strings.ToLower(a.Key)
	if strings.Contains(k, "password") || strings.Contains(k, "secret") || strings.Contains(k, "token") || strings.HasSuffix(k, "_key") {
		return slog.String(a.Key, "[REDACTED]")
	}
	return a
}

type multiHandler struct {
	handlers []slog.Handler
}

func (m *multiHandler) Enabled(ctx context.Context, lvl slog.Level) bool {
	for _, h := range m.handlers {
		if h.Enabled(ctx, lvl) {
			return true
		}
	}
	return false
}

func (m *multiHandler) Handle(ctx context.Context, r slog.Record) error {
	var firstErr error
	for _, h := range m.handlers {
		if h.Enabled(ctx, r.Level) {
			if err := h.Handle(ctx, r.Clone()); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func (m *multiHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := make([]slog.Handler, len(m.handlers))
	for i, h := range m.handlers {
		next[i] = h.WithAttrs(attrs)
	}
	return &multiHandler{handlers: next}
}

func (m *multiHandler) WithGroup(name string) slog.Handler {
	next := make([]slog.Handler, len(m.handlers))
	for i, h := range m.handlers {
		next[i] = h.WithGroup(name)
	}
	return &multiHandler{handlers: next}
}
