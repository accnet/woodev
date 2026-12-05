package jobs

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/store"
)

// LockAcquirer is implemented by the keyed lock manager (FND-07).
type LockAcquirer interface {
	Acquire(ctx context.Context, reqs []LockRequest) (release func(), err error)
}

type queuedTask struct {
	id        JobID
	spec      Spec
	startSeq  int // 0 for fresh run, >0 for resume
	undoOnly  bool
	undoFrom  int
	cancelCtx context.Context
	cancelFn  context.CancelFunc
}

type liveStepState struct {
	seq         int
	sc          *StepContext
	baseWeight  int
	stepWeight  int
	totalWeight int
}

func (ls *liveStepState) liveProgressPct() int {
	if ls == nil || ls.totalWeight <= 0 {
		return 0
	}
	subPct, _ := ls.sc.Progress()
	if subPct < 0 {
		subPct = 0
	}
	if subPct > 100 {
		subPct = 100
	}
	// Scale by 100 to avoid integer truncation for fractional step weights.
	num := ls.baseWeight*100 + ls.stepWeight*subPct
	den := ls.totalWeight * 100
	p := (num * 100) / den
	if p >= 100 {
		// Reserve 100% for terminal StatusSucceeded so UI doesn't display 100% while still running.
		return 99
	}
	if p < 0 {
		return 0
	}
	return p
}

// Engine executes persisted step-based jobs using a worker pool.
type Engine struct {
	store  *store.Store
	bus    *events.Bus
	logger *slog.Logger
	locks  LockAcquirer

	queue   chan *queuedTask
	wg      sync.WaitGroup
	stopCtx context.Context
	stopFn  context.CancelFunc

	mu        sync.Mutex
	active    map[JobID]context.CancelFunc
	waiters   map[JobID][]chan struct{}
	liveSteps map[JobID]*liveStepState
	closed    bool
}

// NewEngine creates and starts a job engine with workerCount workers (default 4).
func NewEngine(st *store.Store, bus *events.Bus, logger *slog.Logger, workerCount int, locks LockAcquirer) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	if workerCount <= 0 {
		workerCount = 4
	}
	stopCtx, stopFn := context.WithCancel(context.Background())
	e := &Engine{
		store:     st,
		bus:       bus,
		logger:    logger,
		locks:     locks,
		queue:     make(chan *queuedTask, 256),
		stopCtx:   stopCtx,
		stopFn:    stopFn,
		active:    make(map[JobID]context.CancelFunc),
		waiters:   make(map[JobID][]chan struct{}),
		liveSteps: make(map[JobID]*liveStepState),
	}
	for range workerCount {
		e.wg.Add(1)
		go e.worker()
	}
	return e
}

// Close stops accepting new jobs, cancels queued/running work, and waits for workers to exit.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	e.stopFn()
	for _, cancel := range e.active {
		cancel()
	}
	close(e.queue)
	e.mu.Unlock()
	e.wg.Wait()
}

// Submit persists a new job and enqueues it for execution.
func (e *Engine) Submit(ctx context.Context, spec Spec) (JobID, error) {
	if strings.TrimSpace(spec.Type) == "" {
		return "", core.ValidationError("type", "job type is required", "Provide a non-empty operation type.", nil)
	}
	if len(spec.Steps) == 0 {
		return "", core.ValidationError("steps", "job must have at least one step", "Define at least one step.", nil)
	}
	for i := range spec.Steps {
		if spec.Steps[i].Weight <= 0 {
			spec.Steps[i].Weight = 1
		}
		if spec.Steps[i].Do == nil {
			return "", core.ValidationError("steps", fmt.Sprintf("step %q has nil Do func", spec.Steps[i].Name), "Provide step implementation.", nil)
		}
	}
	if spec.ParamsJSON == "" {
		spec.ParamsJSON = "{}"
	}
	if spec.Actor == "" {
		spec.Actor = "daemon"
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return "", core.PreconditionError("job engine is shutting down", "Wait for daemon restart.", nil)
	}
	e.mu.Unlock()

	id := newJobID()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	locksBytes, _ := json.Marshal(spec.Locks)

	tx, err := e.store.Writer().BeginTx(ctx, nil)
	if err != nil {
		return "", core.ExternalError("sqlite", "failed to begin job transaction", "Retry operation.", err)
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO jobs (id, type, target_type, target_id, status, locks_json, params_json, progress_pct, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?)`,
		string(id), spec.Type, spec.TargetType, spec.TargetID, string(StatusQueued), string(locksBytes), spec.ParamsJSON, now,
	)
	if err != nil {
		_ = tx.Rollback()
		return "", core.ExternalError("sqlite", "failed to insert job", "Check database integrity.", err)
	}
	for idx, step := range spec.Steps {
		resumable := 0
		if step.Resumable {
			resumable = 1
		}
		_, err = tx.ExecContext(ctx,
			`INSERT INTO job_steps (job_id, seq, name, weight, resumable, status) VALUES (?, ?, ?, ?, ?, ?)`,
			string(id), idx, step.Name, step.Weight, resumable, string(StepPending),
		)
		if err != nil {
			_ = tx.Rollback()
			return "", core.ExternalError("sqlite", "failed to insert job steps", "Check database integrity.", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return "", core.ExternalError("sqlite", "failed to commit job", "Check disk space.", err)
	}

	e.publish(id, spec.Type, spec.TargetID, StatusQueued, 0, "", "")

	jobCtx, cancel := context.WithCancel(e.stopCtx)
	task := &queuedTask{
		id:        id,
		spec:      spec,
		cancelCtx: jobCtx,
		cancelFn:  cancel,
	}

	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		cancel()
		return "", core.PreconditionError("job engine is shutting down", "Wait for daemon restart.", nil)
	}
	e.active[id] = cancel
	e.mu.Unlock()

	e.queue <- task
	return id, nil
}

// Cancel requests cancellation of a queued or running job.
func (e *Engine) Cancel(id JobID) error {
	e.mu.Lock()
	cancel, ok := e.active[id]
	e.mu.Unlock()
	if !ok {
		return core.ConflictError(fmt.Sprintf("job %s is not active", id), "Only queued or running jobs can be cancelled.", nil)
	}
	cancel()
	return nil
}

// Wait blocks until the job reaches a terminal state or ctx is cancelled.
func (e *Engine) Wait(ctx context.Context, id JobID) (*Job, error) {
	j, err := e.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if j.Status.IsTerminal() {
		return j, nil
	}

	ch := make(chan struct{})
	e.mu.Lock()
	// Re-check under lock to avoid race with notifyWaiters.
	if _, active := e.active[id]; !active {
		e.mu.Unlock()
		return e.Get(ctx, id)
	}
	e.waiters[id] = append(e.waiters[id], ch)
	e.mu.Unlock()

	select {
	case <-ch:
		return e.Get(ctx, id)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Get loads a persisted job and all its steps from SQLite.
func (e *Engine) Get(ctx context.Context, id JobID) (*Job, error) {
	var j Job
	var rawID, rawStatus, locksJSON string
	err := e.store.Reader().QueryRowContext(ctx,
		`SELECT id, type, target_type, target_id, status, locks_json, params_json, progress_pct, error_code, error_message, created_at, started_at, finished_at
		 FROM jobs WHERE id = ?`, string(id),
	).Scan(&rawID, &j.Type, &j.TargetType, &j.TargetID, &rawStatus, &locksJSON, &j.ParamsJSON, &j.ProgressPct, &j.ErrorCode, &j.ErrorMessage, &j.CreatedAt, &j.StartedAt, &j.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, core.NotFoundError(fmt.Sprintf("job %s not found", id), "Check job ID.", err)
	}
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to load job", "Check database integrity.", err)
	}
	j.ID = JobID(rawID)
	j.Status = Status(rawStatus)
	_ = json.Unmarshal([]byte(locksJSON), &j.Locks)

	rows, err := e.store.Reader().QueryContext(ctx,
		`SELECT seq, name, weight, resumable, status, output, error_message, started_at, finished_at
		 FROM job_steps WHERE job_id = ? ORDER BY seq ASC`, string(id),
	)
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to load job steps", "Check database integrity.", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var s JobStepView
		var res int
		var st string
		if err := rows.Scan(&s.Seq, &s.Name, &s.Weight, &res, &st, &s.Output, &s.ErrorMessage, &s.StartedAt, &s.FinishedAt); err != nil {
			return nil, err
		}
		s.Resumable = res != 0
		s.Status = StepStatus(st)
		j.Steps = append(j.Steps, s)
	}

	// Overlay live in-memory output and sub-progress for actively running steps so UI/API
	// immediately reflects Docker builds, downloads, and long-running streams before step completion.
	e.mu.Lock()
	ls := e.liveSteps[id]
	e.mu.Unlock()
	if ls != nil && j.Status == StatusRunning {
		if ls.seq >= 0 && ls.seq < len(j.Steps) && j.Steps[ls.seq].Status == StepRunning {
			if liveOut := ls.sc.Output(); liveOut != "" {
				j.Steps[ls.seq].Output = liveOut
			}
		}
		if livePct := ls.liveProgressPct(); livePct > j.ProgressPct {
			j.ProgressPct = livePct
		}
	}
	return &j, nil
}

// List returns the most recent jobs (without step outputs for compact listing).
func (e *Engine) List(ctx context.Context, limit int) ([]Job, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := e.store.Reader().QueryContext(ctx,
		`SELECT id, type, target_type, target_id, status, progress_pct, error_code, error_message, created_at, started_at, finished_at
		 FROM jobs ORDER BY created_at DESC LIMIT ?`, limit,
	)
	if err != nil {
		return nil, core.ExternalError("sqlite", "failed to list jobs", "Check database integrity.", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Job
	for rows.Next() {
		var j Job
		var rawID, rawStatus string
		if err := rows.Scan(&rawID, &j.Type, &j.TargetType, &j.TargetID, &rawStatus, &j.ProgressPct, &j.ErrorCode, &j.ErrorMessage, &j.CreatedAt, &j.StartedAt, &j.FinishedAt); err != nil {
			return nil, err
		}
		j.ID = JobID(rawID)
		j.Status = Status(rawStatus)
		out = append(out, j)
	}
	e.mu.Lock()
	for i := range out {
		if out[i].Status == StatusRunning {
			if ls := e.liveSteps[out[i].ID]; ls != nil {
				if livePct := ls.liveProgressPct(); livePct > out[i].ProgressPct {
					out[i].ProgressPct = livePct
				}
			}
		}
	}
	e.mu.Unlock()
	return out, nil
}

func (e *Engine) worker() {
	defer e.wg.Done()
	for task := range e.queue {
		e.runTask(task)
	}
}

func (e *Engine) runTask(task *queuedTask) {
	defer func() {
		task.cancelFn()
		e.mu.Lock()
		delete(e.active, task.id)
		delete(e.liveSteps, task.id)
		waiters := e.waiters[task.id]
		delete(e.waiters, task.id)
		e.mu.Unlock()
		for _, ch := range waiters {
			close(ch)
		}
	}()

	ctx := task.cancelCtx
	l := core.WithOp(e.logger, task.spec.Type, task.spec.TargetID, string(task.id))

	// Check if cancelled before acquiring locks.
	if ctx.Err() != nil {
		e.finishJob(task.id, task.spec, StatusCancelled, 0, "cancelled", "job cancelled before start")
		return
	}

	// Acquire keyed locks if lock manager configured (FND-07).
	if e.locks != nil && len(task.spec.Locks) > 0 {
		release, err := e.locks.Acquire(ctx, task.spec.Locks)
		if err != nil {
			e.finishJob(task.id, task.spec, StatusCancelled, 0, "cancelled", "cancelled while waiting for locks")
			return
		}
		defer release()
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = e.store.Writer().ExecContext(context.Background(),
		`UPDATE jobs SET status = ?, started_at = CASE WHEN started_at = '' THEN ? ELSE started_at END WHERE id = ?`,
		string(StatusRunning), now, string(task.id),
	)

	totalWeight := 0
	for _, s := range task.spec.Steps {
		w := s.Weight
		if w <= 0 {
			w = 1
		}
		totalWeight += w
	}

	completedWeight := 0
	for i := 0; i < task.startSeq && i < len(task.spec.Steps); i++ {
		w := task.spec.Steps[i].Weight
		if w <= 0 {
			w = 1
		}
		completedWeight += w
	}
	initialPct := pct(completedWeight, totalWeight)
	if initialPct > 0 {
		_, _ = e.store.Writer().ExecContext(context.Background(),
			`UPDATE jobs SET progress_pct = ? WHERE id = ?`, initialPct, string(task.id),
		)
	}
	e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, initialPct, "", "")

	// If this is a recovery rollback-only task (FND-07), skip forward execution.
	if task.undoOnly {
		e.rollbackSteps(task, task.undoFrom, l, core.PreconditionError("job interrupted by daemon restart", "Rolled back incomplete operation.", nil))
		return
	}

	lastCompleted := task.startSeq - 1
	for i := task.startSeq; i < len(task.spec.Steps); i++ {
		step := task.spec.Steps[i]
		if ctx.Err() != nil {
			e.rollbackSteps(task, lastCompleted, l, context.Canceled)
			return
		}

		stepWeight := step.Weight
		if stepWeight <= 0 {
			stepWeight = 1
		}

		stepStart := time.Now().UTC().Format(time.RFC3339Nano)
		_, _ = e.store.Writer().ExecContext(context.Background(),
			`UPDATE job_steps SET status = ?, started_at = ? WHERE job_id = ? AND seq = ?`,
			string(StepRunning), stepStart, string(task.id), i,
		)

		sc := &StepContext{
			JobID:  task.id,
			Step:   step.Name,
			Logger: l.With(slog.String("step", step.Name)),
		}
		ls := &liveStepState{
			seq:         i,
			sc:          sc,
			baseWeight:  completedWeight,
			stepWeight:  stepWeight,
			totalWeight: totalWeight,
		}
		sc.SetUpdateHook(func(_ int, subMsg string) {
			stepLabel := step.Name
			if subMsg != "" {
				stepLabel = fmt.Sprintf("%s: %s", step.Name, subMsg)
			}
			e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, ls.liveProgressPct(), stepLabel, "")
		})

		e.mu.Lock()
		e.liveSteps[task.id] = ls
		e.mu.Unlock()

		e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, pct(completedWeight, totalWeight), step.Name, "")

		stepCtx := ctx
		var stepCancel context.CancelFunc
		if step.Timeout > 0 {
			stepCtx, stepCancel = context.WithTimeout(ctx, step.Timeout)
		}

		err := step.Do(stepCtx, sc)
		if stepCancel != nil {
			stepCancel()
		}

		sc.SetUpdateHook(nil)
		e.mu.Lock()
		delete(e.liveSteps, task.id)
		e.mu.Unlock()

		stepFinish := time.Now().UTC().Format(time.RFC3339Nano)
		if err != nil {
			_, _ = e.store.Writer().ExecContext(context.Background(),
				`UPDATE job_steps SET status = ?, output = ?, error_message = ?, finished_at = ? WHERE job_id = ? AND seq = ?`,
				string(StepFailed), sc.Output(), err.Error(), stepFinish, string(task.id), i,
			)
			l.Error("job step failed", slog.String("step", step.Name), slog.Any("err", err))
			// Mark remaining steps skipped
			_, _ = e.store.Writer().ExecContext(context.Background(),
				`UPDATE job_steps SET status = ? WHERE job_id = ? AND seq > ?`,
				string(StepSkipped), string(task.id), i,
			)
			e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, pct(completedWeight, totalWeight), step.Name, err.Error())
			e.rollbackSteps(task, lastCompleted, l, err)
			return
		}

		_, _ = e.store.Writer().ExecContext(context.Background(),
			`UPDATE job_steps SET status = ?, output = ?, finished_at = ? WHERE job_id = ? AND seq = ?`,
			string(StepDone), sc.Output(), stepFinish, string(task.id), i,
		)
		lastCompleted = i
		completedWeight += stepWeight
		stepPct := pct(completedWeight, totalWeight)
		if i < len(task.spec.Steps)-1 && stepPct >= 100 {
			stepPct = 99
		}
		_, _ = e.store.Writer().ExecContext(context.Background(),
			`UPDATE jobs SET progress_pct = ? WHERE id = ?`, stepPct, string(task.id),
		)
		e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, stepPct, step.Name, "")
	}

	e.finishJob(task.id, task.spec, StatusSucceeded, 100, "", "")
}

func (e *Engine) rollbackSteps(task *queuedTask, lastCompleted int, l *slog.Logger, origErr error) {
	if lastCompleted < 0 {
		// No step completed yet; if cancelled, mark cancelled, else failed.
		if errors.Is(origErr, context.Canceled) {
			e.finishJob(task.id, task.spec, StatusCancelled, 0, "cancelled", "job cancelled")
			return
		}
		payload := core.ToErrorPayload(origErr)
		e.finishJob(task.id, task.spec, StatusFailed, 0, payload.Code, origErr.Error())
		return
	}

	var rollbackErrs []string
	ranUndo := 0
	// Undo runs with a fresh background timeout so a cancelled job context doesn't abort cleanup.
	undoBaseCtx, undoCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer undoCancel()

	for i := lastCompleted; i >= 0; i-- {
		step := task.spec.Steps[i]
		if step.Undo == nil {
			continue
		}
		ranUndo++
		e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, 0, "rolling back: "+step.Name, origErr.Error())
		sc := &StepContext{
			JobID:  task.id,
			Step:   step.Name + ".undo",
			Logger: l.With(slog.String("step", step.Name), slog.String("phase", "undo")),
		}
		if uerr := step.Undo(undoBaseCtx, sc); uerr != nil {
			l.Error("step undo failed", slog.String("step", step.Name), slog.Any("err", uerr))
			rollbackErrs = append(rollbackErrs, fmt.Sprintf("%s: %v", step.Name, uerr))
			_, _ = e.store.Writer().ExecContext(context.Background(),
				`UPDATE job_steps SET error_message = CASE WHEN error_message = '' THEN ? ELSE error_message || '; ' || ? END WHERE job_id = ? AND seq = ?`,
				"undo failed: "+uerr.Error(), "undo failed: "+uerr.Error(), string(task.id), i,
			)
			e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, 0, "rollback failed: "+step.Name, uerr.Error())
			continue
		}
		_, _ = e.store.Writer().ExecContext(context.Background(),
			`UPDATE job_steps SET status = ? WHERE job_id = ? AND seq = ?`,
			string(StepRolledBack), string(task.id), i,
		)
		e.publish(task.id, task.spec.Type, task.spec.TargetID, StatusRunning, 0, "rolled back: "+step.Name, "")
	}

	if len(rollbackErrs) > 0 {
		msg := fmt.Sprintf("%v | rollback failures: %s", origErr, strings.Join(rollbackErrs, "; "))
		e.finishJob(task.id, task.spec, StatusFailedRollback, 0, "failed_rollback", msg)
		return
	}

	payload := core.ToErrorPayload(origErr)
	code := payload.Code
	finalStatus := StatusRolledBack
	if ranUndo == 0 {
		finalStatus = StatusFailed
	}
	if errors.Is(origErr, context.Canceled) {
		code = "cancelled"
		if ranUndo == 0 {
			finalStatus = StatusCancelled
		}
	}
	e.finishJob(task.id, task.spec, finalStatus, 0, code, origErr.Error())
}

func (e *Engine) finishJob(id JobID, spec Spec, status Status, progress int, errCode, errMsg string) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = e.store.Writer().ExecContext(context.Background(),
		`UPDATE jobs SET status = ?, progress_pct = ?, error_code = ?, error_message = ?, finished_at = ? WHERE id = ?`,
		string(status), progress, errCode, errMsg, now, string(id),
	)

	level := "info"
	switch status {
	case StatusFailed, StatusFailedRollback:
		level = "error"
	case StatusRolledBack, StatusCancelled:
		level = "warn"
	}
	summary := fmt.Sprintf("%s (%s): %s", spec.Type, spec.TargetID, status)
	if errMsg != "" {
		summary += " — " + errMsg
	}
	_, _ = e.store.Writer().ExecContext(context.Background(),
		`INSERT INTO activity (job_id, actor, action, target_type, target_id, level, summary, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		string(id), spec.Actor, spec.Type, spec.TargetType, spec.TargetID, level, summary, now,
	)

	e.publish(id, spec.Type, spec.TargetID, status, progress, "", errMsg)
}

func (e *Engine) publish(id JobID, typ, target string, st Status, progress int, step, errMsg string) {
	if e.bus == nil {
		return
	}
	e.bus.PublishJobUpdated(events.JobUpdatedPayload{
		JobID:       string(id),
		Type:        typ,
		Target:      target,
		Status:      string(st),
		ProgressPct: progress,
		CurrentStep: step,
		Error:       errMsg,
	})
}

func pct(done, total int) int {
	if total <= 0 {
		return 0
	}
	p := (done * 100) / total
	if p > 100 {
		return 100
	}
	return p
}

func newJobID() JobID {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return JobID("j_" + hex.EncodeToString(b[:]))
}
