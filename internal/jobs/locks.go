package jobs

import (
	"context"
	"sort"
	"strings"
	"sync"
)

type rwEntry struct {
	readers int
	writer  bool
	changed chan struct{}
}

// LockManager provides deadlock-free keyed RW locks ordered strictly as:
// stack -> runtime:<id> -> site:<slug> -> other.
type LockManager struct {
	mu    sync.Mutex
	locks map[string]*rwEntry
}

// NewLockManager creates a new keyed lock manager.
func NewLockManager() *LockManager {
	return &LockManager{
		locks: make(map[string]*rwEntry),
	}
}

// NormalizeLocks deduplicates and sorts lock requests into the canonical deadlock-free hierarchy.
// If the same key is requested in both R and W modes, it is coalesced to W (no mid-job upgrades).
func NormalizeLocks(reqs []LockRequest) []LockRequest {
	byKey := make(map[string]LockMode, len(reqs))
	for _, r := range reqs {
		k := strings.TrimSpace(r.Key)
		if k == "" {
			continue
		}
		mode := r.Mode
		if mode != LockWrite {
			mode = LockRead
		}
		if cur, ok := byKey[k]; !ok || mode == LockWrite {
			byKey[k] = mode
		} else {
			byKey[k] = cur
		}
	}

	out := make([]LockRequest, 0, len(byKey))
	for k, m := range byKey {
		out = append(out, LockRequest{Key: k, Mode: m})
	}
	sort.Slice(out, func(i, j int) bool {
		ri, rj := lockRank(out[i].Key), lockRank(out[j].Key)
		if ri != rj {
			return ri < rj
		}
		return out[i].Key < out[j].Key
	})
	return out
}

func lockRank(key string) int {
	switch {
	case key == "stack":
		return 0
	case strings.HasPrefix(key, "runtime:"):
		return 1
	case strings.HasPrefix(key, "site:"):
		return 2
	default:
		return 3
	}
}

// Acquire acquires all requested locks in canonical order, respecting ctx cancellation.
// If acquiring any lock fails, all previously acquired locks are released immediately.
func (m *LockManager) Acquire(ctx context.Context, reqs []LockRequest) (func(), error) {
	ordered := NormalizeLocks(reqs)
	acquired := make([]LockRequest, 0, len(ordered))

	for _, req := range ordered {
		if err := m.acquireOne(ctx, req); err != nil {
			for i := len(acquired) - 1; i >= 0; i-- {
				m.releaseOne(acquired[i])
			}
			return nil, err
		}
		acquired = append(acquired, req)
	}

	var once sync.Once
	return func() {
		once.Do(func() {
			for i := len(acquired) - 1; i >= 0; i-- {
				m.releaseOne(acquired[i])
			}
		})
	}, nil
}

func (m *LockManager) acquireOne(ctx context.Context, req LockRequest) error {
	for {
		m.mu.Lock()
		ent, ok := m.locks[req.Key]
		if !ok {
			ent = &rwEntry{changed: make(chan struct{})}
			m.locks[req.Key] = ent
		}
		if req.Mode == LockWrite {
			if !ent.writer && ent.readers == 0 {
				ent.writer = true
				m.mu.Unlock()
				return nil
			}
		} else {
			if !ent.writer {
				ent.readers++
				m.mu.Unlock()
				return nil
			}
		}
		waitCh := ent.changed
		m.mu.Unlock()

		select {
		case <-waitCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (m *LockManager) releaseOne(req LockRequest) {
	m.mu.Lock()
	defer m.mu.Unlock()

	ent, ok := m.locks[req.Key]
	if !ok {
		return
	}
	if req.Mode == LockWrite {
		ent.writer = false
	} else if ent.readers > 0 {
		ent.readers--
	}
	close(ent.changed)
	if !ent.writer && ent.readers == 0 {
		delete(m.locks, req.Key)
	} else {
		ent.changed = make(chan struct{})
	}
}
