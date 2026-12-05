package jobs

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/store"
)

func newTestEngine(t *testing.T) (*Engine, *events.Bus, *store.Store) {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "woodev.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	bus := events.NewBus(nil, 128)
	eng := NewEngine(st, bus, nil, 4, nil)
	t.Cleanup(eng.Close)
	return eng, bus, st
}

func TestJobSuccessProgressAndBoundedOutput(t *testing.T) {
	eng, bus, _ := newTestEngine(t)
	evCh, unsub := bus.Subscribe(events.TopicJobs)
	defer unsub()

	id, err := eng.Submit(context.Background(), Spec{
		Type:       "site.create",
		TargetType: "site",
		TargetID:   "shop",
		Steps: []Step{
			{
				Name: "step1", Weight: 1, Resumable: true,
				Do: func(ctx context.Context, sc *StepContext) error {
					sc.Logf("step1 ok")
					return nil
				},
			},
			{
				Name: "step2", Weight: 3, Resumable: true,
				Do: func(ctx context.Context, sc *StepContext) error {
					// Exceed 64 KiB cap to verify truncation
					chunk := strings.Repeat("x", 1024)
					for range 80 {
						sc.Logf("%s", chunk)
					}
					return nil
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}

	j, err := eng.Wait(context.Background(), id)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if j.Status != StatusSucceeded || j.ProgressPct != 100 {
		t.Fatalf("got status=%s progress=%d, want succeeded/100", j.Status, j.ProgressPct)
	}
	if len(j.Steps) != 2 || j.Steps[0].Status != StepDone || j.Steps[1].Status != StepDone {
		t.Fatalf("unexpected steps: %+v", j.Steps)
	}
	if !strings.Contains(j.Steps[1].Output, "[output truncated at 64 KiB]") {
		t.Errorf("expected step2 output truncation marker")
	}

	// Verify SSE events were published
	seenDone := false
	for len(evCh) > 0 {
		ev := <-evCh
		if p, ok := ev.Payload.(events.JobUpdatedPayload); ok && p.Status == string(StatusSucceeded) && p.ProgressPct == 100 {
			seenDone = true
		}
	}
	if !seenDone {
		t.Errorf("did not observe succeeded JobUpdated event")
	}
}

func TestJobMidFailureRunsReverseUndo(t *testing.T) {
	eng, _, _ := newTestEngine(t)
	var mu sync.Mutex
	var undoOrder []string

	id, err := eng.Submit(context.Background(), Spec{
		Type: "site.create", TargetID: "bad",
		Steps: []Step{
			{
				Name: "s1",
				Do:   func(ctx context.Context, sc *StepContext) error { return nil },
				Undo: func(ctx context.Context, sc *StepContext) error {
					mu.Lock(); undoOrder = append(undoOrder, "s1"); mu.Unlock()
					return nil
				},
			},
			{
				Name: "s2",
				Do:   func(ctx context.Context, sc *StepContext) error { return nil },
				Undo: func(ctx context.Context, sc *StepContext) error {
					mu.Lock(); undoOrder = append(undoOrder, "s2"); mu.Unlock()
					return nil
				},
			},
			{
				Name: "s3",
				Do:   func(ctx context.Context, sc *StepContext) error { return errors.New("network down") },
				Undo: func(ctx context.Context, sc *StepContext) error {
					mu.Lock(); undoOrder = append(undoOrder, "s3"); mu.Unlock()
					return nil
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	j, err := eng.Wait(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != StatusRolledBack {
		t.Fatalf("status = %s, want rolled_back", j.Status)
	}
	if !reflect.DeepEqual(undoOrder, []string{"s2", "s1"}) {
		t.Fatalf("undoOrder = %v, want [s2 s1]", undoOrder)
	}
	if j.Steps[0].Status != StepRolledBack || j.Steps[1].Status != StepRolledBack || j.Steps[2].Status != StepFailed {
		t.Errorf("unexpected step statuses: %s %s %s", j.Steps[0].Status, j.Steps[1].Status, j.Steps[2].Status)
	}
}

func TestJobUndoFailureReportsFailedRollback(t *testing.T) {
	eng, _, _ := newTestEngine(t)

	id, err := eng.Submit(context.Background(), Spec{
		Type: "site.create", TargetID: "broken-undo",
		Steps: []Step{
			{
				Name: "s1",
				Do:   func(ctx context.Context, sc *StepContext) error { return nil },
				Undo: func(ctx context.Context, sc *StepContext) error { return errors.New("db unreachable on undo") },
			},
			{
				Name: "s2",
				Do:   func(ctx context.Context, sc *StepContext) error { return errors.New("wp install boom") },
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	j, err := eng.Wait(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != StatusFailedRollback {
		t.Fatalf("status = %s, want failed_rollback", j.Status)
	}
	if !strings.Contains(j.ErrorMessage, "wp install boom") || !strings.Contains(j.ErrorMessage, "db unreachable on undo") {
		t.Errorf("expected both original and undo errors preserved, got %q", j.ErrorMessage)
	}
}

func TestJobCancelAndStepTimeout(t *testing.T) {
	eng, _, _ := newTestEngine(t)

	// 1. Step timeout triggers rollback
	idTimeout, err := eng.Submit(context.Background(), Spec{
		Type: "demo.timeout", TargetID: "t1",
		Steps: []Step{
			{Name: "s1", Do: func(ctx context.Context, sc *StepContext) error { return nil }, Undo: func(ctx context.Context, sc *StepContext) error { return nil }},
			{Name: "slow", Timeout: 50 * time.Millisecond, Do: func(ctx context.Context, sc *StepContext) error {
				<-ctx.Done()
				return ctx.Err()
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	jt, _ := eng.Wait(context.Background(), idTimeout)
	if jt.Status != StatusRolledBack {
		t.Fatalf("timeout job status = %s, want rolled_back", jt.Status)
	}

	// 2. Explicit Cancel while step is running triggers rollback
	started := make(chan struct{})
	idCancel, err := eng.Submit(context.Background(), Spec{
		Type: "demo.cancel", TargetID: "t2",
		Steps: []Step{
			{Name: "s1", Do: func(ctx context.Context, sc *StepContext) error { return nil }, Undo: func(ctx context.Context, sc *StepContext) error { return nil }},
			{Name: "wait", Do: func(ctx context.Context, sc *StepContext) error {
				close(started)
				<-ctx.Done()
				return ctx.Err()
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := eng.Cancel(idCancel); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	jc, _ := eng.Wait(context.Background(), idCancel)
	if jc.Status != StatusRolledBack {
		t.Fatalf("cancelled job status = %s, want rolled_back", jc.Status)
	}
}

func TestLiveStepOutputSubProgressAndRollbackSSE(t *testing.T) {
	eng, bus, _ := newTestEngine(t)

	evCh, unsub := bus.Subscribe(events.TopicJobs)
	defer unsub()

	stepReady := make(chan struct{})
	releaseStep := make(chan struct{})

	id, err := eng.Submit(context.Background(), Spec{
		Type: "demo.live", TargetID: "site-a",
		Steps: []Step{
			{
				Name: "build_image", Weight: 50,
				Do: func(ctx context.Context, sc *StepContext) error {
					sc.Logf("Step 1/4 : FROM php:8.3-fpm")
					sc.SetProgress(50, "Step 2/4")
					close(stepReady)
					<-releaseStep
					sc.Logf("Step 4/4 : DONE")
					return nil
				},
				Undo: func(ctx context.Context, sc *StepContext) error {
					return nil
				},
			},
			{
				Name: "verify", Weight: 50,
				Do: func(ctx context.Context, sc *StepContext) error {
					return errors.New("intentional verify failure")
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("Submit: %v", err)
	}

	<-stepReady

	// While step 0 is STILL running, Engine.Get and Engine.List must expose live output & interpolated progress (~25%).
	mid, err := eng.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("Get mid-run: %v", err)
	}
	if mid.ProgressPct < 20 || mid.ProgressPct > 30 {
		t.Errorf("mid-run ProgressPct = %d, want ~25", mid.ProgressPct)
	}
	if !strings.Contains(mid.Steps[0].Output, "Step 1/4 : FROM php:8.3-fpm") {
		t.Errorf("expected live step output before completion, got %q", mid.Steps[0].Output)
	}

	list, err := eng.List(context.Background(), 10)
	if err != nil || len(list) == 0 {
		t.Fatalf("List mid-run: %v (len=%d)", err, len(list))
	}
	if list[0].ProgressPct < 20 {
		t.Errorf("List mid-run ProgressPct = %d, want >=20", list[0].ProgressPct)
	}

	close(releaseStep)

	final, err := eng.Wait(context.Background(), id)
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if final.Status != StatusRolledBack {
		t.Fatalf("final status = %s, want rolled_back", final.Status)
	}

	// Verify SSE events included intra-step progress AND rollback step notifications.
	var sawSubPct, sawRollingBack, sawRolledBack bool
	deadline := time.After(500 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-evCh:
			p, ok := ev.Payload.(events.JobUpdatedPayload)
			if !ok || p.JobID != string(id) {
				continue
			}
			if p.ProgressPct >= 20 && p.ProgressPct < 50 {
				sawSubPct = true
			}
			if strings.HasPrefix(p.CurrentStep, "rolling back:") {
				sawRollingBack = true
			}
			if strings.HasPrefix(p.CurrentStep, "rolled back:") {
				sawRolledBack = true
			}
			if p.Status == string(StatusRolledBack) {
				break drain
			}
		case <-deadline:
			break drain
		}
	}
	if !sawSubPct {
		t.Errorf("did not receive intra-step sub-progress SSE event")
	}
	if !sawRollingBack || !sawRolledBack {
		t.Errorf("expected rollback SSE events (rollingBack=%v rolledBack=%v)", sawRollingBack, sawRolledBack)
	}
}
