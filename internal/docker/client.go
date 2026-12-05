package docker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/accnet/woodev/internal/core"
)

const DefaultSocketPath = "/var/run/docker.sock"

// Client implements Engine against the local Docker Engine Unix socket.
type Client struct {
	socketPath string
	httpClient *http.Client
	streamHTTP *http.Client
}

// NewClient creates a Docker Engine client bound to socketPath (default /var/run/docker.sock).
func NewClient(socketPath string) *Client {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = DefaultSocketPath
	}
	dialer := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", socketPath)
	}
	return &Client{
		socketPath: socketPath,
		httpClient: &http.Client{
			Timeout:   30 * time.Second,
			Transport: &http.Transport{DialContext: dialer},
		},
		streamHTTP: &http.Client{
			Transport: &http.Transport{DialContext: dialer},
		},
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, bodyReader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return core.ExternalError("docker", "cannot reach Docker daemon", "Verify Docker Engine is running and your user belongs to the 'docker' group.", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode == http.StatusNotFound {
			return core.NotFoundError(fmt.Sprintf("docker resource not found: %s", strings.TrimSpace(string(raw))), "Verify container or network exists.", nil)
		}
		return core.ExternalError("docker", fmt.Sprintf("docker API %s %s returned HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw))), "Inspect Docker daemon status.", nil)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return core.ExternalError("docker", "failed to decode Docker API response", "Check Docker Engine version compatibility.", err)
		}
	} else {
		_, _ = io.Copy(io.Discard, resp.Body)
	}
	return nil
}

func (c *Client) Ping(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodGet, "/_ping", nil, nil)
}

func (c *Client) Version(ctx context.Context) (VersionInfo, error) {
	var v VersionInfo
	if err := c.doJSON(ctx, http.MethodGet, "/version", nil, &v); err != nil {
		return VersionInfo{}, err
	}
	return v, nil
}

func managedFilters(project string) string {
	labels := []string{ManagedLabelKey + "=" + ManagedLabelValue}
	if project != "" {
		labels = append(labels, ProjectLabelKey+"="+project)
	}
	b, _ := json.Marshal(map[string][]string{"label": labels})
	return string(b)
}

func (c *Client) ListContainers(ctx context.Context, project string) ([]ContainerSummary, error) {
	q := url.Values{}
	q.Set("all", "true")
	q.Set("filters", managedFilters(project))
	var out []ContainerSummary
	if err := c.doJSON(ctx, http.MethodGet, "/containers/json?"+q.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Client) InspectContainer(ctx context.Context, id string) (ContainerDetail, error) {
	var raw struct {
		ID    string `json:"Id"`
		Name  string `json:"Name"`
		State struct {
			Status    string `json:"Status"`
			Running   bool   `json:"Running"`
			Pid       int    `json:"Pid"`
			StartedAt string `json:"StartedAt"`
			Health    *struct {
				Status string `json:"Status"`
			} `json:"Health"`
		} `json:"State"`
		Config struct {
			Image  string            `json:"Image"`
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/json", nil, &raw); err != nil {
		return ContainerDetail{}, err
	}
	health := ""
	if raw.State.Health != nil {
		health = raw.State.Health.Status
	}
	return ContainerDetail{
		ID:      raw.ID,
		Name:    strings.TrimPrefix(raw.Name, "/"),
		Image:   raw.Config.Image,
		Running: raw.State.Running,
		Status:  raw.State.Status,
		Health:  health,
		PID:     raw.State.Pid,
		Started: raw.State.StartedAt,
		Labels:  raw.Config.Labels,
	}, nil
}

func (c *Client) KillContainer(ctx context.Context, id, signal string) error {
	q := url.Values{}
	if signal != "" {
		q.Set("signal", signal)
	}
	return c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(id)+"/kill?"+q.Encode(), nil, nil)
}

// StreamEvents streams Docker container events filtered strictly by managed label + project,
// automatically reconnecting with exponential backoff if the Docker daemon restarts.
func (c *Client) StreamEvents(ctx context.Context, project string) (<-chan ContainerEvent, <-chan error) {
	evCh := make(chan ContainerEvent, 64)
	errCh := make(chan error, 8)

	go func() {
		defer close(evCh)
		defer close(errCh)

		backoff := 500 * time.Millisecond
		for {
			if ctx.Err() != nil {
				return
			}
			err := c.streamEventsOnce(ctx, project, evCh)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				select {
				case errCh <- core.ExternalError("docker", "Docker event stream disconnected; reconnecting", "Check if Docker daemon restarted.", err):
				default:
				}
			}
			select {
			case <-time.After(backoff):
			case <-ctx.Done():
				return
			}
			if backoff < 10*time.Second {
				backoff *= 2
			}
		}
	}()

	return evCh, errCh
}

func (c *Client) streamEventsOnce(ctx context.Context, project string, evCh chan<- ContainerEvent) error {
	labels := []string{ManagedLabelKey + "=" + ManagedLabelValue}
	if project != "" {
		labels = append(labels, ProjectLabelKey+"="+project)
	}
	filterBytes, _ := json.Marshal(map[string][]string{
		"type":  {"container"},
		"label": labels,
	})
	q := url.Values{}
	q.Set("filters", string(filterBytes))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/events?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.streamHTTP.Do(req) //nolint:bodyclose // closed by logStreamCloser and streaming goroutine
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 300 {
		return fmt.Errorf("docker /events returned HTTP %d", resp.StatusCode)
	}

	dec := json.NewDecoder(resp.Body)
	for {
		var raw struct {
			Action string `json:"Action"`
			Time   int64  `json:"time"`
			Actor  struct {
				ID         string            `json:"ID"`
				Attributes map[string]string `json:"Attributes"`
			} `json:"Actor"`
		}
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		ev := ContainerEvent{
			Action:      raw.Action,
			ContainerID: raw.Actor.ID,
			Service:     raw.Actor.Attributes[ServiceLabelKey],
			Project:     raw.Actor.Attributes[ProjectLabelKey],
			Time:        time.Unix(raw.Time, 0).UTC(),
		}
		select {
		case evCh <- ev:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// StreamLogs streams container stdout+stderr demultiplexed into a plain UTF-8 line stream.
func (c *Client) StreamLogs(ctx context.Context, id string, opts LogOptions) (io.ReadCloser, error) {
	q := url.Values{}
	q.Set("stdout", "true")
	q.Set("stderr", "true")
	if opts.Follow {
		q.Set("follow", "true")
	}
	if opts.Tail != "" {
		q.Set("tail", opts.Tail)
	}
	if opts.Since != "" {
		q.Set("since", opts.Since)
	}
	if opts.Timestamps {
		q.Set("timestamps", "true")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/containers/"+url.PathEscape(id)+"/logs?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.streamHTTP.Do(req) //nolint:bodyclose // closed by logStreamCloser and streaming goroutine
	if err != nil {
		return nil, core.ExternalError("docker", "failed to stream container logs", "Verify Docker daemon is reachable.", err)
	}
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		_ = resp.Body.Close()
		return nil, core.ExternalError("docker", fmt.Sprintf("docker logs HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))), "Verify container exists.", nil)
	}

	pr, pw := io.Pipe()
	go func() {
		defer func() { _ = resp.Body.Close() }()
		if err := demuxDockerStream(resp.Body, pw, pw); err != nil && !errors.Is(err, io.EOF) {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.Close()
	}()
	return &logStreamCloser{ReadCloser: pr, upstream: resp.Body}, nil
}

type logStreamCloser struct {
	io.ReadCloser
	upstream io.Closer
}

func (l *logStreamCloser) Close() error {
	_ = l.upstream.Close()
	return l.ReadCloser.Close()
}

func (c *Client) ContainerStats(ctx context.Context, id string) (ContainerStats, error) {
	var raw struct {
		CPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
			OnlineCPUs     uint64 `json:"online_cpus"`
		} `json:"cpu_stats"`
		PreCPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemCPUUsage uint64 `json:"system_cpu_usage"`
		} `json:"precpu_stats"`
		MemoryStats struct {
			Usage uint64 `json:"usage"`
			Limit uint64 `json:"limit"`
		} `json:"memory_stats"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/containers/"+url.PathEscape(id)+"/stats?stream=false", nil, &raw); err != nil {
		return ContainerStats{}, err
	}
	cpuDelta := float64(raw.CPUStats.CPUUsage.TotalUsage - raw.PreCPUStats.CPUUsage.TotalUsage)
	sysDelta := float64(raw.CPUStats.SystemCPUUsage - raw.PreCPUStats.SystemCPUUsage)
	cpus := float64(raw.CPUStats.OnlineCPUs)
	if cpus <= 0 {
		cpus = 1
	}
	cpuPct := 0.0
	if sysDelta > 0 && cpuDelta > 0 {
		cpuPct = (cpuDelta / sysDelta) * cpus * 100.0
	}
	return ContainerStats{
		CPUPercent: cpuPct,
		MemUsage:   raw.MemoryStats.Usage,
		MemLimit:   raw.MemoryStats.Limit,
	}, nil
}

func (c *Client) createExec(ctx context.Context, containerID string, cfg ExecConfig) (string, error) {
	if len(cfg.Cmd) == 0 {
		return "", core.ValidationError("cmd", "exec command must not be empty", "Provide discrete command arguments.", nil)
	}
	payload := map[string]any{
		"AttachStdin":  cfg.Stdin != nil || cfg.TTY,
		"AttachStdout": true,
		"AttachStderr": true,
		"Tty":          cfg.TTY,
		"Cmd":          cfg.Cmd,
	}
	if cfg.User != "" {
		payload["User"] = cfg.User
	}
	if cfg.WorkingDir != "" {
		payload["WorkingDir"] = cfg.WorkingDir
	}
	if len(cfg.Env) > 0 {
		payload["Env"] = cfg.Env
	}

	var res struct {
		ID string `json:"Id"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/containers/"+url.PathEscape(containerID)+"/exec", payload, &res); err != nil {
		return "", err
	}
	return res.ID, nil
}

func (c *Client) hijackExecStart(ctx context.Context, execID string, tty bool) (net.Conn, *bufio.Reader, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.socketPath)
	if err != nil {
		return nil, nil, core.ExternalError("docker", "failed to dial Docker socket for exec", "Check Docker daemon status.", err)
	}
	body := fmt.Sprintf(`{"Detach":false,"Tty":%t}`, tty)
	rawReq := fmt.Sprintf(
		"POST /exec/%s/start HTTP/1.1\r\nHost: docker\r\nContent-Type: application/json\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Length: %d\r\n\r\n%s",
		url.PathEscape(execID), len(body), body,
	)
	if _, err := conn.Write([]byte(rawReq)); err != nil {
		_ = conn.Close()
		return nil, nil, core.ExternalError("docker", "failed to start exec stream", "Retry operation.", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		_ = conn.Close()
		return nil, nil, core.ExternalError("docker", "failed to read exec upgrade response", "Check Docker daemon.", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols && resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, nil, core.ExternalError("docker", fmt.Sprintf("docker exec start returned HTTP %d", resp.StatusCode), "Verify container is running.", nil)
	}
	return conn, br, nil
}

func (c *Client) Exec(ctx context.Context, containerID string, cfg ExecConfig) (ExecResult, error) {
	cfg.TTY = false
	execID, err := c.createExec(ctx, containerID, cfg)
	if err != nil {
		return ExecResult{}, err
	}
	conn, br, err := c.hijackExecStart(ctx, execID, false)
	if err != nil {
		return ExecResult{}, err
	}
	defer func() { _ = conn.Close() }()

	doneCancel := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-doneCancel:
		}
	}()
	defer close(doneCancel)

	if cfg.Stdin != nil {
		go func() {
			_, _ = io.Copy(conn, cfg.Stdin)
			if uc, ok := conn.(*net.UnixConn); ok {
				_ = uc.CloseWrite()
			}
		}()
	}

	var stdout, stderr bytes.Buffer
	if err := demuxDockerStream(br, &stdout, &stderr); err != nil && !errors.Is(err, io.EOF) && ctx.Err() == nil {
		return ExecResult{}, core.ExternalError("docker", "failed reading exec output", "Retry operation.", err)
	}
	if ctx.Err() != nil {
		return ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: -1}, core.ExternalError("docker", "exec cancelled or timed out", "Check command timeout.", ctx.Err())
	}

	state, err := c.ExecInspect(ctx, execID)
	if err != nil {
		return ExecResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: -1}, err
	}
	return ExecResult{
		Stdout:   stdout.String(),
		Stderr:   stderr.String(),
		ExitCode: state.ExitCode,
	}, nil
}

func (c *Client) ExecAttachTTY(ctx context.Context, containerID string, cfg ExecConfig) (*ExecSession, error) {
	cfg.TTY = true
	execID, err := c.createExec(ctx, containerID, cfg)
	if err != nil {
		return nil, err
	}
	conn, br, err := c.hijackExecStart(ctx, execID, true)
	if err != nil {
		return nil, err
	}
	return &ExecSession{ExecID: execID, Conn: conn, Reader: br}, nil
}

func (c *Client) ExecResize(ctx context.Context, execID string, height, width int) error {
	q := url.Values{}
	q.Set("h", strconv.Itoa(height))
	q.Set("w", strconv.Itoa(width))
	return c.doJSON(ctx, http.MethodPost, "/exec/"+url.PathEscape(execID)+"/resize?"+q.Encode(), nil, nil)
}

func (c *Client) ExecInspect(ctx context.Context, execID string) (ExecState, error) {
	var st ExecState
	if err := c.doJSON(ctx, http.MethodGet, "/exec/"+url.PathEscape(execID)+"/json", nil, &st); err != nil {
		return ExecState{}, err
	}
	return st, nil
}

func (c *Client) BuildImage(ctx context.Context, tarContext io.Reader, tag string, labels map[string]string, onProgress func(line string)) error {
	merged := map[string]string{ManagedLabelKey: ManagedLabelValue}
	for k, v := range labels {
		merged[k] = v
	}
	labelJSON, _ := json.Marshal(merged)
	q := url.Values{}
	q.Set("t", tag)
	q.Set("rm", "true")
	q.Set("labels", string(labelJSON))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://docker/build?"+q.Encode(), tarContext)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-tar")
	resp, err := c.streamHTTP.Do(req) //nolint:bodyclose // closed by logStreamCloser and streaming goroutine
	if err != nil {
		return core.ExternalError("docker", "failed to start image build", "Check Docker daemon status.", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return core.ExternalError("docker", fmt.Sprintf("docker /build HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))), "Check Dockerfile.", nil)
	}

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var ev struct {
			Stream string `json:"stream"`
			Status string `json:"status"`
			Error  string `json:"error"`
		}
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			continue
		}
		if ev.Error != "" {
			return core.ExternalError("docker", "image build failed: "+ev.Error, "Check network connectivity and Dockerfile.", nil)
		}
		if onProgress != nil {
			if ev.Stream != "" {
				onProgress(ev.Stream)
			} else if ev.Status != "" {
				onProgress(ev.Status + "\n")
			}
		}
	}
	if err := sc.Err(); err != nil {
		return core.ExternalError("docker", "build stream interrupted", "Retry image build.", err)
	}
	return nil
}

func (c *Client) ImageExists(ctx context.Context, ref string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/images/"+url.PathEscape(ref)+"/json", nil)
	if err != nil {
		return false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, core.ExternalError("docker", "failed to inspect image", "Check Docker daemon status.", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode >= 300 {
		return false, core.ExternalError("docker", fmt.Sprintf("docker image inspect returned HTTP %d", resp.StatusCode), "", nil)
	}
	return true, nil
}

func (c *Client) NetworkDisconnect(ctx context.Context, networkName, containerID string) error {
	return c.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(networkName)+"/disconnect", map[string]any{
		"Container": containerID,
		"Force":     false,
	}, nil)
}

func (c *Client) NetworkConnect(ctx context.Context, networkName, containerID string, aliases []string) error {
	return c.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(networkName)+"/connect", map[string]any{
		"Container": containerID,
		"EndpointConfig": map[string]any{
			"Aliases": aliases,
		},
	}, nil)
}

func (c *Client) ListVolumes(ctx context.Context, project string) ([]VolumeInfo, error) {
	q := url.Values{}
	q.Set("filters", managedFilters(project))
	var res struct {
		Volumes []VolumeInfo `json:"Volumes"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/volumes?"+q.Encode(), nil, &res); err != nil {
		return nil, err
	}
	return res.Volumes, nil
}

// demuxDockerStream splits Docker's 8-byte multiplexed header framing into stdout and stderr writers.
func demuxDockerStream(r io.Reader, stdout, stderr io.Writer) error {
	hdr := make([]byte, 8)
	for {
		_, err := io.ReadFull(r, hdr)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil
		}
		if err != nil {
			return err
		}
		streamType := hdr[0]
		size := int64(binary.BigEndian.Uint32(hdr[4:8]))
		if size == 0 {
			continue
		}
		dst := stdout
		if streamType == 2 && stderr != nil {
			dst = stderr
		}
		if _, err := io.CopyN(dst, r, size); err != nil {
			return err
		}
	}
}
