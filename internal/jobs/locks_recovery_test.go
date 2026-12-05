package jobs

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/store"
)

func TestKeyedLocksOrderingAndIsolation(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "woodev.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	lm := NewLockManager()
	eng := NewEngine(st, events.NewBus(nil, 256), nil, 8, lm)
	defer eng.Close()

	// 1. Two jobs on SAME site must run strictly sequentially.
	var inSiteA atomic.Int32
	var maxConcurrentSameSite atomic.Int32
	runSiteJob := func(site string, hold time.Duration) JobID {
		id, err := eng.Submit(context.Background(), Spec{
			Type: "site.op", TargetID: site,
			Locks: []LockRequest{{Key: "stack", Mode: LockRead}, {Key: "site:" + site, Mode: LockWrite}},
			Steps: []Step{{Name: "work", Do: func(ctx context.Context, sc *StepContext) error {
				if site == "a" {
					cur := inSiteA.Add(1)
					for {
						prev := maxConcurrentSameSite.Load()
						if cur <= prev || maxConcurrentSameSite.CompareAndSwap(prev, cur) {
							break
						}
					}
					time.Sleep(hold)
					inSiteA.Add(-1)
				} else {
					time.Sleep(hold)
				}
				return nil
			}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	jA1 := runSiteJob("a", 40*time.Millisecond)
	jA2 := runSiteJob("a", 40*time.Millisecond)
	_, _ = eng.Wait(context.Background(), jA1)
	_, _ = eng.Wait(context.Background(), jA2)
	if maxConcurrentSameSite.Load() != 1 {
		t.Fatalf("same-site jobs overlapped: maxConcurrent=%d", maxConcurrentSameSite.Load())
	}

	// 2. Jobs on DIFFERENT sites run in parallel.
	bothRunning := make(chan struct{})
	var runningDiff atomic.Int32
	makeParallel := func(site string) JobID {
		id, err := eng.Submit(context.Background(), Spec{
			Type: "site.op", TargetID: site,
			Locks: []LockRequest{{Key: "stack", Mode: LockRead}, {Key: "site:" + site, Mode: LockWrite}},
			Steps: []Step{{Name: "work", Do: func(ctx context.Context, sc *StepContext) error {
				if runningDiff.Add(1) == 2 {
					close(bothRunning)
				}
				select {
				case <-bothRunning:
					return nil
				case <-time.After(2 * time.Second):
					return fmt.Errorf("different sites did not run in parallel")
				}
			}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	jP1 := makeParallel("s1")
	jP2 := makeParallel("s2")
	r1, _ := eng.Wait(context.Background(), jP1)
	r2, _ := eng.Wait(context.Background(), jP2)
	if r1.Status != StatusSucceeded || r2.Status != StatusSucceeded {
		t.Fatalf("different site parallel jobs failed: %s, %s", r1.Status, r2.Status)
	}

	// 3. stack:W blocks site jobs until released.
	stackHeld := make(chan struct{})
	releaseStack := make(chan struct{})
	var siteRanWhileStackHeld atomic.Bool
	var stackActive atomic.Bool

	jStack, _ := eng.Submit(context.Background(), Spec{
		Type: "stack.restart", TargetID: "woodev",
		Locks: []LockRequest{{Key: "stack", Mode: LockWrite}},
		Steps: []Step{{Name: "hold", Do: func(ctx context.Context, sc *StepContext) error {
			stackActive.Store(true)
			close(stackHeld)
			<-releaseStack
			stackActive.Store(false)
			return nil
		}}},
	})
	<-stackHeld

	jBlocked, _ := eng.Submit(context.Background(), Spec{
		Type: "site.create", TargetID: "blocked",
		Locks: []LockRequest{{Key: "stack", Mode: LockRead}, {Key: "site:blocked", Mode: LockWrite}},
		Steps: []Step{{Name: "check", Do: func(ctx context.Context, sc *StepContext) error {
			if stackActive.Load() {
				siteRanWhileStackHeld.Store(true)
			}
			return nil
		}}},
	})
	time.Sleep(40 * time.Millisecond)
	close(releaseStack)
	_, _ = eng.Wait(context.Background(), jStack)
	_, _ = eng.Wait(context.Background(), jBlocked)
	if siteRanWhileStackHeld.Load() {
		t.Fatal("site job ran while stack:W lock was held")
	}
}

func TestFiftyRandomConcurrentJobsNoDeadlock(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "woodev.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	lm := NewLockManager()
	eng := NewEngine(st, events.NewBus(nil, 512), nil, 8, lm)
	defer eng.Close()

	rng := rand.New(rand.NewSource(42))
	runtimes := []string{"runtime:php-8.3", "runtime:php-8.1"}
	sites := []string{"site:s1", "site:s2", "site:s3", "site:s4", "site:s5"}

	var ids []JobID
	for i := range 50 {
		// Intentionally request locks in scrambled order to verify NormalizeLocks prevents deadlocks.
		var reqs []LockRequest
		if rng.Intn(10) == 0 {
			reqs = append(reqs, LockRequest{Key: "stack", Mode: LockWrite})
		} else {
			reqs = append(reqs, LockRequest{Key: sites[rng.Intn(len(sites))], Mode: LockWrite})
			reqs = append(reqs, LockRequest{Key: runtimes[rng.Intn(len(runtimes))], Mode: LockMode([]string{"r", "w"}[rng.Intn(2)])})
			reqs = append(reqs, LockRequest{Key: "stack", Mode: LockRead})
		}

		id, err := eng.Submit(context.Background(), Spec{
			Type:  fmt.Sprintf("rand.%d", i),
			Locks: reqs,
			Steps: []Step{{Name: "work", Do: func(ctx context.Context, sc *StepContext) error {
				time.Sleep(time.Duration(1+rng.Intn(4)) * time.Millisecond)
				return nil
			}}},
		})
		if err != nil {
			t.Fatalf("Submit %d: %v", i, err)
		}
		ids = append(ids, id)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(jid JobID) {
			defer wg.Done()
			j, err := eng.Wait(ctx, jid)
			if err != nil {
				t.Errorf("Wait %s failed (possible deadlock): %v", jid, err)
				return
			}
			if j.Status != StatusSucceeded {
				t.Errorf("job %s status = %s, want succeeded", jid, j.Status)
			}
		}(id)
	}
	wg.Wait()
}

func TestSubprocessCrashRecoveryResumeAndRollback(t *testing.T) {
	if os.Getenv("WOODEV_JOB_CRASH_HELPER") == "1" {
		dbPath := os.Getenv("WOODEV_CRASH_DB")
		readyFile := os.Getenv("WOODEV_CRASH_READY")
		resumable := os.Getenv("WOODEV_CRASH_RESUMABLE") == "1"

		st, err := store.Open(context.Background(), dbPath)
		if err != nil {
			os.Exit(2)
		}
		eng := NewEngine(st, nil, nil, 2, NewLockManager())
		_, err = eng.Submit(context.Background(), Spec{
			Type: "crash.demo", TargetID: "site1",
			Steps: []Step{
				{Name: "s1", Resumable: true, Do: func(ctx context.Context, sc *StepContext) error { return nil }},
				{Name: "s2", Resumable: resumable, Do: func(ctx context.Context, sc *StepContext) error {
					_ = os.WriteFile(readyFile, []byte("in-step-2"), 0o600)
					time.Sleep(30 * time.Second) // wait for SIGKILL from parent
					return nil
				}},
			},
		})
		if err != nil {
			os.Exit(3)
		}
		select {}
	}

	for _, tc := range []struct {
		name       string
		resumable  bool
		wantStatus Status
		wantUndo   bool
	}{
		{"resumable job auto-resumes after SIGKILL", true, StatusSucceeded, false},
		{"non-resumable job auto-rolls-back after SIGKILL", false, StatusRolledBack, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "woodev.db")
			readyFile := filepath.Join(dir, "ready")

			cmd := exec.Command(os.Args[0], "-test.run=TestSubprocessCrashRecoveryResumeAndRollback")
			resFlag := "0"
			if tc.resumable {
				resFlag = "1"
			}
			cmd.Env = append(os.Environ(),
				"WOODEV_JOB_CRASH_HELPER=1",
				"WOODEV_CRASH_DB="+dbPath,
				"WOODEV_CRASH_READY="+readyFile,
				"WOODEV_CRASH_RESUMABLE="+resFlag,
			)
			if err := cmd.Start(); err != nil {
				t.Fatalf("start crash helper: %v", err)
			}

			// Wait until child is inside step 2, then SIGKILL abruptly!
			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(readyFile); err == nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, err := os.Stat(readyFile); err != nil {
				_ = cmd.Process.Kill()
				t.Fatalf("child never reached step 2")
			}
			_ = cmd.Process.Signal(syscall.SIGKILL)
			_ = cmd.Wait()

			// Re-open DB as a freshly restarted daemon and run RecoverOnStartup.
			st, err := store.Open(context.Background(), dbPath)
			if err != nil {
				t.Fatalf("reopen DB: %v", err)
			}
			defer func() { _ = st.Close() }()

			eng := NewEngine(st, events.NewBus(nil, 64), nil, 2, NewLockManager())
			defer eng.Close()

			var undoCalled atomic.Bool
			var step2Resumed atomic.Bool
			rep, err := eng.RecoverOnStartup(context.Background(), func(j Job) (Spec, bool) {
				if j.Type != "crash.demo" {
					return Spec{}, false
				}
				return Spec{
					Type: "crash.demo", TargetID: j.TargetID,
					Steps: []Step{
						{
							Name: "s1", Resumable: true,
							Do:   func(ctx context.Context, sc *StepContext) error { return nil },
							Undo: func(ctx context.Context, sc *StepContext) error { undoCalled.Store(true); return nil },
						},
						{
							Name: "s2", Resumable: tc.resumable,
							Do: func(ctx context.Context, sc *StepContext) error { step2Resumed.Store(true); return nil },
						},
					},
				}, true
			})
			if err != nil {
				t.Fatalf("RecoverOnStartup: %v", err)
			}
			if len(rep.Interrupted) != 1 {
				t.Fatalf("expected 1 interrupted job, got %+v", rep)
			}

			j, err := eng.Wait(context.Background(), rep.Interrupted[0])
			if err != nil {
				t.Fatalf("Wait recovered job: %v", err)
			}
			if j.Status != tc.wantStatus {
				t.Fatalf("recovered status = %s, want %s (err=%s)", j.Status, tc.wantStatus, j.ErrorMessage)
			}
			if undoCalled.Load() != tc.wantUndo {
				t.Errorf("undoCalled = %v, want %v", undoCalled.Load(), tc.wantUndo)
			}
			if tc.resumable && !step2Resumed.Load() {
				t.Errorf("expected step 2 to be resumed")
			}
		})
	}
}
