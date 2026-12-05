package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// SpecBuilder reconstructs executable Step funcs for a persisted job during startup crash recovery.
type SpecBuilder func(j Job) (Spec, bool)

// RecoveryReport summarizes interrupted jobs handled during daemon startup.
type RecoveryReport struct {
	Interrupted []JobID
	Resumed     []JobID
	RolledBack  []JobID
	LeftManual  []JobID
}

// RecoverOnStartup marks all jobs that were still queued/running before a crash as interrupted,
// then automatically resumes (when all remaining steps are Resumable) or rolls back completed steps.
func (e *Engine) RecoverOnStartup(ctx context.Context, builder SpecBuilder) (RecoveryReport, error) {
	var rep RecoveryReport

	rows, err := e.store.Reader().QueryContext(ctx,
		`SELECT id FROM jobs WHERE status IN (?, ?) ORDER BY created_at ASC`,
		string(StatusQueued), string(StatusRunning),
	)
	if err != nil {
		return rep, fmt.Errorf("query interrupted jobs: %w", err)
	}
	var ids []JobID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return rep, err
		}
		ids = append(ids, JobID(id))
	}
	_ = rows.Close()

	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, id := range ids {
		_, _ = e.store.Writer().ExecContext(ctx,
			`UPDATE jobs SET status = ? WHERE id = ?`, string(StatusInterrupted), string(id),
		)
		rep.Interrupted = append(rep.Interrupted, id)

		j, err := e.Get(ctx, id)
		if err != nil {
			continue
		}
		e.publish(j.ID, j.Type, j.TargetID, StatusInterrupted, j.ProgressPct, "", "interrupted by daemon restart")
		_, _ = e.store.Writer().ExecContext(ctx,
			`INSERT INTO activity (job_id, actor, action, target_type, target_id, level, summary, created_at)
			 VALUES (?, 'daemon', ?, ?, ?, 'warn', ?, ?)`,
			string(j.ID), j.Type, j.TargetType, j.TargetID,
			fmt.Sprintf("Detected interrupted job %s (%s) on startup", j.ID, j.Type), now,
		)

		if builder == nil {
			rep.LeftManual = append(rep.LeftManual, id)
			continue
		}
		spec, ok := builder(*j)
		if !ok || len(spec.Steps) == 0 {
			rep.LeftManual = append(rep.LeftManual, id)
			continue
		}

		firstIncomplete := len(j.Steps)
		allRemainingResumable := true
		for _, st := range j.Steps {
			if st.Status != StepDone {
				if firstIncomplete == len(j.Steps) {
					firstIncomplete = st.Seq
				}
				if !st.Resumable {
					allRemainingResumable = false
				}
			}
		}

		if firstIncomplete >= len(spec.Steps) {
			e.finishJob(j.ID, spec, StatusSucceeded, 100, "", "")
			rep.Resumed = append(rep.Resumed, id)
			continue
		}

		jobCtx, cancel := context.WithCancel(e.stopCtx)
		task := &queuedTask{
			id:        j.ID,
			spec:      spec,
			cancelCtx: jobCtx,
			cancelFn:  cancel,
		}
		if allRemainingResumable {
			task.startSeq = firstIncomplete
			rep.Resumed = append(rep.Resumed, id)
			e.logger.Info("resuming interrupted job", slog.String("job_id", string(id)), slog.Int("from_step", firstIncomplete))
		} else {
			task.undoOnly = true
			task.undoFrom = firstIncomplete - 1
			rep.RolledBack = append(rep.RolledBack, id)
			e.logger.Warn("rolling back non-resumable interrupted job", slog.String("job_id", string(id)), slog.Int("undo_from", task.undoFrom))
		}

		e.mu.Lock()
		e.active[id] = cancel
		e.mu.Unlock()
		e.queue <- task
	}

	return rep, nil
}

// Retry creates and submits a brand-new job reconstructed from a previously failed/cancelled/rolled_back job (LOG-03).
func (e *Engine) Retry(ctx context.Context, id JobID, builder SpecBuilder, actor string) (JobID, error) {
	j, err := e.Get(ctx, id)
	if err != nil {
		return "", err
	}
	switch j.Status {
	case StatusFailed, StatusRolledBack, StatusFailedRollback, StatusCancelled, StatusInterrupted:
	default:
		return "", fmt.Errorf("cannot retry job %s in status %s", id, j.Status)
	}
	if builder == nil {
		return "", fmt.Errorf("job %s (%s) does not support automatic retry", id, j.Type)
	}
	spec, ok := builder(*j)
	if !ok || len(spec.Steps) == 0 {
		return "", fmt.Errorf("cannot reconstruct steps to retry job %s (%s)", id, j.Type)
	}
	if actor != "" {
		spec.Actor = actor
	}
	return e.Submit(ctx, spec)
}

// Resume restarts an interrupted or failed job from its first incomplete resumable step (LOG-03).
func (e *Engine) Resume(ctx context.Context, id JobID, builder SpecBuilder) error {
	j, err := e.Get(ctx, id)
	if err != nil {
		return err
	}
	if j.Status != StatusInterrupted && j.Status != StatusFailed {
		return fmt.Errorf("only interrupted or failed jobs can be resumed (status=%s)", j.Status)
	}
	if builder == nil {
		return fmt.Errorf("job %s (%s) does not support resume", id, j.Type)
	}
	spec, ok := builder(*j)
	if !ok || len(spec.Steps) == 0 {
		return fmt.Errorf("cannot reconstruct steps to resume job %s (%s)", id, j.Type)
	}
	firstIncomplete := len(j.Steps)
	for _, st := range j.Steps {
		if st.Status != StepDone {
			firstIncomplete = st.Seq
			break
		}
	}
	if firstIncomplete >= len(spec.Steps) {
		e.finishJob(j.ID, spec, StatusSucceeded, 100, "", "")
		return nil
	}

	jobCtx, cancel := context.WithCancel(e.stopCtx)
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		cancel()
		return fmt.Errorf("job engine shutting down")
	}
	e.active[j.ID] = cancel
	e.mu.Unlock()

	_, _ = e.store.Writer().ExecContext(ctx, `UPDATE jobs SET status = ?, error_code = '', error_message = '' WHERE id = ?`, string(StatusRunning), string(j.ID))
	e.queue <- &queuedTask{
		id:        j.ID,
		spec:      spec,
		startSeq:  firstIncomplete,
		cancelCtx: jobCtx,
		cancelFn:  cancel,
	}
	return nil
}

// Rollback runs reverse Undo handlers for an interrupted/failed/failed_rollback job (LOG-03).
func (e *Engine) Rollback(ctx context.Context, id JobID, builder SpecBuilder) error {
	j, err := e.Get(ctx, id)
	if err != nil {
		return err
	}
	switch j.Status {
	case StatusInterrupted, StatusFailed, StatusFailedRollback:
	default:
		return fmt.Errorf("cannot roll back job %s in status %s", id, j.Status)
	}
	if builder == nil {
		return fmt.Errorf("job %s (%s) does not support rollback", id, j.Type)
	}
	spec, ok := builder(*j)
	if !ok || len(spec.Steps) == 0 {
		return fmt.Errorf("cannot reconstruct steps to roll back job %s (%s)", id, j.Type)
	}
	lastDone := -1
	for _, st := range j.Steps {
		if st.Status == StepDone {
			lastDone = st.Seq
		}
	}
	if lastDone < 0 {
		e.finishJob(j.ID, spec, StatusRolledBack, j.ProgressPct, "", "rolled back (no completed steps)")
		return nil
	}

	jobCtx, cancel := context.WithCancel(e.stopCtx)
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		cancel()
		return fmt.Errorf("job engine shutting down")
	}
	e.active[j.ID] = cancel
	e.mu.Unlock()

	e.queue <- &queuedTask{
		id:        j.ID,
		spec:      spec,
		undoOnly:  true,
		undoFrom:  lastDone,
		cancelCtx: jobCtx,
		cancelFn:  cancel,
	}
	return nil
}
