package logs

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"time"
)

const (
	maxInitialTailBytes = 256 * 1024
	filePollInterval    = 120 * time.Millisecond
)

type lineRateLimiter struct {
	maxPerSec int
	window    time.Time
	count     int
}

func newRateLimiter(maxPerSec int) *lineRateLimiter {
	if maxPerSec <= 0 {
		maxPerSec = 500
	}
	return &lineRateLimiter{maxPerSec: maxPerSec, window: time.Now()}
}

func (r *lineRateLimiter) Wait(ctx context.Context) error {
	now := time.Now()
	if now.Sub(r.window) >= time.Second {
		r.window = now
		r.count = 0
	}
	if r.count < r.maxPerSec {
		r.count++
		return nil
	}
	sleep := time.Second - now.Sub(r.window)
	if sleep < 10*time.Millisecond {
		sleep = 10 * time.Millisecond
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(sleep):
		r.window = time.Now()
		r.count = 1
		return nil
	}
}

// TailFile streams the last tailLines lines of path and (when follow == true) continues streaming new lines,
// seamlessly handling log rotation (inode change), truncation (size < offset), and delayed file creation (LOG-01).
func TailFile(ctx context.Context, path string, tailLines int, follow bool, maxLinesPerSec int, emit func(line string) error) error {
	limiter := newRateLimiter(maxLinesPerSec)

	f, ino, err := openExistingOrWait(ctx, path, follow)
	if err != nil {
		return err
	}
	if f == nil {
		return nil // non-follow on missing file -> clean empty output
	}
	defer func() {
		if f != nil {
			_ = f.Close()
		}
	}()

	// Emit initial tail lines.
	initial, offset, err := readLastLines(f, tailLines)
	if err != nil {
		return err
	}
	for _, line := range initial {
		if err := limiter.Wait(ctx); err != nil {
			return err
		}
		if err := emit(line); err != nil {
			return err
		}
	}
	if !follow {
		return nil
	}

	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReader(f)
	var partial bytes.Buffer

	drain := func() error {
		for {
			chunk, rErr := reader.ReadBytes('\n')
			if len(chunk) > 0 {
				offset += int64(len(chunk))
				if chunk[len(chunk)-1] == '\n' {
					partial.Write(bytes.TrimRight(chunk, "\r\n"))
					line := partial.String()
					partial.Reset()
					if err := limiter.Wait(ctx); err != nil {
						return err
					}
					if err := emit(line); err != nil {
						return err
					}
				} else {
					partial.Write(chunk)
				}
			}
			if errors.Is(rErr, io.EOF) {
				return nil
			}
			if rErr != nil {
				return rErr
			}
		}
	}

	ticker := time.NewTicker(filePollInterval)
	defer ticker.Stop()

	for {
		if err := drain(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}

		// Detect rotation (inode changed) or truncation (file shrank).
		curStat, sErr := os.Stat(path)
		if sErr != nil {
			if errors.Is(sErr, os.ErrNotExist) {
				// File unlinked during rotation; wait for replacement.
				continue
			}
			continue
		}
		curIno := fileInode(curStat)
		if curIno != ino {
			// Drain any final lines written to the old rotated file before reopening.
			if err := drain(); err != nil {
				return err
			}
			_ = f.Close()
			nf, oErr := os.Open(path)
			if oErr != nil {
				f = nil
				continue
			}
			f = nf
			ino = curIno
			offset = 0
			partial.Reset()
			reader.Reset(f)
			continue
		}
		if curStat.Size() < offset {
			// File was truncated in place (e.g. copytruncate).
			if _, err := f.Seek(0, io.SeekStart); err == nil {
				offset = 0
				partial.Reset()
				reader.Reset(f)
			}
		}
	}
}

func openExistingOrWait(ctx context.Context, path string, follow bool) (*os.File, uint64, error) {
	for {
		f, err := os.Open(path)
		if err == nil {
			st, sErr := f.Stat()
			if sErr != nil {
				_ = f.Close()
				return nil, 0, sErr
			}
			return f, fileInode(st), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, 0, err
		}
		if !follow {
			return nil, 0, nil
		}
		select {
		case <-ctx.Done():
			return nil, 0, nil
		case <-time.After(filePollInterval):
		}
	}
}

func readLastLines(f *os.File, n int) ([]string, int64, error) {
	st, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	size := st.Size()
	if size == 0 || n <= 0 {
		return nil, size, nil
	}
	start := int64(0)
	if size > maxInitialTailBytes {
		start = size - maxInitialTailBytes
	}
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, 0, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, size-start))
	if err != nil {
		return nil, 0, err
	}
	if start > 0 {
		// Drop partial first line when seeking mid-file.
		if idx := bytes.IndexByte(raw, '\n'); idx >= 0 {
			raw = raw[idx+1:]
		}
	}
	raw = bytes.TrimRight(raw, "\r\n")
	if len(raw) == 0 {
		return nil, size, nil
	}
	parts := bytes.Split(raw, []byte("\n"))
	if len(parts) > n {
		parts = parts[len(parts)-n:]
	}
	lines := make([]string, 0, len(parts))
	for _, p := range parts {
		lines = append(lines, string(bytes.TrimRight(p, "\r")))
	}
	return lines, size, nil
}

func fileInode(fi os.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return st.Ino
	}
	return 0
}
