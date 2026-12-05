package site

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/events"
	"github.com/accnet/woodev/internal/stack"
)

type cachedProbe struct {
	ok        bool
	checkedAt time.Time
}

// StatusAggregator evaluates each site's live StatusView by combining SQLite lifecycle,
// on-disk FPM pool existence, lightweight cached HTTP probing, and shared stack dependency health (SITE-10).
type StatusAggregator struct {
	Paths      core.Paths
	Repo       *Repository
	Bus        *events.Bus
	SnapshotFn func() stack.Snapshot
	HTTPPortFn func(ctx context.Context) int
	ProbeFn    func(ctx context.Context, httpPort int, domain string) bool
	ProbeTTL   time.Duration

	mu        sync.Mutex
	probes    map[string]cachedProbe
	lastState map[string]string
}

// NewStatusAggregator creates a StatusAggregator with sensible defaults (10s HTTP probe TTL).
func NewStatusAggregator(paths core.Paths, repo *Repository, bus *events.Bus, snapFn func() stack.Snapshot, portFn func(context.Context) int) *StatusAggregator {
	return &StatusAggregator{
		Paths:      paths,
		Repo:       repo,
		Bus:        bus,
		SnapshotFn: snapFn,
		HTTPPortFn: portFn,
		ProbeFn:    defaultLightHTTPProbe,
		ProbeTTL:   10 * time.Second,
		probes:     make(map[string]cachedProbe),
		lastState:  make(map[string]string),
	}
}

// EvaluateSite computes a site's StatusView without ever mutating its persisted Lifecycle.
func (a *StatusAggregator) EvaluateSite(ctx context.Context, s Site) StatusView {
	var snap stack.Snapshot
	if a.SnapshotFn != nil {
		snap = a.SnapshotFn()
	}

	poolPath := filepath.Join(a.Paths.PHPDir(), s.RuntimeID, "pools", s.Slug+".conf")
	_, poolErr := os.Stat(poolPath)
	poolPresent := poolErr == nil

	httpOK := true
	if s.Lifecycle == LifecycleReady && poolPresent && a.canProbeHTTP(s, snap) {
		httpOK = a.cachedHTTPProbe(ctx, s.Slug, s.Domain)
	}

	return ComputeStatusView(s, poolPresent, httpOK, snap)
}

// EnrichSites populates Site.Status for every site in the slice.
func (a *StatusAggregator) EnrichSites(ctx context.Context, sites []Site) []Site {
	for i := range sites {
		v := a.EvaluateSite(ctx, sites[i])
		sites[i].Status = &v
	}
	return sites
}

// InvalidateProbe clears the cached HTTP probe for slug (or all sites if slug == "").
func (a *StatusAggregator) InvalidateProbe(slug string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if slug == "" {
		clear(a.probes)
		return
	}
	delete(a.probes, slug)
}

// RefreshAndPublish re-evaluates all sites and emits SiteStatusChanged whenever any site's
// computed display state or dependency warning changes (e.g. when MariaDB stops or restarts).
func (a *StatusAggregator) RefreshAndPublish(ctx context.Context) {
	if a.Repo == nil {
		return
	}
	sites, err := a.Repo.List(ctx, ListFilter{})
	if err != nil {
		return
	}
	activeSlugs := make(map[string]bool, len(sites))
	for _, s := range sites {
		activeSlugs[s.Slug] = true
		v := a.EvaluateSite(ctx, s)
		sig := fmt.Sprintf("%s|%s|%s|%s", v.Lifecycle, v.SiteHealth, v.DisplayLabel, v.DependencyWarning)

		a.mu.Lock()
		prev, existed := a.lastState[s.Slug]
		a.lastState[s.Slug] = sig
		a.mu.Unlock()

		if existed && prev != sig && a.Bus != nil {
			a.Bus.Publish(events.Event{
				Topic:     events.TopicSites,
				Type:      events.EventSiteStatusChanged,
				Timestamp: time.Now().UTC(),
				Payload: map[string]any{
					"slug":               s.Slug,
					"lifecycle":          string(v.Lifecycle),
					"display_label":      v.DisplayLabel,
					"display_tone":       v.DisplayTone,
					"dependency_warning": v.DependencyWarning,
				},
			})
		}
	}
	a.mu.Lock()
	for slug := range a.lastState {
		if !activeSlugs[slug] {
			delete(a.lastState, slug)
			delete(a.probes, slug)
		}
	}
	a.mu.Unlock()
}

// Run periodically refreshes site health and reacts immediately to shared stack service status changes.
func (a *StatusAggregator) Run(ctx context.Context) {
	a.RefreshAndPublish(ctx)

	var evCh <-chan events.Event
	var unsub func()
	if a.Bus != nil {
		evCh, unsub = a.Bus.Subscribe(events.TopicServices)
		defer unsub()
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.RefreshAndPublish(ctx)
		case _, ok := <-evCh:
			if !ok {
				evCh = nil
				continue
			}
			a.InvalidateProbe("")
			a.RefreshAndPublish(ctx)
		}
	}
}

func (a *StatusAggregator) canProbeHTTP(s Site, snap stack.Snapshot) bool {
	if !snap.DockerReachable || len(snap.Services) == 0 {
		return false
	}
	for _, svc := range snap.Services {
		if (svc.Name == "nginx" || svc.Name == s.RuntimeID) && svc.Observed != "running" {
			return false
		}
		if s.Kind != KindBlank && svc.Name == "mariadb" && svc.Observed != "running" {
			return false
		}
	}
	return true
}

func (a *StatusAggregator) cachedHTTPProbe(ctx context.Context, slug, domain string) bool {
	ttl := a.ProbeTTL
	if ttl <= 0 {
		ttl = 10 * time.Second
	}
	a.mu.Lock()
	if ent, ok := a.probes[slug]; ok && time.Since(ent.checkedAt) < ttl {
		a.mu.Unlock()
		return ent.ok
	}
	a.mu.Unlock()

	port := 0
	if a.HTTPPortFn != nil {
		port = a.HTTPPortFn(ctx)
	}
	if port <= 0 || a.ProbeFn == nil {
		return true
	}
	ok := a.ProbeFn(ctx, port, domain)
	a.mu.Lock()
	a.probes[slug] = cachedProbe{ok: ok, checkedAt: time.Now()}
	a.mu.Unlock()
	return ok
}

func defaultLightHTTPProbe(ctx context.Context, httpPort int, domain string) bool {
	probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	client := &http.Client{
		Timeout: 1500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", httpPort), nil)
	if err != nil {
		return false
	}
	req.Host = fmt.Sprintf("%s:%d", domain, httpPort)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	_ = resp.Body.Close()
	if resp.StatusCode >= 500 {
		return false
	}
	return !strings.Contains(string(body), "WooDev: no site configured for this host")
}
