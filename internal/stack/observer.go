package stack

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/events"
)

// ServiceStatus captures desired vs observed container state for a shared stack service (STK-03).
type ServiceStatus struct {
	Name         string    `json:"name"`
	Role         string    `json:"role"`
	Image        string    `json:"image"`
	Ports        string    `json:"ports"`
	WebURL       string    `json:"web_url,omitempty"`
	Desired      string    `json:"desired"`  // running | stopped
	Observed     string    `json:"observed"` // running | stopped | missing | unknown
	Health       string    `json:"health"`   // healthy | starting | unhealthy | none | unknown
	Unexpected   bool      `json:"unexpected"`
	DisplayState string    `json:"display_state"`
	Since        time.Time `json:"since,omitempty"`
	ContainerID  string    `json:"container_id,omitempty"`
	LastError    string    `json:"last_error,omitempty"`
}

// Snapshot is an immutable point-in-time view of all managed stack services.
type Snapshot struct {
	DockerReachable bool            `json:"docker_reachable"`
	DockerError     string          `json:"docker_error,omitempty"`
	StackHealth     string          `json:"stack_health"` // healthy | degraded | stopped | docker_unavailable
	Services        []ServiceStatus `json:"services"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type serviceMeta struct {
	Role   string
	Image  string
	Ports  string
	WebURL string
}

// ReduceServiceStatus deterministically computes ServiceStatus from desired state, optional ContainerDetail, and Docker reachability error.
func ReduceServiceStatus(name, desired string, meta serviceMeta, det *docker.ContainerDetail, dockerErr error) ServiceStatus {
	if desired == "" {
		desired = "running"
	}
	st := ServiceStatus{
		Name:    name,
		Role:    meta.Role,
		Image:   meta.Image,
		Ports:   meta.Ports,
		WebURL:  meta.WebURL,
		Desired: desired,
	}

	if dockerErr != nil {
		st.Observed = "unknown"
		st.Health = "unknown"
		st.Unexpected = desired == "running"
		st.DisplayState = "docker unavailable"
		st.LastError = dockerErr.Error()
		return st
	}

	if det == nil {
		st.Observed = "missing"
		st.Health = "none"
		st.Unexpected = desired == "running"
		if st.Unexpected {
			st.DisplayState = "stopped (unexpected)"
		} else {
			st.DisplayState = "stopped"
		}
		return st
	}

	st.ContainerID = det.ID
	if det.Image != "" {
		st.Image = det.Image
	}
	if det.Started != "" {
		if t, err := time.Parse(time.RFC3339Nano, det.Started); err == nil {
			st.Since = t
		}
	}

	if det.Running {
		st.Observed = "running"
		st.Health = det.Health
		if st.Health == "" {
			st.Health = "none"
		}
		switch st.Health {
		case "unhealthy":
			st.Unexpected = true
			st.DisplayState = "unhealthy"
			st.LastError = fmt.Sprintf("container %s failed healthcheck", name)
		case "starting":
			st.DisplayState = "starting"
		default:
			st.DisplayState = "running"
		}
		return st
	}

	st.Observed = "stopped"
	st.Health = "none"
	st.Unexpected = desired == "running"
	if st.Unexpected {
		st.DisplayState = "stopped (unexpected)"
		st.LastError = fmt.Sprintf("container %s stopped unexpectedly (status: %s)", name, det.Status)
	} else {
		st.DisplayState = "stopped"
	}
	return st
}

// ReduceStackHealth summarizes overall shared stack health from individual service states.
func ReduceStackHealth(dockerReachable bool, services []ServiceStatus) string {
	if !dockerReachable {
		return "docker_unavailable"
	}
	if len(services) == 0 {
		return "stopped"
	}
	anyRunning := false
	allDesiredStopped := true
	degraded := false
	for _, s := range services {
		if s.Desired == "running" {
			allDesiredStopped = false
		}
		if s.Observed == "running" {
			anyRunning = true
		}
		if s.Unexpected || s.Health == "unhealthy" {
			degraded = true
		}
	}
	if degraded {
		return "degraded"
	}
	if allDesiredStopped && !anyRunning {
		return "stopped"
	}
	return "healthy"
}

// Watcher observes Docker events + periodic container inspection and publishes ServiceStatusChanged to events.Bus (STK-03).
type Watcher struct {
	project      string
	docker       docker.Engine
	bus          *events.Bus
	logger       *slog.Logger
	pollInterval time.Duration

	mu       sync.RWMutex
	desired  map[string]string
	meta     map[string]serviceMeta
	last     map[string]ServiceStatus
	snapshot Snapshot
}

// NewWatcher creates a stack state watcher for the given compose project.
func NewWatcher(project string, eng docker.Engine, bus *events.Bus, logger *slog.Logger) *Watcher {
	if strings.TrimSpace(project) == "" {
		project = DefaultProjectName
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Watcher{
		project:      project,
		docker:       eng,
		bus:          bus,
		logger:       logger,
		pollInterval: 5 * time.Second,
		desired:      make(map[string]string),
		meta:         make(map[string]serviceMeta),
		last:         make(map[string]ServiceStatus),
		snapshot: Snapshot{
			StackHealth: "stopped",
			Services:    []ServiceStatus{},
		},
	}
}

// SetPollInterval overrides the periodic inspection cadence (primarily for tests).
func (w *Watcher) SetPollInterval(d time.Duration) {
	if d > 0 {
		w.pollInterval = d
	}
}

// ConfigureFromSpec registers the expected services, roles, images, and ports from a stack.Spec.
func (w *Watcher) ConfigureFromSpec(raw Spec, defaultDesired string) {
	spec := raw.WithDefaults()
	if defaultDesired == "" {
		defaultDesired = "running"
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	bind := "127.0.0.1"
	if spec.LANAccess {
		bind = "0.0.0.0"
	}

	nextMeta := map[string]serviceMeta{
		"nginx":   {Role: "webserver", Image: spec.Images.Nginx, Ports: fmt.Sprintf("%s:%d, :%d", bind, spec.HTTPPort, spec.HTTPSPort)},
		"mariadb": {Role: "database", Image: spec.Images.MariaDB, Ports: optPortStr(spec.PublishMariaDBPort, "internal:3306")},
		"redis":   {Role: "cache", Image: spec.Images.Valkey, Ports: optPortStr(spec.PublishRedisPort, "internal:6379")},
		"mailpit": {Role: "mail", Image: spec.Images.Mailpit, Ports: fmt.Sprintf("127.0.0.1:%d", spec.MailpitPort), WebURL: MailpitURL(spec.MailpitPort)},
	}
	for _, rt := range spec.PHPRuntimes {
		nextMeta[rt.ID] = serviceMeta{Role: "php", Image: rt.Image, Ports: "unix-socket"}
	}
	if spec.AdminerEnabled {
		nextMeta["adminer"] = serviceMeta{Role: "tool", Image: spec.Images.Adminer, Ports: fmt.Sprintf("127.0.0.1:%d", spec.AdminerPort), WebURL: fmt.Sprintf("http://localhost:%d", spec.AdminerPort)}
	}

	w.meta = nextMeta
	for svc := range nextMeta {
		if _, ok := w.desired[svc]; !ok {
			w.desired[svc] = defaultDesired
		}
	}
	for svc := range w.desired {
		if _, ok := nextMeta[svc]; !ok {
			delete(w.desired, svc)
		}
	}
}

// SetAllDesired sets desired state ("running" or "stopped") for all registered services.
func (w *Watcher) SetAllDesired(state string) {
	w.mu.Lock()
	for svc := range w.meta {
		w.desired[svc] = state
	}
	for svc := range w.desired {
		w.desired[svc] = state
	}
	w.mu.Unlock()
}

// SetServiceDesired sets desired state ("running" or "stopped") for one service.
func (w *Watcher) SetServiceDesired(service, state string) {
	w.mu.Lock()
	w.desired[service] = state
	w.mu.Unlock()
}

// Snapshot returns a thread-safe copy of the latest observed stack state.
func (w *Watcher) Snapshot() Snapshot {
	w.mu.RLock()
	defer w.mu.RUnlock()
	cp := w.snapshot
	cp.Services = append([]ServiceStatus(nil), w.snapshot.Services...)
	return cp
}

// Run starts the Docker event stream (with auto-reconnect on Docker down/up) and periodic polling until ctx is cancelled.
func (w *Watcher) Run(ctx context.Context) {
	w.Refresh(ctx)

	ticker := time.NewTicker(w.pollInterval)
	defer ticker.Stop()

	backoff := 300 * time.Millisecond
	const maxBackoff = 5 * time.Second

	for {
		if ctx.Err() != nil {
			return
		}
		evCtx, evCancel := context.WithCancel(ctx)
		evCh, errCh := w.docker.StreamEvents(evCtx, w.project)

		streamBroken := false
		for !streamBroken {
			select {
			case <-ctx.Done():
				evCancel()
				return
			case <-ticker.C:
				w.Refresh(ctx)
			case ev, ok := <-evCh:
				if !ok {
					streamBroken = true
					break
				}
				backoff = 300 * time.Millisecond
				w.logger.Debug("docker event received",
					slog.String("action", ev.Action),
					slog.String("service", ev.Service),
					slog.String("project", ev.Project),
				)
				w.Refresh(ctx)
			case err, ok := <-errCh:
				if ok && err != nil && ctx.Err() == nil {
					w.logger.Warn("docker event stream interrupted; will reconnect", slog.Any("err", err))
				}
				streamBroken = true
			}
		}
		evCancel()

		if ctx.Err() != nil {
			return
		}
		w.Refresh(ctx)

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}
	}
}

// Refresh inspects current managed containers for the project, updates Snapshot, and publishes deltas to events.Bus.
func (w *Watcher) Refresh(ctx context.Context) Snapshot {
	checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var dockerErr error
	byService := make(map[string]*docker.ContainerDetail)

	if w.docker == nil {
		dockerErr = fmt.Errorf("docker client not configured")
	} else {
		list, err := w.docker.ListContainers(checkCtx, w.project)
		if err != nil {
			dockerErr = err
		} else {
			for _, c := range list {
				svc := c.Labels[docker.ServiceLabelKey]
				if svc == "" {
					continue
				}
				det, iErr := w.docker.InspectContainer(checkCtx, c.ID)
				if iErr != nil {
					det = docker.ContainerDetail{
						ID:      c.ID,
						Image:   c.Image,
						Running: c.State == "running",
						Status:  c.State,
						Labels:  c.Labels,
					}
				}
				cp := det
				byService[svc] = &cp
			}
		}
	}

	w.mu.Lock()
	namesSet := make(map[string]bool)
	for svc := range w.meta {
		namesSet[svc] = true
	}
	for svc := range w.desired {
		namesSet[svc] = true
	}
	for svc := range byService {
		namesSet[svc] = true
	}
	names := make([]string, 0, len(namesSet))
	for svc := range namesSet {
		names = append(names, svc)
	}
	sort.Strings(names)

	statuses := make([]ServiceStatus, 0, len(names))
	var changed []ServiceStatus

	for _, svc := range names {
		desired := w.desired[svc]
		if desired == "" {
			desired = "running"
		}
		st := ReduceServiceStatus(svc, desired, w.meta[svc], byService[svc], dockerErr)
		statuses = append(statuses, st)

		prev, existed := w.last[svc]
		if !existed ||
			prev.Desired != st.Desired ||
			prev.Observed != st.Observed ||
			prev.Health != st.Health ||
			prev.Unexpected != st.Unexpected ||
			prev.LastError != st.LastError {
			changed = append(changed, st)
		}
		w.last[svc] = st
	}

	snap := Snapshot{
		DockerReachable: dockerErr == nil,
		StackHealth:     ReduceStackHealth(dockerErr == nil, statuses),
		Services:        statuses,
		UpdatedAt:       time.Now().UTC(),
	}
	if dockerErr != nil {
		snap.DockerError = dockerErr.Error()
	}
	w.snapshot = snap
	w.mu.Unlock()

	if w.bus != nil {
		for _, st := range changed {
			w.bus.PublishServiceStatus(events.ServiceStatusChangedPayload{
				Service:  st.Name,
				Desired:  st.Desired,
				Observed: st.Observed,
				Health:   st.Health,
				Error:    st.LastError,
			})
		}
	}
	return snap
}

func optPortStr(port int, fallback string) string {
	if port > 0 {
		return fmt.Sprintf("127.0.0.1:%d", port)
	}
	return fallback
}
