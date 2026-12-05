package database

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

// ExportSummary summarizes a completed streaming SQL export (DB-10).
type ExportSummary struct {
	Path            string    `json:"path,omitempty"`
	FileName        string    `json:"file_name,omitempty"`
	RawBytes        int64     `json:"raw_bytes"`
	CompressedBytes int64     `json:"compressed_bytes"`
	DurationMs      int64     `json:"duration_ms"`
	CreatedAt       time.Time `json:"created_at"`
}

// ExportFileEntry describes a saved `.sql.gz` export in `backups/<slug>/`.
type ExportFileEntry struct {
	FileName  string `json:"file_name"`
	Path      string `json:"path"`
	SizeBytes int64  `json:"size_bytes"`
	CreatedAt string `json:"created_at"`
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	n, err := cw.w.Write(p)
	cw.n += int64(n)
	return n, err
}

// StreamExportSQLGzip streams `mariadb-dump --single-transaction --quick` directly into gzip writer `dst`
// with O(1) memory footprint, periodic byte progress callbacks, and immediate context cancellation (DB-10).
func (m *Manager) StreamExportSQLGzip(ctx context.Context, dbName string, dst io.Writer, onProgress func(rawBytes int64)) (ExportSummary, error) {
	start := time.Now()
	if err := ValidateManagedDB(dbName); err != nil {
		return ExportSummary{}, err
	}
	cid, rootPass, err := m.findMariaDBAndPass(ctx)
	if err != nil {
		return ExportSummary{}, err
	}

	cw := &countingWriter{w: dst}
	gw := gzip.NewWriter(cw)

	// Use real streaming `docker exec` when backed by real *docker.Client; fall back to Engine.Exec for unit fakes.
	if _, isRealDocker := m.Docker.(*docker.Client); isRealDocker {
		cmd := exec.CommandContext(ctx, "docker",
			"exec", "-i",
			"--user", "0:0",
			"-e", "MYSQL_PWD="+rootPass,
			cid,
			"mariadb-dump",
			"-u", "root",
			"--single-transaction",
			"--quick",
			"--routines",
			"--triggers",
			"--default-character-set=utf8mb4",
			dbName,
		)
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			_ = gw.Close()
			return ExportSummary{}, core.ExternalError("mariadb-dump", "cannot attach stdout pipe", "", err)
		}
		var stderrBuf bytes.Buffer
		cmd.Stderr = &limitedWriter{w: &stderrBuf, remain: 32 * 1024}

		if err := cmd.Start(); err != nil {
			_ = gw.Close()
			return ExportSummary{}, core.ExternalError("mariadb-dump", "failed starting mariadb-dump", "Verify Docker and MariaDB container are running.", err)
		}

		buf := make([]byte, 64*1024)
		var rawTotal int64
		var lastReported int64
		var copyErr error
		for {
			if ctx.Err() != nil {
				copyErr = ctx.Err()
				break
			}
			nr, rErr := stdout.Read(buf)
			if nr > 0 {
				if _, wErr := gw.Write(buf[:nr]); wErr != nil {
					copyErr = wErr
					break
				}
				rawTotal += int64(nr)
				if onProgress != nil && rawTotal-lastReported >= 256*1024 {
					lastReported = rawTotal
					onProgress(rawTotal)
				}
			}
			if rErr == io.EOF {
				break
			}
			if rErr != nil {
				copyErr = rErr
				break
			}
		}

		waitErr := cmd.Wait()
		if copyErr != nil {
			_ = gw.Close()
			if ctx.Err() != nil {
				return ExportSummary{}, ctx.Err()
			}
			return ExportSummary{}, core.ExternalError("mariadb-dump", "streaming SQL export interrupted: "+copyErr.Error(), "", copyErr)
		}
		if waitErr != nil {
			_ = gw.Close()
			if ctx.Err() != nil {
				return ExportSummary{}, ctx.Err()
			}
			return ExportSummary{}, core.ExternalError("mariadb-dump", "mariadb-dump failed: "+strings.TrimSpace(stderrBuf.String()), "Check MariaDB container health and database state.", waitErr)
		}
		if err := gw.Close(); err != nil {
			return ExportSummary{}, err
		}
		if onProgress != nil && rawTotal > lastReported {
			onProgress(rawTotal)
		}
		return ExportSummary{
			RawBytes:        rawTotal,
			CompressedBytes: cw.n,
			DurationMs:      time.Since(start).Milliseconds(),
			CreatedAt:       time.Now().UTC(),
		}, nil
	}

	// Unit-test fallback via Engine.Exec.
	res, err := m.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: "0:0",
		Env:  []string{"MYSQL_PWD=" + rootPass},
		Cmd: []string{
			"mariadb-dump",
			"-u", "root",
			"--single-transaction",
			"--quick",
			"--routines",
			"--triggers",
			"--default-character-set=utf8mb4",
			dbName,
		},
	})
	if err != nil {
		_ = gw.Close()
		return ExportSummary{}, core.ExternalError("mariadb-dump", "failed executing mariadb-dump", "", err)
	}
	if res.ExitCode != 0 {
		_ = gw.Close()
		return ExportSummary{}, core.ExternalError("mariadb-dump", fmt.Sprintf("mariadb-dump failed (exit %d): %s", res.ExitCode, strings.TrimSpace(res.Stderr)), "", nil)
	}
	rawBytes := []byte(res.Stdout)
	if _, err := gw.Write(rawBytes); err != nil {
		_ = gw.Close()
		return ExportSummary{}, err
	}
	if err := gw.Close(); err != nil {
		return ExportSummary{}, err
	}
	if onProgress != nil {
		onProgress(int64(len(rawBytes)))
	}
	return ExportSummary{
		RawBytes:        int64(len(rawBytes)),
		CompressedBytes: cw.n,
		DurationMs:      time.Since(start).Milliseconds(),
		CreatedAt:       time.Now().UTC(),
	}, nil
}

// ExportSQLGzipToFile streams a managed DB export into `dstPath` atomically (temp file + fsync + rename; cleans temp on cancel/error).
func (m *Manager) ExportSQLGzipToFile(ctx context.Context, dbName, dstPath string, onProgress func(rawBytes int64)) (ExportSummary, error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o750); err != nil {
		return ExportSummary{}, core.ExternalError("fs", "cannot create backup export directory", "", err)
	}
	tmpPath := fmt.Sprintf("%s.tmp-%d", dstPath, time.Now().UnixNano())
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return ExportSummary{}, core.ExternalError("fs", "cannot create temporary SQL export file", "", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	sum, err := m.StreamExportSQLGzip(ctx, dbName, f, onProgress)
	if err != nil {
		_ = f.Close()
		return ExportSummary{}, err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return ExportSummary{}, err
	}
	if err := f.Close(); err != nil {
		return ExportSummary{}, err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return ExportSummary{}, err
	}
	cleanup = false
	sum.Path = dstPath
	sum.FileName = filepath.Base(dstPath)
	return sum, nil
}

// SiteDBBackupsDir returns `backups/<slug>/sql` safely inside workspace backups directory.
func (m *Manager) SiteDBBackupsDir(slug string) (string, error) {
	return fsutil.SafeJoin(m.Paths.BackupsDir(), filepath.Join(slug, "sql"))
}

// ListSiteDBExports lists saved `.sql.gz` files for `slug`, newest first.
func (m *Manager) ListSiteDBExports(slug string) ([]ExportFileEntry, error) {
	dir, err := m.SiteDBBackupsDir(slug)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []ExportFileEntry{}, nil
		}
		return nil, err
	}
	var out []ExportFileEntry
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".sql.gz") {
			continue
		}
		info, err := de.Info()
		if err != nil {
			continue
		}
		out = append(out, ExportFileEntry{
			FileName:  de.Name(),
			Path:      filepath.Join(dir, de.Name()),
			SizeBytes: info.Size(),
			CreatedAt: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out, nil
}

type limitedWriter struct {
	w      io.Writer
	remain int
}

func (lw *limitedWriter) Write(p []byte) (int, error) {
	if lw.remain <= 0 {
		return len(p), nil
	}
	n := len(p)
	if n > lw.remain {
		n = lw.remain
	}
	_, _ = lw.w.Write(p[:n])
	lw.remain -= n
	return len(p), nil
}
