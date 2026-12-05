package runtime

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/store"
)

func TestRenderBuildContextDeterministicAndOfflineSkip(t *testing.T) {
	a1, err := RenderBuildContext("8.3")
	if err != nil {
		t.Fatalf("RenderBuildContext: %v", err)
	}
	a2, err := RenderBuildContext("8.3")
	if err != nil {
		t.Fatal(err)
	}
	if a1.Hash != a2.Hash || a1.ImageTag != a2.ImageTag || !bytes.Equal(a1.TarBytes, a2.TarBytes) {
		t.Fatalf("non-deterministic build context: %s != %s", a1.Hash, a2.Hash)
	}
	if !strings.HasPrefix(a1.ImageTag, "woodev/php-8.3:") {
		t.Errorf("unexpected ImageTag: %s", a1.ImageTag)
	}

	if _, err := RenderBuildContext("7.4"); !errors.Is(err, core.ErrValidation) {
		t.Errorf("expected ErrValidation for unsupported PHP 7.4, got %v", err)
	}

	// First EnsureImage builds; second EnsureImage sees cached image -> skips build (offline AC!)
	fe := &docker.FakeEngine{}
	_, built1, err := EnsureImage(context.Background(), fe, "8.3", nil)
	if err != nil || !built1 || fe.BuildCalls != 1 {
		t.Fatalf("first EnsureImage built=%v calls=%d err=%v", built1, fe.BuildCalls, err)
	}
	_, built2, err := EnsureImage(context.Background(), fe, "8.3", nil)
	if err != nil || built2 || fe.BuildCalls != 1 {
		t.Fatalf("second EnsureImage should skip rebuild: built=%v calls=%d err=%v", built2, fe.BuildCalls, err)
	}
}

func TestSubmitBuildJobStreamsProgressAndReportsFailure(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir()+"/woodev.db")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	eng := jobs.NewEngine(st, events.NewBus(nil, 16), nil, 2, jobs.NewLockManager())
	defer eng.Close()

	// Build failure records logs and marks job failed
	fe := &docker.FakeEngine{BuildErr: errors.New("network timeout downloading wp-cli.phar")}
	id, _, err := SubmitBuildJob(ctx, fe, eng, "8.3", "test")
	if err != nil {
		t.Fatal(err)
	}
	j, err := eng.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if j.Status != jobs.StatusFailed || !strings.Contains(j.ErrorMessage, "wp-cli.phar") {
		t.Fatalf("expected failed build job, got %+v", j)
	}
	if len(j.Steps) != 1 || !strings.Contains(j.Steps[0].Output, "building woodev/php-8.3:") {
		t.Errorf("expected streamed build line in step output, got %+v", j.Steps)
	}
}
