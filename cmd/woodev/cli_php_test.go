package main

import (
	"slices"
	"testing"

	"github.com/accnet/woodev/internal/site"
)

func TestBuildPHPExecArgsNonRootAndDiscrete(t *testing.T) {
	if _, err := buildPHPExecArgs("cid1", &site.Site{Slug: "demo", UID: 0}, false, []string{"-v"}); err == nil {
		t.Fatal("expected error for root UID 0")
	}
	args, err := buildPHPExecArgs("cid1", &site.Site{Slug: "demo", UID: 20003}, false, []string{"-r", "echo PHP_VERSION;"})
	if err != nil {
		t.Fatalf("buildPHPExecArgs: %v", err)
	}
	want := []string{
		"exec", "-i",
		"--user", "20003:20003",
		"--workdir", "/srv/sites/demo/public",
		"-e", "HOME=/srv/sites/demo/tmp",
		"cid1",
		"php", "-r", "echo PHP_VERSION;",
	}
	if !slices.Equal(args, want) {
		t.Fatalf("args=%v\nwant=%v", args, want)
	}
}
