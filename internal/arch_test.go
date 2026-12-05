package internal_test

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type goListPkg struct {
	ImportPath string   `json:"ImportPath"`
	Imports    []string `json:"Imports"`
}

func TestModuleBoundaries(t *testing.T) {
	cmd := exec.Command("go", "list", "-json", "./...")
	cmd.Dir = ".."
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list failed: %v", err)
	}

	const mod = "github.com/accnet/woodev/"
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg goListPkg
		if err := dec.Decode(&pkg); err == io.EOF {
			break
		} else if err != nil {
			t.Fatalf("decode go list: %v", err)
		}

		rel := strings.TrimPrefix(pkg.ImportPath, mod)
		for _, imp := range pkg.Imports {
			if !strings.HasPrefix(imp, mod) {
				continue
			}
			impRel := strings.TrimPrefix(imp, mod)

			isWeb := rel == "internal/web" || strings.HasPrefix(rel, "internal/web/")
			isAPI := rel == "internal/api" || strings.HasPrefix(rel, "internal/api/")

			// Rule 1: internal/web and internal/api must never import internal/docker or internal/store.
			if isWeb || isAPI {
				if impRel == "internal/docker" || strings.HasPrefix(impRel, "internal/docker/") {
					t.Errorf("boundary violation: %s imports %s", rel, impRel)
				}
				if impRel == "internal/store" || strings.HasPrefix(impRel, "internal/store/") {
					t.Errorf("boundary violation: %s imports %s", rel, impRel)
				}
			}

			// Rule 2: services & infra must never import internal/web.
			if rel != "internal/app" && !isWeb && !strings.HasPrefix(rel, "cmd/") {
				if impRel == "internal/web" || strings.HasPrefix(impRel, "internal/web/") {
					t.Errorf("boundary violation: %s imports %s", rel, impRel)
				}
			}

			// Rule 3: leaf packages (core, fsutil, execx, events, store) have zero internal/ dependencies (except core).
			if rel == "internal/core" {
				if strings.HasPrefix(impRel, "internal/") {
					t.Errorf("leaf package %s must not import %s", rel, impRel)
				}
			}
			if rel == "internal/fsutil" || rel == "internal/execx" || rel == "internal/events" || rel == "internal/store" {
				if strings.HasPrefix(impRel, "internal/") && impRel != "internal/core" && !strings.HasPrefix(impRel, rel+"/") {
					t.Errorf("leaf package %s must not import %s", rel, impRel)
				}
			}
		}
	}
}

func TestNoDirectRemoveAllOutsideFSUtil(t *testing.T) {
	root := filepath.Join("..", "internal")
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") || strings.HasSuffix(p, "_templ.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if strings.HasPrefix(filepath.ToSlash(rel), "fsutil/") {
			return nil
		}
		data, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if bytes.Contains(data, []byte("os.RemoveAll(")) {
			t.Errorf("forbidden direct os.RemoveAll in %s: use fsutil.SafeRemoveAll instead", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal: %v", err)
	}
}
