package platform

import (
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/accnet/woodev/internal/core"
)

var safeBinaryRe = regexp.MustCompile(`^[a-zA-Z0-9._/@+-]+$`)

// LaunchEnv captures host platform and binary lookup hooks for deterministic unit testing (SITE-09).
type LaunchEnv struct {
	IsWSL     bool
	WSLDistro string
	LookPath  func(file string) (string, error)
}

// DefaultLaunchEnv detects the live host environment (WSL2 vs native Linux) using /proc/version and WSL_DISTRO_NAME.
func DefaultLaunchEnv() LaunchEnv {
	isWSL := false
	if raw, err := os.ReadFile("/proc/version"); err == nil {
		isWSL, _ = ParseWSLFromProcVersion(string(raw))
	}
	distro := strings.TrimSpace(os.Getenv("WSL_DISTRO_NAME"))
	return LaunchEnv{
		IsWSL:     isWSL,
		WSLDistro: distro,
		LookPath:  exec.LookPath,
	}
}

// LaunchSpec represents a validated, shell-free host command ready for exec.Command(Binary, Args...).
type LaunchSpec struct {
	Binary      string
	Args        []string
	DisplayPath string
}

// WSLUNCPath converts a clean absolute Linux path into a Windows UNC path for WSL2 Explorer:
// e.g. ("AlmaLinux-9", "/home/user/WooDev/sites/shop") -> `\\wsl.localhost\AlmaLinux-9\home\user\WooDev\sites\shop`.
func WSLUNCPath(distro, linuxPath string) string {
	clean := filepath.Clean(linuxPath)
	rel := strings.TrimPrefix(clean, "/")
	winRel := strings.ReplaceAll(rel, "/", `\`)
	if strings.TrimSpace(distro) == "" {
		distro = "Linux"
	}
	return `\\wsl.localhost\` + distro + `\` + winRel
}

// BuildFolderCommand constructs a safe, shell-free command to open dirPath in the OS file manager (SITE-09).
func BuildFolderCommand(env LaunchEnv, dirPath string) (LaunchSpec, error) {
	cleanPath, err := validateAbsPath(dirPath)
	if err != nil {
		return LaunchSpec{}, err
	}
	look := env.LookPath
	if look == nil {
		look = exec.LookPath
	}

	displayPath := cleanPath
	if env.IsWSL {
		if env.WSLDistro != "" {
			displayPath = WSLUNCPath(env.WSLDistro, cleanPath)
		}
		if bin, err := look("explorer.exe"); err == nil {
			return LaunchSpec{Binary: bin, Args: []string{displayPath}, DisplayPath: displayPath}, nil
		}
		if bin, err := look("wslview"); err == nil {
			return LaunchSpec{Binary: bin, Args: []string{cleanPath}, DisplayPath: displayPath}, nil
		}
		return LaunchSpec{DisplayPath: displayPath}, core.PreconditionError(
			"file explorer launcher (explorer.exe / wslview) not found in PATH",
			"Copy the path and open it manually.",
			nil,
		)
	}

	if bin, err := look("xdg-open"); err == nil {
		return LaunchSpec{Binary: bin, Args: []string{cleanPath}, DisplayPath: displayPath}, nil
	}
	return LaunchSpec{DisplayPath: displayPath}, core.PreconditionError(
		"xdg-open is not installed on this system",
		"Copy the path or install xdg-utils.",
		nil,
	)
}

// BuildIDECommand constructs a safe, shell-free command to open dirPath in the configured IDE (default: "code") (SITE-09).
func BuildIDECommand(env LaunchEnv, dirPath, ideCmd string) (LaunchSpec, error) {
	cleanPath, err := validateAbsPath(dirPath)
	if err != nil {
		return LaunchSpec{}, err
	}
	displayPath := cleanPath
	if env.IsWSL && env.WSLDistro != "" {
		displayPath = WSLUNCPath(env.WSLDistro, cleanPath)
	}

	raw := strings.TrimSpace(ideCmd)
	if raw == "" {
		raw = "code"
	}
	// Reject any shell metacharacters or whitespace-separated injection.
	if !safeBinaryRe.MatchString(raw) {
		return LaunchSpec{DisplayPath: displayPath}, core.ValidationError(
			"ide_command",
			fmt.Sprintf("invalid IDE executable name %q", ideCmd),
			"Provide a single binary name or path such as \"code\", \"cursor\", or \"phpstorm\".",
			nil,
		)
	}
	look := env.LookPath
	if look == nil {
		look = exec.LookPath
	}
	bin, err := look(raw)
	if err != nil {
		return LaunchSpec{DisplayPath: displayPath}, core.PreconditionError(
			fmt.Sprintf("IDE binary %q not found in PATH", raw),
			"Install the editor CLI (e.g. VS Code Remote-WSL) or copy the site path instead.",
			err,
		)
	}
	return LaunchSpec{Binary: bin, Args: []string{cleanPath}, DisplayPath: displayPath}, nil
}

// BuildBrowserCommand constructs a safe, shell-free command to open an http(s) URL in the host browser (SITE-09).
func BuildBrowserCommand(env LaunchEnv, rawURL string) (LaunchSpec, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return LaunchSpec{}, core.ValidationError("url", fmt.Sprintf("invalid http(s) URL %q", rawURL), "", err)
	}
	cleanURL := u.String()
	look := env.LookPath
	if look == nil {
		look = exec.LookPath
	}

	if env.IsWSL {
		if bin, err := look("wslview"); err == nil {
			return LaunchSpec{Binary: bin, Args: []string{cleanURL}, DisplayPath: cleanURL}, nil
		}
		if bin, err := look("explorer.exe"); err == nil {
			return LaunchSpec{Binary: bin, Args: []string{cleanURL}, DisplayPath: cleanURL}, nil
		}
		return LaunchSpec{DisplayPath: cleanURL}, core.PreconditionError("browser launcher not found in WSL PATH", "Open "+cleanURL+" directly in your browser.", nil)
	}

	if bin, err := look("xdg-open"); err == nil {
		return LaunchSpec{Binary: bin, Args: []string{cleanURL}, DisplayPath: cleanURL}, nil
	}
	return LaunchSpec{DisplayPath: cleanURL}, core.PreconditionError("xdg-open not found", "Open "+cleanURL+" directly in your browser.", nil)
}

// StartDetached spawns LaunchSpec without blocking or using a shell.
func StartDetached(spec LaunchSpec) error {
	if strings.TrimSpace(spec.Binary) == "" {
		return core.PreconditionError("empty launcher binary", "", nil)
	}
	cmd := exec.Command(spec.Binary, spec.Args...)
	if err := cmd.Start(); err != nil {
		return core.ExternalError("launcher", fmt.Sprintf("failed to launch %s: %v", spec.Binary, err), "Copy the path and open it manually.", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func validateAbsPath(p string) (string, error) {
	if strings.TrimSpace(p) == "" || strings.ContainsAny(p, "\x00\r\n") {
		return "", core.ValidationError("path", "invalid path", "", nil)
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) {
		return "", core.ValidationError("path", fmt.Sprintf("path %q must be absolute", p), "", nil)
	}
	return clean, nil
}
