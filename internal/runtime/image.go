package runtime

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/docker"
	"github.com/accnet/woodev/internal/jobs"
)

//go:embed templates/*
var templatesFS embed.FS

var (
	phpVersionRe       = regexp.MustCompile(`^8\.[1-4]$`)
	dockerBuildStepRe  = regexp.MustCompile(`(?i)(?:^Step\s+(\d+)\/(\d+)\s*:|\[\s*(\d+)\/(\d+)\s*\])`)
)

// ParseDockerBuildProgress extracts an approximate 0..95% intra-step progress value from
// classic Docker Engine ("Step 3/12 : ...") or BuildKit ("#4 [3/12] ...") build output lines.
func ParseDockerBuildProgress(line string) (int, string, bool) {
	m := dockerBuildStepRe.FindStringSubmatch(strings.TrimSpace(line))
	if len(m) == 0 {
		return 0, "", false
	}
	curStr, totStr := m[1], m[2]
	if curStr == "" {
		curStr, totStr = m[3], m[4]
	}
	cur, err1 := strconv.Atoi(curStr)
	tot, err2 := strconv.Atoi(totStr)
	if err1 != nil || err2 != nil || tot <= 0 || cur < 0 {
		return 0, "", false
	}
	p := (cur * 95) / tot
	if p > 95 {
		p = 95
	}
	return p, fmt.Sprintf("Step %d/%d", cur, tot), true
}

// BuildArtifact holds the deterministic Docker build context tar, content hash, and tagged image reference.
type BuildArtifact struct {
	PHPVersion string
	Hash       string
	ImageTag   string
	TarBytes   []byte
}

// ValidatePHPVersion checks supported PHP minor versions (8.1..8.4).
func ValidatePHPVersion(ver string) error {
	if !phpVersionRe.MatchString(ver) {
		return core.ValidationError("php_version", fmt.Sprintf("unsupported PHP version %q", ver), "Supported versions: 8.1, 8.2, 8.3, 8.4.", nil)
	}
	return nil
}

// RenderBuildContext produces a deterministic tar build context and SHA-256 tagged image reference for phpVersion.
func RenderBuildContext(phpVersion string) (*BuildArtifact, error) {
	if err := ValidatePHPVersion(phpVersion); err != nil {
		return nil, err
	}

	tmplRaw, err := templatesFS.ReadFile("templates/Dockerfile.tmpl")
	if err != nil {
		return nil, err
	}
	tmpl, err := template.New("Dockerfile").Parse(string(tmplRaw))
	if err != nil {
		return nil, err
	}
	var dockerfile bytes.Buffer
	if err := tmpl.Execute(&dockerfile, struct{ PHPVersion string }{PHPVersion: phpVersion}); err != nil {
		return nil, err
	}

	msmtpRaw, err := templatesFS.ReadFile("templates/msmtprc")
	if err != nil {
		return nil, err
	}
	iniRaw, err := templatesFS.ReadFile("templates/woodev-base.ini")
	if err != nil {
		return nil, err
	}
	entryRaw, err := templatesFS.ReadFile("templates/entrypoint.sh")
	if err != nil {
		return nil, err
	}

	files := []struct {
		name string
		mode int64
		data []byte
	}{
		{"Dockerfile", 0o644, dockerfile.Bytes()},
		{"entrypoint.sh", 0o755, entryRaw},
		{"msmtprc", 0o644, msmtpRaw},
		{"woodev-base.ini", 0o644, iniRaw},
	}

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	hasher := sha256.New()
	epoch := time.Unix(0, 0).UTC()

	for _, f := range files {
		_, _ = hasher.Write([]byte(f.name + "\x00"))
		_, _ = hasher.Write(f.data)
		hdr := &tar.Header{
			Name:    f.name,
			Mode:    f.mode,
			Size:    int64(len(f.data)),
			ModTime: epoch,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}

	digest := hex.EncodeToString(hasher.Sum(nil))
	tag := fmt.Sprintf("woodev/php-%s:%s", phpVersion, digest[:12])
	return &BuildArtifact{
		PHPVersion: phpVersion,
		Hash:       digest,
		ImageTag:   tag,
		TarBytes:   tarBuf.Bytes(),
	}, nil
}

// EnsureImage checks if the hash-tagged PHP runtime image already exists locally (supporting offline execution);
// if missing, builds it via the Docker Engine API streaming progress lines to onProgress (RT-01).
func EnsureImage(ctx context.Context, eng docker.Engine, phpVersion string, onProgress func(line string)) (*BuildArtifact, bool, error) {
	art, err := RenderBuildContext(phpVersion)
	if err != nil {
		return nil, false, err
	}
	exists, err := eng.ImageExists(ctx, art.ImageTag)
	if err != nil {
		return nil, false, err
	}
	if exists {
		if onProgress != nil {
			onProgress(fmt.Sprintf("Image %s already present locally (hash unchanged); skipping build.", art.ImageTag))
		}
		return art, false, nil
	}

	labels := map[string]string{
		docker.ManagedLabelKey:   docker.ManagedLabelValue,
		docker.ComponentLabelKey: "php-runtime",
		"dev.woodev.php":         phpVersion,
		"dev.woodev.hash":        art.Hash,
	}
	if err := eng.BuildImage(ctx, bytes.NewReader(art.TarBytes), art.ImageTag, labels, func(line string) {
		if onProgress != nil {
			line = strings.TrimRight(line, "\r\n")
			if line != "" {
				onProgress(line)
			}
		}
	}); err != nil {
		return nil, false, err
	}
	return art, true, nil
}

// SubmitBuildJob submits a persisted `runtime.build` job that ensures the hash-tagged PHP image is built.
func SubmitBuildJob(ctx context.Context, eng docker.Engine, jobEng *jobs.Engine, phpVersion, actor string) (jobs.JobID, *BuildArtifact, error) {
	art, err := RenderBuildContext(phpVersion)
	if err != nil {
		return "", nil, err
	}
	if actor == "" {
		actor = "daemon"
	}
	rtID := "php-" + phpVersion
	id, err := jobEng.Submit(ctx, jobs.Spec{
		Type:       "runtime.build",
		TargetType: "runtime",
		TargetID:   rtID,
		Actor:      actor,
		Locks: []jobs.LockRequest{
			{Key: "stack", Mode: jobs.LockRead},
			{Key: "runtime:" + rtID, Mode: jobs.LockWrite},
		},
		Steps: []jobs.Step{
			{
				Name:      fmt.Sprintf("Ensure PHP %s runtime image (%s)", phpVersion, art.ImageTag),
				Weight:    100,
				Resumable: true,
				Timeout:   15 * time.Minute,
				Do: func(ctx context.Context, sc *jobs.StepContext) error {
					_, built, err := EnsureImage(ctx, eng, phpVersion, func(line string) {
						sc.Logf("%s", line)
						if p, label, ok := ParseDockerBuildProgress(line); ok {
							sc.SetProgress(p, label)
						}
					})
					if err != nil {
						return err
					}
					if built {
						sc.Logf("Built runtime image %s cleanly.", art.ImageTag)
					}
					return nil
				},
			},
		},
	})
	return id, art, err
}
