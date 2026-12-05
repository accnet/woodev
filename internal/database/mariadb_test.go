package database

import (
	"context"
	"errors"
	"testing"

	"github.com/accnet/woodev/internal/core"
)

func TestIdentifierValidationBlocksSystemAndForeignDatabases(t *testing.T) {
	if err := ValidateManagedDB("wp_my_shop"); err != nil {
		t.Errorf("wp_my_shop should be valid: %v", err)
	}
	for _, bad := range []string{"mysql", "information_schema", "performance_schema", "sys", "other_app", "wp_bad;DROP", "WP_UPPER"} {
		if err := ValidateManagedDB(bad); !errors.Is(err, core.ErrValidation) {
			t.Errorf("ValidateManagedDB(%q) = %v, want ErrValidation", bad, err)
		}
	}

	if err := ValidateManagedUser("u_my_shop"); err != nil {
		t.Errorf("u_my_shop should be valid: %v", err)
	}
	for _, bad := range []string{"root", "mariadb.sys", "admin", "u_bad'quote", "U_UPPER"} {
		if err := ValidateManagedUser(bad); !errors.Is(err, core.ErrValidation) {
			t.Errorf("ValidateManagedUser(%q) = %v, want ErrValidation", bad, err)
		}
	}

	// DropSiteDB refuses non-managed names BEFORE touching Docker!
	mgr := NewManager(core.Paths{Root: t.TempDir()}, "woodev", nil)
	if err := mgr.DropSiteDB(context.Background(), "mysql", "root"); !errors.Is(err, core.ErrValidation) {
		t.Fatalf("expected ErrValidation dropping mysql/root, got %v", err)
	}
}
