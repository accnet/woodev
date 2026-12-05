package execx

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/core"
)

func TestRunNoShellInterpolation(t *testing.T) {
	// Shell metacharacters must be passed literally as an argument, never interpreted by a shell.
	payload := "hello; echo PWNED && $(uname)"
	res, err := Run(context.Background(), Options{}, "printf", "%s", payload)
	if err != nil {
		t.Fatalf("Run printf: %v", err)
	}
	if res.Stdout != payload {
		t.Errorf("stdout = %q, want literal %q", res.Stdout, payload)
	}
}

func TestRunTimeout(t *testing.T) {
	_, err := Run(context.Background(), Options{Timeout: 100 * time.Millisecond}, "sleep", "5")
	if err == nil {
		t.Fatal("expected timeout error")
	}
	if !errors.Is(err, core.ErrExternal) {
		t.Errorf("expected ErrExternal, got %v", err)
	}
	if !strings.Contains(err.Error(), "timed out") {
		t.Errorf("expected timed out message, got %v", err)
	}
}

func TestRunNonZeroExit(t *testing.T) {
	res, err := Run(context.Background(), Options{}, "false")
	if err == nil {
		t.Fatal("expected error for false")
	}
	if !errors.Is(err, core.ErrExternal) {
		t.Errorf("expected ErrExternal, got %v", err)
	}
	if res.ExitCode != 1 {
		t.Errorf("exitCode = %d, want 1", res.ExitCode)
	}
}
