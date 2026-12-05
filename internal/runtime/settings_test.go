package runtime

import (
	"strings"
	"testing"
)

func TestRuntimeAndPoolSettingsValidationAndRender(t *testing.T) {
	rt := DefaultRuntimeSettings()
	if err := rt.Validate(); err != nil {
		t.Fatalf("default runtime settings invalid: %v", err)
	}
	ini := string(RenderRuntimeINI(rt))
	for _, want := range []string{
		"opcache.enable = 1",
		"opcache.memory_consumption = 128",
		"opcache.revalidate_freq = 0",
		"opcache.validate_permission = 1",
		"opcache.validate_root = 1",
	} {
		if !strings.Contains(ini, want) {
			t.Errorf("RenderRuntimeINI missing %q:\n%s", want, ini)
		}
	}

	// Disallowed core extension toggle must fail.
	badRT := rt
	badRT.DisabledExtensions = []string{"mysqli"}
	if err := badRT.Validate(); err == nil {
		t.Fatal("expected error when attempting to disable core extension mysqli")
	}

	// Valid toggleable extension passes.
	okRT := rt
	okRT.OPcacheEnabled = false
	okRT.OPcacheMemoryMB = 256
	okRT.DisabledExtensions = []string{"soap", "imagick"}
	if err := okRT.Validate(); err != nil {
		t.Fatalf("valid runtime settings rejected: %v", err)
	}
	if !strings.Contains(string(RenderRuntimeINI(okRT)), "opcache.enable = 0") {
		t.Errorf("expected opcache.enable = 0")
	}

	// PoolSettings validation & dynamic + slowlog pool render.
	ps := DefaultPoolSettings()
	ps.MemoryLimit = "512m"
	ps.UploadMaxFilesize = "128M"
	ps.PostMaxSize = "64M" // auto-clamped up to 128M!
	ps.MaxExecutionTime = 240
	ps.PM = "dynamic"
	ps.MaxChildren = 10
	ps.SlowlogEnabled = true
	ps.SlowlogTimeout = "3s"
	if err := ps.Validate(); err != nil {
		t.Fatalf("valid PoolSettings rejected: %v", err)
	}
	if ps.PostMaxSize != "128M" {
		t.Fatalf("expected PostMaxSize clamped to 128M, got %s", ps.PostMaxSize)
	}

	rendered, err := RenderPool(PoolSpec{
		Slug:              "woo-tuned",
		RuntimeID:         "php-8.3",
		UID:               20005,
		PM:                ps.PM,
		MaxChildren:       ps.MaxChildren,
		MemoryLimit:       ps.MemoryLimit,
		UploadMaxFilesize: ps.UploadMaxFilesize,
		PostMaxSize:       ps.PostMaxSize,
		MaxExecutionTime:  ps.MaxExecutionTime,
		SlowlogEnabled:    ps.SlowlogEnabled,
		SlowlogTimeout:    ps.SlowlogTimeout,
	})
	if err != nil {
		t.Fatalf("RenderPool dynamic+slowlog: %v", err)
	}
	txt := string(rendered)
	for _, want := range []string{
		"pm = dynamic",
		"pm.max_children = 10",
		"pm.start_servers = 2",
		"pm.min_spare_servers = 2",
		"pm.max_spare_servers = 5",
		"slowlog = /srv/sites/woo-tuned/logs/php-slow.log",
		"request_slowlog_timeout = 3s",
		"php_value[memory_limit] = 512M",
		"php_value[upload_max_filesize] = 128M",
		"php_value[max_execution_time] = 240",
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("rendered dynamic pool missing %q:\n%s", want, txt)
		}
	}
}
