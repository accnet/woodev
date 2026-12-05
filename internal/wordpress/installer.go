package wordpress

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/dns"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/fsutil"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/site"
)

const defaultDownloadBaseURL = "https://wordpress.org"

var wpVersionRe = regexp.MustCompile(`^(latest|[0-9]+\.[0-9]+(\.[0-9]+)?)$`)

// Installer downloads/caches WordPress core archives and runs WP-CLI under the site's non-root UID (WP-01).
type Installer struct {
	Paths           core.Paths
	Project         string
	Docker          docker.Engine
	HTTPClient      *http.Client
	DownloadBaseURL string
	Logger          *slog.Logger

	mu       sync.Mutex
	verLocks map[string]*sync.Mutex
}

// NewInstaller creates a WordPress installer bound to workspace paths and compose project.
func NewInstaller(paths core.Paths, project string, eng docker.Engine, logger *slog.Logger) *Installer {
	if strings.TrimSpace(project) == "" {
		project = "woodev"
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Installer{
		Paths:           paths,
		Project:         project,
		Docker:          eng,
		HTTPClient:      &http.Client{Timeout: 3 * time.Minute},
		DownloadBaseURL: defaultDownloadBaseURL,
		Logger:          logger,
		verLocks:        make(map[string]*sync.Mutex),
	}
}

// ValidateWPVersion validates a requested WordPress version ("latest" or semver like "6.7.1").
func ValidateWPVersion(ver string) (string, error) {
	v := strings.TrimSpace(strings.ToLower(ver))
	if v == "" {
		return "latest", nil
	}
	if !wpVersionRe.MatchString(v) {
		return "", core.ValidationError("wp_version", fmt.Sprintf("invalid WordPress version %q", ver), "Use \"latest\" or a release version such as \"6.7.1\".", nil)
	}
	return v, nil
}

// BuildSiteURL builds the full WordPress WP_HOME / WP_SITEURL including non-standard HTTP/HTTPS ports.
func BuildSiteURL(domain string, httpsEnabled bool, httpPort, httpsPort int) string {
	if httpsEnabled {
		if httpsPort <= 0 || httpsPort == 443 {
			return "https://" + domain
		}
		return fmt.Sprintf("https://%s:%d", domain, httpsPort)
	}
	if httpPort <= 0 || httpPort == 80 {
		return "http://" + domain
	}
	return fmt.Sprintf("http://%s:%d", domain, httpPort)
}

func (in *Installer) lockVersion(ver string) func() {
	in.mu.Lock()
	l, ok := in.verLocks[ver]
	if !ok {
		l = &sync.Mutex{}
		in.verLocks[ver] = l
	}
	in.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// CoreArchivePath returns the canonical cached zip path under cache/wp/<version>/wordpress.zip.
func (in *Installer) CoreArchivePath(ver string) string {
	return filepath.Join(in.Paths.WPCacheDir(), ver, "wordpress.zip")
}

// EnsureCoreZip guarantees a valid WordPress core zip exists in cache/wp/<version>/wordpress.zip.
// If already cached and valid, works 100% offline without hitting the network (WP-01).
func (in *Installer) EnsureCoreZip(ctx context.Context, rawVersion string, logFn func(string)) (string, error) {
	ver, err := ValidateWPVersion(rawVersion)
	if err != nil {
		return "", err
	}
	unlock := in.lockVersion(ver)
	defer unlock()

	zipPath := in.CoreArchivePath(ver)
	if isValidZip(zipPath) {
		if logFn != nil {
			logFn(fmt.Sprintf("Using cached WordPress %s archive (%s)", ver, zipPath))
		}
		return zipPath, nil
	}

	base := strings.TrimRight(in.DownloadBaseURL, "/")
	if base == "" {
		base = defaultDownloadBaseURL
	}
	var dlURL string
	if ver == "latest" {
		dlURL = base + "/latest.zip"
	} else {
		dlURL = fmt.Sprintf("%s/wordpress-%s.zip", base, ver)
	}
	if logFn != nil {
		logFn(fmt.Sprintf("Downloading WordPress %s from %s ...", ver, dlURL))
	}

	if err := os.MkdirAll(filepath.Dir(zipPath), 0o750); err != nil {
		return "", core.ExternalError("fs", "cannot create WordPress cache directory", "Check workspace permissions.", err)
	}

	client := in.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Minute}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", core.ExternalError("wordpress", fmt.Sprintf("failed to download WordPress %s: %v", ver, err), "Verify internet access or pre-populate cache/wp/"+ver+"/wordpress.zip for offline use.", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", core.ExternalError("wordpress", fmt.Sprintf("WordPress download returned HTTP %d from %s", resp.StatusCode, dlURL), "Check WordPress version number and network connectivity.", nil)
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(zipPath), ".wp-*.zip.tmp")
	if err != nil {
		return "", core.ExternalError("fs", "cannot create temporary download file", "", err)
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := copyWithProgress(tmpFile, resp.Body, resp.ContentLength, func(written, total int64) {
		if logFn == nil {
			return
		}
		if total > 0 {
			pct := (written * 100) / total
			logFn(fmt.Sprintf("Downloading WordPress %s: %.1f / %.1f MiB (%d%%)", ver, float64(written)/(1024*1024), float64(total)/(1024*1024), pct))
		} else {
			logFn(fmt.Sprintf("Downloading WordPress %s: %.1f MiB downloaded", ver, float64(written)/(1024*1024)))
		}
	}); err != nil {
		_ = tmpFile.Close()
		return "", core.ExternalError("wordpress", fmt.Sprintf("interrupted while downloading WordPress %s", ver), "Retry when network connection is stable.", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", err
	}
	if !isValidZip(tmpPath) {
		return "", core.ExternalError("wordpress", fmt.Sprintf("downloaded WordPress %s archive is corrupted or not a valid zip", ver), "Retry the download.", nil)
	}
	if err := os.Chmod(tmpPath, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, zipPath); err != nil {
		return "", core.ExternalError("fs", "cannot finalize cached WordPress archive", "", err)
	}
	cleanupTmp = false
	if logFn != nil {
		logFn(fmt.Sprintf("Cached WordPress %s archive at %s", ver, zipPath))
	}
	return zipPath, nil
}

// ExtractCoreZip safely extracts a WordPress archive into destDir, stripping the leading "wordpress/" directory,
// preventing ZipSlip traversal, and applying ADR-004 group/ACL-friendly permissions (0775 dirs / 0664 files).
func ExtractCoreZip(zipPath, destDir string) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return core.ExternalError("wordpress", "cannot open WordPress core zip", "Clear cache/wp and retry.", err)
	}
	defer func() { _ = zr.Close() }()

	absDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(absDest, 0o775); err != nil {
		return err
	}

	for _, f := range zr.File {
		// Reject symlinks inside zip archives.
		if f.Mode()&os.ModeSymlink != 0 {
			return core.ValidationError("archive", fmt.Sprintf("symlink entry %q not permitted in WordPress archive", f.Name), "", nil)
		}
		name := filepath.ToSlash(f.Name)
		name = strings.TrimPrefix(name, "wordpress/")
		name = strings.TrimPrefix(name, "./")
		if name == "" || name == "." {
			continue
		}
		target, err := fsutil.SafeJoin(absDest, name)
		if err != nil {
			return core.ValidationError("archive", fmt.Sprintf("unsafe zip path %q blocked", f.Name), "", err)
		}

		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o775); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o775); err != nil {
			return err
		}
		if err := extractSingleFile(f, target); err != nil {
			return err
		}
	}
	return nil
}

func extractSingleFile(f *zip.File, target string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o664)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func isValidZip(path string) bool {
	r, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	hasFiles := len(r.File) > 0
	_ = r.Close()
	return hasFiles
}

// Install satisfies site.WordPressInstaller: ensures core zip, extracts into sites/<slug>/public,
// installs .localhost loopback mu-plugin, creates wp-config.php, and runs `wp core install` as site UID (WP-01).
func (in *Installer) Install(ctx context.Context, s site.Site, opts site.WPInstallOptions, sc *jobs.StepContext) error {
	logf := func(format string, args ...any) {
		if sc != nil {
			sc.Logf(format, args...)
		}
	}

	pubDir, err := fsutil.SafeJoin(in.Paths.SitesDir(), filepath.Join(s.Slug, "public"))
	if err != nil {
		return err
	}

	// 1. Download/reuse cached WordPress core zip and extract if wp-includes/version.php not already present (idempotent on resume).
	if _, err := os.Stat(filepath.Join(pubDir, "wp-includes", "version.php")); errors.Is(err, os.ErrNotExist) {
		zipPath, err := in.EnsureCoreZip(ctx, s.WPVersion, func(msg string) { logf("%s", msg) })
		if err != nil {
			return err
		}
		logf("Extracting WordPress core into %s ...", pubDir)
		if err := ExtractCoreZip(zipPath, pubDir); err != nil {
			return err
		}
	} else {
		logf("WordPress core files already present in %s; reusing.", pubDir)
	}

	// 2. Install managed loopback mu-plugin for *.localhost domains (ADR-009 / DNS-01).
	if strings.HasSuffix(strings.ToLower(s.Domain), ".localhost") {
		if _, err := dns.InstallLoopbackMUPlugin(pubDir, opts.HTTPPort, opts.HTTPSPort); err != nil {
			return err
		}
		logf("Installed managed woodev-loopback.php mu-plugin for %s", s.Domain)
	}

	// 3. Locate running PHP runtime container for this site.
	cid, err := in.findRunningPHP(ctx, s.RuntimeID)
	if err != nil {
		return err
	}

	siteURL := BuildSiteURL(s.Domain, s.HTTPSEnabled, opts.HTTPPort, opts.HTTPSPort)
	containerPub := "/srv/sites/" + s.Slug + "/public"
	containerDebugLog := "/srv/sites/" + s.Slug + "/logs/debug.log"

	// 4. Create wp-config.php via WP-CLI running strictly as site UID:UID (never root!).
	if _, err := os.Stat(filepath.Join(pubDir, "wp-config.php")); errors.Is(err, os.ErrNotExist) {
		debugLiteral := "false"
		if opts.WPDebug {
			debugLiteral = "true"
		}
		extraPHP := fmt.Sprintf(
			"define( 'FS_METHOD', 'direct' );\n"+
				"define( 'FS_CHMOD_DIR', 0775 );\n"+
				"define( 'FS_CHMOD_FILE', 0664 );\n"+
				"define( 'WP_ENVIRONMENT_TYPE', 'local' );\n"+
				"define( 'WP_HOME', '%s' );\n"+
				"define( 'WP_SITEURL', '%s' );\n"+
				"define( 'WP_DEBUG', %s );\n"+
				"define( 'WP_DEBUG_LOG', '%s' );\n"+
				"define( 'WP_DEBUG_DISPLAY', false );\n",
			escapeSingleQuote(siteURL),
			escapeSingleQuote(siteURL),
			debugLiteral,
			escapeSingleQuote(containerDebugLog),
		)

		logf("Generating wp-config.php via WP-CLI (uid=%d)...", s.UID)
		if _, err := in.execWP(ctx, cid, s,
			"config", "create",
			"--path="+containerPub,
			"--dbname="+s.DBName,
			"--dbuser="+s.DBUser,
			"--dbpass="+opts.DBPassword,
			"--dbhost=mariadb",
			"--dbcharset=utf8mb4",
			"--skip-check",
			"--force",
			"--extra-php="+extraPHP,
		); err != nil {
			return err
		}
	}

	// 5. Run `wp core install` if not already installed (idempotent on crash resume).
	installed, _ := in.isInstalled(ctx, cid, s, containerPub)
	if !installed {
		adminUser := strings.TrimSpace(opts.AdminUser)
		if adminUser == "" {
			adminUser = "admin"
		}
		adminEmail := strings.TrimSpace(opts.AdminEmail)
		if adminEmail == "" {
			adminEmail = "admin@" + s.Domain
		}
		logf("Running wp core install for %s (%s)...", s.Name, siteURL)
		if _, err := in.execWP(ctx, cid, s,
			"core", "install",
			"--path="+containerPub,
			"--url="+siteURL,
			"--title="+s.Name,
			"--admin_user="+adminUser,
			"--admin_password="+opts.AdminPass,
			"--admin_email="+adminEmail,
			"--skip-email",
		); err != nil {
			return err
		}
		// Enable pretty permalinks (required for WP REST API and WooCommerce).
		_, _ = in.execWP(ctx, cid, s, "rewrite", "structure", "/%postname%/", "--path="+containerPub)
	} else {
		logf("WordPress already installed for %s; skipping core install.", s.Slug)
	}

	// 6. Install & activate WooCommerce when kind == woo (WP-02).
	if s.Kind == site.KindWooCommerce {
		if err := in.installWooCommerce(ctx, cid, s, containerPub, logf); err != nil {
			return err
		}
	}

	// Restore ACL mask on WP-CLI's 0700 cache dir inside tmp/ so host user retains full ADR-004 access without sudo.
	_, _ = in.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: fmt.Sprintf("%d:%d", s.UID, s.UID),
		Cmd:  []string{"chmod", "-R", "g+rwX", "/srv/sites/" + s.Slug + "/tmp"},
	})

	logf("WordPress installation completed for %s (%s)", s.Slug, siteURL)
	return nil
}

func (in *Installer) isInstalled(ctx context.Context, cid string, s site.Site, containerPub string) (bool, error) {
	res, err := in.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: fmt.Sprintf("%d:%d", s.UID, s.UID),
		Env:  wpEnv(s.Slug),
		Cmd:  []string{"wp", "core", "is-installed", "--path=" + containerPub},
	})
	if err != nil {
		return false, err
	}
	return res.ExitCode == 0, nil
}

func (in *Installer) execWP(ctx context.Context, cid string, s site.Site, args ...string) (string, error) {
	cmd := append([]string{"wp"}, args...)
	res, err := in.Docker.Exec(ctx, cid, docker.ExecConfig{
		User: fmt.Sprintf("%d:%d", s.UID, s.UID),
		Env:  wpEnv(s.Slug),
		Cmd:  cmd,
	})
	if err != nil {
		return "", core.ExternalError("wordpress", fmt.Sprintf("WP-CLI %s exec failed: %v", strings.Join(args[:min(2, len(args))], " "), err), "Verify PHP runtime container is running.", err)
	}
	if res.ExitCode != 0 {
		detail := strings.TrimSpace(res.Stderr)
		if detail == "" {
			detail = strings.TrimSpace(res.Stdout)
		}
		return "", core.ExternalError("wordpress", fmt.Sprintf("WP-CLI exited %d: %s", res.ExitCode, detail), "Inspect site PHP and MariaDB logs.", nil)
	}
	return strings.TrimSpace(res.Stdout), nil
}

func (in *Installer) findRunningPHP(ctx context.Context, runtimeID string) (string, error) {
	if in.Docker == nil {
		return "", core.PreconditionError("docker engine unavailable", "", nil)
	}
	list, err := in.Docker.ListContainers(ctx, in.Project)
	if err != nil {
		return "", err
	}
	for _, c := range list {
		if c.Labels[docker.ServiceLabelKey] == runtimeID && c.State == "running" {
			return c.ID, nil
		}
	}
	return "", core.PreconditionError(
		fmt.Sprintf("running PHP runtime container %q not found in project %q", runtimeID, in.Project),
		"Start the shared stack first.",
		nil,
	)
}

func wpEnv(slug string) []string {
	tmp := "/srv/sites/" + slug + "/tmp"
	return []string{
		"HOME=" + tmp,
		"WP_CLI_CACHE_DIR=" + tmp + "/.wp-cli/cache",
	}
}

func escapeSingleQuote(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `'`, `\'`)
}

func copyWithProgress(dst io.Writer, src io.Reader, total int64, onProgress func(written, total int64)) error {
	buf := make([]byte, 32*1024)
	var written int64
	lastEmit := time.Now()
	lastPct := int64(-1)
	for {
		nr, rerr := src.Read(buf)
		if nr > 0 {
			nw, werr := dst.Write(buf[:nr])
			if nw > 0 {
				written += int64(nw)
			}
			if werr != nil {
				return werr
			}
			if nr != nw {
				return io.ErrShortWrite
			}
			if onProgress != nil {
				now := time.Now()
				shouldEmit := now.Sub(lastEmit) >= 500*time.Millisecond
				if total > 0 {
					pct := (written * 100) / total
					if pct >= lastPct+10 || pct == 100 {
						shouldEmit = true
						lastPct = pct
					}
				}
				if shouldEmit {
					lastEmit = now
					onProgress(written, total)
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return nil
			}
			return rerr
		}
	}
}
