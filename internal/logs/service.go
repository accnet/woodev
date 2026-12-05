package logs

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
)

var (
	validSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	validSvcRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,40}$`)
)

// SiteLister provides active site slugs without creating a circular dependency on internal/site.
type SiteLister func(ctx context.Context) ([]string, error)

// Service exposes registered log sources, live filtered streaming, and safe downloads (LOG-01).
type Service struct {
	Paths   core.Paths
	Project string
	Docker  docker.Engine
	Sites   SiteLister
}

// NewService constructs a log registry & streaming service.
func NewService(paths core.Paths, project string, eng docker.Engine, sites SiteLister) *Service {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	return &Service{
		Paths:   paths,
		Project: project,
		Docker:  eng,
		Sites:   sites,
	}
}

type siteLogDef struct {
	key   string
	label string
	file  string
}

var siteLogDefs = []siteLogDef{
	{key: "nginx-error", label: "Nginx Error", file: "nginx-error.log"},
	{key: "nginx-access", label: "Nginx Access", file: "nginx-access.log"},
	{key: "php-error", label: "PHP-FPM Error", file: "php-error.log"},
	{key: "php-slow", label: "PHP-FPM Slowlog", file: "php-slow.log"},
	{key: "wp-debug", label: "WordPress Debug", file: "debug.log"},
}

// ListSources returns all available log sources (optionally filtered to one site slug when siteSlug != "").
func (s *Service) ListSources(ctx context.Context, siteSlug string) ([]Source, error) {
	var out []Source

	// 1. Per-site file logs
	var slugs []string
	if strings.TrimSpace(siteSlug) != "" {
		if !validSlugRe.MatchString(siteSlug) {
			return nil, core.ValidationError("site", fmt.Sprintf("invalid site slug %q", siteSlug), "", nil)
		}
		slugs = []string{siteSlug}
	} else if s.Sites != nil {
		if listed, err := s.Sites(ctx); err == nil {
			slugs = listed
		}
	}
	sort.Strings(slugs)

	for _, slug := range slugs {
		for _, def := range siteLogDefs {
			full, err := fsutil.SafeJoin(s.Paths.SitesDir(), filepath.Join(slug, "logs", def.file))
			if err != nil {
				continue
			}
			exists, size := statSize(full)
			out = append(out, Source{
				ID:        fmt.Sprintf("site:%s:%s", slug, def.key),
				Group:     "site",
				Target:    slug,
				Label:     fmt.Sprintf("%s · %s", slug, def.label),
				Kind:      SourceFile,
				Path:      full,
				Exists:    exists,
				SizeBytes: size,
			})
		}
	}

	if strings.TrimSpace(siteSlug) != "" {
		return out, nil
	}

	// 2. Shared Docker service container logs
	if s.Docker != nil {
		if list, err := s.Docker.ListContainers(ctx, s.Project); err == nil {
			seen := map[string]bool{}
			var svcs []string
			for _, c := range list {
				svc := c.Labels[docker.ServiceLabelKey]
				if svc != "" && !seen[svc] {
					seen[svc] = true
					svcs = append(svcs, svc)
				}
			}
			sort.Strings(svcs)
			for _, svc := range svcs {
				out = append(out, Source{
					ID:          "service:" + svc,
					Group:       "service",
					Target:      svc,
					Label:       "Service · " + svc,
					Kind:        SourceDocker,
					ServiceName: svc,
					Exists:      true,
				})
			}
		}
	}

	// 3. WooDev daemon log file
	daemonLog := s.Paths.LogFilePath()
	exists, size := statSize(daemonLog)
	out = append(out, Source{
		ID:        "daemon:woodev",
		Group:     "daemon",
		Target:    "woodev",
		Label:     "WooDev Daemon",
		Kind:      SourceFile,
		Path:      daemonLog,
		Exists:    exists,
		SizeBytes: size,
	})

	return out, nil
}

// ResolveSource strictly validates and maps a sourceID to its underlying file or Docker container service.
func (s *Service) ResolveSource(_ context.Context, sourceID string) (Source, error) {
	id := strings.TrimSpace(sourceID)
	if id == "daemon:woodev" {
		p := s.Paths.LogFilePath()
		exists, size := statSize(p)
		return Source{
			ID:        id,
			Group:     "daemon",
			Target:    "woodev",
			Label:     "WooDev Daemon",
			Kind:      SourceFile,
			Path:      p,
			Exists:    exists,
			SizeBytes: size,
		}, nil
	}

	if strings.HasPrefix(id, "service:") {
		svc := strings.TrimPrefix(id, "service:")
		if !validSvcRe.MatchString(svc) {
			return Source{}, core.ValidationError("source", fmt.Sprintf("invalid service log source %q", sourceID), "", nil)
		}
		return Source{
			ID:          id,
			Group:       "service",
			Target:      svc,
			Label:       "Service · " + svc,
			Kind:        SourceDocker,
			ServiceName: svc,
			Exists:      true,
		}, nil
	}

	if strings.HasPrefix(id, "site:") {
		parts := strings.Split(id, ":")
		if len(parts) != 3 || !validSlugRe.MatchString(parts[1]) {
			return Source{}, core.ValidationError("source", fmt.Sprintf("invalid site log source %q", sourceID), "", nil)
		}
		slug, key := parts[1], parts[2]
		for _, def := range siteLogDefs {
			if def.key == key {
				full, err := fsutil.SafeJoin(s.Paths.SitesDir(), filepath.Join(slug, "logs", def.file))
				if err != nil {
					return Source{}, err
				}
				exists, size := statSize(full)
				return Source{
					ID:        id,
					Group:     "site",
					Target:    slug,
					Label:     fmt.Sprintf("%s · %s", slug, def.label),
					Kind:      SourceFile,
					Path:      full,
					Exists:    exists,
					SizeBytes: size,
				}, nil
			}
		}
	}

	return Source{}, core.NotFoundError(fmt.Sprintf("unknown log source %q", sourceID), "Select a valid site or service log source.", nil)
}

// Stream tails/follows sourceID with server-side level and substring filtering until ctx is cancelled or EOF.
func (s *Service) Stream(ctx context.Context, sourceID string, rawFilter Filter, onEntry func(LogEntry) error) error {
	src, err := s.ResolveSource(ctx, sourceID)
	if err != nil {
		return err
	}
	f := rawFilter.Normalized()
	var seq uint64

	emitFiltered := func(line string) error {
		entry := LogEntry{
			Seq:      seq + 1,
			SourceID: src.ID,
			Level:    DetectLevel(line),
			Text:     line,
		}
		if !Matches(entry, f) {
			return nil
		}
		seq++
		entry.Seq = seq
		return onEntry(entry)
	}

	if src.Kind == SourceFile {
		return TailFile(ctx, src.Path, f.Tail, f.Follow, f.MaxLinesPerSec, emitFiltered)
	}

	// Docker container log stream
	cid, err := s.findContainerID(ctx, src.ServiceName)
	if err != nil {
		return err
	}
	rc, err := s.Docker.StreamLogs(ctx, cid, docker.LogOptions{
		Follow:     f.Follow,
		Tail:       strconv.Itoa(f.Tail),
		Timestamps: true,
	})
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	limiter := newRateLimiter(f.MaxLinesPerSec)
	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if ctx.Err() != nil {
			return nil
		}
		if err := limiter.Wait(ctx); err != nil {
			return nil
		}
		if err := emitFiltered(sc.Text()); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return sc.Err()
}

// Download writes the full file (or last 5000 lines of a Docker container log) to w and returns a safe download filename.
func (s *Service) Download(ctx context.Context, sourceID string, w io.Writer) (string, error) {
	src, err := s.ResolveSource(ctx, sourceID)
	if err != nil {
		return "", err
	}
	safeName := strings.NewReplacer(":", "-", "/", "-").Replace(src.ID) + ".log"

	if src.Kind == SourceFile {
		f, err := os.Open(src.Path)
		if err != nil {
			if os.IsNotExist(err) {
				return safeName, nil
			}
			return "", err
		}
		defer func() { _ = f.Close() }()
		_, err = io.Copy(w, f)
		return safeName, err
	}

	cid, err := s.findContainerID(ctx, src.ServiceName)
	if err != nil {
		return "", err
	}
	rc, err := s.Docker.StreamLogs(ctx, cid, docker.LogOptions{
		Follow:     false,
		Tail:       "5000",
		Timestamps: true,
	})
	if err != nil {
		return "", err
	}
	defer func() { _ = rc.Close() }()
	_, err = io.Copy(w, rc)
	return safeName, err
}

func (s *Service) findContainerID(ctx context.Context, svc string) (string, error) {
	if s.Docker == nil {
		return "", core.PreconditionError("Docker Engine unavailable", "", nil)
	}
	list, err := s.Docker.ListContainers(ctx, s.Project)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == svc {
			return c.ID, nil
		}
	}
	return "", core.NotFoundError(fmt.Sprintf("container for service %q not found in project %q", svc, s.Project), "Start the shared stack first.", nil)
}

func statSize(p string) (bool, int64) {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false, 0
	}
	return true, st.Size()
}
