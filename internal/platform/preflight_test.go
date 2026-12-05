package platform

import "testing"

func healthyInfo() Info {
	return Info{
		OS:              "linux",
		Arch:            "amd64",
		Distro:          "AlmaLinux",
		DistroVersion:   "9.8",
		IsWSL:           true,
		WSLVersion:      2,
		SELinuxMode:     "disabled",
		SystemdActive:   true,
		DockerReachable: true,
		DockerVersion:   "29.9.1",
		ComposeVersion:  "v5.6.0",
		WorkspaceFS: WorkspaceFSInfo{
			Path:       "/home/user/WooDev",
			FSType:     "ext4",
			FreeBytes:  100 * 1024 * 1024 * 1024,
			IsDrvFS:    false,
			ACLSupport: true,
		},
		ListeningPorts: []PortStatus{
			{Port: 80, Busy: false},
			{Port: 3306, Busy: false},
			{Port: 8080, Busy: false},
			{Port: 8443, Busy: false},
			{Port: 8025, Busy: false},
			{Port: 7070, Busy: false},
		},
	}
}

func findCheck(t *testing.T, rep PreflightReport, id string) Check {
	t.Helper()
	for _, c := range rep.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("check %q not found in report", id)
	return Check{}
}

func TestEvaluatePreflightAllChecks(t *testing.T) {
	t.Run("all healthy", func(t *testing.T) {
		rep := EvaluatePreflight(healthyInfo())
		if rep.HasBlockers || rep.HasWarnings {
			t.Fatalf("expected clean report, got blockers=%v warnings=%v checks=%+v", rep.HasBlockers, rep.HasWarnings, rep.Checks)
		}
	})

	t.Run("docker down is blocker", func(t *testing.T) {
		in := healthyInfo()
		in.DockerReachable = false
		in.DockerError = "permission denied"
		rep := EvaluatePreflight(in)
		c := findCheck(t, rep, "docker.daemon")
		if c.Severity != SeverityBlocker || !rep.HasBlockers {
			t.Errorf("expected blocker, got %+v", c)
		}
	})

	t.Run("old compose is blocker", func(t *testing.T) {
		in := healthyInfo()
		in.ComposeVersion = "v2.15.1"
		rep := EvaluatePreflight(in)
		if c := findCheck(t, rep, "compose.version"); c.Severity != SeverityBlocker {
			t.Errorf("expected blocker for old compose, got %+v", c)
		}
	})

	t.Run("drvfs /mnt/c is blocker", func(t *testing.T) {
		in := healthyInfo()
		in.WorkspaceFS.Path = "/mnt/c/WooDev"
		in.WorkspaceFS.IsDrvFS = true
		in.WorkspaceFS.FSType = "9p"
		rep := EvaluatePreflight(in)
		if c := findCheck(t, rep, "workspace.fs"); c.Severity != SeverityBlocker {
			t.Errorf("expected blocker for /mnt/c, got %+v", c)
		}
	})

	t.Run("no ACL is blocker", func(t *testing.T) {
		in := healthyInfo()
		in.WorkspaceFS.ACLSupport = false
		rep := EvaluatePreflight(in)
		if c := findCheck(t, rep, "workspace.acl"); c.Severity != SeverityBlocker {
			t.Errorf("expected blocker for missing ACL, got %+v", c)
		}
	})

	t.Run("low disk space blocker and warn", func(t *testing.T) {
		in := healthyInfo()
		in.WorkspaceFS.FreeBytes = 1 * 1024 * 1024 * 1024
		if c := findCheck(t, EvaluatePreflight(in), "disk.free"); c.Severity != SeverityBlocker {
			t.Errorf("expected blocker for 1 GiB free, got %+v", c)
		}
		in.WorkspaceFS.FreeBytes = 5 * 1024 * 1024 * 1024
		if c := findCheck(t, EvaluatePreflight(in), "disk.free"); c.Severity != SeverityWarn {
			t.Errorf("expected warn for 5 GiB free, got %+v", c)
		}
	})

	t.Run("port 80 busy and default 8080 busy are warnings", func(t *testing.T) {
		in := healthyInfo()
		in.ListeningPorts = []PortStatus{
			{Port: 80, Busy: true, Process: "nginx"},
			{Port: 8080, Busy: true, Process: "proxy"},
		}
		rep := EvaluatePreflight(in)
		if c := findCheck(t, rep, "ports.host_services"); c.Severity != SeverityWarn {
			t.Errorf("expected warn for port 80 busy, got %+v", c)
		}
		if c := findCheck(t, rep, "ports.woodev_defaults"); c.Severity != SeverityWarn {
			t.Errorf("expected warn for port 8080 busy, got %+v", c)
		}
		if rep.HasBlockers || !rep.HasWarnings {
			t.Errorf("ports busy should warn, not block: blockers=%v warnings=%v", rep.HasBlockers, rep.HasWarnings)
		}
	})

	t.Run("selinux enforcing and no systemd are warnings", func(t *testing.T) {
		in := healthyInfo()
		in.SELinuxMode = "enforcing"
		in.SystemdActive = false
		rep := EvaluatePreflight(in)
		if c := findCheck(t, rep, "selinux.mode"); c.Severity != SeverityWarn {
			t.Errorf("expected warn for SELinux enforcing, got %+v", c)
		}
		if c := findCheck(t, rep, "systemd.autostart"); c.Severity != SeverityWarn {
			t.Errorf("expected warn for inactive systemd, got %+v", c)
		}
	})
}
