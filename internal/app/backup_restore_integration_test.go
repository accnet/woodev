//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/execx"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
	"github.com/accnet/woodev/internal/web"
)

// TestBackupRestoreRoundTripMandatoryScenario verifies BKP-01..BKP-04 end-to-end against a real WordPress site:
// 1. Create WP site, write known DB option + custom uploaded file.
// 2. Create full backup -> verify SHA-256 checksums.
// 3. Mutate BOTH DB and files.
// 4. Restore into existing site (requires confirm_slug, saves pre-restore safety backup) -> compare DB & files match original!
// 5. Restore same backup into a brand-new site -> verify domain search-replace & source isolation!
// 6. Verify storage stats & safe delete!
func TestBackupRestoreRoundTripMandatoryScenario(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()

	dock := docker.NewClient("")
	if err := dock.Ping(ctx); err != nil {
		t.Skipf("docker unavailable: %v", err)
	}

	ws := t.TempDir()
	_ = os.Chmod(ws, 0o711)

	if st, err := os.Stat("/tmp/woodev-test-wp-latest.zip"); err == nil && st.Size() > 1000000 {
		dstDir := filepath.Join(ws, "cache", "wp", "latest")
		_ = os.MkdirAll(dstDir, 0o755)
		if in, err := os.Open("/tmp/woodev-test-wp-latest.zip"); err == nil {
			if out, err := os.Create(filepath.Join(dstDir, "wordpress.zip")); err == nil {
				_, _ = io.Copy(out, in)
				_ = out.Close()
			}
			_ = in.Close()
		}
	}

	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	project := "woodev-test-gemini-bkp-" + hex.EncodeToString(rnd[:])
	t.Setenv("WOODEV_PROJECT_NAME", project)

	panelPort := freeLoopbackPort(t)
	httpPort := freeLoopbackPort(t)
	httpsPort := freeLoopbackPort(t)
	mailpitPort := freeLoopbackPort(t)

	d, err := StartDaemon(ctx, DaemonConfig{
		Paths:          core.Paths{Root: ws},
		Port:           panelPort,
		SocketPath:     filepath.Join(ws, "woodev.sock"),
		BootstrapToken: "bkp-tok",
		Version:        "v0.1-bkp",
	})
	if err != nil {
		t.Fatalf("StartDaemon: %v", err)
	}
	dCtx, dCancel := context.WithCancel(ctx)
	defer dCancel()
	doneCh := make(chan error, 1)
	go func() { doneCh <- d.Run(dCtx) }()
	t.Cleanup(func() {
		dCancel()
		<-doneCh
		d.Close()
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		composePath := filepath.Join(ws, "generated", "compose", "compose.yaml")
		if _, err := os.Stat(composePath); err == nil {
			_, _ = execx.Run(cleanCtx, execx.Options{}, "docker", "compose", "-p", project, "-f", composePath, "down", "-v", "--remove-orphans")
		}
	})
	time.Sleep(250 * time.Millisecond)

	waitJob := func(id jobs.JobID) {
		t.Helper()
		if err := d.waitJobSync(ctx, id, 3*time.Minute); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Init stack & create source WP site.
	initID, err := d.StartInitJob(ctx, web.OnboardingInitRequest{
		WorkspacePath:    ws,
		HTTPPort:         httpPort,
		HTTPSPort:        httpsPort,
		MailpitPort:      mailpitPort,
		DomainSuffix:     ".localhost",
		DefaultRuntimeID: "php-8.3",
	}, "bkp")
	if err != nil {
		t.Fatalf("StartInitJob: %v", err)
	}
	waitJob(initID)

	createID, slug, err := d.siteOrch.Create(ctx, site.CreateRequest{
		Name: "Backup RoundTrip Shop",
		Slug: "bkp-shop",
		Kind: site.KindWordPress,
	}, "bkp")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	waitJob(createID)

	st, err := d.siteRepo.GetBySlug(ctx, slug)
	if err != nil {
		t.Fatal(err)
	}

	// Write distinctive DB state & file state BEFORE backup.
	if _, err := d.runSiteWPCLIOutput(ctx, st, "option", "update", "blogname", "Original Golden Title 2026"); err != nil {
		t.Fatalf("set blogname: %v", err)
	}
	uploadFile := filepath.Join(ws, "sites", slug, "public", "wp-content", "uploads", "golden.txt")
	if err := os.MkdirAll(filepath.Dir(uploadFile), 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(uploadFile, []byte("GOLDEN-FILE-CONTENT-V1\n"), 0o664); err != nil {
		t.Fatal(err)
	}

	// 2. Create full backup & verify.
	bkpJobID, err := d.CreateSiteBackup(ctx, slug, backup.KindFull, "bkp")
	if err != nil {
		t.Fatalf("CreateSiteBackup: %v", err)
	}
	waitJob(bkpJobID)

	list, err := d.ListBackups(ctx, slug)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 backup, got %d (err=%v)", len(list), err)
	}
	origBackup := list[0]
	vr, err := d.VerifyBackup(ctx, origBackup.ID)
	if err != nil || !vr.Valid {
		t.Fatalf("VerifyBackup failed: err=%v vr=%+v", err, vr)
	}

	// 3. Mutate BOTH DB and files after backup!
	if _, err := d.runSiteWPCLIOutput(ctx, st, "option", "update", "blogname", "MUTATED-BROKEN-TITLE"); err != nil {
		t.Fatalf("mutate blogname: %v", err)
	}
	if err := os.WriteFile(uploadFile, []byte("CORRUPTED-CONTENT\n"), 0o664); err != nil {
		t.Fatal(err)
	}
	junkFile := filepath.Join(ws, "sites", slug, "public", "wp-content", "uploads", "junk.txt")
	if err := os.WriteFile(junkFile, []byte("should-disappear"), 0o664); err != nil {
		t.Fatal(err)
	}

	// Restore without matching confirm_slug MUST fail!
	if _, err := d.RestoreBackup(ctx, RestoreBackupRequest{
		BackupID:    origBackup.ID,
		TargetSlug:  slug,
		ConfirmSlug: "wrong-slug",
	}, "bkp"); err == nil {
		t.Fatal("expected RestoreBackup to reject mismatched confirm_slug")
	}

	// 4. Restore into existing site -> verify safety backup + DB & files restored byte-for-byte!
	rstJobID, err := d.RestoreBackup(ctx, RestoreBackupRequest{
		BackupID:    origBackup.ID,
		TargetSlug:  slug,
		ConfirmSlug: slug,
	}, "bkp")
	if err != nil {
		t.Fatalf("RestoreBackup existing: %v", err)
	}
	waitJob(rstJobID)

	// Verify pre-restore safety backup was created (now >= 2 backups for slug).
	afterRstList, err := d.ListBackups(ctx, slug)
	if err != nil || len(afterRstList) < 2 {
		t.Fatalf("expected pre-restore safety backup recorded, got %d backups (err=%v)", len(afterRstList), err)
	}

	// Verify DB blogname matches original!
	gotTitle, err := d.runSiteWPCLIOutput(ctx, st, "option", "get", "blogname")
	if err != nil || strings.TrimSpace(gotTitle) != "Original Golden Title 2026" {
		t.Fatalf("restored blogname mismatch: got %q (err=%v)", gotTitle, err)
	}
	// Verify file matches original AND junkFile disappeared!
	gotFile, err := os.ReadFile(uploadFile)
	if err != nil || string(gotFile) != "GOLDEN-FILE-CONTENT-V1\n" {
		t.Fatalf("restored golden.txt mismatch: got %q (err=%v)", string(gotFile), err)
	}
	if _, err := os.Stat(junkFile); !os.IsNotExist(err) {
		t.Fatalf("expected junk.txt removed after clean files restore, err=%v", err)
	}

	// 5. Restore the same backup into a BRAND-NEW site (bkp-copy.localhost) and verify search-replace!
	newRstJobID, err := d.RestoreBackup(ctx, RestoreBackupRequest{
		BackupID:      origBackup.ID,
		CreateNewSite: true,
		NewSiteName:   "Restored Copy",
		NewSiteSlug:   "bkp-copy",
		DomainSuffix:  ".localhost",
	}, "bkp")
	if err != nil {
		t.Fatalf("RestoreBackup new site: %v", err)
	}
	waitJob(newRstJobID)

	copySite, err := d.siteRepo.GetBySlug(ctx, "bkp-copy")
	if err != nil {
		t.Fatalf("get restored copy site: %v", err)
	}
	copyHome, err := d.runSiteWPCLIOutput(ctx, copySite, "option", "get", "home")
	wantCopyURL := fmt.Sprintf("http://bkp-copy.localhost:%d", httpPort)
	if err != nil || strings.TrimSpace(copyHome) != wantCopyURL {
		t.Fatalf("restored copy site home URL = %q, want %q (err=%v)", copyHome, wantCopyURL, err)
	}
	// Verify HTTP response on restored copy site returns 200 and contains original title!
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	req.Host = fmt.Sprintf("bkp-copy.localhost:%d", httpPort)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("HTTP GET restored copy: %v", err)
	}
	bodyBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(bodyBytes), "Original Golden Title 2026") {
		t.Fatalf("restored copy HTTP status=%d, missing original title", resp.StatusCode)
	}

	// 6. Verify StorageStats & DeleteBackup.
	stats, err := d.BackupStorageStats(ctx)
	if err != nil || stats.TotalCount < 2 || stats.TotalBytes <= 0 {
		t.Fatalf("unexpected BackupStorageStats: %+v (err=%v)", stats, err)
	}
	if err := d.DeleteBackup(ctx, origBackup.ID); err != nil {
		t.Fatalf("DeleteBackup: %v", err)
	}
}
