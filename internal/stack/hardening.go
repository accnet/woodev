package stack

// DriftItem represents an observed vs desired config mismatch detected by HRD-01.
type DriftItem struct {
	Kind         string `json:"kind"`   // compose | nginx_vhost | php_pool
	Target       string `json:"target"` // e.g. compose.yaml, my-shop.conf
	ExpectedHash string `json:"expected_hash"`
	ObservedHash string `json:"observed_hash"`
	Reason       string `json:"reason"`
}

// RecoveryAlert describes a crash-looping or unhealthy managed container with recent logs and guided action (HRD-02).
type RecoveryAlert struct {
	Service      string `json:"service"`
	ContainerID  string `json:"container_id"`
	State        string `json:"state"`
	Health       string `json:"health"`
	Guidance     string `json:"guidance"`
	RecentLogs   string `json:"recent_logs"`
}

// ServiceStats holds sparse-sampled CPU & Memory telemetry for a managed service (HRD-03).
type ServiceStats struct {
	CPUPercent float64 `json:"cpu_percent"`
	MemBytes   uint64  `json:"mem_bytes"`
	MemLimit   uint64  `json:"mem_limit"`
	Display    string  `json:"display"`
}
