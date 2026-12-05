package execx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"time"

	"github.com/accnet/woodev/internal/core"
)

// Options configures a non-shell process execution.
type Options struct {
	Dir     string
	Env     []string
	Stdin   io.Reader
	Timeout time.Duration
}

// Result holds captured command output and exit metadata.
type Result struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Duration time.Duration
}

// Run executes binary `name` directly with discrete `args` (never via a shell).
func Run(ctx context.Context, opts Options, name string, args ...string) (Result, error) {
	if name == "" {
		return Result{}, core.ValidationError("command", "command binary name is empty", "Provide an explicit executable name.", nil)
	}
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	start := time.Now()
	cmd := exec.CommandContext(ctx, name, args...)
	if opts.Dir != "" {
		cmd.Dir = opts.Dir
	}
	if len(opts.Env) > 0 {
		cmd.Env = opts.Env
	}
	if opts.Stdin != nil {
		cmd.Stdin = opts.Stdin
	}

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := Result{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		Duration: time.Since(start),
	}

	if err == nil {
		return res, nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
	} else {
		res.ExitCode = -1
	}

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return res, core.ExternalError(name, fmt.Sprintf("command %q timed out after %s", name, res.Duration.Round(time.Millisecond)), "Check if the underlying service is unresponsive.", err)
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return res, core.ExternalError(name, fmt.Sprintf("command %q was canceled", name), "Operation was canceled.", err)
	}

	return res, core.ExternalError(name, fmt.Sprintf("command %q exited with code %d", name, res.ExitCode), "Inspect command stderr for details.", err)
}
