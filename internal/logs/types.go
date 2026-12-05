package logs

import "strings"

// SourceKind distinguishes host files from Docker Engine container streams.
type SourceKind string

const (
	SourceFile   SourceKind = "file"
	SourceDocker SourceKind = "docker"
)

// Source describes a registered log stream (per-site file, shared service container, or daemon log) (LOG-01).
type Source struct {
	ID          string     `json:"id"`
	Group       string     `json:"group"`  // site | service | daemon
	Target      string     `json:"target"` // site slug or service name
	Label       string     `json:"label"`
	Kind        SourceKind `json:"kind"`
	Path        string     `json:"path,omitempty"`
	ServiceName string     `json:"service_name,omitempty"`
	Exists      bool       `json:"exists"`
	SizeBytes   int64      `json:"size_bytes"`
}

// LogEntry is a single filtered log line emitted over SSE / API / CLI.
type LogEntry struct {
	Seq      uint64 `json:"seq"`
	SourceID string `json:"source_id"`
	Level    string `json:"level"` // error | warn | info
	Text     string `json:"text"`
}

// Filter configures server-side tailing, follow, level threshold, and text search.
type Filter struct {
	Level          string // all | info | warn | error
	Query          string
	Tail           int
	Follow         bool
	MaxLinesPerSec int
}

// Normalized fills safe defaults and clamps tail bounds.
func (f Filter) Normalized() Filter {
	f.Level = strings.ToLower(strings.TrimSpace(f.Level))
	if f.Level == "" {
		f.Level = "all"
	}
	f.Query = strings.TrimSpace(f.Query)
	if f.Tail <= 0 {
		f.Tail = 200
	}
	if f.Tail > 2000 {
		f.Tail = 2000
	}
	if f.MaxLinesPerSec <= 0 {
		f.MaxLinesPerSec = 500
	}
	return f
}

// DetectLevel classifies a raw log line into error, warn, or info for highlighting and server-side filtering.
func DetectLevel(line string) string {
	low := strings.ToLower(line)
	switch {
	case strings.Contains(low, "fatal error"),
		strings.Contains(low, "parse error"),
		strings.Contains(low, "uncaught "),
		strings.Contains(low, "[error]"),
		strings.Contains(low, "[crit]"),
		strings.Contains(low, "[emerg]"),
		strings.Contains(low, "[alert]"),
		strings.Contains(low, "level=error"),
		strings.Contains(low, " error "),
		strings.Contains(low, "php error"):
		return "error"
	case strings.Contains(low, "php warning"),
		strings.Contains(low, "php notice"),
		strings.Contains(low, "php deprecated"),
		strings.Contains(low, "[warn]"),
		strings.Contains(low, "[warning]"),
		strings.Contains(low, "level=warn"),
		strings.Contains(low, "warning:"):
		return "warn"
	default:
		return "info"
	}
}

// Matches returns true when entry satisfies f's level threshold and case-insensitive substring query.
func Matches(entry LogEntry, f Filter) bool {
	switch f.Level {
	case "error":
		if entry.Level != "error" {
			return false
		}
	case "warn":
		if entry.Level != "warn" && entry.Level != "error" {
			return false
		}
	}
	if f.Query != "" && !strings.Contains(strings.ToLower(entry.Text), strings.ToLower(f.Query)) {
		return false
	}
	return true
}
