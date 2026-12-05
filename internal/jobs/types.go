package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// JobID uniquely identifies a persisted job.
type JobID string

// Status represents the lifecycle state of a Job (docs/contracts/lifecycle.md).
type Status string

const (
	StatusQueued         Status = "queued"
	StatusRunning        Status = "running"
	StatusSucceeded      Status = "succeeded"
	StatusFailed         Status = "failed"
	StatusFailedRollback Status = "failed_rollback"
	StatusCancelled      Status = "cancelled"
	StatusInterrupted    Status = "interrupted"
	StatusRolledBack     Status = "rolled_back"
)

// StepStatus represents the state of an individual step.
type StepStatus string

const (
	StepPending    StepStatus = "pending"
	StepRunning    StepStatus = "running"
	StepDone       StepStatus = "done"
	StepFailed     StepStatus = "failed"
	StepRolledBack StepStatus = "rolled_back"
	StepSkipped    StepStatus = "skipped"
)

const maxStepOutputBytes = 64 * 1024 // 64 KiB cap per step

// LockMode is R (shared) or W (exclusive).
type LockMode string

const (
	LockRead  LockMode = "r"
	LockWrite LockMode = "w"
)

// LockRequest declares a keyed lock needed by a job before execution (used by FND-07).
type LockRequest struct {
	Key  string   `json:"key"`  // "stack", "runtime:<id>", or "site:<slug>"
	Mode LockMode `json:"mode"` // "r" or "w"
}

// StepContext provides bounded output logging and structured slog to a step's Do/Undo functions.
type StepContext struct {
	JobID  JobID
	Step   string
	Logger *slog.Logger

	mu        sync.Mutex
	buf       strings.Builder
	truncated bool
}

// Logf appends a line to the step's persisted output (capped at 64 KiB).
func (sc *StepContext) Logf(format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if !strings.HasSuffix(line, "\n") {
		line += "\n"
	}
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.buf.Len()+len(line) > maxStepOutputBytes {
		if !sc.truncated {
			sc.buf.WriteString("\n[output truncated at 64 KiB]\n")
			sc.truncated = true
		}
		return
	}
	sc.buf.WriteString(line)
}

// Output returns the accumulated step output.
func (sc *StepContext) Output() string {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	return sc.buf.String()
}

// Step defines one idempotent unit of work and its optional compensation (Undo).
type Step struct {
	Name      string
	Weight    int
	Resumable bool
	Timeout   time.Duration
	Do        func(ctx context.Context, sc *StepContext) error
	Undo      func(ctx context.Context, sc *StepContext) error
}

// Spec describes a job to be submitted to the Engine.
type Spec struct {
	Type       string
	TargetType string
	TargetID   string
	Actor      string // "web", "cli", "daemon"
	Locks      []LockRequest
	ParamsJSON string
	Steps      []Step
}

// JobStepView is the persisted representation of a job step.
type JobStepView struct {
	Seq          int        `json:"seq"`
	Name         string     `json:"name"`
	Weight       int        `json:"weight"`
	Resumable    bool       `json:"resumable"`
	Status       StepStatus `json:"status"`
	Output       string     `json:"output"`
	ErrorMessage string     `json:"error_message,omitempty"`
	StartedAt    string     `json:"started_at,omitempty"`
	FinishedAt   string     `json:"finished_at,omitempty"`
}

// Job is the persisted view of a job and its steps.
type Job struct {
	ID           JobID         `json:"id"`
	Type         string        `json:"type"`
	TargetType   string        `json:"target_type"`
	TargetID     string        `json:"target_id"`
	Status       Status        `json:"status"`
	Locks        []LockRequest `json:"locks"`
	ParamsJSON   string        `json:"params_json,omitempty"`
	ProgressPct  int           `json:"progress_pct"`
	ErrorCode    string        `json:"error_code,omitempty"`
	ErrorMessage string        `json:"error_message,omitempty"`
	CreatedAt    string        `json:"created_at"`
	StartedAt    string        `json:"started_at,omitempty"`
	FinishedAt   string        `json:"finished_at,omitempty"`
	Steps        []JobStepView `json:"steps,omitempty"`
}

// IsTerminal reports whether a job status represents a finished state.
func (s Status) IsTerminal() bool {
	switch s {
	case StatusSucceeded, StatusFailed, StatusFailedRollback, StatusCancelled, StatusRolledBack:
		return true
	default:
		return false
	}
}
