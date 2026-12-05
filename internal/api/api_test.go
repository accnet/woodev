package api

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
)

type stubBackend struct {
	version VersionResponse
	status  StatusResponse
	doctor  platform.PreflightReport
	jobs    []jobs.Job
}

func (b *stubBackend) VersionInfo() VersionResponse { return b.version }
func (b *stubBackend) Status(context.Context) (StatusResponse, error) {
	return b.status, nil
}
func (b *stubBackend) Doctor(context.Context) platform.PreflightReport {
	return b.doctor
}
func (b *stubBackend) Services(context.Context) ServicesResponse { return ServicesResponse{} }
func (b *stubBackend) InitAPI(context.Context, InitRequest, string) (jobs.JobID, error) {
	return "j_init", nil
}
func (b *stubBackend) StartStack(context.Context, string) (jobs.JobID, error)   { return "j_s1", nil }
func (b *stubBackend) StopStack(context.Context, string) (jobs.JobID, error)    { return "j_s2", nil }
func (b *stubBackend) RestartStack(context.Context, string) (jobs.JobID, error) { return "j_s3", nil }
func (b *stubBackend) StartService(context.Context, string, string) (jobs.JobID, error) {
	return "j_sv1", nil
}
func (b *stubBackend) StopService(context.Context, string, string) (jobs.JobID, error) {
	return "j_sv2", nil
}
func (b *stubBackend) RestartService(context.Context, string, string) (jobs.JobID, error) {
	return "j_sv3", nil
}
func (b *stubBackend) ListJobs(context.Context, int) ([]jobs.Job, error) {
	return b.jobs, nil
}
func (b *stubBackend) GetJob(_ context.Context, id jobs.JobID) (*jobs.Job, error) {
	for i := range b.jobs {
		if b.jobs[i].ID == id {
			cp := b.jobs[i]
			return &cp, nil
		}
	}
	return nil, core.NotFoundError("job not found", "Check ID.", nil)
}
func (b *stubBackend) CancelJob(id jobs.JobID) error {
	if id == "j_missing" {
		return core.NotFoundError("missing", "", nil)
	}
	return nil
}
func (b *stubBackend) ListSites(context.Context, site.ListFilter) ([]site.Site, error) {
	return []site.Site{}, nil
}
func (b *stubBackend) GetSite(_ context.Context, slug string) (*site.Site, error) {
	return nil, core.NotFoundError("site not found: "+slug, "", nil)
}
func (b *stubBackend) CreateSite(_ context.Context, req site.CreateRequest, _ string) (jobs.JobID, string, error) {
	return "j_site_create", req.Slug, nil
}
func (b *stubBackend) EnableSite(context.Context, string, string) (jobs.JobID, error) {
	return "j_site_enable", nil
}
func (b *stubBackend) DisableSite(context.Context, string, string) (jobs.JobID, error) {
	return "j_site_disable", nil
}
func (b *stubBackend) DeleteSite(context.Context, string, bool, string) (jobs.JobID, error) {
	return "j_site_delete", nil
}
func (b *stubBackend) RevealSiteSecret(_ context.Context, _ string, _ site.SecretKind) (string, error) {
	return "secret-val", nil
}
func (b *stubBackend) GetSiteWPConfig(_ context.Context, _ string) (site.WPConfigState, error) {
	return site.WPConfigState{WPEnvType: "local"}, nil
}
func (b *stubBackend) SetSiteWPConfig(_ context.Context, _ string, desired site.WPConfigState) (site.WPConfigState, error) {
	return desired, nil
}
func (b *stubBackend) ListLogSources(context.Context, string) ([]logs.Source, error) {
	return []logs.Source{}, nil
}
func (b *stubBackend) StreamLogs(context.Context, string, logs.Filter, func(logs.LogEntry) error) error {
	return nil
}
func (b *stubBackend) ListRuntimes(context.Context) ([]runtime.Record, error) {
	return nil, nil
}
func (b *stubBackend) RuntimeCatalog(context.Context) ([]runtime.CatalogEntry, error) {
	return runtime.SupportedCatalog(), nil
}
func (b *stubBackend) RuntimeImpact(context.Context, string, string) (runtime.Impact, error) {
	return runtime.Impact{}, nil
}
func (b *stubBackend) InstallRuntime(context.Context, string, string) (jobs.JobID, error) {
	return "job_rt_install", nil
}
func (b *stubBackend) RemoveRuntime(context.Context, string, string) (jobs.JobID, error) {
	return "job_rt_remove", nil
}
func (b *stubBackend) SetDefaultRuntime(context.Context, string) error {
	return nil
}
func (b *stubBackend) SwitchSiteRuntime(context.Context, string, string, string) (jobs.JobID, error) {
	return "job_switch_rt", nil
}
func (b *stubBackend) GetRuntimeSettings(context.Context, string) (runtime.RuntimeSettings, error) {
	return runtime.DefaultRuntimeSettings(), nil
}
func (b *stubBackend) UpdateRuntimeSettings(context.Context, string, runtime.RuntimeSettings, string) (jobs.JobID, error) {
	return "job_upd_rt", nil
}
func (b *stubBackend) GetSitePHPSettings(context.Context, string) (runtime.PoolSettings, error) {
	return runtime.DefaultPoolSettings(), nil
}
func (b *stubBackend) UpdateSitePHPSettings(context.Context, string, runtime.PoolSettings, string) (jobs.JobID, error) {
	return "job_upd_site_php", nil
}
func (b *stubBackend) ListBackups(context.Context, string) ([]backup.Record, error) {
	return nil, nil
}
func (b *stubBackend) BackupStorageStats(context.Context) (backup.StorageStats, error) {
	return backup.StorageStats{}, nil
}
func (b *stubBackend) CreateSiteBackup(context.Context, string, backup.Kind, string) (jobs.JobID, error) {
	return "job_bkp_create", nil
}
func (b *stubBackend) VerifyBackup(context.Context, string) (*backup.VerifyResult, error) {
	return &backup.VerifyResult{Valid: true}, nil
}
func (b *stubBackend) RestoreBackup(context.Context, backup.RestoreRequest, string) (jobs.JobID, error) {
	return "job_bkp_restore", nil
}
func (b *stubBackend) DeleteBackup(context.Context, string) error { return nil }
func (b *stubBackend) CloneSite(context.Context, site.CloneRequest, string) (jobs.JobID, string, error) {
	return "job_clone", "cloned-site", nil
}
func (b *stubBackend) EditSite(context.Context, string, site.EditRequest, string) (jobs.JobID, error) {
	return "job_edit", nil
}

func TestUnixSocket0600AndRoundTrip(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "woodev.sock")
	backend := &stubBackend{
		version: VersionResponse{
			Version:      "0.1.0-test",
			Commit:       "abc123",
			APIVersion:   APIVersion,
			PID:          os.Getpid(),
			PanelURL:     "http://127.0.0.1:7070",
			BootstrapURL: "http://127.0.0.1:7070/auth?token=tok",
			Workspace:    "/tmp/ws",
		},
		status: StatusResponse{
			Initialized:     true,
			DockerReachable: true,
			StackHealth:     "healthy",
			ActiveJobs:      1,
			PID:             os.Getpid(),
			PanelURL:        "http://127.0.0.1:7070",
		},
		jobs: []jobs.Job{
			{ID: "j_1", Type: "stack.start", Status: jobs.StatusRunning, ProgressPct: 50},
		},
	}

	srv := NewServer(sock, backend, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe(ctx) }()

	// Wait for socket to appear
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(sock); err == nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Verify strict 0600 socket permissions
	info, err := os.Stat(sock)
	if err != nil {
		t.Fatalf("stat socket: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket mode = %o, want 0600", perm)
	}

	cli := NewClient(sock, "0.1.0-test")

	ver, err := cli.Version(context.Background())
	if err != nil {
		t.Fatalf("Version: %v", err)
	}
	if ver.Version != "0.1.0-test" || ver.APIVersion != "v1" {
		t.Errorf("unexpected version: %+v", ver)
	}

	st, err := cli.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if !st.DockerReachable || st.ActiveJobs != 1 {
		t.Errorf("unexpected status: %+v", st)
	}

	list, err := cli.ListJobs(context.Background(), 10)
	if err != nil || len(list) != 1 || list[0].ID != "j_1" {
		t.Fatalf("ListJobs = %+v, err = %v", list, err)
	}

	_, err = cli.GetJob(context.Background(), "j_nope")
	if !errors.Is(err, core.ErrNotFound) {
		t.Errorf("GetJob missing err = %v, want ErrNotFound", err)
	}

	// Incompatible API header rejected with 412 Precondition Failed
	req, _ := http.NewRequest(http.MethodGet, "http://unix/api/v1/version", nil)
	req.Header.Set(HeaderAPIVersion, "v99")
	resp, err := cli.HTTP.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusPreconditionFailed {
		t.Errorf("incompatible API version status = %d, want 412", resp.StatusCode)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("shutdown err: %v", err)
	}
	if _, err := os.Stat(sock); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected socket removed on shutdown, got err=%v", err)
	}
}
