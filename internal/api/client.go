package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/backup"
	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/jobs"
	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/platform"
	"github.com/accnet/woodev/internal/runtime"
	"github.com/accnet/woodev/internal/site"
)

// Client calls the WooDev daemon /api/v1 over its local Unix domain socket.
type Client struct {
	SocketPath string
	CLIVersion string
	HTTP       *http.Client
}

// NewClient constructs a Unix-socket API client.
func NewClient(socketPath, cliVersion string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socketPath)
		},
	}
	return &Client{
		SocketPath: socketPath,
		CLIVersion: cliVersion,
		HTTP: &http.Client{
			Transport: tr,
			Timeout:   15 * time.Second,
		},
	}
}

// Ping checks whether the daemon is reachable on the Unix socket.
func (c *Client) Ping(ctx context.Context) (*VersionResponse, error) {
	return c.Version(ctx)
}

// Version queries GET /api/v1/version and validates API version compatibility.
func (c *Client) Version(ctx context.Context) (*VersionResponse, error) {
	var out VersionResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/version", nil, &out); err != nil {
		return nil, err
	}
	if out.APIVersion != "" && out.APIVersion != APIVersion {
		return nil, core.PreconditionError(
			fmt.Sprintf("daemon API version %q is incompatible with CLI API version %q", out.APIVersion, APIVersion),
			"Restart the WooDev daemon or update the CLI binary.",
			nil,
		)
	}
	return &out, nil
}

// Status queries GET /api/v1/status.
func (c *Client) Status(ctx context.Context) (*StatusResponse, error) {
	var out StatusResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Doctor queries GET /api/v1/doctor.
func (c *Client) Doctor(ctx context.Context) (*platform.PreflightReport, error) {
	var out platform.PreflightReport
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/doctor", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListJobs queries GET /api/v1/jobs.
func (c *Client) ListJobs(ctx context.Context, limit int) ([]jobs.Job, error) {
	path := "/api/v1/jobs"
	if limit > 0 {
		path = fmt.Sprintf("/api/v1/jobs?limit=%d", limit)
	}
	var out JobsResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Jobs, nil
}

// GetJob queries GET /api/v1/jobs/{id}.
func (c *Client) GetJob(ctx context.Context, id jobs.JobID) (*jobs.Job, error) {
	var out jobs.Job
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/jobs/"+string(id), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CancelJob calls POST /api/v1/jobs/{id}/cancel.
func (c *Client) CancelJob(ctx context.Context, id jobs.JobID) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/jobs/"+string(id)+"/cancel", nil, nil)
}

// Init calls POST /api/v1/init and returns the queued job ID.
func (c *Client) Init(ctx context.Context, req InitRequest) (jobs.JobID, error) {
	var out JobAcceptedResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/init", req, &out); err != nil {
		return "", err
	}
	return out.JobID, nil
}

// StackAction calls POST /api/v1/stack/{start|stop|restart}.
func (c *Client) StackAction(ctx context.Context, action string) (jobs.JobID, error) {
	var out JobAcceptedResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/stack/"+action, nil, &out); err != nil {
		return "", err
	}
	return out.JobID, nil
}

// ServiceAction calls POST /api/v1/services/{name}/{start|stop|restart}.
func (c *Client) ServiceAction(ctx context.Context, service, action string) (jobs.JobID, error) {
	var out JobAcceptedResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/services/"+service+"/"+action, nil, &out); err != nil {
		return "", err
	}
	return out.JobID, nil
}

// WaitJob polls GET /api/v1/jobs/{id} until the job reaches a terminal state.
func (c *Client) WaitJob(ctx context.Context, id jobs.JobID, onProgress func(*jobs.Job)) (*jobs.Job, error) {
	var lastPct = -1
	var lastStatus jobs.Status
	for {
		j, err := c.GetJob(ctx, id)
		if err != nil {
			return nil, err
		}
		if onProgress != nil && (j.ProgressPct != lastPct || j.Status != lastStatus) {
			lastPct = j.ProgressPct
			lastStatus = j.Status
			onProgress(j)
		}
		if j.Status.IsTerminal() {
			if j.Status != jobs.StatusSucceeded {
				msg := j.ErrorMessage
				if msg == "" {
					msg = fmt.Sprintf("job %s ended with status %s", id, j.Status)
				}
				return j, core.ExternalError("job", msg, "Inspect job details via `woodev status` or panel Activity drawer.", nil)
			}
			return j, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// ListSites returns all managed sites via GET /api/v1/sites.
func (c *Client) ListSites(ctx context.Context) ([]site.Site, error) {
	var out SitesResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sites", nil, &out)
	return out.Sites, err
}

// GetSite returns a single site by slug via GET /api/v1/sites/{slug}.
func (c *Client) GetSite(ctx context.Context, slug string) (*site.Site, error) {
	var out site.Site
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sites/"+slug, nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// CreateSite submits a site.create job via POST /api/v1/sites.
func (c *Client) CreateSite(ctx context.Context, req site.CreateRequest) (CreateSiteResponse, error) {
	var out CreateSiteResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sites", req, &out)
	return out, err
}

// EnableSite submits a site.enable job via POST /api/v1/sites/{slug}/enable.
func (c *Client) EnableSite(ctx context.Context, slug string) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sites/"+slug+"/enable", nil, &out)
	return out.JobID, err
}

// DisableSite submits a site.disable job via POST /api/v1/sites/{slug}/disable.
func (c *Client) DisableSite(ctx context.Context, slug string) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sites/"+slug+"/disable", nil, &out)
	return out.JobID, err
}

// DeleteSite submits a site.delete job via DELETE /api/v1/sites/{slug}.
func (c *Client) DeleteSite(ctx context.Context, slug string, exportDB bool) (jobs.JobID, error) {
	var out JobAcceptedResponse
	path := "/api/v1/sites/" + slug
	if exportDB {
		path += "?export_db=true"
	}
	err := c.doJSON(ctx, http.MethodDelete, path, nil, &out)
	return out.JobID, err
}

// RevealSiteSecret fetches a single audit-logged secret for a site.
func (c *Client) RevealSiteSecret(ctx context.Context, slug string, kind site.SecretKind) (string, error) {
	var out RevealSecretResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sites/"+slug+"/secrets/reveal", RevealSecretRequest{Kind: kind}, &out)
	return out.Value, err
}

// GetSiteWPConfig reads a site's WP_DEBUG and WP_ENVIRONMENT_TYPE constants via GET /api/v1/sites/{slug}/wp-config.
func (c *Client) GetSiteWPConfig(ctx context.Context, slug string) (site.WPConfigState, error) {
	var out site.WPConfigState
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sites/"+slug+"/wp-config", nil, &out)
	return out, err
}

// SetSiteWPConfig updates WP_DEBUG / WP_ENVIRONMENT_TYPE via PATCH /api/v1/sites/{slug}/wp-config.
func (c *Client) SetSiteWPConfig(ctx context.Context, slug string, desired site.WPConfigState) (site.WPConfigState, error) {
	var out site.WPConfigState
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/sites/"+slug+"/wp-config", desired, &out)
	return out, err
}

// ListLogSources queries GET /api/v1/logs/sources (optionally filtered to a single site).
func (c *Client) ListLogSources(ctx context.Context, siteSlug string) ([]logs.Source, error) {
	path := "/api/v1/logs/sources"
	if strings.TrimSpace(siteSlug) != "" {
		path += "?site=" + url.QueryEscape(strings.TrimSpace(siteSlug))
	}
	var out LogSourcesResponse
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Sources, nil
}

// StreamLogs consumes NDJSON entries from GET /api/v1/logs/stream over the Unix socket until EOF or ctx cancellation.
func (c *Client) StreamLogs(ctx context.Context, sourceID string, filter logs.Filter, onEntry func(logs.LogEntry) error) error {
	q := url.Values{}
	q.Set("source", sourceID)
	if filter.Level != "" {
		q.Set("level", filter.Level)
	}
	if filter.Query != "" {
		q.Set("q", filter.Query)
	}
	if filter.Tail > 0 {
		q.Set("tail", strconv.Itoa(filter.Tail))
	}
	if filter.Follow {
		q.Set("follow", "true")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://woodev.unix/api/v1/logs/stream?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set(HeaderAPIVersion, APIVersion)
	if c.CLIVersion != "" {
		req.Header.Set(HeaderCLIVersion, c.CLIVersion)
	}

	// Streaming client without fixed request timeout; lifetime is bound strictly to ctx.
	streamHTTP := &http.Client{Transport: c.HTTP.Transport}
	resp, err := streamHTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return core.ExternalError("daemon", "cannot connect to WooDev daemon socket", "Ensure `woodev serve` is running.", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		var env ErrorEnvelope
		if json.Unmarshal(data, &env) == nil && env.Error.Message != "" {
			return &core.AppError{
				Kind:    core.ErrorKind(env.Error.Code),
				Message: env.Error.Message,
				Field:   env.Error.Field,
				Hint:    env.Error.Hint,
			}
		}
		return core.ExternalError("daemon", fmt.Sprintf("log stream failed with HTTP %d", resp.StatusCode), "", nil)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var entry logs.LogEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if onEntry != nil {
			if err := onEntry(entry); err != nil {
				return err
			}
		}
	}
	if err := sc.Err(); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

// ListRuntimes returns installed PHP runtimes and the supported SPK-08 catalog via GET /api/v1/runtimes.
func (c *Client) ListRuntimes(ctx context.Context) (RuntimesResponse, error) {
	var out RuntimesResponse
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/runtimes", nil, &out)
	return out, err
}

// RuntimeImpact returns impact analysis for mutating or removing a runtime.
func (c *Client) RuntimeImpact(ctx context.Context, runtimeID, action string) (runtime.Impact, error) {
	var out runtime.Impact
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/runtimes/"+url.PathEscape(runtimeID)+"/impact?action="+url.QueryEscape(action), nil, &out)
	return out, err
}

// InstallRuntime submits a `runtime.install` job via POST /api/v1/runtimes.
func (c *Client) InstallRuntime(ctx context.Context, phpVersion string) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/runtimes", InstallRuntimeRequest{PHPVersion: phpVersion}, &out)
	return out.JobID, err
}

// RemoveRuntime submits a `runtime.remove` job via DELETE /api/v1/runtimes/{id}.
func (c *Client) RemoveRuntime(ctx context.Context, runtimeID string) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodDelete, "/api/v1/runtimes/"+url.PathEscape(runtimeID), nil, &out)
	return out.JobID, err
}

// SetDefaultRuntime sets the default PHP runtime via POST /api/v1/runtimes/{id}/default.
func (c *Client) SetDefaultRuntime(ctx context.Context, runtimeID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/runtimes/"+url.PathEscape(runtimeID)+"/default", nil, nil)
}

// SwitchSiteRuntime submits a `site.switch_runtime` job via PATCH /api/v1/sites/{slug}/runtime.
func (c *Client) SwitchSiteRuntime(ctx context.Context, slug, runtimeID string) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/sites/"+url.PathEscape(slug)+"/runtime", SwitchSiteRuntimeRequest{RuntimeID: runtimeID}, &out)
	return out.JobID, err
}

// GetRuntimeSettings reads runtime-level PHP settings via GET /api/v1/runtimes/{id}/settings.
func (c *Client) GetRuntimeSettings(ctx context.Context, runtimeID string) (runtime.RuntimeSettings, error) {
	var out runtime.RuntimeSettings
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/runtimes/"+url.PathEscape(runtimeID)+"/settings", nil, &out)
	return out, err
}

// UpdateRuntimeSettings updates runtime-level PHP settings via PATCH /api/v1/runtimes/{id}/settings.
func (c *Client) UpdateRuntimeSettings(ctx context.Context, runtimeID string, settings runtime.RuntimeSettings) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/runtimes/"+url.PathEscape(runtimeID)+"/settings", settings, &out)
	return out.JobID, err
}

// GetSitePHPSettings reads site-level PHP pool settings via GET /api/v1/sites/{slug}/php-settings.
func (c *Client) GetSitePHPSettings(ctx context.Context, slug string) (runtime.PoolSettings, error) {
	var out runtime.PoolSettings
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/sites/"+url.PathEscape(slug)+"/php-settings", nil, &out)
	return out, err
}

// UpdateSitePHPSettings updates site-level PHP pool settings via PATCH /api/v1/sites/{slug}/php-settings.
func (c *Client) UpdateSitePHPSettings(ctx context.Context, slug string, settings runtime.PoolSettings) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/sites/"+url.PathEscape(slug)+"/php-settings", settings, &out)
	return out.JobID, err
}

// ListBackups queries GET /api/v1/backups (optionally filtered by siteSlug).
func (c *Client) ListBackups(ctx context.Context, siteSlug string) (BackupsResponse, error) {
	p := "/api/v1/backups"
	if siteSlug != "" {
		p += "?site=" + url.QueryEscape(siteSlug)
	}
	var out BackupsResponse
	err := c.doJSON(ctx, http.MethodGet, p, nil, &out)
	return out, err
}

// CreateBackup submits POST /api/v1/backups.
func (c *Client) CreateBackup(ctx context.Context, slug string, kind backup.Kind) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/backups", CreateBackupRequest{Slug: slug, Kind: kind}, &out)
	return out.JobID, err
}

// VerifyBackup calls POST /api/v1/backups/{id}/verify.
func (c *Client) VerifyBackup(ctx context.Context, id string) (*backup.VerifyResult, error) {
	var out backup.VerifyResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/backups/"+url.PathEscape(id)+"/verify", nil, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RestoreBackup calls POST /api/v1/backups/{id}/restore.
func (c *Client) RestoreBackup(ctx context.Context, req backup.RestoreRequest) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/backups/"+url.PathEscape(req.BackupID)+"/restore", req, &out)
	return out.JobID, err
}

// DeleteBackup calls DELETE /api/v1/backups/{id}.
func (c *Client) DeleteBackup(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/v1/backups/"+url.PathEscape(id), nil, nil)
}

// CloneSite submits POST /api/v1/sites/{slug}/clone.
func (c *Client) CloneSite(ctx context.Context, req site.CloneRequest) (CreateSiteResponse, error) {
	var out CreateSiteResponse
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/sites/"+url.PathEscape(req.SourceSlug)+"/clone", req, &out)
	return out, err
}

// EditSite submits PATCH /api/v1/sites/{slug}.
func (c *Client) EditSite(ctx context.Context, slug string, req site.EditRequest) (jobs.JobID, error) {
	var out JobAcceptedResponse
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/sites/"+url.PathEscape(slug), req, &out)
	return out.JobID, err
}

// CheckVersionCompat returns a warning string if CLI and daemon binary versions differ (non-fatal when API v1 matches).
func CheckVersionCompat(cliVersion, daemonVersion string) string {
	cv := strings.TrimSpace(cliVersion)
	dv := strings.TrimSpace(daemonVersion)
	if cv == "" || dv == "" || cv == dv {
		return ""
	}
	return fmt.Sprintf("CLI version (%s) differs from running daemon (%s); consider restarting `woodev serve`.", cv, dv)
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, dst any) error {
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rdr = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, rdr)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(HeaderAPIVersion, APIVersion)
	if c.CLIVersion != "" {
		req.Header.Set(HeaderCLIVersion, c.CLIVersion)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return core.ExternalError("daemon", fmt.Sprintf("cannot connect to WooDev daemon at %s", c.SocketPath), "Run `woodev serve` or let the CLI auto-start the daemon.", err)
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return err
	}

	if resp.StatusCode >= 400 {
		return decodeAPIError(resp.StatusCode, raw)
	}
	if dst != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("decode %s response: %w", path, err)
		}
	}
	return nil
}

func decodeAPIError(status int, raw []byte) error {
	var env ErrorEnvelope
	if err := json.Unmarshal(raw, &env); err == nil && env.Error.Message != "" {
		switch core.ErrorKind(env.Error.Code) {
		case core.KindValidation:
			return core.ValidationError(env.Error.Field, env.Error.Message, env.Error.Hint, nil)
		case core.KindNotFound:
			return core.NotFoundError(env.Error.Message, env.Error.Hint, nil)
		case core.KindConflict:
			return core.ConflictError(env.Error.Message, env.Error.Hint, nil)
		case core.KindPrecondition:
			return core.PreconditionError(env.Error.Message, env.Error.Hint, nil)
		case core.KindExternal:
			return core.ExternalError("daemon", env.Error.Message, env.Error.Hint, nil)
		default:
			return &core.AppError{Kind: core.KindInternal, Message: env.Error.Message, Hint: env.Error.Hint}
		}
	}
	return core.ExternalError("daemon", fmt.Sprintf("daemon returned HTTP %d: %s", status, strings.TrimSpace(string(raw))), "", nil)
}
