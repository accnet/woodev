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
