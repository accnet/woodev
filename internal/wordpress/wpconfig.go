package wordpress

import (
	"context"
	"fmt"
	"strings"

	"github.com/accnet/woodev/internal/core"
	"github.com/accnet/woodev/internal/site"
)

var allowedWPEnvTypes = map[string]bool{
	"local":       true,
	"development": true,
	"staging":     true,
	"production":  true,
}

// ValidateWPEnvType validates WP_ENVIRONMENT_TYPE values supported by WordPress core.
func ValidateWPEnvType(v string) (string, error) {
	norm := strings.ToLower(strings.TrimSpace(v))
	if norm == "" {
		return "local", nil
	}
	if !allowedWPEnvTypes[norm] {
		return "", core.ValidationError(
			"wp_env_type",
			fmt.Sprintf("invalid WP_ENVIRONMENT_TYPE %q", v),
			"Allowed values: local, development, staging, production.",
			nil,
		)
	}
	return norm, nil
}

// GetWPConfig reads WP_DEBUG, WP_DEBUG_LOG, WP_DEBUG_DISPLAY, and WP_ENVIRONMENT_TYPE via WP-CLI `wp config get` (WP-02).
func (in *Installer) GetWPConfig(ctx context.Context, s site.Site) (site.WPConfigState, error) {
	if s.Kind == site.KindBlank {
		return site.WPConfigState{}, core.PreconditionError("wp-config management is only available for WordPress/WooCommerce sites", "", nil)
	}
	cid, err := in.findRunningPHP(ctx, s.RuntimeID)
	if err != nil {
		return site.WPConfigState{}, err
	}
	containerPub := "/srv/sites/" + s.Slug + "/public"

	readConst := func(name string) string {
		out, err := in.execWP(ctx, cid, s, "config", "get", name, "--type=constant", "--path="+containerPub)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}

	rawDebug := strings.ToLower(readConst("WP_DEBUG"))
	rawLog := strings.ToLower(readConst("WP_DEBUG_LOG"))
	rawDisplay := strings.ToLower(readConst("WP_DEBUG_DISPLAY"))
	envType := strings.ToLower(readConst("WP_ENVIRONMENT_TYPE"))
	if !allowedWPEnvTypes[envType] {
		envType = "local"
	}

	return site.WPConfigState{
		WPDebug:        rawDebug == "1" || rawDebug == "true",
		WPDebugLog:     rawLog != "" && rawLog != "0" && rawLog != "false",
		WPDebugDisplay: rawDisplay == "1" || rawDisplay == "true",
		WPEnvType:      envType,
	}, nil
}

// SetWPConfig updates WP_DEBUG, WP_DEBUG_LOG, WP_DEBUG_DISPLAY, and WP_ENVIRONMENT_TYPE strictly via `wp config set`
// (never regex-editing wp-config.php) under the site's non-root UID (WP-02).
func (in *Installer) SetWPConfig(ctx context.Context, s site.Site, desired site.WPConfigState) (site.WPConfigState, error) {
	if s.Kind == site.KindBlank {
		return site.WPConfigState{}, core.PreconditionError("wp-config management is only available for WordPress/WooCommerce sites", "", nil)
	}
	envType, err := ValidateWPEnvType(desired.WPEnvType)
	if err != nil {
		return site.WPConfigState{}, err
	}
	desired.WPEnvType = envType

	cid, err := in.findRunningPHP(ctx, s.RuntimeID)
	if err != nil {
		return site.WPConfigState{}, err
	}

	calls := buildWPConfigSetCalls(s.Slug, desired)
	for _, args := range calls {
		if _, err := in.execWP(ctx, cid, s, args...); err != nil {
			return site.WPConfigState{}, err
		}
	}
	return desired, nil
}

// buildWPConfigSetCalls constructs discrete WP-CLI argument lists (no shell interpolation, no regex file edits).
func buildWPConfigSetCalls(slug string, desired site.WPConfigState) [][]string {
	containerPub := "/srv/sites/" + slug + "/public"
	debugLogPath := "/srv/sites/" + slug + "/logs/debug.log"

	boolStr := func(v bool) string {
		if v {
			return "true"
		}
		return "false"
	}

	var logArgs []string
	if desired.WPDebugLog {
		logArgs = []string{"config", "set", "WP_DEBUG_LOG", debugLogPath, "--type=constant", "--path=" + containerPub}
	} else {
		logArgs = []string{"config", "set", "WP_DEBUG_LOG", "false", "--raw", "--type=constant", "--path=" + containerPub}
	}

	return [][]string{
		{"config", "set", "WP_DEBUG", boolStr(desired.WPDebug), "--raw", "--type=constant", "--path=" + containerPub},
		logArgs,
		{"config", "set", "WP_DEBUG_DISPLAY", boolStr(desired.WPDebugDisplay), "--raw", "--type=constant", "--path=" + containerPub},
		{"config", "set", "WP_ENVIRONMENT_TYPE", desired.WPEnvType, "--type=constant", "--path=" + containerPub},
	}
}

func (in *Installer) installWooCommerce(ctx context.Context, cid string, s site.Site, containerPub string, logf func(string, ...any)) error {
	// Idempotent check on crash resume.
	if _, err := in.execWP(ctx, cid, s, "plugin", "is-active", "woocommerce", "--path="+containerPub); err == nil {
		logf("WooCommerce plugin already active for %s; skipping.", s.Slug)
		return nil
	}

	logf("Installing and activating WooCommerce plugin (uid=%d)...", s.UID)
	if _, err := in.execWP(ctx, cid, s, "plugin", "install", "woocommerce", "--activate", "--path="+containerPub); err != nil {
		return err
	}

	// Skip WooCommerce setup onboarding wizard so local dev goes straight to WP Admin & Shop.
	_, _ = in.execWP(ctx, cid, s, "option", "update", "woocommerce_onboarding_profile", `{"skipped":true}`, "--format=json", "--path="+containerPub)
	_, _ = in.execWP(ctx, cid, s, "option", "update", "woocommerce_task_list_hidden", "yes", "--path="+containerPub)
	_, _ = in.execWP(ctx, cid, s, "option", "update", "woocommerce_extended_task_list_hidden", "yes", "--path="+containerPub)

	// Ensure default WooCommerce pages (Shop, Cart, Checkout, My Account) exist immediately.
	if _, err := in.execWP(ctx, cid, s, "eval", "if (class_exists('WC_Install')) { WC_Install::create_pages(); }", "--path="+containerPub); err != nil {
		logf("Note: WC_Install::create_pages() warning: %v", err)
	}
	_, _ = in.execWP(ctx, cid, s, "rewrite", "flush", "--path="+containerPub)
	logf("WooCommerce installed, activated, and default store pages created for %s", s.Slug)
	return nil
}
