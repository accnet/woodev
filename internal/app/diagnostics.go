package app

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/site"
)

var secretScrubPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(Bearer\s+)([A-Za-z0-9._\-+/=]+)`),
	regexp.MustCompile(`(?i)(woodev_session=)([^\s;]+)`),
	regexp.MustCompile(`(?i)(password|passwd|secret|token|api_key|apikey|cookie|authorization)\s*([=:])\s*([^\s"',;]+)`),
}

// ScrubSecrets removes any accidental passwords, tokens, or session values from diagnostic text (SET-02).
func ScrubSecrets(in string) string {
	out := in
	for _, re := range secretScrubPatterns {
		out = re.ReplaceAllStringFunc(out, func(m string) string {
			sub := re.FindStringSubmatch(m)
			if len(sub) >= 4 {
				return sub[1] + sub[2] + "[REDACTED]"
			}
			if len(sub) >= 3 {
				return sub[1] + "[REDACTED]"
			}
			return "[REDACTED]"
		})
	}
	return out
}

// BuildDiagnosticsBundle streams a redacted `.tar.gz` diagnostics bundle containing environment info,
// preflight checks, sanitized compose.yaml, settings, sites metadata, recent jobs, and scrubbed daemon logs (SET-02).
// NEVER includes site_secrets, state/secrets/*, state/ca/*.key, or SQLite raw DB!
func (d *Daemon) BuildDiagnosticsBundle(ctx context.Context, dst io.Writer) error {
	gz := gzip.NewWriter(dst)
	tw := tar.NewWriter(gz)
	now := time.Now().UTC()

	writeEntry := func(name string, data []byte) error {
		if err := tw.WriteHeader(&tar.Header{
			Name:    name,
			Mode:    0o644,
			Size:    int64(len(data)),
			ModTime: now,
		}); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}

	// 1. diagnostics.txt (version + environment + preflight)
	diagText := ScrubSecrets(d.DiagnosticsText(ctx))
	if err := writeEntry("woodev-diagnostics/diagnostics.txt", []byte(diagText+"\n")); err != nil {
		return err
	}

	// 2. preflight.json
	preflight := platform.RunPreflight(ctx, d.cfg.Paths.Root, d.docker, d.compose)
	if raw, err := json.MarshalIndent(preflight, "", "  "); err == nil {
		if err := writeEntry("woodev-diagnostics/preflight.json", append(raw, '\n')); err != nil {
			return err
		}
	}

	// 3. settings-redacted.json
	if cfg, err := d.settings.Load(ctx, d.cfg.Paths.Root); err == nil {
		if raw, err := json.MarshalIndent(cfg, "", "  "); err == nil {
			if err := writeEntry("woodev-diagnostics/settings-redacted.json", []byte(ScrubSecrets(string(raw))+"\n")); err != nil {
				return err
			}
		}
	}

	// 4. sites.json (metadata only — zero secrets!)
	if sites, err := d.siteRepo.List(ctx, site.ListFilter{}); err == nil {
		if raw, err := json.MarshalIndent(sites, "", "  "); err == nil {
			if err := writeEntry("woodev-diagnostics/sites.json", append(raw, '\n')); err != nil {
				return err
			}
		}
	}

	// 5. recent-jobs.json (last 50 jobs)
	if jobList, err := d.jobs.List(ctx, 50); err == nil {
		if raw, err := json.MarshalIndent(jobList, "", "  "); err == nil {
			if err := writeEntry("woodev-diagnostics/recent-jobs.json", []byte(ScrubSecrets(string(raw))+"\n")); err != nil {
				return err
			}
		}
	}

	// 6. compose-redacted.yaml
	composePath := filepath.Join(d.cfg.Paths.GeneratedDir(), "compose", "compose.yaml")
	if raw, err := os.ReadFile(composePath); err == nil {
		if err := writeEntry("woodev-diagnostics/compose-redacted.yaml", []byte(ScrubSecrets(string(raw)))); err != nil {
			return err
		}
	}

	// 7. daemon-tail.log (last 200 lines, scrubbed of secrets)
	if raw, err := os.ReadFile(d.cfg.Paths.LogFilePath()); err == nil {
		lines := strings.Split(string(raw), "\n")
		if len(lines) > 200 {
			lines = lines[len(lines)-200:]
		}
		scrubbed := ScrubSecrets(strings.Join(lines, "\n"))
		if err := writeEntry("woodev-diagnostics/daemon-tail.log", []byte(scrubbed)); err != nil {
			return err
		}
	}

	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}
