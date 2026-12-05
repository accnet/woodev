package wordpress

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDisableAndRestoreAllPluginsRoundTrip(t *testing.T) {
	siteDir := t.TempDir()
	pluginFile := filepath.Join(siteDir, "public", "wp-content", "plugins", "my-plugin", "my-plugin.php")
	if err := os.MkdirAll(filepath.Dir(pluginFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pluginFile, []byte("<?php // plugin\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if ArePluginsDisabled(siteDir) {
		t.Fatal("expected plugins not disabled initially")
	}
	if err := DisableAllPlugins(siteDir); err != nil {
		t.Fatalf("DisableAllPlugins: %v", err)
	}
	if !ArePluginsDisabled(siteDir) {
		t.Fatal("expected plugins disabled after DisableAllPlugins")
	}
	// Original plugin must no longer be under wp-content/plugins.
	if _, err := os.Stat(pluginFile); !os.IsNotExist(err) {
		t.Fatalf("expected original plugin moved away, got err=%v", err)
	}
	// Double disable must fail cleanly.
	if err := DisableAllPlugins(siteDir); err == nil {
		t.Fatal("expected second DisableAllPlugins to fail")
	}

	// Restore must bring the plugin file back intact.
	if err := RestoreAllPlugins(siteDir); err != nil {
		t.Fatalf("RestoreAllPlugins: %v", err)
	}
	if ArePluginsDisabled(siteDir) {
		t.Fatal("expected plugins restored")
	}
	got, err := os.ReadFile(pluginFile)
	if err != nil || string(got) != "<?php // plugin\n" {
		t.Fatalf("restored plugin mismatch: err=%v content=%q", err, string(got))
	}
}

func TestRestoreAllPluginsRefusesOverwriteWhenNewPluginInstalled(t *testing.T) {
	siteDir := t.TempDir()
	pluginsDir := filepath.Join(siteDir, "public", "wp-content", "plugins")
	if err := os.MkdirAll(filepath.Join(pluginsDir, "orig"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := DisableAllPlugins(siteDir); err != nil {
		t.Fatal(err)
	}
	// Simulate user adding a plugin while in recovery mode.
	if err := os.MkdirAll(filepath.Join(pluginsDir, "newly-added"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := RestoreAllPlugins(siteDir); err == nil {
		t.Fatal("expected RestoreAllPlugins to refuse overwriting newly-added plugin")
	}
}

func TestSelectDefaultTheme(t *testing.T) {
	got, err := SelectDefaultTheme([]string{"storefront", "twentytwentyfour", "twentytwentyfive"}, "storefront")
	if err != nil {
		t.Fatal(err)
	}
	if got != "twentytwentyfive" {
		t.Fatalf("expected twentytwentyfive, got %q", got)
	}
	got2, err := SelectDefaultTheme([]string{"custom-a", "custom-b"}, "custom-a")
	if err != nil {
		t.Fatal(err)
	}
	if got2 != "custom-b" {
		t.Fatalf("expected fallback custom-b, got %q", got2)
	}
}

func TestGenerateRandomPassword(t *testing.T) {
	p1, err := GenerateRandomPassword(20)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := GenerateRandomPassword(20)
	if err != nil {
		t.Fatal(err)
	}
	if len(p1) != 20 || p1 == p2 {
		t.Fatalf("unexpected generated passwords: %q vs %q", p1, p2)
	}
}
