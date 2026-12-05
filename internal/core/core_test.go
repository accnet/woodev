package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolvePathsPrecedence(t *testing.T) {
	t.Setenv(EnvWorkspace, "/tmp/woodev-from-env")
	t.Setenv("XDG_RUNTIME_DIR", "/tmp/woodev-xdg")

	pFlag, err := ResolvePaths("/tmp/woodev-from-flag")
	if err != nil {
		t.Fatalf("ResolvePaths(flag): %v", err)
	}
	if pFlag.Root != "/tmp/woodev-from-flag" {
		t.Errorf("expected flag root, got %q", pFlag.Root)
	}
	if pFlag.DBPath() != "/tmp/woodev-from-flag/state/woodev.db" {
		t.Errorf("unexpected DBPath: %q", pFlag.DBPath())
	}
	if pFlag.SocketPath() != "/tmp/woodev-xdg/woodev.sock" {
		t.Errorf("unexpected SocketPath: %q", pFlag.SocketPath())
	}

	pEnv, err := ResolvePaths("")
	if err != nil {
		t.Fatalf("ResolvePaths(env): %v", err)
	}
	if pEnv.Root != "/tmp/woodev-from-env" {
		t.Errorf("expected env root, got %q", pEnv.Root)
	}

	t.Setenv(EnvWorkspace, "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	pDef, err := ResolvePaths("")
	if err != nil {
		t.Fatalf("ResolvePaths(default): %v", err)
	}
	if !strings.HasSuffix(pDef.Root, string(filepath.Separator)+"WooDev") {
		t.Errorf("expected default ~/WooDev, got %q", pDef.Root)
	}
	if pDef.SocketPath() != filepath.Join(pDef.StateDir(), "woodev.sock") {
		t.Errorf("expected fallback state socket, got %q", pDef.SocketPath())
	}
}

func TestTypedErrorMapping(t *testing.T) {
	tests := []struct {
		name     string
		err      error
		sentinel error
		httpCode int
		exitCode int
		code     string
		field    string
		tool     string
	}{
		{
			name:     "validation",
			err:      ValidationError("slug", "Invalid slug", "Use lowercase a-z0-9-", nil),
			sentinel: ErrValidation,
			httpCode: http.StatusUnprocessableEntity,
			exitCode: 2,
			code:     "validation_error",
			field:    "slug",
		},
		{
			name:     "not found",
			err:      NotFoundError("Site not found", "Run woodev site list", nil),
			sentinel: ErrNotFound,
			httpCode: http.StatusNotFound,
			exitCode: 3,
			code:     "not_found",
		},
		{
			name:     "conflict",
			err:      ConflictError("Domain already exists", "Choose another slug", nil),
			sentinel: ErrConflict,
			httpCode: http.StatusConflict,
			exitCode: 4,
			code:     "conflict",
		},
		{
			name:     "precondition",
			err:      PreconditionError("Stack is stopped", "Run woodev start first", nil),
			sentinel: ErrPrecondition,
			httpCode: http.StatusPreconditionFailed,
			exitCode: 5,
			code:     "precondition_failed",
		},
		{
			name:     "external",
			err:      ExternalError("docker", "Docker daemon unreachable", "Start docker service", errors.New("dial unix")),
			sentinel: ErrExternal,
			httpCode: http.StatusBadGateway,
			exitCode: 6,
			code:     "external_error",
			tool:     "docker",
		},
		{
			name:     "untyped internal",
			err:      errors.New("secret raw error"),
			httpCode: http.StatusInternalServerError,
			exitCode: 1,
			code:     "internal_error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.sentinel != nil && !errors.Is(tc.err, tc.sentinel) {
				t.Errorf("expected errors.Is(%v, %v) = true", tc.err, tc.sentinel)
			}
			if got := HTTPStatus(tc.err); got != tc.httpCode {
				t.Errorf("HTTPStatus = %d, want %d", got, tc.httpCode)
			}
			if got := CLIExitCode(tc.err); got != tc.exitCode {
				t.Errorf("CLIExitCode = %d, want %d", got, tc.exitCode)
			}
			payload := ToErrorPayload(tc.err)
			if payload.Code != tc.code {
				t.Errorf("payload.Code = %q, want %q", payload.Code, tc.code)
			}
			if payload.Field != tc.field {
				t.Errorf("payload.Field = %q, want %q", payload.Field, tc.field)
			}
			if payload.Tool != tc.tool {
				t.Errorf("payload.Tool = %q, want %q", payload.Tool, tc.tool)
			}
			if payload.Hint == "" {
				t.Errorf("expected non-empty user hint")
			}
			if tc.name == "untyped internal" && strings.Contains(payload.Message, "secret") {
				t.Errorf("internal error leaked raw message: %q", payload.Message)
			}
		})
	}
}

func TestDualLoggerAndRedaction(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "state", "woodev.log")

	var console bytes.Buffer
	logger, closeFn, err := NewLogger(&console, logPath, slog.LevelInfo)
	if err != nil {
		t.Fatalf("NewLogger: %v", err)
	}
	defer func() { _ = closeFn() }()

	l := WithOp(logger, "site.create", "my-shop", "j_123")
	l.Info("provisioning started", slog.String("db_password", "super-secret-value"), slog.String("api_token", "tok123"))

	if err := closeFn(); err != nil {
		t.Fatalf("close logger: %v", err)
	}

	// Verify console text output
	textOut := console.String()
	for _, want := range []string{"op=site.create", "site=my-shop", "job_id=j_123", "[REDACTED]"} {
		if !strings.Contains(textOut, want) {
			t.Errorf("console log missing %q:\n%s", want, textOut)
		}
	}
	if strings.Contains(textOut, "super-secret-value") || strings.Contains(textOut, "tok123") {
		t.Errorf("console log leaked secret:\n%s", textOut)
	}

	// Verify JSON file output & 0600 permissions
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat log file: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Errorf("log file perm = %o, want 0600", perm)
	}
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read log file: %v", err)
	}
	var entry map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(raw), &entry); err != nil {
		t.Fatalf("invalid JSON log line: %v (%s)", err, string(raw))
	}
	if entry["op"] != "site.create" || entry["site"] != "my-shop" || entry["job_id"] != "j_123" {
		t.Errorf("missing op/site/job_id in JSON log: %v", entry)
	}
	if entry["db_password"] != "[REDACTED]" || entry["api_token"] != "[REDACTED]" {
		t.Errorf("secret not redacted in JSON log: %v", entry)
	}
}
