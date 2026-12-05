package platform

import (
	"errors"
	"os/exec"
	"reflect"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func fakeLookPath(bins map[string]string) func(string) (string, error) {
	return func(file string) (string, error) {
		if p, ok := bins[file]; ok {
			return p, nil
		}
		return "", exec.ErrNotFound
	}
}

func TestBuildFolderCommandPerPlatform(t *testing.T) {
	// 1. WSL2 with explorer.exe -> Windows UNC path
	wslEnv := LaunchEnv{
		IsWSL:     true,
		WSLDistro: "AlmaLinux-9",
		LookPath:  fakeLookPath(map[string]string{"explorer.exe": "/mnt/c/Windows/explorer.exe"}),
	}
	spec, err := BuildFolderCommand(wslEnv, "/home/accnet/WooDev/sites/my-shop")
	if err != nil {
		t.Fatalf("WSL folder command: %v", err)
	}
	wantUNC := `\\wsl.localhost\AlmaLinux-9\home\accnet\WooDev\sites\my-shop`
	if spec.Binary != "/mnt/c/Windows/explorer.exe" || !reflect.DeepEqual(spec.Args, []string{wantUNC}) || spec.DisplayPath != wantUNC {
		t.Fatalf("WSL spec = %+v, want UNC %q", spec, wantUNC)
	}

	// 2. Native Linux with xdg-open
	linuxEnv := LaunchEnv{
		IsWSL:    false,
		LookPath: fakeLookPath(map[string]string{"xdg-open": "/usr/bin/xdg-open"}),
	}
	specL, err := BuildFolderCommand(linuxEnv, "/home/dev/WooDev/sites/my-shop")
	if err != nil {
		t.Fatalf("Linux folder command: %v", err)
	}
	if specL.Binary != "/usr/bin/xdg-open" || !reflect.DeepEqual(specL.Args, []string{"/home/dev/WooDev/sites/my-shop"}) {
		t.Fatalf("Linux spec = %+v", specL)
	}

	// 3. Missing launcher tool -> returns ErrPrecondition + DisplayPath for copy fallback
	emptyEnv := LaunchEnv{IsWSL: false, LookPath: fakeLookPath(nil)}
	specMiss, err := BuildFolderCommand(emptyEnv, "/home/dev/WooDev/sites/my-shop")
	if !errors.Is(err, core.ErrPrecondition) || specMiss.DisplayPath != "/home/dev/WooDev/sites/my-shop" {
		t.Fatalf("missing launcher: spec=%+v err=%v", specMiss, err)
	}
}

func TestBuildIDECommandValidationAndFallback(t *testing.T) {
	env := LaunchEnv{
		IsWSL:     true,
		WSLDistro: "AlmaLinux-9",
		LookPath:  fakeLookPath(map[string]string{"code": "/usr/local/bin/code", "phpstorm": "/opt/phpstorm/bin/phpstorm"}),
	}

	// Default IDE ("code")
	s1, err := BuildIDECommand(env, "/home/accnet/WooDev/sites/shop/public", "")
	if err != nil || s1.Binary != "/usr/local/bin/code" || !reflect.DeepEqual(s1.Args, []string{"/home/accnet/WooDev/sites/shop/public"}) {
		t.Fatalf("default code spec = %+v err=%v", s1, err)
	}

	// Custom configured IDE
	s2, err := BuildIDECommand(env, "/home/accnet/WooDev/sites/shop/public", "phpstorm")
	if err != nil || s2.Binary != "/opt/phpstorm/bin/phpstorm" {
		t.Fatalf("custom ide spec = %+v err=%v", s2, err)
	}

	// Missing IDE binary -> ErrPrecondition + fallback DisplayPath
	sMiss, err := BuildIDECommand(env, "/home/accnet/WooDev/sites/shop/public", "subl")
	if !errors.Is(err, core.ErrPrecondition) || sMiss.DisplayPath == "" {
		t.Fatalf("missing ide: spec=%+v err=%v", sMiss, err)
	}

	// Shell injection blocked strictly!
	for _, evil := range []string{"code; rm -rf /", "code && whoami", "$(id)", "code | cat"} {
		if _, err := BuildIDECommand(env, "/home/accnet/WooDev/sites/shop", evil); !errors.Is(err, core.ErrValidation) {
			t.Errorf("expected ErrValidation for evil IDE %q, got %v", evil, err)
		}
	}
}

func TestBuildBrowserCommandPerPlatformAndValidation(t *testing.T) {
	wslEnv := LaunchEnv{IsWSL: true, LookPath: fakeLookPath(map[string]string{"explorer.exe": "/mnt/c/Windows/explorer.exe"})}
	s, err := BuildBrowserCommand(wslEnv, "http://shop.localhost:8080/wp-admin/")
	if err != nil || s.Binary != "/mnt/c/Windows/explorer.exe" || !reflect.DeepEqual(s.Args, []string{"http://shop.localhost:8080/wp-admin/"}) {
		t.Fatalf("WSL browser spec = %+v err=%v", s, err)
	}

	for _, bad := range []string{"javascript:alert(1)", "file:///etc/passwd", "not-a-url"} {
		if _, err := BuildBrowserCommand(wslEnv, bad); !errors.Is(err, core.ErrValidation) {
			t.Errorf("expected ErrValidation for bad URL %q, got %v", bad, err)
		}
	}
}
