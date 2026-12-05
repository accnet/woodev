package main

import (
	"slices"
	"testing"

	"github.com/accnet/woodev/internal/logs"
	"github.com/accnet/woodev/internal/site"
)

func TestBuildWPExecArgsNonRootAndDiscrete(t *testing.T) {
	// Root UID 0 MUST be rejected!
	if _, err := buildWPExecArgs("cid123", &site.Site{Slug: "demo", UID: 0}, false, []string{"--info"}); err == nil {
		t.Fatal("expected error for UID 0 (root)")
	}
	// Out-of-range UID MUST be rejected!
	if _, err := buildWPExecArgs("cid123", &site.Site{Slug: "demo", UID: 1000}, false, []string{"--info"}); err == nil {
		t.Fatal("expected error for UID 1000 (< 20001)")
	}

	// Valid non-root site UID without TTY
	args, err := buildWPExecArgs("cid123", &site.Site{Slug: "demo", UID: 20007}, false, []string{"option", "get", "home"})
	if err != nil {
		t.Fatalf("buildWPExecArgs: %v", err)
	}
	want := []string{
		"exec", "-i",
		"--user", "20007:20007",
		"--workdir", "/srv/sites/demo/public",
		"-e", "HOME=/srv/sites/demo/tmp",
		"-e", "WP_CLI_CACHE_DIR=/srv/sites/demo/tmp/.wp-cli/cache",
		"cid123",
		"wp", "option", "get", "home",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("args=%v\nwant=%v", args, want)
	}

	// With TTY adds -t
	argsTTY, err := buildWPExecArgs("cid123", &site.Site{Slug: "demo", UID: 20007}, true, []string{"shell"})
	if err != nil {
		t.Fatalf("buildWPExecArgs TTY: %v", err)
	}
	if !slices.Contains(argsTTY, "-t") {
		t.Fatalf("expected -t in TTY args, got %v", argsTTY)
	}
}

func TestBuildComposerExecArgsNonRootAndDiscrete(t *testing.T) {
	if _, err := buildComposerExecArgs("cid123", &site.Site{Slug: "demo", UID: 0}, false, []string{"--version"}); err == nil {
		t.Fatal("expected error for UID 0 (root)")
	}
	args, err := buildComposerExecArgs("cid123", &site.Site{Slug: "demo", UID: 20007}, false, []string{"--version"})
	if err != nil {
		t.Fatalf("buildComposerExecArgs: %v", err)
	}
	want := []string{
		"exec", "-i",
		"--user", "20007:20007",
		"--workdir", "/srv/sites/demo/public",
		"-e", "HOME=/srv/sites/demo/tmp",
		"-e", "COMPOSER_HOME=/srv/sites/demo/tmp/.composer",
		"cid123",
		"composer", "--version",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("args=%v\nwant=%v", args, want)
	}
}

func TestResolveLogSourceID(t *testing.T) {
	sources := []logs.Source{
		{ID: "daemon:woodev", Group: "daemon", Kind: logs.SourceFile, Target: "woodev"},
		{ID: "service:nginx", Group: "service", Kind: logs.SourceDocker, Target: "nginx"},
		{ID: "service:php-8.3", Group: "service", Kind: logs.SourceDocker, Target: "php-8.3"},
		{ID: "site:alpha:php-error", Group: "site", Kind: logs.SourceFile, Target: "alpha"},
		{ID: "site:alpha:nginx-error", Group: "site", Kind: logs.SourceFile, Target: "alpha"},
	}

	cases := []struct {
		target string
		src    string
		want   string
	}{
		{"site:alpha:nginx-error", "php-error", "site:alpha:nginx-error"},
		{"nginx", "php-error", "service:nginx"},
		{"php-8.3", "php-error", "service:php-8.3"},
		{"daemon", "php-error", "daemon:woodev"},
		{"alpha", "php-error", "site:alpha:php-error"},
		{"alpha", "nginx-error", "site:alpha:nginx-error"},
	}
	for _, tc := range cases {
		got, err := resolveLogSourceID(tc.target, tc.src, sources)
		if err != nil {
			t.Fatalf("resolveLogSourceID(%q, %q) err: %v", tc.target, tc.src, err)
		}
		if got != tc.want {
			t.Errorf("resolveLogSourceID(%q, %q) = %q, want %q", tc.target, tc.src, got, tc.want)
		}
	}

	if _, err := resolveLogSourceID("nonexistent", "php-error", sources); err == nil {
		t.Fatal("expected error for unknown log target")
	}
}
