package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/accnet/woodev/internal/core"
	"golang.org/x/sys/unix"
)

// InstanceLock enforces a single running WooDev daemon per workspace via flock(2).
type InstanceLock struct {
	path string
	file *os.File
}

// AcquireInstanceLock acquires an exclusive non-blocking flock on lockPath and writes the current PID.
// If another daemon holds the lock, returns ErrConflict containing the existing daemon's PID.
func AcquireInstanceLock(lockPath string) (*InstanceLock, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, core.ExternalError("fs", fmt.Sprintf("cannot create lock dir for %s", lockPath), "Check workspace permissions.", err)
	}

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, core.ExternalError("fs", fmt.Sprintf("cannot open lock file %s", lockPath), "Check file permissions.", err)
	}

	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			pid := readLockPID(lockPath)
			msg := "WooDev daemon is already running"
			if pid > 0 {
				msg = fmt.Sprintf("WooDev daemon is already running (PID %d)", pid)
			}
			return nil, core.ConflictError(msg, "Run `woodev status` or stop the running daemon before starting another.", err)
		}
		return nil, core.ExternalError("fs", fmt.Sprintf("flock failed on %s", lockPath), "Verify filesystem supports flock.", err)
	}

	if err := f.Truncate(0); err == nil {
		_, _ = f.Seek(0, 0)
		_, _ = fmt.Fprintf(f, "%d\n", os.Getpid())
		_ = f.Sync()
	}

	return &InstanceLock{path: lockPath, file: f}, nil
}

// Release unlocks and closes the lock file descriptor.
func (l *InstanceLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
	return f.Close()
}

func readLockPID(lockPath string) int {
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}
