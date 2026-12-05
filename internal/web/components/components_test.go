package components

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestRenderAllComponents(t *testing.T) {
	ctx := context.Background()

	t.Run("ShowcasePage renders full AppShell and components", func(t *testing.T) {
		var buf bytes.Buffer
		if err := ShowcasePage("csrf-tok-123").Render(ctx, &buf); err != nil {
			t.Fatalf("Render ShowcasePage: %v", err)
		}
		html := buf.String()
		for _, want := range []string{
			`Skip to main content`,
			`aria-label="Main navigation"`,
			`id="bottom-drawer"`,
			`id="toast-region"`,
			`id="modal-root"`,
			`X-CSRF-Token`,
			`role="progressbar"`,
			`role="switch"`,
			`role="alert"`,
			`data-revealed="false"`,
			`/assets/app.css`,
			`/assets/htmx.min.js`,
			`/assets/lucide-sprite.svg#icon-`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("ShowcasePage missing %q", want)
			}
		}
	})

	t.Run("ConfirmDestructive locks submit button until slug matches", func(t *testing.T) {
		var buf bytes.Buffer
		err := ConfirmDestructive(ConfirmDestructiveProps{
			ID:           "del-shop",
			Title:        "Delete website",
			WillDelete:   []string{"~/WooDev/sites/my-shop", "DB wp_my_shop"},
			WillKeep:     []string{"External plugin repos", "Backups"},
			ConfirmToken: "my-shop",
			PostURL:      "/sites/my-shop/delete",
		}).Render(ctx, &buf)
		if err != nil {
			t.Fatal(err)
		}
		html := buf.String()
		for _, want := range []string{
			`role="dialog"`,
			`aria-modal="true"`,
			`data-confirm-expected="my-shop"`,
			`disabled`,
			`Will NOT be touched`,
		} {
			if !strings.Contains(html, want) {
				t.Errorf("ConfirmDestructive missing %q", want)
			}
		}
	})

	t.Run("ImpactAnalysisDialog lists affected sites", func(t *testing.T) {
		var buf bytes.Buffer
		err := ImpactAnalysisDialog(ImpactAnalysisProps{
			ID:      "imp-php",
			Title:   "Restart php-8.3?",
			Summary: "Interrupts PHP requests for ~2s.",
			AffectedSites: []AffectedSiteItem{
				{Name: "My Shop", Domain: "my-shop.localhost:8080", Status: "Ready"},
			},
			PostURL: "/services/php-8.3/restart",
		}).Render(ctx, &buf)
		if err != nil {
			t.Fatal(err)
		}
		html := buf.String()
		if !strings.Contains(html, "my-shop.localhost:8080") || !strings.Contains(html, "1 sites affected") {
			t.Errorf("ImpactAnalysisDialog missing site details: %s", html)
		}
	})
}
