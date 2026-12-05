package webassets

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"sort"
)

// Assets holds all compiled CSS, vendored JS, and SVG sprite assets embedded into the binary.
//
//go:embed assets/*
var Assets embed.FS

// AssetsHash computes a deterministic SHA-256 digest over all embedded frontend assets.
func AssetsHash() string {
	var paths []string
	_ = fs.WalkDir(Assets, "assets", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		paths = append(paths, p)
		return nil
	})
	sort.Strings(paths)

	h := sha256.New()
	for _, p := range paths {
		data, err := Assets.ReadFile(p)
		if err != nil {
			continue
		}
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(data)
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}
